package app

import (
	"termlink/backend/rdpx"
)

// RdpConnect 启动 Windows 远程桌面(mstsc + cmdkey)。
func (a *App) RdpConnect(id string, req rdpx.Request) error {
	return rdpx.Launch(req)
}

// RdpDisconnect 清除该主机的 cmdkey 凭据(外部窗口由用户关闭)。
func (a *App) RdpDisconnect(host string) error {
	return rdpx.ClearCredential(host)
}
