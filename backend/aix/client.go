package aix

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"termlink/backend/model"
)

const (
	// DefaultTimeoutSecs 未配置超时时使用的默认请求超时(秒)。
	DefaultTimeoutSecs = 90
	// azureAPIVersion Azure OpenAI 对话接口默认 api-version。
	azureAPIVersion = "2024-06-01"
	// maxErrorBody 错误响应体最大读取字节数(避免大 HTML 错误页塞满提示)。
	maxErrorBody = 4096
)

// ChatMessage 对话消息(OpenAI chat/completions 格式)。
// 普通对话只填 Role/Content; 工具调用场景下 assistant 消息会带 ToolCalls, tool 消息带 ToolCallID。
type ChatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall 模型返回的工具调用(OpenAI function calling 格式)。
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction 工具调用中的函数名与 JSON 参数文本。
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// UnmarshalJSON 兼容 arguments 为 JSON 字符串(标准写法)或直接为 JSON 对象(部分兼容服务)两种形式。
func (f *ToolFunction) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.Name = raw.Name
	arg := bytes.TrimSpace(raw.Arguments)
	if len(arg) == 0 || bytes.Equal(arg, []byte("null")) {
		f.Arguments = ""
		return nil
	}
	if arg[0] == '"' {
		var s string
		if err := json.Unmarshal(arg, &s); err != nil {
			return err
		}
		f.Arguments = s
		return nil
	}
	f.Arguments = string(arg)
	return nil
}

// Tool 提供给模型的工具定义(OpenAI function calling 格式)。
type Tool struct {
	Type     string  `json:"type"` // 固定为 "function"
	Function ToolDef `json:"function"`
}

// ToolDef 工具函数描述(参数 Schema 由各工具自行构造)。
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ChatRequest 对话请求参数。
type ChatRequest struct {
	Model       string
	Messages    []ChatMessage
	Temperature *float64
	MaxTokens   int
	// Tools 工具定义列表(为空表示普通对话)。
	Tools []Tool
}

// ChatResponse 对话响应。
type ChatResponse struct {
	Content   string
	ToolCalls []ToolCall // 模型请求执行的工具调用(标准模式使用)
	Model     string
	Usage     model.AIUsage
}

// ChatClient 统一对话后端接口: HTTP API Provider(*Client)与本地 Agent CLI(*CLIClient)均实现。
type ChatClient interface {
	Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error)
}

// Client 单个 Provider 的 HTTP 客户端。
type Client struct {
	provider model.AIProvider
	apiKey   string
	http     *http.Client
}

// NewClient 根据 Provider 配置与明文 API Key 构造客户端。
func NewClient(p model.AIProvider, apiKey string) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		return nil, errors.New("未配置 Base URL")
	}
	u, err := url.ParseRequestURI(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("Base URL 无效: %s", base)
	}
	tr, err := buildTransport(p.ProxyURL)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(p.TimeoutSecs) * time.Second
	if p.TimeoutSecs <= 0 {
		timeout = DefaultTimeoutSecs * time.Second
	}
	return &Client{
		provider: p,
		apiKey:   strings.TrimSpace(apiKey),
		http:     &http.Client{Timeout: timeout, Transport: tr},
	}, nil
}

// buildTransport 构造带可选代理的 HTTP Transport。
// 代理支持 http/https/socks5:// 前缀(Go 标准库 ProxyURL 原生支持这些 scheme)。
func buildTransport(proxyRaw string) (*http.Transport, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	raw := strings.TrimSpace(proxyRaw)
	if raw == "" {
		return tr, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("代理地址无效: %s", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		tr.Proxy = http.ProxyURL(u)
	default:
		return nil, fmt.Errorf("不支持的代理协议: %s (支持 http/https/socks5)", u.Scheme)
	}
	return tr, nil
}

// kind 返回规范化后的 Provider 类型(空视为 openai)。
func (c *Client) kind() string {
	if strings.EqualFold(strings.TrimSpace(c.provider.Kind), model.AIKindAzure) {
		return model.AIKindAzure
	}
	return model.AIKindOpenAI
}

// baseURL 返回去掉尾部斜杠的 Base URL。
func (c *Client) baseURL() string {
	return strings.TrimRight(strings.TrimSpace(c.provider.BaseURL), "/")
}

// newRequest 构造带认证与自定义请求头的 HTTP 请求。
func (c *Client) newRequest(ctx context.Context, method, endpoint string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.kind() == model.AIKindAzure {
		if c.apiKey != "" {
			req.Header.Set("api-key", c.apiKey)
		}
	} else if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	// 自定义请求头优先级最高(可覆盖认证头, 适配特殊网关)。
	for k, v := range c.provider.Headers {
		if k = strings.TrimSpace(k); k != "" {
			req.Header.Set(k, v)
		}
	}
	return req, nil
}

// apiErrorBody 常见错误响应结构(兼容 error.message 与顶层 message)。
type apiErrorBody struct {
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Message string `json:"message"`
}

// decodeError 从非 2xx 响应中提取可读错误信息。
func decodeError(status int, body []byte) error {
	var eb apiErrorBody
	if json.Unmarshal(body, &eb) == nil {
		msg := ""
		if eb.Error != nil {
			msg = eb.Error.Message
		}
		if msg == "" {
			msg = eb.Message
		}
		if msg = strings.TrimSpace(msg); msg != "" {
			return fmt.Errorf("HTTP %d: %s", status, truncateRunes(msg, 300))
		}
	}
	raw := strings.TrimSpace(string(body))
	if raw == "" {
		return fmt.Errorf("HTTP %d", status)
	}
	return fmt.Errorf("HTTP %d: %s", status, truncateRunes(raw, 300))
}

// doJSON 发起请求并检查状态码; 返回成功响应的响应体。
func (c *Client) doJSON(req *http.Request) ([]byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, decodeError(resp.StatusCode, body)
	}
	return body, nil
}

