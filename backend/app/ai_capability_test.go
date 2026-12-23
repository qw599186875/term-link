package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"termlink/backend/model"
)

/** ---------- 能力包测试辅助 ---------- */

// seedJSDemoNotes 通过内置 JS 示例插件的 notes.save 准备便签数据(参数为 名称, 内容 交替)。
func seedJSDemoNotes(t *testing.T, a *App, pairs ...string) {
	t.Helper()
	for i := 0; i+1 < len(pairs); i += 2 {
		res, err := a.plugins.Call(context.Background(), aiPluginJSDemoID, "notes.save", map[string]any{
			"name": pairs[i], "text": pairs[i+1],
		})
		if err != nil || !res.OK {
			t.Fatalf("准备便签失败(%s): err=%v res=%+v", pairs[i], err, res)
		}
	}
}

// pluginNoteNames 返回内置 JS 示例插件当前的便签名称集合。
func pluginNoteNames(t *testing.T, a *App) []string {
	t.Helper()
	res, err := a.plugins.Call(context.Background(), aiPluginJSDemoID, "notes.list", map[string]any{})
	if err != nil || !res.OK {
		t.Fatalf("notes.list 失败: err=%v res=%+v", err, res)
	}
	items, _ := res.State["notes"].([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if rec, ok := item.(map[string]any); ok {
			if name, _ := rec["name"].(string); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

// hasName 判断名称列表是否包含目标项。
func hasName(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

/** ---------- 标准模式: capabilities_list / capabilities_describe 发现能力 ---------- */

func TestAISshCapabilitiesDiscover(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		switch atomic.AddInt32(&calls, 1) {
		case 1:
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_list", "name": "capabilities_list", "args": `{}`})
		case 2:
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_desc", "name": "capabilities_describe", "args": `{"id":"notes.dedupe"}`})
		default:
			writeFinalChatResponse(t, w, "已了解可用能力包。")
		}
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cap-discover", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "看看有哪些能力包",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Pending != nil {
		t.Fatalf("发现能力不应产生 Pending: %+v", res.Pending)
	}
	if len(res.Steps) != 2 {
		t.Fatalf("应有 2 个能力步骤, got %+v", res.Steps)
	}
	listStep, descStep := res.Steps[0], res.Steps[1]
	if listStep.Kind != model.AISshStepKindCapability || listStep.Status != model.AISshStepDone || listStep.ReadOnly {
		t.Fatalf("能力列表步骤异常: %+v", listStep)
	}
	for _, want := range []string{"notes.report", "notes.dedupe", "notes.wipe", `"preview":true`, "JS 脚本示例"} {
		if !strings.Contains(listStep.Output, want) {
			t.Errorf("能力列表输出缺少 %q: %q", want, listStep.Output)
		}
	}
	if descStep.Kind != model.AISshStepKindCapability || descStep.CapabilityID != "notes.dedupe" ||
		descStep.CapabilityName != "便签去重" || descStep.Status != model.AISshStepDone {
		t.Fatalf("能力详情步骤异常: %+v", descStep)
	}
	for _, want := range []string{"inputSchema", `"keep"`, "previewRule", "riskHint", `"provider":"plugin:com.termlink.jsdemo"`} {
		if !strings.Contains(descStep.Output, want) {
			t.Errorf("能力详情输出缺少 %q: %q", want, descStep.Output)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("应调用模型 3 次, got %d", len(bodies))
	}
	for _, want := range []string{"capabilities_list", "capabilities_describe", "capabilities_run", "【能力包】", "notes.dedupe", "支持预览"} {
		if !strings.Contains(bodies[0], want) {
			t.Errorf("首次请求应携带能力工具与提示词目录(%s): %s", want, bodies[0])
		}
	}
	if !strings.Contains(bodies[1], "notes.wipe") || !strings.Contains(bodies[1], "当前可用的能力包") {
		t.Errorf("第二次请求应携带能力列表结果: %s", bodies[1])
	}
	if !strings.Contains(bodies[2], "inputSchema") || !strings.Contains(bodies[2], "previewRule") {
		t.Errorf("第三次请求应携带能力详情结果: %s", bodies[2])
	}
}

/** ---------- 建议模式: 只自动执行 read 能力与预览, write/destructive 不执行 ---------- */

func TestAISshCapabilitiesSuggestMode(t *testing.T) {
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
				// read 能力: 自动执行
				map[string]any{"id": "call_report", "name": "capabilities_run", "args": `{"id":"notes.report"}`},
				// 预览: 只读, 自动执行且不改数据
				map[string]any{"id": "call_preview", "name": "capabilities_run", "args": `{"id":"notes.dedupe","args":{"keep":"newest"},"preview":true}`},
				// write 能力: 建议模式不执行
				map[string]any{"id": "call_dedupe", "name": "capabilities_run", "args": `{"id":"notes.dedupe","args":{}}`},
				// destructive 能力: 建议模式不执行
				map[string]any{"id": "call_wipe", "name": "capabilities_run", "args": `{"id":"notes.wipe"}`},
			)
			return
		}
		writeFinalChatResponse(t, w, "已生成概览与去重预览；写操作与清空未执行。")
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	seedJSDemoNotes(t, a, "A", "dup-content", "B", "dup-content")
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cap-suggest", ConnID: "conn-1", Mode: model.AISshModeSuggest, Prompt: "看看便签并去重",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Pending != nil {
		t.Fatalf("建议模式不应产生 Pending: %+v", res.Pending)
	}
	if len(res.Steps) != 4 {
		t.Fatalf("应有 4 个能力步骤, got %+v", res.Steps)
	}
	reportStep, previewStep, writeStep, wipeStep := res.Steps[0], res.Steps[1], res.Steps[2], res.Steps[3]

	if reportStep.Kind != model.AISshStepKindCapability || reportStep.CapabilityID != "notes.report" ||
		reportStep.Status != model.AISshStepDone || !reportStep.ReadOnly || reportStep.Preview {
		t.Fatalf("read 能力步骤异常: %+v", reportStep)
	}
	if !strings.Contains(reportStep.Output, "便签总数：2") || !strings.Contains(reportStep.Output, "重复内容组数：1") {
		t.Fatalf("能力概览输出异常: %q", reportStep.Output)
	}
	if previewStep.CapabilityID != "notes.dedupe" || !previewStep.Preview || !previewStep.ReadOnly ||
		previewStep.Status != model.AISshStepDone || previewStep.Risk != model.PluginToolRiskRead {
		t.Fatalf("预览步骤异常: %+v", previewStep)
	}
	if !strings.Contains(previewStep.Output, "预览：当前共 2 条便签") || !strings.Contains(previewStep.Output, "将删除 1 条重复便签") {
		t.Fatalf("预览输出异常: %q", previewStep.Output)
	}
	if writeStep.CapabilityID != "notes.dedupe" || writeStep.Status != model.AISshStepBlocked ||
		writeStep.Risk != model.PluginToolRiskWrite || !strings.Contains(writeStep.Error, "建议模式") {
		t.Fatalf("write 能力步骤异常: %+v", writeStep)
	}
	if wipeStep.CapabilityID != "notes.wipe" || wipeStep.Status != model.AISshStepBlocked ||
		wipeStep.Risk != model.PluginToolRiskDestructive || !strings.Contains(wipeStep.Error, "建议模式") {
		t.Fatalf("destructive 能力步骤异常: %+v", wipeStep)
	}
	// 预览与概览都不改数据; write/destructive 未执行, 仍为 2 条便签(内容相同)。
	names := pluginNoteNames(t, a)
	if len(names) != 2 || hasName(names, "") {
		t.Fatalf("建议模式不应修改便签: %v", names)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("应调用模型 2 次, got %d", len(bodies))
	}
	if !strings.Contains(bodies[0], "【能力包】") || !strings.Contains(bodies[0], "capabilities_run") {
		t.Errorf("首次请求应携带能力目录与工具: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], "建议模式下不会自动执行") || !strings.Contains(bodies[1], "预览：当前共 2 条便签") {
		t.Errorf("第二次请求应携带能力结果与未执行原因: %s", bodies[1])
	}
}

/** ---------- 标准模式: read/write 直接执行(含预览与不支持预览提示) ---------- */

func TestAISshCapabilitiesStandardMode(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			writeToolCallsResponse(t, w,
				// write 能力先预览: 不改数据
				map[string]any{"id": "call_preview", "name": "capabilities_run", "args": `{"id":"notes.dedupe","preview":true}`},
				// 再正式执行: 删除重复便签
				map[string]any{"id": "call_run", "name": "capabilities_run", "args": `{"id":"notes.dedupe","args":{"keep":"newest"},"preview":false}`},
				// 不支持预览的 read 能力: 传 preview=true 应提示不支持
				map[string]any{"id": "call_nopreview", "name": "capabilities_run", "args": `{"id":"notes.report","preview":true}`},
			)
			return
		}
		writeFinalChatResponse(t, w, "已预览并执行去重。")
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	seedJSDemoNotes(t, a, "A", "same", "B", "same", "C", "unique")
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cap-standard", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "给便签去重",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Pending == nil || res.Pending.Kind != model.AISshStepKindCapability || res.Pending.Risk != model.PluginToolRiskWrite {
		t.Fatalf("write 能力应暂停等待确认: %+v", res)
	}
	if len(res.Steps) != 1 || res.Steps[0].CapabilityID != "notes.dedupe" || !res.Steps[0].Preview {
		t.Fatalf("write 能力前的预览应直接执行: %+v", res.Steps)
	}
	if n := len(pluginNoteNames(t, a)); n != 3 {
		t.Fatalf("确认前不应修改便签, 数量=%d", n)
	}
	// 允许 write 能力后继续处理同轮剩余调用(不支持预览的 read 能力)。
	confirmed, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "cap-standard", Approve: true})
	if err != nil {
		t.Fatalf("AISshConfirm: %v", err)
	}
	if confirmed.Pending != nil {
		t.Fatalf("确认后不应再次暂停: %+v", confirmed.Pending)
	}
	if len(confirmed.Steps) != 2 {
		t.Fatalf("确认后应执行 2 个能力步骤, got %+v", confirmed.Steps)
	}
	previewStep := res.Steps[0]
	runStep, noPreviewStep := confirmed.Steps[0], confirmed.Steps[1]
	if previewStep.CapabilityID != "notes.dedupe" || !previewStep.Preview || previewStep.Status != model.AISshStepDone ||
		!previewStep.ReadOnly || previewStep.Risk != model.PluginToolRiskRead {
		t.Fatalf("预览步骤异常: %+v", previewStep)
	}
	if !strings.Contains(previewStep.Output, "将删除 1 条重复便签") {
		t.Fatalf("预览输出异常: %q", previewStep.Output)
	}
	if runStep.CapabilityID != "notes.dedupe" || runStep.Preview || runStep.Status != model.AISshStepDone ||
		runStep.ReadOnly || runStep.Risk != model.PluginToolRiskWrite {
		t.Fatalf("执行步骤异常: %+v", runStep)
	}
	if !strings.Contains(runStep.Output, "已删除 1 条重复便签") {
		t.Fatalf("执行输出异常: %q", runStep.Output)
	}
	if noPreviewStep.CapabilityID != "notes.report" || !noPreviewStep.Preview ||
		noPreviewStep.Status != model.AISshStepBlocked || !strings.Contains(noPreviewStep.Error, "不支持预览") {
		t.Fatalf("不支持预览的步骤异常: %+v", noPreviewStep)
	}
	// 3 条便签去重后剩 2 条(保留较新的 B 与唯一条目 C)。
	names := pluginNoteNames(t, a)
	if len(names) != 2 || hasName(names, "A") || !hasName(names, "B") || !hasName(names, "C") {
		t.Fatalf("去重后便签异常: %v", names)
	}
}

