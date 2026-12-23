// Package browserx 实现「SSH 会话代理浏览器」:
// 为指定已连接 SSH 会话启动一个仅监听 127.0.0.1 的临时 SOCKS5 代理, 并按全局设置
// (Edge/Chrome/360/自定义)拉起浏览器窗口, 使浏览器全部流量经该 SSH 会话(最终落地服务器)出站。
// 浏览器配置支持两种 profile 模式: 会话独立 profile(默认, 数据目录下自有目录)与
// 全局日常 profile(不传 --user-data-dir, 启动前校验目标浏览器未运行)。
//
// 代理通道按服务器策略自动选择:
//   - 服务器允许 TCP 转发: 直接复用已连接会话的 ssh.Client.Dial(direct-tcpip);
//     复用已建立连接, 天然兼容经代理/跳板建立的 SSH 链路;
//   - 服务器禁止 TCP 转发(AllowTcpForwarding no / PermitOpen 拒绝): 经前端二次确认后
//     启用 exec 兼容模式(backend/execproxy), 在单条 exec 通道上多路复用多条 TCP 连接。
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

	"termlink/backend/execproxy"
	"termlink/backend/model"
	"termlink/backend/socksx"
)

// Options 浏览器管理器依赖。
type Options struct {
	// DataDir 应用数据目录(浏览器 profile 存于其下 browser/profiles/)。
	DataDir string
	// GetClient 按会话记录 id 取当前已连接的 SSH 客户端; 未连接返回 nil。
	GetClient func(sessionID string) *ssh.Client
	// GetSettings 取当前全局设置(浏览器选择/自定义路径); 未提供时自动探测 Edge → Chrome。
	GetSettings func() model.AppSettings
}

// Choice 浏览器选择(全局设置 browserAgent / browserCustomPath)。
type Choice struct {
	// Agent edge | chrome | 360 | custom; 空值表示自动探测 Edge → Chrome。
	Agent string
	// CustomPath 自定义浏览器可执行文件路径(Agent=custom 时生效)。
	CustomPath string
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
	profileMode string // session | global
	port        int
	ln          net.Listener
	dialer      *execproxy.Dialer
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
// profileMode: session(默认, 每会话独立 profile) | global(系统日常浏览器 profile,
// 启动前检测目标浏览器是否正在运行, 运行中直接返回错误提示先完全退出)。
func (m *Manager) Open(sessionID string, allowExec bool, profileMode string) (model.BrowserOpenResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return model.BrowserOpenResult{}, errors.New("会话标识为空")
	}
	profileMode = strings.ToLower(strings.TrimSpace(profileMode))
	if profileMode == "" {
		profileMode = model.BrowserProfileSession
	}
	if profileMode != model.BrowserProfileSession && profileMode != model.BrowserProfileGlobal {
		return model.BrowserOpenResult{}, fmt.Errorf("不支持的浏览器 profile 模式: %q", profileMode)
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

	// 先定位浏览器(按全局设置选择), 避免找不到浏览器时白建监听/远端通道。
	bin, browserName, err := findBrowser(m.choice())
	if err != nil {
		return model.BrowserOpenResult{}, err
	}

	// 日常 profile 模式: 目标浏览器已在运行则拦截, 不静默启动(新窗口会复用现有实例导致代理参数不生效)。
	if profileMode == model.BrowserProfileGlobal && isProcessRunning(filepath.Base(bin)) {
		return model.BrowserOpenResult{}, fmt.Errorf(
			"检测到 %s 正在运行，请先完全退出该浏览器再打开，否则新窗口会复用现有实例导致代理参数不生效", browserName)
	}

	// 探测服务器是否允许 TCP 转发(探测走当前已连接会话, 与 SSH 是否经代理/跳板无关)。
	allowed, probeMsg := execproxy.ProbeForwarding(client)
	if !allowed && !allowExec {
		return model.BrowserOpenResult{NeedExecConfirm: true, Message: probeMsg}, nil
	}
	mode := model.BrowserModeDirect
	if !allowed {
		mode = model.BrowserModeExec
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
	var ed *execproxy.Dialer
	backend := ""
	if mode == model.BrowserModeExec {
		ed = execproxy.NewDialer(func() *ssh.Client { return m.getClient(sessionID) })
		backend, err = ed.Prepare()
		if err != nil {
			_ = ln.Close()
			return model.BrowserOpenResult{}, err
		}
		dial = func(host string, port uint16) (net.Conn, error) {
			return ed.Dial(host, port)
		}
	}

	// profile 目录: 会话独立模式使用 TermLink 自有目录; 全局模式不传 --user-data-dir。
	profileDir := ""
	if profileMode == model.BrowserProfileSession {
		profileDir = filepath.Join(m.opts.DataDir, "browser", "profiles", sanitizeProfileName(sessionID))
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			_ = ln.Close()
			if ed != nil {
				ed.Close()
			}
			return model.BrowserOpenResult{}, fmt.Errorf("创建浏览器配置目录失败: %w", err)
		}
	}

	inst := &instance{
		sessionID:   sessionID,
		mode:        mode,
		backend:     backend,
		browserName: browserName,
		profileMode: profileMode,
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

	cmd, err := startBrowser(bin, profileDir, port, profileMode == model.BrowserProfileGlobal)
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
		"browser", browserName, "profileMode", profileMode, "port", port, "pid", cmd.Process.Pid, "profile", profileDir)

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
		SessionID:   inst.sessionID,
		Running:     true,
		Mode:        inst.mode,
		Backend:     inst.backend,
		Browser:     inst.browserName,
		ProfileMode: inst.profileMode,
		PID:         pid,
		Port:        inst.port,
		ProfileDir:  inst.profileDir,
		StartTime:   inst.started.Format(time.RFC3339),
	}
}

// getClient 取会话当前 SSH 客户端(未配置/未连接返回 nil)。
func (m *Manager) getClient(sessionID string) *ssh.Client {
	if m.opts.GetClient == nil {
		return nil
	}
	return m.opts.GetClient(sessionID)
}

// choice 按当前全局设置解析浏览器选择(未注入 GetSettings 时默认 Edge)。
func (m *Manager) choice() Choice {
	if m.opts.GetSettings == nil {
		return Choice{Agent: model.BrowserAgentEdge}
	}
	s := m.opts.GetSettings()
	return Choice{
		Agent:      strings.ToLower(strings.TrimSpace(s.BrowserAgent)),
		CustomPath: strings.TrimSpace(s.BrowserCustomPath),
	}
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
