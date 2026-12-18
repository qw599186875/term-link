package serversx

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// startSSH 启动内置 SSH/SFTP 服务器:
//   - 密码认证: 用户名/密码匹配配置(默认 admin/admin, 仅本机监听)
//   - 公钥认证: 读取 <Root>/.ssh/authorized_keys(启动时加载, 修改后需重启)
//   - exec 与交互 shell 直连本机 cmd(Windows)/sh(其它平台), shell 为行模式桥接(无 PTY)
//   - subsystem sftp: 以 Root 为根目录的受限文件访问(复用 resolveUnder 防越界)
//
// 每次启动生成临时 ed25519 主机密钥(重启后指纹变化)。
func (m *Manager) startSSH(ctx context.Context, r *runner) error {
	cfg := r.cfg
	root := strings.TrimSpace(cfg.SSHRoot)
	if root == "" {
		root = filepath.Join(os.TempDir(), "termlink-ssh-root")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, ".ssh"), 0o755); err != nil {
		return err
	}

	username := strings.TrimSpace(cfg.SSHUsername)
	if username == "" {
		username = "admin"
	}
	password := cfg.SSHPassword
	allowPassword := cfg.SSHAllowPassword
	allowPubkey := cfg.SSHAllowPubkey
	if !allowPassword && !allowPubkey {
		return errors.New("SSH 服务器至少需要启用密码认证或公钥认证之一")
	}
	if allowPassword && password == "" {
		return errors.New("SSH 密码认证已启用，但未配置密码")
	}
	authorized := loadAuthorizedKeys(filepath.Join(root, ".ssh", "authorized_keys"))
	if allowPubkey && len(authorized) == 0 {
		if !allowPassword {
			return errors.New("SSH 公钥认证已启用，但未找到可用的已授权公钥（请写入 Root/.ssh/authorized_keys）")
		}
		m.addLog(r, "warn", "公钥认证已启用但未找到 Root/.ssh/authorized_keys，公钥登录将被拒绝")
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return err
	}

	serverCfg := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-TermLink",
		MaxAuthTries:  6,
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if !allowPassword {
				return nil, errors.New("密码认证未启用")
			}
			userOK := subtle.ConstantTimeCompare([]byte(c.User()), []byte(username)) == 1
			passOK := subtle.ConstantTimeCompare(pass, []byte(password)) == 1
			if !userOK || !passOK {
				m.addLog(r, "warn", fmt.Sprintf("SSH 密码认证失败: 用户 %q 来自 %s", c.User(), c.RemoteAddr()))
				return nil, errors.New("用户名或密码错误")
			}
			return &ssh.Permissions{}, nil
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if !allowPubkey {
				return nil, errors.New("公钥认证未启用")
			}
			for _, k := range authorized {
				if bytes.Equal(k.Marshal(), key.Marshal()) {
					return &ssh.Permissions{}, nil
				}
			}
			m.addLog(r, "warn", fmt.Sprintf("SSH 公钥认证被拒绝: 用户 %q 来自 %s", c.User(), c.RemoteAddr()))
			return nil, errors.New("公钥未授权")
		},
	}
	serverCfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", hostPort(cfg.SSHBind, cfg.Port))
	if err != nil {
		return err
	}
	var conns sync.Map
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		conns.Range(func(_, v any) bool {
			_ = v.(net.Conn).Close()
			return true
		})
	}()
	authDesc := "无"
	var parts []string
	if allowPassword {
		parts = append(parts, "密码")
	}
	if allowPubkey {
		parts = append(parts, fmt.Sprintf("公钥(%d 个)", len(authorized)))
	}
	if len(parts) > 0 {
		authDesc = strings.Join(parts, "+")
	}
	go func() {
		defer close(r.done)
		m.addLog(r, "info", fmt.Sprintf("SSH 监听: tcp://%s 用户=%s 认证=%s 根目录=%s（临时主机密钥，重启后指纹会变化）",
			ln.Addr(), username, authDesc, root))
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Store(conn, conn)
			go func(c net.Conn) {
				defer conns.Delete(c)
				m.serveSSHConn(ctx, r, serverCfg, c, root)
			}(conn)
		}
	}()
	return nil
}

