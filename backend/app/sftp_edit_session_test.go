package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"termlink/backend/events"
	"termlink/backend/model"
)

// fakeEditIO 注入的远端读写实现, 记录保存请求并可模拟冲突。
type fakeEditIO struct {
	mu       sync.Mutex
	file     model.SftpTextFile
	reload   model.SftpTextFile
	saves    []model.SftpSaveRequest
	conflict bool
}

func (f *fakeEditIO) read(connID, remotePath string, maxBytes int64) (model.SftpTextFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reload.Content != "" {
		r := f.reload
		f.reload = model.SftpTextFile{}
		return r, nil
	}
	return f.file, nil
}

func (f *fakeEditIO) save(req model.SftpSaveRequest) (model.SftpSaveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, req)
	if f.conflict {
		return model.SftpSaveResult{
			Conflict: true, Modified: "remote-new", Size: 99, Message: "远端文件已被修改",
		}, nil
	}
	return model.SftpSaveResult{OK: true, Modified: fmt.Sprintf("m%d", len(f.saves)), Size: int64(len(req.Content))}, nil
}

func (f *fakeEditIO) saveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saves)
}

func newTestEditManager(t *testing.T, f *fakeEditIO) *sftpEditManager {
	t.Helper()
	m := newSftpEditManager(
		events.NopEmitter,
		t.TempDir(),
		func() model.AppSettings { return model.AppSettings{SftpEditorMaxBytes: 5 << 20} },
		f.read,
		f.save,
	)
	m.poll = 10 * time.Millisecond
	m.debounce = 30 * time.Millisecond
	m.open = func(string) error { return nil }
	return m
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

// statusOf 读取会话当前状态(不存在时返回空串)。
func statusOf(m *sftpEditManager, id string) string {
	s, err := m.get(id)
	if err != nil {
		return ""
	}
	return m.snapshot(s).Status
}

func TestSafeLocalName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/etc/nginx/nginx.conf", "nginx.conf"},
		{"/tmp/weird<name>.txt", "weird_name_.txt"},
		{"name.", "name"},
		{"/", "file.txt"},
	}
	for _, c := range cases {
		if got := safeLocalName(c.in); got != c.want {
			t.Errorf("safeLocalName(%q)=%q, want %q", c.in, got, c.want)
		}
	}
	long := "/tmp/很长的文件名"
	for i := 0; i < 40; i++ {
		long += "长"
	}
	long += ".log"
	if got := safeLocalName(long); len([]rune(got)) > 80 || filepath.Ext(got) != ".log" {
		t.Errorf("超长文件名未正确截断: %q", got)
	}
}

func TestSftpEditDebounceSyncOnce(t *testing.T) {
	f := &fakeEditIO{file: model.SftpTextFile{
		Content: "a\nb\n", Modified: "m0", Size: 4, Bom: true, Crlf: true, MaxBytes: 5 << 20,
	}}
	m := newTestEditManager(t, f)
	s, err := m.Begin("c1", "s1", "/tmp/a.txt")
	if err != nil {
		t.Fatalf("Begin 失败: %v", err)
	}
	t.Cleanup(func() { _ = m.Close(s.ID) })
	if s.Status != model.SftpEditEditing {
		t.Fatalf("初始状态=%q, want editing", s.Status)
	}
	if _, err := os.Stat(s.LocalPath); err != nil {
		t.Fatalf("本地副本不存在: %v", err)
	}
	// 同一连接 + 同一路径重复打开应复用会话。
	if again, err := m.Begin("c1", "s1", "/tmp/a.txt"); err != nil || again.ID != s.ID {
		t.Fatalf("重复 Begin 未复用会话: id=%q err=%v", again.ID, err)
	}

	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(s.LocalPath, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !waitFor(t, 2*time.Second, func() bool { return f.saveCount() == 1 }) {
		t.Fatal("未在预期时间内触发同步")
	}
	f.mu.Lock()
	req := f.saves[0]
	f.mu.Unlock()
	if req.Content != "a\nb\nc\n" || !req.Bom || !req.Crlf || req.Force {
		t.Fatalf("保存请求不符合预期: %+v", req)
	}
	if req.ExpectedModified != "m0" || req.ExpectedSize != 4 {
		t.Fatalf("基线不符合预期: %+v", req)
	}
	if !waitFor(t, time.Second, func() bool { return statusOf(m, s.ID) == model.SftpEditSynced }) {
		t.Fatalf("状态未变为 synced: %q", statusOf(m, s.ID))
	}
	// 防抖: 停止修改后不应再次同步。
	time.Sleep(120 * time.Millisecond)
	if n := f.saveCount(); n != 1 {
		t.Fatalf("停止修改后仍重复同步 %d 次", n)
	}
}

func TestSftpEditConflictPausesUntilForce(t *testing.T) {
	f := &fakeEditIO{file: model.SftpTextFile{Content: "x\n", Modified: "m0", Size: 2}}
	m := newTestEditManager(t, f)
	s, err := m.Begin("c1", "s1", "/tmp/b.txt")
	if err != nil {
		t.Fatalf("Begin 失败: %v", err)
	}
	t.Cleanup(func() { _ = m.Close(s.ID) })

	f.mu.Lock()
	f.conflict = true
	f.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(s.LocalPath, []byte("x\ny\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !waitFor(t, 2*time.Second, func() bool { return statusOf(m, s.ID) == model.SftpEditConflict }) {
		t.Fatalf("状态未变为 conflict: %q", statusOf(m, s.ID))
	}
	n := f.saveCount()
	if n != 1 {
		t.Fatalf("冲突同步次数=%d, want 1", n)
	}
	// 冲突后暂停自动同步。
	time.Sleep(150 * time.Millisecond)
	if f.saveCount() != n {
		t.Fatal("冲突后仍在自动重试同步")
	}

	f.mu.Lock()
	f.conflict = false
	f.mu.Unlock()
	got, err := m.Sync(s.ID, true)
	if err != nil {
		t.Fatalf("强制同步失败: %v", err)
	}
	if got.Status != model.SftpEditSynced {
		t.Fatalf("强制同步后状态=%q", got.Status)
	}
	f.mu.Lock()
	last := f.saves[len(f.saves)-1]
	f.mu.Unlock()
	if !last.Force {
		t.Fatal("强制同步请求未带 Force")
	}
}

func TestSftpEditReloadAndClose(t *testing.T) {
	f := &fakeEditIO{file: model.SftpTextFile{Content: "old\n", Modified: "m0", Size: 4}}
	m := newTestEditManager(t, f)
	s, err := m.Begin("c1", "s1", "/tmp/c.txt")
	if err != nil {
		t.Fatalf("Begin 失败: %v", err)
	}
	dir := filepath.Dir(s.LocalPath)
	f.mu.Lock()
	f.reload = model.SftpTextFile{Content: "remote-new\n", Modified: "m9", Size: 11}
	f.mu.Unlock()
	got, err := m.Reload(s.ID)
	if err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if got.Status != model.SftpEditEditing || got.RemoteModified != "m9" {
		t.Fatalf("Reload 后会话状态不符: %+v", got)
	}
	data, err := os.ReadFile(s.LocalPath)
	if err != nil || string(data) != "remote-new\n" {
		t.Fatalf("本地副本未更新: %q err=%v", string(data), err)
	}

	if err := m.Close(s.ID); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("临时目录未删除: %v", err)
	}
	if len(m.List()) != 0 {
		t.Fatalf("关闭后仍有会话: %d", len(m.List()))
	}
}
