package app

import (
	"fmt"
	"log/slog"
	"strings"

	"termlink/backend/model"
	"termlink/backend/store"
	"termlink/backend/tunnelx"
)

// ---- Commands(命令库) ----

func (a *App) CommandList() ([]model.Command, error) { return a.store.Commands(), nil }
func (a *App) CommandAdd(v model.Command) error      { return a.store.AddCommand(v) }
func (a *App) CommandUpdate(v model.Command) error   { return a.store.UpdateCommand(v) }

func (a *App) CommandDelete(id string) error {
	return a.store.MoveCommandToTrash(id)
}

func (a *App) CommandFolders() ([]string, error)  { return a.store.CommandFolders(), nil }
func (a *App) CommandFolderAdd(path string) error { return a.store.AddCommandFolder(path) }
func (a *App) CommandFolderRename(oldPath, newPath string) error {
	return a.store.RenameCommandFolder(oldPath, newPath)
}
func (a *App) CommandFolderDelete(path string) error {
	return a.store.MoveCommandFolderToTrash(path)
}

// ---- Macros ----

func (a *App) MacroList() ([]model.MacroRecord, error) { return a.store.Macros(), nil }
func (a *App) MacroAdd(v model.MacroRecord) error      { return a.store.AddMacro(v) }
func (a *App) MacroUpdate(v model.MacroRecord) error   { return a.store.UpdateMacro(v) }

func (a *App) MacroDelete(id string) error {
	return a.store.MoveMacroToTrash(id)
}

func (a *App) MacroFolders() ([]string, error)  { return a.store.MacroFolders(), nil }
func (a *App) MacroFolderAdd(path string) error { return a.store.AddMacroFolder(path) }
func (a *App) MacroFolderRename(oldPath, newPath string) error {
	return a.store.RenameMacroFolder(oldPath, newPath)
}
func (a *App) MacroFolderDelete(path string) error { return a.store.MoveMacroFolderToTrash(path) }

// ---- Notes ----

func (a *App) NoteList() ([]model.NoteRecord, error) { return a.store.Notes(), nil }
func (a *App) NoteAdd(v model.NoteRecord) error      { return a.store.AddNote(v) }
func (a *App) NoteUpdate(v model.NoteRecord) error   { return a.store.UpdateNote(v) }
func (a *App) NoteSaveAll(list []model.NoteRecord) error {
	return a.store.SaveNotes(list)
}

func (a *App) NoteDelete(id string) error {
	return a.store.MoveNoteToTrash(id)
}

func (a *App) NoteFolders() ([]string, error)  { return a.store.NoteFolders(), nil }
func (a *App) NoteFolderAdd(path string) error { return a.store.AddNoteFolder(path) }
func (a *App) NoteFolderRename(oldPath, newPath string) error {
	return a.store.RenameNoteFolder(oldPath, newPath)
}
func (a *App) NoteFolderDelete(path string) error { return a.store.MoveNoteFolderToTrash(path) }

// ---- Favorites ----

func (a *App) FavoriteList() ([]model.Favorite, error) { return a.store.Favorites(), nil }
func (a *App) FavoriteAdd(v model.Favorite) error      { return a.store.AddFavorite(v) }
func (a *App) FavoriteRemove(id string) error          { return a.store.RemoveFavorite(id) }
func (a *App) FavoriteRemoveByRef(kind string, refID string) error {
	return a.store.RemoveFavoriteByRef(kind, refID)
}
func (a *App) FavoriteReorder(ids []string) error {
	return a.store.ReorderFavorites(ids)
}

// ---- Tunnels(CRUD; 启停见 M8) ----

func (a *App) TunnelList() ([]model.TunnelConfig, error) { return a.store.Tunnels(), nil }
func (a *App) TunnelAdd(v model.TunnelConfig) error {
	if err := tunnelx.ValidateForwardMode(v.ForwardMode); err != nil {
		return err
	}
	if err := tunnelx.ValidateRules(v.ProxyRules); err != nil {
		return err
	}
	return a.store.AddTunnel(v)
}
func (a *App) TunnelUpdate(v model.TunnelConfig) error {
	if err := tunnelx.ValidateForwardMode(v.ForwardMode); err != nil {
		return err
	}
	if err := tunnelx.ValidateRules(v.ProxyRules); err != nil {
		return err
	}
	if err := a.store.UpdateTunnel(v); err != nil {
		return err
	}
	// 运行中的 dynamic 隧道规则热生效; 非热字段由状态里的 NeedsRestart 提示重启。
	a.tunnels.UpdateConfig(v)
	return nil
}
func (a *App) TunnelDelete(id string) error {
	// 运行中的隧道先停止, 避免删除配置后后台仍残留监听/连接。
	if a.tunnels != nil && a.tunnels.IsRunning(id) {
		if err := a.tunnels.Stop(id); err != nil {
			slog.Warn("app: 删除隧道前停止失败", "id", id, "err", err)
		}
	}
	if err := a.store.DeleteTunnel(id); err != nil {
		return err
	}
	a.tunnels.Forget(id)
	return nil
}

// TunnelDuplicate 复制一条隧道配置(新 ID、名称自动追加「(副本)」), 不自动启动。
func (a *App) TunnelDuplicate(id string) (model.TunnelConfig, error) {
	list := a.store.Tunnels()
	src, ok := findTunnel(list, id)
	if !ok {
		return model.TunnelConfig{}, errTunnelNotFound
	}
	names := make(map[string]bool, len(list))
	maxSort := uint32(0)
	for _, t := range list {
		names[t.Name] = true
		if t.SortOrder > maxSort {
			maxSort = t.SortOrder
		}
	}
	base := strings.TrimSpace(src.Name)
	if base == "" {
		base = "隧道"
	}
	name := base + " (副本)"
	for n := 2; names[name]; n++ {
		name = fmt.Sprintf("%s (副本 %d)", base, n)
	}
	cp := src
	cp.ID = store.NewID()
	cp.Name = name
	cp.Active = false
	cp.SortOrder = maxSort + 1
	now := model.NowISO()
	cp.CreatedAt = now
	cp.UpdatedAt = now
	// 深拷贝规则列表并为规则生成新 ID, 避免与原隧道共用引用。
	if len(src.ProxyRules) > 0 {
		cp.ProxyRules = make([]model.ProxyRule, len(src.ProxyRules))
		for i, r := range src.ProxyRules {
			r.ID = store.NewID()
			cp.ProxyRules[i] = r
		}
	}
	if err := a.store.AddTunnel(cp); err != nil {
		return model.TunnelConfig{}, err
	}
	return cp, nil
}

func (a *App) TunnelReorder(ids []string) error { return a.store.ReorderTunnels(ids) }

// ---- Servers(CRUD; 启停见 M9) ----

func (a *App) ServerList() ([]model.ServerConfig, error) { return a.store.Servers(), nil }
func (a *App) ServerSave(v model.ServerConfig) error     { return a.store.SaveServer(v) }

// ---- Transfer History(队列管理见 M6) ----

func (a *App) TransferHistoryList() ([]model.TransferHistoryEntry, error) {
	return a.store.TransferHistory(), nil
}
func (a *App) TransferHistoryClear() error { return a.store.ClearTransferHistory() }

// ---- 全量导入导出 ----

func (a *App) ExportAllData() (string, error) { return a.store.ExportAllData() }
func (a *App) ImportAllData(text string) error {
	return a.store.ImportAllData(text)
}
