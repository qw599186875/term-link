package pluginx

import (
	"encoding/json"
	"strings"
	"testing"

	"termlink/backend/model"
)

/** ---------- 清单校验: contributes.agentTools ---------- */

// validAgentTool 构造一条合法的 agentTools 声明(供校验用例复制修改)。
func validAgentTool() map[string]any {
	return map[string]any{
		"name":        "text_stats",
		"title":       "文本统计",
		"description": "统计文本的字符与行数",
		"method":      "text.stats",
		"risk":        "read",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string"},
			},
			"required": []any{"text"},
		},
	}
}

func TestValidateManifestAgentTools(t *testing.T) {
	mf := baseManifest("com.test.demo", []string{"storage"}, 30)
	mf["contributes"].(map[string]any)["agentTools"] = []any{validAgentTool()}
	raw, _ := json.Marshal(mf)
	parsed, err := parseManifest(raw)
	if err != nil {
		t.Fatalf("解析合法清单失败: %v", err)
	}
	if _, err := validateManifest(parsed, nil); err != nil {
		t.Fatalf("合法 agentTools 校验失败: %v", err)
	}
	if len(parsed.Contributes.AgentTools) != 1 {
		t.Fatalf("agentTools 数量异常: %+v", parsed.Contributes.AgentTools)
	}
	if got := AgentToolHostName("com.test.demo", "text_stats"); got != "plugin_com_test_demo_text_stats" {
		t.Fatalf("宿主注册名异常: %s", got)
	}

	// 标题缺省时回退为工具短名, inputSchema 压缩为紧凑 JSON。
	noTitle := validAgentTool()
	delete(noTitle, "title")
	mf2 := baseManifest("com.test.demo", []string{"storage"}, 30)
	mf2["contributes"].(map[string]any)["agentTools"] = []any{noTitle}
	raw2, _ := json.Marshal(mf2)
	// 手工构造带多余空白的 inputSchema, 确认 parseManifest 会压缩。
	raw2 = []byte(strings.Replace(string(raw2), `"inputSchema":{`, `"inputSchema": { `, 1))
	parsed2, err := parseManifest(raw2)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if _, err := validateManifest(parsed2, nil); err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	tool := parsed2.Contributes.AgentTools[0]
	if tool.Title != "text_stats" {
		t.Errorf("标题缺省应回退为工具短名, got %q", tool.Title)
	}
	if strings.Contains(string(tool.InputSchema), "\n") || strings.Contains(string(tool.InputSchema), ": ") {
		t.Errorf("inputSchema 应被压缩为紧凑 JSON: %s", tool.InputSchema)
	}

	cases := []struct {
		name   string
		mutate func(mf map[string]any)
		want   string
	}{
		{"工具名大写", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			toolAt(mf, 0)["name"] = "TextStats"
		}, "工具名称非法"},
		{"工具名重复", func(mf map[string]any) {
			a, b := validAgentTool(), validAgentTool()
			b["method"] = "text.reverse"
			setAgentTools(mf, []any{a, b})
		}, "名称重复"},
		{"缺少描述", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			toolAt(mf, 0)["description"] = " "
		}, "描述不能为空"},
		{"risk 非法", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			toolAt(mf, 0)["risk"] = "dangerous"
		}, "risk 必须为"},
		{"缺少 inputSchema", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			delete(toolAt(mf, 0), "inputSchema")
		}, "缺少 inputSchema"},
		{"inputSchema 非对象", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			toolAt(mf, 0)["inputSchema"] = []any{"text"}
		}, "必须为 JSON 对象"},
		{"inputSchema.type 非 object", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			toolAt(mf, 0)["inputSchema"] = map[string]any{"type": "string"}
		}, "type 必须为 object"},
		{"inputSchema.properties 非对象", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			toolAt(mf, 0)["inputSchema"] = map[string]any{"type": "object", "properties": "text"}
		}, "properties 必须为对象"},
		{"method 非法", func(mf map[string]any) {
			setAgentTools(mf, []any{validAgentTool()})
			toolAt(mf, 0)["method"] = "bad method"
		}, "method 非法"},
		{"工具数量超限", func(mf map[string]any) {
			tools := make([]any, 0, maxAgentTools+1)
			for i := 0; i < maxAgentTools+1; i++ {
				t := validAgentTool()
				// 逐个生成不同名称, 避免先触发重名校验。
				t["name"] = "tool_" + string(rune('a'+i%26)) + "_" + string(rune('a'+i/26))
				tools = append(tools, t)
			}
			setAgentTools(mf, tools)
		}, "数量过多"},
		{"注册名超过 64 字符", func(mf map[string]any) {
			// 插件 id 自身 49 字符, 加上 plugin_ 与工具名后超过 64 字符。
			mf["id"] = "com.test." + strings.Repeat("a", 40)
			setAgentTools(mf, []any{validAgentTool()})
		}, "超过 64 字符"},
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

// setAgentTools 写入测试清单的 contributes.agentTools。
func setAgentTools(mf map[string]any, tools []any) {
	mf["contributes"].(map[string]any)["agentTools"] = tools
}

// toolAt 取测试清单中第 i 个 AI 工具声明。
func toolAt(mf map[string]any, i int) map[string]any {
	return mf["contributes"].(map[string]any)["agentTools"].([]any)[i].(map[string]any)
}

/** ---------- AgentTools 列表与过滤 ---------- */