/** ---------- 标准模式: destructive 能力暂停确认, 拒绝不执行、允许后执行 ---------- */

func TestAISshCapabilitiesDestructiveConfirm(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch atomic.AddInt32(&calls, 1) {
		case 1, 3:
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_wipe", "name": "capabilities_run", "args": `{"id":"notes.wipe"}`})
		case 2:
			writeFinalChatResponse(t, w, "已处理清空请求。")
		default:
			writeFinalChatResponse(t, w, "便签已清空。")
		}
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	seedJSDemoNotes(t, a, "A", "alpha", "B", "beta")
	sshMockProvider(t, a, srv.URL)

	// 第一轮: 暂停待确认, 拒绝后不执行。
	pending, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cap-destructive-reject", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "清空全部便签",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if pending.Pending == nil || pending.Pending.Kind != model.AISshStepKindCapability {
		t.Fatalf("destructive 能力包应暂停待确认: %+v", pending.Pending)
	}
	if !strings.Contains(pending.Pending.Command, "清空全部便签") || !strings.Contains(pending.Pending.Command, "notes.wipe") ||
		!strings.Contains(pending.Pending.Command, "JS 脚本示例") {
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
		SessionKey: "cap-destructive-reject", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "继续",
	}); err == nil || !strings.Contains(err.Error(), "等待确认") {
		t.Errorf("待确认时发起新对话应报错, got %v", err)
	}
	rejected, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "cap-destructive-reject", Approve: false})
	if err != nil {
		t.Fatalf("AISshConfirm(reject): %v", err)
	}
	if len(rejected.Steps) != 1 || rejected.Steps[0].Status != model.AISshStepRejected ||
		rejected.Steps[0].Kind != model.AISshStepKindCapability || rejected.Steps[0].Risk != model.PluginToolRiskDestructive ||
		rejected.Steps[0].CapabilityID != "notes.wipe" {
		t.Fatalf("拒绝步骤异常: %+v", rejected.Steps)
	}
	if n := pluginNotesCount(t, a); n != 2 {
		t.Fatalf("拒绝后便签不应被清空, 便签数=%d", n)
	}

	// 第二轮: 允许执行, 清空便签。
	pending2, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cap-destructive-approve", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "清空全部便签",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if pending2.Pending == nil || pending2.Pending.Kind != model.AISshStepKindCapability {
		t.Fatalf("应暂停待确认: %+v", pending2.Pending)
	}
	approved, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "cap-destructive-approve", Approve: true})
	if err != nil {
		t.Fatalf("AISshConfirm(approve): %v", err)
	}
	if len(approved.Steps) != 1 || approved.Steps[0].Status != model.AISshStepDone ||
		approved.Steps[0].Kind != model.AISshStepKindCapability ||
		approved.Steps[0].Risk != model.PluginToolRiskDestructive ||
		approved.Steps[0].CapabilityID != "notes.wipe" {
		t.Fatalf("允许执行步骤异常: %+v", approved.Steps)
	}
	if !strings.Contains(approved.Steps[0].Output, "已清空全部 2 条便签") {
		t.Fatalf("清空能力输出异常: %q", approved.Steps[0].Output)
	}
	if n := pluginNotesCount(t, a); n != 0 {
		t.Fatalf("允许执行后便签应被清空, 便签数=%d", n)
	}
}

