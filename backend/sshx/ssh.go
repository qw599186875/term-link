// Package sshx 提供 SSH/SFTP 连接管理、事件推送与认证交互。
package sshx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"termlink/backend/events"
	"termlink/backend/model"
)

// ConnectRequest 连接入参(与前端 bridge 对齐)。
type ConnectRequest struct {
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Username        string `json:"username"`
	AuthMethod      string `json:"authMethod"` // password | publickey | keyboard-interactive
	Password        string `json:"password,omitempty"`
	PrivateKey      string `json:"privateKey,omitempty"`
	Passphrase      string `json:"passphrase,omitempty"`
	TimeoutSecs     int    `json:"timeoutSecs"`
	KeepAliveSecs   int    `json:"keepAliveSecs"`
	KeepAliveMethod string `json:"keepAliveMethod,omitempty"` // transport(协议层) | nullByte(发送空字符), 空=默认协议层
	// KeepAliveIdle 空闲连接保活: 空闲时每 5 分钟执行一次 cat 命令, 避免被服务器因空闲断开。
	KeepAliveIdle bool `json:"keepAliveIdle,omitempty"`
	// VerifyHostKey 是否校验服务器主机密钥(known_hosts TOFU); 由全局设置下发, 默认 false 表示跳过校验。
	VerifyHostKey  bool     `json:"verifyHostKey,omitempty"`
	ProxySessionID string   `json:"proxySessionId,omitempty"` // M8 跳板复用(单代理)
	ProxyChain     []string `json:"proxyChain,omitempty"`     // 多级代理会话 id(从外到内), 仅 SSH/SFTP
	ClientVersion  string   `json:"clientVersion,omitempty"`

	// 提权配置: 登录后按方式切换到高权限账号。sudo 覆盖终端/监控/SFTP, su 仅终端。
	ElevateEnabled  bool   `json:"elevateEnabled,omitempty"`
	ElevateMode     string `json:"elevateMode,omitempty"` // sudo | su
	ElevateUser     string `json:"elevateUser,omitempty"` // 目标用户, 空=root
	ElevatePassword string `json:"elevatePassword,omitempty"`
	ElevateTerminal bool   `json:"elevateTerminal,omitempty"`
	ElevateMonitor  bool   `json:"elevateMonitor,omitempty"`
	ElevateSftp     bool   `json:"elevateSftp,omitempty"`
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
	// keepAliveIdle 空闲连接保活开关: 空闲时在独立会话执行 cat 命令。
	keepAliveIdle bool
	// lastActivity 最近一次交互活动时间(连接建立/用户输入/终端输出/空闲 cat 成功), 用于空闲保活判定。
	lastActivity time.Time
	manager      *ConnManager

	emitter events.Emitter

	// 提权状态(连接建立时由 ConnectRequest 复制)。
	elevMode     string
	elevUser     string
	elevPassword string
	elevTerminal bool
	elevMonitor  bool
	elevSftp     bool
	// su 提权: 输出观察通道, 输出泵匹配到 Password 提示时通知, 避免定时盲写密码。
	suMu   sync.Mutex
	suWait *suWatch
	// 特权 SFTP 的独立会话(通过 sudo 启动 sftp-server), 关闭连接时需一并释放。
	sftpSess *ssh.Session
	// sftpElevErr 上次提权 SFTP 失败原因(前端用于提示“当前为普通权限”)。
	sftpElevErr string

	// uid/gid → 用户名/组名缓存(首次列目录时通过 getent 拉取, 失败回退数字)。
	uidNames map[uint32]string
	gidNames map[uint32]string
}

// ConnManager 管理全部 SSH 连接与键盘交互请求。
// errProxySessionNotConnected 跳板会话未连接且无自动连接回调时的统一错误。
var errProxySessionNotConnected = errors.New("跳板会话未连接: 请先打开承载跳板的 SSH 会话")

