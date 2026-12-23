package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"termlink/backend/aix"
	"termlink/backend/model"
)

// ---- SSH AI 对话落盘 ----
// 每个 SSH 会话配置一个隔离域(目录名取 sessionId 哈希, 避免路径穿越):
//   <dataDir>/ai/ssh/<scopeHash>/index.json          任务摘要与激活任务
//   <dataDir>/ai/ssh/<scopeHash>/tasks/<taskId>.json 单个任务(展示消息 + 服务端模型上下文)
// 展示消息由前端通过 AISshSaveTask 更新, 模型上下文由后端通过 AISshSaveConversation 更新,
// 两者读写都在 aiSSHMu 下读改写, 不会互相覆盖。

const (
	aiSSHSchemaVersion = 1
	aiSSHMaxTaskBytes  = 8 << 20
)

var aiSSHTaskIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// AISshTaskRecord 单个任务文件内容。Conversation 仅保存在服务端, 用于重启后续聊。
type AISshTaskRecord struct {
	Schema       int               `json:"schema"`
	Task         model.AISshTask   `json:"task"`
	Conversation []aix.ChatMessage `json:"conversation,omitempty"`
}

// aiSSHIndex 单会话域的任务索引。
type aiSSHIndex struct {
	Schema   int                      `json:"schema"`
	ActiveID string                   `json:"activeId,omitempty"`
	Tasks    []model.AISshTaskSummary `json:"tasks"`
}

// AISshScopeHash 把会话隔离键转为安全目录名。
func AISshScopeHash(scope string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(scope)))
	return "s-" + hex.EncodeToString(sum[:16])
}

func (s *Store) aiSSHScopeDir(scope string) string {
	return filepath.Join(s.dataDir, "ai", "ssh", AISshScopeHash(scope))
}

func (s *Store) aiSSHTaskPath(scope, taskID string) string {
	return filepath.Join(s.aiSSHScopeDir(scope), "tasks", taskID+".json")
}

// validateAISshScope 隔离键必填, 防止所有未传会话的数据混入同一域。
func validateAISshScope(scope string) error {
	if strings.TrimSpace(scope) == "" {
		return errors.New("缺少会话标识，无法读写对话记录")
	}
	if len(scope) > 256 {
		return errors.New("会话标识过长")
	}
	return nil
}

func validateAISshTaskID(taskID string) error {
	if !aiSSHTaskIDRe.MatchString(strings.TrimSpace(taskID)) {
		return errors.New("任务标识不合法")
	}
	return nil
}

// writePrivateJSON 原子写入(临时文件 + rename), 文件权限仅当前用户可读写。
func writePrivateJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func readAISshJSON(path string, out any) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if len(data) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return false, fmt.Errorf("解析 %s 失败: %w", filepath.Base(path), err)
	}
	return true, nil
}

// readAISshIndexLocked 读取索引; 索引不存在或损坏时从任务文件重建。
func (s *Store) readAISshIndexLocked(scope string) (aiSSHIndex, error) {
	dir := s.aiSSHScopeDir(scope)
	var idx aiSSHIndex
	ok, err := readAISshJSON(filepath.Join(dir, "index.json"), &idx)
	if err == nil && ok {
		idx.Schema = aiSSHSchemaVersion
		return idx, nil
	}
	// 重建: 扫描 tasks 目录, 按更新时间倒序。
	idx = aiSSHIndex{Schema: aiSSHSchemaVersion}
	entries, readErr := os.ReadDir(filepath.Join(dir, "tasks"))
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return idx, nil
		}
		if err != nil {
			return idx, err
		}
		return idx, readErr
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		rec := AISshTaskRecord{}
		ok, err := readAISshJSON(filepath.Join(dir, "tasks", e.Name()), &rec)
		if err != nil || !ok || rec.Task.ID == "" {
			continue
		}
		idx.Tasks = append(idx.Tasks, summarizeAISshTask(rec.Task))
	}
	sortAISshSummaries(idx.Tasks)
	return idx, nil
}

func summarizeAISshTask(t model.AISshTask) model.AISshTaskSummary {
	return model.AISshTaskSummary{
		ID:           t.ID,
		Title:        t.Title,
		CreatedAt:    t.CreatedAt,
		UpdatedAt:    t.UpdatedAt,
		Mode:         t.Mode,
		MessageCount: len(t.Messages),
	}
}

func sortAISshSummaries(list []model.AISshTaskSummary) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].UpdatedAt > list[j-1].UpdatedAt; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func (s *Store) saveAISshIndexLocked(scope string, idx aiSSHIndex) error {
	idx.Schema = aiSSHSchemaVersion
	return writePrivateJSON(filepath.Join(s.aiSSHScopeDir(scope), "index.json"), idx)
}

func upsertAISshSummary(idx *aiSSHIndex, t model.AISshTask) {
	sm := summarizeAISshTask(t)
	for i := range idx.Tasks {
		if idx.Tasks[i].ID == t.ID {
			idx.Tasks[i] = sm
			sortAISshSummaries(idx.Tasks)
			return
		}
	}
	idx.Tasks = append(idx.Tasks, sm)
	sortAISshSummaries(idx.Tasks)
}

