package app

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"termlink/backend/crypto"
	"termlink/backend/model"
	"termlink/backend/store"
)

// newPluginApp 组装含插件管理器的 App(store 指向临时目录), 测试结束关闭插件进程。
func newPluginApp(t *testing.T) (*App, *store.Store) {
	t.Helper()
	st, err := store.Open(store.Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	a := &App{store: st, crypto: crypto.NewManager()}
	a.plugins = newPluginManager(st, nil)
	a.pluginWin = newPluginWindowManager()
	a.capabilities = newCapabilityRegistry(a.plugins)
	t.Cleanup(func() {
		a.plugins.Shutdown()
	})
	return a, st
}

func requirePythonApp(t *testing.T) {
	t.Helper()
	for _, name := range []string{"python", "python3"} {
		if _, err := exec.LookPath(name); err == nil {
			return
		}
	}
	t.Skip("本机未找到 python/python3, 跳过插件脚本测试")
}

// writeAppTestPlugin 在数据目录下手写一个脚本插件与授权状态(用于测试宿主回调能力)。
func writeAppTestPlugin(t *testing.T, dataDir, id, script string, perms, granted []string) {
	t.Helper()
	dir := filepath.Join(dataDir, "plugins", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建插件目录失败: %v", err)
	}
	mf := map[string]any{
		"id":              id,
		"name":            "应用层测试插件",
		"version":         "1.0.0",
		"protocolVersion": 1,
		"backend":         map[string]any{"type": "script", "runtime": "python", "entry": "main.py", "timeoutSecs": 10},
		"permissions":     perms,
		"contributes": map[string]any{
			"panels": []any{map[string]any{
				"id": "main", "title": "测试面板",
				"ui": map[string]any{"type": "schema", "schema": map[string]any{"layout": map[string]any{"type": "columns", "columns": []any{}}}},
			}},
		},
	}
	rawMF, _ := json.Marshal(mf)
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), rawMF, 0o644); err != nil {
		t.Fatalf("写入 plugin.json 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("写入脚本失败: %v", err)
	}
	statePath := filepath.Join(dataDir, "plugins-state.json")
	sf := map[string]any{"plugins": map[string]any{}}
	if old, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(old, &sf)
	}
	plugins, _ := sf["plugins"].(map[string]any)
	if plugins == nil {
		plugins = map[string]any{}
		sf["plugins"] = plugins
	}
	plugins[id] = map[string]any{"enabled": true, "approved": true, "granted": granted, "installedAt": "2026-12-20T00:00:00+08:00"}
	rawState, _ := json.Marshal(sf)
	if err := os.WriteFile(statePath, rawState, 0o644); err != nil {
		t.Fatalf("写入状态文件失败: %v", err)
	}
}

