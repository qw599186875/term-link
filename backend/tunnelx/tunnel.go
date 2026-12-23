// Package tunnelx 实现 SSH 隧道运行时: 本地端口转发与动态 SOCKS5 代理,
// 复用已建立的 SSH 会话(通过 SSHProvider 按会话记录 id 取 *ssh.Client)。
package tunnelx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
	"termlink/backend/socksx"
)

// directDialTimeout 直连动作的连接超时。
const directDialTimeout = 10 * time.Second

// SSHProvider 按会话记录 id 提供已连接客户端。
type SSHProvider func(sessionID string) *ssh.Client

// SSHConnector 在承载 SSH 会话尚未建立时建立专用连接(用于自动启动/断线重连)。
// 返回的客户端由隧道管理器独占并在本次运行结束时关闭。
type SSHConnector func(ctx context.Context, sessionID string) (*ssh.Client, error)

// Manager 隧道运行时管理器。
type Manager struct {
	mu     sync.Mutex
	prov   SSHProvider
	conn   SSHConnector
	runs   map[string]*runState
	failed map[string]failedInfo
}

// failedInfo 最近一次启动/运行失败的信息, 供 UI 回显。
type failedInfo struct {
	msg string
	at  time.Time
}

type runState struct {
	id  string
	cfg model.TunnelConfig // 启动快照, 之后只读(热更新字段用独立原子量表达)
	rs  atomic.Pointer[ruleSet]
	// sshCli 本次运行选定的承载客户端(已连接会话或自动建立的专用连接)。
	sshCli atomic.Pointer[ssh.Client]

	// 动态隧道出站拨号器与当前实际承载模式(受 fwdMu 保护)。
	fwdMu      sync.RWMutex
	fwd        forwardDialer
	fwdMode    string
	fwdBackend string

	cancel context.CancelFunc
	done   chan struct{}
	start  time.Time

	needsRestart atomic.Bool

	errMu sync.RWMutex
	err   error

	connMu sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}
}

// NewManager 创建隧道管理器。
// connector 可选: 提供时在会话未连接/断开后自动建立隧道专用 SSH 连接。
func NewManager(prov SSHProvider, connector ...SSHConnector) *Manager {
	m := &Manager{prov: prov, runs: make(map[string]*runState), failed: make(map[string]failedInfo)}
	if len(connector) > 0 {
		m.conn = connector[0]
	}
	return m
}

// Start 启动一个隧道。已运行则返回错误。
func (m *Manager) Start(cfg model.TunnelConfig) error {
	m.mu.Lock()
	if _, ok := m.runs[cfg.ID]; ok {
		m.mu.Unlock()
		return errors.New("隧道已运行")
	}
	delete(m.failed, cfg.ID)
	ctx, cancel := context.WithCancel(context.Background())
	st := &runState{
		id:     cfg.ID,
		cfg:    cfg,
		cancel: cancel,
		done:   make(chan struct{}),
		start:  time.Now(),
		conns:  make(map[net.Conn]struct{}),
	}
	st.rs.Store(m.compile(cfg))
	m.runs[cfg.ID] = st
	m.mu.Unlock()

	slog.Info("tunnel start", "id", cfg.ID, "name", cfg.Name, "type", cfg.TunnelType,
		"listen", net.JoinHostPort(cfg.LocalHost, strconv.Itoa(int(cfg.LocalPort))),
		"remote", net.JoinHostPort(cfg.RemoteHost, strconv.Itoa(int(cfg.RemotePort))),
		"rules", len(st.rs.Load().rules), "default", st.rs.Load().def,
		"forwardMode", NormalizeForwardMode(cfg.ForwardMode),
		"autoReconnect", cfg.AutoReconnect)
	go m.supervise(st, ctx)
	return nil
}

// compile 编译规则快照, 非法规则只告警跳过, 不阻止隧道启动。
func (m *Manager) compile(cfg model.TunnelConfig) *ruleSet {
	rs, errs := compileRules(cfg.ProxyRules, cfg.ProxyDefaultAction)
	for _, err := range errs {
		slog.Warn("tunnel rule ignored", "id", cfg.ID, "err", err)
	}
	return rs
}