/** ---------- 插件禁用后能力工具立即隐藏, 调用被拦截 ---------- */

func TestAISshCapabilitiesHiddenWhenDisabled(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if atomic.AddInt32(&calls, 1) == 1 {
			// 模型无视工具列表直接调用能力工具, 应被拦截。
			writeToolCallsResponse(t, w,
				map[string]any{"id": "call_run", "name": "capabilities_run", "args": `{"id":"notes.report"}`})
			return
		}
		writeFinalChatResponse(t, w, "能力当前不可用。")
	}))
	defer srv.Close()

	a, _ := newPluginApp(t)
	if err := a.plugins.SetEnabled(aiPluginJSDemoID, false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	sshMockProvider(t, a, srv.URL)
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "cap-disabled", ConnID: "conn-1", Mode: model.AISshModeStandard, Prompt: "查看便签",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.Pending != nil {
		t.Fatalf("不应产生 Pending: %+v", res.Pending)
	}
	if len(res.Steps) != 1 || res.Steps[0].Status != model.AISshStepBlocked ||
		!strings.Contains(res.Steps[0].Error, "当前不可用") {
		t.Fatalf("禁用插件的能力调用应被拦截: %+v", res.Steps)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 2 {
		t.Fatalf("应捕获到两次模型请求, got %d", len(bodies))
	}
	for _, forbidden := range []string{"capabilities_list", "capabilities_run", "【能力包】", "notes.report"} {
		if strings.Contains(bodies[0], forbidden) {
			t.Errorf("禁用插件后能力工具/提示词不应下发(%s): %s", forbidden, bodies[0])
		}
	}
	if !strings.Contains(bodies[1], "当前不可用") {
		t.Errorf("应把能力不可用的提示写回模型: %s", bodies[1])
	}
}
