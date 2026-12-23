package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"termlink/backend/model"
)

const aiPluginJSDemoID = "com.termlink.jsdemo"

// writeToolCallsResponse 写出一条 OpenAI 兼容的 tool_calls 响应。
func writeToolCallsResponse(t *testing.T, w http.ResponseWriter, calls ...map[string]any) {
	t.Helper()
	tcs := make([]any, 0, len(calls))
	for i, c := range calls {
		id, _ := c["id"].(string)
		if id == "" {
			id = "call_" + string(rune('a'+i))
		}
		tcs = append(tcs, map[string]any{
			"id":   id,
			"type": "function",
			"function": map[string]any{
				"name":      c["name"],
				"arguments": c["args"],
			},
		})
	}
	body, _ := json.Marshal(map[string]any{
		"model": "mock-model",
		"choices": []any{map[string]any{"message": map[string]any{
			"role": "assistant", "content": "调用插件工具", "tool_calls": tcs,
		}}},
	})
	_, _ = w.Write(body)
}

// writeFinalChatResponse 写出一条普通文本响应(结束工具循环)。
func writeFinalChatResponse(t *testing.T, w http.ResponseWriter, content string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"model":   "mock-model",
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
		"usage":   map[string]any{"total_tokens": 10},
	})
	_, _ = w.Write(body)
}

// pluginNotesCount 直接调用内置 JS 示例插件的 notes.list, 返回当前便签数量。
func pluginNotesCount(t *testing.T, a *App) int {
	t.Helper()
	res, err := a.plugins.Call(context.Background(), aiPluginJSDemoID, "notes.list", map[string]any{})
	if err != nil {
		t.Fatalf("notes.list 失败: %v", err)
	}
	if !res.OK {
		t.Fatalf("notes.list 返回失败: %+v", res)
	}
	notes, _ := res.State["notes"].([]any)
	return len(notes)
}

/** ---------- 建议模式: 只读工具自动执行, 写操作不执行 ---------- */

func TestAISshPluginToolsSuggestMode(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if atomic.AddInt32(&calls, 1) == 1 {
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_stats", "name": "plugin_com_termlink_jsdemo_text_stats", "args": `{"text":"ab 中文"}`},
				map[string]any{"id": "call_save", "name": "plugin_com_termlink_jsdemo_notes_save", "args": `{"name":"ai-note","text":"hello"}`},
			)
			return
		}
		writeFinalChatResponse(t, w, "已统计文本；便签为写操作，建议模式下未执行。")
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "plg-suggest", ConnID: "conn-1", Mode: model.AISshModeSuggest, Prompt: "统计文本并保存便签",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Pending != nil {
		t.Fatalf("建议模式不应产生 Pending: %+v", res.Pending)
	}
	if len(res.Steps) != 2 {
		t.Fatalf("应有 2 个插件工具步骤, got %+v", res.Steps)
	}
	readStep, writeStep := res.Steps[0], res.Steps[1]
	if readStep.Kind != model.AISshStepKindPlugin || readStep.Status != model.AISshStepDone ||
		readStep.PluginID != aiPluginJSDemoID || readStep.PluginName != "JS 脚本示例" ||
		readStep.ToolName != "text_stats" || readStep.Command != "文本统计" || !readStep.ReadOnly {
		t.Fatalf("只读工具步骤异常: %+v", readStep)
	}
	if !strings.Contains(readStep.Output, "汉字数：2") || !strings.Contains(readStep.Output, `"ok":true`) {
		t.Fatalf("只读工具输出异常: %q", readStep.Output)
	}
	if writeStep.Kind != model.AISshStepKindPlugin || writeStep.Status != model.AISshStepBlocked ||
		writeStep.ToolName != "notes_save" || !strings.Contains(writeStep.Error, "建议模式") {
		t.Fatalf("写操作工具步骤异常: %+v", writeStep)
	}
	if !strings.Contains(res.Content, "未执行") {
		t.Fatalf("最终回复异常: %q", res.Content)
	}
	if n := pluginNotesCount(t, a); n != 0 {
		t.Fatalf("建议模式下写操作不应落库, 便签数=%d", n)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("应调用模型 2 次, got %d", len(bodies))
	}
	if !strings.Contains(bodies[0], "plugin_com_termlink_jsdemo_text_stats") || !strings.Contains(bodies[0], "【插件工具】") {
		t.Errorf("首次请求应携带插件工具定义与提示词目录: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], "汉字数：2") || !strings.Contains(bodies[1], "建议模式下不会自动执行") {
		t.Errorf("第二次请求应携带插件工具结果与未执行原因: %s", bodies[1])
	}
}

