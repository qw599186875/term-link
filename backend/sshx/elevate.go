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
func (m *ConnManager) execSudoOutput(h *ConnHandle, command string, elevated bool) (string, error) {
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
	if err != nil && len(out) == 0 {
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
	if h.elevMode == modeSu && h.elevPassword == "" {
		return false, "su 提权需要配置密码", nil
	}
	if h.elevMode == modeSudo {
		// 预校验: 密码错误/无 sudo 权限时直接告知, 避免把密码白写进终端
		if out, err := m.execSudoOutput(h, "true", true); err != nil {
			msg := strings.TrimSpace(out)
			if msg == "" {
				msg = err.Error()
			}
			slog.Warn("sshx elevate", "conn", connID, "sudo probe failed", msg)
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
	// 先关闭回显再输入密码, 避免密码明文显示; 提权成功/失败后都恢复回显
	if err := write("stty -echo\n"); err != nil {
		return false, "", err
	}
	time.Sleep(120 * time.Millisecond)

	var cmd string
	if h.elevMode == modeSudo {
		flags := sudoFlags(h.elevPassword)
		if target == "" {
			cmd = "sudo " + flags + " -i"
		} else {
			cmd = "sudo " + flags + " -u " + target + " -i"
		}
	} else {
		cmd = "su - " + target
	}
	if err := write(cmd + "\n"); err != nil {
		return false, "", err
	}
	time.Sleep(250 * time.Millisecond)
	if h.elevPassword != "" {
		if err := write(h.elevPassword + "\n"); err != nil {
			return false, "", err
		}
	}
	// 等待密码校验与 shell 切换, 再恢复回显(该行由提权后的 shell 执行)
	time.Sleep(450 * time.Millisecond)
	if err := write("stty echo\n"); err != nil {
		slog.Warn("sshx elevate", "conn", connID, "restore echo failed", err)
	}
	slog.Info("sshx elevate", "conn", connID, "mode", h.elevMode, "user", target)
	if h.elevMode == modeSu {
		return true, "su 提权命令已发送, 无法自动校验结果; 若终端提示密码错误请检查配置", nil
	}
	return true, "已通过 sudo 提权到 " + target, nil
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
