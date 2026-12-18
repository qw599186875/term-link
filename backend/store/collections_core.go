package store

import (
	"slices"
	"strings"

	"termlink/backend/model"
)

// --- Sessions ---

// Sessions 返回会话副本。
func (s *Store) Sessions() []model.SessionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.sessions)
}

// SaveSessions 整体保存会话。
func (s *Store) SaveSessions(list []model.SessionConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = list
	return s.saveNamed(SessionsFile, s.sessions)
}

// AddSession 新增(按 id upsert)。
func (s *Store) AddSession(item model.SessionConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var added bool
	s.sessions, added = upsertById(s.sessions, item, func(v model.SessionConfig) string { return v.ID })
	_ = added
	return s.saveNamed(SessionsFile, s.sessions)
}

// UpdateSession 更新(按 id)。
func (s *Store) UpdateSession(item model.SessionConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	updated := false
	for i := range s.sessions {
		if s.sessions[i].ID == item.ID {
			s.sessions[i] = item
			updated = true
			break
		}
	}
	if !updated {
		return nil
	}
	return s.saveNamed(SessionsFile, s.sessions)
}

// UpdateSessionQuick 只更新快速处理面板(文件夹与条目), 不触碰凭据字段。
// 单独成方法可避免整体回写会话时对已加密凭据重复加密。
func (s *Store) UpdateSessionQuick(id string, folders []string, items []model.QuickItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.sessions {
		if s.sessions[i].ID != id {
			continue
		}
		s.sessions[i].QuickFolders = folders
		s.sessions[i].QuickItems = items
		return s.saveNamed(SessionsFile, s.sessions)
	}
	return nil
}

// UpdateSessionLocalMappings 只更新「文件映射」面板条目, 不触碰凭据与其他配置。
func (s *Store) UpdateSessionLocalMappings(id string, mappings []model.LocalMapping) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.sessions {
		if s.sessions[i].ID != id {
			continue
		}
		s.sessions[i].LocalMappings = mappings
		return s.saveNamed(SessionsFile, s.sessions)
	}
	return nil
}

// UpdateSessionMonitorPrefs 只更新监控详情页的置顶项, 不触碰凭据与其他配置。
func (s *Store) UpdateSessionMonitorPrefs(id string, processes, services []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.sessions {
		if s.sessions[i].ID != id {
			continue
		}
		s.sessions[i].MonitorPinnedProcesses = processes
		s.sessions[i].MonitorPinnedServices = services
		return s.saveNamed(SessionsFile, s.sessions)
	}
	return nil
}

// UpdateSessionMonitorTablePins 只更新监控中心某个表格的置顶项, 不触碰凭据与其他配置。
func (s *Store) UpdateSessionMonitorTablePins(id, table string, pins []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.sessions {
		if s.sessions[i].ID != id {
			continue
		}
		if s.sessions[i].MonitorTablePins == nil {
			s.sessions[i].MonitorTablePins = map[string][]string{}
		}
		if len(pins) == 0 {
			delete(s.sessions[i].MonitorTablePins, table)
		} else {
			s.sessions[i].MonitorTablePins[table] = slices.Clone(pins)
		}
		return s.saveNamed(SessionsFile, s.sessions)
	}
	return nil
}

// UpdateSessionExtraKey 仅更新会话 Extra 中指定键(空值删除), 不触碰其他字段与凭据。
// 供消息队列工作台保存 ZeroMQ 端点等会话级扩展配置, 避免整体回写会话导致凭据重复加密。
func (s *Store) UpdateSessionExtraKey(id, key, value string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.sessions {
		if s.sessions[i].ID != id {
			continue
		}
		if s.sessions[i].Extra == nil {
			s.sessions[i].Extra = map[string]string{}
		}
		if value == "" {
			delete(s.sessions[i].Extra, key)
		} else {
			s.sessions[i].Extra[key] = value
		}
		return s.saveNamed(SessionsFile, s.sessions)
	}
	return nil
}

// DeleteSession 删除会话。
func (s *Store) DeleteSession(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ok bool
	s.sessions, ok = removeById(s.sessions, id, func(v model.SessionConfig) string { return v.ID })
	if !ok {
		return nil
	}
	return s.saveNamed(SessionsFile, s.sessions)
}

// --- Folders ---

// Folders 返回会话文件夹副本。
func (s *Store) Folders() []model.SessionFolder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.folders)
}

// SaveFolders 整体保存文件夹。
func (s *Store) SaveFolders(list []model.SessionFolder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders = list
	return s.saveNamed(FoldersFile, s.folders)
}

