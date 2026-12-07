// Package sshx 提供 SSH/SFTP 连接管理、事件推送与认证交互。
package sshx

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"termlink/backend/events"
	"termlink/backend/model"
)

// ConnectRequest 连接入参(与前端 bridge 对齐)。
type ConnectRequest struct {
	Host           string `json:"host"`
	Port           int    `json:"port"`
	Username       string `json:"username"`
	AuthMethod     string `json:"authMethod"` // password | publickey | keyboard-interactive
	Password       string `json:"password,omitempty"`
	PrivateKey     string `json:"privateKey,omitempty"`
	Passphrase     string `json:"passphrase,omitempty"`
	TimeoutSecs     int    `json:"timeoutSecs"`
	KeepAliveSecs   int    `json:"keepAliveSecs"`
	KeepAliveMethod string `json:"keepAliveMethod,omitempty"` // transport(协议层) | nullByte(发送空字符), 空=默认协议层
	ProxySessionID  string `json:"proxySessionId,omitempty"`  // M8 跳板复用
	ClientVersion   string `json:"clientVersion,omitempty"`
}

// AuthAnswers 键盘交互答复。
type AuthAnswers struct {
	Answers []string `json:"answers"`
}

// ConnHandle 单个 SSH 连接。
// keepAliveStop: 保活 ticker 的停止信号, 每个连接独立一个, 关闭即回收 goroutine。
// manager: 供保活失败时统一回调用 handleDisconnected 收尾。
type ConnHandle struct {
	id        string
	sessionID string
	mu        sync.Mutex
	client    *ssh.Client
	sftp      *sftp.Client
	sess      *ssh.Session
	stdin     io.WriteCloser
	done      chan struct{}
	closed    bool

	keepAliveStop   chan struct{}
	keepAliveMethod string
	manager         *ConnManager

	emitter events.Emitter
}

// ConnManager 管理全部 SSH 连接与键盘交互请求。
type ConnManager struct {
	mu      sync.RWMutex
	conns   map[string]*ConnHandle
	emitter events.Emitter

	authMu  sync.Mutex
	authID  int
	authReq map[string]chan *AuthAnswers
}

// NewConnManager 创建连接管理器。
func NewConnManager(emitter events.Emitter) *ConnManager {
	return &ConnManager{
		conns:   make(map[string]*ConnHandle),
		emitter: emitter,
		authReq: make(map[string]chan *AuthAnswers),
	}
}

func reqTimeout(req ConnectRequest) time.Duration {
	if req.TimeoutSecs > 0 {
		return time.Duration(req.TimeoutSecs) * time.Second
	}
	return 10 * time.Second
}

func (m *ConnManager) authMethods(req ConnectRequest, connID string) []ssh.AuthMethod {
	promptFn := func(name, instruction string, questions []string, echos []bool) ([]string, error) {
		ans := m.registerAuthPrompt(connID, questions, echos)
		if ans == nil {
			return nil, errors.New("sshx: 认证输入超时")
		}
		if len(ans.Answers) != len(questions) {
			return nil, errors.New("sshx: 认证答复数量不匹配")
		}
		return ans.Answers, nil
	}
	var out []ssh.AuthMethod
	switch req.AuthMethod {
	case "password":
		if req.Password != "" {
			out = append(out, ssh.Password(req.Password))
		}
		// 服务器可能走 keyboard-interactive(如堡垒机 OTP)
		out = append(out, ssh.KeyboardInteractive(promptFn))
	case "publickey":
		if key, err := parsePrivateKey(req.PrivateKey, req.Passphrase); err == nil {
			out = append(out, ssh.PublicKeys(key))
		}
		out = append(out, ssh.KeyboardInteractive(promptFn))
	case "keyboard-interactive":
		out = append(out, ssh.KeyboardInteractive(promptFn))
	default:
		if req.Password != "" {
			out = append(out, ssh.Password(req.Password))
		}
		out = append(out, ssh.KeyboardInteractive(promptFn))
	}
	return out
}

