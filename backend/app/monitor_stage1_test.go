package app

import (
	"strings"
	"testing"

	"termlink/backend/events"
	"termlink/backend/model"
)

// TestMonitorServiceActionBlocksCriticalServices 校验关键系统服务的危险动作在后端被强制拒绝
// (校验发生在连接检查之前, 无需真实 SSH 连接即可验证拦截逻辑)。
func TestMonitorServiceActionBlocksCriticalServices(t *testing.T) {
	a := &App{}
	for _, unit := range []string{"sshd", "ssh", "systemd-journald", "systemd-logind", "NetworkManager.service", "dbus"} {
		for _, action := range []string{"stop", "restart", "reload", "disable"} {
			_, err := a.MonitorServiceAction("", action, unit)
			if err == nil {
				t.Fatalf("%s %s 应被拒绝", action, unit)
			}
			if !strings.Contains(err.Error(), "禁止对关键系统服务") {
				t.Fatalf("%s %s 错误文案异常: %v", action, unit, err)
			}
		}
	}
	// 非危险动作(enable/start)不做保护拦截, 进入连接检查
	if _, err := a.MonitorServiceAction("", "start", "sshd"); err != errNoService {
		t.Fatalf("start sshd 应进入连接检查: %v", err)
	}
	// 普通服务不做保护拦截
	if _, err := a.MonitorServiceAction("", "stop", "myapp"); err != errNoService {
		t.Fatalf("stop myapp 应进入连接检查: %v", err)
	}
	// 非法参数仍先被拒绝
	if _, err := a.MonitorServiceAction("", "stop", "bad/name"); err == nil || strings.Contains(err.Error(), "禁止对关键系统服务") {
		t.Fatalf("非法服务名应报非法服务名: %v", err)
	}
	if _, err := a.MonitorServiceAction("", "reboot", "myapp"); err == nil {
		t.Fatalf("不支持的动作应报错: %v", err)
	}
}

// TestMonitorServiceConfigBlocksCriticalService 关键系统服务的配置修改与恢复应被拒绝。
func TestMonitorServiceConfigBlocksCriticalService(t *testing.T) {
	a := &App{}
	if _, err := a.MonitorServiceSaveConfig("", "sshd", "main", "[Unit]\n", false); err == nil || !strings.Contains(err.Error(), "禁止修改关键系统服务") {
		t.Fatalf("修改 sshd 配置应被拒绝: %v", err)
	}
	if _, err := a.MonitorServiceSaveConfig("", "NetworkManager", "dropin", "[Service]\n", true); err == nil || !strings.Contains(err.Error(), "禁止修改关键系统服务") {
		t.Fatalf("修改 NetworkManager 配置应被拒绝: %v", err)
	}
	if _, err := a.MonitorServiceRestoreConfig("", "dbus", "/etc/systemd/system/dbus.service"); err == nil || !strings.Contains(err.Error(), "禁止修改关键系统服务") {
		t.Fatalf("恢复 dbus 配置应被拒绝: %v", err)
	}
	// 普通服务未被保护拦截, 进入连接/权限检查
	if _, err := a.MonitorServiceSaveConfig("", "myapp", "main", "[Unit]\n", false); err != errNoService {
		t.Fatalf("普通服务应进入连接检查: %v", err)
	}
}

// TestMonitorProcessActionValidation 结束进程动作的参数校验。
func TestMonitorProcessActionValidation(t *testing.T) {
	a := &App{}
	if _, err := a.MonitorProcessAction("", 0, "term"); err == nil || !strings.Contains(err.Error(), "非法的进程 PID") {
		t.Fatalf("PID 0 应被拒绝: %v", err)
	}
	if _, err := a.MonitorProcessAction("", 100, "stop"); err == nil || !strings.Contains(err.Error(), "不支持的进程操作") {
		t.Fatalf("未知动作应被拒绝: %v", err)
	}
	if _, err := a.MonitorProcessAction("", 100, "term"); err != errNoService {
		t.Fatalf("无连接服务应返回 errNoService: %v", err)
	}
	if _, err := a.MonitorProcessAction("", 100, "KILL"); err != errNoService {
		t.Fatalf("动作应大小写不敏感并进入连接检查: %v", err)
	}
}

