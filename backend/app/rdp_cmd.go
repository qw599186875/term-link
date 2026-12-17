package app

import (
	"strings"

	"termlink/backend/rdpx"
)

// RdpConnect 启动 Windows 远程桌面(mstsc + cmdkey)。
// 有会话 id 时由后端补齐密码(含全局凭据引用)与 extra["rdp"] 参数, 前端只需传最小请求;
// 临时目标(快速连接)无会话记录时按传入的 req 直接启动。
func (a *App) RdpConnect(id string, req rdpx.Request) error {
	if strings.TrimSpace(id) != "" {
		if conn, err := a.resolveSessionConn(id); err == nil {
			if req.Host == "" {
				req.Host = conn.Host
			}
			if req.Port == 0 {
				req.Port = int(conn.Port)
			}
			if req.Username == "" {
				req.Username = conn.Username
			}
			if req.Password == "" {
				req.Password = conn.Password
			}
			// 参数以会话 extra["rdp"] 为准(旧会话无该键时按默认值)
			if raw := conn.Extra["rdp"]; strings.TrimSpace(raw) != "" {
				req.Options = rdpx.ParseOptions(raw)
			}
			// 网关单独密码保存在 extraSecrets 中, 不进 extra 明文
			if req.Options.GatewayPassword == "" && conn.Secrets != nil {
				req.Options.GatewayPassword = conn.Secrets["rdpGatewayPassword"]
			}
		}
	}
	return rdpx.Launch(req)
}

// RdpDisconnect 清除该主机的 cmdkey 凭据(外部窗口由用户关闭)。
func (a *App) RdpDisconnect(host string) error {
	return rdpx.ClearCredential(host)
}
