package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"termlink/backend/aix"
	"termlink/backend/model"
)

// ---- SSH 服务器 AI 助手 ----
// 两种模式:
//   - 建议模式(默认): 只生成命令脚本, 不执行; 由用户复制或手动填入终端。
//   - 标准模式: AI 通过 ssh_exec 工具直接在当前 SSH 连接上执行命令并读取输出。
// 安全约束:
//   - 命中 deny 规则(删根目录/格式化/关机等)的命令直接拒绝, 结果写回模型让其换方案;
//   - 命中 destructive 规则(rm、chmod 777、重启关键服务等)的命令暂停并返回 Pending,
//     待用户二次确认后由 AISshConfirm 继续; 用户拒绝则写回模型继续对话;
//   - 普通命令直接执行, 输出截断后回传模型, 防止上下文膨胀;
//   - 命令在独立 exec channel 中执行(不改动交互式终端会话状态)。

const (
	// aiSSHMaxSteps 标准模式单次对话最多调用的模型轮数(含工具回传后的继续推理)。
	aiSSHMaxSteps = 8
	// aiSSHDefaultCmdTimeout 单条命令默认超时。
	aiSSHDefaultCmdTimeout = 60 * time.Second
	// aiSSHMinCmdTimeout / aiSSHMaxCmdTimeout 单条命令超时上下限。
	aiSSHMinCmdTimeout = 5 * time.Second
	aiSSHMaxCmdTimeout = 120 * time.Second
	// aiSSHMaxOutputRunes 单条命令输出回传给模型的最大字符数(保留头尾, 中间截断)。
	aiSSHMaxOutputRunes = 8000
	// aiSSHMaxMessages 单会话保留的消息条数上限(含 system, 超出裁剪最早的对话)。
	aiSSHMaxMessages = 30
)

// sshAIConversation 单个窗格的 SSH AI 对话上下文。
type sshAIConversation struct {
	key string
	// mu 串行化同一会话的对话/确认请求(同一时刻只处理一个请求)。
	mu       sync.Mutex
	mode     string
	messages []aix.ChatMessage
	// pending 等待用户确认的危险命令(非空表示流程停在确认节点)。
	pending *sshAIPending

	// 运行取消: 与 mu 分开, AISshCancel 不需要等待正在进行的模型/命令调用。
	runMu  sync.Mutex
	runSeq int64
	cancel context.CancelFunc
}

// sshAIPending 待用户确认的危险命令及其后续工具调用队列。
type sshAIPending struct {
	connID     string
	providerID string
	// toolCalls 同一轮中尚未处理的工具调用: [0] 为待确认命令, 其余按顺序继续处理。
	toolCalls []aix.ToolCall
	command   string
	reason    string
}

// startRun 为一次对话/确认请求创建可取消的运行上下文, 返回清理函数。
func (c *sshAIConversation) startRun() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	c.runMu.Lock()
	c.runSeq++
	seq := c.runSeq
	c.cancel = cancel
	c.runMu.Unlock()
	return ctx, func() {
		c.runMu.Lock()
		if c.runSeq == seq {
			c.cancel = nil
		}
		c.runMu.Unlock()
		cancel()
	}
}