func parsePrivateKey(pem, passphrase string) (ssh.Signer, error) {
	if pem == "" {
		return nil, errors.New("sshx: 私钥为空")
	}
	if passphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase([]byte(pem), []byte(passphrase))
	}
	return ssh.ParsePrivateKey([]byte(pem))
}

// registerAuthPrompt 发起键盘交互提问并等待答复。
func (m *ConnManager) registerAuthPrompt(connID string, questions []string, echos []bool) *AuthAnswers {
	ch := make(chan *AuthAnswers, 1)
	m.authMu.Lock()
	m.authID++
	id := fmt.Sprintf("auth-%d", m.authID)
	m.authReq[id] = ch
	m.authMu.Unlock()

	items := make([]events.AuthPromptItem, 0, len(questions))
	for i, q := range questions {
		echo := i < len(echos) && echos[i]
		items = append(items, events.AuthPromptItem{Prompt: q, Echo: echo})
	}
	if m.emitter != nil {
		m.emitter.Emit(events.SshAuthRequest, events.AuthInfoPayload{
			RequestID: id,
			Name:      connID,
			Prompts:   items,
		})
	}
	select {
	case ans := <-ch:
		return ans
	case <-time.After(120 * time.Second):
		return nil
	}
}

// AuthRespond 前端对键盘交互请求的答复。
func (m *ConnManager) AuthRespond(requestID string, answers *AuthAnswers) error {
	m.authMu.Lock()
	ch, ok := m.authReq[requestID]
	delete(m.authReq, requestID)
	m.authMu.Unlock()
	if !ok {
		return errors.New("sshx: 认证请求不存在或已过期")
	}
	ch <- answers
	return nil
}

// Connect 建立 SSH 连接(异步)。状态经事件推送。
// 重连同一 connID 时先关闭旧 handle, 避免 client 与保活 ticker 泄漏。
func (m *ConnManager) Connect(connID, sessionID string, req ConnectRequest) {
	if old := m.get(connID); old != nil {
		m.handleDisconnected(old, "会话已重新连接")
	}

	h := &ConnHandle{
		id:        connID,
		sessionID: sessionID,
		done:      make(chan struct{}),
		emitter:   m.emitter,
		manager:   m,
	}
	m.mu.Lock()
	m.conns[connID] = h
	m.mu.Unlock()

	go func() {
		m.emitStatus(h, model.StatusConnecting, "正在连接 "+req.Host)
		client, err := m.dial(connID, req)
		if err != nil {
			m.emitStatus(h, model.StatusError, err.Error())
			// 仅移除自己, 避免 dial 期间被重连时误删新 handle。
			m.mu.Lock()
			if m.conns[connID] == h {
				delete(m.conns, connID)
			}
			m.mu.Unlock()
			return
		}
		h.mu.Lock()
		if h.closed {
			// 本连接已被重连/关闭取代: 关闭迟到的 client, 不启动保活。
			h.mu.Unlock()
			_ = client.Close()
			return
		}
		h.client = client
		h.mu.Unlock()
		m.startKeepAlive(h, req)
		m.emitStatus(h, model.StatusConnected, "已连接")
	}()
}

// startKeepAlive 为连接启动唯一的保活 ticker; secs<=0 时不启动。
// 每个连接只创建一个 goroutine, 退出路径统一由 handleDisconnected 关闭 keepAliveStop。
func (m *ConnManager) startKeepAlive(h *ConnHandle, req ConnectRequest) {
	secs := req.KeepAliveSecs
	if secs <= 0 {
		return
	}
	method := req.KeepAliveMethod
	if method == "" {
		method = model.KeepAliveTransport
	}
	stopCh := make(chan struct{})
	h.mu.Lock()
	if h.closed {
		// 连接已关闭, 不再启动保活 goroutine。
		h.mu.Unlock()
		return
	}
	h.keepAliveMethod = method
	h.keepAliveStop = stopCh
	h.mu.Unlock()

	go func() {
		ticker := time.NewTicker(time.Duration(secs) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				sendKeepAliveOnce(h)
			case <-stopCh:
				return
			case <-h.done:
				return
			}
		}
	}()
}

