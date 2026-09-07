// 回收站还原: 叶子还原到原位置(原 id 写回), 文件夹整棵还原; 父文件夹缺失自动重建,
// 目标路径被占用时自动加"(n)"后缀避让。调用方已持写锁(见 RestoreTrash)。
package store

import (
	"fmt"
	"strings"
	"time"

	"termlink/backend/model"
)

// folderSegments 拆分层级路径("/a/b/c" -> ["a","b","c"]; "/" -> nil)。
func folderSegments(p string) []string {
	p = NormalizeFolderPath(p)
	if p == "/" {
		return nil
	}
	return strings.Split(strings.Trim(p, "/"), "/")
}

// folderDepth 返回路径层级数("/a/b" -> 2; "/" -> 0)。
func folderDepth(p string) int {
	return len(folderSegments(p))
}

// folderBaseName 返回路径末级名称("/a/b" -> "b"; "/" -> "")。
func folderBaseName(p string) string {
	segs := folderSegments(p)
	if len(segs) == 0 {
		return ""
	}
	return segs[len(segs)-1]
}

// RestoreTrash 还原一条回收站条目(从 trash 移除并把快照写回对应数据集合)。
func (s *Store) RestoreTrash(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.trashIndexLocked(id)
	if i < 0 {
		return nil
	}
	e := s.trash[i]
	switch e.Kind {
	case model.TrashSession:
		s.restoreSessionLocked(e.Session)
	case model.TrashSessionFolder:
		s.restoreSessionFolderLocked(&e)
	case model.TrashCommand:
		s.restoreCommandLocked(e.Command)
	case model.TrashCommandFolder:
		s.restoreCommandFolderLocked(&e)
	case model.TrashMacro:
		s.restoreMacroLocked(e.Macro)
	case model.TrashMacroFolder:
		s.restoreMacroFolderLocked(&e)
	case model.TrashNote:
		s.restoreNoteLocked(e.Note)
	case model.TrashNoteFolder:
		s.restoreNoteFolderLocked(&e)
	}
	if err := s.removeTrashIndexLocked(i); err != nil {
		return err
	}
	return s.saveForKindLocked(e.Kind)
}

// saveForKindLocked 还原后按类型落盘相关数据文件。
func (s *Store) saveForKindLocked(kind string) error {
	switch kind {
	case model.TrashSession, model.TrashSessionFolder:
		if err := s.saveNamed(FoldersFile, s.folders); err != nil {
			return err
		}
		return s.saveNamed(SessionsFile, s.sessions)
	case model.TrashCommand, model.TrashCommandFolder:
		if err := s.saveNamed(CommandFoldersFile, s.commandFolders); err != nil {
			return err
		}
		return s.saveNamed(CommandsFile, s.commands)
	case model.TrashMacro, model.TrashMacroFolder:
		if err := s.saveNamed(MacroFoldersFile, s.macroFolders); err != nil {
			return err
		}
		return s.saveNamed(MacrosFile, s.macros)
	case model.TrashNote, model.TrashNoteFolder:
		if err := s.saveNamed(NoteFoldersFile, s.noteFolders); err != nil {
			return err
		}
		return s.saveNamed(NotesFile, s.notes)
	}
	return nil
}

// --- 会话 / 会话文件夹 ---

func (s *Store) folderByPathLocked(path string) (model.SessionFolder, bool) {
	want := NormalizeFolderPath(path)
	for _, f := range s.folders {
		if NormalizeFolderPath(f.FolderPath) == want {
			return f, true
		}
	}
	return model.SessionFolder{}, false
}

func (s *Store) folderIDByPathLocked(path string) string {
	if f, ok := s.folderByPathLocked(path); ok {
		return f.ID
	}
	return ""
}

// ensureSessionFolderPathLocked 确保会话文件夹链存在(缺失目录按层级建记录),
// 返回与 path 完全对应的容器目录 id(缺省为最近祖先; path 为根返回 "")。
func (s *Store) ensureSessionFolderPathLocked(path string) string {
	segs := folderSegments(path)
	if len(segs) == 0 {
		return ""
	}
	cur := ""
	var parentID string
	for _, name := range segs {
		cur += "/" + name
		f, ok := s.folderByPathLocked(cur)
		if !ok {
			f = model.SessionFolder{ID: NewID(), Name: name, ParentFolderID: parentID, FolderPath: cur}
			s.folders = append(s.folders, f)
		}
		parentID = f.ID
	}
	return parentID
}

