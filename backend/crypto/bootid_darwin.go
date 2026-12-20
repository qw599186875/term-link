//go:build darwin

package crypto

import (
	"fmt"
	"os/exec"
	"strings"
)

// BootID 返回当前系统启动标识(每次开机变化, 用于「每次开机首次」主密码提示策略)。
// macOS 调用 sysctl kern.boottime 提取启动时间戳作为启动标识。
func BootID() string {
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
