package app

import (
	"errors"
)

// ---- 内置服务器运行时(CRUD 见 trees.go) ----

// ServerStart 启动内置服务器(从存储取配置; 已运行返回错误)。
func (a *App) ServerStart(id string) error {
	list := a.store.Servers()
	for _, s := range list {
		if s.ID == id {
			return a.servers.Start(s)
		}
	}
	return errors.New("服务器不存在")
}

// ServerStop 停止内置服务器。
func (a *App) ServerStop(id string) error {
	return a.servers.Stop(id)
}

// ServerStopAll 停止全部内置服务器。
func (a *App) ServerStopAll() {
	for _, id := range a.servers.RunningIDs() {
		_ = a.servers.Stop(id)
	}
}

// ServerRunning 运行中的服务器 id。
func (a *App) ServerRunning() []string {
	return a.servers.RunningIDs()
}

// ServerLogs 服务器近期日志。
func (a *App) ServerLogs(id string) []string {
	return a.servers.Logs(id)
}