// sendKeepAliveOnce 发送一次保活探测。
// transport: 走 SSH 协议层 keepalive@openssh.com, 失败视为连接失效。
// nullByte: 向 stdin 写 NUL(0x00), 终端与 shell 均忽略且不回显, 不影响当前输入行。
//
//	shell 未就绪时跳过本轮; 写入失败不判定断线, 仅记录日志等待输出泵确认。
func sendKeepAliveOnce(h *ConnHandle) {
	h.mu.Lock()
	method := h.keepAliveMethod
	client := h.client
	h.mu.Unlock()

	if method == model.KeepAliveNullByte {
		h.mu.Lock()
		stdin := h.stdin
		var err error
		if stdin != nil {
			_, err = stdin.Write([]byte{0x00})
		}
		h.mu.Unlock()
		if err != nil {
			slog.Warn("sshx", "conn", h.id, "keepalive nullByte failed", err)
		}
		return
	}

	if client == nil {
		return
	}
	if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		slog.Warn("sshx", "conn", h.id, "keepalive transport failed", err)
		if h.manager != nil {
			h.manager.handleDisconnected(h, "连接已断开")
		}
	}
}

// handleDisconnected 统一处理连接关闭(主动断开或被动断线), 内部保证只发一次状态事件。
// h.closed 作为幂等守卫: 先置位再收尾, 输出泵/保活/主动断开多路并发调用也只会生效一次。
func (m *ConnManager) handleDisconnected(h *ConnHandle, reason string) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	select {
	case <-h.done:
	default:
		close(h.done)
	}
	if h.keepAliveStop != nil {
		close(h.keepAliveStop)
		h.keepAliveStop = nil
	}
	sess := h.sess
	client := h.client
	h.sess = nil
	h.stdin = nil
	h.client = nil
	h.mu.Unlock()

	if sess != nil {
		_ = sess.Close()
	}
	if client != nil {
		_ = client.Close()
	}
	h.closeSFTP()
	// 只移除自己持有的 handle, 防止旧连接的延迟回调把新重连的 handle 误删。
	m.mu.Lock()
	if m.conns[h.id] == h {
		delete(m.conns, h.id)
	}
	m.mu.Unlock()
	m.emitStatus(h, model.StatusDisconnected, reason)
}

func (m *ConnManager) dial(connID string, req ConnectRequest) (*ssh.Client, error) {
	clientVersion := req.ClientVersion
	if clientVersion == "" {
		clientVersion = "SSH-2.0-TermLink_0.1"
	}
	cfg := &ssh.ClientConfig{
		User:            req.Username,
		Auth:            m.authMethods(req, connID),
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // TODO(M10): known_hosts 校验
		Timeout:         reqTimeout(req),
		ClientVersion:   clientVersion,
	}
	addr := fmt.Sprintf("%s:%d", req.Host, req.Port)
	return ssh.Dial("tcp", addr, cfg)
}

