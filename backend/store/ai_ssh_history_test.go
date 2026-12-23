package store

import (
	"testing"

	"termlink/backend/aix"
	"termlink/backend/model"
)

func newAIHistoryStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func sampleAITask(id, title string) model.AISshTask {
	return model.AISshTask{
		ID: id, Title: title, CreatedAt: 100, UpdatedAt: 200,
		Mode: model.AISshModeStandard, IncludeContext: true,
		Messages: []model.AISshTaskMessage{{ID: 1, Role: "user", Content: "查看磁盘"}},
	}
}

func TestAISshTaskIsolationAndSave(t *testing.T) {
	st := newAIHistoryStore(t)

	if err := st.AISshSaveTask("session-A", sampleAITask("task-a", "A 的任务")); err != nil {
		t.Fatalf("save A: %v", err)
	}
	if err := st.AISshSaveTask("session-B", sampleAITask("task-b", "B 的任务")); err != nil {
		t.Fatalf("save B: %v", err)
	}

	la, err := st.AISshListTasks("session-A")
	if err != nil {
		t.Fatalf("list A: %v", err)
	}
	if len(la.Tasks) != 1 || la.Tasks[0].ID != "task-a" || la.ActiveID != "task-a" {
		t.Fatalf("A 会话任务列表异常: %+v", la)
	}
	lb, err := st.AISshListTasks("session-B")
	if err != nil {
		t.Fatalf("list B: %v", err)
	}
	if len(lb.Tasks) != 1 || lb.Tasks[0].ID != "task-b" {
		t.Fatalf("B 会话任务列表异常: %+v", lb)
	}

	// 跨会话不能读取对方任务。
	if _, ok, err := st.AISshLoadTask("session-A", "task-b"); err != nil || ok {
		t.Fatalf("跨会话读取应失败: ok=%v err=%v", ok, err)
	}
	// 非法任务 ID(路径穿越等)必须拒绝。
	for _, bad := range []string{"../task-a", "a/b", ""} {
		if err := st.AISshSaveTask("session-A", sampleAITask(bad, "bad")); err == nil {
			t.Errorf("非法任务 ID %q 应被拒绝", bad)
		}
	}
	// 缺少隔离键必须拒绝。
	if err := st.AISshSaveTask(" ", sampleAITask("task-x", "x")); err == nil {
		t.Error("空会话隔离键应被拒绝")
	}
}

func TestAISshTaskConversationSurvivesDisplaySave(t *testing.T) {
	st := newAIHistoryStore(t)
	task := sampleAITask("task-c", "C")
	if err := st.AISshSaveTask("s1", task); err != nil {
		t.Fatalf("save task: %v", err)
	}
	conv := []aix.ChatMessage{{Role: "user", Content: "查看磁盘"}, {Role: "assistant", Content: "好的"}}
	if err := st.AISshSaveConversation("s1", "task-c", conv); err != nil {
		t.Fatalf("save conv: %v", err)
	}
	// 前端随后保存展示消息, 不应冲掉服务端模型上下文。
	task.Title = "已重命名"
	task.Messages = append(task.Messages, model.AISshTaskMessage{ID: 2, Role: "assistant", Content: "好的"})
	task.UpdatedAt = 300
	if err := st.AISshSaveTask("s1", task); err != nil {
		t.Fatalf("save task again: %v", err)
	}
	rec, ok, err := st.AISshLoadTask("s1", "task-c")
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if rec.Task.Title != "已重命名" || len(rec.Task.Messages) != 2 {
		t.Fatalf("展示数据未更新: %+v", rec.Task)
	}
	if len(rec.Conversation) != 2 || rec.Conversation[1].Content != "好的" {
		t.Fatalf("模型上下文被覆盖: %+v", rec.Conversation)
	}

	if err := st.AISshSetActive("s1", "task-c"); err != nil {
		t.Fatalf("set active: %v", err)
	}
	if err := st.AISshDeleteTask("s1", "task-c"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok, _ := st.AISshLoadTask("s1", "task-c"); ok {
		t.Fatal("删除后仍可读取任务")
	}
}

func TestAISshImportLegacyOnce(t *testing.T) {
	st := newAIHistoryStore(t)
	legacy := []model.AISshTask{
		{
			ID: "task-old-1", Title: "旧任务", Mode: model.AISshModeFull, UpdatedAt: 1,
			Messages: []model.AISshTaskMessage{
				{ID: 1, Role: "user", Content: "你好"},
				{ID: 2, Role: "assistant", Content: "你好，有什么需要"},
			},
		},
	}
	n, err := st.AISshImportTasks("s-import", legacy)
	if err != nil || n != 1 {
		t.Fatalf("首次导入: n=%d err=%v", n, err)
	}
	rec, ok, err := st.AISshLoadTask("s-import", "task-old-1")
	if err != nil || !ok {
		t.Fatalf("导入后读取失败: ok=%v err=%v", ok, err)
	}
	if rec.Task.Mode != model.AISshModeFull || len(rec.Conversation) != 2 {
		t.Fatalf("导入结果异常: task=%+v conv=%+v", rec.Task, rec.Conversation)
	}
	// 再次导入同一批应跳过, 不会重复或覆盖。
	n, err = st.AISshImportTasks("s-import", legacy)
	if err != nil || n != 0 {
		t.Fatalf("重复导入应跳过: n=%d err=%v", n, err)
	}

	if err := st.AISshDeleteScope("s-import"); err != nil {
		t.Fatalf("delete scope: %v", err)
	}
	la, err := st.AISshListTasks("s-import")
	if err != nil || len(la.Tasks) != 0 {
		t.Fatalf("删除会话域后仍有任务: %+v err=%v", la, err)
	}
}
