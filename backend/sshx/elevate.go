// SSH 提权: sudo 覆盖终端/监控/SFTP; su 仅终端(无 tty 时无法读取密码)。
// 密码一律经 stdin 传入, 不出现在命令行与进程参数中。
package sshx

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// copyElevation 在建立连接时复制前端下发的提权配置。
func copyElevation(h *ConnHandle, req ConnectRequest) {
	if !req.ElevateEnabled {
		return
	}
	mode := strings.TrimSpace(req.ElevateMode)
	if mode != modeSudo && mode != modeSu {
		return
	}
	h.elevMode = mode
	h.elevUser = strings.TrimSpace(req.ElevateUser)
	h.elevPassword = req.ElevatePassword
	h.elevTerminal = req.ElevateTerminal
	h.elevMonitor = req.ElevateMonitor
	h.elevSftp = req.ElevateSftp
}

// sudoFlags 根据是否设置密码选择 -S(读 stdin) 或 -n(免密)。
func sudoFlags(password string) string {
	if password == "" {
		return "-n -p ''"
	}
	return "-S -p ''"
}

// sudoCommand 包装一条待 sudo 执行的 shell 命令。
func sudoCommand(password, command string) string {
	return "sudo " + sudoFlags(password) + " sh -c " + shellQuote(command)
}

// execSudoOutput 在指定连接上执行命令, elevated 且当前会话为 sudo 模式时自动提权。
// 返回值同时包含 stdout+stderr, 便于把远端错误原样展示给用户。
// strict=true 时非零退出码返回错误(错误信息优先取远端输出)。
func (m *ConnManager) execSudoOutput(h *ConnHandle, command string, elevated bool, strict bool) (string, error) {
	h.mu.Lock()
	client := h.client
	h.mu.Unlock()
	if client == nil {
		return "", errors.New("sshx: 尚未建立连接")
	}
	cmd := command
	input := ""
	if elevated && h.elevMode == modeSudo {
		cmd = sudoCommand(h.elevPassword, command)
		if h.elevPassword != "" {
			input = h.elevPassword + "\n"
		}
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	sess.Stdin = strings.NewReader(input)
	out, err := sess.CombinedOutput(cmd)
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			if strict {
				return string(out), errors.New(msg)
			}
			return string(out), nil
		}
		return "", fmt.Errorf("sshx exec: %w", err)
	}
	return string(out), nil
}

