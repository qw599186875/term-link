package app

import (
	"termlink/backend/dockerx"
	"termlink/backend/model"
)

// DockerList 列出远端容器(只读); docker 不可用时返回 Available=false 与原因。
func (a *App) DockerList(connectionID string) (*model.DockerListResult, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	return dockerx.New(a.ssh).List(connectionID)
}

// DockerAction 对远端容器执行 start/stop/restart(前端已二次确认)。
func (a *App) DockerAction(connectionID, action, containerID string) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	return dockerx.New(a.ssh).Action(connectionID, action, containerID)
}

// DockerLogs 读取容器最近 tail 行日志(只读)。
func (a *App) DockerLogs(connectionID, containerID string, tail int) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	return dockerx.New(a.ssh).Logs(connectionID, containerID, tail)
}
