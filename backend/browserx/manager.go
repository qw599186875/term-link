// Package browserx 实现「SSH 会话代理浏览器」:
// 为指定已连接 SSH 会话启动一个仅监听 127.0.0.1 的临时 SOCKS5 代理, 并拉起系统
// Edge/Chrome 独立配置窗口, 使浏览器全部流量经该 SSH 会话(最终落地服务器)出站。
//
// 代理通道按服务器策略自动选择:
//   - 服务器允许 TCP 转发: 直接复用已连接会话的 ssh.Client.Dial(direct-tcpip);
//     复用已建立连接, 天然兼容经代理/跳板建立的 SSH 链路;
//   - 服务器禁止 TCP 转发(AllowTcpForwarding no / PermitOpen 拒绝): 经前端二次确认后
//     启用 exec 兼容模式, 在单条 exec 通道上多路复用多条 TCP 连接。
package browserx

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
	"termlink/backend/socksx"
)

// probeTarget 转发能力探测目标: 只用来区分「通道被策略拒绝」与「目标不可达」,
// 127.0.0.1:9(discard) 通常无服务监听, 允许转发时服务端会返回 connect failed。
const probeTarget = "127.0.0.1:9"

// Options 浏览器管理器依赖。
type Options struct {
	// DataDir 应用数据目录(浏览器 profile 存于其下 browser/profiles/)。
	DataDir string
	// GetClient 按会话记录 id 取当前已连接的 SSH 客户端; 未连接返回 nil。
	GetClient func(sessionID string) *ssh.Client
}

// Manager 会话浏览器管理器: 管理每个会话的本地代理监听、浏览器进程与远端兼容通道。
type Manager struct {
	mu    sync.Mutex
	opts  Options
	items map[string]*instance
}

// instance 一个正在运行的会话浏览器实例。
type instance struct {
	sessionID   string
	mode        string // direct | exec
	backend     string // exec 模式下的远端后端: python3 | python | helper
	browserName string
	port        int
	ln          net.Listener
	dialer      *execDialer
	cmd         *exec.Cmd
	profileDir  string
	started     time.Time
}

// NewManager 创建会话浏览器管理器。
func NewManager(opts Options) *Manager {
	return &Manager{opts: opts, items: make(map[string]*instance)}
}

// Open 打开(或复用)指定 SSH 会话的代理浏览器。
//
// allowExec=false: 若探测到服务器禁止 TCP 转发, 不启动任何资源, 返回
// NeedExecConfirm=true 与提示信息, 由前端向用户二次确认;
// allowExec=true: 允许在禁止转发时启用 exec 兼容模式。
func (m *Manager) Open(sessionID string, allowExec bool) (model.BrowserOpenResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return model.BrowserOpenResult{}, errors.New("会话标识为空")
	}
	client := m.getClient(sessionID)
	if client == nil {
		return model.BrowserOpenResult{}, errors.New("SSH 会话未连接, 请先连接后再打开浏览器")
	}

	// 已运行则直接返回状态(重复点击不重复启动)。
	m.mu.Lock()
	if inst := m.items[sessionID]; inst != nil {
		st := inst.status()
		m.mu.Unlock()
		return model.BrowserOpenResult{Status: st}, nil
	}
	m.mu.Unlock()

	// 探测服务器是否允许 TCP 转发(探测走当前已连接会话, 与 SSH 是否经代理/跳板无关)。
	allowed, probeMsg := probeForwarding(client)
	if !allowed && !allowExec {
		return model.BrowserOpenResult{NeedExecConfirm: true, Message: probeMsg}, nil
	}
	mode := model.BrowserModeDirect
	if !allowed {
		mode = model.BrowserModeExec
	}

	// 先定位浏览器再建代理, 避免找不到浏览器时白建监听/远端通道。
	bin, browserName, err := findBrowser()
	if err != nil {
		return model.BrowserOpenResult{}, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return model.BrowserOpenResult{}, fmt.Errorf("启动本地代理监听失败: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	// 出站拨号: 直连转发模式直接复用当前会话 client; exec 模式经远端复用通道。
	dial := func(host string, port uint16) (net.Conn, error) {
		c := m.getClient(sessionID)
		if c == nil {
			return nil, errors.New("SSH 会话已断开")
		}
		return c.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	}
	var ed *execDialer
	backend := ""
	if mode == model.BrowserModeExec {
		ed = newExecDialer(func() *ssh.Client { return m.getClient(sessionID) })
		backend, err = ed.Prepare()
		if err != nil {
			_ = ln.Close()
			return model.BrowserOpenResult{}, err
		}
		dial = func(host string, port uint16) (net.Conn, error) {
			return ed.Dial(host, port)
		}
	}

	profileDir := filepath.Join(m.opts.DataDir, "browser", "profiles", sanitizeProfileName(sessionID))
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		_ = ln.Close()
		if ed != nil {
			ed.Close()
		}
		return model.BrowserOpenResult{}, fmt.Errorf("创建浏览器配置目录失败: %w", err)
	}

	inst := &instance{
		sessionID:   sessionID,
		mode:        mode,
		backend:     backend,
		browserName: browserName,
		port:        port,
		ln:          ln,
		dialer:      ed,
		profileDir:  profileDir,
		started:     time.Now(),
	}

	// 启动本地 SOCKS5 服务(仅监听 127.0.0.1 随机端口, 随浏览器窗口关闭而销毁)。
	go func() {
		serr := socksx.Serve(ln, dial)
		if serr != nil && !errors.Is(serr, net.ErrClosed) {
			slog.Warn("browserx: 本地代理监听退出", "session", sessionID, "err", serr)
		}
	}()

	cmd, err := startBrowser(bin, profileDir, port)
	if err != nil {
		_ = ln.Close()
		if ed != nil {
			ed.Close()
		}
		return model.BrowserOpenResult{}, fmt.Errorf("启动浏览器失败: %w", err)
	}
	inst.cmd = cmd

	// 并发点击保护: 启动期间已有实例时, 关闭本次新起的进程与监听, 返回已有实例。
	m.mu.Lock()
	if existing := m.items[sessionID]; existing != nil {
		m.mu.Unlock()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = ln.Close()
		if ed != nil {
			ed.Close()
		}
		return model.BrowserOpenResult{Status: existing.status()}, nil
	}
	m.items[sessionID] = inst
	m.mu.Unlock()

	slog.Info("browserx: 浏览器已启动", "session", sessionID, "mode", mode, "backend", backend,
		"browser", browserName, "port", port, "pid", cmd.Process.Pid, "profile", profileDir)

	// 浏览器窗口退出(主进程结束)后回收本地监听与远端 exec 通道。
	go func() {
		_ = cmd.Wait()
		m.remove(sessionID, inst)
		_ = ln.Close()
		if ed != nil {
			ed.Close()
		}
		slog.Info("browserx: 浏览器已退出, 代理已停止", "session", sessionID)
	}()

	return model.BrowserOpenResult{Status: inst.status()}, nil
}

