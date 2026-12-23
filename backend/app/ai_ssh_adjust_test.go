package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"termlink/backend/crypto"
	"termlink/backend/model"
)

// 标准模式: 写操作必须确认; 全权限: 写/高危直接执行, 硬性禁止需逐条确认。
func TestAISshStandardWriteConfirmAndFullMode(t *testing.T) {
	runChat := func(t *testing.T, mode, command string) (res model.AISshResult, execCount int32) {
		t.Helper()
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if atomic.AddInt32(&calls, 1) == 1 {
				args, _ := json.Marshal(map[string]string{"command": command})
				body, _ := json.Marshal(map[string]any{
					"model": "mock-model",
					"choices": []any{map[string]any{"message": map[string]any{
						"role": "assistant", "content": "",
						"tool_calls": []any{map[string]any{
							"id": "call_1", "type": "function",
							"function": map[string]any{"name": "ssh_exec", "arguments": string(args)},
						}},
					}}},
				})
				_, _ = w.Write(body)
				return
			}
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"已完成。"}}]}`))
		}))
		defer srv.Close()
		a, _ := newAIApp(t)
		sshMockProvider(t, a, srv.URL)
		a.aiSshExec = func(ctx context.Context, connID, cmd string) (string, error) {
			atomic.AddInt32(&execCount, 1)
			return "ok", nil
		}
		res, err := a.AISshChat(model.AISshRequest{
			SessionKey: "conn-1#t1", SessionID: "s1", ConnID: "conn-1", Mode: mode, Prompt: "执行操作",
		})
		if err != nil {
			t.Fatalf("AISshChat(%s): %v", mode, err)
		}
		return res, atomic.LoadInt32(&execCount)
	}

	// 标准模式 mkdir: 暂停确认, 未执行; 允许后执行并继续完成。
	res, execCount := runChat(t, model.AISshModeStandard, "mkdir -p /tmp/ai-standard")
	if res.Pending == nil || res.Pending.Risk != model.AISshRiskWrite || res.Pending.Mode != model.AISshModeStandard {
		t.Fatalf("标准模式写操作应暂停确认: %+v", res)
	}
	if execCount != 0 {
		t.Fatalf("确认前不应执行命令, execCount=%d", execCount)
	}
	// 重新构造同一 App 不一致, 因此这里只验证待确认信息; 完整允许流程在独立用例中验证。

	// 全权限 mkdir: 直接执行, 无待确认。
	res, execCount = runChat(t, model.AISshModeFull, "mkdir -p /tmp/ai-full")
	if res.Pending != nil {
		t.Fatalf("全权限写操作不应暂停: %+v", res.Pending)
	}
	if execCount != 1 || res.Content != "已完成。" {
		t.Fatalf("全权限写操作应直接执行: exec=%d content=%q", execCount, res.Content)
	}

	// 全权限 mkfs: 命中硬性禁止, 仍需逐条确认。
	res, execCount = runChat(t, model.AISshModeFull, "mkfs.ext4 /dev/sdb")
	if res.Pending == nil || res.Pending.Risk != model.AISshRiskDeny || res.Pending.Mode != model.AISshModeFull {
		t.Fatalf("全权限硬性禁止应暂停确认: %+v", res)
	}
	if execCount != 0 {
		t.Fatalf("硬性禁止确认前不应执行: execCount=%d", execCount)
	}
}

func TestAISshFullDenyConfirmExecutesOnce(t *testing.T) {
	var calls int32
	var execCount int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"mkfs.ext4 /dev/sdb\"}"}}]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"已完成。"}}]}`))
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	a.aiSshExec = func(ctx context.Context, connID, cmd string) (string, error) {
		atomic.AddInt32(&execCount, 1)
		return "formatted", nil
	}
	pending, err := a.AISshChat(model.AISshRequest{
		SessionKey: "conn-1#t2", SessionID: "s1", ConnID: "conn-1", Mode: model.AISshModeFull, Prompt: "格式化磁盘",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if pending.Pending == nil || pending.Pending.Risk != model.AISshRiskDeny {
		t.Fatalf("应返回硬性禁止确认: %+v", pending)
	}
	if n := atomic.LoadInt32(&execCount); n != 0 {
		t.Fatalf("确认前不应执行, count=%d", n)
	}
	confirmed, err := a.AISshConfirm(model.AISshConfirmRequest{SessionKey: "conn-1#t2", SessionID: "s1", Approve: true})
	if err != nil {
		t.Fatalf("AISshConfirm: %v", err)
	}
	if confirmed.Pending != nil || confirmed.Content != "已完成。" {
		t.Fatalf("确认后应执行并完成: %+v", confirmed)
	}
	if n := atomic.LoadInt32(&execCount); n != 1 {
		t.Fatalf("确认后应仅执行一次, count=%d", n)
	}
	if len(confirmed.Steps) != 1 || confirmed.Steps[0].Risk != model.AISshRiskDeny || confirmed.Steps[0].Status != model.AISshStepDone {
		t.Fatalf("确认执行步骤风险标注异常: %+v", confirmed.Steps)
	}
}

// 流式事件: 文本增量、步骤 running->done、以及最终结果均能到达前端事件通道。
func TestAISshStreamEvents(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		writeChunk := func(payload string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if atomic.AddInt32(&calls, 1) == 1 {
			writeChunk(`{"choices":[{"delta":{"content":"先检查内核"}}]}`)
			writeChunk(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"ssh_exec","arguments":"{\"command\":\"uname -a\"}"}}]}}]}`)
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		writeChunk(`{"choices":[{"delta":{"content":"内核版本 5.10。"}}]}`)
		writeChunk(`{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	a, _ := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	a.aiSshExec = func(ctx context.Context, connID, cmd string) (string, error) {
		return "Linux host 5.10", nil
	}
	var mu sync.Mutex
	var stream []model.AISshStreamPayload
	a.emit = func(name string, data any) {
		if name != "ai-ssh-stream" {
			return
		}
		p, ok := data.(model.AISshStreamPayload)
		if !ok {
			return
		}
		mu.Lock()
		stream = append(stream, p)
		mu.Unlock()
	}
	res, err := a.AISshChat(model.AISshRequest{
		SessionKey: "conn-1#t3", SessionID: "s1", ConnID: "conn-1", RunID: "run-test", Mode: model.AISshModeStandard, Prompt: "查看内核",
	})
	if err != nil {
		t.Fatalf("AISshChat: %v", err)
	}
	if res.RunID != "run-test" {
		t.Fatalf("结果应回带 RunID: %+v", res.RunID)
	}
	mu.Lock()
	defer mu.Unlock()
	var content string
	var roundCount int
	var hasRunning, hasDone, hasRound2 bool
	for _, p := range stream {
		if p.RunID != "run-test" || p.SessionKey != "conn-1#t3" {
			t.Errorf("事件归属异常: %+v", p)
		}
		switch p.Kind {
		case model.AISshStreamTextDelta:
			if p.Channel == "answer" {
				content += p.Delta
			}
		case model.AISshStreamRoundStart:
			roundCount++
			if p.Round == 2 {
				hasRound2 = true
			}
		case model.AISshStreamStepUpsert:
			if p.Step == nil {
				continue
			}
			if p.Step.Status == model.AISshStepRunning && p.Step.Command == "uname -a" {
				hasRunning = true
			}
			if p.Step.Status == model.AISshStepDone && p.Step.Command == "uname -a" {
				hasDone = true
			}
		}
	}
	if !strings.Contains(content, "先检查内核") || !strings.Contains(content, "内核版本 5.10。") {
		t.Fatalf("文本增量缺失: %q", content)
	}
	if roundCount != 2 || !hasRound2 {
		t.Fatalf("应有 2 轮模型调用事件, got rounds=%d", roundCount)
	}
	if !hasRunning || !hasDone {
		t.Fatalf("应收到步骤 running 与 done 事件: running=%v done=%v", hasRunning, hasDone)
	}
}