// stopRun 取消当前正在进行的请求(无进行中请求时为空操作)。
func (c *sshAIConversation) stopRun() {
	c.runMu.Lock()
	cancel := c.cancel
	c.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// getSSHConv 获取/创建窗格对应的 AI 会话。
func (a *App) getSSHConv(key string, create bool) *sshAIConversation {
	a.aiSshMu.Lock()
	defer a.aiSshMu.Unlock()
	if a.aiSshSessions == nil {
		if !create {
			return nil
		}
		a.aiSshSessions = make(map[string]*sshAIConversation)
	}
	conv := a.aiSshSessions[key]
	if conv == nil && create {
		conv = &sshAIConversation{key: key}
		a.aiSshSessions[key] = conv
	}
	return conv
}

// AISshChat SSH 助手对话入口(建议模式 / 标准模式)。
// 建议模式返回模型回复与提取出的命令(含风险标注), 不执行任何命令;
// 标准模式直接执行普通命令, 危险命令返回 Pending 等待 AISshConfirm。
func (a *App) AISshChat(req model.AISshRequest) (model.AISshResult, error) {
	key := strings.TrimSpace(req.SessionKey)
	if key == "" {
		return model.AISshResult{}, errors.New("缺少会话标识")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = model.AISshModeSuggest
	}
	if mode != model.AISshModeSuggest && mode != model.AISshModeStandard {
		return model.AISshResult{}, fmt.Errorf("不支持的 SSH 助手模式: %s", req.Mode)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return model.AISshResult{}, errors.New("请输入要咨询或执行的内容")
	}

	p, err := a.pickAIProvider(req.ProviderID)
	if err != nil {
		return model.AISshResult{}, err
	}
	if strings.TrimSpace(p.Model) == "" {
		return model.AISshResult{}, errors.New("该 AI Provider 未配置默认模型，请先在 设置 → AI 助手 中填写")
	}
	apiKey, err := a.decryptAIKey(p)
	if err != nil {
		return model.AISshResult{}, err
	}
	client, err := aix.NewClient(p, apiKey)
	if err != nil {
		return model.AISshResult{}, err
	}

	conv := a.getSSHConv(key, true)
	conv.mu.Lock()
	defer conv.mu.Unlock()

	// 待确认命令未处理时(且不是主动开新对话), 不允许直接发起新一轮。
	if conv.pending != nil && !req.NewSession {
		return model.AISshResult{}, errors.New("存在等待确认的危险命令，请先确认或拒绝后再继续")
	}

	// 模式切换或主动新对话: 重置上下文。
	if conv.mode != mode || len(conv.messages) == 0 || req.NewSession {
		conv.mode = mode
		conv.messages = nil
		conv.pending = nil
	}

	// 系统提示词每轮刷新(会话信息取最新值); 不包含任何凭据。
	metaName, metaHost, metaUser := a.sshSessionMeta(req.SessionID)
	sysMsg := aix.ChatMessage{
		Role: "system",
		Content: aix.BuildSSHSystemPrompt(aix.SSHAssistInput{
			Mode:        mode,
			SessionName: metaName,
			Host:        metaHost,
			Username:    metaUser,
		}),
	}
	if len(conv.messages) == 0 {
		conv.messages = []aix.ChatMessage{sysMsg}
	} else if conv.messages[0].Role == "system" {
		conv.messages[0] = sysMsg
	}

	// 终端最近输出仅在用户勾选"附带终端输出"时随消息附带。
	ctxText := ""
	if req.IncludeContext {
		ctxText = req.Context
	}
	conv.messages = append(conv.messages, aix.ChatMessage{
		Role:    "user",
		Content: aix.BuildSSHUserMessage(prompt, ctxText),
	})
	conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)

	runCtx, finish := conv.startRun()
	defer finish()

	if mode == model.AISshModeSuggest {
		return a.runSSHSuggest(runCtx, conv, client, p)
	}

	// 标准模式: 必须有已连接的 SSH 连接。
	connID := strings.TrimSpace(req.ConnID)
	if connID == "" {
		return model.AISshResult{}, errors.New("标准模式需要已连接的 SSH 会话")
	}
	return a.runSSHStandard(runCtx, conv, client, p, connID, nil, nil, nil)
}

