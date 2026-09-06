package app

import (
	"errors"
	"strings"

	"termlink/backend/model"
	"termlink/backend/monitor"
)

// MonitorSample 对活跃 SSH 连接执行一次监控采样。
func (a *App) MonitorSample(sessionID string, connectionID string) (*model.MonitorSnapshot, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	return monitor.New(a.ssh).Sample(sessionID, connectionID)
}

// MonitorServiceAction 对远端 systemd 服务执行 start/stop/restart(通常需 root)。
func (a *App) MonitorServiceAction(connectionID, action, unit string) (string, error) {
	unit = strings.TrimSuffix(unit, ".service")
	switch action {
	case "start", "stop", "restart", "reload":
	default:
		return "", errors.New("不支持的操作: " + action)
	}
	if a.ssh == nil {
		return "", errNoService
	}
	return a.ssh.ExecOutput(connectionID, "systemctl "+action+" "+unit+".service")
}