func TestPluginAppBindings(t *testing.T) {
	requirePythonApp(t)
	a, _ := newPluginApp(t)

	list, err := a.PluginList()
	if err != nil {
		t.Fatalf("PluginList: %v", err)
	}
	found := false
	for _, p := range list {
		if p.ID == "com.termlink.crypto" {
			found = true
			if !p.Builtin || !p.Approved || !p.Enabled {
				t.Fatalf("内置插件状态异常: %+v", p)
			}
		}
	}
	if !found {
		t.Fatalf("内置插件未出现在列表: %+v", list)
	}

	cat := a.PluginPermissionCatalog()
	if len(cat) != 3 {
		t.Fatalf("权限目录应为 3 项: %+v", cat)
	}

	info, err := a.PluginPanelGet("com.termlink.crypto", "main")
	if err != nil {
		t.Fatalf("PluginPanelGet: %v", err)
	}
	if info.PluginID != "com.termlink.crypto" || info.Panel.ID != "main" {
		t.Fatalf("面板上下文异常: %+v", info)
	}
	if _, err := a.PluginPanelGet("com.termlink.crypto", "nope"); err == nil {
		t.Fatalf("不存在的面板应报错")
	}

	// 面板动作调用 + 日志
	res, err := a.PluginCall("com.termlink.crypto", "io.clear", map[string]any{
		"state": map[string]any{"input": "a", "output": "b"},
	})
	if err != nil || !res.OK {
		t.Fatalf("PluginCall(io.clear): res=%+v err=%v", res, err)
	}
	if res.State["input"] != "" || res.State["output"] != "" {
		t.Fatalf("清空输入输出结果异常: %+v", res.State)
	}
	logs, err := a.PluginLogs("com.termlink.crypto", 100)
	if err != nil || !strings.Contains(logs, "io.clear") {
		t.Fatalf("PluginLogs 应包含调用记录: err=%v logs=%q", err, logs)
	}

	// 授权校验: 缺权限/多权限均应拒绝, 完整授权成功
	if _, err := a.PluginApproveEnable("com.termlink.crypto", []string{"storage"}); err == nil {
		t.Fatalf("缺少声明权限的授权应被拒绝")
	}
	if _, err := a.PluginApproveEnable("com.termlink.crypto", []string{"storage", "clipboard", "sessions"}); err == nil {
		t.Fatalf("未声明的权限应被拒绝")
	}
	if _, err := a.PluginApproveEnable("com.termlink.crypto", []string{"storage", "clipboard"}); err != nil {
		t.Fatalf("完整授权应成功: %v", err)
	}

	// 禁用 -> 面板不可用/调用被拒绝; 启用恢复
	if err := a.PluginSetEnabled("com.termlink.crypto", false); err != nil {
		t.Fatalf("PluginSetEnabled(false): %v", err)
	}
	if _, err := a.PluginPanelGet("com.termlink.crypto", "main"); err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("禁用后 PluginPanelGet 应被拒绝: %v", err)
	}
	if _, err := a.PluginCall("com.termlink.crypto", "io.clear", map[string]any{}); err == nil || !strings.Contains(err.Error(), "已禁用") {
		t.Fatalf("禁用后 PluginCall 应被拒绝: %v", err)
	}
	if err := a.PluginSetEnabled("com.termlink.crypto", true); err != nil {
		t.Fatalf("PluginSetEnabled(true): %v", err)
	}
	if err := a.PluginRestart("com.termlink.crypto"); err != nil {
		t.Fatalf("PluginRestart: %v", err)
	}
	if _, err := a.PluginCall("com.termlink.crypto", "io.clear", map[string]any{}); err != nil {
		t.Fatalf("重启后调用应成功: %v", err)
	}

	// 内置插件不允许卸载
	if err := a.PluginUninstall("com.termlink.crypto", false); err == nil || !strings.Contains(err.Error(), "内置") {
		t.Fatalf("内置插件卸载应被拒绝: %v", err)
	}
	// 不存在的插件/窗口
	if _, err := a.PluginCall("com.nope.x", "any", nil); err == nil {
		t.Fatalf("不存在的插件调用应报错")
	}
	if _, err := a.PluginWindowInfo("plugin-missing"); err == nil {
		t.Fatalf("不存在的插件窗口应报错")
	}
	if err := a.PluginWindowClose("plugin-missing"); err == nil {
		t.Fatalf("关闭不存在的插件窗口应报错")
	}
	// 导入辅助: 不存在的文件应报错
	if _, err := a.PluginPrepareImport(""); err == nil {
		t.Fatalf("空路径导入应报错")
	}
	if _, err := a.PluginReadTextFile(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatalf("读取不存在文件应报错")
	}
}

// TestPluginSessionsPermissionMasked 验证 sessions 能力只暴露会话摘要, 不泄露密码/私钥。
func TestPluginSessionsPermissionMasked(t *testing.T) {
	requirePythonApp(t)
	st, err := store.Open(store.Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := st.SaveSessions([]model.SessionConfig{{
		ID: "s1", Name: "生产跳板机", Protocol: "ssh", Host: "10.0.0.5", Port: 22, Username: "ops",
		Password: "TOPSECRET-PASSWORD", PrivateKey: "PRIVATE-KEY-DATA", Passphrase: "PASS-PHRASE",
	}}); err != nil {
		t.Fatalf("SaveSessions: %v", err)
	}
	script := `import sys, json
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    if req.get("method") != "probe":
        continue
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": "host-1", "method": "host.call", "params": {"cap": "sessions", "method": "list", "params": {}}}) + "\n")
    sys.stdout.flush()
    resp = json.loads(sys.stdin.readline())
    data = resp.get("result") or {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req.get("id"), "result": {"ok": True, "message": json.dumps(data, ensure_ascii=False)}}) + "\n")
    sys.stdout.flush()
`
	writeAppTestPlugin(t, st.DataDir(), "com.test.sess", script, []string{"sessions"}, []string{"sessions"})

	a := &App{store: st, crypto: crypto.NewManager()}
	a.plugins = newPluginManager(st, nil)
	a.pluginWin = newPluginWindowManager()
	t.Cleanup(func() { a.plugins.Shutdown() })

	res, err := a.PluginCall("com.test.sess", "probe", nil)
	if err != nil || !res.OK {
		t.Fatalf("probe 调用失败: res=%+v err=%v", res, err)
	}
	msg := res.Message
	for _, want := range []string{"生产跳板机", "10.0.0.5", "s1"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("sessions 列表应包含 %q: %s", want, msg)
		}
	}
	for _, secret := range []string{"TOPSECRET-PASSWORD", "PRIVATE-KEY-DATA", "PASS-PHRASE", "password", "privateKey"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("sessions 能力泄露了敏感字段 %q: %s", secret, msg)
		}
	}

	// ShutdownDataServices 应在有插件进程运行时正常关闭(不 panic、不阻塞)。
	a.plugins.Restart("com.test.sess") // 忽略结果: 仅确保进程已启动
	a.ShutdownDataServices()
	if _, err := a.PluginCall("com.test.sess", "probe", nil); err == nil || !strings.Contains(err.Error(), "退出") {
		t.Fatalf("ShutdownDataServices 后插件调用应被拒绝: %v", err)
	}
}

