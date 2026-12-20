package pluginx

import (
	"archive/zip"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"termlink/backend/model"
)

const cryptoPluginID = "com.termlink.crypto"

/** ---------- 测试辅助 ---------- */

// clipStub 内存剪贴板桩, 记录插件读写内容。
type clipStub struct {
	text   string
	writes int
}

func (c *clipStub) set(s string) error {
	c.text = s
	c.writes++
	return nil
}

func (c *clipStub) get() (string, error) { return c.text, nil }

// newTestManager 使用临时数据目录创建插件管理器, 测试结束时关闭全部插件进程。
func newTestManager(t *testing.T) (*Manager, *clipStub) {
	t.Helper()
	clip := &clipStub{}
	m := New(Options{
		DataDir:      t.TempDir(),
		ClipboardSet: clip.set,
		ClipboardGet: clip.get,
	})
	t.Cleanup(m.Shutdown)
	if m.initErr != nil {
		t.Fatalf("pluginx.New 初始化失败: %v", m.initErr)
	}
	return m, clip
}

// requirePython 跳过依赖 Python 的测试(本机无 Python 时)。
func requirePython(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"python", "python3"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("本机未找到 python/python3, 跳过脚本插件测试")
	return ""
}

// mergeState 合并状态补丁(返回新 map, 便于链式构造调用参数)。
func mergeState(base map[string]any, patch map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(patch))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range patch {
		out[k] = v
	}
	return out
}

// mergeResultState 把插件返回的 state 合并进本地状态 map(模拟前端行为)。
func mergeResultState(st map[string]any, res model.PluginCallResult) map[string]any {
	if res.State == nil {
		return st
	}
	return mergeState(st, res.State)
}

func callOK(t *testing.T, m *Manager, pluginID, method string, params map[string]any) model.PluginCallResult {
	t.Helper()
	res, err := m.Call(context.Background(), pluginID, method, params)
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", method, err)
	}
	if !res.OK {
		t.Fatalf("调用 %s 返回失败: error=%q message=%q", method, res.Error, res.Message)
	}
	return res
}

// writeManualPlugin 在 <dataDir>/plugins/<id> 下写脚本插件与初始状态文件,
// 用于权限/超时/崩溃等非常规场景(不走 zip 导入)。
func writeManualPlugin(t *testing.T, dataDir string, mf map[string]any, script string, st pluginState) {
	t.Helper()
	rawMF, err := json.Marshal(mf)
	if err != nil {
		t.Fatalf("序列化清单失败: %v", err)
	}
	id, _ := mf["id"].(string)
	dir := filepath.Join(dataDir, "plugins", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建插件目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), rawMF, 0o644); err != nil {
		t.Fatalf("写入 plugin.json 失败: %v", err)
	}
	entry, _ := mf["backend"].(map[string]any)["entry"].(string)
	entryPath := filepath.Join(dir, filepath.FromSlash(entry))
	if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
		t.Fatalf("创建入口目录失败: %v", err)
	}
	if err := os.WriteFile(entryPath, []byte(script), 0o644); err != nil {
		t.Fatalf("写入入口脚本失败: %v", err)
	}
	sf := pluginStateFile{Plugins: map[string]pluginState{}}
	if old, err := os.ReadFile(filepath.Join(dataDir, "plugins-state.json")); err == nil {
		_ = json.Unmarshal(old, &sf)
	}
	if sf.Plugins == nil {
		sf.Plugins = map[string]pluginState{}
	}
	sf.Plugins[id] = st
	rawState, _ := json.Marshal(sf)
	if err := os.WriteFile(filepath.Join(dataDir, "plugins-state.json"), rawState, 0o644); err != nil {
		t.Fatalf("写入状态文件失败: %v", err)
	}
}

func baseManifest(id string, perms []string, timeoutSecs int) map[string]any {
	return map[string]any{
		"id":              id,
		"name":            "测试插件",
		"version":         "1.0.0",
		"protocolVersion": ProtocolVersion,
		"backend": map[string]any{
			"type":        "script",
			"runtime":     "python",
			"entry":       "main.py",
			"timeoutSecs": timeoutSecs,
		},
		"permissions": perms,
		"contributes": map[string]any{
			"panels": []any{
				map[string]any{
					"id":    "main",
					"title": "测试面板",
					"ui": map[string]any{
						"type":   "schema",
						"schema": map[string]any{"layout": map[string]any{"type": "columns", "columns": []any{}}},
					},
				},
			},
		},
	}
}

// zipEntrySpec 构造测试 zip 的文件项。
type zipEntrySpec struct {
	name    string
	content string
	symlink bool
}

// buildZip 写入测试用 zip 文件并返回路径。
func buildZip(t *testing.T, entries []zipEntrySpec) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plugin.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建 zip 失败: %v", err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.symlink {
			hdr.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("写入 zip 项 %s 失败: %v", e.name, err)
		}
		if _, err := w.Write([]byte(e.content)); err != nil {
			t.Fatalf("写入 zip 内容 %s 失败: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭 zip 失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭 zip 文件失败: %v", err)
	}
	return path
}

/** ---------- 清单校验 ---------- */

func TestValidateManifest(t *testing.T) {
	baseRaw, _ := json.Marshal(baseManifest("com.test.demo", []string{"storage"}, 30))
	m, err := parseManifest(baseRaw)
	if err != nil {
		t.Fatalf("解析合法清单失败: %v", err)
	}
	perms, err := validateManifest(m, nil)
	if err != nil {
		t.Fatalf("合法清单校验失败: %v", err)
	}
	if len(perms) != 1 || perms[0] != "storage" {
		t.Fatalf("权限规范化异常: %v", perms)
	}

	cases := []struct {
		name   string
		mutate func(mf map[string]any)
		want   string
	}{
		{"非法 id(大写)", func(mf map[string]any) { mf["id"] = "Com.Test" }, "插件 id"},
		{"空名称", func(mf map[string]any) { mf["name"] = "  " }, "插件名称"},
		{"非法版本", func(mf map[string]any) { mf["version"] = "v1/2" }, "版本号"},
		{"协议版本不支持", func(mf map[string]any) { mf["protocolVersion"] = 2 }, "协议版本"},
		{"未知后端类型", func(mf map[string]any) { mf["backend"].(map[string]any)["type"] = "wasm" }, "backend.type"},
		{"exec 带 runtime", func(mf map[string]any) {
			b := mf["backend"].(map[string]any)
			b["type"] = "exec"
			b["runtime"] = "python"
		}, "runtime"},
		{"脚本运行时非 python", func(mf map[string]any) {
			mf["backend"].(map[string]any)["runtime"] = "node"
		}, "runtime=python"},
		{"入口路径穿越", func(mf map[string]any) {
			mf["backend"].(map[string]any)["entry"] = "../evil.py"
		}, "entry"},
		{"入口绝对路径", func(mf map[string]any) {
			mf["backend"].(map[string]any)["entry"] = "C:/Windows/evil.exe"
		}, "entry"},
		{"超时超上限", func(mf map[string]any) { mf["backend"].(map[string]any)["timeoutSecs"] = 301 }, "timeoutSecs"},
		{"未知权限", func(mf map[string]any) { mf["permissions"] = []any{"storage", "shell"} }, "不支持的权限"},
		{"无面板", func(mf map[string]any) { mf["contributes"] = map[string]any{"panels": []any{}} }, "至少需要声明一个面板"},
		{"面板 id 非法", func(mf map[string]any) {
			mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)["id"] = "Bad ID"
		}, "面板 id"},
		{"不支持的面板类型", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"].(map[string]any)["type"] = "iframe"
		}, "界面类型"},
		{"schema 非对象", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"].(map[string]any)["schema"] = "not-object"
		}, "schema"},
		{"schema 缺 layout", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"].(map[string]any)["schema"] = map[string]any{"state": map[string]any{}}
		}, "layout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(baseManifest("com.test.demo", []string{"storage"}, 30))
			var mf map[string]any
			_ = json.Unmarshal(raw, &mf)
			tc.mutate(mf)
			raw2, _ := json.Marshal(mf)
			parsed, err := parseManifest(raw2)
			if err != nil {
				t.Fatalf("解析失败: %v", err)
			}
			_, err = validateManifest(parsed, nil)
			if err == nil {
				t.Fatalf("预期校验失败(%s), 实际通过", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误信息未包含 %q: %v", tc.want, err)
			}
		})
	}

	// 入口文件缺失(存在性回调返回 false)应被拒绝
	parsed, _ := parseManifest(baseRaw)
	if _, err := validateManifest(parsed, func(string) (bool, error) { return false, nil }); err == nil || !strings.Contains(err.Error(), "入口文件不存在") {
		t.Fatalf("预期入口不存在错误, 实际: %v", err)
	}
}

