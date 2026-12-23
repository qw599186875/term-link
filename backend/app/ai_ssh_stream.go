package app

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"termlink/backend/aix"
	"termlink/backend/events"
	"termlink/backend/model"
)

// sshStreamCtx 一次 SSE/请求-返回运行中的流式事件上下文。
// 事件通过全局 app 事件通道推送, 前端用 sessionKey + runId 过滤, 避免不同会话互相串扰。
type sshStreamCtx struct {
	app    *App
	key    string
	taskID string
	runID  string
	seq    atomic.Int64
	round  atomic.Int64
}

// newSSHStream 创建流式上下文; runID 为空时生成一个(仅用于日志/过滤)。
func (a *App) newSSHStream(key, runID string) *sshStreamCtx {
	taskID := ""
	if i := strings.LastIndex(key, "#"); i >= 0 && i+1 < len(key) {
		taskID = key[i+1:]
	}
	return &sshStreamCtx{app: a, key: key, taskID: taskID, runID: runID}
}

// nextRound 开始新一轮模型调用, 广播 round_start。
func (s *sshStreamCtx) nextRound() int {
	if s == nil {
		return 0
	}
	round := int(s.round.Add(1))
	s.emit(model.AISshStreamRoundStart, "", "", nil, nil, round)
	return round
}

// delta 推送文本增量。
func (s *sshStreamCtx) delta(channel, text string) {
	if s == nil || text == "" {
		return
	}
	round := int(s.round.Load())
	s.emit(model.AISshStreamTextDelta, channel, text, nil, nil, round)
}

// step 推送步骤新增/原位更新。
func (s *sshStreamCtx) step(st *model.AISshStep) {
	if s == nil || st == nil {
		return
	}
	s.emit(model.AISshStreamStepUpsert, "", "", st, nil, int(s.round.Load()))
}

// pending 推送进入确认节点。
func (s *sshStreamCtx) pending(p *model.AISshPending) {
	if s == nil || p == nil {
		return
	}
	s.emit(model.AISshStreamPending, "", "", nil, p, int(s.round.Load()))
}

func (s *sshStreamCtx) emit(kind, channel, delta string, st *model.AISshStep, p *model.AISshPending, round int) {
	if s == nil || s.app == nil {
		return
	}
	payload := model.AISshStreamPayload{
		SessionKey: s.key,
		TaskID:     s.taskID,
		RunID:      s.runID,
		Seq:        s.seq.Add(1),
		Round:      round,
		Kind:       kind,
		Channel:    channel,
		Delta:      delta,
		Step:       st,
		Pending:    p,
	}
	if s.app.emit != nil {
		s.app.emit(events.AISshStream, payload)
	}
}

// emitStep 通过会话绑定的流式上下文发送步骤事件(无上下文时为空操作)。
func (conv *sshAIConversation) emitStep(st model.AISshStep) {
	if conv == nil || conv.stream == nil {
		return
	}
	conv.stream.step(&st)
}

// appendStep 追加步骤并发送流式更新(自动补齐步骤 ID)。
func (conv *sshAIConversation) appendStep(steps *[]model.AISshStep, st model.AISshStep) {
	if st.ID == "" {
		st.ID = conv.nextStepID()
	}
	*steps = append(*steps, st)
	conv.emitStep(st)
}

// executeSSHStepLive 执行命令并实时推送 running -> done/failed 两个步骤事件。
func (a *App) executeSSHStepLive(ctx context.Context, conv *sshAIConversation, connID, command string, timeout time.Duration, readOnly bool, risk string) (model.AISshStep, string) {
	id := conv.nextStepID()
	running := model.AISshStep{
		ID: id, Command: command, Risk: risk, ReadOnly: readOnly,
		Status: model.AISshStepRunning,
	}
	conv.emitStep(running)
	step, content := a.executeSSHStep(ctx, connID, command, timeout)
	step.ID = id
	step.Risk = risk
	step.ReadOnly = readOnly
	conv.emitStep(step)
	return step, content
}

// nextStepID 生成会话内递增的步骤 ID。
func (conv *sshAIConversation) nextStepID() string {
	if conv == nil {
		return ""
	}
	conv.stepSeq++
	return "step-" + itoaInt(conv.stepSeq)
}

// itoaInt 极简非负整数转十进制, 避免为生成步骤 ID 引入额外依赖。
func itoaInt(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// chatWithStream 优先使用流式客户端; 未实现流式接口的测试桩/后端自动退回普通 Chat。
func (a *App) chatWithStream(ctx context.Context, client aix.ChatClient, req aix.ChatRequest, st *sshStreamCtx) (*aix.ChatResponse, error) {
	streaming, ok := client.(aix.StreamingChatClient)
	if !ok {
		return client.Chat(ctx, req)
	}
	return streaming.ChatStream(ctx, req, func(ev aix.StreamEvent) {
		switch ev.Kind {
		case aix.StreamKindContent:
			st.delta("answer", ev.Delta)
		case aix.StreamKindReasoning:
			st.delta("reasoning", ev.Delta)
		case "progress":
			st.delta("progress", ev.Delta)
		}
	})
}
