//go:build !windows

package rdpx

import "errors"

// Launch 非 Windows 平台占位。
func Launch(req Request) error {
	return errors.New("RDP 仅支持 Windows(mstsc)")
}

// ClearCredential 非 Windows 平台占位。
func ClearCredential(host string) error { return nil }