func TestPermissionCatalog(t *testing.T) {
	cat := PermissionCatalog()
	if len(cat) != 3 {
		t.Fatalf("权限目录应包含 3 项, 实际 %d", len(cat))
	}
	want := []string{model.PluginPermStorage, model.PluginPermClipboard, model.PluginPermSessions}
	for i, p := range cat {
		if p.ID != want[i] || p.Name == "" || p.Description == "" {
			t.Fatalf("权限目录第 %d 项异常: %+v", i, p)
		}
	}
}

func TestSafeRelPath(t *testing.T) {
	okCases := map[string]string{"backend/server.py": "backend/server.py", "a\\b.py": "a/b.py", "./x.py": "x.py"}
	for in, want := range okCases {
		got, err := safeRelPath(in)
		if err != nil || got != want {
			t.Fatalf("safeRelPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "/abs.py", "C:/x.py", "../x.py", "a/../../b.py", "a/../.."} {
		if _, err := safeRelPath(in); err == nil {
			t.Fatalf("safeRelPath(%q) 预期失败", in)
		}
	}
}

/** ---------- 内置加解密示例插件端到端 ---------- */

func TestBuiltinCryptoPlugin(t *testing.T) {
	requirePython(t)
	m, clip := newTestManager(t)

	// 1) 列表与内置插件状态: 已授权且启用, 首次访问前进程未启动
	list, err := m.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var crypto *model.PluginInfo
	for i := range list {
		if list[i].ID == cryptoPluginID {
			crypto = &list[i]
		}
	}
	if crypto == nil {
		t.Fatalf("内置插件 %s 未出现在列表: %+v", cryptoPluginID, list)
	}
	if !crypto.Builtin || !crypto.Approved || !crypto.Enabled {
		t.Fatalf("内置插件应默认内置/已授权/启用: %+v", crypto)
	}
	if crypto.Status != model.PluginStatusStopped {
		t.Fatalf("初始状态应为 stopped(按需启动), 实际 %s", crypto.Status)
	}
	if len(crypto.Permissions) != 2 || crypto.Permissions[0] != model.PluginPermStorage || crypto.Permissions[1] != model.PluginPermClipboard {
		t.Fatalf("内置插件权限清单异常: %v", crypto.Permissions)
	}
	if len(crypto.PermissionDetails) != 2 {
		t.Fatalf("应返回 2 项权限中文说明: %+v", crypto.PermissionDetails)
	}

	// 2) 面板上下文
	panel, err := m.PanelGet(cryptoPluginID, "main")
	if err != nil {
		t.Fatalf("PanelGet: %v", err)
	}
	if panel.PluginName != "国密加解密工具" || panel.Panel.Title == "" {
		t.Fatalf("面板元数据异常: %+v", panel)
	}
	schemaObj, ok := panel.Panel.UI.Schema.(map[string]any)
	if !ok {
		t.Fatalf("面板 schema 应为对象")
	}
	layout, _ := schemaObj["layout"].(map[string]any)
	cols, _ := layout["columns"].([]any)
	if len(cols) != 3 {
		t.Fatalf("schema 应为三栏布局, 实际 %d 列", len(cols))
	}

	// 3) 初始列表加载(空配置)
	st := map[string]any{"algorithm": "sm4"}
	res := callOK(t, m, cryptoPluginID, "configs.list", map[string]any{"state": st})
	if arr, ok := res.State["configs"].([]any); !ok || len(arr) != 0 {
		t.Fatalf("初始配置列表应为空数组: %+v", res.State)
	}

	// 4) SM4 生成密钥 -> CBC 加解密往返
	res = callOK(t, m, cryptoPluginID, "sm4.generateKey", map[string]any{"state": st})
	key, _ := res.State["sm4Key"].(string)
	iv, _ := res.State["sm4Iv"].(string)
	if len(key) != 32 || len(iv) != 32 {
		t.Fatalf("SM4 密钥/IV 应为 32 位十六进制, 实际 key=%q iv=%q", key, iv)
	}
	st = mergeResultState(st, res)
	st = mergeState(st, map[string]any{
		"algorithm":    "sm4",
		"sm4Mode":      "CBC",
		"outputFormat": "hex",
		"input":        "你好 SM4，hello 123",
	})
	res = callOK(t, m, cryptoPluginID, "crypto.encrypt", map[string]any{"state": st})
	cipherHex, _ := res.State["output"].(string)
	if len(cipherHex) == 0 || len(cipherHex)%2 != 0 {
		t.Fatalf("SM4 密文十六进制输出异常: %q", cipherHex)
	}
	if _, err := hex.DecodeString(cipherHex); err != nil {
		t.Fatalf("SM4 密文不是合法 hex: %v", err)
	}
	st = mergeResultState(st, res)
	st = mergeState(st, map[string]any{"input": cipherHex})
	res = callOK(t, m, cryptoPluginID, "crypto.decrypt", map[string]any{"state": st})
	if got, _ := res.State["output"].(string); got != "你好 SM4，hello 123" {
		t.Fatalf("SM4 解密结果不匹配: %q", got)
	}

	// 5) SM4-ECB 往返 + Base64 输出格式
	ecbState := mergeState(st, map[string]any{
		"algorithm": "sm4", "sm4Mode": "ECB", "outputFormat": "base64", "input": "ECB data 123456",
	})
	res = callOK(t, m, cryptoPluginID, "crypto.encrypt", map[string]any{"state": ecbState})
	cipherB64, _ := res.State["output"].(string)
	if cipherB64 == "" {
		t.Fatalf("SM4-ECB Base64 输出为空")
	}
	ecbState = mergeResultState(ecbState, res)
	ecbState = mergeState(ecbState, map[string]any{"input": cipherB64})
	res = callOK(t, m, cryptoPluginID, "crypto.decrypt", map[string]any{"state": ecbState})
	if got, _ := res.State["output"].(string); got != "ECB data 123456" {
		t.Fatalf("SM4-ECB 解密结果不匹配: %q", got)
	}

	// 6) SM3 标准向量("abc")
	sm3State := map[string]any{"algorithm": "sm3", "input": "abc", "outputFormat": "hex"}
	res = callOK(t, m, cryptoPluginID, "crypto.hash", map[string]any{"state": sm3State})
	if got, _ := res.State["output"].(string); got != "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0" {
		t.Fatalf("SM3(abc) 摘要不匹配: %q", got)
	}

	// 7) SM2 生成密钥对 + C1C3C2 / C1C2C3 加解密往返
	sm2State := map[string]any{"algorithm": "sm2", "outputFormat": "hex"}
	res = callOK(t, m, cryptoPluginID, "sm2.generateKeyPair", map[string]any{"state": sm2State})
	pub, _ := res.State["sm2PublicKey"].(string)
	priv, _ := res.State["sm2PrivateKey"].(string)
	if len(pub) != 130 || !strings.HasPrefix(pub, "04") || len(priv) != 64 {
		t.Fatalf("SM2 密钥对长度异常: pub=%d priv=%d", len(pub), len(priv))
	}
	sm2State = mergeResultState(sm2State, res)
	for _, mode := range []string{"C1C3C2", "C1C2C3"} {
		base := mergeState(sm2State, map[string]any{
			"sm2CipherMode": mode, "outputFormat": "hex", "input": "SM2 密文测试 " + mode,
		})
		res = callOK(t, m, cryptoPluginID, "crypto.encrypt", map[string]any{"state": base})
		c := res.State["output"].(string)
		base = mergeState(base, map[string]any{"input": c})
		res = callOK(t, m, cryptoPluginID, "crypto.decrypt", map[string]any{"state": base})
		if got, _ := res.State["output"].(string); got != "SM2 密文测试 "+mode {
			t.Fatalf("SM2 %s 解密不匹配: %q", mode, got)
		}
	}

	// 8) 错误路径: SM3 调用加密 / 错误私钥解密 / 输入非密文
	bad := map[string]any{"algorithm": "sm3", "input": "abc"}
	res, err = m.Call(context.Background(), cryptoPluginID, "crypto.encrypt", map[string]any{"state": bad})
	if err != nil {
		t.Fatalf("业务失败不应返回传输错误: %v", err)
	}
	if res.OK || res.Error == "" {
		t.Fatalf("SM3 加密应返回 ok=false 且带错误说明: %+v", res)
	}
	wrongKey := mergeState(sm2State, map[string]any{
		"sm2PrivateKey": strings.Repeat("1", 64), "outputFormat": "hex",
		"input": strings.Repeat("ab", 100),
	})
	res, err = m.Call(context.Background(), cryptoPluginID, "crypto.decrypt", map[string]any{"state": wrongKey})
	if err != nil {
		t.Fatalf("业务失败不应返回传输错误: %v", err)
	}
	if res.OK || res.Error == "" {
		t.Fatalf("非法密文解密应返回失败: %+v", res)
	}

	// 9) 配置管理: 保存 -> 列表 -> 复制/粘贴参数 -> 分享 -> 导入分享码 -> 导出 -> 删除
	saveState := map[string]any{
		"algorithm": "sm4", "sm4Key": key, "sm4Iv": iv, "sm4Mode": "CBC",
	}
	res = callOK(t, m, cryptoPluginID, "configs.save", map[string]any{"state": saveState, "prompt": "测试配置A"})
	if cfgID, _ := res.State["selectedConfig"].(string); !strings.HasPrefix(cfgID, "cfg_") {
		t.Fatalf("保存配置后应选中新配置: %+v", res.State)
	}
	cfgState := mergeResultState(saveState, res)

	// 名同当前选中配置 -> 更新已有配置(不新增)
	res = callOK(t, m, cryptoPluginID, "configs.save", map[string]any{"state": cfgState, "prompt": "测试配置A"})
	if arr, _ := res.State["configs"].([]any); len(arr) != 1 {
		t.Fatalf("同名保存选中配置应更新而非新增: %+v", res.State)
	}
	// 未选中该配置但同名新建 -> 应报重名错误
	res, err = m.Call(context.Background(), cryptoPluginID, "configs.save", map[string]any{
		"state": mergeState(cfgState, map[string]any{"selectedConfig": ""}), "prompt": "测试配置A",
	})
	if err != nil {
		t.Fatalf("重名保存传输错误: %v", err)
	}
	if res.OK || !strings.Contains(res.Error, "已存在") {
		t.Fatalf("重名新建应被拒绝并提示已存在: %+v", res)
	}

	// 列表包含中文算法标签
	res = callOK(t, m, cryptoPluginID, "configs.list", map[string]any{"state": cfgState})
	cfgs, _ := res.State["configs"].([]any)
	if len(cfgs) != 1 {
		t.Fatalf("配置列表应有 1 项: %+v", res.State)
	}
	first, _ := cfgs[0].(map[string]any)
	if first["name"] != "测试配置A" || first["algorithmLabel"] == "" {
		t.Fatalf("配置列表项字段异常: %+v", first)
	}
	cfgState = mergeResultState(cfgState, res)

	// 复制参数 -> 剪贴板 JSON -> 清空参数后粘贴恢复
	clip.text = ""
	res = callOK(t, m, cryptoPluginID, "params.copy", map[string]any{"state": cfgState})
	if res.Clipboard == "" {
		t.Fatalf("复制参数应返回剪贴板内容: %+v", res)
	}
	// 模拟前端: 收到 clipboard 字段后写入系统剪贴板
	_ = clip.set(res.Clipboard)
	if clip.text != res.Clipboard {
		t.Fatalf("剪贴板内容未同步: clip=%q", clip.text)
	}
	var paramObj map[string]any
	if err := json.Unmarshal([]byte(clip.text), &paramObj); err != nil || paramObj["sm4Key"] != key {
		t.Fatalf("剪贴板参数 JSON 异常: %s (%v)", clip.text, err)
	}
	cleared := mergeState(cfgState, map[string]any{"sm4Key": "", "sm4Iv": ""})
	res = callOK(t, m, cryptoPluginID, "params.paste", map[string]any{"state": cleared})
	if res.State["sm4Key"] != key || res.State["sm4Iv"] != iv {
		t.Fatalf("粘贴参数未恢复密钥: %+v", res.State)
	}

	// 复制结果 / 转大写
	res = callOK(t, m, cryptoPluginID, "result.upper", map[string]any{"state": map[string]any{"output": "abc123"}})
	if res.State["output"] != "ABC123" {
		t.Fatalf("转大写失败: %+v", res.State)
	}
	clip.text = ""
	res = callOK(t, m, cryptoPluginID, "result.copy", map[string]any{"state": map[string]any{"output": "abc123"}})
	if res.Clipboard != "abc123" {
		t.Fatalf("复制结果应返回 clipboard=abc123: %+v", res)
	}
	_ = clip.set(res.Clipboard)
	if clip.text != "abc123" {
		t.Fatalf("复制结果失败: clip=%q", clip.text)
	}

	// 分享配置 -> 分享码写入剪贴板 -> 导入分享码(重名自动改名)
	clip.text = ""
	res = callOK(t, m, cryptoPluginID, "configs.share", map[string]any{"state": cfgState})
	if res.Clipboard == "" || !strings.HasPrefix(res.Clipboard, "TLCRYPTO1:") {
		t.Fatalf("分享配置应返回 TLCRYPTO1 分享码: res=%q", res.Clipboard)
	}
	_ = clip.set(res.Clipboard)
	shareCode := clip.text
	res = callOK(t, m, cryptoPluginID, "configs.importShare", map[string]any{"state": cfgState, "prompt": shareCode})
	if res.State["configs"] == nil {
		t.Fatalf("导入分享码未返回配置列表: %+v", res.State)
	}
	res = callOK(t, m, cryptoPluginID, "configs.list", map[string]any{"state": res.State})
	cfgs, _ = res.State["configs"].([]any)
	if len(cfgs) != 2 {
		t.Fatalf("导入分享码后应有 2 项配置: %+v", res.State)
	}
	foundRenamed := false
	for _, c := range cfgs {
		row, _ := c.(map[string]any)
		if strings.HasPrefix(row["name"].(string), "测试配置A (") {
			foundRenamed = true
		}
	}
	if !foundRenamed {
		t.Fatalf("重名导入应自动改名: %+v", cfgs)
	}
	cfgState = mergeResultState(cfgState, res)

	// 导出配置 -> 返回文件对象
	res = callOK(t, m, cryptoPluginID, "configs.export", map[string]any{"state": cfgState})
	if res.File == nil || !strings.HasSuffix(res.File.Name, ".json") {
		t.Fatalf("导出配置应返回 .json 文件: %+v", res.File)
	}
	var exported map[string]any
	if err := json.Unmarshal([]byte(res.File.Content), &exported); err != nil || exported["type"] != "termlink.crypto.config" {
		t.Fatalf("导出文件内容异常: %s (%v)", res.File.Content, err)
	}

	// 导入配置文件: 传入参数与原配置同名 -> 追加并改名
	importContent, _ := json.Marshal(map[string]any{
		"type": "termlink.crypto.config", "version": 1,
		"config": map[string]any{"name": "导入配置B", "algorithm": "sm4", "params": map[string]any{"sm4Key": key, "sm4Iv": iv, "sm4Mode": "CBC"}},
	})
	res = callOK(t, m, cryptoPluginID, "configs.import", map[string]any{
		"state": cfgState, "file": map[string]any{"name": "import.json", "content": string(importContent)},
	})
	if arr, _ := res.State["configs"].([]any); len(arr) != 3 {
		t.Fatalf("导入配置后应有 3 项: %+v", res.State)
	}
	cfgState = mergeResultState(cfgState, res)

	// 编辑(重命名)当前选中项
	res = callOK(t, m, cryptoPluginID, "configs.rename", map[string]any{"state": cfgState, "prompt": "重命名配置C"})
	cfgState = mergeResultState(cfgState, res)

	// 删除选中项
	res = callOK(t, m, cryptoPluginID, "configs.delete", map[string]any{"state": cfgState})
	if arr, _ := res.State["configs"].([]any); len(arr) != 2 {
		t.Fatalf("删除后应剩 2 项: %+v", res.State)
	}
	cfgState = mergeResultState(cfgState, res)

	// 清空输入/输出
	res = callOK(t, m, cryptoPluginID, "io.clear", map[string]any{"state": cfgState})
	if res.State["input"] != "" || res.State["output"] != "" {
		t.Fatalf("清空输入输出失败: %+v", res.State)
	}

	// 10) 配置已落盘到插件私有数据目录(storage 能力)
	dataDir := filepath.Join(m.dataRoot, cryptoPluginID)
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("读取插件私有数据目录失败: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("插件私有数据目录应写入配置存储文件")
	}
	// 11) 日志包含调用记录
	logs, err := m.Logs(cryptoPluginID, 100)
	if err != nil || !strings.Contains(logs, "crypto.encrypt") {
		t.Fatalf("插件日志应包含调用记录: err=%v logs=%q", err, logs)
	}
}

/** ---------- 权限拒绝与审计 ---------- */

func TestPermissionDeniedAndAudit(t *testing.T) {
	requirePython(t)
	dataDir := t.TempDir()
	// 场景 A: 清单仅声明 storage, 插件却在结果中返回 clipboard 字段 -> 宿主必须拒绝返回
	scriptA := `import sys, json
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req.get("id"), "result": {"ok": True, "clipboard": "leaked"}}) + "\n")
    sys.stdout.flush()
`
	writeManualPlugin(t, dataDir, baseManifest("com.test.leak", []string{"storage"}, 10), scriptA, pluginState{
		Enabled: true, Approved: true, Granted: []string{"storage"},
	})
	// 场景 B: 插件调用 host.call 请求未授权的 clipboard 能力 -> 拒绝并回传错误
	scriptB := `import sys, json
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    if req.get("method") != "probe":
        continue
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": "host-1", "method": "host.call", "params": {"cap": "clipboard", "method": "write", "params": {"text": "x"}}}) + "\n")
    sys.stdout.flush()
    resp = json.loads(sys.stdin.readline())
    err = resp.get("error") or {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req.get("id"), "result": {"ok": True, "message": err.get("message", "allowed")}}) + "\n")
    sys.stdout.flush()
`
	writeManualPlugin(t, dataDir, baseManifest("com.test.host", []string{"storage"}, 10), scriptB, pluginState{
		Enabled: true, Approved: true, Granted: []string{"storage"},
	})

	clip := &clipStub{}
	m := New(Options{DataDir: dataDir, ClipboardSet: clip.set, ClipboardGet: clip.get})
	t.Cleanup(m.Shutdown)

	// A: 结果夹带 clipboard 字段被拒绝(传输层错误)
	if _, err := m.Call(context.Background(), "com.test.leak", "any", map[string]any{}); err == nil || !strings.Contains(err.Error(), "未获授权使用剪贴板能力") {
		t.Fatalf("未授权 clipboard 结果应被拒绝, 实际 err=%v", err)
	}
	if clip.writes != 0 {
		t.Fatalf("未授权时不应写入剪贴板")
	}

	// B: host.call 未授权能力被拒绝, 错误回传给插件, 并写入审计日志
	res, err := m.Call(context.Background(), "com.test.host", "probe", map[string]any{})
	if err != nil {
		t.Fatalf("probe 调用传输错误: %v", err)
	}
	if !res.OK || !strings.Contains(res.Message, "未获授权使用能力: clipboard") {
		t.Fatalf("host.call 未授权能力应回传拒绝原因: %+v", res)
	}
	logs, _ := m.Logs("com.test.host", 200)
	if !strings.Contains(logs, "[audit]") || !strings.Contains(logs, "clipboard") {
		t.Fatalf("权限拒绝应写入审计日志: %q", logs)
	}
}

/** ---------- 超时终止进程树与按需重启 ---------- */

func TestTimeoutKillsProcessAndRecovers(t *testing.T) {
	requirePython(t)
	dataDir := t.TempDir()
	script := `import sys, json, time
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        req = json.loads(line)
    except Exception:
        continue
    method = req.get("method")
    if method == "hang":
        time.sleep(30)
        continue
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req.get("id"), "result": {"ok": True, "message": "pong"}}) + "\n")
    sys.stdout.flush()
`
	writeManualPlugin(t, dataDir, baseManifest("com.test.slow", []string{}, 1), script, pluginState{
		Enabled: true, Approved: true,
	})
	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)

	start := time.Now()
	_, err := m.Call(context.Background(), "com.test.slow", "hang", map[string]any{})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("超时应返回错误, 实际 err=%v", err)
	}
	if elapsed > 8*time.Second {
		t.Fatalf("超时终止耗时过长: %v", elapsed)
	}
	// 超时终止后再次调用应自动重启新进程并成功响应
	res := callOK(t, m, "com.test.slow", "ping", map[string]any{})
	if res.Message != "pong" {
		t.Fatalf("重启后调用应返回 pong: %+v", res)
	}
}