// restoreSessionLocked 会话还原: 原 id 写回; 容器目录(其 FolderPath 所在目录)缺失则自动重建。
func (s *Store) restoreSessionLocked(v *model.SessionConfig) {
	if v == nil {
		return
	}
	item := *v
	// 会话的容器目录 = 其 FolderPath 对应的目录; 缺失则逐级重建并把父指针指向容器。
	pid := s.ensureSessionFolderPathLocked(item.FolderPath)
	if pid == "" {
		item.ParentFolderID = "" // 父链已不存在时挂根
	} else {
		item.ParentFolderID = pid
	}
	s.sessions, _ = upsertById(s.sessions, item, func(x model.SessionConfig) string { return x.ID })
}

// restoreSessionFolderLocked 会话文件夹整棵还原。
func (s *Store) restoreSessionFolderLocked(e *model.TrashEntry) {
	if len(e.Folders) == 0 {
		return
	}
	top := e.Folders[0]
	path := NormalizeFolderPath(top.FolderPath)
	if path == "/" {
		return
	}
	if _, taken := s.folderByPathLocked(path); taken {
		s.placeSessionFolderRenamedLocked(e)
		return
	}
	// 原路径空闲: 保留原 id 原路径还原, 补齐祖先链并修正顶层目录父指针即可。
	parentID := s.ensureSessionFolderPathLocked(dirOfPath(path))
	for _, f := range e.Folders {
		nf := f
		if nf.ID == top.ID {
			nf.ParentFolderID = parentID
		}
		s.folders, _ = upsertById(s.folders, nf, func(x model.SessionFolder) string { return x.ID })
	}
	for _, se := range e.Sessions {
		s.restoreSessionLocked(&se)
	}
}

// placeSessionFolderRenamedLocked 目标路径被占用时, 整棵快照复制到改名后的新路径下
// (目录与会话全部重新生成 id, 保持原相对层级与父子关系)。
func (s *Store) placeSessionFolderRenamedLocked(e *model.TrashEntry) {
	top := e.Folders[0]
	base := NormalizeFolderPath(top.FolderPath)
	baseDir := dirOfPath(base)
	newBase := s.uniqueSessionFolderPathLocked(baseDir, folderBaseName(base))
	s.ensureSessionFolderPathLocked(baseDir) // 父链缺失则重建
	idMap := make(map[string]string, len(e.Folders))
	for _, f := range e.Folders {
		suffix := strings.TrimPrefix(NormalizeFolderPath(f.FolderPath), base)
		nf := f
		nf.ID = NewID()
		nf.FolderPath = NormalizeFolderPath(newBase + suffix)
		nf.Name = folderBaseName(nf.FolderPath)
		nf.SortOrder = 0
		if pid, ok := idMap[f.ParentFolderID]; ok {
			nf.ParentFolderID = pid
		} else {
			nf.ParentFolderID = s.folderIDByPathLocked(dirOfPath(nf.FolderPath))
		}
		idMap[f.ID] = nf.ID
		s.folders, _ = upsertById(s.folders, nf, func(x model.SessionFolder) string { return x.ID })
	}
	for _, se := range e.Sessions {
		nse := se
		if !IsSameOrChild(nse.FolderPath, base) {
			continue
		}
		suffix := strings.TrimPrefix(NormalizeFolderPath(nse.FolderPath), base)
		nse.FolderPath = NormalizeFolderPath(newBase + suffix)
		pid := s.folderIDByPathLocked(nse.FolderPath) // 容器目录优先按其路径现查
		if pid == "" {
			pid = idMap[nse.ParentFolderID]
		}
		nse.ParentFolderID = pid
		s.sessions, _ = upsertById(s.sessions, nse, func(x model.SessionConfig) string { return x.ID })
	}
}

// uniqueSessionFolderPathLocked 在 dir 下找一个不与现存目录冲突的名字(原名 -> 原名(1)...)。
func (s *Store) uniqueSessionFolderPathLocked(dir, base string) string {
	if base == "" {
		base = "恢复"
	}
	dir = NormalizeFolderPath(dir)
	if dir == "/" {
		dir = ""
	}
	cand := joinPath(dir, base)
	if _, ok := s.folderByPathLocked(cand); !ok {
		return cand
	}
	for i := 1; i < 100; i++ {
		cand = joinPath(dir, fmt.Sprintf("%s(%d)", base, i))
		if _, ok := s.folderByPathLocked(cand); !ok {
			return cand
		}
	}
	return joinPath(dir, fmt.Sprintf("%s-%d", base, time.Now().UnixNano()))
}

// --- 命令 / 宏 / 笔记(路径目录体系) ---

// ensureTreeFolderPath 确保目录链(含自身)存在并返回新列表(纯函数)。
func ensureTreeFolderPath(list []string, path string) []string {
	cur := ""
	for _, name := range folderSegments(path) {
		cur += "/" + name
		list = folderListAdd(list, cur)
	}
	return list
}