// supervise 循环执行直到出错且不可重连或 Stop。
func (m *Manager) supervise(st *runState, ctx context.Context) {
	defer func() {
		m.mu.Lock()
		delete(m.runs, st.id)
		m.mu.Unlock()
		close(st.done)
	}()
	interval := time.Duration(st.cfg.ReconnectInterval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	for {
		err := m.runOnce(st, ctx)
		if err == nil {
			return // 被 Stop 正常关闭
		}
		st.setErr(err)
		if ctx.Err() != nil {
			return
		}
		if !st.cfg.AutoReconnect {
			m.markFailed(st.id, err)
			slog.Warn("tunnel exited", "id", st.id, "err", err)
			return
		}
		slog.Warn("tunnel interrupted, retrying", "id", st.id, "err", err, "interval", interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// markFailed 记录失败信息(不再重试时), 使 UI 能展示原因。
func (m *Manager) markFailed(id string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.runs[id]; !ok {
		return // 已被 Stop/删除, 不再记录
	}
	m.failed[id] = failedInfo{msg: err.Error(), at: time.Now()}
}

// clearFailed 新的监听成功后清除历史失败记录。
func (m *Manager) clearFailed(id string) {
	m.mu.Lock()
	delete(m.failed, id)
	m.mu.Unlock()
}

// Forget 清除已删除隧道的失败记录。
func (m *Manager) Forget(id string) {
	m.clearFailed(id)
}

func (m *Manager) runOnce(st *runState, ctx context.Context) error {
	st.setErr(nil)

	// 承载客户端: 优先复用已建立的 SSH 会话; 否则自动建立隧道专用连接。
	// 自动重连时每次重试都会重新获取, 因此 SSH 会话断开后也能恢复。
	client, owned, err := m.acquireClient(ctx, st.cfg.SSHSessionID)
	if err != nil {
		return err
	}
	if owned {
		defer func() { _ = client.Close() }()
	}
	st.sshCli.Store(client)
	defer st.sshCli.Store(nil)

	// 专用连接由隧道管理器负责保活探测, 及时感知断线并触发重连。
	if owned {
		go keepAliveClient(ctx, client)
	}

	// 动态隧道: 按转发模式构建出站拨号器(direct / exec / auto 自动降级)。
	var fwd forwardDialer
	if st.cfg.TunnelType == model.TunnelDynamic {
		fwd, err = buildForwardDialer(st.cfg.ForwardMode, client, m.forwardDeps(st), func(mode, backend string) {
			st.updateForward(mode, backend)
			slog.Warn("tunnel auto forward downgraded to exec", "id", st.id, "backend", backend)
		})
		if err != nil {
			return err
		}
		st.setForward(fwd)
		defer func() {
			st.clearForward()
			fwd.Close()
		}()
		slog.Info("tunnel forward ready", "id", st.id, "configured", NormalizeForwardMode(st.cfg.ForwardMode),
			"mode", fwd.Mode(), "backend", fwd.Backend())
	}

	var ln net.Listener
	switch st.cfg.TunnelType {
	case model.TunnelLocal:
		ln, err = net.Listen("tcp", net.JoinHostPort(st.cfg.LocalHost, strconv.Itoa(int(st.cfg.LocalPort))))
		if err != nil {
			return fmt.Errorf("本地监听失败: %w", err)
		}
	case model.TunnelDynamic:
		ln, err = net.Listen("tcp", net.JoinHostPort(st.cfg.LocalHost, strconv.Itoa(int(st.cfg.LocalPort))))
		if err != nil {
			return fmt.Errorf("SOCKS 监听失败: %w", err)
		}
	case model.TunnelRemote:
		bindHost := strings.TrimSpace(st.cfg.RemoteHost)
		if bindHost == "" {
			bindHost = "127.0.0.1"
		}
		if st.cfg.RemotePort == 0 {
			return errors.New("远程监听端口未配置")
		}
		addr := net.JoinHostPort(bindHost, strconv.Itoa(int(st.cfg.RemotePort)))
		ln, err = client.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("远程监听失败: %w", err)
		}
	default:
		return errors.New("暂不支持该隧道类型")
	}
	m.clearFailed(st.id)
	slog.Info("tunnel listening", "id", st.id, "type", st.cfg.TunnelType, "addr", ln.Addr().String(),
		"owned", owned)
	// SOCKS5 监听无认证, 通配地址暴露到局域网时记录风险告警。
	if st.cfg.TunnelType == model.TunnelDynamic {
		host := strings.TrimSpace(st.cfg.LocalHost)
		if host == "0.0.0.0" || host == "::" {
			slog.Warn("tunnel socks listening on wildcard address without authentication",
				"id", st.id, "addr", ln.Addr().String())
		}
	}

	// 监视承载连接断开: 本地/动态监听不会自动感知 SSH 断线, 主动关闭监听触发重连。
	stopWatch := make(chan struct{})
	clientGone := make(chan struct{})
	defer close(stopWatch)
	go func() {
		waitErr := make(chan error, 1)
		go func() { waitErr <- client.Wait() }()
		select {
		case <-waitErr:
			close(clientGone)
			slog.Warn("tunnel carrier disconnected", "id", st.id)
			_ = ln.Close()
		case <-stopWatch:
		}
	}()

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, aerr := ln.Accept()
		if aerr != nil {
			if ctx.Err() != nil {
				return nil
			}
			select {
			case <-clientGone:
				return errors.New("承载 SSH 会话已断开")
			default:
				return aerr
			}
		}
		switch st.cfg.TunnelType {
		case model.TunnelDynamic:
			go m.handleSocks(st, conn)
		case model.TunnelRemote:
			go m.handleRemoteForward(st, conn)
		default:
			go m.handleForward(st, conn)
		}
	}
}

// acquireClient 获取承载客户端: 已连接会话优先, 否则通过 connector 自动建立专用连接。
func (m *Manager) acquireClient(ctx context.Context, sessionID string) (*ssh.Client, bool, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, false, errors.New("未选择承载隧道的 SSH 会话")
	}
	if m.prov != nil {
		if c := m.prov(sessionID); c != nil {
			return c, false, nil
		}
	}
	if m.conn == nil {
		return nil, false, errors.New("请先建立对应的 SSH 会话再启动隧道")
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	c, err := m.conn(ctx, sessionID)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, false, fmt.Errorf("连接承载 SSH 会话失败: %w", err)
	}
	if c == nil {
		return nil, false, errors.New("连接承载 SSH 会话失败")
	}
	return c, true, nil
}

// keepAliveClient 对专用承载连接定时发送协议层保活探测; 失败即关闭连接触发重连。
func keepAliveClient(ctx context.Context, client *ssh.Client) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			done := make(chan error, 1)
			go func() {
				_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					slog.Warn("tunnel carrier keepalive failed", "err", err)
					_ = client.Close()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}
}