type ConnManager struct {
	mu      sync.RWMutex
	conns   map[string]*ConnHandle
	emitter events.Emitter

	// proxyResolver 按会话 id 解析代理客户端(已连接复用或未连接时自动后台连接)。
	// 由 app 层注入(它持有 store 可重建连接配置); nil 时多级代理退化为仅复用已连接会话。
	proxyResolver func(sessionID string) (*ssh.Client, error)

	// known_hosts 校验: 文件路径 + 写入串行化 + 待确认主机密钥(按连接 id)。
	knownHostsPath string
	knownHostsMu   sync.Mutex
	pendingMu      sync.Mutex
	pending        map[string]pendingHostKey

	authMu  sync.Mutex
	authID  int
	authReq map[string]chan *AuthAnswers
}

// NewConnManager 创建连接管理器; dataDir 用于存放 known_hosts。
// 文件创建失败只记录告警, 连接时会以明确错误拒绝(失败关闭, 不静默信任)。
func NewConnManager(emitter events.Emitter, dataDir string) *ConnManager {
	path := knownHostsPath(dataDir)
	if err := ensureKnownHosts(path); err != nil {
		slog.Warn("sshx: 初始化 known_hosts 失败, SSH 连接将被拒绝", "path", path, "err", err)
	}
	return &ConnManager{
		conns:          make(map[string]*ConnHandle),
		emitter:        emitter,
		knownHostsPath: path,
		pending:        make(map[string]pendingHostKey),
		authReq:        make(map[string]chan *AuthAnswers),
	}
}

func reqTimeout(req ConnectRequest) time.Duration {
	if req.TimeoutSecs > 0 {
		return time.Duration(req.TimeoutSecs) * time.Second
	}
	return 10 * time.Second
}

// authMethods 组装认证方式; 必要凭据缺失时直接返回错误, 不再静默退化为“无认证方式”。
func (m *ConnManager) authMethods(req ConnectRequest, connID string) ([]ssh.AuthMethod, error) {
	return m.authMethodsWith(req, func(name, instruction string, questions []string, echos []bool) ([]string, error) {
		ans := m.registerAuthPrompt(connID, questions, echos)
		if ans == nil {
			return nil, errors.New("sshx: 认证输入超时")
		}
		if len(ans.Answers) != len(questions) {
			return nil, errors.New("sshx: 认证答复数量不匹配")
		}
		return ans.Answers, nil
	})
}

// authMethodsWith 用指定交互回调组装认证方式(连接测试可传入“不支持交互”的回调)。
func (m *ConnManager) authMethodsWith(req ConnectRequest, promptFn ssh.KeyboardInteractiveChallenge) ([]ssh.AuthMethod, error) {
	var out []ssh.AuthMethod
	switch req.AuthMethod {
	case "password":
		if strings.TrimSpace(req.Password) == "" {
			return nil, errors.New("未配置登录密码: 请在连接时输入, 或在会话/全局设置中选择密码凭据")
		}
		out = append(out, ssh.Password(req.Password))
		// 服务器可能走 keyboard-interactive(如堡垒机 OTP)
		out = append(out, ssh.KeyboardInteractive(promptFn))
	case "publickey":
		key, err := parsePrivateKey(req.PrivateKey, req.Passphrase)
		if err != nil {
			return nil, fmt.Errorf("私钥不可用: %w", err)
		}
		out = append(out, ssh.PublicKeys(key))
		out = append(out, ssh.KeyboardInteractive(promptFn))
	case "keyboard-interactive":
		out = append(out, ssh.KeyboardInteractive(promptFn))
	default:
		if strings.TrimSpace(req.Password) == "" {
			return nil, errors.New("未配置登录凭据: 请在连接时输入密码, 或选择密码/私钥认证")
		}
		out = append(out, ssh.Password(req.Password))
		out = append(out, ssh.KeyboardInteractive(promptFn))
	}
	return out, nil
}

