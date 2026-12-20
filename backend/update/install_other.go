//go:build !windows

package update

import "errors"

// LaunchInstaller 非 Windows 平台暂不支持自动拉起安装程序。
func LaunchInstaller(_ string) error {
	return errors.New("自动安装仅支持 Windows")
}
