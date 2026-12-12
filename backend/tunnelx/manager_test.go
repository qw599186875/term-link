package tunnelx

import (
	"errors"
	"net"
	"testing"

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
