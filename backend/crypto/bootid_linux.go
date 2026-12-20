//go:build linux

package crypto

import (
	"fmt"
	"os"
	"strings"
)

// BootID 返回当前系统启动标识(每次开机变化, 用于「每次开机首次」主密码提示策略)。
// Linux 读 /proc/uptime 的首个字段(开机秒数, 重启后从 0 重新累计)作为启动标识。
func BootID() string {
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