// AISshConfirm 危险命令二次确认。Approve=true 执行该命令, false 拒绝执行;
// 两种情况都会把结果写回模型并继续后续流程(可能返回新的 Pending)。
func (a *App) AISshConfirm(req model.AISshConfirmRequest) (model.AISshResult, error) {
	key := strings.TrimSpace(req.SessionKey)
	if key == "" {
		return model.AISshResult{}, errors.New("缺少会话标识")
	}
	conv := a.getSSHConv(key, false)
	if conv == nil {
		return model.AISshResult{}, errors.New("当前没有等待确认的命令")
	}
	conv.mu.Lock()
	defer conv.mu.Unlock()

	pending := conv.pending
	if pending == nil || len(pending.toolCalls) == 0 {
		return model.AISshResult{}, errors.New("当前没有等待确认的命令")
	}

	p, err := a.pickAIProvider(pending.providerID)
	if err != nil {
		return model.AISshResult{}, err
	}
	apiKey, err := a.decryptAIKey(p)
	if err != nil {
		return model.AISshResult{}, err
	}
	client, err := aix.NewClient(p, apiKey)
	if err != nil {
		return model.AISshResult{}, err
	}

	runCtx, finish := conv.startRun()
	defer finish()

	steps := make([]model.AISshStep, 0, 4)
	tc := pending.toolCalls[0]
	command, timeout, parseErr := parseSSHExecArgs(tc)
	conv.pending = nil
	switch {
	case parseErr != nil:
		// 参数解析失败(理论上前置流程已拦截, 兜底): 写回模型让其修正。
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role: "tool", ToolCallID: tc.ID,
			Content: "工具参数解析失败: " + parseErr.Error() + "。请提供合法的 command 参数后重试。",
		})
		steps = append(steps, model.AISshStep{Status: model.AISshStepBlocked, Error: parseErr.Error()})
	case req.Approve:
		step, content := a.executeSSHStep(runCtx, pending.connID, command, timeout)
		// 该步骤来自用户确认后的危险命令, 标注真实风险等级。
		step.Risk = model.AISshRiskDestructive
		steps = append(steps, step)
		conv.messages = append(conv.messages, aix.ChatMessage{Role: "tool", ToolCallID: tc.ID, Content: content})
	default:
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role: "tool", ToolCallID: tc.ID,
			Content: "用户拒绝执行该命令，未执行。请不要重复尝试同一操作，改为说明情况或给出安全替代方案。",
		})
		steps = append(steps, model.AISshStep{
			Command: command, Risk: model.AISshRiskDestructive,
			Status: model.AISshStepRejected, Error: "用户拒绝执行",
		})
	}

	// 继续处理同一轮剩余的 tool_calls(若又遇到危险命令会再次暂停)。
	rest := pending.toolCalls[1:]
	return a.runSSHStandard(runCtx, conv, client, p, pending.connID, steps, nil, rest)
}

// AISshCancel 停止当前正在进行的 SSH AI 请求(模型调用与远端命令会随上下文中断)。
func (a *App) AISshCancel(sessionKey string) error {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return errors.New("缺少会话标识")
	}
	if conv := a.getSSHConv(key, false); conv != nil {
		conv.stopRun()
	}
	return nil
}

// AISshReset 清空当前窗格的 AI 对话上下文与待确认命令。
func (a *App) AISshReset(sessionKey string) error {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return errors.New("缺少会话标识")
	}
	conv := a.getSSHConv(key, false)
	if conv == nil {
		return nil
	}
	conv.stopRun()
	conv.mu.Lock()
	conv.messages = nil
	conv.mode = ""
	conv.pending = nil
	conv.mu.Unlock()

	a.aiSshMu.Lock()
	delete(a.aiSshSessions, key)
	a.aiSshMu.Unlock()
	return nil
}

// runSSHSuggest 建议模式: 单次模型调用, 提取 shell 命令并标注风险, 不执行任何命令。
func (a *App) runSSHSuggest(ctx context.Context, conv *sshAIConversation, client *aix.Client, p model.AIProvider) (model.AISshResult, error) {
	chatCtx, cancel := context.WithTimeout(ctx, providerTimeout(p))
	defer cancel()
	resp, err := client.Chat(chatCtx, aix.ChatRequest{Model: p.Model, Messages: conv.messages})
	if err != nil {
		if ctx.Err() != nil {
			return cancelledSSHResult(conv.key, model.AISshModeSuggest, p, nil, nil), nil
		}
		return model.AISshResult{}, fmt.Errorf("AI 请求失败: %w", err)
	}
	// 记入历史, 支持后续追问(如"改用 systemctl 方式")。
	conv.messages = append(conv.messages, aix.ChatMessage{Role: "assistant", Content: resp.Content})
	conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)

	rawCmds := aix.ExtractShellCommands(resp.Content)
	cmds := make([]model.AISshCommand, 0, len(rawCmds))
	for _, c := range rawCmds {
		level, reason := aix.ClassifySSHCommand(c)
		cmds = append(cmds, model.AISshCommand{Command: c, Risk: level, Note: reason})
	}
	usage := resp.Usage
	return model.AISshResult{
		SessionKey:   conv.key,
		Mode:         model.AISshModeSuggest,
		Content:      resp.Content,
		Commands:     cmds,
		ProviderName: p.Name,
		Model:        resp.Model,
		Usage:        &usage,
	}, nil
}

