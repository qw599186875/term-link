package app

import (
	"errors"

	"termlink/backend/model"
)

// ---- 隧道运行时(CRUD 见 trees.go) ----

var errTunnelNotFound = errors.New("隧道不存在")

// TunnelStart 启动隧道(按 id 从存储取配置)。
func (a *App) TunnelStart(id string) error {
	t, ok := findTunnel(a.store.Tunnels(), id)
	if !ok {
		return errTunnelNotFound
	}
	return a.tunnels.Start(t)
}

// TunnelStop 停止隧道。
func (a *App) TunnelStop(id string) error {
	return a.tunnels.Stop(id)
}

// TunnelStartAll 启动全部配置中的自动/手动启用的隧道。
func (a *App) TunnelStartAll() {
	for _, t := range a.store.Tunnels() {
		_ = a.tunnels.Start(t)
	}
}

// TunnelStopAll 停止全部隧道。
func (a *App) TunnelStopAll() {
	a.tunnels.StopAll()
}

// TunnelStates 全部隧道的运行状态(供轮询/刷新 UI)。
func (a *App) TunnelStates() []model.TunnelRunState {
	return a.tunnels.States()
}

func findTunnel(list []model.TunnelConfig, id string) (model.TunnelConfig, bool) {
	for _, t := range list {
		if t.ID == id {
			return t, true
		}
	}
	return model.TunnelConfig{}, false
}