// loadAuthorizedKeys 读取 authorized_keys(每行一个公钥, 支持选项前缀)。
func loadAuthorizedKeys(path string) []ssh.PublicKey {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var keys []ssh.PublicKey
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			continue
		}
		keys = append(keys, k)
	}
	return keys
}

// serveSSHConn 处理一条 SSH 连接: 握手、认证、会话通道分发。
func (m *Manager) serveSSHConn(ctx context.Context, r *runner, cfg *ssh.ServerConfig, nc net.Conn, root string) {
	defer nc.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		m.addLog(r, "warn", fmt.Sprintf("SSH 连接失败 %s: %v", nc.RemoteAddr(), err))
		return
	}
	user := sconn.User()
	m.addLog(r, "info", fmt.Sprintf("SSH 登录: %s@%s", user, nc.RemoteAddr()))
	defer func() {
		_ = sconn.Close()
		m.addLog(r, "info", fmt.Sprintf("SSH 断开: %s@%s", user, nc.RemoteAddr()))
	}()

	// 连接级请求(如 tcpip-forward/keepalive)一律拒绝; 服务停止时关闭连接。
	go ssh.DiscardRequests(reqs)
	connDone := make(chan struct{})
	defer close(connDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = nc.Close()
		case <-connDone:
		}
	}()

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "仅支持 session 通道")
			continue
		}
		ch, requests, aerr := newCh.Accept()
		if aerr != nil {
			continue
		}
		s := &sshSession{m: m, r: r, ch: ch, root: root, done: make(chan struct{})}
		go s.serve(requests)
	}
}

// sshSession 单个 SSH 会话通道(一个 shell/exec/sftp 任务)。
type sshSession struct {
	m    *Manager
	r    *runner
	ch   ssh.Channel
	root string

	mu        sync.Mutex
	started   bool
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
}

// start 启动会话任务(每个通道只允许一个 shell/exec/subsystem)。
func (s *sshSession) start(task func(ctx context.Context)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return false
	}
	s.started = true
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	go func() {
		defer s.shutdown()
		task(ctx)
	}()
	return true
}

func (s *sshSession) shutdown() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		cancel := s.cancel
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		close(s.done)
		_ = s.ch.Close()
	})
}

func (s *sshSession) sendExit(code int) {
	_, _ = s.ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(code)}))
}

// serve 读取会话请求并分发。
func (s *sshSession) serve(requests <-chan *ssh.Request) {
	defer s.shutdown()
	for {
		select {
		case <-s.done:
			return
		case req, ok := <-requests:
			if !ok {
				return
			}
			s.handleRequest(req)
		}
	}
}

