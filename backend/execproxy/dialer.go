// Package execproxy 提供 SSH exec 通道多路复用转发能力(兼容模式):
// 当 sshd 拒绝 direct-tcpip 转发时, 在一条 SSH exec 通道上运行远端小代理
// (Python3 内联脚本优先, 缺失时上传内置 Go 静态小工具兜底), 通过标准输入输出
// 承载 mux 协议, 在单通道内多路复用多条 TCP 连接。会话浏览器与动态隧道共用。
package execproxy

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"termlink/backend/execproxy/mux"
)

const (
	// execHandshakeTimeout 单个远端代理启动后等待协议握手的超时时间。
	execHandshakeTimeout = 6 * time.Second
	// helperDialTimeout 内置小工具/远端脚本连接目标 TCP 的超时时间。
	helperDialTimeout = 10 * time.Second
)

//go:embed remote_proxy.py
var pythonProxyScript string

//go:embed helperbin/*.gz
var helperFS embed.FS

// Dialer 在单条 SSH exec 通道上复用多条 TCP 连接(兼容模式拨号器)。
type Dialer struct {
	mu        sync.Mutex
	getClient func() *ssh.Client
	cur       *execBackend
}

// NewDialer 创建 exec 兼容模式拨号器; getClient 用于取当前会话的最新 SSH 客户端
// (会话断线重连后自动使用新连接重建通道)。
func NewDialer(getClient func() *ssh.Client) *Dialer {
	return &Dialer{getClient: getClient}
}

// Prepare 预先建立远端代理通道并完成握手; 兼容模式不可用时在此返回明确错误。
// 返回实际使用的后端标识: python3 / python / helper。
func (d *Dialer) Prepare() (string, error) {
	b, err := d.ensureBackend()
	if err != nil {
		return "", err
	}
	return b.kind, nil
}

// Dial 经远端代理建立到 host:port 的连接。通道断开后下次 Dial 会自动重建。
func (d *Dialer) Dial(host string, port uint16) (net.Conn, error) {
	b, err := d.ensureBackend()
	if err != nil {
		return nil, err
	}
	return b.peer.Open(host, port)
}

// Close 关闭当前远端代理通道。
func (d *Dialer) Close() {
	d.mu.Lock()
	b := d.cur
	d.cur = nil
	d.mu.Unlock()
	if b != nil {
		b.close()
	}
}

// ensureBackend 返回存活的远端代理通道, 不存在/已断开时重新建立。
func (d *Dialer) ensureBackend() (*execBackend, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur != nil && d.cur.alive() {
		return d.cur, nil
	}
	if d.cur != nil {
		d.cur.close()
		d.cur = nil
	}
	client := d.getClient()
	if client == nil {
		return nil, errors.New("SSH 会话未连接")
	}
	b, err := startExecBackend(client)
	if err != nil {
		return nil, err
	}
	d.cur = b
	return b, nil
}

// execBackend 一个已握手的远端代理通道。
type execBackend struct {
	peer      *mux.Peer
	sess      *ssh.Session
	kind      string // python3 | python | helper
	stderr    *limitedBuffer
	closeOnce sync.Once
}

// alive 通道是否仍可用(端点尚未因读错误/关闭而失败)。
func (b *execBackend) alive() bool {
	return b.peer.Err() == nil
}

// close 关闭通道与 exec 会话(幂等)。
func (b *execBackend) close() {
	b.closeOnce.Do(func() {
		_ = b.peer.Close()
		_ = b.sess.Close()
	})
}

