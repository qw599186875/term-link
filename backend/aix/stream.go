package aix

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"termlink/backend/model"
)

// 流式输出事件类型。
const (
	StreamKindContent   = "content"   // 回答正文增量
	StreamKindReasoning = "reasoning" // 推理/思考增量
)

// StreamEvent 一次模型流式增量事件。
type StreamEvent struct {
	Kind  string
	Delta string
}

// StreamSink 流式增量回调(可为空); 实现方应避免阻塞, 回调在请求协程内同步执行。
type StreamSink func(StreamEvent)

// StreamingChatClient 可选流式接口; 未实现时调用方退回普通 Chat。
type StreamingChatClient interface {
	ChatStream(ctx context.Context, in ChatRequest, sink StreamSink) (*ChatResponse, error)
}

// ChatStream 发起流式对话请求(OpenAI 兼容 SSE)。
// 逐块解析 delta.content / delta.reasoning_content, 按 index 聚合分片的 tool_calls;
// 若服务端忽略 stream 返回普通 JSON, 自动按非流式结果解析兜底。
func (c *Client) ChatStream(ctx context.Context, in ChatRequest, sink StreamSink) (*ChatResponse, error) {
	if len(in.Messages) == 0 {
		return nil, errors.New("消息列表为空")
	}
	modelName, payload, err := c.buildChatPayload(in, true)
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, c.chatEndpoint(modelName), payload)
	if err != nil {
		return nil, err
	}
	// SSE 需要流式响应, 避免中间网关/客户端缓冲。
	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return nil, decodeError(resp.StatusCode, body)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "text/event-stream") {
		body, err := io.ReadAll(io.LimitReader(resp.Body, cliMaxStdoutBytes))
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("读取响应失败: %w", err)
		}
		parsed, err := parseNonStreamChat(body, modelName)
		if err != nil {
			return nil, err
		}
		emitStreamAll(parsed, sink)
		return parsed, nil
	}

	modelOut := modelName
	content := strings.Builder{}
	reasoning := strings.Builder{}
	type partialTool struct {
		id   string
		typ  string
		name string
		args strings.Builder
	}
	toolsByIndex := map[int]*partialTool{}
	var usage model.AIUsage

	scanner := bufio.NewReaderSize(resp.Body, 64*1024)
	for {
		line, readErr := scanner.ReadString('\n')
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}
			if data != "" {
				var chunk streamChunk
				if err := json.Unmarshal([]byte(data), &chunk); err != nil {
					// 单块解析失败不终止整个流; 若已有内容则忽略该块, 否则在末尾按空内容处理。
					if readErr != nil {
						break
					}
					continue
				}
				if chunk.Error != nil && chunk.Error.Message != "" {
					return nil, fmt.Errorf("模型流式响应错误: %s", chunk.Error.Message)
				}
				if chunk.Model != "" {
					modelOut = chunk.Model
				}
				if chunk.Usage != nil {
					usage = model.AIUsage{
						PromptTokens:     chunk.Usage.PromptTokens,
						CompletionTokens: chunk.Usage.CompletionTokens,
						TotalTokens:      chunk.Usage.TotalTokens,
					}
				}
				if len(chunk.Choices) > 0 {
					delta := chunk.Choices[0].Delta
					if delta.Content != "" {
						content.WriteString(delta.Content)
						if sink != nil {
							sink(StreamEvent{Kind: StreamKindContent, Delta: delta.Content})
						}
					}
					if delta.ReasoningContent != "" {
						reasoning.WriteString(delta.ReasoningContent)
						if sink != nil {
							sink(StreamEvent{Kind: StreamKindReasoning, Delta: delta.ReasoningContent})
						}
					}
					for _, tc := range delta.ToolCalls {
						idx := 0
						if tc.Index != nil {
							idx = *tc.Index
						}
						pt := toolsByIndex[idx]
						if pt == nil {
							pt = &partialTool{}
							toolsByIndex[idx] = pt
						}
						if tc.ID != "" {
							pt.id = tc.ID
						}
						if tc.Type != "" {
							pt.typ = tc.Type
						}
						if tc.Function.Name != "" {
							// 个别网关会把完整函数名重复下发, 已存在同名时不重复拼接。
							if pt.name == "" {
								pt.name = tc.Function.Name
							} else if !strings.HasSuffix(pt.name, tc.Function.Name) {
								pt.name += tc.Function.Name
							}
						}
						if tc.Function.Arguments != "" {
							pt.args.WriteString(tc.Function.Arguments)
						}
					}
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("读取流式响应失败: %w", readErr)
		}
	}

	indices := make([]int, 0, len(toolsByIndex))
	for idx := range toolsByIndex {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	toolCalls := make([]ToolCall, 0, len(indices))
	for _, idx := range indices {
		pt := toolsByIndex[idx]
		if pt == nil {
			continue
		}
		typ := pt.typ
		if typ == "" {
			typ = "function"
		}
		toolCalls = append(toolCalls, ToolCall{
			ID:       pt.id,
			Type:     typ,
			Function: ToolFunction{Name: pt.name, Arguments: pt.args.String()},
		})
	}

	final := strings.TrimSpace(content.String())
	if final == "" && len(toolCalls) == 0 {
		if strings.TrimSpace(reasoning.String()) != "" {
			return nil, errors.New("模型仅返回推理内容而未返回结果(请更换非推理模型或稍后重试)")
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("模型返回内容为空")
	}
	return &ChatResponse{
		Content:   final,
		ToolCalls: toolCalls,
		Model:     modelOut,
		Usage:     usage,
	}, nil
}

// buildChatPayload 构造对话请求体(流式与非流式共用)。
func (c *Client) buildChatPayload(in ChatRequest, stream bool) (string, any, error) {
	modelName := strings.TrimSpace(in.Model)
	if modelName == "" {
		modelName = strings.TrimSpace(c.provider.Model)
	}
	if modelName == "" {
		if c.kind() == model.AIKindAzure {
			return "", nil, errors.New("未配置模型(部署名, deployment)")
		}
		return "", nil, errors.New("未配置默认模型")
	}
	type wireRequest struct {
		Model       string        `json:"model,omitempty"`
		Messages    []ChatMessage `json:"messages"`
		Temperature *float64      `json:"temperature,omitempty"`
		MaxTokens   int           `json:"max_tokens,omitempty"`
		Stream      bool          `json:"stream"`
		Tools       []Tool        `json:"tools,omitempty"`
	}
	payload := wireRequest{Messages: in.Messages, Stream: stream, Tools: in.Tools}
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
	return modelName, payload, nil
}

// streamChunk SSE data 块结构(兼容 OpenAI / Azure 流式响应)。
type streamChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// parseNonStreamChat 解析非流式 chat/completions 响应(流式请求被网关忽略时的兜底)。
func parseNonStreamChat(body []byte, modelName string) (*ChatResponse, error) {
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

// emitStreamAll 非流式响应以整段增量补发, 保证前端流式展示路径一致。
func emitStreamAll(resp *ChatResponse, sink StreamSink) {
	if sink == nil || resp == nil {
		return
	}
	if resp.Content != "" {
		sink(StreamEvent{Kind: StreamKindContent, Delta: resp.Content})
	}
}
