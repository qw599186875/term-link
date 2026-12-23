package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"termlink/backend/aix"
	"termlink/backend/model"
)

// ---- SSH AI 对话任务持久化 API ----
// 所有方法都以 SSH 会话配置 ID(sessionId)作为隔离域; 后端不提供跨域查询。

func normalizeSSHScope(sessionID string) (string, error) {
	scope := strings.TrimSpace(sessionID)
	if scope == "" {
		return "", errors.New("缺少会话标识（sessionId），无法访问对话记录")
	}
	return scope, nil
}

func newAISshTaskID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("task-%s-%s", strings.ToLower(strings.TrimLeft(fmt.Sprintf("%d", time.Now().UnixNano()), "0")), hex.EncodeToString(b[:]))
}

func normalizeAISshMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case model.AISshModeStandard:
		return model.AISshModeStandard
	case model.AISshModeFull:
		return model.AISshModeFull
	default:
		return model.AISshModeSuggest
	}
}

// sshTaskFromKey 从 sessionKey(格式 <connId>#<taskId>) 取任务 ID。
func sshTaskFromKey(key string) string {
	if i := strings.LastIndex(key, "#"); i >= 0 && i+1 < len(key) {
		return strings.TrimSpace(key[i+1:])
	}
	return ""
}

// AISshTaskList 列出当前会话的任务摘要与激活任务。
func (a *App) AISshTaskList(sessionID string) (model.AISshTaskListResult, error) {
	scope, err := normalizeSSHScope(sessionID)
	if err != nil {
		return model.AISshTaskListResult{Tasks: []model.AISshTaskSummary{}}, nil
	}
	if a.store == nil {
		return model.AISshTaskListResult{Tasks: []model.AISshTaskSummary{}}, nil
	}
	return a.store.AISshListTasks(scope)
}

// AISshTaskLoad 加载指定任务的展示数据(不返回服务端模型上下文)。
func (a *App) AISshTaskLoad(sessionID, taskID string) (model.AISshTask, error) {
	scope, err := normalizeSSHScope(sessionID)
	if err != nil {
		return model.AISshTask{}, err
	}
	if a.store == nil {
		return model.AISshTask{}, errors.New("存储未初始化")
	}
	rec, ok, err := a.store.AISshLoadTask(scope, strings.TrimSpace(taskID))
	if err != nil {
		return model.AISshTask{}, err
	}
	if !ok {
		return model.AISshTask{}, errors.New("任务不存在")
	}
	return rec.Task, nil
}

// AISshTaskCreate 在当前会话域新建一个任务。
func (a *App) AISshTaskCreate(sessionID string, req model.AISshTaskCreateRequest) (model.AISshTask, error) {
	scope, err := normalizeSSHScope(sessionID)
	if err != nil {
		return model.AISshTask{}, err
	}
	if a.store == nil {
		return model.AISshTask{}, errors.New("存储未初始化")
	}
	now := time.Now().UnixMilli()
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "新任务"
	}
	task := model.AISshTask{
		ID:             newAISshTaskID(),
		Title:          title,
		CreatedAt:      now,
		UpdatedAt:      now,
		Messages:       []model.AISshTaskMessage{},
		Mode:           normalizeAISshMode(req.Mode),
		ProviderID:     strings.TrimSpace(req.ProviderID),
		Model:          strings.TrimSpace(req.Model),
		IncludeContext: req.IncludeContext,
	}
	if err := a.store.AISshSaveTask(scope, task); err != nil {
		return model.AISshTask{}, err
	}
	return task, nil
}

// AISshTaskSave 保存任务展示数据(消息、步骤、标题、模式等)。模型上下文不受影响。
func (a *App) AISshTaskSave(sessionID string, task model.AISshTask) (model.AISshTask, error) {
	scope, err := normalizeSSHScope(sessionID)
	if err != nil {
		return model.AISshTask{}, err
	}
	if a.store == nil {
		return model.AISshTask{}, errors.New("存储未初始化")
	}
	task.ID = strings.TrimSpace(task.ID)
	if task.ID == "" {
		return model.AISshTask{}, errors.New("缺少任务标识")
	}
	// 用服务端已有记录兜底创建时间, 避免前端漏传导致排序错乱。
	if old, ok, _ := a.store.AISshLoadTask(scope, task.ID); ok && old.Task.CreatedAt > 0 {
		if task.CreatedAt <= 0 {
			task.CreatedAt = old.Task.CreatedAt
		}
	}
	if task.UpdatedAt <= 0 {
		task.UpdatedAt = time.Now().UnixMilli()
	}
	if err := a.store.AISshSaveTask(scope, task); err != nil {
		return model.AISshTask{}, err
	}
	return task, nil
}

