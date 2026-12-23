package tunnelx

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"termlink/backend/execproxy"
	"termlink/backend/model"
)

// NormalizeForwardMode 规范化动态隧道转发模式:
// 空值按 direct 处理(兼容旧配置), exec/auto 保持, 未知值回落 auto。
func NormalizeForwardMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", model.ForwardModeDirect:
		return model.ForwardModeDirect
	case model.ForwardModeExec:
		return model.ForwardModeExec
	case model.ForwardModeAuto:
		return model.ForwardModeAuto
	default:
		return model.ForwardModeAuto
	}
}

// ValidateForwardMode 校验保存的转发模式: 允许留空(旧配置兼容)或 auto/direct/exec。
func ValidateForwardMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", model.ForwardModeDirect, model.ForwardModeExec, model.ForwardModeAuto:
		return nil
	default:
		return fmt.Errorf("不支持的转发模式 %q: 仅支持 auto / direct / exec", mode)
	}
}

// execDialer exec 兼容模式拨号器接口(便于测试注入桩实现)。
type execDialer interface {
	Prepare() (string, error)
	Dial(host string, port uint16) (net.Conn, error)
	Close()
}

// forwardDialer 动态隧道出站拨号器(屏蔽 direct-tcpip 与 exec 兼容模式差异)。
type forwardDialer interface {
	// Mode 当前实际承载模式: direct | exec。
	Mode() string
	// Backend exec 模式下的远端后端标识(python3/python/helper), direct 模式为空。
	Backend() string
	Dial(host string, port uint16) (net.Conn, error)
	Close()
}

// directForwardDialer 直接使用 SSH direct-tcpip 转发。
type directForwardDialer struct {
	dial func(host string, port uint16) (net.Conn, error)
}

func (d *directForwardDialer) Mode() string    { return model.ForwardModeDirect }
func (d *directForwardDialer) Backend() string { return "" }
func (d *directForwardDialer) Dial(host string, port uint16) (net.Conn, error) {
	return d.dial(host, port)
}
func (d *directForwardDialer) Close() {}

// execForwardDialer exec 兼容模式(单条 exec 通道多路复用多条 TCP 连接)。
type execForwardDialer struct {
	ed      execDialer
	backend string
}

func (d *execForwardDialer) Mode() string    { return model.ForwardModeExec }
func (d *execForwardDialer) Backend() string { return d.backend }
func (d *execForwardDialer) Dial(host string, port uint16) (net.Conn, error) {
	return d.ed.Dial(host, port)
}
func (d *execForwardDialer) Close() { d.ed.Close() }

// autoForwardDialer auto 模式拨号器: 优先 direct-tcpip; 若探测阶段或实际连接时
// 发现服务端禁止转发(Prohibited), 自动降级为 exec 兼容模式并固定使用。
type autoForwardDialer struct {
	mu       sync.Mutex
	direct   func(host string, port uint16) (net.Conn, error)
	newExec  func() execDialer
	onSwitch func(mode, backend string)
	ed       execDialer
	mode     string
	backend  string
}

// newAutoForwardDialer 创建 auto 拨号器(初始走 direct-tcpip)。
func newAutoForwardDialer(direct func(string, uint16) (net.Conn, error),
	newExec func() execDialer, onSwitch func(mode, backend string)) *autoForwardDialer {
	return newAutoForwardDialerWithExec(direct, newExec, onSwitch, nil, "")
}

// newAutoForwardDialerWithExec 创建 auto 拨号器; ed 非空时表示启动探测已判定需直接使用 exec。
func newAutoForwardDialerWithExec(direct func(string, uint16) (net.Conn, error),
	newExec func() execDialer, onSwitch func(mode, backend string), ed execDialer, backend string) *autoForwardDialer {
	d := &autoForwardDialer{
		direct:   direct,
		newExec:  newExec,
		onSwitch: onSwitch,
		ed:       ed,
		mode:     model.ForwardModeDirect,
		backend:  backend,
	}
	if ed != nil {
		d.mode = model.ForwardModeExec
	}
	return d
}

func (d *autoForwardDialer) Mode() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mode
}

func (d *autoForwardDialer) Backend() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.backend
}