// runSSHStandard 标准模式主循环:
// 先处理同一轮剩余的 tool_calls, 再调用模型; 模型返回 tool_calls 时追加 assistant 消息并处理;
// 直到模型返回最终文本、遇到危险命令需确认、用户取消或达到最大步数。
// steps/rest 非空表示从 AISshConfirm 恢复继续。
func (a *App) runSSHStandard(
	ctx context.Context,
	conv *sshAIConversation,
	client *aix.Client,
	p model.AIProvider,
	connID string,
	steps []model.AISshStep,
	usage *model.AIUsage,
	rest []aix.ToolCall,
) (model.AISshResult, error) {
	if steps == nil {
		steps = make([]model.AISshStep, 0, 4)
	}
	if usage == nil {
		usage = &model.AIUsage{}
	}
	build := func() model.AISshResult {
		var u *model.AIUsage
		if usage.TotalTokens > 0 || usage.PromptTokens > 0 || usage.CompletionTokens > 0 {
			cp := *usage
			u = &cp
		}
		return model.AISshResult{
			SessionKey:   conv.key,
			Mode:         model.AISshModeStandard,
			Steps:        steps,
			ProviderName: p.Name,
			Model:        p.Model,
			Usage:        u,
		}
	}

	toolCalls := rest
	for round := 0; round < aiSSHMaxSteps; round++ {
		if ctx.Err() != nil {
			return cancelledSSHResult(conv.key, model.AISshModeStandard, p, steps, usage), nil
		}
		// 1) 处理尚未执行的工具调用(同轮 assistant 消息中剩余的项)。
		if len(toolCalls) > 0 {
			pause := a.processSSHExecCalls(ctx, conv, connID, p, toolCalls, &steps)
			if pause != nil {
				r := build()
				r.Pending = pause
				return r, nil
			}
			toolCalls = nil
			if ctx.Err() != nil {
				return cancelledSSHResult(conv.key, model.AISshModeStandard, p, steps, usage), nil
			}
		}

		// 2) 调用模型(带 ssh_exec 工具定义)。
		chatCtx, cancel := context.WithTimeout(ctx, providerTimeout(p))
		resp, err := client.Chat(chatCtx, aix.ChatRequest{
			Model:    p.Model,
			Messages: conv.messages,
			Tools:    aix.SSHTools(),
		})
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return cancelledSSHResult(conv.key, model.AISshModeStandard, p, steps, usage), nil
			}
			return model.AISshResult{}, fmt.Errorf("AI 请求失败（标准模式要求模型支持工具调用/Function Calling，可更换模型或改用建议模式）: %w", err)
		}
		usage.PromptTokens += resp.Usage.PromptTokens
		usage.CompletionTokens += resp.Usage.CompletionTokens
		usage.TotalTokens += resp.Usage.TotalTokens

		if len(resp.ToolCalls) == 0 {
			// 最终回复: 记入历史并返回。
			conv.messages = append(conv.messages, aix.ChatMessage{Role: "assistant", Content: resp.Content})
			conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)
			r := build()
			r.Content = resp.Content
			return r, nil
		}
		// 模型请求执行工具: 记录带 tool_calls 的 assistant 消息, 下一步逐个处理。
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role:      "assistant",
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})
		toolCalls = resp.ToolCalls
	}

	// 达到最大步数: 停止并给出说明, 避免死循环。
	note := fmt.Sprintf("已达到最大执行步数（%d 步），已停止继续操作。可以补充说明后继续对话。", aiSSHMaxSteps)
	conv.messages = append(conv.messages, aix.ChatMessage{Role: "assistant", Content: note})
	conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)
	r := build()
	r.Content = note
	return r, nil
}