// client 返回当前隧道选定的承载客户端; 尚未选定(如测试注入)时回退到 provider。
func (m *Manager) client(st *runState) *ssh.Client {
	if c := st.sshCli.Load(); c != nil {
		return c
	}
	if m.prov == nil {
		return nil
	}
	return m.prov(st.cfg.SSHSessionID)
}

// handleForward 本地转发: 经 SSH 连接目标 host:port 并桥接。
func (m *Manager) handleForward(st *runState, conn net.Conn) {
	st.track(conn)
	defer func() {
		st.release(conn)
		_ = conn.Close()
	}()
	host, port := st.cfg.RemoteHost, st.cfg.RemotePort
	if host == "" || port == 0 {
		return
	}
	client := m.client(st)
	if client == nil {
		slog.Warn("forward failed: ssh session unavailable", "tunnel", st.id, "target", host)
		return
	}
	remote, err := client.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		slog.Warn("forward dial failed", "tunnel", st.id, "target", host, "err", err)
		return
	}
	st.track(remote)
	defer func() {
		st.release(remote)
		_ = remote.Close()
	}()
	relay(conn, remote)
}

// handleRemoteForward 远程转发: SSH 服务器监听 remoteHost:remotePort,
// 收到的连接转发到本地 localHost:localPort 目标。
func (m *Manager) handleRemoteForward(st *runState, conn net.Conn) {
	st.track(conn)
	defer func() {
		st.release(conn)
		_ = conn.Close()
	}()
	host := strings.TrimSpace(st.cfg.LocalHost)
	if host == "" {
		host = "127.0.0.1"
	}
	port := st.cfg.LocalPort
	if port == 0 {
		slog.Warn("remote forward failed: local target port not configured", "tunnel", st.id)
		return
	}
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))
	local, err := net.DialTimeout("tcp", target, directDialTimeout)
	if err != nil {
		slog.Warn("remote forward local dial failed", "tunnel", st.id, "target", target, "err", err)
		return
	}
	st.track(local)
	defer func() {
		st.release(local)
		_ = local.Close()
	}()
	relay(conn, local)
}

