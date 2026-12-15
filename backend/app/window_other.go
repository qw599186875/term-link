//go:build !windows

package app

import "errors"

// StartWindowDrag 非 Windows 平台占位。
func (a *App) StartWindowDrag() error {
	return errors.New("窗口拖动仅在 Windows 支持")
}

// focusWindowByTitle 非 Windows 平台占位。
func focusWindowByTitle(string) {}