// ElevateShell 在交互终端就绪后执行提权序列。
// sudo 会先做一次无 PTY 的凭据校验; su 只能发送序列(无 tty 无法校验结果)。
// 返回 ok 表示是否已发送提权; msg 为给用户的提示; err 仅表示写入失败。
func (m *ConnManager) ElevateShell(connID string) (bool, string, error) {
	h := m.get(connID)
	if h == nil {
		return false, "", errors.New("sshx: 连接不存在")
	}
	if h.elevMode == "" || !h.elevTerminal {
		return false, "", nil
	}
	target := h.elevUser
	if target == "" {
		target = "root"
	}
	if err := validateOwnershipToken(target, "提权用户"); err != nil {
		return false, err.Error(), nil
	}
	m.emitProgress(h, "elevate", "开始提权("+h.elevMode+" → "+target+")…", true)
	if h.elevMode == modeSu && h.elevPassword == "" {
		return false, "su 提权需要配置密码", nil
	}
	if h.elevMode == modeSudo {
		// 预校验: 密码错误/无 sudo 权限时直接告知, 避免把密码白写进终端
		if out, err := m.execSudoOutput(h, "true", true, true); err != nil {
			msg := strings.TrimSpace(out)
			if msg == "" {
				msg = err.Error()
			}
			slog.Warn("sshx elevate", "conn", connID, "sudo probe failed", msg)
			m.emitProgress(h, "elevate", "sudo 校验失败: "+msg, false)
			return false, "sudo 校验失败: " + msg, nil
		}
	}

	h.mu.Lock()
	stdin := h.stdin
	h.mu.Unlock()
	if stdin == nil {
		return false, "终端尚未就绪", nil
	}
	write := func(s string) error {
		_, err := stdin.Write([]byte(s))
		return err
	}

	if h.elevMode == modeSudo {
		// 与 su 一致改为观察终端输出: 先关闭回显再启动 sudo, 出现密码提示后才写密码;
		// 失败(密码错误/无 sudo 权限/需要密码)时 Ctrl+C 清理并恢复回显, 避免终端停在无回显等待态。
		watch := h.expectSuPrompt()
		defer h.stopSuPrompt()
		_ = write("stty -echo\n")
		time.Sleep(100 * time.Millisecond)
		var cmd string
		if h.elevPassword == "" {
			// 未配置提权密码: -n 只允许免密 sudo, 需要密码时立即报错
			cmd = "sudo -n -p '' -u " + target + " -i"
		} else {
			// 固定提示文案以带冒号的 password 结尾, notifyOutput 据此识别密码提示
			cmd = "sudo -p '[sudo] password: ' -u " + target + " -i"
		}
		if err := write(cmd + "\n"); err != nil {
			_ = write("stty echo\n")
			return false, "", err
		}
		restore := func() {
			if err := write("stty echo\n"); err != nil {
				slog.Warn("sshx elevate", "conn", connID, "restore echo failed", err)
			}
		}
		// 等待密码提示或失败文案; 返回 (是否出现密码提示, 是否收到失败文案)
		waitSignal := func(timeout time.Duration) (bool, bool) {
			select {
			case <-watch.prompt:
				return true, false
			case <-watch.fail:
				return false, true
			case <-time.After(timeout):
				return false, false
			}
		}
		if h.elevPassword != "" {
			prompted, failed := waitSignal(1500 * time.Millisecond)
			if failed {
				restore()
				return false, "sudo 提权失败: 当前账号无 sudo 权限或目标用户被拒绝", nil
			}
			if prompted {
				if err := write(h.elevPassword + "\n"); err != nil {
					_ = write("\x03")
					restore()
					return false, "", err
				}
				prompted2, failed2 := waitSignal(1500 * time.Millisecond)
				if failed2 || prompted2 {
					// 密码错误会再次提示或输出失败文案: Ctrl+C 结束 sudo, 避免残留提示吞掉后续命令
					_ = write("\x03")
					time.Sleep(120 * time.Millisecond)
					restore()
					if prompted2 {
						return false, "sudo 密码错误: 服务器再次要求输入密码", nil
					}
					return false, "sudo 认证失败: 密码错误或当前账号无 sudo 权限", nil
				}
			}
			// 未出现密码提示(免密 sudo)或已写密码且无失败/再次提示: 视为提权成功
		} else {
			_, failed := waitSignal(1200 * time.Millisecond)
			if failed {
				restore()
				return false, "sudo 需要密码: 当前账号未配置免密 sudo, 请在会话提权设置中填写提权密码, 或改用 su 方式", nil
			}
		}
		restore()
		slog.Info("sshx elevate", "conn", connID, "mode", h.elevMode, "user", target)
		m.emitProgress(h, "elevate", "已通过 sudo 提权到 "+target, true)
		return true, "已通过 sudo 提权到 " + target, nil
	}

	// su: 等 Password 提示后再写密码, 避免固定延时导致密码被原 shell 吞掉或重复提示。
	ok, msg, err := m.elevateBySu(h, target, h.elevPassword)
	if ok {
		slog.Info("sshx elevate", "conn", connID, "mode", h.elevMode, "user", target)
		m.emitProgress(h, "elevate", "已通过 su 提权到 "+target, true)
		return true, "已通过 su 提权到 " + target, nil
	}
	if msg != "" {
		m.emitProgress(h, "elevate", msg, false)
	}
	return false, msg, err
}