// relay 双向拷贝直至任一端关闭(转发逻辑统一由 socksx.Relay 提供)。
func relay(a, b net.Conn) {
	socksx.Relay(a, b)
}

// ---- 动态 SOCKS5 ----

// handleSocks 处理一次 SOCKS5 CONNECT, 按规则快照分流到 proxy(SSH) 或 direct(本机)。
func (m *Manager) handleSocks(st *runState, conn net.Conn) {
	st.track(conn)
	defer func() {
		st.release(conn)
		_ = conn.Close()
	}()
	socksx.Handle(conn, func(host string, port uint16) (net.Conn, error) {
		action, rule, segment := matchAction(st.rs.Load(), host, port)
		remote, err := m.dialByAction(st, action, host, port)
		if err != nil {
			slog.Warn("socks dial failed", "tunnel", st.id, "host", host, "port", port,
				"action", action, "rule", rule, "err", err)
			return nil, err
		}
		st.track(remote)
		slog.Info("socks connect", "tunnel", st.id, "host", host, "port", port,
			"action", action, "rule", rule, "segment", segment)
		// 连接关闭时从运行态连接表移除, 避免长期运行后 map 累积已关闭连接。
		return &releaseConn{Conn: remote, onClose: func() { st.release(remote) }}, nil
	})
}

// releaseConn 在出站连接关闭时执行一次清理回调(从 runState 连接表移除)。
type releaseConn struct {
	net.Conn
	once    sync.Once
	onClose func()
}

// Close 关闭底层连接并触发一次清理回调。
func (c *releaseConn) Close() error {
	c.once.Do(func() {
		if c.onClose != nil {
			c.onClose()
		}
	})
	return c.Conn.Close()
}

// dialByAction 按动作建立出站连接: direct 本机直连, proxy 经承载会话。
func (m *Manager) dialByAction(st *runState, action, host string, port uint16) (net.Conn, error) {
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))
	if action == actionDirect {
		return net.DialTimeout("tcp", target, directDialTimeout)
	}
	client := m.client(st)
	if client == nil {
		return nil, errors.New("承载隧道的 SSH 会话未连接")
	}
	// 动态隧道优先使用按转发模式构建的拨号器(direct / exec / auto)。
	if st.cfg.TunnelType == model.TunnelDynamic {
		if d := st.getForward(); d != nil {
			return d.Dial(host, port)
		}
	}
	return client.Dial("tcp", target)
}

// setForward 登记本次运行的动态隧道拨号器与实际承载模式。
func (st *runState) setForward(d forwardDialer) {
	st.fwdMu.Lock()
	st.fwd = d
	if d != nil {
		st.fwdMode = d.Mode()
		st.fwdBackend = d.Backend()
	}
	st.fwdMu.Unlock()
}

// updateForward 更新实际承载模式(auto 运行中降级为 exec 时调用)。
func (st *runState) updateForward(mode, backend string) {
	st.fwdMu.Lock()
	st.fwdMode = mode
	st.fwdBackend = backend
	st.fwdMu.Unlock()
}

// clearForward 清理本次运行的动态隧道拨号状态。
func (st *runState) clearForward() {
	st.fwdMu.Lock()
	st.fwd = nil
	st.fwdMode = ""
	st.fwdBackend = ""
	st.fwdMu.Unlock()
}

// getForward 取当前动态隧道拨号器(非动态或未就绪返回 nil)。
func (st *runState) getForward() forwardDialer {
	st.fwdMu.RLock()
	defer st.fwdMu.RUnlock()
	return st.fwd
}

// forwardState 返回当前实际承载模式与 exec 后端标识。
func (st *runState) forwardState() (mode, backend string) {
	st.fwdMu.RLock()
	defer st.fwdMu.RUnlock()
	return st.fwdMode, st.fwdBackend
}

// ---- 连接与状态维护 ----

// track 登记已建连接; Stop 之后到达的连接直接关闭, 避免泄漏。
func (st *runState) track(conn net.Conn) {
	st.connMu.Lock()
	if st.closed {
		st.connMu.Unlock()
		_ = conn.Close()
		return
	}
	st.conns[conn] = struct{}{}
	st.connMu.Unlock()
}

