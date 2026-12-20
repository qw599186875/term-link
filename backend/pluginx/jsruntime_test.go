package pluginx

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"termlink/backend/model"
)

/** ---------- 辅助 ---------- */

// jsManifest 构造 JS 脚本后端测试清单(入口 main.js)。
func jsManifest(id string, perms []string, timeoutSecs int) map[string]any {
	mf := baseManifest(id, perms, timeoutSecs)
	b := mf["backend"].(map[string]any)
	b["runtime"] = "js"
	b["entry"] = "main.js"
	return mf
}

// jsPluginState 已授权启用状态(授予全部声明权限)。
func jsPluginState(perms []string) pluginState {
	return pluginState{Enabled: true, Approved: true, Granted: append([]string(nil), perms...)}
}

// findPluginInfo 在插件列表中按 id 查找插件信息。
func findPluginInfo(t *testing.T, m *Manager, id string) model.PluginInfo {
	t.Helper()
	list, err := m.List()
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	for _, p := range list {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("未找到插件 %s", id)
	return model.PluginInfo{}
}

// collectSchemaMethods 递归收集 schema 中引用的所有插件方法名(method/loadMethod/itemAction.method)。
func collectSchemaMethods(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok {
				if k == "method" || k == "loadMethod" {
					out[s] = true
				}
				continue
			}
			collectSchemaMethods(val, out)
		}
	case []any:
		for _, item := range x {
			collectSchemaMethods(item, out)
		}
	}
}

/** ---------- 清单校验 ---------- */

func TestValidateManifestJSRuntime(t *testing.T) {
	// runtime=js 为合法脚本后端
	raw, _ := json.Marshal(jsManifest("com.test.js", []string{"storage"}, 10))
	mf, err := parseManifest(raw)
	if err != nil {
		t.Fatalf("解析 JS 清单失败: %v", err)
	}
	if mf.Backend.Runtime != "js" {
		t.Fatalf("runtime 应规范化为 js: %q", mf.Backend.Runtime)
	}
	if _, err := validateManifest(mf, nil); err != nil {
		t.Fatalf("合法 JS 清单校验失败: %v", err)
	}

	// 缺少 runtime 应被拒绝
	rawBase, _ := json.Marshal(baseManifest("com.test.js", nil, 10))
	var mm map[string]any
	_ = json.Unmarshal(rawBase, &mm)
	delete(mm["backend"].(map[string]any), "runtime")
	rawNoRuntime, _ := json.Marshal(mm)
	parsed, err := parseManifest(rawNoRuntime)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if _, err := validateManifest(parsed, nil); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatalf("缺少 runtime 应校验失败: %v", err)
	}
}

/** ---------- JS 后端调用、结果协议、存储与日志 ---------- */

