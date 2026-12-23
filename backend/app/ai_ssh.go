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
//   - 建议模式(默认): AI 通过 ssh_exec 自动执行只读查询命令并读取输出;
//     写操作(含危险操作)不执行, 转为脚本卡片由用户决定是否执行; deny 规则命令直接拒绝。
//   - 标准模式: AI 通过 ssh_exec 直接在目标 SSH 连接上执行命令(含写操作)并读取输出。
// 安全约束:
//   - 命中 deny 规则(删根目录/格式化/关机等)的命令直接拒绝, 结果写回模型让其换方案;
//   - 标准模式命中 destructive 规则(rm、chmod 777、重启关键服务等)的命令暂停并返回 Pending,
//     待用户二次确认后由 AISshConfirm 继续; 用户拒绝则写回模型继续对话;
//   - 命令在独立 exec channel 中执行(不改动交互式终端会话状态), 输出截断后回传模型;
//   - 最大工具调用轮次从全局设置读取(默认 30, 上限 200), 防止死循环;
//   - 会话按前端 SessionKey 隔离(支持多任务), 切换模式/模型保留已有上下文。

const (
	// aiSSHDefaultMaxSteps 单次对话默认最大模型/工具轮次(全局设置 aiSshMaxSteps 可覆盖)。
	aiSSHDefaultMaxSteps = 30
	// aiSSHMaxStepsLimit 轮次配置上限, 避免异常配置导致长时间循环。
	aiSSHMaxStepsLimit = 200
	// aiSSHDefaultCmdTimeout 单条命令默认超时。
	aiSSHDefaultCmdTimeout = 60 * time.Second
	// aiSSHMinCmdTimeout / aiSSHMaxCmdTimeout 单条命令超时上下限。
	aiSSHMinCmdTimeout = 5 * time.Second
	aiSSHMaxCmdTimeout = 120 * time.Second
	// aiSSHMaxOutputRunes 单条命令输出回传给模型的最大字符数(保留头尾, 中间截断)。
	aiSSHMaxOutputRunes = 8000
	// aiSSHMaxMessages 单会话保留的消息条数上限(含 system, 超出裁剪最早的对话)。
	aiSSHMaxMessages = 60
)

// aiSSHMaxStepsFor 规范化最大轮次: <=0 使用默认值, 超过上限则封顶。
func aiSSHMaxStepsFor(v int) int {
	if v <= 0 {
		return aiSSHDefaultMaxSteps
	}
	if v > aiSSHMaxStepsLimit {
		return aiSSHMaxStepsLimit
	}
	return v
}

// aiSSHMaxSteps 读取全局设置中的 SSH 助手最大执行轮次。
func (a *App) aiSSHMaxSteps() int {
	if a.store == nil {
		return aiSSHDefaultMaxSteps
	}
	return aiSSHMaxStepsFor(a.store.Settings().AISshMaxSteps)
}

// sshAIConversation 单个窗格的 SSH AI 对话上下文。
type sshAIConversation struct {
	key string
	// mu 串行化同一会话的对话/确认请求(同一时刻只处理一个请求)。
	mu       sync.Mutex
	mode     string
	messages []aix.ChatMessage
	// pending 等待用户确认的危险命令(非空表示流程停在确认节点)。
	pending *sshAIPending
	// stream 当前运行的流式事件上下文(仅运行期间非空, 由 conv.mu 保护)。
	stream  *sshStreamCtx
	stepSeq int
	// persistScope 当前会话隔离域(用于运行过程中断点式保存模型上下文)。
	persistScope string

	// 运行取消: 与 mu 分开, AISshCancel 不需要等待正在进行的模型/命令调用。
	runMu  sync.Mutex
	runSeq int64
	cancel context.CancelFunc
}