// Dial 建立连接: 优先 direct-tcpip, 遇到服务端 Prohibited 拒绝时降级为 exec 并重试。
func (d *autoForwardDialer) Dial(host string, port uint16) (net.Conn, error) {
	d.mu.Lock()
	cur := d.ed
	d.mu.Unlock()
	if cur != nil {
		return cur.Dial(host, port)
	}
	conn, err := d.direct(host, port)
	if err == nil {
		return conn, nil
	}
	if !execproxy.IsForwardProhibited(err) {
		return nil, err
	}
	// direct-tcpip 被服务端策略拒绝: 自动降级为 exec 兼容模式, 后续连接固定走 exec。
	switched := false
	d.mu.Lock()
	if d.ed == nil {
		ed := d.newExec()
		backend, perr := ed.Prepare()
		if perr != nil {
			ed.Close()
			d.mu.Unlock()
			return nil, fmt.Errorf("服务器禁止 TCP 转发且 exec 兼容模式不可用: %w", perr)
		}
		d.ed = ed
		d.mode = model.ForwardModeExec
		d.backend = backend
		cur = ed
		switched = true
	} else {
		cur = d.ed
	}
	d.mu.Unlock()
	if switched && d.onSwitch != nil {
		d.onSwitch(model.ForwardModeExec, d.Backend())
	}
	return cur.Dial(host, port)
}

// Close 关闭降级后建立的 exec 兼容通道。
func (d *autoForwardDialer) Close() {
	d.mu.Lock()
	ed := d.ed
	d.mu.Unlock()
	if ed != nil {
		ed.Close()
	}
}

// forwardDeps 动态隧道拨号依赖(生产环境使用真实实现, 测试可注入桩)。
type forwardDeps struct {
	getClient  func() *ssh.Client
	directDial func(host string, port uint16) (net.Conn, error) // 空时按 getClient 走 direct-tcpip
	probe      func(client *ssh.Client) (bool, string)          // 空时用 execproxy.ProbeForwarding
	newExec    func(getClient func() *ssh.Client) execDialer    // 空时用 execproxy.NewDialer
}

// forwardDeps 构造当前运行态的动态隧道拨号依赖。
func (m *Manager) forwardDeps(st *runState) forwardDeps {
	return forwardDeps{getClient: func() *ssh.Client { return m.client(st) }}
}

// buildForwardDialer 按配置的转发模式构建动态隧道出站拨号器:
// direct 走 direct-tcpip; exec 强制 exec 兼容模式; auto 先探测再决定, 运行中也可降级。
// onSwitch 仅在 auto 运行中由 direct 降级为 exec 时回调。
func buildForwardDialer(mode string, client *ssh.Client, deps forwardDeps,
	onSwitch func(mode, backend string)) (forwardDialer, error) {
	if deps.getClient == nil {
		deps.getClient = func() *ssh.Client { return client }
	}
	if deps.probe == nil {
		deps.probe = execproxy.ProbeForwarding
	}
	if deps.newExec == nil {
		deps.newExec = func(getClient func() *ssh.Client) execDialer { return execproxy.NewDialer(getClient) }
	}
	direct := deps.directDial
	if direct == nil {
		getClient := deps.getClient
		direct = func(host string, port uint16) (net.Conn, error) {
			c := getClient()
			if c == nil {
				return nil, errors.New("承载隧道的 SSH 会话未连接")
			}
			return c.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
		}
	}
	switch NormalizeForwardMode(mode) {
	case model.ForwardModeDirect:
		return &directForwardDialer{dial: direct}, nil
	case model.ForwardModeExec:
		ed := deps.newExec(deps.getClient)
		backend, err := ed.Prepare()
		if err != nil {
			ed.Close()
			return nil, fmt.Errorf("exec 兼容模式启动失败: %w", err)
		}
		return &execForwardDialer{ed: ed, backend: backend}, nil
	default: // auto
		if client == nil {
			return nil, errors.New("承载隧道的 SSH 会话未连接")
		}
		allowed, msg := deps.probe(client)
		newExec := func() execDialer { return deps.newExec(deps.getClient) }
		if allowed {
			return newAutoForwardDialer(direct, newExec, onSwitch), nil
		}
		// 启动探测即被禁止: 直接启用 exec 兼容模式, 避免首条连接再失败一次。
		ed := newExec()
		backend, err := ed.Prepare()
		if err != nil {
			ed.Close()
			return nil, fmt.Errorf("检测到服务器禁止 TCP 转发(%s), 且 exec 兼容模式启动失败: %w", msg, err)
		}
		slog.Info("tunnel auto forward: 服务器禁止 TCP 转发, 直接启用 exec 兼容模式", "reason", msg, "backend", backend)
		return newAutoForwardDialerWithExec(direct, newExec, onSwitch, ed, backend), nil
	}
}
