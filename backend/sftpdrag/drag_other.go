//go:build !windows

package sftpdrag

import "errors"

// startNativeDrag 非 Windows 平台暂不提供原生拖出下载。
func startNativeDrag(_ *Manifest, _ RemoteFS, _ string, _ func(func())) error {
	return errors.New("当前平台暂不支持拖拽下载")
}