// parsePrivateKey 解析私钥。入参既可以是 PEM 文本, 也可以是本地私钥文件路径
// (界面允许填写路径); 未包含 PEM 头时按路径读取文件内容。
func parsePrivateKey(pem, passphrase string) (ssh.Signer, error) {
	raw := strings.TrimSpace(pem)
	if raw == "" {
		return nil, errors.New("sshx: 私钥为空")
	}
	// 包含 PEM/OPENSSH 头说明是内容本身, 否则按本地文件路径读取
	if !strings.Contains(raw, "-----BEGIN") {
		data, err := os.ReadFile(raw)
		if err != nil {
			return nil, fmt.Errorf("sshx: 读取私钥文件失败: %w", err)
		}
		pem = string(data)
	} else {
		pem = raw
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
	copyElevation(h, req)
	m.mu.Lock()
	m.conns[connID] = h
	m.mu.Unlock()

	go func() {
		m.emitStatus(h, model.StatusConnecting, "正在连接 "+req.Host)
		client, err := m.dial(h, req)
		if err != nil {
			m.emitConnectError(h, err)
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
		m.emitProgress(h, "connected", "连接已建立, 等待打开交互终端…", true)
		m.emitStatus(h, model.StatusConnected, "已连接")
	}()
}

// 空闲连接保活参数: 空闲达到 5 分钟后执行一次 cat 命令, 此后保持每 5 分钟一次。
const (
	idleKeepAliveAfter = 5 * time.Minute
	idleKeepAliveCheck = 15 * time.Second
	idleCatCommand     = "cat /dev/null"
	idleCatTimeout     = 10 * time.Second
)

// startKeepAlive 为连接启动唯一的保活 goroutine:
//   - keepAliveSecs>0 时按间隔做协议层/空字符保活探测;
//   - keepAliveIdle=true 时空闲(默认 5 分钟)在独立会话执行一次 cat 命令, 防止服务器空闲断开。
//
// 每个连接只创建一个 goroutine, 退出路径统一由 handleDisconnected 关闭 keepAliveStop。
func (m *ConnManager) startKeepAlive(h *ConnHandle, req ConnectRequest) {
	secs := req.KeepAliveSecs
	idle := req.KeepAliveIdle
	if secs <= 0 && !idle {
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
	h.keepAliveIdle = idle
	if h.lastActivity.IsZero() {
		h.lastActivity = time.Now()
	}
	h.keepAliveStop = stopCh
	h.mu.Unlock()

	go func() {
		// 按需创建定时器: nil channel 在 select 中永久阻塞, 不会触发无关分支。
		var ticker *time.Ticker
		var tickC <-chan time.Time
		if secs > 0 {
			ticker = time.NewTicker(time.Duration(secs) * time.Second)
			defer ticker.Stop()
			tickC = ticker.C
		}
		var idleTicker *time.Ticker
		var idleC <-chan time.Time
		if idle {
			idleTicker = time.NewTicker(idleKeepAliveCheck)
			defer idleTicker.Stop()
			idleC = idleTicker.C
		}
		for {
			select {
			case <-tickC:
				sendKeepAliveOnce(h)
			case <-idleC:
				if h.idleKeepAliveDue(time.Now()) {
					sendIdleCat(h)
				}
			case <-stopCh:
				return
			case <-h.done:
				return
			}
		}
	}()
}

// idleThresholdReached 判断是否到达空闲保活触发条件(last 为零值视为未初始化, 不触发)。
func idleThresholdReached(last, now time.Time, after time.Duration) bool {
	if last.IsZero() {
		return false
	}
	return now.Sub(last) >= after
}

// idleKeepAliveDue 读取最近活动时间并判断是否已空闲达到触发时长。
func (h *ConnHandle) idleKeepAliveDue(now time.Time) bool {
	h.mu.Lock()
	last := h.lastActivity
	h.mu.Unlock()
	return idleThresholdReached(last, now, idleKeepAliveAfter)
}

// touchActivity 记录一次交互活动, 空闲保活重新计时。
func (h *ConnHandle) touchActivity() {
	h.mu.Lock()
	h.lastActivity = time.Now()
	h.mu.Unlock()
}

// sendIdleCat 空闲保活: 在独立会话通道执行一次 cat 命令, 产生会话层活动。
// 不写入交互 shell 的 stdin(避免污染当前输入); 失败只记调试日志, 由常规保活探测/网络 IO 判定断线。
func sendIdleCat(h *ConnHandle) {
	h.mu.Lock()
	client := h.client
	closed := h.closed
	h.mu.Unlock()
	if client == nil || closed {
		return
	}
	sess, err := client.NewSession()
	if err != nil {
		slog.Debug("sshx", "conn", h.id, "idle keepalive cat session unavailable", err)
		return
	}
	done := make(chan error, 1)
	go func() { done <- sess.Run(idleCatCommand) }()
	select {
	case err := <-done:
		if err != nil {
			slog.Debug("sshx", "conn", h.id, "idle keepalive cat failed", err)
		} else {
			slog.Debug("sshx", "conn", h.id, "msg", "idle keepalive cat sent")
			// 执行成功后重置计时: 空闲期间恰好每 5 分钟执行一次
			h.touchActivity()
		}
	case <-time.After(idleCatTimeout):
		slog.Debug("sshx", "conn", h.id, "msg", "idle keepalive cat timeout")
	}
	_ = sess.Close()
}

// sendKeepAliveOnce 执行一次保活。
// 两种方式都会先做协议层探测(keepalive@openssh.com, 要求应答): 收到应答才算对端存活,
// 探测返回错误即判定断线。nullByte 改为开关一个空 session 通道, 产生会话层流量,
// 但绝不写交互 shell 的 stdin(避免 ^@ 污染 vi/top/su 密码输入)。
// IO 一律在 h.mu 之外执行, 避免远端窗口耗尽时阻塞键盘输入与断线收口。
func sendKeepAliveOnce(h *ConnHandle) {
	h.mu.Lock()
	method := h.keepAliveMethod
	client := h.client
	h.mu.Unlock()

	if client == nil {
		return
	}
	// 协议层探测: err 非空表示连接已不可用; ok=false 仅代表服务端不支持该请求, 不算断线。
	if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		slog.Warn("sshx", "conn", h.id, "keepalive probe failed", err)
		if h.manager != nil {
			h.manager.handleDisconnected(h, "保活探测失败")
		}
		return
	}
	// 会话层探测: 打开并立即关闭空通道; 服务端限制通道数时只记录, 不判定断线。
	if method != model.KeepAliveNullByte {
		return
	}
	if ch, _, err := client.OpenChannel("session", nil); err != nil {
		slog.Debug("sshx", "conn", h.id, "keepalive session channel unavailable", err)
		return
	} else {
		_ = ch.Close()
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

func (m *ConnManager) dial(h *ConnHandle, req ConnectRequest) (*ssh.Client, error) {
	connID := h.id
	clientVersion := req.ClientVersion
	if clientVersion == "" {
		clientVersion = "SSH-2.0-TermLink_0.1"
	}
	// 主机密钥校验由全局设置控制: 默认跳过, 开启后走 known_hosts TOFU 流程。
	hostKeyCb := ssh.InsecureIgnoreHostKey()
	if req.VerifyHostKey {
		hostKeyCb = m.hostKeyCallback(connID)
	}
	addr := net.JoinHostPort(req.Host, strconv.Itoa(req.Port))
	m.emitProgress(h, "auth", "检查登录凭据: "+req.Username+"@"+addr+" · 认证方式 "+authMethodLabel(req.AuthMethod), true)
	auth, err := m.authMethods(req, connID)
	if err != nil {
		m.emitProgress(h, "auth", "登录凭据不可用: "+err.Error(), false)
		return nil, err
	}
	cfg := &ssh.ClientConfig{
		User:            req.Username,
		Auth:            auth,
		HostKeyCallback: hostKeyCb,
		Timeout:         reqTimeout(req),
		ClientVersion:   clientVersion,
	}
	// 代理链: ProxyChain 从最外层到最内层, 最后一级离目标最近; 未配置时回退单代理 ProxySessionID。
	if proxyID := innermostProxy(req); proxyID != "" {
		m.emitProgress(h, "proxy", "经跳板会话拨号 "+addr+" 并建立 SSH 握手…", true)
		c, err := m.dialViaProxy(req, proxyID, addr, cfg)
		if err != nil {
			m.emitProgress(h, "proxy", "经跳板连接失败("+addr+"): "+err.Error(), false)
			return nil, err
		}
		m.emitProgress(h, "handshake", "SSH 握手与认证成功("+addr+")", true)
		return c, nil
	}
	m.emitProgress(h, "tcp", "建立 TCP 连接 "+addr+" …", true)
	c, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		reason := "连接失败(" + addr + "): " + err.Error()
		if authFailureReason(err) != "" {
			reason = "SSH 认证失败(" + addr + "): " + err.Error()
		}
		m.emitProgress(h, "tcp", reason, false)
		return nil, err
	}
	m.emitProgress(h, "handshake", "SSH 握手与认证成功("+addr+")", true)
	return c, nil
}

// authMethodLabel 认证方式显示名(进度日志用)。
func authMethodLabel(method string) string {
	switch method {
	case "password":
		return "密码"
	case "publickey":
		return "公钥"
	case "keyboard-interactive":
		return "键盘交互"
	default:
		return method
	}
}

// authFailureReason 判断连接错误是否属于认证失败(缺少凭据/私钥不可用/密码错误等), 命中返回原因, 否则空串。
// 前端据此在认证失败时弹出密码输入框引导重新输入或切换账号。
func authFailureReason(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	keywords := []string{
		"unable to authenticate",
		"no supported methods remain",
		"authentication failed",
		"未配置登录密码",
		"私钥不可用",
		"未配置登录凭据",
	}
	for _, kw := range keywords {
		if strings.Contains(msg, kw) {
			return msg
		}
	}
	return ""
}

// innermostProxy 返回离目标最近的代理会话 id: 多级链取最后一级, 否则单代理。
func innermostProxy(req ConnectRequest) string {
	if len(req.ProxyChain) > 0 {
		return req.ProxyChain[len(req.ProxyChain)-1]
	}
	return req.ProxySessionID
}

// dialViaProxy 经跳板会话拨号目标主机(复用已连接会话, 未连接时由 resolver 自动后台连接)。
// 多级代理的每一级会话自身配置上游代理, resolver 递归即可, 这里只需最内层代理。
func (m *ConnManager) dialViaProxy(req ConnectRequest, proxyID, addr string, cfg *ssh.ClientConfig) (*ssh.Client, error) {
	proxy, err := m.resolveProxyClient(proxyID)
	if err != nil {
		return nil, err
	}
	raw, err := proxy.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("经跳板连接 %s 失败: %w", addr, err)
	}
	timeout := reqTimeout(req)
	_ = raw.SetDeadline(time.Now().Add(timeout))
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("目标 SSH 握手失败(%s): %w", addr, err)
	}
	_ = raw.SetDeadline(time.Time{})
	return ssh.NewClient(conn, chans, reqs), nil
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
				// 终端有输出视为交互活动, 重置空闲保活计时
				h.touchActivity()
				payload := append([]byte(nil), buf[:n]...)
				// su 提权等待密码提示: 先观察再转发, 不改变终端输出内容。
				h.notifyOutput(payload)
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
	m.emitProgress(h, "ready", "交互终端已就绪", true)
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
	if h.stdin == nil {
		h.mu.Unlock()
		return errors.New("sshx: 会话尚未开启")
	}
	_, err := h.stdin.Write(data)
	if err == nil {
		// 用户有输入视为交互活动, 重置空闲保活计时
		h.lastActivity = time.Now()
	}
	h.mu.Unlock()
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

// Client 返回已连接的底层 SSH 客户端, 供 docker exec/logs 流式会话复用同一连接。
// 不暴露给前端, 调用方只应在已连接状态下创建临时 session channel。
func (m *ConnManager) Client(connID string) (*ssh.Client, error) {
	h := m.get(connID)
	if h == nil {
		return nil, errors.New("sshx: 连接不存在")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.client == nil {
		return nil, errors.New("sshx: 尚未建立连接")
	}
	return h.client, nil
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
// 开启 sudo 监控提权时自动以 sudo 执行, 密码经 stdin 传入, 不出现在命令行。
// 注意: 退出码非 0 但有输出时仍返回 nil 错误(兼容只关心文本的调用方);
// 需要区分成功/失败请用 ExecOutputChecked。
func (m *ConnManager) ExecOutput(connID, command string) (string, error) {
	return m.execOutput(connID, command, false)
}

// ExecOutputChecked 同 ExecOutput, 但远端命令退出码非 0 时返回错误(错误信息含输出文本),
// 用于 docker/systemctl 等需要区分「命令失败」与「正常输出」的场景。
func (m *ConnManager) ExecOutputChecked(connID, command string) (string, error) {
	return m.execOutput(connID, command, true)
}

// ExecContext 在已连接客户端上执行一次命令, ctx 取消时关闭会话中断命令。
// 用于目录压缩/解包等可能耗时较长的远端操作(暂停/取消时可及时止损)。
func (m *ConnManager) ExecContext(ctx context.Context, connID, command string) (string, error) {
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
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = sess.Signal(ssh.SIGKILL)
			_ = sess.Close()
		case <-done:
		}
	}()
	out, err := sess.CombinedOutput(command)
	close(done)
	if err != nil {
		if ctx.Err() != nil {
			return string(out), ctx.Err()
		}
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return string(out), errors.New(msg)
		}
		return "", fmt.Errorf("sshx exec: %w", err)
	}
	return string(out), nil
}

// execOutput strict=true 时对非零退出码返回错误。
func (m *ConnManager) execOutput(connID, command string, strict bool) (string, error) {
	h := m.get(connID)
	if h == nil {
		return "", errors.New("sshx: 连接不存在")
	}
	if h.elevMonitor && h.elevMode == modeSudo {
		return m.execSudoOutput(h, command, true, strict)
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
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			if strict {
				return string(out), errors.New(msg)
			}
			return string(out), nil
		}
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
	copyElevation(h, req)
	m.emitStatus(h, model.StatusConnecting, "正在连接 "+req.Host)
	client, err := m.dial(h, req)
	if err != nil {
		m.emitConnectError(h, err)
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

// SetProxyResolver 注入代理会话解析器(由 app 层提供, 支持未连接时自动后台连接)。
// 多级代理与「代理自动连接」依赖此回调; 不注入时仅复用已连接会话。
func (m *ConnManager) SetProxyResolver(fn func(sessionID string) (*ssh.Client, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proxyResolver = fn
}

// resolveProxyClient 解析代理会话客户端: 先复用已连接, 否则委托 resolver 自动连接。
func (m *ConnManager) resolveProxyClient(sessionID string) (*ssh.Client, error) {
	if c := m.ClientBySession(sessionID); c != nil {
		return c, nil
	}
	m.mu.RLock()
	resolver := m.proxyResolver
	m.mu.RUnlock()
	if resolver == nil {
		return nil, errProxySessionNotConnected
	}
	return resolver(sessionID)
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
	payload := events.SshStatusPayload{
		ConnectionID: h.id, SessionID: h.sessionID, Status: status, Message: msg,
	}
	// 断开/失败是终态, 每个连接只会发送一次; 在此记录断开时间供前端展示。
	if status == model.StatusDisconnected || status == model.StatusError {
		payload.DisconnectedAt = time.Now().Format(time.RFC3339)
	}
	m.emitter.Emit(events.SshStatus, payload)
	slog.Info("sshx", "conn", h.id, "status", status, "msg", msg)
}

// emitProgress 推送连接/提权阶段进度(前端遮罩日志逐行展示, 便于排查卡点)。
func (m *ConnManager) emitProgress(h *ConnHandle, stage, msg string, ok bool) {
	if h == nil || m.emitter == nil {
		return
	}
	m.emitter.Emit(events.SshProgress, events.SshProgressPayload{
		ConnectionID: h.id,
		SessionID:    h.sessionID,
		Stage:        stage,
		Message:      msg,
		OK:           ok,
	})
}

// emitConnectError 推送连接失败事件; 主机密钥问题附加指纹, 供前端弹窗确认。
// 与 emitStatus 的区别: 失败事件必须携带 host key 元信息, 否则前端无法区分普通网络错误。
func (m *ConnManager) emitConnectError(h *ConnHandle, err error) {
	if m.emitter == nil {
		return
	}
	payload := events.SshStatusPayload{
		ConnectionID:   h.id,
		SessionID:      h.sessionID,
		Status:         model.StatusError,
		Message:        err.Error(),
		DisconnectedAt: time.Now().Format(time.RFC3339),
	}
	var hke *HostKeyError
	if errors.As(err, &hke) {
		payload.HostKeyHost = hke.Host
		payload.HostKeyFingerprint = hke.Fingerprint
		payload.HostKeyType = hke.KeyType
		payload.HostKeyChanged = hke.Changed
	} else if authFailureReason(err) != "" {
		// 认证阶段失败: 前端弹出密码输入框, 允许重新输入或切换账号。
		payload.AuthFailed = true
	}
	m.emitter.Emit(events.SshStatus, payload)
	slog.Warn("sshx", "conn", h.id, "status", model.StatusError, "msg", err.Error())
}
