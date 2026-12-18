package serversx

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// startTestSSH 启动测试用 SSH 服务并返回管理器与监听地址。
func startTestSSH(t *testing.T, root string, mutate func(*model.ServerConfig)) (*Manager, string, model.ServerConfig) {
	t.Helper()
	cfg := model.ServerConfig{
		ID: "ssh-test", Name: "ssh", ServerType: model.ServerSSH,
		Port: freeTCPPort(t), SSHBind: "127.0.0.1", SSHRoot: root,
		SSHUsername: "tester", SSHPassword: "secret",
		SSHAllowPassword: true, SSHAllowPubkey: false,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	m := NewManager()
	if err := m.Start(cfg); err != nil {
		t.Fatalf("启动 SSH 失败: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(cfg.ID) })
	return m, net.JoinHostPort("127.0.0.1", strconv.Itoa(int(cfg.Port))), cfg
}

func dialSSHTest(t *testing.T, addr, user string, auth ...ssh.AuthMethod) (*ssh.Client, error) {
	t.Helper()
	return ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            user,
		Auth:            auth,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
}

func TestSSHPasswordAuthAndExec(t *testing.T) {
	root := t.TempDir()
	m, addr, _ := startTestSSH(t, root, nil)

	// 错误密码/用户被拒绝
	if c, err := dialSSHTest(t, addr, "tester", ssh.Password("wrong")); err == nil {
		_ = c.Close()
		t.Fatal("错误密码应被拒绝")
	}
	if c, err := dialSSHTest(t, addr, "nobody", ssh.Password("secret")); err == nil {
		_ = c.Close()
		t.Fatal("错误用户名应被拒绝")
	}

	client, err := dialSSHTest(t, addr, "tester", ssh.Password("secret"))
	if err != nil {
		t.Fatalf("密码登录失败: %v", err)
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	out, err := sess.CombinedOutput("echo ssh-exec-ok")
	if err != nil {
		t.Fatalf("exec 失败: %v", err)
	}
	if !strings.Contains(string(out), "ssh-exec-ok") {
		t.Errorf("exec 输出异常: %q", out)
	}

	// 非零退出码应通过 exit-status 返回
	sess2, err := client.NewSession()
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	err = sess2.Run("exit 3")
	if err == nil {
		t.Fatal("非零退出码应返回错误")
	}
	var ee *ssh.ExitError
	if !asExitError(err, &ee) || ee.ExitStatus() != 3 {
		t.Errorf("退出码异常: %v", err)
	}

	// 日志记录登录/断开
	joined := strings.Join(m.Logs("ssh-test"), "\n")
	if !strings.Contains(joined, "SSH 监听") || !strings.Contains(joined, "SSH 登录") {
		t.Errorf("缺少 SSH 日志: %s", joined)
	}
}

func asExitError(err error, target **ssh.ExitError) bool {
	if e, ok := err.(*ssh.ExitError); ok {
		*target = e
		return true
	}
	return false
}

func TestSSHPubkeyAuth(t *testing.T) {
	root := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authorizedSigner, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(otherPriv)

	if err := os.MkdirAll(filepath.Join(root, ".ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := "# test key\n" + string(ssh.MarshalAuthorizedKey(sshPub))
	if err := os.WriteFile(filepath.Join(root, ".ssh", "authorized_keys"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	_, addr, _ := startTestSSH(t, root, func(c *model.ServerConfig) {
		c.SSHPassword = ""
		c.SSHAllowPassword = false
		c.SSHAllowPubkey = true
	})

	client, err := dialSSHTest(t, addr, "whatever", ssh.PublicKeys(authorizedSigner))
	if err != nil {
		t.Fatalf("公钥登录失败: %v", err)
	}
	_ = client.Close()

	if c, err := dialSSHTest(t, addr, "whatever", ssh.PublicKeys(otherSigner)); err == nil {
		_ = c.Close()
		t.Fatal("未授权的公钥应被拒绝")
	}

	// 两种认证都关闭 → 启动失败
	m := NewManager()
	cfg := model.ServerConfig{
		ID: "ssh-bad", ServerType: model.ServerSSH, Port: freeTCPPort(t),
		SSHBind: "127.0.0.1", SSHRoot: t.TempDir(),
	}
	if err := m.Start(cfg); err == nil {
		_ = m.Stop(cfg.ID)
		t.Fatal("未启用任何认证方式应启动失败")
	}
	// 启用密码但密码为空 → 启动失败
	cfg.SSHAllowPassword = true
	cfg.SSHPassword = ""
	if err := m.Start(cfg); err == nil {
		_ = m.Stop(cfg.ID)
		t.Fatal("密码为空应启动失败")
	}
}

func TestSSHSFTP(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "local.txt"), []byte("hello-sftp"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, addr, _ := startTestSSH(t, root, nil)
	client, err := dialSSHTest(t, addr, "tester", ssh.Password("secret"))
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	defer client.Close()
	sc, err := sftp.NewClient(client)
	if err != nil {
		t.Fatalf("建立 SFTP 失败: %v", err)
	}
	defer sc.Close()

	// 读取已有文件
	f, err := sc.Open("/local.txt")
	if err != nil {
		t.Fatalf("打开文件失败: %v", err)
	}
	data, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || string(data) != "hello-sftp" {
		t.Fatalf("读取内容异常: %q %v", data, err)
	}

	// 写入新文件
	wf, err := sc.Create("sub/up.txt")
	if err == nil {
		_ = wf.Close()
		t.Fatal("目标目录不存在时应失败")
	}
	if err := sc.Mkdir("sub"); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	wf, err = sc.Create("sub/up.txt")
	if err != nil {
		t.Fatalf("创建远端文件失败: %v", err)
	}
	if _, err := wf.Write([]byte("written-by-sftp")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if err := wf.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	local, err := os.ReadFile(filepath.Join(root, "sub", "up.txt"))
	if err != nil || string(local) != "written-by-sftp" {
		t.Fatalf("落盘内容异常: %q %v", local, err)
	}

	// 重命名 + 列举 + 删除
	if err := sc.Rename("sub/up.txt", "sub/moved.txt"); err != nil {
		t.Fatalf("重命名失败: %v", err)
	}
	entries, err := sc.ReadDir("sub")
	if err != nil {
		t.Fatalf("列目录失败: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "moved.txt" {
		t.Errorf("目录内容异常: %+v", entries)
	}
	if st, err := sc.Stat("sub/moved.txt"); err != nil || st.Size() != int64(len("written-by-sftp")) {
		t.Errorf("Stat 异常: %+v %v", st, err)
	}
	if err := sc.Remove("sub/moved.txt"); err != nil {
		t.Fatalf("删除文件失败: %v", err)
	}
	if err := sc.RemoveDirectory("sub"); err != nil {
		t.Fatalf("删除目录失败: %v", err)
	}

	// 越界路径不得访问父目录之外
	outside := filepath.Join(filepath.Dir(root), "escape-sftp.txt")
	if wf, err := sc.Create("/../escape-sftp.txt"); err == nil {
		_, _ = wf.Write([]byte("bad"))
		_ = wf.Close()
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("SFTP 越界写入了父目录")
	}
	// 盘符/ADS 冒号段被拒绝
	if _, err := sc.Stat("C:/Windows/win.ini"); err == nil {
		t.Error("盘符路径应被拒绝")
	}
}

func TestSSHShell(t *testing.T) {
	root := t.TempDir()
	_, addr, _ := startTestSSH(t, root, nil)
	client, err := dialSSHTest(t, addr, "tester", ssh.Password("secret"))
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.RequestPty("xterm", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatalf("pty-req 失败: %v", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatalf("启动 shell 失败: %v", err)
	}

	var mu sync.Mutex
	var buf bytes.Buffer
	go func() {
		b := make([]byte, 1024)
		for {
			n, rerr := stdout.Read(b)
			if n > 0 {
				mu.Lock()
				buf.Write(b[:n])
				mu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	snapshot := func() string {
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}

	if _, err := stdin.Write([]byte("echo ssh-shell-ok\r")); err != nil {
		t.Fatalf("写入命令失败: %v", err)
	}
	deadline := time.Now().Add(6 * time.Second)
	ok := false
	for time.Now().Before(deadline) {
		// 回显 + 命令输出 至少出现两次
		if strings.Count(snapshot(), "ssh-shell-ok") >= 2 {
			ok = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("shell 未返回预期输出: %q", snapshot())
	}

	if _, err := stdin.Write([]byte("exit\r")); err != nil {
		t.Fatalf("写入 exit 失败: %v", err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- sess.Wait() }()
	select {
	case <-waitCh:
	case <-time.After(6 * time.Second):
		t.Fatal("shell 退出超时")
	}
}

func TestSSHStopClosesClients(t *testing.T) {
	root := t.TempDir()
	m, addr, cfg := startTestSSH(t, root, nil)
	client, err := dialSSHTest(t, addr, "tester", ssh.Password("secret"))
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if err := m.Stop(cfg.ID); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	waitCh := make(chan struct{})
	go func() {
		_ = client.Wait()
		close(waitCh)
	}()
	select {
	case <-waitCh:
	case <-time.After(5 * time.Second):
		t.Fatal("停止服务器后已有客户端连接未被关闭")
	}
}
