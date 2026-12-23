package tunnelx

import (
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// stubConn 测试用最小 net.Conn(仅用于校验返回连接身份, 不进行真实读写)。
type stubConn struct {
	net.Conn
	id string
}

func (c *stubConn) Close() error { return nil }

// stubExecDialer 桩 exec 兼容模式拨号器, 记录 Prepare/Dial/Close 调用次数。
type stubExecDialer struct {
	backend    string
	prepareErr error
	dialErr    error
	prepareN   int
	dialN      int
	closeN     int
	lastHost   string
	lastPort   uint16
}

func (d *stubExecDialer) Prepare() (string, error) {
	d.prepareN++
	if d.prepareErr != nil {
		return "", d.prepareErr
	}
	return d.backend, nil
}

func (d *stubExecDialer) Dial(host string, port uint16) (net.Conn, error) {
	d.dialN++
	d.lastHost = host
	d.lastPort = port
	if d.dialErr != nil {
		return nil, d.dialErr
	}
	return &stubConn{id: "exec:" + host}, nil
}

func (d *stubExecDialer) Close() { d.closeN++ }

// stubForwardDialer 桩 forwardDialer(用于校验 dialByAction 路由与运行状态)。
type stubForwardDialer struct {
	mode       string
	backend    string
	dialedHost string
	dialedPort uint16
	dialN      int
	closed     bool
}

func (d *stubForwardDialer) Mode() string    { return d.mode }
func (d *stubForwardDialer) Backend() string { return d.backend }
func (d *stubForwardDialer) Dial(host string, port uint16) (net.Conn, error) {
	d.dialN++
	d.dialedHost = host
	d.dialedPort = port
	return &stubConn{id: "stub:" + host}, nil
}
func (d *stubForwardDialer) Close() { d.closed = true }

func prohibitedErr() error {
	return &ssh.OpenChannelError{Reason: ssh.Prohibited, Message: "administratively prohibited"}
}

func TestNormalizeAndValidateForwardMode(t *testing.T) {
	cases := map[string]string{
		"":         model.ForwardModeDirect,
		"direct":   model.ForwardModeDirect,
		" DIRECT ": model.ForwardModeDirect,
		"exec":     model.ForwardModeExec,
		"Exec":     model.ForwardModeExec,
		"auto":     model.ForwardModeAuto,
		" AUTO ":   model.ForwardModeAuto,
		"unknown":  model.ForwardModeAuto,
	}
	for in, want := range cases {
		if got := NormalizeForwardMode(in); got != want {
			t.Fatalf("NormalizeForwardMode(%q) = %q, want %q", in, got, want)
		}
	}
	for _, ok := range []string{"", "auto", "direct", "exec", " EXEC "} {
		if err := ValidateForwardMode(ok); err != nil {
			t.Fatalf("ValidateForwardMode(%q) 应通过, got %v", ok, err)
		}
	}
	if err := ValidateForwardMode("socks"); err == nil || !strings.Contains(err.Error(), "转发模式") {
		t.Fatalf("非法转发模式应报错, got %v", err)
	}
}

// TestBuildForwardDialerDirect direct 模式只走 direct-tcpip, 不探测也不启动 exec。
func TestBuildForwardDialerDirect(t *testing.T) {
	directN, probeN, execN := 0, 0, 0
	deps := forwardDeps{
		directDial: func(host string, port uint16) (net.Conn, error) {
			directN++
			return &stubConn{id: "direct"}, nil
		},
		probe: func(*ssh.Client) (bool, string) { probeN++; return true, "" },
		newExec: func(func() *ssh.Client) execDialer {
			execN++
			return &stubExecDialer{backend: "python3"}
		},
	}
	fd, err := buildForwardDialer("", &ssh.Client{}, deps, nil)
	if err != nil {
		t.Fatalf("direct 模式构建失败: %v", err)
	}
	if fd.Mode() != model.ForwardModeDirect || fd.Backend() != "" {
		t.Fatalf("direct 模式标识错误: mode=%q backend=%q", fd.Mode(), fd.Backend())
	}
	conn, err := fd.Dial("db.internal", 3306)
	if err != nil || conn == nil {
		t.Fatalf("direct 拨号失败: conn=%v err=%v", conn, err)
	}
	if directN != 1 || probeN != 0 || execN != 0 {
		t.Fatalf("direct 模式调用次数异常: direct=%d probe=%d exec=%d", directN, probeN, execN)
	}
	fd.Close()
}

// TestBuildForwardDialerExecForced exec 模式强制走 exec 兼容模式并预握手。
func TestBuildForwardDialerExecForced(t *testing.T) {
	stub := &stubExecDialer{backend: "python3"}
	directN := 0
	deps := forwardDeps{
		directDial: func(string, uint16) (net.Conn, error) { directN++; return nil, errors.New("不应直连") },
		probe:      func(*ssh.Client) (bool, string) { t.Fatal("exec 模式不应探测直连"); return true, "" },
		newExec: func(func() *ssh.Client) execDialer {
			return stub
		},
	}
	fd, err := buildForwardDialer("exec", &ssh.Client{}, deps, nil)
	if err != nil {
		t.Fatalf("exec 模式构建失败: %v", err)
	}
	if fd.Mode() != model.ForwardModeExec || fd.Backend() != "python3" {
		t.Fatalf("exec 模式标识错误: mode=%q backend=%q", fd.Mode(), fd.Backend())
	}
	if stub.prepareN != 1 {
		t.Fatalf("exec 模式应预握手一次, got %d", stub.prepareN)
	}
	conn, err := fd.Dial("db.internal", 3306)
	if err != nil || conn == nil {
		t.Fatalf("exec 拨号失败: conn=%v err=%v", conn, err)
	}
	if stub.dialN != 1 || stub.lastHost != "db.internal" || stub.lastPort != 3306 {
		t.Fatalf("exec 拨号参数异常: n=%d host=%q port=%d", stub.dialN, stub.lastHost, stub.lastPort)
	}
	if directN != 0 {
		t.Fatalf("exec 模式不应调用直连, direct=%d", directN)
	}
	fd.Close()
	if stub.closeN != 1 {
		t.Fatalf("关闭后应释放 exec 通道, close=%d", stub.closeN)
	}
}

// TestBuildForwardDialerExecPrepareFail exec 模式预握手失败应关闭并返回明确错误。
func TestBuildForwardDialerExecPrepareFail(t *testing.T) {
	stub := &stubExecDialer{prepareErr: errors.New("远端无可用 agent")}
	deps := forwardDeps{newExec: func(func() *ssh.Client) execDialer { return stub }}
	_, err := buildForwardDialer("exec", &ssh.Client{}, deps, nil)
	if err == nil || !strings.Contains(err.Error(), "exec 兼容模式启动失败") {
		t.Fatalf("应返回 exec 启动失败错误, got %v", err)
	}
	if stub.closeN != 1 {
		t.Fatalf("预握手失败应关闭通道, close=%d", stub.closeN)
	}
}

// TestBuildForwardDialerAutoStartsDirect auto 模式探测允许时先走 direct-tcpip。
func TestBuildForwardDialerAutoStartsDirect(t *testing.T) {
	probeN, execN := 0, 0
	deps := forwardDeps{
		directDial: func(string, uint16) (net.Conn, error) { return &stubConn{id: "direct"}, nil },
		probe: func(*ssh.Client) (bool, string) {
			probeN++
			return true, ""
		},
		newExec: func(func() *ssh.Client) execDialer { execN++; return &stubExecDialer{backend: "python3"} },
	}
	fd, err := buildForwardDialer("auto", &ssh.Client{}, deps, nil)
	if err != nil {
		t.Fatalf("auto 模式构建失败: %v", err)
	}
	if fd.Mode() != model.ForwardModeDirect || fd.Backend() != "" {
		t.Fatalf("auto 探测允许时应为 direct: mode=%q backend=%q", fd.Mode(), fd.Backend())
	}
	if probeN != 1 || execN != 0 {
		t.Fatalf("auto 探测调用异常: probe=%d exec=%d", probeN, execN)
	}
	if _, err := fd.Dial("db.internal", 3306); err != nil {
		t.Fatalf("auto 直连拨号失败: %v", err)
	}
}

// TestBuildForwardDialerAutoProbeProhibited auto 模式启动探测发现禁止转发时直接启用 exec。
func TestBuildForwardDialerAutoProbeProhibited(t *testing.T) {
	stub := &stubExecDialer{backend: "helper"}
	directN := 0
	deps := forwardDeps{
		directDial: func(string, uint16) (net.Conn, error) { directN++; return nil, errors.New("不应直连") },
		probe: func(*ssh.Client) (bool, string) {
			return false, "服务器禁止 TCP 转发(administratively prohibited)"
		},
		newExec: func(func() *ssh.Client) execDialer { return stub },
	}
	fd, err := buildForwardDialer("auto", &ssh.Client{}, deps, nil)
	if err != nil {
		t.Fatalf("auto 降级构建失败: %v", err)
	}
	if fd.Mode() != model.ForwardModeExec || fd.Backend() != "helper" {
		t.Fatalf("探测禁止后应直接为 exec: mode=%q backend=%q", fd.Mode(), fd.Backend())
	}
	if stub.prepareN != 1 {
		t.Fatalf("应完成 exec 预握手, prepare=%d", stub.prepareN)
	}
	if _, err := fd.Dial("db.internal", 3306); err != nil {
		t.Fatalf("exec 拨号失败: %v", err)
	}
	if directN != 0 {
		t.Fatalf("探测禁止后不应再尝试直连, direct=%d", directN)
	}
}

// TestBuildForwardDialerAutoProbeProhibitedExecFail 探测禁止且 exec 不可用时报错含原因。
func TestBuildForwardDialerAutoProbeProhibitedExecFail(t *testing.T) {
	stub := &stubExecDialer{prepareErr: errors.New("python 不存在")}
	deps := forwardDeps{
		probe: func(*ssh.Client) (bool, string) {
			return false, "服务器禁止 TCP 转发(administratively prohibited)"
		},
		newExec: func(func() *ssh.Client) execDialer { return stub },
	}
	_, err := buildForwardDialer("auto", &ssh.Client{}, deps, nil)
	if err == nil || !strings.Contains(err.Error(), "检测到服务器禁止 TCP 转发") || !strings.Contains(err.Error(), "exec 兼容模式启动失败") {
		t.Fatalf("应返回探测禁止且 exec 失败的组合错误, got %v", err)
	}
	if stub.closeN != 1 {
		t.Fatalf("失败后应关闭通道, close=%d", stub.closeN)
	}
}

// TestAutoForwardDialerDowngrade 运行中 direct-tcpip 被拒时自动降级为 exec 并只切换一次。
func TestAutoForwardDialerDowngrade(t *testing.T) {
	directN := 0
	stub := &stubExecDialer{backend: "python3"}
	deps := forwardDeps{
		directDial: func(host string, port uint16) (net.Conn, error) {
			directN++
			return nil, prohibitedErr()
		},
		probe: func(*ssh.Client) (bool, string) { return true, "" },
		newExec: func(func() *ssh.Client) execDialer {
			return stub
		},
	}
	var switchModes, switchBackends []string
	fd, err := buildForwardDialer("auto", &ssh.Client{}, deps, func(mode, backend string) {
		switchModes = append(switchModes, mode)
		switchBackends = append(switchBackends, backend)
	})
	if err != nil {
		t.Fatalf("auto 模式构建失败: %v", err)
	}
	if fd.Mode() != model.ForwardModeDirect {
		t.Fatalf("初始应为 direct, got %q", fd.Mode())
	}
	conn, err := fd.Dial("db.internal", 3306)
	if err != nil || conn == nil {
		t.Fatalf("降级后拨号应成功: conn=%v err=%v", conn, err)
	}
	if directN != 1 || stub.prepareN != 1 || stub.dialN != 1 {
		t.Fatalf("降级调用次数异常: direct=%d prepare=%d execDial=%d", directN, stub.prepareN, stub.dialN)
	}
	if fd.Mode() != model.ForwardModeExec || fd.Backend() != "python3" {
		t.Fatalf("降级后应标记 exec: mode=%q backend=%q", fd.Mode(), fd.Backend())
	}
	if len(switchModes) != 1 || switchModes[0] != model.ForwardModeExec || switchBackends[0] != "python3" {
		t.Fatalf("应回调一次降级事件, modes=%v backends=%v", switchModes, switchBackends)
	}
	// 后续连接固定走 exec, 不再尝试直连或重复握手。
	if _, err := fd.Dial("db.internal", 3306); err != nil {
		t.Fatalf("降级后第二次拨号失败: %v", err)
	}
	if directN != 1 || stub.prepareN != 1 || stub.dialN != 2 {
		t.Fatalf("降级后应固定走 exec: direct=%d prepare=%d execDial=%d", directN, stub.prepareN, stub.dialN)
	}
	if len(switchModes) != 1 {
		t.Fatalf("降级回调不应重复触发, got %d", len(switchModes))
	}
	fd.Close()
	if stub.closeN != 1 {
		t.Fatalf("关闭应释放 exec 通道, close=%d", stub.closeN)
	}
}

// TestAutoForwardDialerNonProhibitedError 非策略禁止错误不触发降级。
func TestAutoForwardDialerNonProhibitedError(t *testing.T) {
	execN := 0
	deps := forwardDeps{
		directDial: func(string, uint16) (net.Conn, error) {
			return nil, &ssh.OpenChannelError{Reason: ssh.ConnectionFailed, Message: "connect failed"}
		},
		probe: func(*ssh.Client) (bool, string) { return true, "" },
		newExec: func(func() *ssh.Client) execDialer {
			execN++
			return &stubExecDialer{backend: "python3"}
		},
	}
	fd, err := buildForwardDialer("auto", &ssh.Client{}, deps, nil)
	if err != nil {
		t.Fatalf("auto 模式构建失败: %v", err)
	}
	if _, err := fd.Dial("db.internal", 3306); err == nil {
		t.Fatal("目标不可达时应返回错误")
	}
	if execN != 0 || fd.Mode() != model.ForwardModeDirect {
		t.Fatalf("非禁止错误不应降级: execN=%d mode=%q", execN, fd.Mode())
	}
}

// TestAutoForwardDialerDowngradeExecFail 运行中降级但 exec 不可用时应返回明确错误。
func TestAutoForwardDialerDowngradeExecFail(t *testing.T) {
	stub := &stubExecDialer{prepareErr: errors.New("无远端代理")}
	deps := forwardDeps{
		directDial: func(string, uint16) (net.Conn, error) { return nil, prohibitedErr() },
		probe:      func(*ssh.Client) (bool, string) { return true, "" },
		newExec:    func(func() *ssh.Client) execDialer { return stub },
	}
	fd, err := buildForwardDialer("auto", &ssh.Client{}, deps, nil)
	if err != nil {
		t.Fatalf("auto 模式构建失败: %v", err)
	}
	_, err = fd.Dial("db.internal", 3306)
	if err == nil || !strings.Contains(err.Error(), "exec 兼容模式不可用") {
		t.Fatalf("应返回 exec 不可用错误, got %v", err)
	}
	if fd.Mode() != model.ForwardModeDirect {
		t.Fatalf("降级失败不应改变实际模式, got %q", fd.Mode())
	}
	if stub.closeN != 1 {
		t.Fatalf("降级失败应关闭通道, close=%d", stub.closeN)
	}
}

// TestDialByActionUsesForwardDialer 动态隧道 proxy 动作应走已登记的拨号器。
func TestDialByActionUsesForwardDialer(t *testing.T) {
	m := NewManager(func(string) *ssh.Client { return &ssh.Client{} })
	cfg := model.TunnelConfig{ID: "t1", TunnelType: model.TunnelDynamic, SSHSessionID: "s1"}
	st := installRun(m, cfg)
	stub := &stubForwardDialer{mode: model.ForwardModeExec, backend: "python3"}
	st.setForward(stub)
	if mode, backend := st.forwardState(); mode != model.ForwardModeExec || backend != "python3" {
		t.Fatalf("运行态应记录实际模式, got mode=%q backend=%q", mode, backend)
	}

	conn, err := m.dialByAction(st, actionProxy, "db.internal", 3306)
	if err != nil || conn == nil {
		t.Fatalf("动态隧道 proxy 动作拨号失败: conn=%v err=%v", conn, err)
	}
	if stub.dialN != 1 || stub.dialedHost != "db.internal" || stub.dialedPort != 3306 {
		t.Fatalf("应经动态隧道拨号器转发: n=%d host=%q port=%d", stub.dialN, stub.dialedHost, stub.dialedPort)
	}

	// States 应回显实际承载模式与后端。
	out := m.States()
	if len(out) != 1 || out[0].ForwardMode != model.ForwardModeExec || out[0].ForwardBackend != "python3" {
		t.Fatalf("States 应包含实际模式, got %+v", out)
	}

	// 清理后应清空拨号器与实际模式记录。
	st.clearForward()
	if st.getForward() != nil {
		t.Fatal("clearForward 后不应残留拨号器")
	}
	if mode, backend := st.forwardState(); mode != "" || backend != "" {
		t.Fatalf("clearForward 后模式应清空, got mode=%q backend=%q", mode, backend)
	}
}

// TestUpdateConfigForwardModeNeedsRestart 转发模式变更需重启, 空值与 direct 等价不误报。
func TestUpdateConfigForwardModeNeedsRestart(t *testing.T) {
	m := NewManager(nil)
	cfg := model.TunnelConfig{
		ID: "t1", TunnelType: model.TunnelDynamic, LocalHost: "127.0.0.1", LocalPort: 1080,
	}
	// 旧配置 forwardMode 为空, 保存为 direct 不应要求重启。
	st := installRun(m, cfg)
	cfg2 := cfg
	cfg2.ForwardMode = model.ForwardModeDirect
	m.UpdateConfig(cfg2)
	if st.needsRestart.Load() {
		t.Fatal("空值与 direct 等价, 不应标记需重启")
	}
	// direct → exec 需要重启切换承载方式。
	cfg3 := cfg
	cfg3.ForwardMode = model.ForwardModeExec
	m.UpdateConfig(cfg3)
	if !st.needsRestart.Load() {
		t.Fatal("转发模式由 direct 改为 exec 应标记需重启")
	}
}