func TestJSBackendBasicAndPersistence(t *testing.T) {
	dataDir := t.TempDir()
	script := `
var calls = 0;
tl.register("ping", function (params) {
  calls += 1;
  return {
    ok: true,
    message: "pong",
    state: { calls: calls, echo: params.state && params.state.value, extra: params.prompt || "" }
  };
});
tl.register("fail", function () {
  return { ok: false, message: "业务失败示例" };
});
tl.register("throw", function () {
  throw new Error("boom-js");
});
tl.register("badResult", function () {
  return 123;
});
tl.register("note", function () {
  var prev = tl.storage.get("counter");
  var next = (prev || 0) + 1;
  tl.storage.set("counter", next);
  return { ok: true, message: "saved", state: { count: next } };
});
tl.register("keys", function () {
  return { ok: true, state: { keys: tl.storage.list() } };
});
tl.register("clip", function () {
  return { ok: true, clipboard: "from-js" };
});
tl.register("file", function () {
  return { ok: true, file: { name: "out.txt", content: "hello-file" } };
});
tl.register("meta", function () {
  return { ok: true, state: { id: tl.plugin.id, runtime: tl.plugin.runtime, version: tl.plugin.version } };
});
console.log("js-plugin-loaded", { a: 1 });
`
	id := "com.test.jsbasic"
	perms := []string{"storage", "clipboard"}
	writeManualPlugin(t, dataDir, jsManifest(id, perms, 10), script, jsPluginState(perms))
	clip := &clipStub{}
	m := New(Options{DataDir: dataDir, ClipboardSet: clip.set, ClipboardGet: clip.get})
	t.Cleanup(m.Shutdown)

	// 首次调用按需初始化并执行顶层脚本; 参数与返回值经 JSON 往返转换为原生对象
	res := callOK(t, m, id, "ping", map[string]any{
		"state":  map[string]any{"value": "abc"},
		"prompt": "hi",
	})
	if res.Message != "pong" || res.State["calls"] != float64(1) || res.State["echo"] != "abc" || res.State["extra"] != "hi" {
		t.Fatalf("首次 ping 结果异常: %+v", res)
	}
	// 同一运行时内全局状态跨调用保持
	res = callOK(t, m, id, "ping", nil)
	if res.State["calls"] != float64(2) {
		t.Fatalf("同一运行时全局计数应累加: %+v", res.State)
	}
	// 内嵌运行时不出现在插件运行状态里作为外部进程(PID 为 0)
	info := findPluginInfo(t, m, id)
	if info.Status != model.PluginStatusRunning || info.PID != 0 {
		t.Fatalf("JS 插件状态应为 running 且 PID=0: %+v", info)
	}

	// ok=false 作为业务结果返回(不是传输错误)
	res, err := m.Call(context.Background(), id, "fail", nil)
	if err != nil {
		t.Fatalf("fail 不应是传输错误: %v", err)
	}
	if res.OK || res.Error != "业务失败示例" {
		t.Fatalf("fail 结果异常: %+v", res)
	}

	// 脚本抛异常 → 调用错误, 但运行时保持可用
	if _, err := m.Call(context.Background(), id, "throw", nil); err == nil || !strings.Contains(err.Error(), "boom-js") {
		t.Fatalf("throw 应返回包含异常信息的错误: %v", err)
	}
	// 返回值不是对象 → 调用错误
	if _, err := m.Call(context.Background(), id, "badResult", nil); err == nil || !strings.Contains(err.Error(), "必须为对象") {
		t.Fatalf("非对象返回值应报错: %v", err)
	}
	// 未注册的方法 → 调用错误
	if _, err := m.Call(context.Background(), id, "nope", nil); err == nil || !strings.Contains(err.Error(), "未注册方法") {
		t.Fatalf("未注册方法应报错: %v", err)
	}
	res = callOK(t, m, id, "ping", nil)
	if res.State["calls"] != float64(3) {
		t.Fatalf("异常后运行时仍应可用: %+v", res.State)
	}

	// storage 便捷封装: 读写与列表, 落盘到插件私有数据目录
	res = callOK(t, m, id, "note", nil)
	if res.State["count"] != float64(1) {
		t.Fatalf("首次保存计数应为 1: %+v", res.State)
	}
	res = callOK(t, m, id, "note", nil)
	if res.State["count"] != float64(2) {
		t.Fatalf("第二次保存计数应为 2: %+v", res.State)
	}
	stored, err := os.ReadFile(filepath.Join(dataDir, "plugin-data", id, "counter.json"))
	if err != nil || strings.TrimSpace(string(stored)) != "2" {
		t.Fatalf("私有存储落盘异常: err=%v content=%q", err, string(stored))
	}
	res = callOK(t, m, id, "keys", nil)
	keys, _ := res.State["keys"].([]any)
	if len(keys) != 1 || keys[0] != "counter" {
		t.Fatalf("storage.list 应返回 counter: %+v", res.State)
	}

	// clipboard 经统一结果协议返回(由前端写入系统剪贴板), file 原样透传
	res = callOK(t, m, id, "clip", nil)
	if res.Clipboard != "from-js" || clip.writes != 0 {
		t.Fatalf("clipboard 结果异常: %+v writes=%d", res, clip.writes)
	}
	res = callOK(t, m, id, "file", nil)
	if res.File == nil || res.File.Name != "out.txt" || res.File.Content != "hello-file" {
		t.Fatalf("file 结果异常: %+v", res.File)
	}
	res = callOK(t, m, id, "meta", nil)
	if res.State["id"] != id || res.State["runtime"] != "js" || res.State["version"] != "1.0.0" {
		t.Fatalf("tl.plugin 元信息异常: %+v", res.State)
	}

	// 插件日志包含 console 输出与调用记录
	logs, _ := m.Logs(id, 300)
	if !strings.Contains(logs, "[js] js-plugin-loaded") || !strings.Contains(logs, "调用插件方法 ping") {
		t.Fatalf("插件日志内容不完整: %q", logs)
	}

	// 重启: 重新执行顶层脚本, 全局计数器复位, 私有存储保留
	if err := m.Restart(id); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	res = callOK(t, m, id, "ping", nil)
	if res.State["calls"] != float64(1) {
		t.Fatalf("重启后全局状态应复位: %+v", res.State)
	}
	res = callOK(t, m, id, "note", nil)
	if res.State["count"] != float64(3) {
		t.Fatalf("重启后私有存储应保留并继续累加: %+v", res.State)
	}

	// 关闭后重建管理器(模拟应用重启): 私有存储仍然可用
	m.Shutdown()
	m2 := New(Options{DataDir: dataDir, ClipboardSet: clip.set, ClipboardGet: clip.get})
	t.Cleanup(m2.Shutdown)
	res = callOK(t, m2, id, "note", nil)
	if res.State["count"] != float64(4) {
		t.Fatalf("重建管理器后私有存储应继续累加: %+v", res.State)
	}
}

