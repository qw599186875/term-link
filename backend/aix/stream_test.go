package aix

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"termlink/backend/model"
)

func streamTestClient(t *testing.T, baseURL string) *Client {
	t.Helper()
	c, err := NewClient(model.AIProvider{Kind: model.AIKindOpenAI, BaseURL: baseURL, Model: "test-model"}, "")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func writeSSEChunk(w http.ResponseWriter, payload any) {
	data, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func TestChatStreamSSEContentAndFragmentedToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != true {
			t.Errorf("请求未启用 stream: %v", body["stream"])
		}
		_, _ = fmt.Fprint(w, ": keep-alive\n\n")
		writeSSEChunk(w, map[string]any{"model": "m-stream", "choices": []any{map[string]any{"delta": map[string]any{"content": "你"}}}})
		writeSSEChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "好，正在检查"}}}})
		writeSSEChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "先看磁盘"}}}})
		// 同一条 tool_call 的 id/name/arguments 分散在多个 chunk 中。
		writeSSEChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 0, "id": "call_1", "type": "function", "function": map[string]any{"name": "ssh_exec", "arguments": `{"comm`}},
		}}}}})
		writeSSEChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 0, "function": map[string]any{"arguments": `and":"ls -la"}`}},
		}}}}})
		writeSSEChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 1, "id": "call_2", "type": "function", "function": map[string]any{"name": "skill_load", "arguments": `{"id":"disk-space"}`}},
		}}}}})
		writeSSEChunk(w, map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}})
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var mu sync.Mutex
	var got []StreamEvent
	resp, err := streamTestClient(t, srv.URL).ChatStream(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, func(ev StreamEvent) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if resp.Content != "你好，正在检查" || resp.Model != "m-stream" {
		t.Fatalf("内容/模型异常: %+v", resp)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("tool_calls 数量=%d: %+v", len(resp.ToolCalls), resp.ToolCalls)
	}
	if resp.ToolCalls[0].ID != "call_1" || resp.ToolCalls[0].Function.Name != "ssh_exec" || resp.ToolCalls[0].Function.Arguments != `{"command":"ls -la"}` {
		t.Fatalf("分片 tool_call 聚合异常: %+v", resp.ToolCalls[0])
	}
	if resp.ToolCalls[1].ID != "call_2" || resp.ToolCalls[1].Function.Name != "skill_load" {
		t.Fatalf("第二个 tool_call 异常: %+v", resp.ToolCalls[1])
	}
	if resp.Usage.TotalTokens != 15 {
		t.Fatalf("usage 未读取: %+v", resp.Usage)
	}
	var content, reasoning strings.Builder
	for _, ev := range got {
		switch ev.Kind {
		case StreamKindContent:
			content.WriteString(ev.Delta)
		case StreamKindReasoning:
			reasoning.WriteString(ev.Delta)
		}
	}
	if content.String() != "你好，正在检查" || reasoning.String() != "先看磁盘" {
		t.Fatalf("流式增量事件异常: content=%q reasoning=%q", content.String(), reasoning.String())
	}
}

func TestChatStreamFallbackToNonStreamJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "m-json",
			"choices": []any{map[string]any{"message": map[string]any{"content": "直接返回的 JSON 内容"}}},
		})
	}))
	defer srv.Close()
	var deltas []string
	resp, err := streamTestClient(t, srv.URL).ChatStream(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, func(ev StreamEvent) {
		if ev.Kind == StreamKindContent {
			deltas = append(deltas, ev.Delta)
		}
	})
	if err != nil {
		t.Fatalf("ChatStream fallback: %v", err)
	}
	if resp.Content != "直接返回的 JSON 内容" {
		t.Fatalf("内容异常: %q", resp.Content)
	}
	if len(deltas) != 1 || deltas[0] != resp.Content {
		t.Fatalf("兜底应以整段增量补发: %v", deltas)
	}
}

func TestChatStreamHTTPErrorAndMidStreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/unauthorized") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeSSEChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "部分"}}}})
		writeSSEChunk(w, map[string]any{"error": map[string]any{"message": "流中断"}})
	}))
	defer srv.Close()

	// 换 BaseURL 触发非 2xx 分支。
	c, err := NewClient(model.AIProvider{Kind: model.AIKindOpenAI, BaseURL: srv.URL + "/unauthorized", Model: "m"}, "")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.ChatStream(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, nil); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("非 2xx 应返回 HTTP 错误, got %v", err)
	}

	if _, err := streamTestClient(t, srv.URL).ChatStream(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, nil); err == nil || !strings.Contains(err.Error(), "流中断") {
		t.Fatalf("流内错误应返回错误, got %v", err)
	}
}

func TestCLIProgressWriterSuppressesProtocolJSON(t *testing.T) {
	var events []StreamEvent
	w := &cliProgressWriter{sink: func(ev StreamEvent) { events = append(events, ev) }}
	_, _ = w.Write([]byte("正在分析磁盘占用...\n"))
	w.Flush()
	if len(events) != 1 || events[0].Kind != "progress" || !strings.Contains(events[0].Delta, "正在分析") {
		t.Fatalf("普通输出应作为过程进度推送: %+v", events)
	}

	events = nil
	proto := &cliProgressWriter{sink: func(ev StreamEvent) { events = append(events, ev) }}
	_, _ = proto.Write([]byte(`{"content":"x","tool_calls":[]}`))
	proto.Flush()
	if len(events) != 0 {
		t.Fatalf("工具协议 JSON 不应出现在过程进度中: %+v", events)
	}
}