// OpenShell 在连接上开启交互 shell(幂等)。
func (m *ConnManager) OpenShell(connID string, cols, rows int) error {
	h := m.get(connID)
	if h == nil {
		return errors.New("sshx: 连接不存在")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sess != nil {
		if cols > 0 && rows > 0 {
			_ = h.sess.WindowChange(rows, cols)
		}
		return nil
	}
	if h.client == nil {
		return errors.New("sshx: 尚未建立连接")
	}
	sess, err := h.client.NewSession()
	if err != nil {
		return err
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sess.Close()
		return err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return err
	}
	if err := sess.Shell(); err != nil {
		_ = sess.Close()
		return err
	}
	h.sess = sess
	h.stdin = stdin
	// 输出泵: 读取远端输出并推送事件; 读取结束视为被动断线, 统一走 handleDisconnected 收尾。
	go func() {
		defer func() {
			if h.manager != nil {
				h.manager.handleDisconnected(h, "会话已停止")
			}
		}()
		buf := make([]byte, 8192)
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				payload := append([]byte(nil), buf[:n]...)
				if h.emitter != nil {
					h.emitter.Emit(events.SshData, events.TerminalDataPayload{
						ConnectionID: h.id, SessionID: h.sessionID, Data: payload,
					})
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	// shell 与 stdin 已就绪, 通知前端按顺序执行登录脚本。
	if h.emitter != nil {
		h.emitter.Emit(events.SshShellReady, events.SshShellReadyPayload{
			ConnectionID: h.id, SessionID: h.sessionID,
		})
	}
	return nil
}

// Write 写入标准输入。
func (m *ConnManager) Write(connID string, data []byte) error {
	h := m.get(connID)
	if h == nil {
		return errors.New("sshx: 连接不存在")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stdin == nil {
		return errors.New("sshx: 会话尚未开启")
	}
	_, err := h.stdin.Write(data)
	return err
}

// Resize 更新远端终端尺寸。
func (m *ConnManager) Resize(connID string, cols, rows int) error {
	h := m.get(connID)
	if h == nil {
		return errors.New("sshx: 连接不存在")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sess == nil {
		return nil
	}
	return h.sess.WindowChange(rows, cols)
}

// Disconnect 主动关闭连接, 复用统一断线收尾(停止保活/关闭 client/移除 handle/发事件)。
func (m *ConnManager) Disconnect(connID string) {
	h := m.get(connID)
	if h == nil {
		return
	}
	m.handleDisconnected(h, "已断开")
}

// ExecOutput 在已连接客户端上执行一次命令并返回组合输出(监控等复用)。
func (m *ConnManager) ExecOutput(connID, command string) (string, error) {
	h := m.get(connID)
	if h == nil {
		return "", errors.New("sshx: 连接不存在")
	}
	h.mu.Lock()
	client := h.client
	h.mu.Unlock()
	if client == nil {
		return "", errors.New("sshx: 尚未建立连接")
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	out, err := sess.CombinedOutput(command)
	if err != nil && len(out) == 0 {
		return "", fmt.Errorf("sshx exec: %w", err)
	}
	return string(out), nil
}

// ConnectSftpOnly 同步建立连接但不开启 shell, 供"独立 SFTP 会话"使用。
// 认证期间 keyboard-interactive 提示仍会发事件(前端可应答)。
func (m *ConnManager) ConnectSftpOnly(connID, sessionID string, req ConnectRequest) error {
	if old := m.get(connID); old != nil {
		m.handleDisconnected(old, "会话已重新连接")
	}
	h := &ConnHandle{
		id:        connID,
		sessionID: sessionID,
		done:      make(chan struct{}),
		emitter:   m.emitter,
		manager:   m,
	}
	m.emitStatus(h, model.StatusConnecting, "正在连接 "+req.Host)
	client, err := m.dial(connID, req)
	if err != nil {
		m.emitStatus(h, model.StatusError, err.Error())
		return err
	}
	h.mu.Lock()
	h.client = client
	h.mu.Unlock()
	m.startKeepAlive(h, req)
	m.mu.Lock()
	m.conns[connID] = h
	m.mu.Unlock()
	m.emitStatus(h, model.StatusConnected, "已连接(SFTP)")
	return nil
}

// ClientBySession 按会话(记录) id 返回其已建立的 SSH 客户端(隧道/复用用)。
func (m *ConnManager) ClientBySession(sessionID string) *ssh.Client {
	if sessionID == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, h := range m.conns {
		if h.sessionID != sessionID {
			continue
		}
		h.mu.Lock()
		c := h.client
		h.mu.Unlock()
		return c
	}
	return nil
}

// Active 返回活跃连接 id 列表。
func (m *ConnManager) Active() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.conns))
	for id := range m.conns {
		out = append(out, id)
	}
	return out
}

func (m *ConnManager) get(id string) *ConnHandle {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.conns[id]
}

func (m *ConnManager) remove(id string) {
	m.mu.Lock()
	delete(m.conns, id)
	m.mu.Unlock()
}

func (m *ConnManager) emitStatus(h *ConnHandle, status, msg string) {
	if m.emitter == nil {
		return
	}
	m.emitter.Emit(events.SshStatus, events.SshStatusPayload{
		ConnectionID: h.id, SessionID: h.sessionID, Status: status, Message: msg,
	})
	slog.Info("sshx", "conn", h.id, "status", status, "msg", msg)
}
