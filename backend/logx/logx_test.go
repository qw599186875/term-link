package logx

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestRotateOnSize 验证超过上限时先轮转, 旧内容进入 .1。
func TestRotateOnSize(t *testing.T) {
	dir := t.TempDir()
	w, err := NewRotatingWriter(Options{Dir: dir, FileName: "t.log", MaxSize: 100, Keep: 3})
	if err != nil {
		t.Fatalf("创建写入器失败: %v", err)
	}
	defer w.Close()

	first := strings.Repeat("a", 60)
	second := strings.Repeat("b", 50)
	if _, err := w.Write([]byte(first)); err != nil {
		t.Fatalf("第一次写入失败: %v", err)
	}
	if _, err := w.Write([]byte(second)); err != nil {
		t.Fatalf("第二次写入失败: %v", err)
	}

	cur, err := os.ReadFile(filepath.Join(dir, "t.log"))
	if err != nil {
		t.Fatalf("读取当前日志失败: %v", err)
	}
	if string(cur) != second {
		t.Fatalf("当前日志内容不符: %q", string(cur))
	}
	bak, err := os.ReadFile(filepath.Join(dir, "t.log.1"))
	if err != nil {
		t.Fatalf("读取备份日志失败: %v", err)
	}
	if string(bak) != first {
		t.Fatalf("备份内容不符: %q", string(bak))
	}
}

// TestKeepLimit 验证备份数量不超过 Keep(含当前文件)。
func TestKeepLimit(t *testing.T) {
	dir := t.TempDir()
	w, err := NewRotatingWriter(Options{Dir: dir, FileName: "t.log", MaxSize: 10, Keep: 3})
	if err != nil {
		t.Fatalf("创建写入器失败: %v", err)
	}
	defer w.Close()

	for i := 0; i < 12; i++ {
		if _, err := w.Write([]byte("0123456789")); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取目录失败: %v", err)
	}
	if len(entries) != 3 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("日志文件数应为 3, 实际 %d: %v", len(entries), names)
	}
	if _, err := os.Stat(filepath.Join(dir, "t.log.2")); err != nil {
		t.Fatalf("应保留 t.log.2: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "t.log.3")); !os.IsNotExist(err) {
		t.Fatalf("不应保留 t.log.3, err=%v", err)
	}
}

// TestAppendAfterRestart 验证重启后按已有大小继续计数, 不会无限增长。
func TestAppendAfterRestart(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Dir: dir, FileName: "t.log", MaxSize: 100, Keep: 3}
	w, err := NewRotatingWriter(opts)
	if err != nil {
		t.Fatalf("创建写入器失败: %v", err)
	}
	if _, err := w.Write([]byte(strings.Repeat("a", 60))); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}

	w2, err := NewRotatingWriter(opts)
	if err != nil {
		t.Fatalf("重新打开失败: %v", err)
	}
	defer w2.Close()
	if _, err := w2.Write([]byte(strings.Repeat("b", 50))); err != nil {
		t.Fatalf("二次写入失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "t.log.1")); err != nil {
		t.Fatalf("重启后应触发轮转: %v", err)
	}
}

// TestSetupWritesSlog 验证 Setup 安装的 logger 能把日志写入文件。
func TestSetupWritesSlog(t *testing.T) {
	prev := slog.Default()
	defer slog.SetDefault(prev)

	dir := t.TempDir()
	closeFn, err := Setup(Options{Dir: dir, FileName: "t.log", MaxSize: 1 << 20, Keep: 2})
	if err != nil {
		t.Fatalf("初始化日志失败: %v", err)
	}
	slog.Info("logx-test", "k", "v")
	closeFn()

	raw, err := os.ReadFile(filepath.Join(dir, "t.log"))
	if err != nil {
		t.Fatalf("读取日志失败: %v", err)
	}
	if !strings.Contains(string(raw), "logx-test") || !strings.Contains(string(raw), "k=v") {
		t.Fatalf("日志内容不符: %s", raw)
	}
}

// TestConcurrentWrite 验证并发写入不丢锁、不报错。
func TestConcurrentWrite(t *testing.T) {
	dir := t.TempDir()
	w, err := NewRotatingWriter(Options{Dir: dir, FileName: "t.log", MaxSize: 4096, Keep: 3})
	if err != nil {
		t.Fatalf("创建写入器失败: %v", err)
	}
	defer w.Close()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, err := w.Write([]byte("concurrent-line\n")); err != nil {
					t.Errorf("并发写入失败: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
