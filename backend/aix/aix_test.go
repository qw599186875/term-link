package aix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"termlink/backend/model"
)

func TestClientChatOpenAI(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"model\":\"deepseek-chat\",\"choices\":[{\"message\":{\"role\":\"assistant\",\"content\":\"```sql\\nSELECT 1;\\n```\"}}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}"))
	}))
	defer srv.Close()

	p := model.AIProvider{Kind: model.AIKindOpenAI, BaseURL: srv.URL + "/v1/", Model: "deepseek-chat"}
	c, err := NewClient(p, "sk-test")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	resp, err := c.Chat(context.Background(), ChatRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path = %q, want /v1/chat/completions", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotBody["model"] != "deepseek-chat" {
		t.Errorf("model = %v", gotBody["model"])
	}
	if gotBody["stream"] != false {
		t.Errorf("stream = %v, want false", gotBody["stream"])
	}
	if !strings.Contains(resp.Content, "SELECT 1") {
		t.Errorf("content = %q", resp.Content)
	}
	if resp.Model != "deepseek-chat" || resp.Usage.TotalTokens != 15 {
		t.Errorf("resp = %+v", resp)
	}
}

func TestClientChatAzure(t *testing.T) {
	var gotPath, gotQuery, gotKey, gotAPIKey string
	var gotRaw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotKey = r.Header.Get("api-key")
		gotAPIKey = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotRaw = string(raw)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()

	p := model.AIProvider{Kind: model.AIKindAzure, BaseURL: srv.URL, Model: "dep1"}
	c, err := NewClient(p, "azure-key")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	resp, err := c.Chat(context.Background(), ChatRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if gotPath != "/openai/deployments/dep1/chat/completions" {
		t.Errorf("path = %q", gotPath)
	}
	if gotQuery != "api-version="+azureAPIVersion {
		t.Errorf("query = %q", gotQuery)
	}
	if gotKey != "azure-key" || gotAPIKey != "" {
		t.Errorf("key=%q authorization=%q", gotKey, gotAPIKey)
	}
	if strings.Contains(gotRaw, `"model"`) {
		t.Errorf("Azure 请求体不应包含 model 字段: %s", gotRaw)
	}
	if resp.Content != "ok" {
		t.Errorf("content = %q", resp.Content)
	}
}

func TestClientListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"b-model"},{"id":"a-model"},{"id":"b-model"},{"id":""}]}`))
	}))
	defer srv.Close()

	c, err := NewClient(model.AIProvider{BaseURL: srv.URL + "/v1"}, "")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	got := strings.Join(models, ",")
	if got != "a-model,b-model" {
		t.Errorf("models = %q, want a-model,b-model", got)
	}
}

func TestClientHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	c, err := NewClient(model.AIProvider{BaseURL: srv.URL, Model: "m"}, "bad")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}})
	if err == nil {
		t.Fatal("期望报错")
	}
	if !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "invalid api key") {
		t.Errorf("err = %v", err)
	}
}

func TestClientReasoningOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"","reasoning_content":"thinking..."}}]}`))
	}))
	defer srv.Close()

	c, err := NewClient(model.AIProvider{BaseURL: srv.URL, Model: "r1", SupportsReasoning: true}, "")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}})
	if err == nil || !strings.Contains(err.Error(), "推理") {
		t.Fatalf("err = %v, want 推理内容提示", err)
	}
}

