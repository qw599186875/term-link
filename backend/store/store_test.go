package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"termlink/backend/model"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := Open(Options{ConfigDir: cfgDir})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// 让数据目录落在独立子目录便于断言
	if _, _, err := s.SetDataDir(dataDir); err != nil {
		t.Fatalf("set data dir: %v", err)
	}
	return s, dataDir
}

func TestOpenDefaults(t *testing.T) {
	s, dir := openTemp(t)
	if len(s.Servers()) != 9 {
		t.Fatalf("默认服务器应为 9 条, 得到 %d", len(s.Servers()))
	}
	if len(s.Commands()) == 0 {
		t.Fatal("默认命令库不应为空")
	}
	if s.Settings().Theme != "dark" {
		t.Fatal("默认主题应为 dark")
	}
	// 终端增强默认值: 配色、高亮规则、输入提示均应有内置默认。
	st := s.Settings()
	if st.TerminalTheme != "termlink" {
		t.Fatalf("默认终端主题错误: %q", st.TerminalTheme)
	}
	if !st.TerminalHighlightEnabled || len(st.TerminalHighlights) != 7 {
		t.Fatalf("默认高亮规则错误: enabled=%v rules=%d", st.TerminalHighlightEnabled, len(st.TerminalHighlights))
	}
	// 内置规则 ID 必须齐全(前端「补充内置」按 ID 合并, 缺项会导致升级后不补齐)。
	wantIDs := map[string]bool{
		"builtin-error": false, "builtin-warn": false, "builtin-info": false, "builtin-success": false,
		"builtin-credential": false, "builtin-url": false, "builtin-ip": false,
	}
	for _, r := range st.TerminalHighlights {
		if _, ok := wantIDs[r.ID]; ok {
			wantIDs[r.ID] = true
		}
	}
	for id, hit := range wantIDs {
		if !hit {
			t.Fatalf("默认高亮规则缺少 %s", id)
		}
	}
	if !st.TerminalCompletionEnabled {
		t.Fatal("默认应启用命令/路径提示")
	}
	if _, err := os.Stat(filepath.Join(dir, ServersFile)); err != nil {
		t.Fatal("servers.json 应已落盘")
	}
	if _, err := os.Stat(filepath.Join(dir, CommandsFile)); err != nil {
		t.Fatal("commands.json 应已落盘")
	}
	// 二次打开幂等(不重复注入)
	if _, err := Open(Options{ConfigDir: s.ConfigDir()}); err != nil {
		t.Fatal(err)
	}
}