func treePathTaken(list []string, path string) bool {
	want := NormalizeFolderPath(path)
	for _, p := range list {
		if NormalizeFolderPath(p) == want {
			return true
		}
	}
	return false
}

func uniqueTreeFolderPath(list []string, dir, base string) string {
	if base == "" {
		base = "恢复"
	}
	dir = NormalizeFolderPath(dir)
	if dir == "/" {
		dir = ""
	}
	cand := joinPath(dir, base)
	if !treePathTaken(list, cand) {
		return cand
	}
	for i := 1; i < 100; i++ {
		cand = joinPath(dir, fmt.Sprintf("%s(%d)", base, i))
		if !treePathTaken(list, cand) {
			return cand
		}
	}
	return joinPath(dir, fmt.Sprintf("%s-%d", base, time.Now().UnixNano()))
}

// remapTreeRoot 目录根被占用时返回改名后的新根, 否则原样返回。
func (s *Store) remapTreeRoot(list []string, oldRoot string) string {
	oldRoot = NormalizeFolderPath(oldRoot)
	if !treePathTaken(list, oldRoot) {
		return oldRoot
	}
	return uniqueTreeFolderPath(list, dirOfPath(oldRoot), folderBaseName(oldRoot))
}

// restoreCommandFolderLocked 命令文件夹整棵还原。
func (s *Store) restoreCommandFolderLocked(e *model.TrashEntry) {
	newRoot := s.remapTreeRoot(s.commandFolders, e.Origin)
	for _, p := range e.FolderPaths {
		np := replacePathPrefix(p, e.Origin, newRoot)
		s.commandFolders = ensureTreeFolderPath(s.commandFolders, np)
	}
	s.commandFolders = ensureTreeFolderPath(s.commandFolders, newRoot)
	for _, c := range e.Commands {
		nc := c
		nc.FolderPath = replacePathPrefix(nc.FolderPath, e.Origin, newRoot)
		s.commands, _ = upsertById(s.commands, nc, func(x model.Command) string { return x.ID })
	}
}

// restoreMacroFolderLocked 宏文件夹整棵还原。
func (s *Store) restoreMacroFolderLocked(e *model.TrashEntry) {
	newRoot := s.remapTreeRoot(s.macroFolders, e.Origin)
	for _, p := range e.FolderPaths {
		np := replacePathPrefix(p, e.Origin, newRoot)
		s.macroFolders = ensureTreeFolderPath(s.macroFolders, np)
	}
	s.macroFolders = ensureTreeFolderPath(s.macroFolders, newRoot)
	for _, m := range e.Macros {
		nm := m
		nm.FolderPath = replacePathPrefix(nm.FolderPath, e.Origin, newRoot)
		s.macros, _ = upsertById(s.macros, nm, func(x model.MacroRecord) string { return x.ID })
	}
}

// restoreNoteFolderLocked 笔记文件夹整棵还原。
func (s *Store) restoreNoteFolderLocked(e *model.TrashEntry) {
	newRoot := s.remapTreeRoot(s.noteFolders, e.Origin)
	for _, p := range e.FolderPaths {
		np := replacePathPrefix(p, e.Origin, newRoot)
		s.noteFolders = ensureTreeFolderPath(s.noteFolders, np)
	}
	s.noteFolders = ensureTreeFolderPath(s.noteFolders, newRoot)
	for _, n := range e.Notes {
		nn := n
		nn.FolderPath = replacePathPrefix(nn.FolderPath, e.Origin, newRoot)
		s.notes, _ = upsertById(s.notes, nn, func(x model.NoteRecord) string { return x.ID })
	}
}

// restoreCommandLocked 单条命令还原并确保其目录链存在。
func (s *Store) restoreCommandLocked(v *model.Command) {
	if v == nil {
		return
	}
	item := *v
	s.commandFolders = ensureTreeFolderPath(s.commandFolders, item.FolderPath)
	s.commands, _ = upsertById(s.commands, item, func(x model.Command) string { return x.ID })
}

func (s *Store) restoreMacroLocked(v *model.MacroRecord) {
	if v == nil {
		return
	}
	item := *v
	s.macroFolders = ensureTreeFolderPath(s.macroFolders, item.FolderPath)
	s.macros, _ = upsertById(s.macros, item, func(x model.MacroRecord) string { return x.ID })
}

func (s *Store) restoreNoteLocked(v *model.NoteRecord) {
	if v == nil {
		return
	}
	item := *v
	s.noteFolders = ensureTreeFolderPath(s.noteFolders, item.FolderPath)
	s.notes, _ = upsertById(s.notes, item, func(x model.NoteRecord) string { return x.ID })
}
