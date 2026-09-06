package crypto

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
)

// BootID 返回当前系统启动标识(每次开机变化, 用于「每次开机首次」主密码提示策略)。
// 平台分支尽量最小依赖: Windows 用 kernel32.GetTickCount64, Linux 读 /proc/uptime,
// macOS 调用 sysctl kern.boottime 提取秒数字段; 其余平台返回 "unknown"。
func BootID() string {
	switch runtime.GOOS {
	case "windows":
		return bootIDWindows()
	case "linux":
		return bootIDLinux()
	case "darwin":
		return bootIDDarwin()
	default:
		return "unknown"
	}
}

func bootIDWindows() string {
	h, err := syscall.LoadDLL("kernel32.dll")
	if err != nil {
		return "win-err"
	}
	proc, err := h.FindProc("GetTickCount64")
	if err != nil {
		return "win-err"
	}
	r, _, _ := proc.Call()
	// ms since boot
	return fmt.Sprintf("win-%d", uint64(r))
}

func bootIDLinux() string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "linux-err"
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "linux-err"
	}
	// uptime 浮点秒; 重启后会回落到 0 起算
	return fmt.Sprintf("linux-%s", fields[0])
}

func bootIDDarwin() string {
	out, err := exec.Command("sysctl", "-n", "kern.boottime").Output()
	if err != nil {
		return "darwin-err"
	}
	s := strings.TrimSpace(string(out))
	idx := strings.IndexAny(s, "0123456789")
	if idx < 0 {
		return "darwin-err"
	}
	// 取从首个数字起一段, 作为一次开机的标识
	return fmt.Sprintf("darwin-%s", s[idx:])
}