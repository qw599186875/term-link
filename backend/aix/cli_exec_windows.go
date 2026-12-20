//go:build windows

package aix

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
)

// cliExecutableExts Windows 下可执行文件的候选扩展名(按优先级)。
func cliExecutableExts() []string {
	return []string{".exe", ".cmd", ".bat", ".com"}
}

// configureCLIProcess 隐藏控制台窗口并让子进程独立启动(避免每次调用闪黑框)。
func configureCLIProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

// killCLIProcess 结束整棵进程树(cmd.exe/npm 包装脚本会派生子进程, 只杀父进程会残留 node 进程)。
func killCLIProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	_ = cmd.Process.Kill()
}

// runCLIProcess 启动并等待子进程; ctx 取消或超时时结束整棵进程树。
func runCLIProcess(ctx context.Context, cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killCLIProcess(cmd)
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	return err
}