// processSSHExecCalls 顺序处理同一轮工具调用: 普通命令直接执行; deny 直接拒绝;
// destructive 暂停并保存 pending, 返回待确认信息(由调用方拼装结果)。
func (a *App) processSSHExecCalls(
	ctx context.Context,
	conv *sshAIConversation,
	connID string,
	p model.AIProvider,
	calls []aix.ToolCall,
	steps *[]model.AISshStep,
) *model.AISshPending {
	for i, tc := range calls {
		if ctx.Err() != nil {
			return nil
		}
		command, timeout, err := parseSSHExecArgs(tc)
		if err != nil {
			// 参数解析失败: 写回 tool 消息让模型修正, 不中断流程。
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "工具参数解析失败: " + err.Error() + "。请按工具 schema 提供 command 参数后重试。",
			})
			*steps = append(*steps, model.AISshStep{
				Risk: model.AISshRiskNormal, Status: model.AISshStepBlocked, Error: err.Error(),
			})
			continue
		}
		level, reason := aix.ClassifySSHCommand(command)
		switch level {
		case model.AISshRiskDeny:
			// 强制拒绝: 不可覆盖, 直接写回拒绝结果让模型换方案。
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "命令被安全策略强制拒绝，未执行。原因: " + reason + "。请不要重复尝试，改用安全的方式完成目标，或向用户说明无法执行。",
			})
			*steps = append(*steps, model.AISshStep{
				Command: command, Risk: level, Status: model.AISshStepDenied, Error: reason,
			})
		case model.AISshRiskDestructive:
			// 危险命令: 暂停, 等用户二次确认; 同轮剩余调用一并保存。
			conv.pending = &sshAIPending{
				connID:     connID,
				providerID: p.ID,
				toolCalls:  append([]aix.ToolCall(nil), calls[i:]...),
				command:    command,
				reason:     reason,
			}
			return &model.AISshPending{Command: command, Reason: reason}
		default:
			step, content := a.executeSSHStep(ctx, connID, command, timeout)
			*steps = append(*steps, step)
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID, Content: content,
			})
		}
	}
	return nil
}

// executeSSHStep 执行一条命令并生成步骤记录与回传模型的工具结果文本。
func (a *App) executeSSHStep(ctx context.Context, connID, command string, timeout time.Duration) (model.AISshStep, string) {
	start := time.Now()
	out, err := a.execSSHForAI(ctx, connID, command, timeout)
	step := model.AISshStep{
		Command:    command,
		Risk:       model.AISshRiskNormal,
		Status:     model.AISshStepDone,
		DurationMs: time.Since(start).Milliseconds(),
		Output:     truncateSSHOutput(out),
	}
	if err != nil {
		step.Status = model.AISshStepFailed
		step.Error = err.Error()
	}
	return step, formatSSHToolContent(out, err)
}

// execSSHForAI 在指定 SSH 连接上执行命令(独立 exec channel), 带超时控制。
func (a *App) execSSHForAI(ctx context.Context, connID, command string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = aiSSHDefaultCmdTimeout
	}
	if timeout < aiSSHMinCmdTimeout {
		timeout = aiSSHMinCmdTimeout
	}
	if timeout > aiSSHMaxCmdTimeout {
		timeout = aiSSHMaxCmdTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// 审计日志只记录连接与命令长度, 不落命令内容(可能含敏感参数)。
	slog.Info("ai ssh exec", "connId", connID, "commandLen", len(command))
	if a.aiSshExec != nil {
		return a.aiSshExec(cctx, connID, command)
	}
	if a.ssh == nil {
		return "", errors.New("SSH 连接管理器未初始化")
	}
	return a.ssh.ExecContext(cctx, connID, command)
}

// sshExecArgs ssh_exec 工具的参数结构。
type sshExecArgs struct {
	Command     string `json:"command"`
	TimeoutSecs int    `json:"timeout_secs,omitempty"`
}

