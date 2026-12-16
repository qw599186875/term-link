package tunnelx

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// installRun 直接注入一个运行态, 避免测试依赖真实监听与 SSH 连接。
func installRun(m *Manager, cfg model.TunnelConfig) *runState {
	st := &runState{
		id:    cfg.ID,
		cfg:   cfg,
		done:  make(chan struct{}),
		conns: make(map[net.Conn]struct{}),
	}
	st.rs.Store(m.compile(cfg))
	m.runs[cfg.ID] = st
	return st
}

func TestUpdateConfigHotSwapsRules(t *testing.T) {
	m := NewManager(nil)
	cfg := model.TunnelConfig{
		ID:                 "t1",
		TunnelType:         model.TunnelDynamic,
		LocalHost:          "127.0.0.1",
		LocalPort:          1080,
		ProxyDefaultAction: "proxy",
		ProxyRules:         []model.ProxyRule{{Scope: "10.0.0.1", Action: "direct"}},
	}
	st := installRun(m, cfg)

	if got, _, _ := matchAction(st.rs.Load(), "10.0.0.1", 80); got != "direct" {
		t.Fatalf("初始规则应生效, got %q", got)
	}

	cfg2 := cfg
	cfg2.LocalPort = 1081
	cfg2.ProxyRules = []model.ProxyRule{{Scope: "10.0.0.1", Action: "proxy"}}
	m.UpdateConfig(cfg2)

	if got, _, _ := matchAction(st.rs.Load(), "10.0.0.1", 80); got != "proxy" {
		t.Fatalf("热更新后应立即按新规则分流, got %q", got)
	}
	if !st.needsRestart.Load() {
		t.Fatal("监听端口变更应标记需重启")
	}
	if st.cfg.LocalPort != 1080 {
		t.Fatalf("启动快照不应被改写, got %d", st.cfg.LocalPort)
	}

	// 未运行的隧道: no-op, 不 panic。
	NewManager(nil).UpdateConfig(cfg2)
}

func TestUpdateConfigWithoutListenChangeNeedsNoRestart(t *testing.T) {
	m := NewManager(nil)
	cfg := model.TunnelConfig{
		ID:         "t1",
		TunnelType: model.TunnelDynamic,
		LocalHost:  "127.0.0.1",
		LocalPort:  1080,
	}
	st := installRun(m, cfg)

	cfg2 := cfg
	cfg2.ProxyDefaultAction = "direct"
	m.UpdateConfig(cfg2)

	if st.needsRestart.Load() {
		t.Fatal("仅规则/默认动作变化不应标记需重启")
	}
	if got, _, _ := matchAction(st.rs.Load(), "1.2.3.4", 80); got != "direct" {
		t.Fatalf("默认动作应热更新, got %q", got)
	}
}

func TestStatesReportsFailureAndRestartFlag(t *testing.T) {
	m := NewManager(nil)
	m.failed["bad"] = failedInfo{msg: "请先建立对应的 SSH 会话再启动隧道"}

	st := installRun(m, model.TunnelConfig{ID: "ok", TunnelType: model.TunnelDynamic, LocalHost: "127.0.0.1", LocalPort: 1080})
	st.needsRestart.Store(true)
	st.setErr(errors.New("连接被重置"))

	out := m.States()
	if len(out) != 2 {
		t.Fatalf("期望 2 条状态, got %d", len(out))
	}
	// States 按 ID 排序: bad 在前。
	if out[0].ID != "bad" || out[0].Running || out[0].Error == "" {
		t.Fatalf("失败态应保留原因, got %+v", out[0])
	}
	if out[1].ID != "ok" || !out[1].Running || !out[1].NeedsRestart || out[1].Error != "连接被重置" {
		t.Fatalf("运行态应带需重启与最近错误, got %+v", out[1])
	}
}

func TestForgetClearsFailure(t *testing.T) {
	m := NewManager(nil)
	m.failed["t1"] = failedInfo{msg: "x"}
	m.Forget("t1")
	if len(m.States()) != 0 {
		t.Fatal("Forget 后不应残留失败记录")
	}
}

