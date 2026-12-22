package app

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"termlink/backend/monitor"
)

// MonitorProcessAction 结束远端进程: action 取 term(温和终止 SIGTERM) 或 kill(强制结束 SIGKILL)。
// 后端会重新查询该 PID 的存在性与保护标记: 系统关键进程一律拒绝, 防止绕过前端置灰。
// 前端已做二次确认, 返回结果文本供界面提示。
func (a *App) MonitorProcessAction(connectionID string, pid uint32, action string) (string, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "term" && action != "kill" {
		return "", errors.New("不支持的进程操作: " + action)
	}
	if pid == 0 {
		return "", errors.New("非法的进程 PID: 0")
	}
	if a.ssh == nil {
		return "", errNoService
	}
	info, found, err := monitor.InspectProcess(a.ssh, connectionID, pid)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("进程 %d 不存在或已退出", pid)
	}
	if info.Protected {
		slog.Warn("monitor: 拒绝结束受保护进程", "conn", connectionID, "pid", pid,
			"name", info.Name, "reason", info.ProtectReason, "action", action)
		return "", fmt.Errorf("禁止操作系统关键进程 %d(%s): %s", pid, info.Name, info.ProtectReason)
	}
	sig, label := "-TERM", "TERM"
	if action == "kill" {
		sig, label = "-KILL", "KILL"
	}
	cmd := fmt.Sprintf("kill %s %d 2>&1", sig, pid)
	out, err := a.ssh.ExecOutputChecked(connectionID, cmd)
	if err != nil {
		out = strings.TrimSpace(out)
		if out == "" {
			out = err.Error()
		}
		slog.Warn("monitor: 结束进程失败", "conn", connectionID, "pid", pid,
			"name", info.Name, "action", action, "err", out)
		return "", wrapPermissionErr(errors.New(out), out)
	}
	slog.Info("monitor: 结束进程", "conn", connectionID, "pid", pid,
		"name", info.Name, "user", info.User, "action", action)
	return fmt.Sprintf("已向进程 %d(%s) 发送 %s 信号", pid, info.Name, label), nil
}