// sshAIPending 待用户确认的危险命令及其后续工具调用队列。
type sshAIPending struct {
	connID     string
	providerID string
	// model 发起确认流程时实际使用的模型(用户可能临时切换过模型)。
	model string
	// toolCalls 同一轮中尚未处理的工具调用: [0] 为待确认操作, 其余按顺序继续处理。
	toolCalls []aix.ToolCall
	command   string
	reason    string
	// kind 待确认操作类型: 空值/exec 为 shell 命令, plugin 为插件的危险 AI 工具, capability 为能力包。
	kind string
	// mode 进入确认节点时的权限模式(恢复后按原模式继续)。
	mode string
	// risk 触发确认的风险等级(deny 表示全权限模式下命中硬性禁止清单)。
	risk string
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
// 建议模式带可用连接时自动执行只读查询命令并返回执行步骤, 写操作转为脚本卡片;
// 无连接时退化为纯文本建议(只输出脚本, 不执行)。
// 标准模式直接执行普通命令(含写操作), 危险命令返回 Pending 等待 AISshConfirm。
func (a *App) AISshChat(req model.AISshRequest) (model.AISshResult, error) {
	key := strings.TrimSpace(req.SessionKey)
	if key == "" {
		return model.AISshResult{}, errors.New("缺少会话标识")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = model.AISshModeSuggest
	}
	if mode != model.AISshModeSuggest && mode != model.AISshModeStandard && mode != model.AISshModeFull {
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
	// 允许本次请求临时指定模型(前端底部模型选择); 未指定时使用 Provider 默认模型。
	if m := strings.TrimSpace(req.Model); m != "" {
		p.Model = m
	}
	if p.Kind != model.AIKindCLI && strings.TrimSpace(p.Model) == "" {
		return model.AISshResult{}, errors.New("该 AI Provider 未配置默认模型，请先在 设置 → AI 助手 中填写")
	}
	client, err := a.newAIChatClient(p)
	if err != nil {
		return model.AISshResult{}, err
	}

	conv := a.getSSHConv(key, true)
	conv.mu.Lock()
	defer conv.mu.Unlock()

	// 待确认命令未处理时(且不是主动开新对话), 不允许直接发起新一轮。
	scope := strings.TrimSpace(req.SessionID)
	conv.persistScope = scope
	if !req.NewSession {
		// 首次访问该任务时从磁盘恢复模型上下文(重启后仍可续聊; 不恢复待确认命令)。
		a.loadSSHConvFromStore(scope, sshTaskFromKey(key), conv)
	}
	if conv.pending != nil && !req.NewSession {
		return model.AISshResult{}, errors.New("存在等待确认的危险命令，请先确认或拒绝后再继续")
	}

	// 仅主动新对话才重置上下文; 切换模式/模型保留多轮历史, 系统提示词在下方按当前模式刷新。
	if req.NewSession {
		conv.messages = nil
		conv.pending = nil
	}
	conv.mode = mode

	// 系统提示词每轮刷新(会话信息取最新值); 不包含任何凭据。
	// 末尾附带技能目录(ID/名称/描述), 带工具路径下模型可调用 skill_load 工具按需加载完整步骤。
	skills := a.aiSSHSkills()
	withTools := mode != model.AISshModeSuggest || strings.TrimSpace(req.ConnID) != ""
	metaName, metaHost, metaUser := a.sshSessionMeta(req.SessionID)
	sysPrompt := aix.BuildSSHSystemPrompt(aix.SSHAssistInput{
		Mode:        mode,
		SessionName: metaName,
		Host:        metaHost,
		Username:    metaUser,
	}) + aix.SkillCatalogPromptFor(skills, withTools)
	if withTools {
		// 已启用插件声明的 AI 工具与能力包目录(仅带工具路径下发, 无连接纯文本建议路径不提示)。
		sysPrompt += a.pluginToolsPrompt()
		sysPrompt += a.capabilityToolsPrompt()
	}
	sysMsg := aix.ChatMessage{
		Role:    "system",
		Content: sysPrompt,
	}
	if len(conv.messages) == 0 {
		conv.messages = []aix.ChatMessage{sysMsg}
	} else if conv.messages[0].Role == "system" {
		conv.messages[0] = sysMsg
	} else {
		conv.messages = append([]aix.ChatMessage{sysMsg}, conv.messages...)
	}

	// 终端最近输出仅在用户勾选"附带终端输出"时随消息附带。
	ctxText := ""
	if req.IncludeContext {
		ctxText = req.Context
	}
	connID := strings.TrimSpace(req.ConnID)
	// 本消息显式选择的技能: 完整步骤随用户消息进入历史(后续追问仍可见)。
	// 未显式选择且无可用连接(建议模式退化为纯文本建议, 不能调用工具加载技能)时, 按关键词自动匹配技能。
	selectedSkills := resolveSSHSkills(skills, req.Skills)
	if len(selectedSkills) == 0 && mode == model.AISshModeSuggest && connID == "" {
		selectedSkills = autoMatchSSHSkills(skills, prompt)
	}
	conv.messages = append(conv.messages, aix.ChatMessage{
		Role:    "user",
		Content: aix.BuildSSHUserMessageWithSkills(prompt, ctxText, selectedSkills),
	})
	conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)
	// 用户消息与当前已有步骤先落盘, 进程中途退出也能保留提问。
	a.persistSSHConv(scope, key, conv)

	runCtx, finish := conv.startRun()
	defer finish()

	// 创建本次运行的流式上下文; 同一任务同一时刻只有一个运行, 事件用 runId 区分迟到消息。
	runID := strings.TrimSpace(req.RunID)
	if runID == "" {
		runID = fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	st := a.newSSHStream(key, runID)
	conv.stream = st
	defer func() { conv.stream = nil }()
	// 无论成功/失败/取消, 退出时保存模型上下文(前端展示数据由前端另行保存)。
	defer a.persistSSHConv(scope, key, conv)

	if mode != model.AISshModeSuggest && connID == "" {
		return model.AISshResult{}, errors.New("标准/全权限模式需要已连接的 SSH 会话")
	}
	// 建议模式没有可用 SSH 连接时退化为纯文本建议(只生成脚本, 不执行、不携带工具)。
	if mode == model.AISshModeSuggest && connID == "" {
		return a.runSSHSuggest(runCtx, conv, client, p)
	}
	return a.runSSHAgent(runCtx, conv, client, p, connID, mode, a.aiSSHMaxSteps(), skills, nil, nil, nil, nil)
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
	conv.persistScope = strings.TrimSpace(req.SessionID)

	pending := conv.pending
	if pending == nil || len(pending.toolCalls) == 0 {
		return model.AISshResult{}, errors.New("当前没有等待确认的命令")
	}

	p, err := a.pickAIProvider(pending.providerID)
	if err != nil {
		return model.AISshResult{}, err
	}
	if m := strings.TrimSpace(pending.model); m != "" {
		p.Model = m
	}
	client, err := a.newAIChatClient(p)
	if err != nil {
		return model.AISshResult{}, err
	}

	runCtx, finish := conv.startRun()
	defer finish()

	runID := strings.TrimSpace(req.RunID)
	if runID == "" {
		runID = fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	conv.stream = a.newSSHStream(key, runID)
	defer func() { conv.stream = nil }()
	confirmScope := strings.TrimSpace(req.SessionID)
	defer a.persistSSHConv(confirmScope, key, conv)

	steps := make([]model.AISshStep, 0, 4)
	tc := pending.toolCalls[0]
	conv.pending = nil
	confirmMode := pending.mode
	if confirmMode == "" {
		confirmMode = model.AISshModeStandard
	}
	confirmRisk := pending.risk
	if confirmRisk == "" {
		confirmRisk = model.AISshRiskDestructive
	}
	switch pending.kind {
	case model.AISshStepKindPlugin:
		// 危险插件工具: 允许则调用插件后端方法, 拒绝则记录步骤并写回模型。
		a.confirmPluginToolCall(runCtx, conv, tc, req.Approve, confirmRisk, &steps)
	case model.AISshStepKindCapability:
		// 危险能力包: 允许则调用能力方法, 拒绝则记录步骤并写回模型。
		a.confirmCapabilityCall(runCtx, conv, tc, req.Approve, confirmRisk, &steps)
	default:
		command, timeout, parseErr := parseSSHExecArgs(tc)
		switch {
		case parseErr != nil:
			// 参数解析失败(理论上前置流程已拦截, 兜底): 写回模型让其修正。
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "工具参数解析失败: " + parseErr.Error() + "。请提供合法的 command 参数后重试。",
			})
			steps = append(steps, model.AISshStep{Status: model.AISshStepBlocked, Error: parseErr.Error()})
		case req.Approve:
			step, content := a.executeSSHStepLive(runCtx, conv, pending.connID, command, timeout, false, confirmRisk)
			// 该步骤来自用户确认后的命令, 保留发起确认时的真实风险等级。
			steps = append(steps, step)
			conv.messages = append(conv.messages, aix.ChatMessage{Role: "tool", ToolCallID: tc.ID, Content: content})
		default:
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "用户拒绝执行该命令，未执行。请不要重复尝试同一操作，改为说明情况或给出安全替代方案。",
			})
			steps = append(steps, model.AISshStep{
				Command: command, Risk: confirmRisk,
				Status: model.AISshStepRejected, Error: "用户拒绝执行",
			})
		}
	}

	// 继续处理同一轮剩余的 tool_calls(若又遇到危险命令会再次暂停)。
	rest := pending.toolCalls[1:]
	skills := a.aiSSHSkills()
	return a.runSSHAgent(runCtx, conv, client, p, pending.connID, confirmMode, a.aiSSHMaxSteps(), skills, steps, nil, nil, rest)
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