// 重启模拟: 新 App 实体但同一数据目录, 仍能从磁盘恢复模型上下文续聊。
func TestAISshConversationRestoredAfterRestart(t *testing.T) {
	var calls int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		n := atomic.AddInt32(&calls, 1)
		_, _ = fmt.Fprintf(w, `{"model":"mock-model","choices":[{"message":{"role":"assistant","content":"回复%d"}}]}`, n)
	}))
	defer srv.Close()

	a, st := newAIApp(t)
	sshMockProvider(t, a, srv.URL)
	task, err := a.AISshTaskCreate("s-restart", model.AISshTaskCreateRequest{Mode: model.AISshModeSuggest, IncludeContext: true})
	if err != nil {
		t.Fatalf("AISshTaskCreate: %v", err)
	}
	key := "conn-1#" + task.ID
	if _, err := a.AISshChat(model.AISshRequest{
		SessionKey: key, SessionID: "s-restart", Mode: model.AISshModeSuggest, Prompt: "第一问",
	}); err != nil {
		t.Fatalf("first chat: %v", err)
	}
	_ = json.Marshal // 保持导入用于后续断言扩展

	// 模拟重启: 新建 App(共享同一 store/数据目录), 内存会话为空。
	a2 := &App{store: st, crypto: crypto.NewManager()}
	res2, err := a2.AISshChat(model.AISshRequest{
		SessionKey: key, SessionID: "s-restart", Mode: model.AISshModeSuggest, Prompt: "第二问",
	})
	if err != nil {
		t.Fatalf("second chat after restart: %v", err)
	}
	if res2.Content != "回复2" {
		t.Fatalf("第二问结果异常: %q", res2.Content)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("应有 2 次模型请求, got %d", len(bodies))
	}
	if !strings.Contains(bodies[1], "回复1") || !strings.Contains(bodies[1], "第二问") {
		t.Fatalf("重启后未恢复上一轮上下文: %s", bodies[1])
	}
}