func waitCond(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

func TestConnectorFailureWithoutAutoReconnectMarksFailed(t *testing.T) {
	m := NewManager(nil, func(ctx context.Context, sessionID string) (*ssh.Client, error) {
		return nil, errors.New("鉴权失败")
	})
	cfg := model.TunnelConfig{
		ID: "t1", Name: "本地", TunnelType: model.TunnelLocal, SSHSessionID: "s1",
		LocalHost: "127.0.0.1", LocalPort: 18080, RemoteHost: "10.0.0.1", RemotePort: 80,
		AutoReconnect: false,
	}
	if err := m.Start(cfg); err != nil {
		t.Fatal(err)
	}
	if !waitCond(t, 2*time.Second, func() bool {
		for _, s := range m.States() {
			if s.ID == cfg.ID && !s.Running && strings.Contains(s.Error, "连接承载 SSH 会话失败") && strings.Contains(s.Error, "鉴权失败") {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("应记录承载会话连接失败, states=%+v", m.States())
	}
}

func TestAutoReconnectRetriesConnector(t *testing.T) {
	var calls atomic.Int32
	m := NewManager(nil, func(ctx context.Context, sessionID string) (*ssh.Client, error) {
		calls.Add(1)
		return nil, errors.New("暂时不可达")
	})
	cfg := model.TunnelConfig{
		ID: "t2", Name: "本地", TunnelType: model.TunnelLocal, SSHSessionID: "s1",
		LocalHost: "127.0.0.1", LocalPort: 18081, RemoteHost: "10.0.0.1", RemotePort: 80,
		AutoReconnect: true, ReconnectInterval: 1,
	}
	if err := m.Start(cfg); err != nil {
		t.Fatal(err)
	}
	if !waitCond(t, 3*time.Second, func() bool { return calls.Load() >= 2 }) {
		t.Fatalf("开启自动重连后应重试连接, calls=%d", calls.Load())
	}
	states := m.States()
	if len(states) != 1 || !states[0].Running || states[0].Error == "" {
		t.Fatalf("重试期间应为运行态并带最近错误, got %+v", states)
	}
	done := make(chan struct{})
	go func() {
		_ = m.Stop(cfg.ID)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop 应及时结束重试循环")
	}
}

func TestAcquireClientRequiresSession(t *testing.T) {
	m := NewManager(nil)
	if _, _, err := m.acquireClient(context.Background(), ""); err == nil {
		t.Fatal("未选择会话应报错")
	}
	if _, _, err := m.acquireClient(context.Background(), "s1"); err == nil || !strings.Contains(err.Error(), "请先建立") {
		t.Fatalf("无 connector 时应提示先建立 SSH 会话, got %v", err)
	}
	// provider 返回 nil 时回退 connector。
	called := false
	m2 := NewManager(func(string) *ssh.Client { return nil }, func(ctx context.Context, sessionID string) (*ssh.Client, error) {
		called = true
		return nil, errors.New("dial")
	})
	if _, _, err := m2.acquireClient(context.Background(), "s1"); err == nil || !called {
		t.Fatalf("应调用 connector 并返回错误, called=%v err=%v", called, err)
	}
}

func TestUpdateConfigTargetChangeNeedsRestart(t *testing.T) {
	m := NewManager(nil)
	cfg := model.TunnelConfig{
		ID: "t1", TunnelType: model.TunnelLocal, LocalHost: "127.0.0.1", LocalPort: 9000,
		RemoteHost: "10.0.0.1", RemotePort: 80,
	}
	st := installRun(m, cfg)
	cfg2 := cfg
	cfg2.RemoteHost = "10.0.0.2"
	m.UpdateConfig(cfg2)
	if !st.needsRestart.Load() {
		t.Fatal("远程目标变更应标记需重启(处理函数使用启动快照)")
	}
	// AutoReconnect 变更也需重启生效。
	m2 := NewManager(nil)
	st3 := installRun(m2, cfg)
	cfg4 := cfg
	cfg4.AutoReconnect = true
	m2.UpdateConfig(cfg4)
	if !st3.needsRestart.Load() {
		t.Fatal("自动重连变更应标记需重启")
	}
}