// appendSuggestCommand 整理一条待用户确认执行的命令并追加(按命令文本去重):
// deny/destructive 保留策略判定; 普通但非只读的命令标记为写操作(write); 只读命令标为 normal。
func appendSuggestCommand(commands *[]model.AISshCommand, command string) {
	command = strings.TrimSpace(command)
	if command == "" {
		return
	}
	for _, c := range *commands {
		if c.Command == command {
			return
		}
	}
	level, reason := aix.ClassifySSHCommand(command)
	if level == model.AISshRiskNormal && !aix.IsSSHReadOnlyCommand(command) {
		level, reason = model.AISshRiskWrite, ""
	}
	*commands = append(*commands, model.AISshCommand{Command: command, Risk: level, Note: reason})
}

// plainSSHChatMessages 构造纯文本建议请求的历史消息: 去掉 tool_calls/tool 消息。
// 无 SSH 连接时不携带工具定义, 部分兼容接口会拒绝没有 tools 定义的 tool 消息。
func plainSSHChatMessages(msgs []aix.ChatMessage) []aix.ChatMessage {
	hasTool := false
	for _, m := range msgs {
		if m.Role == "tool" || len(m.ToolCalls) > 0 {
			hasTool = true
			break
		}
	}
	if !hasTool {
		return msgs
	}
	out := make([]aix.ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case "tool":
			continue
		case "assistant":
			if len(m.ToolCalls) > 0 {
				if strings.TrimSpace(m.Content) == "" {
					continue
				}
				out = append(out, aix.ChatMessage{Role: "assistant", Content: m.Content})
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

// runSSHSuggest 建议模式(无可用 SSH 连接时): 单次模型调用, 提取 shell 命令并标注风险, 不执行任何命令。
func (a *App) runSSHSuggest(ctx context.Context, conv *sshAIConversation, client aix.ChatClient, p model.AIProvider) (model.AISshResult, error) {
	chatCtx, cancel := context.WithTimeout(ctx, providerTimeout(p))
	defer cancel()
	conv.stream.nextRound()
	resp, err := a.chatWithStream(chatCtx, client, aix.ChatRequest{Model: p.Model, Messages: plainSSHChatMessages(conv.messages)}, conv.stream)
	if err != nil {
		if ctx.Err() != nil {
			return cancelledSSHResult(conv.key, model.AISshModeSuggest, p, nil, nil), nil
		}
		return model.AISshResult{}, fmt.Errorf("AI 请求失败: %w", err)
	}
	// 记入历史, 支持后续追问(如"改用 systemctl 方式")。
	conv.messages = append(conv.messages, aix.ChatMessage{Role: "assistant", Content: resp.Content})
	conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)
	a.persistSSHConv(conv.persistScope, conv.key, conv)

	cmds := make([]model.AISshCommand, 0, 2)
	for _, c := range aix.ExtractShellCommands(resp.Content) {
		appendSuggestCommand(&cmds, c)
	}
	usage := resp.Usage
	runID := ""
	if conv.stream != nil {
		runID = conv.stream.runID
	}
	return model.AISshResult{
		SessionKey:   conv.key,
		RunID:        runID,
		Mode:         model.AISshModeSuggest,
		Content:      resp.Content,
		Commands:     cmds,
		ProviderName: p.Name,
		Model:        resp.Model,
		Usage:        &usage,
	}, nil
}

// runSSHAgent 工具调用主循环(建议模式带连接 / 标准模式通用):
// 先处理同一轮剩余的 tool_calls, 再调用模型; 模型返回 tool_calls 时追加 assistant 消息并处理;
// 直到模型返回最终文本、遇到需要用户确认的危险命令(仅标准模式)、用户取消或达到最大轮次。
// steps/commands 非空表示从 AISshConfirm 恢复继续。
func (a *App) runSSHAgent(
	ctx context.Context,
	conv *sshAIConversation,
	client aix.ChatClient,
	p model.AIProvider,
	connID, mode string,
	maxSteps int,
	skills []aix.Skill,
	steps []model.AISshStep,
	commands []model.AISshCommand,
	usage *model.AIUsage,
	rest []aix.ToolCall,
) (model.AISshResult, error) {
	maxSteps = aiSSHMaxStepsFor(maxSteps)
	if steps == nil {
		steps = make([]model.AISshStep, 0, 4)
	}
	if mode == model.AISshModeSuggest && commands == nil {
		commands = make([]model.AISshCommand, 0, 2)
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
		runID := ""
		if conv.stream != nil {
			runID = conv.stream.runID
		}
		r := model.AISshResult{
			SessionKey:   conv.key,
			RunID:        runID,
			Mode:         mode,
			Steps:        steps,
			ProviderName: p.Name,
			Model:        p.Model,
			Usage:        u,
		}
		if mode == model.AISshModeSuggest && len(commands) > 0 {
			r.Commands = commands
		}
		return r
	}

	toolCalls := rest
	for round := 0; round < maxSteps; round++ {
		if ctx.Err() != nil {
			closeDanglingSSHToolCalls(conv, "对话已停止，该工具调用未执行。")
			return cancelledSSHResult(conv.key, mode, p, steps, usage), nil
		}
		// 1) 处理尚未执行的工具调用(同轮 assistant 消息中剩余的项)。
		if len(toolCalls) > 0 {
			if mode == model.AISshModeSuggest {
				// 建议模式: 只读自动执行, 写操作/危险命令转为脚本卡片, deny 拒绝。
				a.processSSHSuggestCalls(ctx, conv, connID, skills, toolCalls, &steps, &commands)
			} else {
				// 标准/全权限模式统一走权限决策矩阵。
				if pause := a.processSSHExecCalls(ctx, conv, connID, p, mode, skills, toolCalls, &steps); pause != nil {
					conv.stream.pending(pause)
					r := build()
					r.Pending = pause
					return r, nil
				}
			}
			toolCalls = nil
			a.persistSSHConv(conv.persistScope, conv.key, conv)
			if ctx.Err() != nil {
				closeDanglingSSHToolCalls(conv, "对话已停止，该工具调用未执行。")
				return cancelledSSHResult(conv.key, mode, p, steps, usage), nil
			}
		}

		// 2) 调用模型(内置 ssh_exec/skill_load + 当前已启用插件的 AI 工具)。
		chatCtx, cancel := context.WithTimeout(ctx, providerTimeout(p))
		conv.stream.nextRound()
		resp, err := a.chatWithStream(chatCtx, client, aix.ChatRequest{
			Model:    p.Model,
			Messages: conv.messages,
			Tools:    a.sshTools(),
		}, conv.stream)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				closeDanglingSSHToolCalls(conv, "对话已停止，该工具调用未执行。")
				return cancelledSSHResult(conv.key, mode, p, steps, usage), nil
			}
			if mode == model.AISshModeSuggest {
				return model.AISshResult{}, fmt.Errorf("AI 请求失败（建议模式要求模型支持工具调用/Function Calling，可更换模型）: %w", err)
			}
			if mode == model.AISshModeFull {
				return model.AISshResult{}, fmt.Errorf("AI 请求失败（全权限模式要求模型支持工具调用/Function Calling，可更换模型或改用建议模式）: %w", err)
			}
			return model.AISshResult{}, fmt.Errorf("AI 请求失败（标准模式要求模型支持工具调用/Function Calling，可更换模型或改用建议模式）: %w", err)
		}
		usage.PromptTokens += resp.Usage.PromptTokens
		usage.CompletionTokens += resp.Usage.CompletionTokens
		usage.TotalTokens += resp.Usage.TotalTokens

		if len(resp.ToolCalls) == 0 {
			// 最终回复: 记入历史并返回。
			content := resp.Content
			if mode == model.AISshModeSuggest {
				// 兼容模型不走工具调用、直接在回复中给出脚本: 提取 shell 代码块补充为命令卡片(按文本去重)。
				for _, c := range aix.ExtractShellCommands(content) {
					appendSuggestCommand(&commands, c)
				}
			}
			conv.messages = append(conv.messages, aix.ChatMessage{Role: "assistant", Content: content})
			conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)
			a.persistSSHConv(conv.persistScope, conv.key, conv)
			r := build()
			r.Content = content
			return r, nil
		}
		// 模型请求执行工具: 记录带 tool_calls 的 assistant 消息, 下一步逐个处理。
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role:      "assistant",
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})
		a.persistSSHConv(conv.persistScope, conv.key, conv)
		toolCalls = resp.ToolCalls
	}

	// 达到最大轮次: 补齐悬空 tool_calls 配对并给出说明, 避免死循环。
	closeDanglingSSHToolCalls(conv, "已达到最大执行轮次，该工具调用未执行。")
	note := fmt.Sprintf("已达到最大执行轮次（%d 轮），已停止继续操作。可以在 设置 → AI 助手 中调整最大轮次，或补充说明后继续对话。", maxSteps)
	conv.messages = append(conv.messages, aix.ChatMessage{Role: "assistant", Content: note})
	conv.messages = trimSSHMessages(conv.messages, aiSSHMaxMessages)
	r := build()
	r.Content = note
	return r, nil
}

