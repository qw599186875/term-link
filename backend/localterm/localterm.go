// Package localterm 本地终端(ConPTY): cmd / PowerShell / WSL / Cygwin。
package localterm

import (
	"errors"
	"os/exec"
	"strings"
	"sync"

	"termlink/backend/events"
)

// SpawnOption 启动参数。
type SpawnOption struct {
	Shell  string `json:"shell"` // cmd | powershell | wsl | <可执行路径>
	Distro string `json:"distro,omitempty"`
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
}

// platformPty 平台终端抽象。
type platformPty interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(width, height int) error
	Close()
	Pid() int
}

type Term struct {
	mu     sync.Mutex
	id     string
	pty    platformPty
	closed bool
}

// Manager 本地终端管理器。
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*Term
	emitter  events.Emitter
}

func NewManager(e events.Emitter) *Manager {
	return &Manager{sessions: make(map[string]*Term), emitter: e}
}

func (m *Manager) emitStatus(id, status, msg string, code int32) {
	if m.emitter == nil {
		return
	}
	m.emitter.Emit(events.LocalTermStatus, events.LocalTermStatusPayload{
		TerminalID: id, Status: status, Message: msg, ExitCode: &code,
	})
}

// ListWsl 枚举 WSL 发行版(wsl --list --quiet)。
func ListWsl() ([]string, error) {
	out, err := exec.Command("wsl.exe", "--list", "--quiet").Output()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "\x00\r\n")
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

func buildCommandLine(opt SpawnOption) string {
	switch strings.ToLower(opt.Shell) {
	case "powershell":
		return "powershell.exe"
	case "wsl":
		if opt.Distro != "" {
			return "wsl.exe -d " + opt.Distro
		}
		return "wsl.exe"
	default:
		if strings.EqualFold(opt.Shell, "cmd") {
			return "cmd.exe"
		}
		if opt.Shell != "" {
			return opt.Shell
		}
		return "cmd.exe"
	}
}

// Spawn 启动本地终端并开始读循环。
func (m *Manager) Spawn(id string, opt SpawnOption) error {
	if opt.Cols <= 0 {
		opt.Cols = 120
	}
	if opt.Rows <= 0 {
		opt.Rows = 30
	}
	pty, err := platformSpawn(buildCommandLine(opt), opt)
	if err != nil {
		m.emitStatus(id, "error", err.Error(), -1)
		return err
	}
	m.mu.Lock()
	m.sessions[id] = &Term{id: id, pty: pty}
	m.mu.Unlock()
	m.emitStatus(id, "started", "", 0)

	go func() {
		buf := make([]byte, 8192)
		for {
			n, rerr := pty.Read(buf)
			if n > 0 && m.emitter != nil {
				data := append([]byte(nil), buf[:n]...)
				m.emitter.Emit(events.LocalTermData, events.LocalTermDataPayload{TerminalID: id, Data: data})
			}
			if rerr != nil {
				m.closeByID(id)
				return
			}
		}
	}()
	return nil
}

// Write 写入输入。
func (m *Manager) Write(id string, data []byte) error {
	m.mu.RLock()
	t := m.sessions[id]
	m.mu.RUnlock()
	if t == nil {
		return errors.New("localterm: 终端不存在")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pty == nil {
		return errors.New("localterm: 终端已关闭")
	}
	_, err := t.pty.Write(data)
	return err
}

// Resize 更新尺寸。
func (m *Manager) Resize(id string, cols, rows int) error {
	m.mu.RLock()
	t := m.sessions[id]
	m.mu.RUnlock()
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pty == nil {
		return nil
	}
	return t.pty.Resize(cols, rows)
}

// Close 关闭终端。
func (m *Manager) Close(id string) {
	m.closeByID(id)
	m.emitStatus(id, "exited", "", 0)
}

func (m *Manager) closeByID(id string) {
	m.mu.RLock()
	t := m.sessions[id]
	m.mu.RUnlock()
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.pty != nil {
		t.pty.Close()
		t.pty = nil
	}
	t.closed = true
	t.mu.Unlock()
	m.remove(id)
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}
