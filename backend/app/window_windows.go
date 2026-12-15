//go:build windows

package app

import (
	"errors"
	"syscall"
	"unsafe"
)

var errWindowDragNoWindow = errors.New("未找到窗口句柄")

const (
	wmNCLButtonDown = 0x00A1
	htCaption       = 0x0002
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	procFindWindowW  = user32.NewProc("FindWindowW")
	procReleaseCap   = user32.NewProc("ReleaseCapture")
	procSendMessageW = user32.NewProc("SendMessageW")
)

// StartWindowDrag 将拖动交给 Windows 原生标题栏逻辑(WM_NCLBUTTONDOWN + HTCAPTION)。
func (a *App) StartWindowDrag() error {
	title, err := syscall.UTF16PtrFromString("TermLink")
	if err != nil {
		return err
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(title)))
	if hwnd == 0 {
		return errWindowDragNoWindow
	}
	// 释放鼠标捕获后发送命中测试为“标题栏”的非客户区按下消息, 系统接管拖动
	_, _, _ = procReleaseCap.Call()
	_, _, _ = procSendMessageW.Call(hwnd, wmNCLButtonDown, htCaption, 0)
	return nil
}
