// 回收站核心操作: 会话/命令/宏/笔记(含文件夹整棵)移入回收站、列表、彻底删除与清空。
// 还原逻辑见 trash_restore.go。
package store

import (
	"slices"

	"termlink/backend/model"
)

// favRef 收藏引用(type + refId)。
type favRef struct {
	kind string
	ref  string
}

// Trash 返回回收站全部条目副本(删除时间新→旧)。
func (s *Store) Trash() []model.TrashEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := slices.Clone(s.trash)
	slices.SortStableFunc(out, func(a, b model.TrashEntry) int {
		if a.DeletedAt > b.DeletedAt {
			return -1
		}
		if a.DeletedAt < b.DeletedAt {
			return 1
		}
		return 0
	})
	return out
}

// 追加一条回收站条目并把 trash.json 落盘(调用方需持写锁)。
func (s *Store) appendTrashLocked(e model.TrashEntry) error {
	s.trash = append(s.trash, e)
	return s.saveNamed(TrashFile, s.trash)
}

// removeTrashIndexLocked 移除第 i 条并把 trash.json 落盘(调用方需持写锁)。
func (s *Store) removeTrashIndexLocked(i int) error {
	s.trash = slices.Delete(s.trash, i, i+1)
	return s.saveNamed(TrashFile, s.trash)
}

// trashIndexLocked 按回收站内部 id 找下标; -1 未找到。
func (s *Store) trashIndexLocked(id string) int {
	for i := range s.trash {
		if s.trash[i].ID == id {
			return i
		}
	}
	return -1
}

// --- 移入回收站 ---

// MoveSessionToTrash 会话移入回收站(快照先写 trash.json, 再从 sessions 移除)。
// 同步清理指向该会话的收藏(与旧删除一致, 避免回收站期间出现悬空收藏)。
func (s *Store) MoveSessionToTrash(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.sessions, func(v model.SessionConfig) bool { return v.ID == id })
	if i < 0 {
		return nil
	}
	item := s.sessions[i]
	s.sessions = slices.Delete(s.sessions, i, i+1)
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashSession, Name: item.Name, Origin: item.FolderPath,
		DeletedAt: model.NowISO(), Session: &item,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	if err := s.saveNamed(SessionsFile, s.sessions); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// finishMoveLocked 移入回收站落盘后清理相关收藏(调用方持写锁)。
func (s *Store) finishMoveLocked(pairs []favRef) error {
	if s.removeFavoritesByRefsLocked(pairs) {
		return s.saveNamed(StarredFile, s.starred)
	}
	return nil
}