// ElevateSu 手动按需执行 su 提权(SSH 面板提权开关调用), 不要求会话预先启用自动提权。
// 仅修改交互终端身份, 不改动连接的自动提权/监控/SFTP 配置。成功时记录操作日志。
func (m *ConnManager) ElevateSu(connID, user, password string) (bool, string, error) {
	h := m.get(connID)
	if h == nil {
		return false, "", errors.New("sshx: 连接不存在")
	}
	target := strings.TrimSpace(user)
	if target == "" {
		target = "root"
	}
	if err := validateOwnershipToken(target, "提权用户"); err != nil {
		return false, err.Error(), nil
	}
	if password == "" {
		return false, "su 提权需要输入目标用户密码", nil
	}
	// 同一连接同一时刻只允许一个提权流程(自动提权或手动提权)
	h.suMu.Lock()
	busy := h.suWait != nil
	h.suMu.Unlock()
	if busy {
		return false, "终端正在执行提权操作, 请稍候再试", nil
	}
	slog.Info("sshx elevate: 开始手动 su 提权", "conn", connID, "user", target)
	m.emitProgress(h, "elevate", "开始手动提权(su → "+target+")…", true)
	ok, msg, err := m.elevateBySu(h, target, password)
	if ok {
		slog.Info("sshx elevate: 手动 su 提权成功", "conn", connID, "user", target)
		m.emitProgress(h, "elevate", "已通过 su 提权到 "+target, true)
		return true, "已通过 su 提权到 " + target, nil
	}
	if msg != "" {
		slog.Warn("sshx elevate: 手动 su 提权失败", "conn", connID, "user", target, "msg", msg)
		m.emitProgress(h, "elevate", msg, false)
	}
	return false, msg, err
}

// elevateBySu 在已就绪的交互终端中执行 su 提权序列: 等 Password 提示后再写密码, 避免盲写被原 shell 吞掉。
// 返回 ok 表示切换成功; msg 为失败说明; err 仅表示终端写入失败。
func (m *ConnManager) elevateBySu(h *ConnHandle, target, password string) (bool, string, error) {
	h.mu.Lock()
	stdin := h.stdin
	h.mu.Unlock()
	if stdin == nil {
		return false, "终端尚未就绪", nil
	}
	write := func(s string) error {
		_, err := stdin.Write([]byte(s))
		return err
	}
	watch := h.expectSuPrompt()
	defer h.stopSuPrompt()
	_ = write("stty -echo\n")
	time.Sleep(100 * time.Millisecond)
	if err := write("su - " + target + "\n"); err != nil {
		return false, "", err
	}
	select {
	case <-watch.prompt:
	case <-watch.fail:
		_ = write("stty echo\n")
		return false, "su 切换失败: 目标用户不允许切换或认证被拒绝", nil
	case <-time.After(5 * time.Second):
		// 未等到提示时 su 可能仍在等待密码, 先 Ctrl+C 结束它, 否则后续命令会被当成密码输入。
		_ = write("\x03")
		time.Sleep(120 * time.Millisecond)
		_ = write("stty echo\n")
		return false, "未检测到 su 密码提示(5s), 可能已免密切换或 su 不可用", nil
	}
	if password != "" {
		if err := write(password + "\n"); err != nil {
			return false, "", err
		}
	}
	select {
	case <-watch.prompt:
		// 密码错误后 su 会再次提示; 输入 Ctrl+C 退出 su, 避免恢复回显的文本被当作密码重试。
		_ = write("\x03")
		time.Sleep(120 * time.Millisecond)
		_ = write("stty echo\n")
		return false, "su 密码错误: 终端再次要求输入密码", nil
	case <-watch.fail:
		_ = write("stty echo\n")
		return false, "su 认证失败: 密码错误或目标用户不可切换", nil
	case <-time.After(1200 * time.Millisecond):
	}
	if err := write("stty echo\n"); err != nil {
		slog.Warn("sshx elevate", "conn", h.id, "restore echo failed", err)
	}
	return true, "", nil
}

// suWatch su 提权期间的一次性输出观察信号(由终端输出泵通知)。
type suWatch struct {
	prompt chan struct{}
	fail   chan struct{}
}

// expectSuPrompt 登记本次 su 的输出观察; 同一连接同一时刻只允许一个。
func (h *ConnHandle) expectSuPrompt() *suWatch {
	w := &suWatch{prompt: make(chan struct{}, 1), fail: make(chan struct{}, 1)}
	h.suMu.Lock()
	h.suWait = w
	h.suMu.Unlock()
	return w
}