// AddFolder 新增文件夹。
func (s *Store) AddFolder(item model.SessionFolder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders, _ = upsertById(s.folders, item, func(v model.SessionFolder) string { return v.ID })
	return s.saveNamed(FoldersFile, s.folders)
}

// UpdateFolder 更新文件夹。
func (s *Store) UpdateFolder(item model.SessionFolder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.folders {
		if s.folders[i].ID == item.ID {
			s.folders[i] = item
			return s.saveNamed(FoldersFile, s.folders)
		}
	}
	return nil
}

// DeleteFolder 删除文件夹记录(连同子孙文件夹与目录内会话)并落盘。
func (s *Store) DeleteFolder(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, ok := s.findFolderLocked(id)
	if !ok {
		return nil
	}
	// 收集子孙文件夹 id。
	dead := map[string]bool{target.ID: true}
	changed := true
	for changed {
		changed = false
		for _, f := range s.folders {
			if dead[f.ParentFolderID] && !dead[f.ID] {
				dead[f.ID] = true
				changed = true
			}
		}
	}
	remain := s.folders[:0]
	for _, f := range s.folders {
		if !dead[f.ID] {
			remain = append(remain, f)
		}
	}
	s.folders = remain

	path := NormalizeFolderPath(target.FolderPath)
	if path == "/" {
		path = ""
	}
	keep := s.sessions[:0]
	for _, se := range s.sessions {
		if !IsSameOrChild(se.FolderPath, path) {
			keep = append(keep, se)
		}
	}
	s.sessions = keep
	if err := s.saveNamed(FoldersFile, s.folders); err != nil {
		return err
	}
	return s.saveNamed(SessionsFile, s.sessions)
}

func (s *Store) findFolderLocked(id string) (model.SessionFolder, bool) {
	for _, f := range s.folders {
		if f.ID == id {
			return f, true
		}
	}
	return model.SessionFolder{}, false
}

// RenameFolder 重命名会话文件夹(同步子孙文件夹与目录内会话的 folderPath 前缀)。
func (s *Store) RenameFolder(id string, newName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, ok := s.findFolderLocked(id)
	if !ok || newName == "" {
		return nil
	}
	oldPath := NormalizeFolderPath(target.FolderPath)
	newPath := joinPath(dirOfPath(oldPath), newName)
	target.Name = newName
	target.FolderPath = newPath
	for i := range s.folders {
		if s.folders[i].ID == id {
			s.folders[i] = target
		} else if IsSameOrChild(s.folders[i].FolderPath, oldPath) {
			s.folders[i].FolderPath = replacePathPrefix(s.folders[i].FolderPath, oldPath, newPath)
		}
	}
	for i := range s.sessions {
		if IsSameOrChild(s.sessions[i].FolderPath, oldPath) {
			s.sessions[i].FolderPath = replacePathPrefix(s.sessions[i].FolderPath, oldPath, newPath)
		}
	}
	if err := s.saveNamed(FoldersFile, s.folders); err != nil {
		return err
	}
	return s.saveNamed(SessionsFile, s.sessions)
}

// dirOfPath 返回路径的父目录("/a/b" -> "/a"; "/a" -> "/")。
func dirOfPath(p string) string {
	p = NormalizeFolderPath(p)
	idx := len(p) - 1
	for ; idx >= 0; idx-- {
		if p[idx] == '/' {
			break
		}
	}
	if idx <= 0 {
		return "/"
	}
	return p[:idx]
}

// joinPath 拼接父路径与名称("/a", "b" -> "/a/b"; "/", "b" -> "/b")。
func joinPath(parent, name string) string {
	if name == "" {
		return parent
	}
	name = "/" + name
	if NormalizeFolderPath(parent) == "/" || parent == "" {
		return name
	}
	return strings.TrimRight(parent, "/") + name
}

// replacePathPrefix 将 path 的 oldPath 前缀替换为 newPath。
func replacePathPrefix(path, oldPath, newPath string) string {
	path = NormalizeFolderPath(path)
	if path == oldPath {
		return NormalizeFolderPath(newPath)
	}
	if oldPath != "/" && strings.HasPrefix(path, oldPath+"/") {
		return NormalizeFolderPath(newPath + path[len(oldPath):])
	}
	return path
}

// --- Settings ---

// Settings 返回设置副本。
func (s *Store) Settings() model.AppSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// SaveSettings 保存设置。
func (s *Store) SaveSettings(v model.AppSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = v
	return s.saveNamed(SettingsFile, s.settings)
}
