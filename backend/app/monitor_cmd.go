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

// MonitorServiceAction 对远端 systemd 服务执行运维动作(通常需 root)。
// 支持: start/stop/restart/reload(运行控制), enable/disable(开机自启开关), status(查看状态文本)。
// status 返回原始 systemctl status 输出, 供前端弹层等宽展示。
func (a *App) MonitorServiceAction(connectionID, action, unit string) (string, error) {
	unit = strings.TrimSuffix(unit, ".service")
	switch action {
	case "start", "stop", "restart", "reload", "enable", "disable":
	default:
		return "", errors.New("不支持的操作: " + action)
	}
	if a.ssh == nil {
		return "", errNoService
	}
	return a.ssh.ExecOutput(connectionID, "systemctl "+action+" "+unit+".service")
}

// MonitorServiceStatus 查看远端 systemd 服务状态文本(独立动作, 便于前端复用)。
func (a *App) MonitorServiceStatus(connectionID, unit string) (string, error) {
	unit = strings.TrimSuffix(unit, ".service")
	if a.ssh == nil {
		return "", errNoService
	}
	return a.ssh.ExecOutput(connectionID, "systemctl status "+unit+".service --no-pager -l 2>&1")
}