// closeDanglingSSHToolCalls 为最近一条 assistant(tool_calls) 中尚未配对的调用补齐 tool 消息,
// 避免中止(尤其批量工具调用中途停止)或达到轮次上限后历史悬空导致下一轮请求被模型接口拒绝。
func closeDanglingSSHToolCalls(conv *sshAIConversation, reason string) {
	idx := -1
	for i := len(conv.messages) - 1; i >= 0; i-- {
		t := conv.messages[i]
		if t.Role == "assistant" && len(t.ToolCalls) > 0 {
			idx = i
			break
		}
		if t.Role == "user" {
			break
		}
	}
	if idx < 0 {
		return
	}
	answered := make(map[string]struct{}, len(conv.messages)-idx)
	for _, t := range conv.messages[idx+1:] {
		if t.Role == "tool" {
			answered[t.ToolCallID] = struct{}{}
		}
	}
	for _, tc := range conv.messages[idx].ToolCalls {
		if _, ok := answered[tc.ID]; ok {
			continue
		}
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role: "tool", ToolCallID: tc.ID, Content: reason,
		})
	}
}

// processSSHSuggestCalls 建议模式处理同一轮工具调用:
//   - 只读查询命令: 自动执行并回传输出, 让模型继续分析;
//   - 写操作/危险命令: 不执行, 转为命令卡片(Commands)由用户决定是否执行, 并写回模型告知未执行;
//   - deny 规则命令: 直接拒绝并写回模型, 记录 denied 步骤。
func (a *App) processSSHSuggestCalls(
	ctx context.Context,
	conv *sshAIConversation,
	connID string,
	skills []aix.Skill,
	calls []aix.ToolCall,
	steps *[]model.AISshStep,
	commands *[]model.AISshCommand,
) {
	for _, tc := range calls {
		if ctx.Err() != nil {
			return
		}
		// skill_load: 加载技能步骤(本地读取, 不访问服务器), 任何模式下都自动允许。
		if tc.Function.Name == aix.SkillToolName {
			a.processSSHSkillCall(conv, skills, tc, steps)
			continue
		}
		// 能力包工具: 建议模式只自动执行 read 能力, write/destructive 不执行并写回原因。
		if isCapabilityToolName(tc.Function.Name) {
			a.handleCapabilityToolCall(ctx, conv, tc, steps, model.AISshModeSuggest)
			continue
		}
		// 插件 AI 工具: 建议模式只自动执行 read 工具, write/destructive 不执行并写回原因。
		if b, ok := a.findPluginAgentTool(tc.Function.Name); ok {
			a.processSSHPluginToolSuggest(ctx, conv, b, tc, steps)
			continue
		}
		if tc.Function.Name != aix.SSHExecToolName {
			// 未知工具(例如插件已禁用/卸载或模型拼错名称): 写回提示, 不中断流程。
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "工具 " + tc.Function.Name + " 当前不可用（未注册，或对应插件已禁用/卸载），未执行。请只使用当前提供的工具。",
			})
			*steps = append(*steps, model.AISshStep{
				Risk: model.AISshRiskNormal, Status: model.AISshStepBlocked, Error: "未知或不可用的工具: " + tc.Function.Name,
			})
			continue
		}
		command, timeout, err := parseSSHExecArgs(tc)
		if err != nil {
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "工具参数解析失败: " + err.Error() + "。请按工具 schema 提供 command 参数后重试。",
			})
			*steps = append(*steps, model.AISshStep{
				Risk: model.AISshRiskNormal, Status: model.AISshStepBlocked, Error: err.Error(),
			})
			continue
		}
		decision := aix.DecideSSHCommand(model.AISshModeSuggest, command)
		if decision.Action == aix.SSHDecisionDeny {
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "命令被安全策略强制拒绝，未执行。原因: " + decision.Reason + "。请不要重复尝试，改用安全的方式完成目标，或向用户说明无法执行。",
			})
			conv.appendStep(steps, model.AISshStep{
				Command: command, Risk: model.AISshRiskDeny, Status: model.AISshStepDenied, Error: decision.Reason,
			})
			continue
		}
		if decision.Action == aix.SSHDecisionAuto && decision.ReadOnly {
			// 只读查询: 自动执行, 输出回传模型继续推理。
			step, content := a.executeSSHStepLive(ctx, conv, connID, command, timeout, true, decision.Risk)
			*steps = append(*steps, step)
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID, Content: content,
			})
			continue
		}
		// 写操作(含 destructive): 不自动执行, 生成命令卡片交由用户判断是否执行。
		appendSuggestCommand(commands, command)
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role: "tool", ToolCallID: tc.ID,
			Content: "该命令属于写操作或危险操作，建议模式下不会自动执行，已生成脚本卡片交由用户决定是否执行。请不要声称已执行，也不要重复调用同一命令；基于已获取的只读信息继续分析，或把该操作作为最终建议说明给用户。",
		})
	}
}

