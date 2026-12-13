package transfer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"termlink/backend/model"
)

// TestTarGzRoundTrip 打包后解包应还原目录结构、文件内容与空目录。
func TestTarGzRoundTrip(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "sub", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "中文.txt"), []byte("世界"), 0o644); err != nil {
		t.Fatal(err)
	}

	pack := filepath.Join(t.TempDir(), "d.tar.gz")
	n, err := tarGzDir(src, pack, nil)
	if err != nil {
		t.Fatalf("tarGzDir: %v", err)
	}
	if n != int64(len("hello")+len("世界")) {
		t.Fatalf("打包字节数应为 11, 得到 %d", n)
	}

	dst := filepath.Join(t.TempDir(), "out")
	if _, err := untarGzTo(pack, dst, nil); err != nil {
		t.Fatalf("untarGzTo: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "a.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("a.txt 内容不正确: %q, err=%v", string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "sub", "中文.txt")); err != nil || string(b) != "世界" {
		t.Fatalf("中文文件内容不正确: %q, err=%v", string(b), err)
	}
	if fi, err := os.Stat(filepath.Join(dst, "sub", "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("空目录未还原: %v", err)
	}
}

// TestUntarGzRejectsEscape 压缩包内含 ../ 越界条目时必须报错且不落盘。
func TestUntarGzRejectsEscape(t *testing.T) {
	pack := filepath.Join(t.TempDir(), "evil.tar.gz")
	f, err := os.Create(pack)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := []byte("evil")
	if err := tw.WriteHeader(&tar.Header{Name: "../evil.txt", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	base := t.TempDir()
	dst := filepath.Join(base, "out")
	if _, err := untarGzTo(pack, dst, nil); err == nil {
		t.Fatal("越界条目应返回错误")
	}
	if _, err := os.Stat(filepath.Join(base, "evil.txt")); err == nil {
		t.Fatal("越界文件不应被写出")
	}
}

// TestShellQuote 单引号参数转义正确。
func TestShellQuote(t *testing.T) {
	if got := shellQuote("/tmp/a b.tar.gz"); got != "'/tmp/a b.tar.gz'" {
		t.Fatalf("普通路径应单引号包裹, 得到 %s", got)
	}
	if got := shellQuote("a'b"); got != `'a'\''b'` {
		t.Fatalf("内部单引号转义不正确, 得到 %s", got)
	}
}

// simTarIO 把远端路径映射到本地临时根目录, 用真实 tar 实现模拟远端打包/解包,
// 让压缩传输流程可以在无网络环境下完整跑通。
type simTarIO struct {
	root string
	mu   sync.Mutex
	cmds []string
}

func (s *simTarIO) remote(p string) string {
	return filepath.Join(s.root, strings.TrimPrefix(filepath.ToSlash(p), "/"))
}

func (s *simTarIO) Stat(connID, remotePath string) (int64, error) {
	fi, err := os.Stat(s.remote(remotePath))
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func (s *simTarIO) Walk(connID, remoteRoot string) ([]model.RemoteFile, error) { return nil, nil }

func (s *simTarIO) Mkdir(connID, remotePath string) error {
	return os.MkdirAll(s.remote(remotePath), 0o755)
}

func (s *simTarIO) RemoveQuiet(connID, remotePath string) {
	_ = os.Remove(s.remote(remotePath))
}

func (s *simTarIO) cmdsSeen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.cmds...)
}

func (s *simTarIO) Exec(ctx context.Context, connID, command string) (string, error) {
	s.mu.Lock()
	s.cmds = append(s.cmds, command)
	s.mu.Unlock()
	fields := strings.Fields(command)
	if len(fields) >= 5 && fields[1] == "-czf" {
		out := strings.Trim(fields[2], "'")
		dir := strings.Trim(fields[4], "'")
		if err := os.MkdirAll(filepath.Dir(s.remote(out)), 0o755); err != nil {
			return "", err
		}
		if _, err := tarGzDir(s.remote(dir), s.remote(out), nil); err != nil {
			return "", err
		}
		return "", nil
	}
	if len(fields) >= 5 && fields[1] == "-xzf" {
		src := strings.Trim(fields[2], "'")
		dst := strings.Trim(fields[4], "'")
		if err := os.MkdirAll(s.remote(dst), 0o755); err != nil {
			return "", err
		}
		if _, err := untarGzTo(s.remote(src), s.remote(dst), nil); err != nil {
			return "", err
		}
		return "", nil
	}
	return "", nil
}

func (s *simTarIO) Stream(
	ctx context.Context, connID, direction, localPath, remotePath string, offset int64,
	onProgress func(done int64) error,
) (int64, error) {
	src, dst := localPath, s.remote(remotePath)
	if direction == DirDownload {
		src, dst = s.remote(remotePath), localPath
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	flags := os.O_CREATE | os.O_WRONLY
	if offset <= 0 {
		flags |= os.O_TRUNC
	}
	out, err := os.OpenFile(dst, flags, 0o644)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	buf := make([]byte, 64*1024)
	var total int64
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return total, werr
			}
			total += int64(n)
			if onProgress != nil {
				if perr := onProgress(offset + total); perr != nil {
					return total, perr
				}
			}
		}
		if rerr == io.EOF {
			return total, nil
		}
		if rerr != nil {
			return total, rerr
		}
	}
}

