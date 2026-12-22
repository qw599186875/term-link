package pluginx

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"termlink/backend/model"
)

// nativeTestManifest 构造 native 后端测试清单。
func nativeTestManifest(id, entry string) map[string]any {
	mf := baseManifest(id, []string{"storage", "clipboard"}, 10)
	mf["backend"] = map[string]any{
		"type":        "native",
		"entry":       entry,
		"timeoutSecs": 10,
	}
	return mf
}

// writeNativeTestPlugin 在数据目录写入原生插件清单与已授权启用状态。
func writeNativeTestPlugin(t *testing.T, dataDir, id, entry string, perms, granted []string) {
	t.Helper()
	mf := nativeTestManifest(id, entry)
	mf["permissions"] = perms
	rawMF, err := json.Marshal(mf)
	if err != nil {
		t.Fatalf("序列化清单失败: %v", err)
	}
	dir := filepath.Join(dataDir, "plugins", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建插件目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), rawMF, 0o644); err != nil {
		t.Fatalf("写入 plugin.json 失败: %v", err)
	}
	sf := pluginStateFile{Plugins: map[string]pluginState{}}
	statePath := filepath.Join(dataDir, "plugins-state.json")
	if old, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(old, &sf)
	}
	if sf.Plugins == nil {
		sf.Plugins = map[string]pluginState{}
	}
	sf.Plugins[id] = pluginState{Enabled: true, Approved: true, Granted: granted}
	rawState, _ := json.Marshal(sf)
	if err := os.WriteFile(statePath, rawState, 0o644); err != nil {
		t.Fatalf("写入状态文件失败: %v", err)
	}
}

func TestNativeManifestValidation(t *testing.T) {
	// 合法 native 清单: 不要求入口文件存在, 且 entry 保持处理器标识
	raw, _ := json.Marshal(nativeTestManifest("com.test.native", "testhandler"))
	parsed, err := parseManifest(raw)
	if err != nil {
		t.Fatalf("解析 native 清单失败: %v", err)
	}
	noFiles := func(rel string) (bool, error) { return false, nil }
	if _, err := validateManifest(parsed, noFiles); err != nil {
		t.Fatalf("合法 native 清单校验失败: %v", err)
	}
	if parsed.Backend.Type != "native" || parsed.Backend.Entry != "testhandler" {
		t.Fatalf("native 后端字段异常: %+v", parsed.Backend)
	}

	cases := []struct {
		name   string
		mutate func(backend map[string]any)
		want   string
	}{
		{"填写 runtime", func(b map[string]any) { b["runtime"] = "python" }, "不应填写 runtime"},
		{"携带 args", func(b map[string]any) { b["args"] = []any{"x"} }, "不支持 args"},
		{"entry 路径穿越", func(b map[string]any) { b["entry"] = "../evil" }, "处理器标识"},
		{"entry 含斜杠", func(b map[string]any) { b["entry"] = "dir/handler" }, "处理器标识"},
		{"缺少 entry", func(b map[string]any) { delete(b, "entry") }, "处理器标识"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mf := nativeTestManifest("com.test.native", "testhandler")
			tc.mutate(mf["backend"].(map[string]any))
			raw, _ := json.Marshal(mf)
			p, err := parseManifest(raw)
			if err != nil {
				t.Fatalf("解析清单失败: %v", err)
			}
			if _, err := validateManifest(p, noFiles); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("预期错误包含 %q, 实际: %v", tc.want, err)
			}
		})
	}
}

