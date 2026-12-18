package app

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/crypto/ssh"

	"termlink/backend/dockerx"
	"termlink/backend/events"
)

// dockerStreamManager 管理 docker exec 交互终端与 docker logs -f 实时日志的流式会话。
// 每个流独占一个 SSH session channel: 复用连接但互不干扰, 关闭时只释放自身;
// 连接断开时底层 client 关闭, 读协程自然收到错误并完成清理。
type dockerStreamManager struct {
	mu      sync.Mutex
	seq     uint64
	items   map[string]*dockerStreamSession
	emitter events.Emitter
}

// dockerStreamSession 单个流式会话(exec 交互终端 / logs 实时日志)。
type dockerStreamSession struct {
	id     string
	kind   string // exec | logs
	sess   *ssh.Session
	stdin  io.WriteCloser
	closed atomic.Bool
}

func newDockerStreamManager(emitter events.Emitter) *dockerStreamManager {
	return &dockerStreamManager{items: make(map[string]*dockerStreamSession), emitter: emitter}
}

// register 登记新会话并生成唯一会话 id。
func (m *dockerStreamManager) register(kind string, sess *ssh.Session, stdin io.WriteCloser) *dockerStreamSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	s := &dockerStreamSession{id: fmt.Sprintf("%s-%d", kind, m.seq), kind: kind, sess: sess, stdin: stdin}
	m.items[s.id] = s
	return s
}

func (m *dockerStreamManager) get(id string) *dockerStreamSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.items[id]
}

func (m *dockerStreamManager) remove(id string) {
	m.mu.Lock()
	delete(m.items, id)
	m.mu.Unlock()
}

// close 主动关闭会话(幂等): 标记为主动关闭后关闭底层 SSH session, 由读协程收尾并移除。
func (m *dockerStreamManager) close(id string) {
	s := m.get(id)
	if s == nil {
		return
	}
	s.closed.Store(true)
	_ = s.sess.Close()
}

// CloseAll 关闭全部流式会话(应用退出时调用)。
func (m *dockerStreamManager) CloseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	list := make([]*dockerStreamSession, 0, len(m.items))
	for _, s := range m.items {
		list = append(list, s)
	}
	m.mu.Unlock()
	for _, s := range list {
		m.close(s.id)
	}
}

func (m *dockerStreamManager) emit(name string, payload any) {
	if m.emitter != nil {
		m.emitter.Emit(name, payload)
	}
}

// dockerShellQuote 单引号转义, 配合标识白名单避免远端 shell 注入。
func dockerShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// normalizeDockerSize 规范化终端尺寸(避免非法行列导致远端 PTY 申请失败)。
func normalizeDockerSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	if cols > 500 {
		cols = 500
	}
	if rows > 300 {
		rows = 300
	}
	return cols, rows
}