/** ---------- 标准模式: read/write 自动执行, destructive 暂停确认 ---------- */

func TestAISshPluginToolsStandardMode(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch atomic.AddInt32(&calls, 1) {
		case 1:
			// 第一轮: read + write 工具直接执行。
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_stats", "name": "plugin_com_termlink_jsdemo_text_stats", "args": `{"text":"ab 中文"}`},
				map[string]any{"id": "call_save", "name": "plugin_com_termlink_jsdemo_notes_save", "args": `{"name":"ai-note","text":"hello"}`},
			)
		case 2:
			writeFinalChatResponse(t, w, "统计与保存已完成。")
		case 3, 5:
			// 第二、三轮: destructive 工具, 分别走拒绝与允许确认。
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_clear", "name": "plugin_com_termlink_jsdemo_notes_clear_all", "args": `{}`})
		case 4:
			writeFinalChatResponse(t, w, "已处理清空请求。")
		default:
			writeFinalChatResponse(t, w, "便签已清空。")
		}
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "plg-std-auto", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "统计文本并保存便签",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	// 标准模式: read 直接执行, write 需确认(不因同轮有 read 而自动执行)。
	if res.Pending == nil || res.Pending.Kind != model.AISshStepKindPlugin || res.Pending.Risk != model.PluginToolRiskWrite {
		t.Fatalf("write 插件工具应暂停待确认: %+v", res)
	}
	if len(res.Steps) != 1 || res.Steps[0].Status != model.AISshStepDone {
		t.Fatalf("read 工具应先自动执行: %+v", res.Steps)
	}
	if n := pluginNotesCount(t, a); n != 0 {
		t.Fatalf("确认前写操作不应落库, 便签数=%d", n)
	}
	confirmed, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "plg-std-auto", Approve: true})
	if err != nil {
		t.Fatalf("AISshConfirm: %v", err)
	}
	if confirmed.Pending != nil {
		t.Fatalf("确认后不应再次暂停: %+v", confirmed.Pending)
	}
	if len(confirmed.Steps) != 1 || confirmed.Steps[0].Status != model.AISshStepDone || confirmed.Steps[0].Risk != model.PluginToolRiskWrite {
		t.Fatalf("确认后 write 工具应成功执行: %+v", confirmed.Steps)
	}
	if !strings.Contains(confirmed.Steps[0].Output, "便签已保存") {
		t.Fatalf("写工具输出异常: %q", confirmed.Steps[0].Output)
	}
	if n := pluginNotesCount(t, a); n != 1 {
		t.Fatalf("确认后写操作应落库, 便签数=%d", n)
	}

	// 第二轮: destructive 工具暂停等待确认, 拒绝后不执行。
	pending, err := a.AISshChat(model.AISshRequest{
		SessionKey: "plg-std-reject", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "清空全部便签",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if pending.Pending == nil || pending.Pending.Kind != model.AISshStepKindPlugin {
		t.Fatalf("destructive 插件工具应暂停待确认: %+v", pending)
	}
	if !strings.Contains(pending.Pending.Command, "清空全部便签") || !strings.Contains(pending.Pending.Command, "JS 脚本示例") {
		t.Errorf("待确认摘要异常: %q", pending.Pending.Command)
	}
	if !strings.Contains(pending.Pending.Reason, "destructive") {
		t.Errorf("待确认风险说明异常: %q", pending.Pending.Reason)
	}
	if len(pending.Steps) != 0 {
		t.Errorf("确认前不应执行任何步骤: %+v", pending.Steps)
	}
	// 待确认期间再次发起新消息应被拒绝。
	if _, err := a.AISshChat(model.AISshRequest{
		SessionKey: "plg-std-reject", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "继续",
	}); err == nil || !strings.Contains(err.Error(), "等待确认") {
		t.Errorf("待确认时发起新对话应报错, got %v", err)
	}
	// 拒绝: 不执行, 便签仍在。
	rejected, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "plg-std-reject", Approve: false})
	if err != nil {
		t.Fatalf("AISshConfirm(reject): %v", err)
	}
	if len(rejected.Steps) != 1 || rejected.Steps[0].Status != model.AISshStepRejected ||
		rejected.Steps[0].Kind != model.AISshStepKindPlugin || rejected.Steps[0].Risk != model.PluginToolRiskDestructive {
		t.Fatalf("拒绝步骤异常: %+v", rejected.Steps)
	}
	if n := pluginNotesCount(t, a); n != 1 {
		t.Fatalf("拒绝后便签不应被清空, 便签数=%d", n)
	}

	// 第三轮: 允许执行 destructive 工具。
	pending2, err := a.AISshChat(model.AISshRequest{
		SessionKey: "plg-std-approve", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "清空全部便签",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if pending2.Pending == nil {
		t.Fatalf("应暂停待确认: %+v", pending2)
	}
	approved, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "plg-std-approve", Approve: true})
	if err != nil {
		t.Fatalf("AISshConfirm(approve): %v", err)
	}
	if len(approved.Steps) != 1 || approved.Steps[0].Status != model.AISshStepDone ||
		approved.Steps[0].Risk != model.PluginToolRiskDestructive {
		t.Fatalf("允许执行步骤异常: %+v", approved.Steps)
	}
	if !strings.Contains(approved.Steps[0].Output, "已清空全部 1 条便签") {
		t.Fatalf("清空工具输出异常: %q", approved.Steps[0].Output)
	}
	if n := pluginNotesCount(t, a); n != 0 {
		t.Fatalf("允许执行后便签应被清空, 便签数=%d", n)
	}
}

