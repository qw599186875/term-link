//go:build windows

package pluginx

import (
	"os/exec"
	"strconv"
	"syscall"
)

// configurePluginCmd Windows 下隐藏控制台窗口并让子进程独立启动。
func configurePluginCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

// configurePluginOutput 通过显式管道传输出入(Windows 无额外配置)。
func configurePluginOutput(_ *exec.Cmd) {}

// killPluginTree 结束整棵进程树(taskkill /T 清理脚本/包装器派生的子进程)。
func killPluginTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	_ = cmd.Process.Kill()
}