func (s *sshSession) handleRequest(req *ssh.Request) {
	switch req.Type {
	case "pty-req", "env", "window-change", "signal", "eof":
		// PTY 仅记录请求成功(实际桥接为无 PTY 行模式); 窗口变化/信号忽略。
		if req.WantReply {
			_ = req.Reply(true, nil)
		}
	case "shell":
		if !s.start(s.runShell) {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
	case "exec":
		command := sshPayloadString(req.Payload)
		if strings.TrimSpace(command) == "" {
			_ = req.Reply(false, nil)
			return
		}
		if !s.start(func(ctx context.Context) { s.runExec(ctx, command) }) {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
	case "subsystem":
		name := sshPayloadString(req.Payload)
		if name != "sftp" {
			_ = req.Reply(false, nil)
			return
		}
		if !s.start(s.runSFTP) {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
	default:
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
	}
}

// sshPayloadString 解析 ssh 字符串(auth payload 中常见的 uint32 长度 + 数据)。
func sshPayloadString(p []byte) string {
	if len(p) < 4 {
		return ""
	}
	n := int(binary.BigEndian.Uint32(p[:4]))
	if n < 0 || n > len(p)-4 {
		return string(p[4:])
	}
	return string(p[4 : 4+n])
}

// runExec 执行单条命令(直连本机 cmd /C 或 sh -c)。
func (s *sshSession) runExec(ctx context.Context, command string) {
	cmd := shellCommand(ctx, command)
	cmd.Dir = s.root
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_, _ = fmt.Fprintf(s.ch, "打开标准输入失败: %v\r\n", err)
		s.sendExit(1)
		return
	}
	cmd.Stdout = s.ch
	cmd.Stderr = s.ch
	if err := cmd.Start(); err != nil {
		s.m.addLog(s.r, "warn", fmt.Sprintf("SSH exec 启动失败: %v", err))
		_, _ = fmt.Fprintf(s.ch, "执行失败: %v\r\n", err)
		s.sendExit(1)
		return
	}
	go func() {
		_, _ = io.Copy(stdin, s.ch)
		_ = stdin.Close()
	}()
	err = cmd.Wait()
	_ = stdin.Close()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	s.sendExit(code)
}

// runShell 行模式桥接本机 shell(cmd.exe / sh): 本地进程不提供回显与行编辑,
// 由服务端回显输入并按行转发, 因此不支持全屏交互程序(如 vim/top)。
func (s *sshSession) runShell(ctx context.Context) {
	shell := "sh"
	display := "sh"
	if runtime.GOOS == "windows" {
		shell = "cmd.exe"
		display = "cmd.exe"
	}
	cmd := exec.CommandContext(ctx, shell)
	cmd.Dir = s.root
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_, _ = fmt.Fprintf(s.ch, "打开标准输入失败: %v\r\n", err)
		s.sendExit(1)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		s.sendExit(1)
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		s.sendExit(1)
		return
	}
	if err := cmd.Start(); err != nil {
		s.m.addLog(s.r, "warn", fmt.Sprintf("SSH shell 启动失败: %v", err))
		_, _ = fmt.Fprintf(s.ch, "无法启动本机 %s: %v\r\n", display, err)
		s.sendExit(1)
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(s.ch, stdout) }()
	go func() { defer wg.Done(); _, _ = io.Copy(s.ch, stderr) }()
	_, _ = fmt.Fprintf(s.ch, "TermLink 内置 SSH Shell —— 本机 %s 桥接（行模式，无 PTY；exit 退出）\r\n", display)

	// 独立 goroutine 读取客户端输入, 使主循环可以同时感知 shell 进程退出。
	inputCh := make(chan []byte, 8)
	go func() {
		buf := make([]byte, 512)
		for {
			n, rerr := s.ch.Read(buf)
			if n > 0 {
				d := make([]byte, n)
				copy(d, buf[:n])
				select {
				case inputCh <- d:
				case <-ctx.Done():
					return
				}
			}
			if rerr != nil {
				close(inputCh)
				return
			}
		}
	}()
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()

	var line []byte
	prevCR := false
	writeLine := func() {
		if len(line) == 0 {
			_, _ = stdin.Write([]byte("\n"))
			return
		}
		data := make([]byte, 0, len(line)+1)
		data = append(data, line...)
		data = append(data, '\n')
		_, _ = stdin.Write(data)
	}
loop:
	for {
		select {
		case <-waitDone:
			break loop
		case <-ctx.Done():
			break loop
		case data, ok := <-inputCh:
			if !ok {
				break loop
			}
			quit := false
			for _, b := range data {
				switch b {
				case '\r':
					_, _ = s.ch.Write([]byte("\r\n"))
					writeLine()
					line = line[:0]
					prevCR = true
				case '\n':
					if prevCR {
						prevCR = false
						continue
					}
					_, _ = s.ch.Write([]byte("\r\n"))
					writeLine()
					line = line[:0]
				default:
					prevCR = false
					switch {
					case b == 0x7f || b == 0x08:
						if len(line) > 0 {
							_, size := utf8.DecodeLastRune(line)
							if size > 0 {
								line = line[:len(line)-size]
							}
							_, _ = s.ch.Write([]byte("\b \b"))
						}
					case b == 0x03:
						_, _ = s.ch.Write([]byte("^C\r\n"))
						line = line[:0]
					case b == 0x04:
						if len(line) == 0 {
							quit = true
						}
					case b < 0x20 && b != '\t':
						// 其它控制字符忽略
					default:
						line = append(line, b)
						_, _ = s.ch.Write([]byte{b})
					}
				}
				if quit {
					break
				}
			}
			if quit {
				break loop
			}
		}
	}
	_ = stdin.Close()
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		<-waitDone
	}
	wg.Wait()
	s.sendExit(0)
}