// chatEndpoint 返回对话接口地址。
func (c *Client) chatEndpoint(modelName string) string {
	base := c.baseURL()
	if c.kind() == model.AIKindAzure {
		// 容错: Base URL 误填成带 /openai 后缀时去掉, 避免拼出 /openai/openai/...
		base = strings.TrimSuffix(base, "/openai")
		return fmt.Sprintf("%s/openai/deployments/%s/chat/completions?api-version=%s",
			base, url.PathEscape(modelName), azureAPIVersion)
	}
	return base + "/chat/completions"
}

// Chat 发起非流式对话请求。
func (c *Client) Chat(ctx context.Context, in ChatRequest) (*ChatResponse, error) {
	if len(in.Messages) == 0 {
		return nil, errors.New("消息列表为空")
	}
	modelName := strings.TrimSpace(in.Model)
	if modelName == "" {
		modelName = strings.TrimSpace(c.provider.Model)
	}
	if modelName == "" {
		if c.kind() == model.AIKindAzure {
			return nil, errors.New("未配置模型(部署名, deployment)")
		}
		return nil, errors.New("未配置默认模型")
	}

	type wireRequest struct {
		Model       string        `json:"model,omitempty"`
		Messages    []ChatMessage `json:"messages"`
		Temperature *float64      `json:"temperature,omitempty"`
		MaxTokens   int           `json:"max_tokens,omitempty"`
		Stream      bool          `json:"stream"`
		Tools       []Tool        `json:"tools,omitempty"`
	}
	payload := wireRequest{Messages: in.Messages, Stream: false, Tools: in.Tools}
	if c.kind() != model.AIKindAzure {
		payload.Model = modelName
	}
	temp := in.Temperature
	// 推理模型通常忽略/不支持 temperature, 未显式指定时不传。
	if temp == nil && !c.provider.SupportsReasoning {
		t := 0.2
		temp = &t
	}
	payload.Temperature = temp
	payload.MaxTokens = in.MaxTokens

	req, err := c.newRequest(ctx, http.MethodPost, c.chatEndpoint(modelName), payload)
	if err != nil {
		return nil, err
	}
	body, err := c.doJSON(req)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content          string     `json:"content"`
				ReasoningContent string     `json:"reasoning_content"`
				ToolCalls        []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}
	if len(resp.Choices) == 0 {
		return nil, errors.New("模型未返回任何候选结果")
	}
	content := strings.TrimSpace(resp.Choices[0].Message.Content)
	toolCalls := resp.Choices[0].Message.ToolCalls
	// 带工具调用的回复允许 content 为空(模型只返回 tool_calls)。
	if content == "" && len(toolCalls) == 0 {
		if strings.TrimSpace(resp.Choices[0].Message.ReasoningContent) != "" {
			return nil, errors.New("模型仅返回推理内容而未返回结果(请更换非推理模型或稍后重试)")
		}
		return nil, errors.New("模型返回内容为空")
	}
	if resp.Model == "" {
		resp.Model = modelName
	}
	return &ChatResponse{
		Content:   content,
		ToolCalls: toolCalls,
		Model:     resp.Model,
		Usage: model.AIUsage{
			PromptTokens:     resp.Usage.PromptTokens,
			CompletionTokens: resp.Usage.CompletionTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		},
	}, nil
}

// ListModels 拉取可用模型 id 列表(GET /models, OpenAI 兼容)。
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	if c.kind() == model.AIKindAzure {
		return nil, errors.New("Azure OpenAI 不支持自动拉取模型列表, 请手动填写模型名(部署名)")
	}
	req, err := c.newRequest(ctx, http.MethodGet, c.baseURL()+"/models", nil)
	if err != nil {
		return nil, err
	}
	body, err := c.doJSON(req)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析模型列表失败: %w", err)
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(resp.Data))
	for _, m := range resp.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}
	// 部分服务(旧 Ollama 原生格式)返回 models[].name。
	if len(out) == 0 {
		for _, m := range resp.Models {
			id := strings.TrimSpace(m.ID)
			if id == "" {
				id = strings.TrimSpace(m.Name)
			}
			if id != "" {
				if _, ok := seen[id]; !ok {
					seen[id] = struct{}{}
					out = append(out, id)
				}
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// TestConnection 测试连接。
// 优先拉取模型列表(最轻量, 不消耗 token); 对 Azure 或 /models 不可用但已配置模型的场景,
// 用一次最小对话请求探测。source 返回 "models" 或 "chat"。
func (c *Client) TestConnection(ctx context.Context) ([]string, string, error) {
	models, err := c.ListModels(ctx)
	if err == nil {
		return models, "models", nil
	}
	if strings.TrimSpace(c.provider.Model) != "" {
		if _, perr := c.Chat(ctx, ChatRequest{
			Messages: []ChatMessage{{Role: "user", Content: "ping"}},
			// 不限制输出长度: 部分服务对 max_tokens 的字段名有差异, 这里保持最小请求体。
		}); perr == nil {
			return nil, "chat", nil
		} else {
			return nil, "", fmt.Errorf("拉取模型失败(%v); 对话探测也失败: %w", err, perr)
		}
	}
	return nil, "", err
}

// truncateRunes 按字符截断字符串(避免切断多字节字符)。
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
