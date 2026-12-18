package serversx

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"termlink/backend/model"
)

func freeTCPPort(t *testing.T) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("申请 TCP 端口失败: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return uint16(port)
}

type ftpTestClient struct {
	t    *testing.T
	conn net.Conn
	br   *bufio.Reader
}

func dialFTPTest(t *testing.T, addr string) *ftpTestClient {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("连接 FTP 失败: %v", err)
	}
	return &ftpTestClient{t: t, conn: c, br: bufio.NewReader(c)}
}

func (c *ftpTestClient) readReply() (int, string) {
	c.t.Helper()
	line, err := c.br.ReadString('\n')
	if err != nil {
		c.t.Fatalf("读取 FTP 响应失败: %v", err)
	}
	line = strings.TrimRight(line, "\r\n")
	if len(line) < 3 {
		c.t.Fatalf("响应过短: %q", line)
	}
	code, err := strconv.Atoi(line[:3])
	if err != nil {
		c.t.Fatalf("响应码异常: %q", line)
	}
	if len(line) > 3 && line[3] == '-' {
		var lines []string
		for {
			l, lerr := c.br.ReadString('\n')
			if lerr != nil {
				c.t.Fatalf("读取多行响应失败: %v", lerr)
			}
			l = strings.TrimRight(l, "\r\n")
			if strings.HasPrefix(l, line[:3]+" ") {
				break
			}
			lines = append(lines, l)
		}
		return code, strings.Join(lines, "\n")
	}
	if len(line) > 4 {
		return code, line[4:]
	}
	return code, ""
}

func (c *ftpTestClient) send(format string, args ...any) (int, string) {
	c.t.Helper()
	if _, err := fmt.Fprintf(c.conn, format+"\r\n", args...); err != nil {
		c.t.Fatalf("发送命令失败: %v", err)
	}
	return c.readReply()
}

func (c *ftpTestClient) must(want int, format string, args ...any) string {
	c.t.Helper()
	code, msg := c.send(format, args...)
	if code != want {
		c.t.Fatalf("命令 %q 期望 %d, 实际 %d (%s)", fmt.Sprintf(format, args...), want, code, msg)
	}
	return msg
}

// expectCode 不发送命令, 直接读取下一条响应并校验响应码。
func (c *ftpTestClient) expectCode(want int) string {
	c.t.Helper()
	code, msg := c.readReply()
	if code != want {
		c.t.Fatalf("期望响应 %d, 实际 %d (%s)", want, code, msg)
	}
	return msg
}

// enterPassive 发送 PASV 并返回数据连接地址。
func (c *ftpTestClient) enterPassive() string {
	c.t.Helper()
	msg := c.must(227, "PASV")
	start := strings.Index(msg, "(")
	end := strings.Index(msg, ")")
	if start < 0 || end < 0 || end <= start {
		c.t.Fatalf("PASV 响应异常: %q", msg)
	}
	parts := strings.Split(msg[start+1:end], ",")
	if len(parts) != 6 {
		c.t.Fatalf("PASV 地址格式异常: %q", msg)
	}
	p1, _ := strconv.Atoi(parts[4])
	p2, _ := strconv.Atoi(parts[5])
	return net.JoinHostPort(strings.Join(parts[:4], "."), strconv.Itoa(p1*256+p2))
}