// AISshListTasks 列出某会话域的任务摘要与激活任务(不读取其他域)。
func (s *Store) AISshListTasks(scope string) (model.AISshTaskListResult, error) {
	if err := validateAISshScope(scope); err != nil {
		return model.AISshTaskListResult{}, err
	}
	s.aiSSHMu.Lock()
	defer s.aiSSHMu.Unlock()
	out := model.AISshTaskListResult{Tasks: []model.AISshTaskSummary{}}
	idx, err := s.readAISshIndexLocked(scope)
	if err != nil {
		return out, err
	}
	out.Tasks = idx.Tasks
	if idx.ActiveID != "" {
		for _, t := range idx.Tasks {
			if t.ID == idx.ActiveID {
				out.ActiveID = idx.ActiveID
				break
			}
		}
	}
	if out.Tasks == nil {
		out.Tasks = []model.AISshTaskSummary{}
	}
	return out, nil
}

// AISshLoadTask 读取单个任务; 不存在返回 ok=false。
func (s *Store) AISshLoadTask(scope, taskID string) (AISshTaskRecord, bool, error) {
	if err := validateAISshScope(scope); err != nil {
		return AISshTaskRecord{}, false, err
	}
	if err := validateAISshTaskID(taskID); err != nil {
		return AISshTaskRecord{}, false, err
	}
	s.aiSSHMu.Lock()
	defer s.aiSSHMu.Unlock()
	var rec AISshTaskRecord
	ok, err := readAISshJSON(s.aiSSHTaskPath(scope, taskID), &rec)
	if err != nil || !ok {
		return rec, false, err
	}
	if rec.Task.ID != taskID {
		return AISshTaskRecord{}, false, errors.New("任务归属校验失败")
	}
	rec.Task.Messages = normalizeAISshMessages(rec.Task.Messages)
	return rec, true, nil
}

func normalizeAISshMessages(in []model.AISshTaskMessage) []model.AISshTaskMessage {
	if in == nil {
		return []model.AISshTaskMessage{}
	}
	for i := range in {
		if in[i].Steps == nil {
			in[i].Steps = []model.AISshStep{}
		}
	}
	return in
}

// AISshSaveTask 保存任务展示数据(保留已有模型上下文)。不存在时新建。
func (s *Store) AISshSaveTask(scope string, task model.AISshTask) error {
	if err := validateAISshScope(scope); err != nil {
		return err
	}
	if err := validateAISshTaskID(task.ID); err != nil {
		return err
	}
	s.aiSSHMu.Lock()
	defer s.aiSSHMu.Unlock()
	path := s.aiSSHTaskPath(scope, task.ID)
	var rec AISshTaskRecord
	if ok, err := readAISshJSON(path, &rec); err != nil {
		return err
	} else if ok && rec.Task.ID != task.ID {
		return errors.New("任务归属校验失败")
	}
	// 模型上下文只由后端写入; 前端保存展示数据时不清空它。
	oldConv := rec.Conversation
	now := time.Now().UnixMilli()
	if task.CreatedAt <= 0 {
		task.CreatedAt = now
	}
	if task.UpdatedAt <= 0 {
		task.UpdatedAt = now
	}
	if strings.TrimSpace(task.Title) == "" {
		task.Title = "新任务"
	}
	if task.Mode != model.AISshModeStandard && task.Mode != model.AISshModeFull {
		task.Mode = model.AISshModeSuggest
	}
	if len(task.Messages) > 500 {
		task.Messages = task.Messages[len(task.Messages)-500:]
	}
	task.Messages = normalizeAISshMessages(task.Messages)
	rec = AISshTaskRecord{Schema: aiSSHSchemaVersion, Task: task, Conversation: oldConv}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > aiSSHMaxTaskBytes {
		return errors.New("任务数据过大，无法保存")
	}
	if err := writePrivateJSON(path, rec); err != nil {
		return err
	}
	idx, err := s.readAISshIndexLocked(scope)
	if err != nil {
		return err
	}
	upsertAISshSummary(&idx, task)
	if idx.ActiveID == "" {
		idx.ActiveID = task.ID
	}
	return s.saveAISshIndexLocked(scope, idx)
}