// runSFTP 在会话通道上运行 SFTP 子系统(根目录受限)。
func (s *sshSession) runSFTP(ctx context.Context) {
	h := &sftpFS{root: s.root}
	srv := sftp.NewRequestServer(s.ch, sftp.Handlers{
		FileGet:  h,
		FilePut:  h,
		FileCmd:  h,
		FileList: h,
	})
	if err := srv.Serve(); err != nil && ctx.Err() == nil {
		slog.Debug("sftp serve ended", "server", s.r.cfg.ID, "err", err)
	}
	_ = srv.Close()
	s.sendExit(0)
}

// sftpFS 以 root 为根的 SFTP 处理器(路径统一走 resolveUnder, 拒绝越界/盘符/ADS)。
type sftpFS struct {
	root string
}

func (h *sftpFS) full(p string) (string, error) {
	return resolveUnder(h.root, p)
}

// sftpListerAt 实现 sftp.ListerAt。
type sftpListerAt []os.FileInfo

func (l sftpListerAt) ListAt(dst []os.FileInfo, off int64) (int, error) {
	if off >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(dst, l[off:])
	if n < len(dst) {
		return n, io.EOF
	}
	return n, nil
}

func sftpOpenFlags(r *sftp.Request) (int, error) {
	p := r.Pflags()
	var flags int
	switch {
	case p.Read && p.Write:
		flags = os.O_RDWR
	case p.Write:
		flags = os.O_WRONLY
	case p.Read:
		flags = os.O_RDONLY
	default:
		return 0, os.ErrInvalid
	}
	if p.Creat {
		flags |= os.O_CREATE
	}
	if p.Trunc {
		flags |= os.O_TRUNC
	}
	if p.Excl {
		flags |= os.O_EXCL
	}
	// Append 由客户端 offset 控制, 不使用 O_APPEND(与 WriteAt 冲突)。
	return flags, nil
}

func sftpOpenMode(r *sftp.Request) os.FileMode {
	mode := os.FileMode(0o644)
	if r.AttrFlags().Permissions {
		if attrs := r.Attributes(); attrs != nil {
			if m := attrs.FileMode().Perm(); m != 0 {
				mode = m
			}
		}
	}
	return mode
}

func (h *sftpFS) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	fp, err := h.full(r.Filepath)
	if err != nil {
		return nil, err
	}
	return os.Open(fp)
}

func (h *sftpFS) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	fp, err := h.full(r.Filepath)
	if err != nil {
		return nil, err
	}
	flags, err := sftpOpenFlags(r)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(fp, flags, sftpOpenMode(r))
}

func (h *sftpFS) OpenFile(r *sftp.Request) (sftp.WriterAtReaderAt, error) {
	fp, err := h.full(r.Filepath)
	if err != nil {
		return nil, err
	}
	flags, err := sftpOpenFlags(r)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(fp, flags, sftpOpenMode(r))
}