func startTestFTP(t *testing.T, root string, allowAnon bool) (*Manager, string) {
	t.Helper()
	port := freeTCPPort(t)
	m := NewManager()
	cfg := model.ServerConfig{
		ID: "ftp-test", ServerType: model.ServerFTP, Port: port,
		FTPRoot: root, FTPUsername: "admin", FTPPassword: "secret", FTPAllowAnonymous: allowAnon,
	}
	if err := m.Start(cfg); err != nil {
		t.Fatalf("启动 FTP 失败: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(cfg.ID) })
	return m, net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
}

func TestFTPServerFlow(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello ftp"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, addr := startTestFTP(t, root, false)
	c := dialFTPTest(t, addr)
	defer c.conn.Close()

	c.expectCode(220)  // 服务端欢迎语
	c.must(530, "PWD") // 未登录
	c.must(331, "USER admin")
	c.must(530, "PASS wrong")
	c.must(331, "USER admin")
	c.must(230, "PASS secret")
	if msg := c.must(211, "FEAT"); !strings.Contains(msg, "MDTM") {
		t.Errorf("FEAT 缺少 MDTM: %q", msg)
	}
	c.must(257, "PWD")

	// LIST 被动模式
	da := c.enterPassive()
	dc, err := net.DialTimeout("tcp", da, 3*time.Second)
	if err != nil {
		t.Fatalf("连接数据端口失败: %v", err)
	}
	c.must(150, "LIST")
	data, _ := io.ReadAll(dc)
	_ = dc.Close()
	c.expectCode(226)
	if !strings.Contains(string(data), "a.txt") {
		t.Errorf("LIST 未包含 a.txt: %q", data)
	}

	if msg := c.must(213, "SIZE a.txt"); msg != "9" {
		t.Errorf("SIZE = %q", msg)
	}

	// RETR
	da = c.enterPassive()
	dc, err = net.DialTimeout("tcp", da, 3*time.Second)
	if err != nil {
		t.Fatalf("连接数据端口失败: %v", err)
	}
	c.must(150, "RETR a.txt")
	got, _ := io.ReadAll(dc)
	_ = dc.Close()
	c.expectCode(226)
	if string(got) != "hello ftp" {
		t.Errorf("RETR 内容 = %q", got)
	}

	// STOR
	da = c.enterPassive()
	dc, err = net.DialTimeout("tcp", da, 3*time.Second)
	if err != nil {
		t.Fatalf("连接数据端口失败: %v", err)
	}
	c.must(150, "STOR b.txt")
	if _, err := dc.Write([]byte("uploaded-data")); err != nil {
		t.Fatal(err)
	}
	_ = dc.Close()
	c.expectCode(226)
	if b, rerr := os.ReadFile(filepath.Join(root, "b.txt")); rerr != nil || string(b) != "uploaded-data" {
		t.Errorf("上传文件异常: %q %v", b, rerr)
	}

	// 目录与重命名
	c.must(257, "MKD dir1")
	c.must(250, "CWD dir1")
	if msg := c.must(257, "PWD"); !strings.Contains(msg, "\"/dir1\"") {
		t.Errorf("PWD = %q", msg)
	}
	c.must(250, "CWD ..")
	c.must(350, "RNFR b.txt")
	c.must(250, "RNTO c.txt")
	if _, err := os.Stat(filepath.Join(root, "c.txt")); err != nil {
		t.Errorf("重命名后文件不存在: %v", err)
	}
	c.must(250, "DELE c.txt")
	c.must(250, "RMD dir1")

	// 路径越界与不存在文件
	c.must(550, "RETR ../secret.txt")
	c.must(550, "SIZE no-such-file")

	c.must(221, "QUIT")
	logs := strings.Join(m.Logs("ftp-test"), "\n")
	if !strings.Contains(logs, "FTP 客户端登录: admin") || !strings.Contains(logs, "FTP 上传: b.txt") {
		t.Errorf("日志缺少登录/上传记录: %s", logs)
	}
}

func TestFTPAnonymousAndLoginFailure(t *testing.T) {
	root := t.TempDir()
	_, addr := startTestFTP(t, root, true)
	c := dialFTPTest(t, addr)
	defer c.conn.Close()
	c.expectCode(220)
	c.must(331, "USER anonymous")
	c.must(230, "PASS guest@example.com")
	c.must(257, "PWD")
	c.must(221, "QUIT")

	// 不允许匿名时匿名登录失败(用户名不匹配 → USER 直接拒绝)
	_, addr2 := startTestFTP(t, root, false)
	c2 := dialFTPTest(t, addr2)
	defer c2.conn.Close()
	c2.expectCode(220)
	// USER 始终返回 331(避免用户名枚举), PASS 阶段再拒绝
	c2.must(331, "USER anonymous")
	c2.must(530, "PASS x")
}