// MoveSessionFolderToTrash 会话文件夹(连同全部子孙文件夹与目录内会话)整棵移入回收站。
func (s *Store) MoveSessionFolderToTrash(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	top, ok := s.findFolderLocked(id)
	if !ok {
		return nil
	}
	dead := map[string]bool{top.ID: true}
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
	// 快照按层级深度自顶向下(保证还原时先父后子)。
	snap := make([]model.SessionFolder, 0, len(dead))
	for _, f := range s.folders {
		if dead[f.ID] {
			snap = append(snap, f)
		}
	}
	slices.SortStableFunc(snap, func(a, b model.SessionFolder) int {
		return folderDepth(a.FolderPath) - folderDepth(b.FolderPath)
	})

	path := NormalizeFolderPath(top.FolderPath)
	ses := s.sessions[:0]
	keep := s.sessions[:0]
	for _, se := range s.sessions {
		if IsSameOrChild(se.FolderPath, path) {
			ses = append(ses, se)
		} else {
			keep = append(keep, se)
		}
	}
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashSessionFolder, Name: top.Name, Origin: top.FolderPath,
		DeletedAt: model.NowISO(), Folders: snap, Sessions: ses,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	remain := s.folders[:0]
	for _, f := range s.folders {
		if !dead[f.ID] {
			remain = append(remain, f)
		}
	}
	s.folders = remain
	s.sessions = keep
	if err := s.saveNamed(FoldersFile, s.folders); err != nil {
		return err
	}
	if err := s.saveNamed(SessionsFile, s.sessions); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// MoveCommandToTrash 单条命令移入回收站。
func (s *Store) MoveCommandToTrash(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.commands, func(v model.Command) bool { return v.ID == id })
	if i < 0 {
		return nil
	}
	item := s.commands[i]
	s.commands = slices.Delete(s.commands, i, i+1)
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashCommand, Name: item.Name, Origin: item.FolderPath,
		DeletedAt: model.NowISO(), Command: &item,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	if err := s.saveNamed(CommandsFile, s.commands); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// folderListSubtree 返回目录路径 path(含)下所有目录路径快照, 并从目录列表中移除该子树。
func folderListSubtree(list []string, path string) ([]string, []string) {
	removed := make([]string, 0)
	keep := list[:0]
	for _, p := range list {
		if IsSameOrChild(p, path) {
			removed = append(removed, p)
		} else {
			keep = append(keep, p)
		}
	}
	return keep, removed
}

// collectByPathPrefix 过滤并分离目录 path(含)内记录。
func collectByPathPrefix[T any](list []T, path string, getPath func(T) string) (inside []T, keep []T) {
	inside = make([]T, 0)
	keep = list[:0]
	for _, v := range list {
		if IsSameOrChild(getPath(v), path) {
			inside = append(inside, v)
		} else {
			keep = append(keep, v)
		}
	}
	return inside, keep
}

// MoveCommandFolderToTrash 命令库文件夹整棵(目录与子目录下全部命令)移入回收站。
func (s *Store) MoveCommandFolderToTrash(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path = NormalizeFolderPath(path)
	if path == "/" {
		return errRootFolderProtected
	}
	keepFolders, removed := folderListSubtree(s.commandFolders, path)
	inside, keepCmd := collectByPathPrefix(s.commands, path, func(c model.Command) string { return c.FolderPath })
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashCommandFolder, Name: folderBaseName(path),
		Origin: path, DeletedAt: model.NowISO(), FolderPaths: removed, Commands: inside,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	s.commandFolders = keepFolders
	s.commands = keepCmd
	if err := s.saveNamed(CommandFoldersFile, s.commandFolders); err != nil {
		return err
	}
	if err := s.saveNamed(CommandsFile, s.commands); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// MoveMacroToTrash 单条宏移入回收站。
func (s *Store) MoveMacroToTrash(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.macros, func(v model.MacroRecord) bool { return v.ID == id })
	if i < 0 {
		return nil
	}
	item := s.macros[i]
	s.macros = slices.Delete(s.macros, i, i+1)
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashMacro, Name: item.Name, Origin: item.FolderPath,
		DeletedAt: model.NowISO(), Macro: &item,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	if err := s.saveNamed(MacrosFile, s.macros); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// MoveMacroFolderToTrash 宏文件夹整棵移入回收站。
func (s *Store) MoveMacroFolderToTrash(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path = NormalizeFolderPath(path)
	if path == "/" {
		return errRootFolderProtected
	}
	keepFolders, removed := folderListSubtree(s.macroFolders, path)
	inside, keepMac := collectByPathPrefix(s.macros, path, func(m model.MacroRecord) string { return m.FolderPath })
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashMacroFolder, Name: folderBaseName(path),
		Origin: path, DeletedAt: model.NowISO(), FolderPaths: removed, Macros: inside,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	s.macroFolders = keepFolders
	s.macros = keepMac
	if err := s.saveNamed(MacroFoldersFile, s.macroFolders); err != nil {
		return err
	}
	if err := s.saveNamed(MacrosFile, s.macros); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// MoveNoteToTrash 单条笔记移入回收站。
func (s *Store) MoveNoteToTrash(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.notes, func(v model.NoteRecord) bool { return v.ID == id })
	if i < 0 {
		return nil
	}
	item := s.notes[i]
	s.notes = slices.Delete(s.notes, i, i+1)
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashNote, Name: item.Title, Origin: item.FolderPath,
		DeletedAt: model.NowISO(), Note: &item,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	if err := s.saveNamed(NotesFile, s.notes); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// MoveNoteFolderToTrash 笔记文件夹整棵移入回收站。
func (s *Store) MoveNoteFolderToTrash(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path = NormalizeFolderPath(path)
	if path == "/" {
		return errRootFolderProtected
	}
	keepFolders, removed := folderListSubtree(s.noteFolders, path)
	inside, keepNote := collectByPathPrefix(s.notes, path, func(n model.NoteRecord) string { return n.FolderPath })
	entry := model.TrashEntry{
		ID: NewID(), Kind: model.TrashNoteFolder, Name: folderBaseName(path),
		Origin: path, DeletedAt: model.NowISO(), FolderPaths: removed, Notes: inside,
	}
	if err := s.appendTrashLocked(entry); err != nil {
		return err
	}
	s.noteFolders = keepFolders
	s.notes = keepNote
	if err := s.saveNamed(NoteFoldersFile, s.noteFolders); err != nil {
		return err
	}
	if err := s.saveNamed(NotesFile, s.notes); err != nil {
		return err
	}
	return s.finishMoveLocked(trashFavoritePairs(&entry))
}

// --- 彻底删除与清空 ---

// trashFavoritePairs 收集彻底删除该条目时应清理的收藏引用(叶子已移入但收藏保留)。
func trashFavoritePairs(e *model.TrashEntry) []favRef {
	switch e.Kind {
	case model.TrashSession:
		if e.Session != nil {
			return []favRef{{model.FavoriteSession, e.Session.ID}}
		}
	case model.TrashSessionFolder:
		pairs := make([]favRef, 0, len(e.Sessions))
		for _, se := range e.Sessions {
			pairs = append(pairs, favRef{model.FavoriteSession, se.ID})
		}
		return pairs
	case model.TrashCommand:
		if e.Command != nil {
			return []favRef{{model.FavoriteCommand, e.Command.ID}}
		}
	case model.TrashCommandFolder:
		pairs := make([]favRef, 0, len(e.Commands))
		for _, c := range e.Commands {
			pairs = append(pairs, favRef{model.FavoriteCommand, c.ID})
		}
		return pairs
	case model.TrashMacro:
		if e.Macro != nil {
			return []favRef{{model.FavoriteMacro, e.Macro.ID}}
		}
	case model.TrashMacroFolder:
		pairs := make([]favRef, 0, len(e.Macros))
		for _, m := range e.Macros {
			pairs = append(pairs, favRef{model.FavoriteMacro, m.ID})
		}
		return pairs
	case model.TrashNote:
		if e.Note != nil {
			return []favRef{{model.FavoriteNote, e.Note.ID}}
		}
	case model.TrashNoteFolder:
		pairs := make([]favRef, 0, len(e.Notes))
		for _, n := range e.Notes {
			pairs = append(pairs, favRef{model.FavoriteNote, n.ID})
		}
		return pairs
	}
	return nil
}

// removeFavoritesByRefsLocked 锁内清理收藏(不落盘), 返回是否有改动。
func (s *Store) removeFavoritesByRefsLocked(pairs []favRef) bool {
	if len(pairs) == 0 {
		return false
	}
	type key struct{ kind, ref string }
	hit := make(map[key]bool, len(pairs))
	for _, p := range pairs {
		hit[key{p.kind, p.ref}] = true
	}
	keep := s.starred[:0]
	changed := false
	for _, x := range s.starred {
		if hit[key{x.Type, x.RefID}] {
			changed = true
			continue
		}
		keep = append(keep, x)
	}
	if changed {
		s.starred = keep
	}
	return changed
}

// PurgeTrash 彻底删除某回收站条目(丢弃快照并同步清理收藏)。
func (s *Store) PurgeTrash(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.trashIndexLocked(id)
	if i < 0 {
		return nil
	}
	e := s.trash[i]
	if err := s.removeTrashIndexLocked(i); err != nil {
		return err
	}
	if s.removeFavoritesByRefsLocked(trashFavoritePairs(&e)) {
		return s.saveNamed(StarredFile, s.starred)
	}
	return nil
}

// EmptyTrash 清空回收站(全部丢弃快照并清理相应收藏)。
func (s *Store) EmptyTrash() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.trash) == 0 {
		return nil
	}
	all := make([]favRef, 0)
	for _, e := range s.trash {
		all = append(all, trashFavoritePairs(&e)...)
	}
	s.trash = nil
	if err := s.saveNamed(TrashFile, s.trash); err != nil {
		return err
	}
	if s.removeFavoritesByRefsLocked(all) {
		return s.saveNamed(StarredFile, s.starred)
	}
	return nil
}