/** ---------- 权限校验与审计 ---------- */

func TestJSBackendPermissionsAndAudit(t *testing.T) {
	dataDir := t.TempDir()
	script := `
tl.register("denySessions", function () {
  try {
    tl.sessions.list();
    return { ok: true, message: "allowed" };
  } catch (e) {
    return { ok: true, message: "denied: " + e.message };
  }
});
tl.register("denyClipboard", function () {
  tl.clipboard.write("x");
  return { ok: true, message: "allowed" };
});
tl.register("denyHostCall", function () {
  tl.hostCall("sessions", "list", {});
  return { ok: true, message: "allowed" };
});
tl.register("leakClipboard", function () {
  return { ok: true, clipboard: "leaked" };
});
`
	id := "com.test.jsperm"
	writeManualPlugin(t, dataDir, jsManifest(id, []string{"storage"}, 10), script, jsPluginState([]string{"storage"}))
	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)

	// 未授权能力被拒绝并抛出可捕获异常
	res := callOK(t, m, id, "denySessions", nil)
	if !strings.Contains(res.Message, "未获授权使用能力: sessions") {
		t.Fatalf("sessions 未授权应被拒绝: %+v", res)
	}
	// 未捕获的权限异常作为调用错误返回
	if _, err := m.Call(context.Background(), id, "denyClipboard", nil); err == nil || !strings.Contains(err.Error(), "未获授权使用能力: clipboard") {
		t.Fatalf("clipboard 未授权应返回错误: %v", err)
	}
	if _, err := m.Call(context.Background(), id, "denyHostCall", nil); err == nil || !strings.Contains(err.Error(), "未获授权使用能力: sessions") {
		t.Fatalf("hostCall 未授权应返回错误: %v", err)
	}
	// 结果夹带 clipboard 字段在未授权时被宿主拒绝
	if _, err := m.Call(context.Background(), id, "leakClipboard", nil); err == nil || !strings.Contains(err.Error(), "未获授权使用剪贴板能力") {
		t.Fatalf("未授权 clipboard 结果应被拒绝: %v", err)
	}
	// 权限拒绝写入审计日志(插件日志 [audit] 前缀)
	logs, _ := m.Logs(id, 300)
	if !strings.Contains(logs, "[audit]") || !strings.Contains(logs, "拒绝插件 "+id) {
		t.Fatalf("权限拒绝应写入审计日志: %q", logs)
	}
}

/** ---------- 启动/初始化错误 ---------- */