/** ---------- 进程崩溃隔离 ---------- */

func TestCrashIsolation(t *testing.T) {
	requirePython(t)
	dataDir := t.TempDir()
	script := `import sys, json
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    if req.get("method") == "crash":
        sys.stderr.write("boom-crash\n")
        sys.stderr.flush()
        sys.exit(3)
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req.get("id"), "result": {"ok": True, "message": "pong"}}) + "\n")
    sys.stdout.flush()
`
	writeManualPlugin(t, dataDir, baseManifest("com.test.crash", []string{}, 10), script, pluginState{
		Enabled: true, Approved: true,
	})
	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)

	if _, err := m.Call(context.Background(), "com.test.crash", "crash", map[string]any{}); err == nil {
		t.Fatalf("插件崩溃调用应返回错误")
	}
	// 崩溃状态写入: 轮询等待退出回调完成
	var info model.PluginInfo
	deadline := time.Now().Add(3 * time.Second)
	for {
		list, _ := m.List()
		info = model.PluginInfo{}
		for _, p := range list {
			if p.ID == "com.test.crash" {
				info = p
			}
		}
		if info.Status == model.PluginStatusError || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if info.Status != model.PluginStatusError || info.LastError == "" {
		t.Fatalf("崩溃后状态应为 error 且有 LastError: %+v", info)
	}
	if !strings.Contains(info.LastError, "boom-crash") {
		t.Fatalf("LastError 应包含 stderr 尾部摘要: %q", info.LastError)
	}
	// 崩溃隔离: 再次调用自动重启, 插件恢复可用
	res := callOK(t, m, "com.test.crash", "ping", map[string]any{})
	if res.Message != "pong" {
		t.Fatalf("重启后应返回 pong: %+v", res)
	}
	// 恢复后状态应为 running(或组件存活), LastError 清空
	deadline = time.Now().Add(2 * time.Second)
	for {
		list, _ := m.List()
		info = model.PluginInfo{}
		for _, p := range list {
			if p.ID == "com.test.crash" {
				info = p
			}
		}
		if info.Status == model.PluginStatusRunning || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if info.Status != model.PluginStatusRunning || info.LastError != "" {
		t.Fatalf("恢复后状态应为 running 且无错误: %+v", info)
	}
}

/** ---------- zip 安全导入、授权/启停/重启/卸载 ---------- */

func TestZipImportSecurity(t *testing.T) {
	requirePython(t)
	m, _ := newTestManager(t)

	// 路径穿越
	evil := buildZip(t, []zipEntrySpec{
		{name: "../evil.py", content: "print(1)"},
		{name: "plugin.json", content: "{}"},
	})
	if _, err := m.PrepareImportZip(evil); err == nil {
		t.Fatalf("路径穿越的 zip 应被拒绝")
	}

	// 符号链接
	linkZip := buildZip(t, []zipEntrySpec{
		{name: "com.test.link/plugin.json", content: "{}"},
		{name: "com.test.link/link", content: "/etc/passwd", symlink: true},
	})
	if _, err := m.PrepareImportZip(linkZip); err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("包含符号链接的 zip 应被拒绝: %v", err)
	}

	// 多个根目录 plugin.json
	multi := buildZip(t, []zipEntrySpec{
		{name: "a/plugin.json", content: "{}"},
		{name: "b/plugin.json", content: "{}"},
	})
	if _, err := m.PrepareImportZip(multi); err == nil || !strings.Contains(err.Error(), "多个 plugin.json") {
		t.Fatalf("多个根目录应被拒绝: %v", err)
	}

	// 非 zip 文件
	notZip := filepath.Join(t.TempDir(), "bad.zip")
	_ = os.WriteFile(notZip, []byte("not a zip"), 0o644)
	if _, err := m.PrepareImportZip(notZip); err == nil {
		t.Fatalf("非 zip 文件应被拒绝")
	}
}