/** ---------- 插件禁用后工具立即从模型工具列表消失 ---------- */

func TestAISshPluginToolsHiddenWhenDisabled(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if atomic.AddInt32(&calls, 1) == 1 {
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_stats", "name": "plugin_com_termlink_jsdemo_text_stats", "args": `{"text":"abc"}`})
			return
		}
		writeFinalChatResponse(t, w, "插件工具当前不可用。")
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	if err := a.plugins.SetEnabled(aiPluginJSDemoID, false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "plg-disabled", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "统计文本",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Pending != nil {
		t.Fatalf("不应产生 Pending: %+v", res.Pending)
	}
	if len(res.Steps) != 1 || res.Steps[0].Status != model.AISshStepBlocked ||
		!strings.Contains(res.Steps[0].Error, "未知或不可用") {
		t.Fatalf("禁用插件的工具调用应被拦截: %+v", res.Steps)
	}
	if res.Content != "插件工具当前不可用。" {
		t.Fatalf("最终回复异常: %q", res.Content)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 1 {
		t.Fatal("未捕获到模型请求")
	}
	if strings.Contains(bodies[0], "plugin_com_termlink_jsdemo_text_stats") || strings.Contains(bodies[0], "【插件工具】") {
		t.Errorf("禁用插件的工具不应出现在工具列表/提示词中: %s", bodies[0])
	}
	if len(bodies) < 2 || !strings.Contains(bodies[1], "当前不可用") {
		t.Errorf("应把工具不可用的提示写回模型: %v", bodies)
	}
}
