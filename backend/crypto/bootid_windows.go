//go:build windows

package crypto

import (
	"fmt"
	"syscall"
)

// BootID 返回当前系统启动标识(每次开机变化, 用于「每次开机首次」主密码提示策略)。
// Windows 用 kernel32.GetTickCount64(毫秒数, 重启归零)作为启动标识。
func BootID() string {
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
