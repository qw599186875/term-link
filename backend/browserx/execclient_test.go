package browserx

import (
	"bytes"
	"encoding/base64"
	"io"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"termlink/backend/browserx/mux"
)

// TestHelperBinaryEmbedded 验证各架构内置小工具资源存在、可解压且为 ELF 可执行文件。
func TestHelperBinaryEmbedded(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64", "loong64"} {
		data, err := helperBinary(arch)
		if err != nil {
			t.Fatalf("架构 %s 内置小工具不可用: %v", arch, err)
		}
		if len(data) < 100*1024 {
			t.Fatalf("架构 %s 小工具体积异常: %d", arch, len(data))
		}
		if !bytes.HasPrefix(data, []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("架构 %s 小工具不是 ELF 可执行文件", arch)
		}
	}
	if _, err := helperBinary("mips"); err == nil {
		t.Fatalf("未支持的架构应返回错误")
	}
}

// TestSanitizeProfileName 验证会话 id 转为安全目录名。
func TestSanitizeProfileName(t *testing.T) {
	cases := map[string]string{
		"abc-123_X":     "abc-123_X",
		"a/b\\c:d":      "a_b_c_d",
		"":              "default",
		strings.Repeat("z", 100): strings.Repeat("z", 80),
	}
	for in, want := range cases {
		if got := sanitizeProfileName(in); got != want {
			t.Fatalf("sanitizeProfileName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestStderrHintAndLimitedBuffer 验证远端错误提示收集/截断。
func TestStderrHintAndLimitedBuffer(t *testing.T) {
	var b limitedBuffer
	b.max = 8
	_, _ = b.Write([]byte("hello world"))
	if b.String() != "hello wo" {
		t.Fatalf("limitedBuffer 截断异常: %q", b.String())
	}
	if stderrHint("  \n ") != "" {
		t.Fatalf("空白 stderr 应返回空串")
	}
	long := strings.Repeat("错", 300)
	hint := stderrHint(long)
	if !strings.HasPrefix(hint, ": ") || !strings.HasSuffix(hint, "...") {
		t.Fatalf("stderrHint 格式异常: %q", hint)
	}
}

// TestPythonRemoteProxy 用本机 Python3 实际启动内联远端脚本, 验证协议一致性与大流量回显。
// 本机没有 Python3 时跳过(不影响其它用例)。
func TestPythonRemoteProxy(t *testing.T) {
	py := ""
	for _, name := range []string{"python", "python3"} {
		if p, err := exec.LookPath(name); err == nil {
			py = p
			break
		}
	}
	if py == "" {
		t.Skip("本机未安装 Python3, 跳过远端脚本联调")
	}
	// 先确认是 Python 3
	if out, err := exec.Command(py, "--version").CombinedOutput(); err != nil || !strings.Contains(string(out), "Python 3") {
		t.Skipf("本机 %s 不是 Python 3: %s", py, strings.TrimSpace(string(out)))
	}

	// 启动与真实 exec 模式一致的内联命令
	b64 := base64.StdEncoding.EncodeToString([]byte(pythonProxyScript))
	code := "import base64;exec(base64.b64decode('" + b64 + "'))"
	cmd := exec.Command(py, "-u", "-c", code)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("获取 stdin 失败: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("获取 stdout 失败: %v", err)
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动 Python 脚本失败: %v", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	peer := mux.NewPeer(stdout, stdin, nil)
	hsDone := make(chan error, 1)
	go func() { hsDone <- peer.Handshake() }()
	select {
	case err := <-hsDone:
		if err != nil {
			t.Fatalf("与 Python 脚本握手失败: %v (stderr=%s)", err, errBuf.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("与 Python 脚本握手超时 (stderr=%s)", errBuf.String())
	}
	go func() { _ = peer.Run() }()

	// 回显目标服务
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听回显服务失败: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	port := uint16(ln.Addr().(*net.TCPAddr).Port)

	conn, err := peer.Open("127.0.0.1", port)
	if err != nil {
		t.Fatalf("经 Python 代理 Open 失败: %v (stderr=%s)", err, errBuf.String())
	}
	defer func() { _ = conn.Close() }()

	// 发送超过初始窗口的数据并在发送同时读取, 覆盖脚本侧 WINDOW 归还逻辑。
	const total = mux.InitialWindow + 200*1024
	payload := make([]byte, total)
	for i := range payload {
		payload[i] = byte((i*7 + 3) % 253)
	}
	writeDone := make(chan error, 1)
	go func() {
		_, werr := conn.Write(payload)
		writeDone <- werr
	}()
	got := make([]byte, total)
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("经 Python 代理读取回显失败(已读 %d/%d): %v (stderr=%s)", len(got), total, err, errBuf.String())
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("经 Python 代理写入失败: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("经 Python 代理回显内容不一致")
	}
	_ = conn.Close()
	_ = peer.Close()
	_ = stdin.Close()
}