// TestMigrateTerminalHighlights 老配置升级: 旧默认模式应被替换为新版, 新增类别补齐, 自定义规则保留。
func TestMigrateTerminalHighlights(t *testing.T) {
	s, _ := openTemp(t)
	st := s.Settings()
	st.TerminalHighlights = []model.TerminalHighlightRule{
		{ID: "builtin-error", Pattern: `(?i)\b(error|exception|fatal|panic|traceback|failed|failure)\b`, Regex: true, Color: "#F87171", Enabled: true},
		{ID: "builtin-warn", Pattern: `(?i)\bwarn(ing)?\b`, Regex: true, Color: "#FBBF24", Enabled: true},
		{ID: "builtin-info", Pattern: `(?i)\binfo\b`, Regex: true, Color: "#38BDF8", Enabled: true},
		{ID: "builtin-ip", Pattern: `\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`, Regex: true, Color: "#C084FC", Enabled: true},
		{ID: "custom-1", Pattern: "my-key", Regex: false, Color: "#F472B6", Enabled: true},
	}
	if err := s.SaveSettings(st); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(Options{ConfigDir: s.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Settings().TerminalHighlights
	if len(got) != 8 {
		t.Fatalf("升级后应为 8 条(7 内置 + 1 自定义), 得到 %d", len(got))
	}
	byID := make(map[string]model.TerminalHighlightRule, len(got))
	for _, r := range got {
		byID[r.ID] = r
	}
	// 旧默认被替换: 新模式不再带前后词边界, 可命中 RuntimeException
	if !strings.Contains(byID["builtin-error"].Pattern, "exception") || strings.Contains(byID["builtin-error"].Pattern, `\b(exception`) {
		t.Fatalf("builtin-error 未升级: %s", byID["builtin-error"].Pattern)
	}
	if _, ok := byID["builtin-credential"]; !ok {
		t.Fatal("应补齐 builtin-credential")
	}
	if byID["custom-1"].Pattern != "my-key" {
		t.Fatalf("自定义规则被改动: %+v", byID["custom-1"])
	}
}

func TestSessionCRUDPersist(t *testing.T) {
	s, dir := openTemp(t)
	now := model.NowISO()
	item := model.SessionConfig{
		ID: "s1", Name: "生产跳板机", Protocol: "ssh", Host: "10.0.1.100",
		Port: 22, Username: "root", AuthMethod: "password",
		Password: "topsecret", FolderPath: "/生产环境", CreatedAt: now, UpdatedAt: now,
	}
	if err := s.AddSession(item); err != nil {
		t.Fatal(err)
	}
	// 重新打开读取
	s2, err := Open(Options{ConfigDir: s.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	sessions := s2.Sessions()
	if len(sessions) != 1 || sessions[0].Password != "topsecret" {
		t.Fatalf("重开读取会话失败: %+v", sessions)
	}
	item.Name = "生产跳板机-01"
	if err := s.UpdateSession(item); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession("s1"); err != nil {
		t.Fatal(err)
	}
	if got := s.Sessions(); len(got) != 0 {
		t.Fatal("删除后应为空")
	}
	_ = dir
}

func TestLegacyFavoritesMigration(t *testing.T) {
	s, dir := openTemp(t)
	// 模拟旧版 favorites.json
	legacy := filepath.Join(dir, LegacyCommandsFile)
	legacyData := `[{"id":"old1","name":"查看磁盘","command":"df -h","note":"","folderPath":"/系统","sortOrder":0,"createdAt":"2026-01-01T00:00:00Z"}]`
	if err := os.WriteFile(legacy, []byte(legacyData), 0o644); err != nil {
		t.Fatal(err)
	}
	// 重新打开触发迁移
	s2, err := Open(Options{ConfigDir: s.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	cmds := s2.Commands()
	found := false
	for _, c := range cmds {
		if c.ID == "old1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("旧命令未迁入命令库: %+v", cmds)
	}
	if _, err := os.Stat(filepath.Join(dir, LegacyCommandsFile+".v1-imported")); err != nil {
		t.Fatal("旧 favorites.json 应归档为 .v1-imported")
	}
	// 迁移后不再重复注入 demo
	if len(s2.Commands()) != 1 {
		t.Fatalf("迁移后命令应仅 1 条(旧数据优先), 得到 %d", len(s2.Commands()))
	}
}

func TestSetDataDirMigration(t *testing.T) {
	s, _ := openTemp(t)
	// 已有业务文件
	if err := s.AddCommand(model.Command{ID: "c1", Name: "测试", Command: "echo 1", FolderPath: "/", CreatedAt: model.NowISO()}); err != nil {
		t.Fatal(err)
	}
	newDir := filepath.Join(filepath.Dir(s.DataDir()), "new-data")
	migrated, already, err := s.SetDataDir(newDir)
	if err != nil {
		t.Fatal(err)
	}
	if migrated < 1 {
		t.Fatalf("应迁移文件, migrated=%d", migrated)
	}
	if already {
		t.Fatal("新目录不应 alreadyHasData")
	}
	if s.DataDir() != newDir {
		t.Fatal("dataDir 未更新")
	}
	if len(s.Commands()) == 0 {
		t.Fatal("迁移后内存数据应保留")
	}
}

func TestTransferHistoryCap(t *testing.T) {
	s, _ := openTemp(t)
	for i := 0; i < TransferHistoryCap+10; i++ {
		if err := s.AppendTransferHistory(model.TransferHistoryEntry{ID: string(rune('a'+i%26)) + "id", FileName: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.transferHistory); n > TransferHistoryCap {
		t.Fatalf("历史上限超出: %d", n)
	}
}

// TestTransferHistoryNewestFirst 追加写入后, 读取视图应最新在前(页面按此顺序渲染)。
func TestTransferHistoryNewestFirst(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.AppendTransferHistory(model.TransferHistoryEntry{ID: "h1", FileName: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendTransferHistory(model.TransferHistoryEntry{ID: "h2", FileName: "new"}); err != nil {
		t.Fatal(err)
	}
	list := s.TransferHistory()
	if len(list) != 2 {
		t.Fatalf("应有 2 条历史, 得到 %d", len(list))
	}
	if list[0].FileName != "new" {
		t.Fatalf("历史应最新在前, 首条为 %q", list[0].FileName)
	}
}

// TestNoteContentTypeMigration 旧笔记(无 contentType)重开时应被补为 markdown 并落盘;
// 新建/更新时 type=text 与 type=markdown 均正常保留。
func TestNoteContentTypeMigration(t *testing.T) {
	s, dir := openTemp(t)
	// 直接写旧版 notes.json(缺失 contentType 字段)
	legacy := `[{"id":"n1","title":"旧笔记","content":"# 标题","folderPath":"/a","sortOrder":0,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}]`
	if err := os.WriteFile(filepath.Join(dir, NotesFile), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(Options{ConfigDir: s.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	notes := s2.Notes()
	if len(notes) != 1 || notes[0].ContentType != model.NoteTypeMarkdown {
		t.Fatalf("旧笔记应迁移为 markdown, 得到 %+v", notes)
	}
	// 已迁移数据应落盘(重开不再变化)
	raw, _ := os.ReadFile(filepath.Join(dir, NotesFile))
	if !strings.Contains(string(raw), model.NoteTypeMarkdown) {
		t.Fatalf("notes.json 应包含迁移后的 contentType")
	}
	// 新建 text/markdown 保持
	if err := s2.AddNote(model.NoteRecord{ID: "n2", Title: "纯文本", Content: "hello", ContentType: model.NoteTypeText}); err != nil {
		t.Fatal(err)
	}
	if err := s2.AddNote(model.NoteRecord{ID: "n3", Title: "md", Content: "**b**", ContentType: model.NoteTypeMarkdown}); err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.NoteRecord{}
	for _, n := range s2.Notes() {
		byID[n.ID] = n
	}
	if byID["n2"].ContentType != model.NoteTypeText || byID["n3"].ContentType != model.NoteTypeMarkdown {
		t.Fatalf("新笔记类型未保留: %+v", byID)
	}
}

// TestUpdateSessionMonitorPrefs 监控置顶项只更新对应字段并落盘, 重开后保持。
func TestUpdateSessionMonitorPrefs(t *testing.T) {
	s, _ := openTemp(t)
	now := model.NowISO()
	if err := s.AddSession(model.SessionConfig{
		ID: "s1", Name: "web", Protocol: "ssh", Host: "10.0.0.1", Port: 22,
		CreatedAt: now, UpdatedAt: now, Password: "pwd",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSessionMonitorPrefs("s1", []string{"java", "nginx"}, []string{"sshd"}); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(Options{ConfigDir: s.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Sessions()
	if len(got) != 1 {
		t.Fatalf("sessions=%d", len(got))
	}
	if strings.Join(got[0].MonitorPinnedProcesses, ",") != "java,nginx" ||
		strings.Join(got[0].MonitorPinnedServices, ",") != "sshd" {
		t.Fatalf("置顶项未持久化: %+v", got[0])
	}
	// 其他字段不应被改动
	if got[0].Password != "pwd" || got[0].Name != "web" {
		t.Fatalf("置顶更新不应改动其他字段: %+v", got[0])
	}
	// 未知会话 id 静默忽略
	if err := s2.UpdateSessionMonitorPrefs("missing", []string{"x"}, nil); err != nil {
		t.Fatalf("未知会话不应报错: %v", err)
	}
}