// DockerExecOpen 打开容器交互终端: 在已连接的 SSH 通道上执行 `docker exec -it`。
// 返回流会话 id, 输出经 docker-exec-data 事件推送, 输入走 DockerExecWrite。
func (a *App) DockerExecOpen(connectionID, containerID, shell string, cols, rows int) (string, error) {
	if a.ssh == nil || a.dockerStreams == nil {
		return "", errNoService
	}
	if err := dockerx.ValidateContainer(containerID); err != nil {
		return "", err
	}
	shell = strings.TrimSpace(shell)
	if shell == "" {
		shell = "/bin/sh"
	}
	if err := dockerx.ValidateShell(shell); err != nil {
		return "", err
	}
	cols, rows = normalizeDockerSize(cols, rows)
	client, err := a.ssh.Client(connectionID)
	if err != nil {
		return "", err
	}
	cmd := "docker exec -it -e TERM=xterm-256color " + dockerShellQuote(containerID) + " " + dockerShellQuote(shell)
	cmd, prefix := a.ssh.ElevateMonitorCommand(connectionID, cmd)

	sess, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	// 外层 PTY 关闭回显: sudo -S 读密码时不会把密码回显到终端; 交互回显由容器内 PTY 负责。
	modes := ssh.TerminalModes{
		ssh.ECHO:          0,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sess.Close()
		return "", fmt.Errorf("申请远端 PTY 失败: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return "", fmt.Errorf("创建标准输入失败: %w", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return "", fmt.Errorf("创建标准输出失败: %w", err)
	}
	if err := sess.Start(cmd); err != nil {
		_ = sess.Close()
		return "", fmt.Errorf("启动容器终端失败: %w", err)
	}
	// 监控 sudo 提权: 先写入密码行完成提权, 之后 stdin 交给交互终端使用。
	if prefix != "" {
		if _, werr := stdin.Write([]byte(prefix)); werr != nil {
			_ = sess.Close()
			return "", fmt.Errorf("提权认证写入失败: %w", werr)
		}
	}
	s := a.dockerStreams.register("dexec", sess, stdin)
	go a.pumpExec(s, stdout)
	slog.Info("docker exec open", "session", s.id, "conn", connectionID, "container", containerID, "shell", shell)
	return s.id, nil
}

// pumpExec 读取容器交互终端输出并推送事件; 读取结束后等待命令退出并发送退出事件。
func (a *App) pumpExec(s *dockerStreamSession, stdout io.Reader) {
	buf := make([]byte, 8192)
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			payload := append([]byte(nil), buf[:n]...)
			a.dockerStreams.emit(events.DockerExecData, events.DockerStreamDataPayload{SessionID: s.id, Data: payload})
		}
		if rerr != nil {
			break
		}
	}
	status := "exited"
	msg := ""
	exitCode := 0
	werr := s.sess.Wait()
	if s.closed.Load() {
		status = "closed"
		msg = "已断开"
	} else if werr != nil {
		var ee *ssh.ExitError
		if errors.As(werr, &ee) {
			// 远端命令正常结束但退出码非 0(如容器不存在/已停止), 仍按 exited 汇报并携带退出码
			exitCode = ee.ExitStatus()
		} else {
			status = "error"
			msg = werr.Error()
		}
	}
	a.dockerStreams.remove(s.id)
	a.dockerStreams.emit(events.DockerExecExit, events.DockerStreamExitPayload{
		SessionID: s.id, Status: status, ExitCode: exitCode, Message: msg,
	})
	slog.Info("docker exec exit", "session", s.id, "status", status, "exit", exitCode)
}

// DockerExecWrite 向容器交互终端写入输入(前端 base64 编码传入 []byte)。
func (a *App) DockerExecWrite(sessionID string, data []byte) error {
	if a.dockerStreams == nil {
		return errNoService
	}
	s := a.dockerStreams.get(sessionID)
	if s == nil || s.stdin == nil || s.closed.Load() {
		return errors.New("容器终端会话不存在或已结束")
	}
	if len(data) == 0 {
		return nil
	}
	_, err := s.stdin.Write(data)
	return err
}

// DockerExecResize 调整容器交互终端尺寸(窗口变化时由前端调用)。
func (a *App) DockerExecResize(sessionID string, cols, rows int) error {
	if a.dockerStreams == nil {
		return errNoService
	}
	s := a.dockerStreams.get(sessionID)
	if s == nil || s.closed.Load() {
		return errors.New("容器终端会话不存在或已结束")
	}
	cols, rows = normalizeDockerSize(cols, rows)
	return s.sess.WindowChange(rows, cols)
}

// DockerExecClose 关闭容器交互终端(幂等)。
func (a *App) DockerExecClose(sessionID string) error {
	if a.dockerStreams == nil {
		return nil
	}
	a.dockerStreams.close(sessionID)
	return nil
}

