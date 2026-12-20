//go:build !windows

package pluginx

import (
	"os/exec"
	"syscall"
)

// configurePluginCmd 非 Windows 下独立进程组, 便于结束整棵进程树。
func configurePluginCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// configurePluginOutput 通过显式管道传输出入(非 Windows 无额外配置)。
func configurePluginOutput(_ *exec.Cmd) {}

// killPluginTree 结束整个进程组。
func killPluginTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
