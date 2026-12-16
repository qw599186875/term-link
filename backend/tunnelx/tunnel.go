// Package tunnelx 实现 SSH 隧道运行时: 本地端口转发与动态 SOCKS5 代理,
// 复用已建立的 SSH 会话(通过 SSHProvider 按会话记录 id 取 *ssh.Client)。
package tunnelx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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

// relay 双向拷贝直至任一端关闭。
func relay(a, b net.Conn) {
	done := make(chan struct{}, 2)
	copyOne := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}
	go copyOne(a, b)
	go copyOne(b, a)
	<-done
}

// ---- 动态 SOCKS5 ----

// handleSocks 处理一次 SOCKS5 CONNECT, 按规则快照分流到 proxy(SSH) 或 direct(本机)。
func (m *Manager) handleSocks(st *runState, conn net.Conn) {
	st.track(conn)
	defer func() {
		st.release(conn)
		_ = conn.Close()
	}()

	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		slog.Debug("socks handshake failed", "tunnel", st.id, "err", err)
		return
	}
	if head[0] != 0x05 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil {
		return
	}
	if req[0] != 0x05 || req[1] != 0x01 {
		_, _ = conn.Write(socksReply(0x07))
		return
	}
	host, err := readSocksAddr(conn, req[3])
	if err != nil {
		_, _ = conn.Write(socksReply(0x08))
		return
	}
	portB := make([]byte, 2)
	if _, err := io.ReadFull(conn, portB); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portB)

	action, rule, segment := matchAction(st.rs.Load(), host, port)
	remote, derr := m.dialByAction(st, action, host, port)
	if derr != nil {
		slog.Warn("socks dial failed", "tunnel", st.id, "host", host, "port", port,
			"action", action, "rule", rule, "err", derr)
		_, _ = conn.Write(socksReply(0x05))
		return
	}
	st.track(remote)
	defer func() {
		st.release(remote)
		_ = remote.Close()
	}()

	// 回复成功 + 绑定地址(使用连接本地地址)
	resp := []byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	if la, ok := remote.LocalAddr().(*net.TCPAddr); ok && la.IP != nil {
		ip := la.IP.To4()
		if ip != nil {
			copy(resp[4:8], ip)
			binary.BigEndian.PutUint16(resp[8:10], uint16(la.Port))
		}
	}
	if _, err := conn.Write(resp); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	slog.Info("socks connect", "tunnel", st.id, "host", host, "port", port,
		"action", action, "rule", rule, "segment", segment)
	relay(conn, remote)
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
	return client.Dial("tcp", target)
}

func socksReply(code byte) []byte {
	return []byte{0x05, code, 0, 1, 0, 0, 0, 0, 0, 0}
}

func readSocksAddr(conn net.Conn, atyp byte) (string, error) {
	switch atyp {
	case 0x01: // IPv4
		b := make([]byte, 4)
		if _, err := io.ReadFull(conn, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	case 0x03: // 域名
		lb := make([]byte, 1)
		if _, err := io.ReadFull(conn, lb); err != nil {
			return "", err
		}
		b := make([]byte, int(lb[0]))
		if _, err := io.ReadFull(conn, b); err != nil {
			return "", err
		}
		return string(b), nil
	case 0x04: // IPv6
		b := make([]byte, 16)
		if _, err := io.ReadFull(conn, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	default:
		return "", errors.New("未知地址类型")
	}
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
		out = append(out, model.TunnelRunState{
			ID:           id,
			Running:      true,
			LocalPort:    st.cfg.LocalPort,
			Error:        st.errText(),
			StartTime:    st.start.UTC().Format(time.RFC3339),
			NeedsRestart: st.needsRestart.Load(),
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
