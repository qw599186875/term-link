package pluginx

import (
	"encoding/json"
	"strings"
	"testing"

	"termlink/backend/model"
)

/** ---------- 清单校验: contributes.capabilities ---------- */

// validCapability 构造一条合法的能力包声明(供校验用例复制修改)。
func validCapability() map[string]any {
	return map[string]any{
		"id":            "notes.report",
		"name":          "便签概览",
		"description":   "统计便签数量与字符数",
		"method":        "cap.report",
		"previewMethod": "cap.report.preview",
		"preview":       true,
		"risk":          "read",
		"tags":          []any{"demo", "notes"},
		"inputSchema":   map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

func setCapabilities(mf map[string]any, caps []any) {
	mf["contributes"].(map[string]any)["capabilities"] = caps
}

func capAt(mf map[string]any, i int) map[string]any {
	return mf["contributes"].(map[string]any)["capabilities"].([]any)[i].(map[string]any)
}

func TestValidateManifestCapabilities(t *testing.T) {
	// 1) 合法能力: previewMethod 存在时自动标记 Preview=true。
	mf := baseManifest("com.test.demo", []string{"storage"}, 30)
	setCapabilities(mf, []any{validCapability()})
	raw, _ := json.Marshal(mf)
	parsed, err := parseManifest(raw)
	if err != nil {
		t.Fatalf("解析合法清单失败: %v", err)
	}
	if _, err := validateManifest(parsed, nil); err != nil {
		t.Fatalf("合法能力包校验失败: %v", err)
	}
	if len(parsed.Contributes.Capabilities) != 1 {
		t.Fatalf("能力包数量异常: %+v", parsed.Contributes.Capabilities)
	}
	cap0 := parsed.Contributes.Capabilities[0]
	if !cap0.Preview || cap0.PreviewMethod != "cap.report.preview" || cap0.Risk != model.PluginToolRiskRead {
		t.Errorf("能力包规范化结果异常: %+v", cap0)
	}

	// 2) risk 缺省按 write 处理; 只声明 previewMethod(不写 preview 字段)也视为支持预览; tags 去空/去重/去空白。
	c2 := validCapability()
	delete(c2, "risk")
	delete(c2, "preview")
	c2["tags"] = []any{" demo ", "", "notes", "demo", "   "}
	mf2 := baseManifest("com.test.demo", []string{"storage"}, 30)
	setCapabilities(mf2, []any{c2})
	raw2, _ := json.Marshal(mf2)
	parsed2, err := parseManifest(raw2)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if _, err := validateManifest(parsed2, nil); err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	got2 := parsed2.Contributes.Capabilities[0]
	if got2.Risk != model.PluginToolRiskWrite {
		t.Errorf("risk 缺省应为 write, got %q", got2.Risk)
	}
	if !got2.Preview {
		t.Errorf("声明 previewMethod 应自动标记 Preview=true: %+v", got2)
	}
	if len(got2.Tags) != 2 || got2.Tags[0] != "demo" || got2.Tags[1] != "notes" {
		t.Errorf("tags 规范化异常: %v", got2.Tags)
	}

	cases := []struct {
		name   string
		mutate func(mf map[string]any)
		want   string
	}{
		{"能力 id 大写", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["id"] = "Notes.Report"
		}, "能力 id 非法"},
		{"能力 id 重复", func(mf map[string]any) {
			a, b := validCapability(), validCapability()
			b["method"] = "cap.report2"
			b["previewMethod"] = "cap.report2.preview"
			setCapabilities(mf, []any{a, b})
		}, "能力 id 重复"},
		{"缺少名称", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["name"] = " "
		}, "名称不能为空"},
		{"缺少描述", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["description"] = " "
		}, "描述不能为空"},
		{"method 非法", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["method"] = "bad method"
		}, "method 非法"},
		{"previewMethod 非法", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["previewMethod"] = "bad preview"
		}, "previewMethod 非法"},
		{"previewMethod 与 method 相同", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["previewMethod"] = "cap.report"
		}, "不能与 method 相同"},
		{"preview=true 缺 previewMethod", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			delete(capAt(mf, 0), "previewMethod")
		}, "缺少 previewMethod"},
		{"risk 非法", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["risk"] = "dangerous"
		}, "risk 必须为"},
		{"缺少 inputSchema", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			delete(capAt(mf, 0), "inputSchema")
		}, "缺少 inputSchema"},
		{"inputSchema.type 非 object", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["inputSchema"] = map[string]any{"type": "string"}
		}, "type 必须为 object"},
		{"inputSchema.properties 非对象", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["inputSchema"] = map[string]any{"type": "object", "properties": "x"}
		}, "properties 必须为对象"},
		{"标签过多", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			tags := make([]any, 0, maxCapabilityTags+1)
			for i := 0; i <= maxCapabilityTags; i++ {
				tags = append(tags, "tag"+string(rune('a'+i)))
			}
			capAt(mf, 0)["tags"] = tags
		}, "标签过多"},
		{"标签超过 24 字", func(mf map[string]any) {
			setCapabilities(mf, []any{validCapability()})
			capAt(mf, 0)["tags"] = []any{strings.Repeat("长", 25)}
		}, "标签不超过 24 字"},
		{"能力数量超限", func(mf map[string]any) {
			caps := make([]any, 0, maxCapabilities+1)
			for i := 0; i <= maxCapabilities; i++ {
				c := validCapability()
				c["id"] = "cap." + string(rune('a'+i%26)) + "." + string(rune('a'+i/26))
				caps = append(caps, c)
			}
			setCapabilities(mf, caps)
		}, "能力包数量过多"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := baseManifest("com.test.demo", []string{"storage"}, 30)
			tc.mutate(m)
			raw, _ := json.Marshal(m)
			parsed, err := parseManifest(raw)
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
}