// DockerLogsFollow 开始实时跟踪容器日志: `docker logs -f --tail N`。
// 返回流会话 id, 输出经 docker-log-data 事件持续推送; tail 默认 500(范围 1..5000)。
func (a *App) DockerLogsFollow(connectionID, containerID string, tail int) (string, error) {
	if a.ssh == nil || a.dockerStreams == nil {
		return "", errNoService
	}
	if err := dockerx.ValidateContainer(containerID); err != nil {
		return "", err
	}
	if tail <= 0 || tail > 5000 {
		tail = 500
	}
	client, err := a.ssh.Client(connectionID)
	if err != nil {
		return "", err
	}
	cmd := fmt.Sprintf("docker logs -f --tail %d %s", tail, dockerShellQuote(containerID))
	cmd, prefix := a.ssh.ElevateMonitorCommand(connectionID, cmd)

	sess, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return "", fmt.Errorf("创建日志输出通道失败: %w", err)
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		_ = sess.Close()
		return "", fmt.Errorf("创建日志错误通道失败: %w", err)
	}
	// 提权密码需在 Start 前取得 stdin pipe(x/crypto/ssh 要求 Start 前设置好管道)
	var stdin io.WriteCloser
	if prefix != "" {
		stdin, err = sess.StdinPipe()
		if err != nil {
			_ = sess.Close()
			return "", fmt.Errorf("创建标准输入失败: %w", err)
		}
	}
	if err := sess.Start(cmd); err != nil {
		_ = sess.Close()
		return "", fmt.Errorf("启动日志跟踪失败: %w", err)
	}
	if stdin != nil {
		// sudo -S 读取首行密码后关闭 stdin(docker logs 不需要交互输入)
		_, _ = stdin.Write([]byte(prefix))
		_ = stdin.Close()
	}
	s := a.dockerStreams.register("dlogs", sess, nil)
	go a.pumpLogs(s, stdout, stderr)
	slog.Info("docker logs follow", "session", s.id, "conn", connectionID, "container", containerID, "tail", tail)
	return s.id, nil
}

// pumpLogs 并行读取日志 stdout/stderr 并持续推送事件; 两端都结束后收尾并发送结束事件。
func (a *App) pumpLogs(s *dockerStreamSession, stdout, stderr io.Reader) {
	var wg sync.WaitGroup
	pump := func(r io.Reader) {
		defer wg.Done()
		buf := make([]byte, 8192)
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				payload := append([]byte(nil), buf[:n]...)
				a.dockerStreams.emit(events.DockerLogData, events.DockerStreamDataPayload{SessionID: s.id, Data: payload})
			}
			if rerr != nil {
				return
			}
		}
	}
	wg.Add(2)
	go pump(stdout)
	go pump(stderr)
	wg.Wait()

	status := "exited"
	msg := ""
	exitCode := 0
	werr := s.sess.Wait()
	if s.closed.Load() {
		status = "closed"
		msg = "已停止跟踪"
	} else if werr != nil {
		var ee *ssh.ExitError
		if errors.As(werr, &ee) {
			exitCode = ee.ExitStatus()
			// docker logs 对已停止容器仍能读取, 此时正常退出; 退出码非 0 多半为容器/权限错误
			if exitCode != 0 {
				msg = fmt.Sprintf("日志跟踪结束(退出码 %d)", exitCode)
			}
		} else {
			status = "error"
			msg = werr.Error()
		}
	}
	a.dockerStreams.remove(s.id)
	a.dockerStreams.emit(events.DockerLogExit, events.DockerStreamExitPayload{
		SessionID: s.id, Status: status, ExitCode: exitCode, Message: msg,
	})
	slog.Info("docker logs exit", "session", s.id, "status", status, "exit", exitCode)
}

// DockerLogsStop 停止实时日志跟踪(幂等)。
func (a *App) DockerLogsStop(sessionID string) error {
	if a.dockerStreams == nil {
		return nil
	}
	a.dockerStreams.close(sessionID)
	return nil
}
