package app

import (
	"log/slog"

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

// DockerAction 对远端容器执行 start/stop/restart/pause/unpause(前端已二次确认)。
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

// DockerImages 列出远端镜像(只读)。
func (a *App) DockerImages(connectionID string) (*model.DockerImagesResult, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	return dockerx.New(a.ssh).Images(connectionID)
}

// DockerImageInspect 查看镜像关键信息(只读文本)。
func (a *App) DockerImageInspect(connectionID, ref string) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	return dockerx.New(a.ssh).ImageInspect(connectionID, ref)
}

// DockerImageInspectRaw 查看镜像原始 inspect JSON 文本(只读, 前端格式化高亮展示)。
func (a *App) DockerImageInspectRaw(connectionID, ref string) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	return dockerx.New(a.ssh).ImageInspectRaw(connectionID, ref)
}

// DockerContainerInspect 查看容器原始 inspect JSON 文本(只读, 前端格式化高亮展示)。
func (a *App) DockerContainerInspect(connectionID, containerID string) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	return dockerx.New(a.ssh).ContainerInspect(connectionID, containerID)
}

// DockerRemoveImage 删除镜像(前端已二次确认)。
func (a *App) DockerRemoveImage(connectionID, ref string) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	return dockerx.New(a.ssh).RemoveImage(connectionID, ref)
}

// DockerExec 在容器内执行命令(前端已二次确认; 默认 30s 超时, stdout/stderr 合并返回)。
func (a *App) DockerExec(connectionID, containerID, shell, command string, timeoutSec int) (*model.DockerExecResult, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	// 执行命令本身不做日志落盘, 仅记录容器与耗时等元信息
	res, err := dockerx.New(a.ssh).Exec(connectionID, containerID, shell, command, timeoutSec)
	if err != nil {
		slog.Warn("docker exec", "conn", connectionID, "container", containerID, "err", err.Error())
		return nil, err
	}
	slog.Info("docker exec", "conn", connectionID, "container", containerID, "exit", res.ExitCode, "timedOut", res.TimedOut)
	return res, nil
}
