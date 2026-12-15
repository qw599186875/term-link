//go:build windows

package editorwin

import "golang.org/x/sys/windows"

// waitProcessExit 阻塞直到指定进程退出; 进程不存在或打开失败时立即返回。
// Windows 下通过 OpenProcess(SYNCHRONIZE) + WaitForSingleObject 精确感知退出,
// 不依赖轮询 HTTP, 主窗口正常关闭或被强制结束都能及时触发。
func waitProcessExit(pid int) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, windows.INFINITE)
}