// AISshTaskRename 重命名任务。
func (a *App) AISshTaskRename(sessionID, taskID, title string) (model.AISshTask, error) {
	task, err := a.AISshTaskLoad(sessionID, taskID)
	if err != nil {
		return model.AISshTask{}, err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return model.AISshTask{}, errors.New("任务名称不能为空")
	}
	if len([]rune(title)) > 100 {
		title = string([]rune(title)[:100])
	}
	task.Title = title
	task.UpdatedAt = time.Now().UnixMilli()
	return a.AISshTaskSave(sessionID, task)
}

// AISshTaskDelete 删除任务并清理其运行时上下文。
func (a *App) AISshTaskDelete(sessionID, taskID string) error {
	scope, err := normalizeSSHScope(sessionID)
	if err != nil {
		return err
	}
	taskID = strings.TrimSpace(taskID)
	if a.store == nil {
		return errors.New("存储未初始化")
	}
	if err := a.store.AISshDeleteTask(scope, taskID); err != nil {
		return err
	}
	// 释放运行时上下文(按 taskId 后缀匹配, 不影响其他任务)。
	a.aiSshMu.Lock()
	for key, conv := range a.aiSshSessions {
		if sshTaskFromKey(key) == taskID {
			conv.stopRun()
			delete(a.aiSshSessions, key)
		}
	}
	a.aiSshMu.Unlock()
	return nil
}

// AISshTaskSetActive 记录当前会话激活任务。
func (a *App) AISshTaskSetActive(sessionID, taskID string) error {
	scope, err := normalizeSSHScope(sessionID)
	if err != nil {
		return err
	}
	if a.store == nil {
		return errors.New("存储未初始化")
	}
	return a.store.AISshSetActive(scope, strings.TrimSpace(taskID))
}

// AISshTaskImport 导入旧版 localStorage 任务(已存在任务跳过, 可重复调用)。
func (a *App) AISshTaskImport(req model.AISshTaskImportRequest) (int, error) {
	scope, err := normalizeSSHScope(req.SessionID)
	if err != nil {
		return 0, err
	}
	if a.store == nil {
		return 0, errors.New("存储未初始化")
	}
	if len(req.Tasks) > 200 {
		req.Tasks = req.Tasks[:200]
	}
	return a.store.AISshImportTasks(scope, req.Tasks)
}

// AISshTaskResetConversation 清空指定任务的模型上下文(保留展示数据, 前端清空消息时调用)。
func (a *App) AISshTaskResetConversation(sessionID, taskID string) error {
	scope, err := normalizeSSHScope(sessionID)
	if err != nil {
		return err
	}
	taskID = strings.TrimSpace(taskID)
	if a.store == nil {
		return errors.New("存储未初始化")
	}
	if err := a.store.AISshSaveConversation(scope, taskID, nil); err != nil {
		return err
	}
	a.aiSshMu.Lock()
	for key, conv := range a.aiSshSessions {
		if sshTaskFromKey(key) == taskID {
			conv.stopRun()
			conv.mu.Lock()
			conv.messages = nil
			conv.mode = ""
			conv.pending = nil
			conv.mu.Unlock()
		}
	}
	a.aiSshMu.Unlock()
	return nil
}

// loadSSHConvFromStore 首次访问某任务时从磁盘恢复模型上下文(仅恢复对话, 不恢复待确认命令)。
func (a *App) loadSSHConvFromStore(scope, taskID string, conv *sshAIConversation) {
	if a.store == nil || scope == "" || taskID == "" || conv == nil || len(conv.messages) > 0 {
		return
	}
	rec, ok, err := a.store.AISshLoadTask(scope, taskID)
	if err != nil || !ok || len(rec.Conversation) == 0 {
		return
	}
	conv.messages = append([]aix.ChatMessage(nil), rec.Conversation...)
	// 上次运行中断可能留下未配对的 tool_calls; 补齐占位结果, 避免下一轮请求被接口拒绝。
	before := len(conv.messages)
	closeDanglingSSHToolCalls(conv, "程序重启或上次运行中断，该工具调用未执行。")
	if len(conv.messages) != before {
		_ = a.store.AISshSaveConversation(scope, taskID, conv.messages)
	}
}

// persistSSHConv 保存当前任务的模型上下文(任务 ID 非法或缺少会话隔离键时跳过)。
func (a *App) persistSSHConv(scope, key string, conv *sshAIConversation) {
	if a.store == nil || scope == "" || conv == nil {
		return
	}
	taskID := sshTaskFromKey(key)
	if taskID == "" {
		return
	}
	if err := a.store.AISshSaveConversation(scope, taskID, conv.messages); err != nil {
		// 持久化失败不影响当前对话, 由前端保存展示数据并提供重试。
		slog.Warn("ai ssh persist conversation failed", "taskId", taskID, "err", err)
	}
}