// Status 查询指定会话浏览器状态; 未运行时仅返回 Running=false。
func (m *Manager) Status(sessionID string) model.BrowserStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if inst := m.items[sessionID]; inst != nil {
		return inst.status()
	}
	return model.BrowserStatus{SessionID: sessionID}
}

// Close 关闭指定会话的浏览器(结束浏览器进程并停止代理); 未运行返回 nil。
func (m *Manager) Close(sessionID string) error {
	m.mu.Lock()
	inst := m.items[sessionID]
	if inst != nil {
		delete(m.items, sessionID)
	}
	m.mu.Unlock()
	if inst == nil {
		return nil
	}
	if inst.cmd != nil && inst.cmd.Process != nil {
		_ = inst.cmd.Process.Kill()
	}
	_ = inst.ln.Close()
	if inst.dialer != nil {
		inst.dialer.Close()
	}
	slog.Info("browserx: 已手动关闭浏览器", "session", sessionID)
	return nil
}

// CloseAll 关闭全部会话浏览器(应用退出时调用, 避免遗留浏览器窗口与后台代理)。
func (m *Manager) CloseAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.items))
	for id := range m.items {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Close(id)
	}
}

// remove 从管理表移除指定实例(仅当表项仍指向该实例时, 避免误删新实例)。
func (m *Manager) remove(sessionID string, inst *instance) {
	m.mu.Lock()
	if cur := m.items[sessionID]; cur == inst {
		delete(m.items, sessionID)
	}
	m.mu.Unlock()
}

// status 构造状态快照。
func (inst *instance) status() model.BrowserStatus {
	pid := 0
	if inst.cmd != nil && inst.cmd.Process != nil {
		pid = inst.cmd.Process.Pid
	}
	return model.BrowserStatus{
		SessionID:  inst.sessionID,
		Running:    true,
		Mode:       inst.mode,
		Backend:    inst.backend,
		Browser:    inst.browserName,
		PID:        pid,
		Port:       inst.port,
		ProfileDir: inst.profileDir,
		StartTime:  inst.started.Format(time.RFC3339),
	}
}

// getClient 取会话当前 SSH 客户端(未配置/未连接返回 nil)。
func (m *Manager) getClient(sessionID string) *ssh.Client {
	if m.opts.GetClient == nil {
		return nil
	}
	return m.opts.GetClient(sessionID)
}

// probeForwarding 探测服务器是否允许 direct-tcpip 转发。
// 返回 allowed=false 时 message 为服务器拒绝原因; 其它建连失败(如连接被拒)
// 说明转发通道本身可用, 按允许处理。
func probeForwarding(client *ssh.Client) (allowed bool, message string) {
	conn, err := client.Dial("tcp", probeTarget)
	if err == nil {
		_ = conn.Close()
		return true, ""
	}
	var oce *ssh.OpenChannelError
	if errors.As(err, &oce) && oce.Reason == ssh.Prohibited {
		return false, "服务器禁止 TCP 转发(" + oce.Error() + ")"
	}
	return true, ""
}

// sanitizeProfileName 把会话 id 转为安全的目录名(仅保留字母数字/下划线/短横线)。
func sanitizeProfileName(sessionID string) string {
	var b strings.Builder
	for _, r := range sessionID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "default"
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}