// startExecBackend 依次尝试 python3 → python → 内置 Go helper, 返回第一个可用后端。
func startExecBackend(client *ssh.Client) (*execBackend, error) {
	var errs []string
	for _, py := range []string{"python3", "python"} {
		b, err := startPythonBackend(client, py)
		if err == nil {
			slog.Info("execproxy: 远端 exec 兼容代理已就绪", "backend", py)
			return b, nil
		}
		errs = append(errs, fmt.Sprintf("%s(%v)", py, err))
		slog.Warn("execproxy: 远端 Python 代理不可用", "python", py, "err", err)
	}
	b, err := startHelperBackend(client)
	if err == nil {
		slog.Info("execproxy: 远端 exec 兼容代理已就绪", "backend", "go-helper")
		return b, nil
	}
	errs = append(errs, fmt.Sprintf("go-helper(%v)", err))
	slog.Warn("execproxy: 内置代理小工具不可用", "err", err)
	return nil, fmt.Errorf("远端兼容代理启动失败: %s", strings.Join(errs, " ; "))
}

// startPythonBackend 以内联 Python 3 脚本启动远端代理(零文件落地)。
func startPythonBackend(client *ssh.Client, py string) (*execBackend, error) {
	b64 := base64.StdEncoding.EncodeToString([]byte(pythonProxyScript))
	// 脚本经 base64 传入 python -c 内联执行, 避免引号/换行转义问题; 脚本内容不含敏感信息。
	cmd := fmt.Sprintf(`%s -u -c "import base64;exec(base64.b64decode('%s'))"`, py, b64)
	return startSessionBackend(client, cmd, py, nil)
}

// startHelperBackend 上传并运行内置 Go 静态小工具(目标机无 Python3 时兜底)。
func startHelperBackend(client *ssh.Client) (*execBackend, error) {
	arch, err := remoteArch(client)
	if err != nil {
		return nil, err
	}
	data, err := helperBinary(arch)
	if err != nil {
		return nil, err
	}
	name := "tlbx-helper-v1-linux-" + arch
	if !helperExists(client, name, len(data)) {
		if err := uploadHelper(client, name, data); err != nil {
			return nil, err
		}
	}
	// 路径通过 $HOME 展开, 兼容家目录含空格且不依赖 SFTP 子系统。
	cmd := fmt.Sprintf(`sh -c '"$HOME/.cache/termlink/%s"'`, name)
	onOpen := func(host string, port uint16) (net.Conn, error) {
		addr := net.JoinHostPort(host, strconv.Itoa(int(port)))
		return net.DialTimeout("tcp", addr, helperDialTimeout)
	}
	return startSessionBackend(client, cmd, "helper", onOpen)
}

// startSessionBackend 创建 exec 会话、启动命令并完成 mux 握手。
func startSessionBackend(client *ssh.Client, cmd, kind string, onOpen mux.OpenHandler) (*execBackend, error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("创建 exec 会话失败: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("获取标准输入失败: %w", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("获取标准输出失败: %w", err)
	}
	errBuf := &limitedBuffer{max: 4096}
	sess.Stderr = errBuf
	if err := sess.Start(cmd); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("启动远端命令失败: %w", err)
	}
	peer := mux.NewPeer(stdout, stdin, onOpen)
	hsDone := make(chan error, 1)
	go func() { hsDone <- peer.Handshake() }()
	select {
	case err := <-hsDone:
		if err != nil {
			_ = sess.Close()
			return nil, fmt.Errorf("协议握手失败: %v%s", err, stderrHint(errBuf.String()))
		}
	case <-time.After(execHandshakeTimeout):
		_ = sess.Close()
		return nil, fmt.Errorf("等待协议握手超时%s", stderrHint(errBuf.String()))
	}
	b := &execBackend{peer: peer, sess: sess, kind: kind, stderr: errBuf}
	// 读帧循环: 通道断开时 Run 返回, 随后回收会话, 下次 Dial 自动重建。
	go func() {
		_ = peer.Run()
		_ = sess.Wait()
	}()
	return b, nil
}