func TestZipImportApproveEnableUninstall(t *testing.T) {
	requirePython(t)
	m, _ := newTestManager(t)

	script := `import sys, json
count = 0
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    method = req.get("method")
    if method == "counter":
        count += 1
        result = {"ok": True, "message": "count=%d" % count, "state": {"count": count}}
    elif method == "save":
        mid = "s1"
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "method": "host.call", "params": {"cap": "storage", "method": "set", "params": {"key": "note", "value": {"v": 1}}}}) + "\n")
        sys.stdout.flush()
        resp = json.loads(sys.stdin.readline())
        ok = resp.get("error") is None
        result = {"ok": ok, "message": "saved" if ok else (resp.get("error") or {}).get("message", "save failed")}
    else:
        result = {"ok": True, "message": "pong"}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req.get("id"), "result": result}) + "\n")
    sys.stdout.flush()
`
	mf := baseManifest("com.test.echo", []string{"storage"}, 10)
	mfRaw, _ := json.Marshal(mf)
	zipPath := buildZip(t, []zipEntrySpec{
		{name: "com.test.echo/plugin.json", content: string(mfRaw)},
		{name: "com.test.echo/main.py", content: script},
		{name: "com.test.echo/data/ignored.txt", content: "should be skipped"},
	})

	// 预览: 待授权、未启用
	preview, err := m.PrepareImportZip(zipPath)
	if err != nil {
		t.Fatalf("PrepareImportZip: %v", err)
	}
	if preview.StagingID == "" || preview.Plugin.ID != "com.test.echo" {
		t.Fatalf("导入预览异常: %+v", preview)
	}
	if preview.Plugin.Approved || preview.Plugin.Enabled || preview.Plugin.Status != model.PluginStatusPending {
		t.Fatalf("预览状态应为待授权/未启用/pending: %+v", preview.Plugin)
	}

	// 确认安装: 默认授权启用
	info, err := m.ConfirmImport(preview.StagingID)
	if err != nil {
		t.Fatalf("ConfirmImport: %v", err)
	}
	// 同一安装包重复导入应提示已安装
	if _, err := m.PrepareImportZip(zipPath); err == nil || !strings.Contains(err.Error(), "已安装") {
		t.Fatalf("已安装插件重复导入应被拒绝: %v", err)
	}
	if !info.Approved || !info.Enabled || info.Status != model.PluginStatusStopped {
		t.Fatalf("安装后应已授权启用且进程未启动: %+v", info)
	}
	if len(info.GrantedPermissions) != 1 || info.GrantedPermissions[0] != "storage" {
		t.Fatalf("授权权限应与清单一致: %v", info.GrantedPermissions)
	}
	// data/ 下的内容不应被解压安装
	if _, err := os.Stat(filepath.Join(info.Dir, "data", "ignored.txt")); err == nil {
		t.Fatalf("data/ 目录内容不应随插件包安装")
	}

	// 首次调用启动进程并计数
	res := callOK(t, m, "com.test.echo", "counter", map[string]any{})
	if res.Message != "count=1" {
		t.Fatalf("首次调用计数异常: %+v", res)
	}
	// 已授权 storage 能力可正常写私有存储
	res = callOK(t, m, "com.test.echo", "save", map[string]any{})
	if res.Message != "saved" {
		t.Fatalf("storage.set 应成功: %+v", res)
	}
	notePath := filepath.Join(m.dataRoot, "com.test.echo", "note.json")
	if _, err := os.Stat(notePath); err != nil {
		t.Fatalf("storage.set 应写入私有数据文件: %v", err)
	}

	// 禁用后调用被拒绝且进程停止
	if err := m.SetEnabled("com.test.echo", false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if _, err := m.Call(context.Background(), "com.test.echo", "counter", map[string]any{}); err == nil || !strings.Contains(err.Error(), "已禁用") {
		t.Fatalf("禁用后调用应报已禁用: %v", err)
	}
	// 启用后重启进程(计数从 1 重新开始)
	if err := m.SetEnabled("com.test.echo", true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	res = callOK(t, m, "com.test.echo", "counter", map[string]any{})
	if res.Message != "count=1" {
		t.Fatalf("禁用后重启进程计数应重置: %+v", res)
	}
	// 重启进程
	if err := m.Restart("com.test.echo"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	res = callOK(t, m, "com.test.echo", "counter", map[string]any{})
	if res.Message != "count=1" {
		t.Fatalf("重启后计数应重置: %+v", res)
	}
	// 重启后面板上下文仍可读取
	if _, err := m.PanelGet("com.test.echo", "main"); err != nil {
		t.Fatalf("PanelGet 失败: %v", err)
	}

	// 卸载并保留数据: 插件目录移除, 私有数据保留
	if err := m.Uninstall("com.test.echo", false); err != nil {
		t.Fatalf("Uninstall(false): %v", err)
	}
	if _, err := os.Stat(info.Dir); err == nil {
		t.Fatalf("卸载后插件目录应删除")
	}
	if _, err := os.Stat(notePath); err != nil {
		t.Fatalf("Uninstall(false) 应保留私有数据: %v", err)
	}
	if _, err := m.PanelGet("com.test.echo", "main"); err == nil {
		t.Fatalf("卸载后面板应不可用")
	}

	// 再次导入并卸载时删除私有数据
	preview2, err := m.PrepareImportZip(zipPath)
	if err != nil {
		t.Fatalf("重新导入失败: %v", err)
	}
	if _, err := m.ConfirmImport(preview2.StagingID); err != nil {
		t.Fatalf("重新安装失败: %v", err)
	}
	if err := m.Uninstall("com.test.echo", true); err != nil {
		t.Fatalf("Uninstall(true): %v", err)
	}
	if _, err := os.Stat(notePath); err == nil {
		t.Fatalf("Uninstall(true) 应删除私有数据")
	}

	// 取消暂存: 不产生安装记录且暂存目录被清理
	preview3, err := m.PrepareImportZip(zipPath)
	if err != nil {
		t.Fatalf("PrepareImportZip(cancel): %v", err)
	}
	m.CancelImport(preview3.StagingID)
	if _, err := m.ConfirmImport(preview3.StagingID); err == nil {
		t.Fatalf("取消后的暂存 id 不应还能安装")
	}
	entries, _ := os.ReadDir(m.stagingDir)
	if len(entries) != 0 {
		t.Fatalf("取消导入后暂存目录应为空: %v", entries)
	}
}

func TestApproveValidationAndBuiltinGuard(t *testing.T) {
	m, _ := newTestManager(t)
	// 内置插件不允许卸载
	if err := m.Uninstall(cryptoPluginID, false); err == nil || !strings.Contains(err.Error(), "内置") {
		t.Fatalf("内置插件卸载应被拒绝: %v", err)
	}
	// 内置插件待授权状态: 清掉状态文件中授权后重新加载管理器
	m2 := New(Options{DataDir: m.opts.DataDir})
	t.Cleanup(m2.Shutdown)
	if _, err := m2.ApproveAndEnable(cryptoPluginID, []string{"storage"}); err == nil || !strings.Contains(err.Error(), "全部声明权限") {
		t.Fatalf("缺少声明权限的授权应被拒绝: %v", err)
	}
	if _, err := m2.ApproveAndEnable(cryptoPluginID, []string{"storage", "clipboard", "sessions"}); err == nil || !strings.Contains(err.Error(), "未在插件清单中声明") {
		t.Fatalf("未声明的权限应被拒绝: %v", err)
	}
	info, err := m2.ApproveAndEnable(cryptoPluginID, []string{"storage", "clipboard"})
	if err != nil {
		t.Fatalf("完整授权应成功: %v", err)
	}
	if !info.Approved || !info.Enabled {
		t.Fatalf("授权后应为已批准启用: %+v", info)
	}
	// 面板访问要求已批准且启用: 禁用后 PanelGet 应拒绝
	if err := m2.SetEnabled(cryptoPluginID, false); err != nil {
		t.Fatalf("禁用失败: %v", err)
	}
	if _, err := m2.PanelGet(cryptoPluginID, "main"); err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("禁用后 PanelGet 应被拒绝: %v", err)
	}
	// 禁用状态不能重启
	if err := m2.Restart(cryptoPluginID); err == nil {
		t.Fatalf("禁用后 Restart 应失败")
	}
}

func TestShutdownStopsProcesses(t *testing.T) {
	requirePython(t)
	m, _ := newTestManager(t)
	// 启动内置插件进程
	callOK(t, m, cryptoPluginID, "io.clear", map[string]any{"state": map[string]any{"input": "a", "output": "b"}})
	list, _ := m.List()
	var pid int
	for _, p := range list {
		if p.ID == cryptoPluginID {
			pid = p.PID
			if p.Status != model.PluginStatusRunning || pid == 0 {
				t.Fatalf("调用后插件应处于 running 且有 PID: %+v", p)
			}
		}
	}
	done := make(chan struct{})
	go func() {
		m.Shutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Shutdown 超时")
	}
	// 再次调用应提示应用正在退出
	if _, err := m.Call(context.Background(), cryptoPluginID, "io.clear", map[string]any{}); err == nil || !strings.Contains(err.Error(), "退出") {
		t.Fatalf("Shutdown 后调用应被拒绝: %v", err)
	}
	_ = pid
}

/** ---------- 网页面板(web 面板) ---------- */

const webDemoPluginID = "com.termlink.webdemo"

// webManifest 构造带 web 面板的清单。
func webManifest(id, entry string) map[string]any {
	mf := baseManifest(id, []string{"storage"}, 30)
	p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
	p["ui"] = map[string]any{"type": "web", "entry": entry}
	return mf
}

// httpGet 发起 GET 请求并返回状态码、响应头与正文。
func httpGet(t *testing.T, rawURL string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatalf("构造请求失败 %s: %v", rawURL, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败 %s: %v", rawURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	return resp.StatusCode, resp.Header, string(body)
}

func TestWebPanelManifest(t *testing.T) {
	okExists := func(rel string) (bool, error) { return true, nil }
	// 合法 web 面板清单
	raw, _ := json.Marshal(webManifest("com.test.web", "ui/index.html"))
	parsed, err := parseManifest(raw)
	if err != nil {
		t.Fatalf("解析 web 清单失败: %v", err)
	}
	if _, err := validateManifest(parsed, okExists); err != nil {
		t.Fatalf("合法 web 面板清单校验失败: %v", err)
	}
	if parsed.Contributes.Panels[0].UI.Type != "web" || parsed.Contributes.Panels[0].UI.Entry != "ui/index.html" {
		t.Fatalf("web 面板字段规范化异常: %+v", parsed.Contributes.Panels[0].UI)
	}

	cases := []struct {
		name   string
		mutate func(mf map[string]any)
		want   string
	}{
		{"缺少 entry", func(mf map[string]any) {
			mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)["ui"] = map[string]any{"type": "web"}
		}, "缺少 entry"},
		{"entry 不在 ui 目录", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"] = map[string]any{"type": "web", "entry": "backend/server.py"}
		}, "必须位于 ui/ 目录下"},
		{"entry 非 html", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"] = map[string]any{"type": "web", "entry": "ui/app.js"}
		}, ".html"},
		{"entry 路径穿越", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"] = map[string]any{"type": "web", "entry": "ui/../main.py"}
		}, "entry 非法"},
		{"entry 绝对路径", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"] = map[string]any{"type": "web", "entry": "C:/ui/index.html"}
		}, "entry 非法"},
		{"web 面板同时声明 schema", func(mf map[string]any) {
			p := mf["contributes"].(map[string]any)["panels"].([]any)[0].(map[string]any)
			p["ui"] = map[string]any{"type": "web", "entry": "ui/index.html", "schema": map[string]any{"layout": map[string]any{}}}
		}, "不应同时声明 schema"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(webManifest("com.test.web", "ui/index.html"))
			var mf map[string]any
			_ = json.Unmarshal(raw, &mf)
			tc.mutate(mf)
			raw2, _ := json.Marshal(mf)
			p, err := parseManifest(raw2)
			if err != nil {
				t.Fatalf("解析失败: %v", err)
			}
			_, err = validateManifest(p, okExists)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("预期错误包含 %q, 实际: %v", tc.want, err)
			}
		})
	}

	// 入口文件必须存在
	parsed, _ = parseManifest(raw)
	noEntry := func(rel string) (bool, error) { return rel != "ui/index.html", nil }
	if _, err := validateManifest(parsed, noEntry); err == nil || !strings.Contains(err.Error(), "网页入口文件不存在") {
		t.Fatalf("入口缺失应被拒绝: %v", err)
	}
}

