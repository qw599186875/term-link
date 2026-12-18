//go:build !windows

// 非 Windows 平台占位: 会话浏览器当前仅支持 Windows 系统浏览器窗口。
package browserx

import (
	"errors"
	"os/exec"
)

// findBrowser 非 Windows 暂不支持。
func findBrowser() (string, string, error) {
	return "", "", errors.New("当前系统暂不支持会话浏览器(仅 Windows 支持系统浏览器窗口)")
}

// startBrowser 非 Windows 暂不支持。
func startBrowser(string, string, int) (*exec.Cmd, error) {
	return nil, errors.New("当前系统暂不支持会话浏览器(仅 Windows 支持系统浏览器窗口)")
}