// AISshSaveConversation 保存服务端模型上下文(保留展示数据)。任务文件不存在时创建占位。
func (s *Store) AISshSaveConversation(scope, taskID string, conv []aix.ChatMessage) error {
	if err := validateAISshScope(scope); err != nil {
		return err
	}
	if err := validateAISshTaskID(taskID); err != nil {
		return err
	}
	s.aiSSHMu.Lock()
	defer s.aiSSHMu.Unlock()
	path := s.aiSSHTaskPath(scope, taskID)
	var rec AISshTaskRecord
	if ok, err := readAISshJSON(path, &rec); err != nil {
		return err
	} else if !ok {
		now := time.Now().UnixMilli()
		rec = AISshTaskRecord{
			Schema: aiSSHSchemaVersion,
			Task: model.AISshTask{
				ID: taskID, Title: "新任务", CreatedAt: now, UpdatedAt: now,
				Messages: []model.AISshTaskMessage{}, Mode: model.AISshModeSuggest,
				IncludeContext: true,
			},
		}
	}
	if rec.Task.ID != taskID {
		return errors.New("任务归属校验失败")
	}
	rec.Conversation = conv
	if err := writePrivateJSON(path, rec); err != nil {
		return err
	}
	// 仅有上下文而没有展示任务时(异常场景)也补一条摘要, 便于恢复。
	idx, err := s.readAISshIndexLocked(scope)
	if err != nil {
		return err
	}
	upsertAISshSummary(&idx, rec.Task)
	if idx.ActiveID == "" {
		idx.ActiveID = rec.Task.ID
	}
	return s.saveAISshIndexLocked(scope, idx)
}

// AISshDeleteTask 删除单个任务文件与索引项。
func (s *Store) AISshDeleteTask(scope, taskID string) error {
	if err := validateAISshScope(scope); err != nil {
		return err
	}
	if err := validateAISshTaskID(taskID); err != nil {
		return err
	}
	s.aiSSHMu.Lock()
	defer s.aiSSHMu.Unlock()
	if err := os.Remove(s.aiSSHTaskPath(scope, taskID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	idx, err := s.readAISshIndexLocked(scope)
	if err != nil {
		return err
	}
	out := idx.Tasks[:0]
	for _, t := range idx.Tasks {
		if t.ID != taskID {
			out = append(out, t)
		}
	}
	idx.Tasks = out
	if idx.ActiveID == taskID {
		idx.ActiveID = ""
		if len(idx.Tasks) > 0 {
			idx.ActiveID = idx.Tasks[0].ID
		}
	}
	return s.saveAISshIndexLocked(scope, idx)
}

// AISshSetActive 记录某会话域当前激活任务。
func (s *Store) AISshSetActive(scope, taskID string) error {
	if err := validateAISshScope(scope); err != nil {
		return err
	}
	s.aiSSHMu.Lock()
	defer s.aiSSHMu.Unlock()
	idx, err := s.readAISshIndexLocked(scope)
	if err != nil {
		return err
	}
	if taskID != "" {
		if err := validateAISshTaskID(taskID); err != nil {
			return err
		}
		found := false
		for _, t := range idx.Tasks {
			if t.ID == taskID {
				found = true
				break
			}
		}
		if !found {
			return errors.New("要激活的任务不存在")
		}
	}
	idx.ActiveID = taskID
	return s.saveAISshIndexLocked(scope, idx)
}

// AISshImportTasks 一次性导入旧版任务(已存在的 ID 跳过)。返回实际导入数量。
func (s *Store) AISshImportTasks(scope string, tasks []model.AISshTask) (int, error) {
	if err := validateAISshScope(scope); err != nil {
		return 0, err
	}
	imported := 0
	for i := range tasks {
		t := tasks[i]
		if strings.TrimSpace(t.ID) == "" {
			t.ID = "task-" + time.Now().Format("20060102150405") + fmt.Sprintf("-%d", i)
		}
		if err := validateAISshTaskID(t.ID); err != nil {
			continue
		}
		if _, exists, err := s.AISshLoadTask(scope, t.ID); err != nil {
			return imported, err
		} else if exists {
			continue
		}
		if t.Title == "" {
			t.Title = "新任务"
		}
		now := time.Now().UnixMilli()
		if t.CreatedAt <= 0 {
			t.CreatedAt = now
		}
		if t.UpdatedAt <= 0 {
			t.UpdatedAt = now
		}
		t.Messages = normalizeAISshMessages(t.Messages)
		// 旧数据没有模型上下文: 用展示消息重建普通文本对话, 让重启后仍可续聊。
		conv := make([]aix.ChatMessage, 0, len(t.Messages))
		for _, m := range t.Messages {
			if m.Role != "user" && m.Role != "assistant" {
				continue
			}
			text := strings.TrimSpace(m.Content)
			if text == "" {
				continue
			}
			conv = append(conv, aix.ChatMessage{Role: m.Role, Content: text})
		}
		if err := s.AISshSaveTask(scope, t); err != nil {
			return imported, err
		}
		if len(conv) > 0 {
			if err := s.AISshSaveConversation(scope, t.ID, conv); err != nil {
				return imported, err
			}
		}
		imported++
	}
	return imported, nil
}

// AISshDeleteScope 删除某会话域的全部 AI 对话(随会话删除清理)。
func (s *Store) AISshDeleteScope(scope string) error {
	if strings.TrimSpace(scope) == "" {
		return nil
	}
	s.aiSSHMu.Lock()
	defer s.aiSSHMu.Unlock()
	err := os.RemoveAll(s.aiSSHScopeDir(scope))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