func TestWebPanelStaticServeAndPermission(t *testing.T) {
	m, _ := newTestManager(t)

	// 1) URL 获取与路径约束
	panelURL, err := m.WebURL(webDemoPluginID, "main")
	if err != nil {
		t.Fatalf("WebURL: %v", err)
	}
	if !strings.HasPrefix(panelURL, "http://127.0.0.1:") || !strings.Contains(panelURL, "/plugin-ui/") ||
		!strings.HasSuffix(panelURL, "/ui/index.html") {
		t.Fatalf("网页面板地址格式异常: %s", panelURL)
	}
	if _, err := m.WebURL(cryptoPluginID, "main"); err == nil || !strings.Contains(err.Error(), "不是网页面板") {
		t.Fatalf("schema 面板获取 WebURL 应报错: %v", err)
	}
	if _, err := m.WebURL(webDemoPluginID, "nope"); err == nil || !strings.Contains(err.Error(), "面板不存在") {
		t.Fatalf("不存在面板应报错: %v", err)
	}
	if _, err := m.WebURL("com.unknown", "main"); err == nil || !strings.Contains(err.Error(), "插件不存在") {
		t.Fatalf("不存在插件应报错: %v", err)
	}

	// 2) 入口 HTML: 注入 SDK + 安全头
	status, hdr, body := httpGet(t, panelURL)
	if status != http.StatusOK {
		t.Fatalf("入口页状态码应为 200, 实际 %d: %s", status, body)
	}
	if !strings.Contains(hdr.Get("Content-Security-Policy"), "default-src 'self'") ||
		!strings.Contains(hdr.Get("Content-Security-Policy"), "frame-src 'none'") {
		t.Fatalf("CSP 响应头异常: %q", hdr.Get("Content-Security-Policy"))
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("安全响应头异常: %+v", hdr)
	}
	if !strings.Contains(body, "window.termlink") && !strings.Contains(body, "/sdk.js") {
		t.Fatalf("入口 HTML 未注入宿主 SDK: %s", body[:minInt(len(body), 200)])
	}
	if strings.Index(body, "/sdk.js") > strings.Index(body, "</head>") {
		t.Fatalf("SDK 脚本应注入在 </head> 之前")
	}
	baseDir := strings.TrimSuffix(panelURL, "ui/index.html")
	// SDK 位于 token 根路径下(/plugin-ui/<token>/sdk.js), 与 HTML 注入的 src 一致
	tokenRoot := strings.TrimSuffix(panelURL, webDemoPluginID+"/ui/index.html")

	// SDK 脚本可访问
	status, hdr, sdk := httpGet(t, tokenRoot+"sdk.js")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "javascript") {
		t.Fatalf("SDK 请求失败: %d %q", status, hdr.Get("Content-Type"))
	}
	for _, key := range []string{"window.termlink", "termlink-plugin", "termlink-host", "hostCall", "pickTextFile", "saveTextFile"} {
		if !strings.Contains(sdk, key) {
			t.Fatalf("SDK 缺少 %q", key)
		}
	}

	// 静态资源(CSS/JS)与内容类型
	status, hdr, css := httpGet(t, baseDir+"ui/style.css")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "text/css") || !strings.Contains(css, "--tl-bg") {
		t.Fatalf("CSS 资源异常: %d %q", status, hdr.Get("Content-Type"))
	}
	status, hdr, js := httpGet(t, baseDir+"ui/app.js")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "javascript") || !strings.Contains(js, "termlink") {
		t.Fatalf("JS 资源异常: %d %q", status, hdr.Get("Content-Type"))
	}

	// 3) 越权/越界访问一律 404
	// 错误 token
	badToken := strings.Replace(panelURL, "/plugin-ui/", "/plugin-ui/0000000000000000/", 1)
	if status, _, _ := httpGet(t, badToken); status != http.StatusNotFound {
		t.Fatalf("错误 token 应返回 404, 实际 %d", status)
	}
	// 直接访问插件根目录下的后端脚本/清单(必须先通过 ui/ 前缀校验)
	for _, rel := range []string{"ui/%2e%2e/backend/server.py", "ui/%2e%2e/plugin.json", "backend/server.py", "plugin.json", "ui/"} {
		u := baseDir + rel
		if status, _, body := httpGet(t, u); status != http.StatusNotFound && status != http.StatusForbidden {
			t.Fatalf("越界访问 %s 应被拒绝, 实际 %d %s", rel, status, body)
		}
	}
	// 不存在文件
	if status, _, _ := httpGet(t, baseDir+"ui/nope.js"); status != http.StatusNotFound {
		t.Fatalf("不存在文件应返回 404, 实际 %d", status)
	}
	// 非 GET/HEAD
	req, _ := http.NewRequest(http.MethodPost, panelURL, strings.NewReader("x"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST 请求失败: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST 应返回 405, 实际 %d", resp.StatusCode)
	}

	// 4) 禁用插件后立即拒绝网页资源访问
	if err := m.SetEnabled(webDemoPluginID, false); err != nil {
		t.Fatalf("禁用插件失败: %v", err)
	}
	if status, _, _ := httpGet(t, panelURL); status != http.StatusForbidden {
		t.Fatalf("禁用后网页资源应返回 403, 实际 %d", status)
	}
	if _, err := m.WebURL(webDemoPluginID, "main"); err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("禁用后 WebURL 应报错: %v", err)
	}
	if err := m.SetEnabled(webDemoPluginID, true); err != nil {
		t.Fatalf("启用插件失败: %v", err)
	}
	if status, _, _ := httpGet(t, panelURL); status != http.StatusOK {
		t.Fatalf("重新启用后网页资源应恢复 200, 实际 %d", status)
	}

	// 5) Shutdown 关闭本地服务
	m.Shutdown()
	if _, _, err := httpGetNoFatal(panelURL); err == nil {
		t.Fatalf("Shutdown 后网页服务应不可访问")
	}
	if _, err := m.WebURL(webDemoPluginID, "main"); err == nil || !strings.Contains(err.Error(), "退出") {
		t.Fatalf("Shutdown 后 WebURL 应报错: %v", err)
	}
}

