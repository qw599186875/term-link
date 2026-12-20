//go:build !windows

package aix

import (
	"context"
	"os/exec"
	"syscall"
)

// cliExecutableExts 非 Windows 下无扩展名可执行文件。
func cliExecutableExts() []string {
	return nil
}

// configureCLIProcess 让子进程独立进程组, 便于取消时结束整棵进程树。
func configureCLIProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killCLIProcess 结束整个进程组。
func killCLIProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}

// runCLIProcess 启动并等待子进程; ctx 取消或超时时结束整个进程组。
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