func TestAgentToolsListAndFilter(t *testing.T) {
	m, _ := newTestManager(t)
	const jsdemo = "com.termlink.jsdemo"

	// 内置 JS 示例插件已授权并启用, 应暴露 3 个工具。
	tools := m.AgentTools()
	byName := make(map[string]AgentToolBinding, len(tools))
	for _, b := range tools {
		byName[b.Name] = b
		if b.PluginName == "" || b.Tool.Method == "" || b.Tool.InputSchema == nil {
			t.Errorf("工具绑定信息不完整: %+v", b)
		}
	}
	wantNames := []string{
		"plugin_com_termlink_jsdemo_text_stats",
		"plugin_com_termlink_jsdemo_notes_save",
		"plugin_com_termlink_jsdemo_notes_clear_all",
	}
	wantRisk := map[string]string{
		wantNames[0]: model.PluginToolRiskRead,
		wantNames[1]: model.PluginToolRiskWrite,
		wantNames[2]: model.PluginToolRiskDestructive,
	}
	for _, name := range wantNames {
		b, ok := byName[name]
		if !ok {
			t.Fatalf("缺少内置 JS 示例工具 %s, 现有: %v", name, keysOf(byName))
		}
		if b.PluginID != jsdemo || b.Tool.Risk != wantRisk[name] {
			t.Errorf("工具 %s 绑定信息异常: %+v", name, b)
		}
	}
	if _, ok := m.FindAgentTool(wantNames[0]); !ok {
		t.Fatal("FindAgentTool 未找到已启用工具")
	}

	// 插件信息里的 agentTools 应随清单返回(供插件管理界面展示)。
	info := findPluginInfo(t, m, jsdemo)
	if len(info.AgentTools) != 3 || info.AgentTools[0].Name != "text_stats" {
		t.Fatalf("PluginInfo.AgentTools 异常: %+v", info.AgentTools)
	}

	// 禁用插件后其工具立即不可见、不可查找。
	if err := m.SetEnabled(jsdemo, false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if _, ok := m.FindAgentTool(wantNames[0]); ok {
		t.Fatal("禁用后仍能查到插件工具")
	}
	for _, b := range m.AgentTools() {
		if b.PluginID == jsdemo {
			t.Fatalf("禁用后仍出现在工具列表: %+v", b)
		}
	}
	// 重新启用后恢复。
	if err := m.SetEnabled(jsdemo, true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if _, ok := m.FindAgentTool(wantNames[0]); !ok {
		t.Fatal("重新启用后未恢复插件工具")
	}
}

func TestAgentToolsHiddenUntilApproved(t *testing.T) {
	dataDir := t.TempDir()
	const pid = "com.test.aipending"
	mf := baseManifest(pid, []string{"storage"}, 10)
	mf["contributes"].(map[string]any)["agentTools"] = []any{map[string]any{
		"name":        "ping",
		"title":       "测试工具",
		"description": "返回 pong",
		"method":      "ping",
		"risk":        "read",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	}}
	writeManualPlugin(t, dataDir, mf, "", pluginState{})

	m := New(Options{DataDir: dataDir})
	t.Cleanup(m.Shutdown)
	if m.initErr != nil {
		t.Fatalf("初始化失败: %v", m.initErr)
	}
	const host = "plugin_com_test_aipending_ping"
	if _, ok := m.FindAgentTool(host); ok {
		t.Fatal("未授权插件不应暴露 AI 工具")
	}
	if _, err := m.ApproveAndEnable(pid, []string{"storage"}); err != nil {
		t.Fatalf("ApproveAndEnable: %v", err)
	}
	if _, ok := m.FindAgentTool(host); !ok {
		t.Fatal("授权启用后应暴露 AI 工具")
	}
	// 插件进程/脚本异常不应影响列表本身; 禁用后再次隐藏。
	if err := m.SetEnabled(pid, false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if _, ok := m.FindAgentTool(host); ok {
		t.Fatal("禁用后仍暴露 AI 工具")
	}
}

func keysOf(m map[string]AgentToolBinding) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

/** ---------- 内置 JS 示例插件的工具参数约定 ---------- */

func TestBuiltinJSDemoAgentToolDirectArgs(t *testing.T) {
	m, _ := newTestManager(t)
	const id = "com.termlink.jsdemo"

	// 工具参数直接传 text(而不是面板状态包裹的 state.text)。
	res := callOK(t, m, id, "text.stats", map[string]any{"text": "你好 world"})
	out, _ := res.State["result"].(string)
	if !strings.Contains(out, "汉字数：2") || !strings.Contains(out, "英文/数字单词数：1") {
		t.Fatalf("直接传 text 统计结果异常: %q", out)
	}

	// 工具参数直接传 name + text 保存便签。
	res = callOK(t, m, id, "notes.save", map[string]any{"name": "AI 便签", "text": "hello"})
	if !strings.Contains(res.Message, "AI 便签") {
		t.Fatalf("直接传 name/text 保存便签异常: %+v", res)
	}
	res = callOK(t, m, id, "notes.list", map[string]any{})
	notes, _ := res.State["notes"].([]any)
	if len(notes) != 1 {
		t.Fatalf("便签数量异常: %+v", res.State)
	}

	// notes.clear: 清空全部便签(供 destructive 工具演示/测试)。
	res = callOK(t, m, id, "notes.clear", map[string]any{})
	if !strings.Contains(res.Message, "已清空全部 1 条便签") {
		t.Fatalf("清空便签返回异常: %+v", res)
	}
	res = callOK(t, m, id, "notes.list", map[string]any{})
	if notes, _ := res.State["notes"].([]any); len(notes) != 0 {
		t.Fatalf("清空后仍有便签: %+v", res.State)
	}
	// 再次清空为空操作但保持成功。
	res = callOK(t, m, id, "notes.clear", map[string]any{})
	if !strings.Contains(res.Message, "暂无便签") {
		t.Fatalf("空便签清空返回异常: %+v", res)
	}
}