func (h *sftpFS) Filecmd(r *sftp.Request) error {
	switch r.Method {
	case "Setstat":
		fp, err := h.full(r.Filepath)
		if err != nil {
			return err
		}
		af := r.AttrFlags()
		attrs := r.Attributes()
		if af.Size {
			if err := os.Truncate(fp, int64(attrs.Size)); err != nil {
				return err
			}
		}
		if af.Permissions {
			_ = os.Chmod(fp, attrs.FileMode().Perm())
		}
		if af.Acmodtime {
			_ = os.Chtimes(fp, attrs.AccessTime(), attrs.ModTime())
		}
		return nil
	case "Rename", "PosixRename":
		oldPath, err := h.full(r.Filepath)
		if err != nil {
			return err
		}
		newPath, err := h.full(r.Target)
		if err != nil {
			return err
		}
		return os.Rename(oldPath, newPath)
	case "Remove":
		fp, err := h.full(r.Filepath)
		if err != nil {
			return err
		}
		st, err := os.Stat(fp)
		if err != nil {
			return err
		}
		if st.IsDir() {
			return errors.New("目录请使用 Rmdir 删除")
		}
		return os.Remove(fp)
	case "Rmdir":
		fp, err := h.full(r.Filepath)
		if err != nil {
			return err
		}
		return os.Remove(fp)
	case "Mkdir":
		fp, err := h.full(r.Filepath)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o755)
		if r.AttrFlags().Permissions {
			if attrs := r.Attributes(); attrs != nil {
				if m := attrs.FileMode().Perm(); m != 0 {
					mode = m
				}
			}
		}
		return os.Mkdir(fp, mode)
	case "Link":
		oldPath, err := h.full(r.Filepath)
		if err != nil {
			return err
		}
		newPath, err := h.full(r.Target)
		if err != nil {
			return err
		}
		return os.Link(oldPath, newPath)
	case "Symlink":
		return errors.New("内置 SFTP 不支持创建符号链接")
	}
	return errors.New("不支持的 SFTP 操作")
}

func (h *sftpFS) stat(r *sftp.Request, lstat bool) (sftp.ListerAt, error) {
	fp, err := h.full(r.Filepath)
	if err != nil {
		return nil, err
	}
	var info os.FileInfo
	if lstat {
		info, err = os.Lstat(fp)
	} else {
		info, err = os.Stat(fp)
	}
	if err != nil {
		return nil, err
	}
	return sftpListerAt{info}, nil
}

func (h *sftpFS) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	switch r.Method {
	case "List":
		dir, err := h.full(r.Filepath)
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		infos := make([]os.FileInfo, 0, len(entries))
		for _, e := range entries {
			if info, ierr := e.Info(); ierr == nil {
				infos = append(infos, info)
			}
		}
		return sftpListerAt(infos), nil
	case "Stat":
		return h.stat(r, false)
	case "Lstat":
		return h.stat(r, true)
	}
	return nil, errors.New("不支持的 SFTP 查询")
}

func (h *sftpFS) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	return h.stat(r, true)
}

func (h *sftpFS) Readlink(path string) (string, error) {
	return "", errors.New("内置 SFTP 不支持读取符号链接")
}

// RealPath 返回虚拟根内的规范 POSIX 路径(不做符号链接解析)。
func (h *sftpFS) RealPath(p string) (string, error) {
	v := strings.ReplaceAll(p, "\\", "/")
	v = strings.TrimPrefix(v, "/")
	clean := "/" + pathCleanPosix(v)
	return clean, nil
}

// pathCleanPosix 使用 path.Clean 语义(拆出以便避免与 path.go 中的导入重名)。
func pathCleanPosix(v string) string {
	if v == "" {
		return ""
	}
	// 与 path.Clean("/"+v) 等价, 但避免在此文件引入 path 包与 path.go 命名冲突。
	parts := strings.Split(v, "/")
	stack := make([]string, 0, len(parts))
	for _, seg := range parts {
		switch seg {
		case "", ".":
		case "..":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			stack = append(stack, seg)
		}
	}
	return strings.Join(stack, "/")
}
