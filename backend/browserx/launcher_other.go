//go:build !windows

// 非 Windows 平台占位: 会话浏览器当前仅支持 Windows 系统浏览器窗口。
package browserx

import (
	"errors"
	"os/exec"

	"termlink/backend/model"
)

// findBrowser 非 Windows 暂不支持。
func findBrowser(Choice) (string, string, error) {
	return "", "", errors.New("当前系统暂不支持会话浏览器(仅 Windows 支持系统浏览器窗口)")
}

// DetectBrowser 非 Windows 暂不支持探测。
func DetectBrowser(string, string) model.BrowserDetectResult {
	return model.BrowserDetectResult{Message: "当前系统暂不支持会话浏览器(仅 Windows 支持系统浏览器窗口)"}
}

// isProcessRunning 非 Windows 无需拦截, 始终返回未运行。
func isProcessRunning(string) bool { return false }

// startBrowser 非 Windows 暂不支持。
func startBrowser(string, string, int, bool) (*exec.Cmd, error) {
	return nil, errors.New("当前系统暂不支持会话浏览器(仅 Windows 支持系统浏览器窗口)")
}