func TestNativePluginLifecycleAndHostCall(t *testing.T) {
	const id = "com.test.nativedemo"
	dataDir := t.TempDir()
	writeNativeTestPlugin(t, dataDir, id, "testhandler", []string{"storage", "clipboard"}, []string{"storage", "clipboard"})

	clip := &clipStub{}
	handler := NativeHandlerFunc(func(ctx context.Context, method string, params map[string]any, host NativeHost) (map[string]any, error) {
		switch method {
		case "ping":
			return map[string]any{"ok": true, "message": "pong", "state": map[string]any{"v": params["v"]}}, nil
		case "host.storage":
			if _, err := host.Call("storage", "set", map[string]any{"key": "demo", "value": params["v"]}); err != nil {
				return nil, err
			}
			got, err := host.Call("storage", "get", map[string]any{"key": "demo"})
			if err != nil {
				return nil, err
			}
			container, _ := got.(map[string]any)
			return map[string]any{"ok": true, "message": "stored", "state": map[string]any{"value": container["value"]}}, nil
		case "host.deny":
			if _, err := host.Call("sessions", "list", map[string]any{}); err != nil {
				return map[string]any{"ok": true, "message": err.Error()}, nil
			}
			return map[string]any{"ok": true, "message": "allowed"}, nil
		case "copy":
			return map[string]any{"ok": true, "clipboard": "native-copy"}, nil
		case "panic":
			panic("boom")
		}
		return nil, nil
	})

	m := New(Options{
		DataDir:        dataDir,
		ClipboardSet:   clip.set,
		ClipboardGet:   clip.get,
		NativeHandlers: map[string]NativeHandler{"testhandler": handler},
	})
	t.Cleanup(m.Shutdown)
	if m.initErr != nil {
		t.Fatalf("pluginx.New 初始化失败: %v", m.initErr)
	}

	// 1) 基础调用: 参数透传、结果解析
	res, err := m.Call(context.Background(), id, "ping", map[string]any{"v": "你好"})
	if err != nil || !res.OK || res.Message != "pong" || res.State["v"] != "你好" {
		t.Fatalf("ping 调用异常: res=%+v err=%v", res, err)
	}

	// 2) 原生插件在列表中应显示运行中且 PID 为 0(无外部进程)
	list, err := m.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	found := false
	for _, p := range list {
		if p.ID == id {
			found = true
			if p.Status != model.PluginStatusRunning || p.PID != 0 || p.Backend.Type != "native" {
				t.Fatalf("原生插件状态异常: %+v", p)
			}
		}
	}
	if !found {
		t.Fatalf("原生测试插件未出现在列表: %+v", list)
	}

	// 3) NativeHost 走宿主 storage 能力并持久化到插件私有数据目录
	storeRes, err := m.Call(context.Background(), id, "host.storage", map[string]any{"v": "abc"})
	if err != nil || !storeRes.OK || storeRes.State["value"] != "abc" {
		t.Fatalf("host.storage 异常: res=%+v err=%v", storeRes, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "plugin-data", id, "demo.json")); err != nil {
		t.Fatalf("原生插件存储应写入插件私有目录: %v", err)
	}

	// 4) 未授权能力经统一 dispatchHostCall 拒绝
	denyRes, err := m.Call(context.Background(), id, "host.deny", nil)
	if err != nil || !denyRes.OK || !strings.Contains(denyRes.Message, "未获授权使用能力: sessions") {
		t.Fatalf("未授权能力应被拒绝: res=%+v err=%v", denyRes, err)
	}

	// 5) clipboard 结果按统一协议返回, 不自动写系统剪贴板
	copyRes, err := m.Call(context.Background(), id, "copy", nil)
	if err != nil || !copyRes.OK || copyRes.Clipboard != "native-copy" || clip.writes != 0 {
		t.Fatalf("clipboard 结果协议异常: res=%+v writes=%d err=%v", copyRes, clip.writes, err)
	}

	// 6) 处理器 panic 被捕获并转为错误, 不拖垮宿主, 之后仍可继续调用
	if _, err := m.Call(context.Background(), id, "panic", nil); err == nil || !strings.Contains(err.Error(), "原生插件执行异常") {
		t.Fatalf("panic 应被捕获为错误: %v", err)
	}
	if res, err := m.Call(context.Background(), id, "ping", map[string]any{"v": "again"}); err != nil || !res.OK {
		t.Fatalf("panic 后应仍可调用: res=%+v err=%v", res, err)
	}

	// 7) 插件日志写入方法调用记录
	logs, err := m.Logs(id, 200)
	if err != nil || !strings.Contains(logs, "原生") || !strings.Contains(logs, "ping") {
		t.Fatalf("插件日志缺少原生调用记录: err=%v logs=%q", err, logs)
	}

	// 8) 未注册处理器时启动应报明确错误
	m2 := New(Options{DataDir: dataDir})
	t.Cleanup(m2.Shutdown)
	if _, err := m2.Call(context.Background(), id, "ping", nil); err == nil || !strings.Contains(err.Error(), "原生插件处理器未注册") {
		t.Fatalf("未注册处理器应报错: %v", err)
	}
}