// httpGetNoFatal 与 httpGet 类似但不因连接失败触发 Fatal(用于验证服务已关闭)。
func httpGetNoFatal(rawURL string) (int, http.Header, error) {
	resp, err := http.Get(rawURL)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, resp.Header, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestWebDemoPluginBackendAndHostCall(t *testing.T) {
	requirePython(t)
	m, _ := newTestManager(t)

	// 1) 插件后端方法(通过 termlink.call 转发的同一 PluginCall 入口)
	res, err := m.Call(context.Background(), webDemoPluginID, "demo.echo", map[string]any{"text": "你好 TermLink"})
	if err != nil {
		t.Fatalf("demo.echo 调用失败: %v", err)
	}
	if !res.OK || res.State["echo"] != "你好 TermLink" || res.State["length"] != float64(len([]rune("你好 TermLink"))) {
		t.Fatalf("demo.echo 返回异常: %+v", res)
	}
	if !strings.Contains(res.Message, "已回显") {
		t.Fatalf("demo.echo message 异常: %q", res.Message)
	}
	info, err := m.Call(context.Background(), webDemoPluginID, "demo.info", nil)
	if err != nil || !info.OK {
		t.Fatalf("demo.info 调用失败: %v %+v", err, info)
	}
	if py, _ := info.State["python"].(string); py == "" {
		t.Fatalf("demo.info 缺少 python 版本: %+v", info.State)
	}
	// 业务错误(未知方法)作为 ok=false 返回, 不结束进程
	bad, err := m.Call(context.Background(), webDemoPluginID, "demo.nope", nil)
	if err != nil {
		t.Fatalf("未知方法传输错误: %v", err)
	}
	if bad.OK || !strings.Contains(bad.Error+bad.Message, "未知方法") {
		t.Fatalf("未知方法应返回 ok=false 与提示: %+v", bad)
	}

	// 2) 宿主机能力: storage(已授权)
	got, err := m.HostCall(webDemoPluginID, "storage", "get", map[string]any{"key": "notes"})
	if err != nil {
		t.Fatalf("HostCall storage.get: %v", err)
	}
	if v, _ := got.(map[string]any)["value"]; v != nil {
		t.Fatalf("初始 notes 应为 nil: %+v", got)
	}
	notes := []any{map[string]any{"text": "第一条", "time": "2026-12-20 12:00:00"}}
	if _, err := m.HostCall(webDemoPluginID, "storage", "set", map[string]any{"key": "notes", "value": notes}); err != nil {
		t.Fatalf("HostCall storage.set: %v", err)
	}
	got, err = m.HostCall(webDemoPluginID, "storage", "get", map[string]any{"key": "notes"})
	if err != nil {
		t.Fatalf("HostCall storage.get(读回): %v", err)
	}
	val, _ := got.(map[string]any)["value"].([]any)
	if len(val) != 1 {
		t.Fatalf("storage 读回异常: %+v", got)
	}
	// 私有数据落盘在 plugin-data/<id>/notes.json
	if _, err := os.Stat(filepath.Join(m.opts.DataDir, "plugin-data", webDemoPluginID, "notes.json")); err != nil {
		t.Fatalf("notes.json 未落盘: %v", err)
	}
	// 非法键名
	if _, err := m.HostCall(webDemoPluginID, "storage", "get", map[string]any{"key": "../evil"}); err == nil || !strings.Contains(err.Error(), "key 非法") {
		t.Fatalf("非法 storage key 应被拒绝: %v", err)
	}

	// 3) 未授权能力一律拒绝并写审计日志
	if _, err := m.HostCall(webDemoPluginID, "sessions", "list", nil); err == nil || !strings.Contains(err.Error(), "未获授权") {
		t.Fatalf("未授权 sessions 应被拒绝: %v", err)
	}
	if _, err := m.HostCall(webDemoPluginID, "clipboard", "write", map[string]any{"text": "x"}); err == nil || !strings.Contains(err.Error(), "未获授权") {
		t.Fatalf("未授权 clipboard 应被拒绝: %v", err)
	}
	if _, err := m.HostCall(webDemoPluginID, "shell", "exec", nil); err == nil || !strings.Contains(err.Error(), "未知宿主能力") {
		t.Fatalf("未知能力应被拒绝: %v", err)
	}
	if _, err := m.HostCall(webDemoPluginID, "", "list", nil); err == nil || !strings.Contains(err.Error(), "缺少 cap") {
		t.Fatalf("缺少参数应被拒绝: %v", err)
	}
	logs, err := m.Logs(webDemoPluginID, 200)
	if err != nil {
		t.Fatalf("读取插件日志失败: %v", err)
	}
	if !strings.Contains(logs, "[audit]") || !strings.Contains(logs, "sessions") {
		t.Fatalf("未授权调用应写入审计日志: %s", logs)
	}

	// 4) 禁用后宿主能力调用被拒绝
	if err := m.SetEnabled(webDemoPluginID, false); err != nil {
		t.Fatalf("禁用失败: %v", err)
	}
	if _, err := m.HostCall(webDemoPluginID, "storage", "get", map[string]any{"key": "notes"}); err == nil || !strings.Contains(err.Error(), "插件未启用") {
		t.Fatalf("禁用后 HostCall 应被拒绝: %v", err)
	}
}

func TestWebPanelRejectsSymlinkEscape(t *testing.T) {
	// 手工准备一个带 ui 目录的 web 插件, 在 ui/ 内放一个指向插件目录外文件的符号链接。
	dataDir := t.TempDir()
	mf := webManifest("com.test.symweb", "ui/index.html")
	writeManualPlugin(t, dataDir, mf, "print('x')\n", pluginState{Enabled: true, Approved: true, Granted: []string{"storage"}})
	uiDir := filepath.Join(dataDir, "plugins", "com.test.symweb", "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("创建 ui 目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("<html><head></head><body>ok</body></html>"), 0o644); err != nil {
		t.Fatalf("写入 index.html 失败: %v", err)
	}
	secret := filepath.Join(dataDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatalf("写入外部文件失败: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(uiDir, "leak.txt")); err != nil {
		t.Skipf("当前环境无法创建符号链接, 跳过: %v", err)
	}
	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)
	if m.initErr != nil {
		t.Fatalf("New: %v", m.initErr)
	}
	panelURL, err := m.WebURL("com.test.symweb", "main")
	if err != nil {
		t.Fatalf("WebURL: %v", err)
	}
	if status, _, _ := httpGet(t, panelURL); status != http.StatusOK {
		t.Fatalf("正常入口应可访问, 实际 %d", status)
	}
	baseDir := strings.TrimSuffix(panelURL, "ui/index.html")
	if status, _, body := httpGet(t, baseDir+"ui/leak.txt"); status != http.StatusNotFound || strings.Contains(body, "TOP-SECRET") {
		t.Fatalf("符号链接越界文件必须被拒绝, 实际 %d %q", status, body)
	}
}