// parseSSHExecArgs 解析模型返回的工具调用参数。
func parseSSHExecArgs(tc aix.ToolCall) (command string, timeout time.Duration, err error) {
	if tc.Function.Name != aix.SSHExecToolName {
		return "", 0, fmt.Errorf("不支持的工具: %s", tc.Function.Name)
	}
	raw := strings.TrimSpace(tc.Function.Arguments)
	if raw == "" {
		return "", 0, errors.New("缺少 command 参数")
	}
	var args sshExecArgs
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return "", 0, fmt.Errorf("参数不是合法 JSON: %v", err)
	}
	command = strings.TrimSpace(args.Command)
	if command == "" {
		return "", 0, errors.New("command 不能为空")
	}
	timeout = time.Duration(args.TimeoutSecs) * time.Second
	if args.TimeoutSecs <= 0 {
		timeout = aiSSHDefaultCmdTimeout
	}
	return command, timeout, nil
}

// formatSSHToolContent 把命令输出与错误组装为回传模型的 tool 消息内容。
func formatSSHToolContent(out string, execErr error) string {
	out = strings.TrimSpace(out)
	var b strings.Builder
	if execErr != nil {
		b.WriteString("命令执行失败（退出码非 0 或执行异常）。\n")
		if msg := strings.TrimSpace(execErr.Error()); msg != "" && msg != out {
			b.WriteString(msg)
			b.WriteString("\n")
		}
	}
	if out != "" {
		if execErr == nil {
			b.WriteString("命令输出:\n")
		}
		b.WriteString(truncateSSHOutput(out))
	} else if execErr == nil {
		b.WriteString("命令执行完成，无输出。")
	}
	return b.String()
}

// truncateSSHOutput 按字符截断命令输出(保留头尾, 中间截断)。
func truncateSSHOutput(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= aiSSHMaxOutputRunes {
		return s
	}
	head := aiSSHMaxOutputRunes / 2
	tail := aiSSHMaxOutputRunes - head
	return string(r[:head]) + "\n...(中间输出已截断)...\n" + string(r[len(r)-tail:])
}

// trimSSHMessages 裁剪对话历史: 保留 system 与最近的消息, 且起点不落在 tool 消息上,
// 避免破坏 assistant(tool_calls) 与 tool 消息的配对。
func trimSSHMessages(msgs []aix.ChatMessage, limit int) []aix.ChatMessage {
	if len(msgs) <= limit || limit < 4 {
		return msgs
	}
	hasSys := msgs[0].Role == "system"
	start := len(msgs) - limit
	if hasSys {
		start++
	}
	if start < 0 {
		start = 0
	}
	for start < len(msgs) && msgs[start].Role == "tool" {
		start++
	}
	out := make([]aix.ChatMessage, 0, len(msgs)-start+1)
	if hasSys {
		out = append(out, msgs[0])
	}
	out = append(out, msgs[start:]...)
	return out
}

// cancelledSSHResult 构造用户停止后的结果(保留已执行步骤)。
func cancelledSSHResult(key, mode string, p model.AIProvider, steps []model.AISshStep, usage *model.AIUsage) model.AISshResult {
	r := model.AISshResult{
		SessionKey:   key,
		Mode:         mode,
		Content:      "已停止",
		Steps:        steps,
		Cancelled:    true,
		ProviderName: p.Name,
		Model:        p.Model,
	}
	if usage != nil && (usage.TotalTokens > 0 || usage.PromptTokens > 0 || usage.CompletionTokens > 0) {
		cp := *usage
		r.Usage = &cp
	}
	return r
}

// providerTimeout 返回 Provider 配置的单次请求超时, 未配置时取默认值。
func providerTimeout(p model.AIProvider) time.Duration {
	if p.TimeoutSecs > 0 {
		return time.Duration(p.TimeoutSecs) * time.Second
	}
	return aix.DefaultTimeoutSecs * time.Second
}

// sshSessionMeta 从会话配置取名称/主机/用户作为提示词上下文(不读取任何凭据)。
func (a *App) sshSessionMeta(sessionID string) (name, host, username string) {
	id := strings.TrimSpace(sessionID)
	if id == "" || a.store == nil {
		return "", "", ""
	}
	for _, s := range a.store.Sessions() {
		if s.ID != id {
			continue
		}
		name = strings.TrimSpace(s.Name)
		if name == "" {
			name = strings.TrimSpace(s.Host)
		}
		return name, strings.TrimSpace(s.Host), strings.TrimSpace(s.Username)
	}
	return "", "", ""
}