func TestPluginWebPanelBindings(t *testing.T) {
	requirePythonApp(t)
	a, _ := newPluginApp(t)

	const webID = "com.termlink.webdemo"
	list, err := a.PluginList()
	if err != nil {
		t.Fatalf("PluginList: %v", err)
	}
	var web *model.PluginInfo
	for i := range list {
		if list[i].ID == webID {
			web = &list[i]
		}
	}
	if web == nil {
		t.Fatalf("内置网页面板示例插件未出现在列表: %+v", list)
	}
	if !web.Builtin || !web.Approved || !web.Enabled || len(web.Panels) != 1 {
		t.Fatalf("网页面板示例插件状态异常: %+v", web)
	}
	if web.Panels[0].UI.Type != "web" || web.Panels[0].UI.Entry != "ui/index.html" {
		t.Fatalf("网页面板应声明 type=web / entry=ui/index.html: %+v", web.Panels[0].UI)
	}

	// 网页面板地址可访问且注入 SDK
	u, err := a.PluginWebURL(webID, "main")
	if err != nil {
		t.Fatalf("PluginWebURL: %v", err)
	}
	if !strings.HasPrefix(u, "http://127.0.0.1:") || !strings.Contains(u, "/plugin-ui/") {
		t.Fatalf("网页面板地址异常: %s", u)
	}
	resp, err := http.Get(u)
	if err != nil {
		t.Fatalf("访问网页面板入口失败: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), "/sdk.js") {
		t.Fatalf("入口页响应异常: status=%d hasSDK=%v", resp.StatusCode, strings.Contains(string(bodyBytes), "/sdk.js"))
	}

	// 网页面板通过 bridge 调用插件后端方法
	res, err := a.PluginCall(webID, "demo.echo", map[string]any{"text": "abc"})
	if err != nil || !res.OK || res.State["echo"] != "abc" {
		t.Fatalf("PluginCall demo.echo 异常: %v %+v", err, res)
	}

	// 网页面板通过 bridge 调用宿主能力(已授权 storage)
	got, err := a.PluginHostCall(webID, "storage", "list", nil)
	if err != nil {
		t.Fatalf("PluginHostCall storage.list: %v", err)
	}
	if m, ok := got.(map[string]any); !ok || m["keys"] == nil {
		t.Fatalf("storage.list 返回异常: %+v", got)
	}
	// 未授权能力被拒绝(仅声明 storage)
	if _, err := a.PluginHostCall(webID, "sessions", "list", nil); err == nil || !strings.Contains(err.Error(), "未获授权") {
		t.Fatalf("未授权 sessions 应被拒绝: %v", err)
	}
	// schema 面板不能当网页面板打开
	if _, err := a.PluginWebURL("com.termlink.crypto", "main"); err == nil || !strings.Contains(err.Error(), "不是网页面板") {
		t.Fatalf("schema 面板获取 WebURL 应报错: %v", err)
	}
}

/** ---------- 内嵌 JS 后端(不依赖 Python) ---------- */

func TestPluginJSDemoBinding(t *testing.T) {
	// 本用例不调用 requirePythonApp: JS 后端由内嵌 goja 引擎运行, 不依赖本机 Python。
	a, _ := newPluginApp(t)
	jsID := "com.termlink.jsdemo"

	list, err := a.PluginList()
	if err != nil {
		t.Fatalf("PluginList: %v", err)
	}
	found := false
	for _, p := range list {
		if p.ID == jsID {
			found = true
			if !p.Builtin || !p.Approved || !p.Enabled || p.Backend.Runtime != "js" {
				t.Fatalf("内置 JS 示例插件状态异常: %+v", p)
			}
		}
	}
	if !found {
		t.Fatalf("内置 JS 示例插件未出现在列表: %+v", list)
	}

	info, err := a.PluginPanelGet(jsID, "main")
	if err != nil || info.Panel.Title == "" {
		t.Fatalf("PluginPanelGet: info=%+v err=%v", info, err)
	}

	// 通过 App 绑定调用内置 JS 插件方法
	res, err := a.PluginCall(jsID, "text.stats", map[string]any{
		"state": map[string]any{"text": "abc"},
	})
	if err != nil || !res.OK {
		t.Fatalf("PluginCall(text.stats): res=%+v err=%v", res, err)
	}
	out, _ := res.State["result"].(string)
	if !strings.Contains(out, "字符数（含空白）：3") || !strings.Contains(out, "英文/数字单词数：1") {
		t.Fatalf("text.stats 结果异常: %q", out)
	}

	// 日志应包含 [js] 前缀的脚本输出
	logs, err := a.PluginLogs(jsID, 100)
	if err != nil || !strings.Contains(logs, "[js] js-demo 后端已加载") {
		t.Fatalf("PluginLogs 缺少 JS 输出: err=%v logs=%q", err, logs)
	}
}