// remoteArch 探测远端系统与 CPU 架构(仅支持 Linux)。
func remoteArch(client *ssh.Client) (string, error) {
	out, err := runExecOutput(client, "sh -c 'uname -s -m'")
	if err != nil {
		return "", fmt.Errorf("探测远端架构失败: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) < 2 {
		return "", fmt.Errorf("无法识别远端架构: %q", strings.TrimSpace(out))
	}
	if !strings.EqualFold(fields[0], "Linux") {
		return "", fmt.Errorf("内置小工具仅支持 Linux 目标机(当前 %s)", fields[0])
	}
	switch strings.ToLower(fields[1]) {
	case "x86_64", "amd64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	case "loongarch64", "loong64":
		return "loong64", nil
	default:
		return "", fmt.Errorf("暂不支持的目标机架构: %s", fields[1])
	}
}

// helperExists 检查远端已缓存的小工具大小是否与内置版本一致(一致则跳过上传)。
func helperExists(client *ssh.Client, name string, wantSize int) bool {
	cmd := fmt.Sprintf(`sh -c 'f="$HOME/.cache/termlink/%s"; if [ -f "$f" ]; then wc -c < "$f"; fi'`, name)
	out, err := runExecOutput(client, cmd)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	return err == nil && n == wantSize
}

// uploadHelper 经 exec 通道把解压后的小工具写入远端缓存目录(无需 SFTP + 不落地压缩包)。
func uploadHelper(client *ssh.Client, name string, data []byte) error {
	cmd := fmt.Sprintf(`sh -c 'umask 077; mkdir -p "$HOME/.cache/termlink" && cat > "$HOME/.cache/termlink/%s" && chmod 700 "$HOME/.cache/termlink/%s"'`, name, name)
	sess, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("创建上传会话失败: %w", err)
	}
	defer func() { _ = sess.Close() }()
	stdin, err := sess.StdinPipe()
	if err != nil {
		return fmt.Errorf("获取上传输入失败: %w", err)
	}
	errBuf := &limitedBuffer{max: 1024}
	sess.Stderr = errBuf
	if err := sess.Start(cmd); err != nil {
		return fmt.Errorf("启动上传命令失败: %w", err)
	}
	_, werr := stdin.Write(data)
	cerr := stdin.Close()
	werr2 := sess.Wait()
	if werr != nil || werr2 != nil {
		if werr == nil {
			werr = werr2
		}
		if werr == nil {
			werr = cerr
		}
		return fmt.Errorf("上传内置小工具失败: %v%s", werr, stderrHint(errBuf.String()))
	}
	slog.Info("execproxy: 已上传内置代理小工具", "file", name, "bytes", len(data))
	return nil
}

// helperBinary 从嵌入资源解压指定架构的小工具(嵌入时为 gzip 压缩以减小安装包)。
func helperBinary(arch string) ([]byte, error) {
	path := fmt.Sprintf("helperbin/tlbx-helper-v1-linux-%s.gz", arch)
	gz, err := helperFS.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("内置小工具不支持架构 %s", arch)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("内置小工具数据损坏: %w", err)
	}
	defer func() { _ = zr.Close() }()
	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("解压内置小工具失败: %w", err)
	}
	return data, nil
}

// runExecOutput 在独立 exec 通道执行只读探测命令并返回标准输出。
func runExecOutput(client *ssh.Client, cmd string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer func() { _ = sess.Close() }()
	errBuf := &limitedBuffer{max: 1024}
	sess.Stderr = errBuf
	out, err := sess.Output(cmd)
	if err != nil {
		return "", fmt.Errorf("%v%s", err, stderrHint(errBuf.String()))
	}
	return string(out), nil
}

// stderrHint 把远端标准错误压缩成单行提示, 为空时返回空串。
func stderrHint(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " | ")
	r := []rune(s)
	if len(r) > 200 {
		s = string(r[:200]) + "..."
	}
	return ": " + s
}

// limitedBuffer 只保留前 max 字节的并发安全缓冲(收集远端 stderr 用于报错提示)。
type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

// Write 追加写入, 超出上限的部分直接丢弃。
func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if remain := b.max - b.buf.Len(); remain > 0 {
		if len(p) > remain {
			b.buf.Write(p[:remain])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// String 返回已收集内容。
func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