func TestClientTestConnectionFallbackChat(t *testing.T) {
	var sawChat bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"not found"}}`))
		case "/v1/chat/completions":
			sawChat = true
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"pong"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := NewClient(model.AIProvider{BaseURL: srv.URL + "/v1", Model: "m"}, "k")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, source, err := c.TestConnection(context.Background())
	if err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	if !sawChat || source != "chat" {
		t.Errorf("sawChat=%v source=%q, want true/chat", sawChat, source)
	}
}

func TestExtractSQL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "sql 代码块",
			in:   "说明文字\n```sql\nSELECT a FROM t WHERE id = 1;\n```\n更多说明",
			want: "SELECT a FROM t WHERE id = 1;",
		},
		{
			name: "大小写语言标记",
			in:   "```SQL\nUPDATE t SET a = 1;\n```",
			want: "UPDATE t SET a = 1;",
		},
		{
			name: "多个 sql 块取最后一个(优化场景)",
			in:   "原 SQL:\n```sql\nSELECT * FROM t;\n```\n优化后:\n```sql\nSELECT id FROM t WHERE status = 1;\n```",
			want: "SELECT id FROM t WHERE status = 1;",
		},
		{
			name: "无语言标记但像 SQL",
			in:   "```\nSELECT count(*) FROM t;\n```",
			want: "SELECT count(*) FROM t;",
		},
		{
			name: "无语言标记且不像 SQL",
			in:   "```\nhello world\n```",
			want: "",
		},
		{
			name: "非 SQL 语言标记",
			in:   "```json\n{\"a\":1}\n```",
			want: "",
		},
		{
			name: "没有代码块",
			in:   "直接输出 SELECT 1; 但没有代码块",
			want: "",
		},
	}
	for _, tc := range cases {
		if got := ExtractSQL(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestBuildSQLMessages(t *testing.T) {
	gen := BuildSQLMessages(SQLAssistInput{
		Action: model.AISqlActionGenerate, Prompt: "查询最近7天的订单", Dialect: "mysql",
		Database: "shop", SchemaText: "CREATE TABLE orders (id INT);",
	})
	if len(gen) != 2 || gen[0].Role != "system" || gen[1].Role != "user" {
		t.Fatalf("消息结构不正确: %+v", gen)
	}
	joined := gen[0].Content + gen[1].Content
	for _, want := range []string{"MySQL", "查询最近7天的订单", "CREATE TABLE orders", "shop", "```sql"} {
		if !strings.Contains(joined, want) {
			t.Errorf("generate 提示词缺少 %q", want)
		}
	}

	opt := BuildSQLMessages(SQLAssistInput{
		Action: model.AISqlActionOptimize, SQL: "SELECT * FROM orders;", Dialect: "postgres",
		ErrorText: "syntax error at or near",
	})
	joined = opt[0].Content + opt[1].Content
	for _, want := range []string{"PostgreSQL", "SELECT * FROM orders;", "syntax error at or near", "优化"} {
		if !strings.Contains(joined, want) {
			t.Errorf("optimize 提示词缺少 %q", want)
		}
	}

	exp := BuildSQLMessages(SQLAssistInput{Action: model.AISqlActionExplain, SQL: "SELECT 1;"})
	if !strings.Contains(exp[1].Content, "解释") || !strings.Contains(exp[1].Content, "SELECT 1;") {
		t.Errorf("explain 提示词不正确: %s", exp[1].Content)
	}
}

func TestPresetsContainExpected(t *testing.T) {
	for _, id := range []string{"deepseek", "qwen", "hunyuan", "glm", "kimi", "ollama", "lmstudio", "azure", "custom"} {
		p, ok := PresetByID(id)
		if !ok {
			t.Errorf("缺少预设 %s", id)
			continue
		}
		if id != "custom" && id != "azure" && p.BaseURL == "" {
			t.Errorf("预设 %s BaseURL 为空", id)
		}
	}
	if _, ok := PresetByID("no-such"); ok {
		t.Error("未知预设不应命中")
	}
}

func TestBuildTransportRejectsBadProxy(t *testing.T) {
	if _, err := buildTransport("ftp://127.0.0.1:21"); err == nil {
		t.Error("不支持的代理协议应报错")
	}
	if _, err := buildTransport("://bad"); err == nil {
		t.Error("非法代理地址应报错")
	}
	if _, err := buildTransport("http://127.0.0.1:7890"); err != nil {
		t.Errorf("合法 http 代理不应报错: %v", err)
	}
}