/** ---------- Capabilities 列表、过滤与冲突处理 ---------- */

func TestCapabilitiesListAndFilter(t *testing.T) {
	m, _ := newTestManager(t)
	const jsdemo = "com.termlink.jsdemo"

	// 内置 JS 示例插件已授权并启用, 应暴露 3 个能力包(read / write+preview / destructive+preview)。
	bindings := m.Capabilities()
	byID := make(map[string]CapabilityBinding, len(bindings))
	for _, b := range bindings {
		byID[b.ID] = b
		if b.PluginID == "" || b.PluginName == "" || b.Capability.Method == "" || len(b.Capability.InputSchema) == 0 {
			t.Errorf("能力绑定信息不完整: %+v", b)
		}
		if len(b.Permissions) == 0 {
			t.Errorf("能力绑定缺少已授权权限: %+v", b)
		}
	}
	want := map[string]struct {
		risk    string
		preview bool
		method  string
	}{
		"notes.report": {model.PluginToolRiskRead, false, "cap.report"},
		"notes.dedupe": {model.PluginToolRiskWrite, true, "cap.dedupe"},
		"notes.wipe":   {model.PluginToolRiskDestructive, true, "notes.clear"},
	}
	for id, w := range want {
		b, ok := byID[id]
		if !ok {
			t.Fatalf("缺少内置能力包 %s, 现有: %+v", id, bindings)
		}
		if b.PluginID != jsdemo || b.Capability.Risk != w.risk || b.Capability.Preview != w.preview || b.Capability.Method != w.method {
			t.Errorf("能力 %s 绑定信息异常: %+v", id, b)
		}
		if w.preview && b.Capability.PreviewMethod == "" {
			t.Errorf("能力 %s 缺少 previewMethod", id)
		}
	}

	// PluginInfo.Capabilities 应随清单返回(供插件管理界面展示, 含未授权插件)。
	info := findPluginInfo(t, m, jsdemo)
	if len(info.Capabilities) != 3 || info.Capabilities[0].ID != "notes.report" {
		t.Fatalf("PluginInfo.Capabilities 异常: %+v", info.Capabilities)
	}
	if !info.Capabilities[1].Preview || info.Capabilities[1].Risk != model.PluginToolRiskWrite {
		t.Fatalf("PluginInfo.Capabilities 预览/风险标记异常: %+v", info.Capabilities[1])
	}

	// 禁用插件后其能力立即不可见。
	if err := m.SetEnabled(jsdemo, false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	for _, b := range m.Capabilities() {
		if b.PluginID == jsdemo {
			t.Fatalf("禁用后仍出现在能力列表: %+v", b)
		}
	}
	// 重新启用后恢复。
	if err := m.SetEnabled(jsdemo, true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	found := false
	for _, b := range m.Capabilities() {
		if b.ID == "notes.report" {
			found = true
		}
	}
	if !found {
		t.Fatal("重新启用后未恢复插件能力")
	}
}

func TestCapabilitiesHiddenUntilApprovedAndConflict(t *testing.T) {
	dataDir := t.TempDir()
	const pid = "com.test.cappending"
	mf := jsManifest(pid, []string{"storage"}, 10)
	conflict := validCapability() // id notes.report 与内置 JS 示例冲突
	own := validCapability()
	own["id"] = "test.ping"
	own["name"] = "测试能力"
	own["method"] = "ping"
	delete(own, "previewMethod")
	delete(own, "preview")
	delete(own, "risk") // 缺省 write
	setCapabilities(mf, []any{conflict, own})
	script := `tl.register("ping", function () { return { ok: true, message: "pong" }; });
tl.register("cap.report.preview", function () { return { ok: true, message: "preview" }; });`
	writeManualPlugin(t, dataDir, mf, script, pluginState{})

	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)
	if m.initErr != nil {
		t.Fatalf("初始化失败: %v", m.initErr)
	}
	// 未授权: 仅内置插件的 3 个能力可用, 手写插件的 test.ping 不暴露。
	for _, b := range m.Capabilities() {
		if b.ID == "test.ping" {
			t.Fatal("未授权插件不应暴露能力包")
		}
	}
	if _, err := m.ApproveAndEnable(pid, []string{"storage"}); err != nil {
		t.Fatalf("ApproveAndEnable: %v", err)
	}
	byID := make(map[string]CapabilityBinding)
	for _, b := range m.Capabilities() {
		byID[b.ID] = b
	}
	ownBind, ok := byID["test.ping"]
	if !ok {
		t.Fatal("授权启用后应暴露能力包 test.ping")
	}
	if ownBind.PluginID != pid || ownBind.Capability.Risk != model.PluginToolRiskWrite {
		t.Errorf("自有能力绑定异常: %+v", ownBind)
	}
	// 能力 id 冲突: 按插件 id 排序, com.termlink.jsdemo 先于 com.test.cappending, 内置能力生效。
	if got := byID["notes.report"]; got.PluginID != "com.termlink.jsdemo" {
		t.Errorf("能力 id 冲突时应保留先出现的来源, got plugin=%s", got.PluginID)
	}
	// 禁用后再次隐藏。
	if err := m.SetEnabled(pid, false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	for _, b := range m.Capabilities() {
		if b.PluginID == pid {
			t.Fatalf("禁用后仍暴露能力包: %+v", b)
		}
	}
}

/** ---------- 内置 JS 示例插件能力方法 ---------- */

// builtinNoteNames 调用 notes.list 返回当前便签名称集合(便于断言去重结果)。
func builtinNoteNames(t *testing.T, m *Manager, pluginID string) []string {
	t.Helper()
	res := callOK(t, m, pluginID, "notes.list", map[string]any{})
	raw, _ := res.State["notes"].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if rec, ok := item.(map[string]any); ok {
			if name, _ := rec["name"].(string); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func TestBuiltinJSDemoCapabilityMethods(t *testing.T) {
	m, _ := newTestManager(t)
	const id = "com.termlink.jsdemo"

	// 空便签: 概览/预览都应成功并给出空态提示。
	res := callOK(t, m, id, "cap.report", map[string]any{})
	if !strings.Contains(res.Message, "当前没有便签") {
		t.Fatalf("空便签概览返回异常: %+v", res)
	}
	res = callOK(t, m, id, "cap.dedupe.preview", map[string]any{})
	if !strings.Contains(res.Message, "没有发现可去重") {
		t.Fatalf("空便签去重预览返回异常: %+v", res)
	}
	res = callOK(t, m, id, "cap.wipe.preview", map[string]any{})
	if !strings.Contains(res.Message, "无需清空") {
		t.Fatalf("空便签清空预览返回异常: %+v", res)
	}

	// 准备数据: A/B 内容相同(A 先保存, B 较新), C 唯一, D 为空白内容(不参与去重)。
	callOK(t, m, id, "notes.save", map[string]any{"name": "A", "text": "same-content"})
	callOK(t, m, id, "notes.save", map[string]any{"name": "B", "text": "same-content"})
	callOK(t, m, id, "notes.save", map[string]any{"name": "C", "text": "unique-content"})
	callOK(t, m, id, "notes.save", map[string]any{"name": "D", "text": "   "})

	// 概览: 4 条便签, 1 条空白, 1 组重复, 可删除 1 条。
	res = callOK(t, m, id, "cap.report", map[string]any{})
	for _, want := range []string{"便签总数：4", "空内容便签：1", "重复内容组数：1", "可删除重复项 1 条"} {
		if !strings.Contains(res.Message, want) {
			t.Errorf("概览缺少 %q: %q", want, res.Message)
		}
	}

	// 去重预览(默认保留最近更新 → 保留 B, 将删除 A): 不改动数据。
	res = callOK(t, m, id, "cap.dedupe.preview", map[string]any{})
	if !strings.Contains(res.Message, "将删除 1 条重复便签") || !strings.Contains(res.Message, "「A」") ||
		!strings.Contains(res.Message, "未修改任何便签") {
		t.Fatalf("去重预览返回异常: %q", res.Message)
	}
	if names := builtinNoteNames(t, m, id); len(names) != 4 {
		t.Fatalf("预览不应修改数据, 当前便签: %v", names)
	}

	// keep=oldest 预览: 保留最早保存的 A, 将删除 B。
	res = callOK(t, m, id, "cap.dedupe.preview", map[string]any{"keep": "oldest"})
	if !strings.Contains(res.Message, "「B」") || strings.Contains(res.Message, "「A」") {
		t.Fatalf("oldest 预览应删除 B 而非 A: %q", res.Message)
	}

	// 执行去重(默认 newest): 删除 A, 剩余 B/C/D。
	res = callOK(t, m, id, "cap.dedupe", map[string]any{})
	if !strings.Contains(res.Message, "已删除 1 条重复便签") {
		t.Fatalf("去重执行返回异常: %q", res.Message)
	}
	names := builtinNoteNames(t, m, id)
	if len(names) != 3 || containsStr(names, "A") || !containsStr(names, "B") || !containsStr(names, "C") || !containsStr(names, "D") {
		t.Fatalf("去重后便签异常: %v", names)
	}
	// 再次执行: 空操作。
	res = callOK(t, m, id, "cap.dedupe", map[string]any{})
	if !strings.Contains(res.Message, "没有需要去重") {
		t.Fatalf("再次去重返回异常: %q", res.Message)
	}

	// 清空预览: 报告 3 条, 不改数据。
	res = callOK(t, m, id, "cap.wipe.preview", map[string]any{})
	if !strings.Contains(res.Message, "当前共 3 条便签") || !strings.Contains(res.Message, "未修改任何便签") {
		t.Fatalf("清空预览返回异常: %q", res.Message)
	}
	if got := builtinNoteNames(t, m, id); len(got) != 3 {
		t.Fatalf("清空预览不应修改数据: %v", got)
	}
	// 执行方法是 notes.clear(destructive 能力复用已有清空方法)。
	res = callOK(t, m, id, "notes.clear", map[string]any{})
	if !strings.Contains(res.Message, "已清空全部 3 条便签") {
		t.Fatalf("清空执行返回异常: %q", res.Message)
	}
	if got := builtinNoteNames(t, m, id); len(got) != 0 {
		t.Fatalf("清空后仍有便签: %v", got)
	}
}