// processSSHExecCalls 顺序处理同一轮工具调用(标准/全权限模式):
// 按 DecideSSHCommand 的决策矩阵执行: 只读自动(全权限更多), 写/危险确认, deny 按模式拒绝或确认。
func (a *App) processSSHExecCalls(
	ctx context.Context,
	conv *sshAIConversation,
	connID string,
	p model.AIProvider,
	mode string,
	skills []aix.Skill,
	calls []aix.ToolCall,
	steps *[]model.AISshStep,
) *model.AISshPending {
	for i, tc := range calls {
		if ctx.Err() != nil {
			return nil
		}
		// skill_load: 加载技能步骤(本地读取, 不访问服务器), 不改变 pending 队列里的位置语义。
		if tc.Function.Name == aix.SkillToolName {
			a.processSSHSkillCall(conv, skills, tc, steps)
			continue
		}
		// 能力包工具: read 自动执行; 标准模式 write/destructive 确认; 全权限全部自动执行。
		if isCapabilityToolName(tc.Function.Name) {
			if pause := a.handleCapabilityToolCall(ctx, conv, tc, steps, mode); pause != nil {
				pauseRisk := pause.Risk
				if pauseRisk == "" {
					pauseRisk = model.PluginToolRiskWrite
				}
				conv.pending = &sshAIPending{
					connID:     connID,
					providerID: p.ID,
					model:      p.Model,
					toolCalls:  append([]aix.ToolCall(nil), calls[i:]...),
					command:    pause.Command,
					reason:     pause.Reason,
					kind:       model.AISshStepKindCapability,
					mode:       mode,
					risk:       pauseRisk,
				}
				pause.Mode = mode
				return pause
			}
			continue
		}
		// 插件 AI 工具: read 自动执行; 标准模式 write/destructive 确认; 全权限全部自动执行。
		if b, ok := a.findPluginAgentTool(tc.Function.Name); ok {
			needConfirm := mode == model.AISshModeStandard && b.Tool.Risk != model.PluginToolRiskRead
			if needConfirm {
				summary := pluginToolSummary(b, tc.Function.Arguments)
				reason := fmt.Sprintf("插件工具「%s」会改变状态（%s），执行前需用户确认", pluginToolTitle(b.Tool), b.Tool.Risk)
				if b.Tool.Risk == model.PluginToolRiskDestructive {
					reason = fmt.Sprintf("插件工具「%s」由插件声明为危险操作（destructive），执行前需用户确认", pluginToolTitle(b.Tool))
				}
				conv.pending = &sshAIPending{
					connID:     connID,
					providerID: p.ID,
					model:      p.Model,
					toolCalls:  append([]aix.ToolCall(nil), calls[i:]...),
					command:    summary,
					reason:     reason,
					kind:       model.AISshStepKindPlugin,
					mode:       mode,
					risk:       b.Tool.Risk,
				}
				return &model.AISshPending{
					Kind: model.AISshStepKindPlugin, Command: summary, Reason: reason,
					Risk: b.Tool.Risk, Mode: mode,
				}
			}
			step, content := a.execPluginAgentTool(ctx, b, tc.Function.Arguments)
			*steps = append(*steps, step)
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID, Content: content,
			})
			continue
		}
		if tc.Function.Name != aix.SSHExecToolName {
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "工具 " + tc.Function.Name + " 当前不可用（未注册，或对应插件已禁用/卸载），未执行。请只使用当前提供的工具。",
			})
			*steps = append(*steps, model.AISshStep{
				Risk: model.AISshRiskNormal, Status: model.AISshStepBlocked, Error: "未知或不可用的工具: " + tc.Function.Name,
			})
			continue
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
		decision := aix.DecideSSHCommand(mode, command)
		switch decision.Action {
		case aix.SSHDecisionDeny:
			// 强制拒绝: 不可覆盖, 直接写回拒绝结果让模型换方案。
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID,
				Content: "命令被安全策略强制拒绝，未执行。原因: " + decision.Reason + "。请不要重复尝试，改用安全的方式完成目标，或向用户说明无法执行。",
			})
			*steps = append(*steps, model.AISshStep{
				Command: command, Risk: model.AISshRiskDeny, Status: model.AISshStepDenied, Error: decision.Reason,
			})
		case aix.SSHDecisionConfirm:
			// 写/敏感/危险命令(或全权限下的硬性禁止命令): 暂停等待用户确认; 同轮剩余调用一并保存。
			conv.pending = &sshAIPending{
				connID:     connID,
				providerID: p.ID,
				model:      p.Model,
				toolCalls:  append([]aix.ToolCall(nil), calls[i:]...),
				command:    command,
				reason:     decision.Reason,
				mode:       mode,
				risk:       decision.Risk,
			}
			return &model.AISshPending{Command: command, Reason: decision.Reason, Risk: decision.Risk, Mode: mode}
		default:
			step, content := a.executeSSHStepLive(ctx, conv, connID, command, timeout, decision.ReadOnly, decision.Risk)
			*steps = append(*steps, step)
			conv.messages = append(conv.messages, aix.ChatMessage{
				Role: "tool", ToolCallID: tc.ID, Content: content,
			})
		}
	}
	return nil
}

