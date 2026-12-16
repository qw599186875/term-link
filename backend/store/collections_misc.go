package store

import (
	"encoding/json"
	"slices"

	"termlink/backend/model"
)

// ---- Favorites(收藏) ----

func (s *Store) Favorites() []model.Favorite {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.starred)
}

// AddFavorite 添加收藏(按 type+refId 去重; 新条目 sortOrder 追加至末尾)。
func (s *Store) AddFavorite(f model.Favorite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.starred {
		if x.Type == f.Type && x.RefID == f.RefID {
			return nil
		}
	}
	if f.SortOrder == 0 {
		var max uint32
		for _, x := range s.starred {
			if x.SortOrder > max {
				max = x.SortOrder
			}
		}
		f.SortOrder = max + 1
	}
	s.starred = append(s.starred, f)
	return s.saveNamed(StarredFile, s.starred)
}

func (s *Store) RemoveFavorite(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ok bool
	s.starred, ok = removeById(s.starred, id, func(v model.Favorite) string { return v.ID })
	if !ok {
		return nil
	}
	return s.saveNamed(StarredFile, s.starred)
}

// RemoveFavoriteByRef 幂等按 type+refId 清理。
func (s *Store) RemoveFavoriteByRef(kind, refID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := s.starred[:0]
	for _, x := range s.starred {
		if x.Type == kind && x.RefID == refID {
			continue
		}
		keep = append(keep, x)
	}
	if len(keep) == len(s.starred) {
		return nil
	}
	s.starred = keep
	return s.saveNamed(StarredFile, s.starred)
}

// SaveFavorites 整体覆盖写入(用于拖拽重排后落盘)。
func (s *Store) SaveFavorites(list []model.Favorite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starred = list
	return s.saveNamed(StarredFile, s.starred)
}

// ReorderFavorites 按 id 顺序重排并写入连续 sortOrder。
func (s *Store) ReorderFavorites(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	order := make(map[string]int, len(ids))
	for i, id := range ids {
		order[id] = i
	}
	slices.SortFunc(s.starred, func(a, b model.Favorite) int {
		return order[a.ID] - order[b.ID]
	})
	for i := range s.starred {
		s.starred[i].SortOrder = uint32(order[s.starred[i].ID])
	}
	return s.saveNamed(StarredFile, s.starred)
}

// ---- Tunnels ----

func (s *Store) Tunnels() []model.TunnelConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.tunnels)
}

func (s *Store) SaveTunnels(list []model.TunnelConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tunnels = list
	return s.saveNamed(TunnelsFile, s.tunnels)
}

func (s *Store) AddTunnel(t model.TunnelConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tunnels, _ = upsertById(s.tunnels, t, func(v model.TunnelConfig) string { return v.ID })
	return s.saveNamed(TunnelsFile, s.tunnels)
}

func (s *Store) UpdateTunnel(t model.TunnelConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tunnels {
		if s.tunnels[i].ID == t.ID {
			s.tunnels[i] = t
			return s.saveNamed(TunnelsFile, s.tunnels)
		}
	}
	return nil
}

func (s *Store) DeleteTunnel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ok bool
	s.tunnels, ok = removeById(s.tunnels, id, func(v model.TunnelConfig) string { return v.ID })
	if !ok {
		return nil
	}
	return s.saveNamed(TunnelsFile, s.tunnels)
}

// ReorderTunnels 按 id 顺序重排, 并同步 SortOrder 字段。
func (s *Store) ReorderTunnels(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	order := make(map[string]int, len(ids))
	for i, id := range ids {
		order[id] = i
	}
	slices.SortStableFunc(s.tunnels, func(a, b model.TunnelConfig) int {
		ia, oka := order[a.ID]
		ib, okb := order[b.ID]
		switch {
		case oka && okb:
			return ia - ib
		case oka:
			return -1
		case okb:
			return 1
		default:
			return 0
		}
	})
	for i := range s.tunnels {
		s.tunnels[i].SortOrder = uint32(i)
	}
	return s.saveNamed(TunnelsFile, s.tunnels)
}

// ---- Servers(内置服务器) ----

func (s *Store) Servers() []model.ServerConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.servers)
}

// SaveServer 保存单个服务器(按 id upsert)。
func (s *Store) SaveServer(srv model.ServerConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.servers, _ = upsertById(s.servers, srv, func(v model.ServerConfig) string { return v.ID })
	return s.saveNamed(ServersFile, s.servers)
}

// SaveServers 整体保存。
func (s *Store) SaveServers(list []model.ServerConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.servers = list
	return s.saveNamed(ServersFile, s.servers)
}

// ---- Transfer History ----

// TransferHistory 返回传输历史(最新在前)。
func (s *Store) TransferHistory() []model.TransferHistoryEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := slices.Clone(s.transferHistory)
	slices.Reverse(out)
	return out
}

// AppendTransferHistory 追加一条并裁剪至上限。
func (s *Store) AppendTransferHistory(e model.TransferHistoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transferHistory = append(s.transferHistory, e)
	if len(s.transferHistory) > TransferHistoryCap {
		s.transferHistory = append([]model.TransferHistoryEntry(nil),
			s.transferHistory[len(s.transferHistory)-TransferHistoryCap:]...)
	}
	return s.saveNamed(TransferHistoryFile, s.transferHistory)
}

// SaveTransferHistory 整体保存。
func (s *Store) SaveTransferHistory(list []model.TransferHistoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transferHistory = list
	return s.saveNamed(TransferHistoryFile, s.transferHistory)
}

func (s *Store) ClearTransferHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transferHistory = nil
	return s.saveNamed(TransferHistoryFile, s.transferHistory)
}

// ---- 全量导入导出(仅 sessions/folders/settings, 与原版一致) ----

type exportBundle struct {
	Sessions []model.SessionConfig `json:"sessions"`
	Folders  []model.SessionFolder `json:"folders"`
	Settings model.AppSettings     `json:"settings"`
}

// ExportAllData 导出为 JSON 文本。
func (s *Store) ExportAllData() (string, error) {
	bundle := exportBundle{
		Sessions: s.Sessions(),
		Folders:  s.Folders(),
		Settings: s.Settings(),
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ImportAllData 整体替换导入。
func (s *Store) ImportAllData(text string) error {
	var bundle exportBundle
	if err := json.Unmarshal([]byte(text), &bundle); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = bundle.Sessions
	s.folders = bundle.Folders
	if err := s.saveNamed(SessionsFile, s.sessions); err != nil {
		return err
	}
	if err := s.saveNamed(FoldersFile, s.folders); err != nil {
		return err
	}
	if bundle.Settings.Theme == "" {
		bundle.Settings = model.DefaultAppSettings()
	}
	s.settings = bundle.Settings
	return s.saveNamed(SettingsFile, s.settings)
}