func TestJSBackendInitErrors(t *testing.T) {
	dataDir := t.TempDir()
	// 语法错误: 启动阶段编译即失败
	writeManualPlugin(t, dataDir, jsManifest("com.test.jssyntax", nil, 10), `tl.register("x", function () {`, jsPluginState(nil))
	// 顶层脚本抛异常: 首次调用失败并标记异常, 不拖垮宿主
	writeManualPlugin(t, dataDir, jsManifest("com.test.jstop", nil, 10), `throw new Error("init-boom");`, jsPluginState(nil))
	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)

	if _, err := m.Call(context.Background(), "com.test.jssyntax", "x", nil); err == nil || !strings.Contains(err.Error(), "语法错误") {
		t.Fatalf("语法错误应在启动时报错: %v", err)
	}
	info := findPluginInfo(t, m, "com.test.jssyntax")
	if info.Status != model.PluginStatusError || !strings.Contains(info.LastError, "语法错误") {
		t.Fatalf("语法错误插件状态应为 error: %+v", info)
	}

	if _, err := m.Call(context.Background(), "com.test.jstop", "any", nil); err == nil || !strings.Contains(err.Error(), "init-boom") {
		t.Fatalf("顶层异常应在调用时返回: %v", err)
	}
	info = findPluginInfo(t, m, "com.test.jstop")
	if info.Status != model.PluginStatusError || !strings.Contains(info.LastError, "init-boom") {
		t.Fatalf("顶层异常后状态应为 error: %+v", info)
	}
	logs, _ := m.Logs("com.test.jstop", 200)
	if !strings.Contains(logs, "初始化失败") {
		t.Fatalf("顶层异常应写入插件日志: %q", logs)
	}
	// 再次调用会自动重建运行时并再次返回失败(不会遗留损坏状态)
	if _, err := m.Call(context.Background(), "com.test.jstop", "any", nil); err == nil || !strings.Contains(err.Error(), "init-boom") {
		t.Fatalf("再次调用仍应返回初始化失败: %v", err)
	}
}

/** ---------- 超时中断与恢复 ---------- */

func TestJSBackendTimeoutAndRecovery(t *testing.T) {
	dataDir := t.TempDir()
	script := `
tl.register("spin", function () { while (true) {} });
tl.register("ping", function () { return { ok: true, message: "pong" }; });
`
	id := "com.test.jsslow"
	writeManualPlugin(t, dataDir, jsManifest(id, nil, 1), script, jsPluginState(nil))
	// 顶层死循环: 首次调用初始化阶段超时也应被中断
	writeManualPlugin(t, dataDir, jsManifest("com.test.jstoploop", nil, 1), `while (true) {}`, jsPluginState(nil))
	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)

	start := time.Now()
	_, err := m.Call(context.Background(), id, "spin", nil)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("死循环调用应超时: err=%v", err)
	}
	if elapsed > 8*time.Second {
		t.Fatalf("超时中断耗时过长: %v", elapsed)
	}
	// 超时后运行时被重置, 下次调用自动重建并可正常响应
	res := callOK(t, m, id, "ping", nil)
	if res.Message != "pong" {
		t.Fatalf("超时恢复后应返回 pong: %+v", res)
	}

	start = time.Now()
	_, err = m.Call(context.Background(), "com.test.jstoploop", "any", nil)
	elapsed = time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("顶层死循环应超时: err=%v", err)
	}
	if elapsed > 8*time.Second {
		t.Fatalf("顶层死循环中断耗时过长: %v", elapsed)
	}
}

/** ---------- 停止/禁用中断在途脚本 ---------- */

func TestJSBackendStopInterruptsRunningCall(t *testing.T) {
	dataDir := t.TempDir()
	id := "com.test.jsspin2"
	writeManualPlugin(t, dataDir, jsManifest(id, nil, 10), `tl.register("spin", function () { while (true) {} });`, jsPluginState(nil))
	m := New(Options{DataDir: dataDir})
	defer m.Shutdown()

	done := make(chan error, 1)
	go func() {
		_, err := m.Call(context.Background(), id, "spin", nil)
		done <- err
	}()
	// 等待运行时完成初始化并真正进入死循环(日志出现顶层脚本加载完成标记)
	deadline := time.Now().Add(3 * time.Second)
	for {
		logs, _ := m.Logs(id, 100)
		if strings.Contains(logs, "顶层脚本加载完成") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 JS 运行时初始化超时: %q", logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	start := time.Now()
	if err := m.SetEnabled(id, false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("禁用时在途调用应返回错误")
		}
	case <-time.After(6 * time.Second):
		t.Fatalf("禁用后未能中断在途 JS 调用")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("中断在途 JS 调用耗时过长: %v", elapsed)
	}
	if info := findPluginInfo(t, m, id); info.Status != model.PluginStatusStopped {
		t.Fatalf("禁用后状态应为 stopped: %+v", info)
	}
}

/** ---------- 启停与退出 ---------- */

func TestJSBackendLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	script := `
var seq = 0;
tl.register("next", function () {
  seq += 1;
  return { ok: true, state: { seq: seq } };
});
`
	id := "com.test.jslife"
	writeManualPlugin(t, dataDir, jsManifest(id, nil, 10), script, jsPluginState(nil))
	m := New(Options{DataDir: dataDir})
	defer m.Shutdown()

	if res := callOK(t, m, id, "next", nil); res.State["seq"] != float64(1) {
		t.Fatalf("首次调用 seq 应为 1: %+v", res.State)
	}
	if res := callOK(t, m, id, "next", nil); res.State["seq"] != float64(2) {
		t.Fatalf("第二次调用 seq 应为 2: %+v", res.State)
	}

	// 禁用: 运行时结束并推送 stopped, 后续调用被拒
	if err := m.SetEnabled(id, false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	info := findPluginInfo(t, m, id)
	if info.Status != model.PluginStatusStopped || info.PID != 0 {
		t.Fatalf("禁用后状态应为 stopped: %+v", info)
	}
	if _, err := m.Call(context.Background(), id, "next", nil); err == nil || !strings.Contains(err.Error(), "已禁用") {
		t.Fatalf("禁用后调用应被拒绝: %v", err)
	}

	// 重新启用: 新建运行时, 全局计数复位
	if err := m.SetEnabled(id, true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if res := callOK(t, m, id, "next", nil); res.State["seq"] != float64(1) {
		t.Fatalf("重新启用后运行时状态应复位: %+v", res.State)
	}

	// 应用退出: 运行时停止, 后续调用返回退出错误
	m.Shutdown()
	if _, err := m.Call(context.Background(), id, "next", nil); err == nil || !strings.Contains(err.Error(), "退出") {
		t.Fatalf("Shutdown 后调用应返回退出错误: %v", err)
	}
}

/** ---------- 内置 JS 示例插件端到端 ---------- */

func TestBuiltinJSDemoPlugin(t *testing.T) {
	m, clip := newTestManager(t)
	id := "com.termlink.jsdemo"

	info := findPluginInfo(t, m, id)
	if !info.Builtin || !info.Approved || !info.Enabled {
		t.Fatalf("内置 JS 示例插件状态异常: %+v", info)
	}
	if info.Backend.Runtime != "js" || info.Backend.Entry != "backend/server.js" {
		t.Fatalf("内置 JS 示例插件后端信息异常: %+v", info.Backend)
	}

	// 面板 schema 可读取, 且其中引用的方法都在 server.js 中注册(避免面板按钮指向不存在的方法)
	pinfo, err := m.PanelGet(id, "main")
	if err != nil {
		t.Fatalf("PanelGet: %v", err)
	}
	rawSchema, _ := json.Marshal(pinfo.Panel.UI.Schema)
	var schemaObj any
	_ = json.Unmarshal(rawSchema, &schemaObj)
	methods := make(map[string]bool)
	collectSchemaMethods(schemaObj, methods)
	if len(methods) < 6 {
		t.Fatalf("schema 引用的方法数量异常: %v", methods)
	}
	src, err := os.ReadFile(filepath.Join("builtin", "js-demo", "backend", "server.js"))
	if err != nil {
		t.Fatalf("读取内置 JS 插件脚本失败: %v", err)
	}
	for method := range methods {
		if !strings.Contains(string(src), `tl.register("`+method+`"`) {
			t.Fatalf("面板引用的方法 %s 未在 server.js 中注册", method)
		}
	}

	// text.stats: 字符/空白/汉字/单词/行/UTF-8 字节统计
	input := "你好 world\n第二行"
	res := callOK(t, m, id, "text.stats", map[string]any{"state": map[string]any{"text": input}})
	out, _ := res.State["result"].(string)
	for _, want := range []string{
		"字符数（含空白）：12",
		"字符数（不含空白）：10",
		"汉字数：5",
		"英文/数字单词数：1",
		"行数：2",
		"UTF-8 字节数：22",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("统计结果缺少 %q: %q", want, out)
		}
	}
	// 空输入返回业务失败
	res, err = m.Call(context.Background(), id, "text.stats", map[string]any{"state": map[string]any{"text": ""}})
	if err != nil || res.OK || !strings.Contains(res.Error, "请先输入") {
		t.Fatalf("空输入应返回业务失败: res=%+v err=%v", res, err)
	}

	// text.reverse: 按码点反转(含中文)
	res = callOK(t, m, id, "text.reverse", map[string]any{"state": map[string]any{"text": "ab你好"}})
	if res.State["result"] != "好你ba" {
		t.Fatalf("反转结果异常: %+v", res.State)
	}

	// result.copy: 经 tl.clipboard.write 直接写入系统剪贴板(宿主回调)
	res = callOK(t, m, id, "result.copy", map[string]any{"state": map[string]any{"result": "复制内容"}})
	if res.Clipboard != "" || clip.text != "复制内容" || clip.writes != 1 {
		t.Fatalf("复制结果异常: %+v clipboard=%q writes=%d", res, clip.text, clip.writes)
	}
	// 空结果复制返回业务失败且不写剪贴板
	res, err = m.Call(context.Background(), id, "result.copy", map[string]any{"state": map[string]any{"result": ""}})
	if err != nil || res.OK || clip.writes != 1 {
		t.Fatalf("空结果复制应返回业务失败: res=%+v err=%v writes=%d", res, err, clip.writes)
	}

	// notes.save: 保存两条便签, 列表按最新优先展示
	res = callOK(t, m, id, "notes.save", map[string]any{
		"state":  map[string]any{"text": "第一段内容"},
		"prompt": "第一条",
	})
	firstID, _ := res.State["selectedNote"].(string)
	if firstID == "" {
		t.Fatalf("保存后应选中新便签: %+v", res.State)
	}
	res = callOK(t, m, id, "notes.save", map[string]any{
		"state":  map[string]any{"text": "第二段内容"},
		"prompt": "第二条",
	})
	secondID, _ := res.State["selectedNote"].(string)
	notes, _ := res.State["notes"].([]any)
	if secondID == "" || secondID == firstID || len(notes) != 2 {
		t.Fatalf("第二次保存便签结果异常: %+v", res.State)
	}

	// 同名保存为更新(不新增)
	res = callOK(t, m, id, "notes.save", map[string]any{
		"state":  map[string]any{"text": "第二段内容（已修改）"},
		"prompt": "第二条",
	})
	if !strings.Contains(res.Message, "更新") || res.State["selectedNote"] != secondID {
		t.Fatalf("同名保存应更新原便签: %+v", res)
	}
	if list, _ := res.State["notes"].([]any); len(list) != 2 {
		t.Fatalf("同名保存不应新增便签: %+v", res.State)
	}

	// notes.load: 按选中项读取内容回填输入
	res = callOK(t, m, id, "notes.load", map[string]any{
		"state": map[string]any{"selectedNote": secondID},
	})
	if res.State["text"] != "第二段内容（已修改）" || res.State["result"] != "第二段内容（已修改）" {
		t.Fatalf("读取便签内容异常: %+v", res.State)
	}

	// 私有存储落盘 notes 键
	notesJSON, err := os.ReadFile(filepath.Join(info.DataDir, "notes.json"))
	if err != nil || !strings.Contains(string(notesJSON), "第二条") {
		t.Fatalf("便签应写入插件私有存储: err=%v content=%q", err, string(notesJSON))
	}

	// notes.delete: 删除选中项后选中项回退到剩余第一项
	res = callOK(t, m, id, "notes.delete", map[string]any{
		"state": map[string]any{"selectedNote": secondID},
	})
	left, _ := res.State["notes"].([]any)
	if len(left) != 1 || res.State["selectedNote"] != firstID {
		t.Fatalf("删除便签结果异常: %+v", res.State)
	}

	// notes.list: 无选中项时回退到第一项
	res = callOK(t, m, id, "notes.list", map[string]any{"state": map[string]any{"selectedNote": "not-exist"}})
	if res.State["selectedNote"] != firstID {
		t.Fatalf("notes.list 选中项回退异常: %+v", res.State)
	}

	// text.clear: 清空输入与结果
	res = callOK(t, m, id, "text.clear", map[string]any{"state": map[string]any{"text": "a", "result": "b"}})
	if res.State["text"] != "" || res.State["result"] != "" {
		t.Fatalf("清空结果异常: %+v", res.State)
	}

	// 插件日志记录了 JS 输出与调用过程
	logs, _ := m.Logs(id, 500)
	if !strings.Contains(logs, "[js] js-demo 后端已加载") || !strings.Contains(logs, "调用插件方法 text.stats") {
		t.Fatalf("内置 JS 示例插件日志不完整: %q", logs)
	}
}