func (h *ConnHandle) stopSuPrompt() {
	h.suMu.Lock()
	h.suWait = nil
	h.suMu.Unlock()
}

// notifyOutput 观察终端输出: 识别 Password/密码 提示与认证失败文案, 仅通知不修改内容。
// 只匹配带冒号的提示串, 避免普通输出中出现 password 字样时被误判而提前写入密码。
func (h *ConnHandle) notifyOutput(data []byte) {
	h.suMu.Lock()
	w := h.suWait
	h.suMu.Unlock()
	if w == nil {
		return
	}
	if bytes.Contains(data, []byte("assword:")) || bytes.Contains(data, []byte("assword：")) ||
		bytes.Contains(data, []byte("密码:")) || bytes.Contains(data, []byte("密码：")) {
		select {
		case w.prompt <- struct{}{}:
		default:
		}
	}
	// sudo/su 认证失败与参数错误文案(命中任一即视为提权失败)
	failPatterns := [][]byte{
		[]byte("Authentication failure"),
		[]byte("认证失败"),
		[]byte("Sorry, try again"),
		[]byte("incorrect password attempt"),
		[]byte("not in the sudoers"),
		[]byte("a password is required"),
	}
	failed := false
	for _, p := range failPatterns {
		if bytes.Contains(data, p) {
			failed = true
			break
		}
	}
	if failed {
		select {
		case w.fail <- struct{}{}:
		default:
		}
	}
}

// RunRemote 执行一次性远端命令(递归 chmod/chown、快速删除等), 带 120s 超时。
// elevated 且会话为 sudo 模式时自动提权; 非零退出码返回 stderr 文本。
func (m *ConnManager) RunRemote(connID, command string, elevated bool) (string, error) {
	h := m.get(connID)
	if h == nil {
		return "", errors.New("sshx: 连接不存在")
	}
	h.mu.Lock()
	client := h.client
	h.mu.Unlock()
	if client == nil {
		return "", errors.New("sshx: 尚未建立连接")
	}

	cmd := command
	input := ""
	if elevated && h.elevMode == modeSudo {
		cmd = sudoCommand(h.elevPassword, command)
		if h.elevPassword != "" {
			input = h.elevPassword + "\n"
		}
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	sess.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	sess.Stderr = &stderr

	type result struct {
		out string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := sess.Output(cmd)
		ch <- result{out: string(out), err: err}
	}()

	select {
	case r := <-ch:
		_ = sess.Close()
		if r.err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = r.err.Error()
			}
			return r.out, errors.New(msg)
		}
		return r.out, nil
	case <-time.After(120 * time.Second):
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
		return "", errors.New("远端命令执行超时(120s)")
	}
}

// ElevationState 返回连接的提权配置状态: mode(sudo/su/空)与监控提权开关。
// 供服务配置编辑等功能判断当前连接是否具备 root 权限(不改变提权配置)。
func (m *ConnManager) ElevationState(connID string) (string, bool) {
	h := m.get(connID)
	if h == nil {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.elevMode, h.elevMonitor
}

// ElevateMonitorCommand 按连接的监控提权配置包装一条流式会话命令:
// 启用 sudo 监控提权时返回 sudo 包装后的命令, 以及需预先写入 stdin 的密码行(含换行);
// 未启用时原样返回命令与空前缀。供 docker 交互终端/实时日志等无法使用一次性 exec 的场景复用。
func (m *ConnManager) ElevateMonitorCommand(connID, command string) (string, string) {
	h := m.get(connID)
	if h == nil {
		return command, ""
	}
	h.mu.Lock()
	mode, enabled, password := h.elevMode, h.elevMonitor, h.elevPassword
	h.mu.Unlock()
	if enabled && mode == modeSudo {
		prefix := ""
		if password != "" {
			prefix = password + "\n"
		}
		return sudoCommand(password, command), prefix
	}
	return command, ""
}

// SftpElevationError 返回提权 SFTP 启动失败原因(空串表示未失败/未启用)。
func (m *ConnManager) SftpElevationError(connID string) string {
	h := m.get(connID)
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sftpElevErr
}