// TestMonitorWindowManagerContext 独立监控窗口管理器的上下文查询、移除与关闭行为。
func TestMonitorWindowManagerContext(t *testing.T) {
	m := newMonitorWindowManager()
	mw := &monitorWindow{name: "monitor-1", connID: "conn-1", sessionID: "sess-1", title: "生产服务器"}
	m.byName[mw.name] = mw
	m.byConn[mw.connID] = mw
	info, err := m.Info("monitor-1")
	if err != nil {
		t.Fatalf("查询窗口上下文失败: %v", err)
	}
	want := model.MonitorWindowInfo{Window: "monitor-1", ConnID: "conn-1", SessionID: "sess-1", Title: "生产服务器"}
	if info != want {
		t.Fatalf("窗口上下文错误: %+v want %+v", info, want)
	}
	if _, err := m.Info("missing"); err != errMonitorWindowMissing {
		t.Fatalf("未知窗口应返回缺失错误: %v", err)
	}
	m.remove(mw)
	if _, err := m.Info("monitor-1"); err != errMonitorWindowMissing {
		t.Fatalf("移除后应查不到窗口: %v", err)
	}
	if m.byConn["conn-1"] != nil {
		t.Fatal("移除后连接索引应清理")
	}
	if err := m.Close("monitor-1"); err != errMonitorWindowMissing {
		t.Fatalf("关闭不存在的窗口应报错: %v", err)
	}
	// Open 参数校验(尚不需要真实窗口)
	if _, err := m.Open("", "", ""); err == nil || !strings.Contains(err.Error(), "缺少连接标识") {
		t.Fatalf("空连接标识应报错: %v", err)
	}
	// 管理表清理
	m.byName["monitor-2"] = &monitorWindow{name: "monitor-2", connID: "conn-2"}
	m.byConn["conn-2"] = m.byName["monitor-2"]
	m.CloseAll()
	if len(m.byName) != 0 || len(m.byConn) != 0 {
		t.Fatal("CloseAll 应清空管理表")
	}
}

// TestMonitorWindowBindingsNeedService 未初始化服务时绑定方法返回 errNoService。
func TestMonitorWindowBindingsNeedService(t *testing.T) {
	a := &App{}
	if _, err := a.MonitorWindowOpen("c1", "s1", "t"); err != errNoService {
		t.Fatalf("MonitorWindowOpen 应返回 errNoService: %v", err)
	}
	if _, err := a.MonitorWindowInfo("monitor-1"); err != errNoService {
		t.Fatalf("MonitorWindowInfo 应返回 errNoService: %v", err)
	}
	if err := a.MonitorWindowClose("monitor-1"); err != errNoService {
		t.Fatalf("MonitorWindowClose 应返回 errNoService: %v", err)
	}
}

// TestMonitorWindowCloseBroadcast 关闭窗口只广播一次 MonitorWindowClosed, 且带连接标识供主窗口清理监控状态。
func TestMonitorWindowCloseBroadcast(t *testing.T) {
	type record struct {
		name string
		data any
	}
	var got []record
	emit := events.Func(func(name string, data any) {
		got = append(got, record{name: name, data: data})
	})
	m := newMonitorWindowManager(emit)
	mw := &monitorWindow{name: "monitor-9", connID: "conn-9"}
	m.byName[mw.name] = mw
	m.byConn[mw.connID] = mw

	// 重复移除(例: Close 先移除后 WindowClosing 钩子再移除)只广播一次
	if !m.remove(mw) {
		t.Fatal("首次移除应返回 true")
	}
	if m.remove(mw) {
		t.Fatal("重复移除应返回 false")
	}
	if len(got) != 1 || got[0].name != events.MonitorWindowClosed {
		t.Fatalf("应广播一次 monitor-window-closed, 实际 %+v", got)
	}
	payload, ok := got[0].data.(events.MonitorWindowClosedPayload)
	if !ok || payload.ConnID != "conn-9" || payload.Window != "monitor-9" {
		t.Fatalf("关闭事件负载不匹配: %+v", got[0].data)
	}

	// 通过 Close 关闭(无原生窗口时走兜底移除)同样应广播并清理索引
	got = nil
	mw2 := &monitorWindow{name: "monitor-10", connID: "conn-10"}
	m.byName[mw2.name] = mw2
	m.byConn[mw2.connID] = mw2
	if err := m.Close("monitor-10"); err != nil {
		t.Fatalf("关闭窗口失败: %v", err)
	}
	if len(got) != 1 || got[0].name != events.MonitorWindowClosed {
		t.Fatalf("Close 应广播一次关闭事件, 实际 %+v", got)
	}
	if m.byName["monitor-10"] != nil || m.byConn["conn-10"] != nil {
		t.Fatal("Close 后应清理窗口与连接索引")
	}
}