func (st *runState) release(conn net.Conn) {
	st.connMu.Lock()
	delete(st.conns, conn)
	st.connMu.Unlock()
}

// closeConns 关闭全部已建连接, 使 Stop 立即断开现存会话。
func (st *runState) closeConns() {
	st.connMu.Lock()
	st.closed = true
	list := make([]net.Conn, 0, len(st.conns))
	for c := range st.conns {
		list = append(list, c)
	}
	st.conns = make(map[net.Conn]struct{})
	st.connMu.Unlock()
	for _, c := range list {
		_ = c.Close()
	}
}

func (st *runState) setErr(err error) {
	st.errMu.Lock()
	st.err = err
	st.errMu.Unlock()
}

func (st *runState) errText() string {
	st.errMu.RLock()
	defer st.errMu.RUnlock()
	if st.err == nil {
		return ""
	}
	return st.err.Error()
}

// UpdateConfig 配置保存后热更新运行中的隧道: 规则/默认动作立即生效,
// 监听地址、端口、承载会话与类型变更标记为需重启。
func (m *Manager) UpdateConfig(cfg model.TunnelConfig) {
	m.mu.Lock()
	st, ok := m.runs[cfg.ID]
	if !ok {
		delete(m.failed, cfg.ID)
	}
	m.mu.Unlock()
	if !ok {
		return
	}
	st.rs.Store(m.compile(cfg))
	rs := st.rs.Load()
	if cfg.LocalHost != st.cfg.LocalHost || cfg.LocalPort != st.cfg.LocalPort ||
		cfg.RemoteHost != st.cfg.RemoteHost || cfg.RemotePort != st.cfg.RemotePort ||
		cfg.SSHSessionID != st.cfg.SSHSessionID || cfg.TunnelType != st.cfg.TunnelType ||
		NormalizeForwardMode(cfg.ForwardMode) != NormalizeForwardMode(st.cfg.ForwardMode) ||
		cfg.AutoReconnect != st.cfg.AutoReconnect || cfg.ReconnectInterval != st.cfg.ReconnectInterval {
		st.needsRestart.Store(true)
		slog.Info("tunnel config changed, restart required", "id", cfg.ID)
	}
	slog.Info("tunnel rules reloaded", "id", cfg.ID, "rules", len(rs.rules), "default", rs.def)
}

// Stop 停止隧道并断开全部已建连接。
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	st, ok := m.runs[id]
	if ok {
		delete(m.runs, id)
	}
	delete(m.failed, id)
	m.mu.Unlock()
	if !ok {
		return errors.New("隧道未在运行")
	}
	st.cancel()
	st.closeConns()
	<-st.done
	slog.Info("tunnel stopped", "id", id)
	return nil
}

// StopAll 停止全部隧道。
func (m *Manager) StopAll() {
	m.mu.Lock()
	list := make([]*runState, 0, len(m.runs))
	for _, st := range m.runs {
		list = append(list, st)
	}
	m.runs = make(map[string]*runState)
	m.failed = make(map[string]failedInfo)
	m.mu.Unlock()
	for _, st := range list {
		st.cancel()
		st.closeConns()
		<-st.done
	}
}

// IsRunning 隧道是否运行。
func (m *Manager) IsRunning(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.runs[id]
	return ok
}

// States 全部运行状态(含最近一次启动失败、需重启标记)。
func (m *Manager) States() []model.TunnelRunState {
	m.mu.Lock()
	out := make([]model.TunnelRunState, 0, len(m.runs)+len(m.failed))
	for id, st := range m.runs {
		fwdMode, fwdBackend := st.forwardState()
		out = append(out, model.TunnelRunState{
			ID:             id,
			Running:        true,
			LocalPort:      st.cfg.LocalPort,
			Error:          st.errText(),
			StartTime:      st.start.UTC().Format(time.RFC3339),
			ForwardMode:    fwdMode,
			ForwardBackend: fwdBackend,
			NeedsRestart:   st.needsRestart.Load(),
		})
	}
	for id, f := range m.failed {
		if _, ok := m.runs[id]; ok {
			continue
		}
		out = append(out, model.TunnelRunState{ID: id, Running: false, Error: f.msg})
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// StartAuto 启动配置中标记自动运行的隧道。
func (m *Manager) StartAuto(list []model.TunnelConfig) {
	for _, t := range list {
		if t.AutoStart {
			_ = m.Start(t)
		}
	}
}
