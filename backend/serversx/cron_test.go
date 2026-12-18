package serversx

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"termlink/backend/model"
)

func TestParseCronEntries(t *testing.T) {
	entries, err := parseCronEntries(`[{"name":"心跳","schedule":"@every 30s","command":"echo ok"},{"schedule":"0 2 * * *","command":"echo daily"}]`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("任务数 = %d", len(entries))
	}
	if entries[0].task.Name != "心跳" || entries[1].task.Name != "任务2" {
		t.Errorf("任务名异常: %+v", entries)
	}
	if entries[0].expr.every != 30*time.Second {
		t.Errorf("@every 解析异常: %v", entries[0].expr.every)
	}

	bad := []string{
		"",
		"[]",
		"not json",
		`[{"name":"x","schedule":"@every 1s"}]`,
		`[{"name":"x","schedule":"bad","command":"echo"}]`,
	}
	for _, s := range bad {
		if _, err := parseCronEntries(s); err == nil {
			t.Errorf("期望 %q 报错", s)
		}
	}
}

func TestStartCronRunsTask(t *testing.T) {
	m := NewManager()
	cfg := model.ServerConfig{
		ID: "cron-test", Name: "cron", ServerType: model.ServerCron,
		CronTasks: `[{"name":"hello","schedule":"@every 200ms","command":"echo termlink-cron-ok"}]`,
	}
	if err := m.Start(cfg); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	defer func() { _ = m.Stop(cfg.ID) }()
	deadline := time.Now().Add(5 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		for _, l := range m.Logs(cfg.ID) {
			if strings.Contains(l, "执行完成") && strings.Contains(l, "termlink-cron-ok") {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !found {
		t.Fatalf("未在日志中看到命令输出: %v", m.Logs(cfg.ID))
	}
	if err := m.Stop(cfg.ID); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	if m.IsRunning(cfg.ID) {
		t.Errorf("停止后仍标记运行")
	}
}

func TestStartCronInvalidConfig(t *testing.T) {
	m := NewManager()
	cfg := model.ServerConfig{ID: "cron-bad", ServerType: model.ServerCron, CronTasks: `[{"schedule":"* * *","command":"echo"}]`}
	if err := m.Start(cfg); err == nil {
		_ = m.Stop(cfg.ID)
		t.Fatalf("无效配置应启动失败")
	}
}

func TestResolveUnder(t *testing.T) {
	root := t.TempDir()
	ok, err := resolveUnder(root, "sub/a.txt")
	if err != nil {
		t.Fatalf("正常路径被拒: %v", err)
	}
	if ok != filepath.Join(root, "sub", "a.txt") {
		t.Errorf("解析结果 %s", ok)
	}
	if r, err := resolveUnder(root, "/"); err != nil || r != root {
		t.Errorf("根路径解析异常: %s %v", r, err)
	}
	// 相对路径中的 .. 会被收敛到根目录内, 不允许跳出根目录
	rootLower := strings.ToLower(root)
	for _, p := range []string{"../evil", "a/../../evil", `..\evil`, ".."} {
		got, rerr := resolveUnder(root, p)
		if rerr != nil {
			t.Errorf("路径 %q 解析失败: %v", p, rerr)
			continue
		}
		if !strings.HasPrefix(strings.ToLower(got), rootLower) {
			t.Errorf("路径 %q 逃出根目录: %s", p, got)
		}
	}
	// 盘符/冒号路径直接拒绝
	for _, bad := range []string{"C:/Windows", "a:b", "dir/file.txt:stream"} {
		if _, err := resolveUnder(root, bad); err == nil {
			t.Errorf("非法路径 %q 未被拒绝", bad)
		}
	}
}