// waitQueueDone 等待队列中唯一的任务完成, 失败/取消/超时直接报错。
func waitQueueDone(t *testing.T, q *Queue) Snapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list := q.List()
		if len(list) == 1 {
			switch list[0].Status {
			case StatusCompleted:
				return list[0]
			case StatusFailed, StatusCancelled:
				t.Fatalf("任务未成功: %+v", list[0])
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("任务未在限期内完成: %+v", q.List())
	return Snapshot{}
}

// TestTarDownloadFlow 远端打包 → 下载 → 本地解包, 并清理远端临时包。
func TestTarDownloadFlow(t *testing.T) {
	root := t.TempDir()
	io := &simTarIO{root: root}
	if err := os.MkdirAll(filepath.Join(root, "data", "remotedir", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", "remotedir", "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", "remotedir", "sub", "b.txt"), []byte("world!"), 0o644); err != nil {
		t.Fatal(err)
	}

	q := NewQueue(io, nil)
	local := filepath.Join(t.TempDir(), "out")
	if _, err := q.StartTarDownload("c1", "s1", "", "/data/remotedir", local, "remotedir"); err != nil {
		t.Fatalf("StartTarDownload: %v", err)
	}
	waitQueueDone(t, q)

	if b, err := os.ReadFile(filepath.Join(local, "a.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("解包后 a.txt 不正确: %q, err=%v", string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(local, "sub", "b.txt")); err != nil || string(b) != "world!" {
		t.Fatalf("解包后 sub/b.txt 不正确: %q, err=%v", string(b), err)
	}
	if left, _ := filepath.Glob(filepath.Join(root, "tmp", "termlink-*.tar.gz")); len(left) != 0 {
		t.Fatalf("远端临时包未清理: %v", left)
	}
	cmds := io.cmdsSeen()
	if len(cmds) == 0 || !strings.Contains(cmds[0], "tar -czf") || !strings.Contains(cmds[0], "/data/remotedir") {
		t.Fatalf("远端打包命令不正确: %v", cmds)
	}
}

// TestTarUploadFlow 本地打包 → 上传 → 远端解包, 并清理两端临时包。
func TestTarUploadFlow(t *testing.T) {
	root := t.TempDir()
	io := &simTarIO{root: root}
	q := NewQueue(io, nil)

	local := t.TempDir()
	if err := os.MkdirAll(filepath.Join(local, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "sub", "b.txt"), []byte("world!"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := q.StartTarUpload("c1", "s1", "", local, "/remote/out", "out"); err != nil {
		t.Fatalf("StartTarUpload: %v", err)
	}
	waitQueueDone(t, q)

	if b, err := os.ReadFile(filepath.Join(root, "remote", "out", "a.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("远端 a.txt 不正确: %q, err=%v", string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "remote", "out", "sub", "b.txt")); err != nil || string(b) != "world!" {
		t.Fatalf("远端 sub/b.txt 不正确: %q, err=%v", string(b), err)
	}
	if left, _ := filepath.Glob(filepath.Join(root, "tmp", "termlink-*.tar.gz")); len(left) != 0 {
		t.Fatalf("远端临时包未清理: %v", left)
	}
	cmds := io.cmdsSeen()
	if len(cmds) == 0 || !strings.Contains(cmds[0], "tar -xzf") || !strings.Contains(cmds[0], "/remote/out") {
		t.Fatalf("远端解包命令不正确: %v", cmds)
	}
}
