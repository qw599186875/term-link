//go:build windows

package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// LaunchInstaller 拉起已下载的安装程序(Windows)。
// 使用 cmd 延迟约 2 秒再启动安装包, 给当前进程退出与文件解锁留出时间;
// 子进程脱离当前进程生命周期, 主程序退出后仍会继续拉起安装界面。
func LaunchInstaller(installerPath string) error {
	path := strings.TrimSpace(installerPath)
	if path == "" {
		return errors.New("安装包路径为空")
	}
	if !strings.HasSuffix(strings.ToLower(path), ".exe") {
		return errors.New("更新包不是可执行安装程序")
	}
	if strings.ContainsAny(path, "\"&|<>^%") {
		return errors.New("安装包路径包含非法字符")
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("安装包不存在或不可访问: %w", err)
	}
	// ping 用于延时(cmd 自带 timeout 在无控制台时可能报重定向错误)。
	cmd := exec.Command("cmd.exe", "/C", fmt.Sprintf(`ping -n 3 127.0.0.1 >nul & start "" "%s"`, path))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动安装程序失败: %w", err)
	}
	// 回收句柄, 不阻塞等待安装程序结束。
	go func() { _ = cmd.Wait() }()
	return nil
}