// skillLoadArgs skill_load 工具的参数结构。
type skillLoadArgs struct {
	ID string `json:"id"`
}

// skillIDsText 列出可用技能 ID(用于错误提示, 方便模型修正参数)。
func skillIDsText(skills []aix.Skill) string {
	if len(skills) == 0 {
		return "无"
	}
	ids := make([]string, 0, len(skills))
	for _, s := range skills {
		ids = append(ids, s.ID)
	}
	return strings.Join(ids, ", ")
}

// processSSHSkillCall 处理模型发起的 skill_load 工具调用: 本地读取技能完整步骤并作为工具结果写回模型,
// 由模型按步骤继续执行(不访问服务器, 建议/标准模式都自动允许); 同时记录一条 skill 类型的步骤用于界面展示。
func (a *App) processSSHSkillCall(conv *sshAIConversation, skills []aix.Skill, tc aix.ToolCall, steps *[]model.AISshStep) {
	raw := strings.TrimSpace(tc.Function.Arguments)
	id := ""
	parseErr := ""
	if raw != "" {
		var args skillLoadArgs
		if err := json.Unmarshal([]byte(raw), &args); err == nil {
			id = strings.TrimSpace(args.ID)
		} else {
			// 兼容部分模型直接传 JSON 字符串(如 "disk-space")。
			var s string
			if err2 := json.Unmarshal([]byte(raw), &s); err2 == nil {
				id = strings.TrimSpace(s)
			} else {
				parseErr = "参数不是合法 JSON，请使用 {\"id\":\"技能ID\"}"
			}
		}
	}
	if parseErr == "" && id == "" {
		parseErr = "缺少 id 参数"
	}
	if parseErr != "" {
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role: "tool", ToolCallID: tc.ID,
			Content: "skill_load " + parseErr + "。可用技能 ID: " + skillIDsText(skills) + "。请修正后重试。",
		})
		*steps = append(*steps, model.AISshStep{
			Kind: model.AISshStepKindSkill, SkillID: id, Command: id,
			Status: model.AISshStepBlocked, Error: parseErr,
		})
		return
	}
	sk, ok := aix.SkillByID(skills, id)
	if !ok {
		conv.messages = append(conv.messages, aix.ChatMessage{
			Role: "tool", ToolCallID: tc.ID,
			Content: "未找到技能 \"" + id + "\"。可用技能 ID: " + skillIDsText(skills) + "。请从可用技能中选择，或直接按通用运维方法处理。",
		})
		*steps = append(*steps, model.AISshStep{
			Kind: model.AISshStepKindSkill, SkillID: id, Command: id,
			Status: model.AISshStepBlocked, Error: "未找到技能",
		})
		return
	}
	conv.messages = append(conv.messages, aix.ChatMessage{
		Role: "tool", ToolCallID: tc.ID,
		Content: "已加载技能「" + sk.Name + "」（" + sk.ID + "）的完整步骤：\n" + sk.Instructions +
			"\n\n请按上述步骤继续完成用户请求，遵守当前模式的规则与安全策略；不要声称执行了未实际执行的命令。",
	})
	*steps = append(*steps, model.AISshStep{
		Kind:    model.AISshStepKindSkill,
		SkillID: sk.ID,
		Command: sk.Name,
		Status:  model.AISshStepDone,
	})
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
