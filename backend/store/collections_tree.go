package store

import (
	"errors"
	"log/slog"
	"slices"
	"strings"

	"termlink/backend/model"
)

// errRootFolderProtected 保护根目录不被删除。
var errRootFolderProtected = errors.New("根目录不可删除")

// ---- 通用文件夹路径操作 ----

func folderListAdd(paths []string, path string) []string {
	p := NormalizeFolderPath(path)
	if p == "/" {
		return paths
	}
	for _, x := range paths {
		if x == p {
			return paths
		}
	}
	return append(paths, p)
}

func folderListRename(paths []string, oldPath, newPath string) []string {
	oldPath, newPath = NormalizeFolderPath(oldPath), NormalizeFolderPath(newPath)
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == oldPath {
			if newPath != "/" {
				out = append(out, newPath)
			}
		} else if strings.HasPrefix(p, oldPath+"/") && oldPath != "/" {
			out = append(out, newPath+p[len(oldPath):])
		} else {
			out = append(out, p)
		}
	}
	return out
}

func folderListRemove(paths []string, path string) []string {
	path = NormalizeFolderPath(path)
	out := paths[:0]
	for _, p := range paths {
		if p != path && !(path != "/" && strings.HasPrefix(p, path+"/")) {
			out = append(out, p)
		}
	}
	return out
}

// ---- Commands(命令库) ----

func (s *Store) Commands() []model.Command {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.commands)
}

func (s *Store) SaveCommands(list []model.Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = list
	return s.saveNamed(CommandsFile, s.commands)
}

func (s *Store) AddCommand(item model.Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands, _ = upsertById(s.commands, item, func(v model.Command) string { return v.ID })
	return s.saveNamed(CommandsFile, s.commands)
}

func (s *Store) UpdateCommand(item model.Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.commands {
		if s.commands[i].ID == item.ID {
			s.commands[i] = item
			return s.saveNamed(CommandsFile, s.commands)
		}
	}
	return nil
}

func (s *Store) DeleteCommand(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ok bool
	s.commands, ok = removeById(s.commands, id, func(v model.Command) string { return v.ID })
	if !ok {
		return nil
	}
	return s.saveNamed(CommandsFile, s.commands)
}

func (s *Store) CommandFolders() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneStrings(s.commandFolders)
}

func (s *Store) AddCommandFolder(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commandFolders = folderListAdd(s.commandFolders, path)
	return s.saveNamed(CommandFoldersFile, s.commandFolders)
}

// RenameCommandFolder 重命名命令库文件夹(空目录列表 + 命令记录路径前缀)。
func (s *Store) RenameCommandFolder(oldPath, newPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commandFolders = folderListRename(s.commandFolders, oldPath, newPath)
	for i := range s.commands {
		s.commands[i].FolderPath = replacePathPrefix(s.commands[i].FolderPath, oldPath, newPath)
	}
	if err := s.saveNamed(CommandFoldersFile, s.commandFolders); err != nil {
		return err
	}
	return s.saveNamed(CommandsFile, s.commands)
}

// DeleteCommandFolder 删除命令库文件夹(空目录 + 目录下全部命令)。
func (s *Store) DeleteCommandFolder(path string) error {
	path = NormalizeFolderPath(path)
	if path == "/" {
		return errRootFolderProtected
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commandFolders = folderListRemove(s.commandFolders, path)
	keep := s.commands[:0]
	for _, c := range s.commands {
		if !IsSameOrChild(c.FolderPath, path) {
			keep = append(keep, c)
		}
	}
	s.commands = keep
	if err := s.saveNamed(CommandFoldersFile, s.commandFolders); err != nil {
		return err
	}
	return s.saveNamed(CommandsFile, s.commands)
}

// ---- Macros ----

func (s *Store) Macros() []model.MacroRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.macros)
}

func (s *Store) SaveMacros(list []model.MacroRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.macros = list
	return s.saveNamed(MacrosFile, s.macros)
}

func (s *Store) AddMacro(item model.MacroRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.macros, _ = upsertById(s.macros, item, func(v model.MacroRecord) string { return v.ID })
	return s.saveNamed(MacrosFile, s.macros)
}

func (s *Store) UpdateMacro(item model.MacroRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.macros {
		if s.macros[i].ID == item.ID {
			s.macros[i] = item
			return s.saveNamed(MacrosFile, s.macros)
		}
	}
	return nil
}

func (s *Store) DeleteMacro(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ok bool
	s.macros, ok = removeById(s.macros, id, func(v model.MacroRecord) string { return v.ID })
	if !ok {
		return nil
	}
	return s.saveNamed(MacrosFile, s.macros)
}

func (s *Store) MacroFolders() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneStrings(s.macroFolders)
}

func (s *Store) AddMacroFolder(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.macroFolders = folderListAdd(s.macroFolders, path)
	return s.saveNamed(MacroFoldersFile, s.macroFolders)
}

func (s *Store) RenameMacroFolder(oldPath, newPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.macroFolders = folderListRename(s.macroFolders, oldPath, newPath)
	for i := range s.macros {
		s.macros[i].FolderPath = replacePathPrefix(s.macros[i].FolderPath, oldPath, newPath)
	}
	if err := s.saveNamed(MacroFoldersFile, s.macroFolders); err != nil {
		return err
	}
	return s.saveNamed(MacrosFile, s.macros)
}

func (s *Store) DeleteMacroFolder(path string) error {
	path = NormalizeFolderPath(path)
	if path == "/" {
		return errRootFolderProtected
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.macroFolders = folderListRemove(s.macroFolders, path)
	keep := s.macros[:0]
	for _, m := range s.macros {
		if !IsSameOrChild(m.FolderPath, path) {
			keep = append(keep, m)
		}
	}
	s.macros = keep
	if err := s.saveNamed(MacroFoldersFile, s.macroFolders); err != nil {
		return err
	}
	return s.saveNamed(MacrosFile, s.macros)
}

// ---- Notes ----

func (s *Store) Notes() []model.NoteRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.notes)
}

// migrateNoteContentType 旧数据兼容: 升级前笔记无 ContentType 字段(默认 Markdown 渲染),
// 加载后统一补为 markdown 并落盘, 保证后续编辑/渲染类型一致。
// 注意: 由 loadAll 调用, 锁由调用方持有, 此处不再加锁。
func (s *Store) migrateNoteContentType() {
	changed := false
	for i := range s.notes {
		if s.notes[i].ContentType == "" {
			s.notes[i].ContentType = model.NoteTypeMarkdown
			changed = true
		}
	}
	if changed {
		if err := s.saveNamed(NotesFile, s.notes); err != nil {
			slog.Warn("store: 笔记 ContentType 迁移落盘失败", "err", err)
		}
	}
}

// normalizeNoteType 笔记内容类型归一: 空值(旧数据/外部导入缺失)按 markdown 处理。
func normalizeNoteType(v string) string {
	if v == "" {
		return model.NoteTypeMarkdown
	}
	return v
}

// SaveNotes 整体保存(拖拽重排后调用)。
func (s *Store) SaveNotes(list []model.NoteRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = list
	return s.saveNamed(NotesFile, s.notes)
}

func (s *Store) AddNote(item model.NoteRecord) error {
	item.ContentType = normalizeNoteType(item.ContentType)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes, _ = upsertById(s.notes, item, func(v model.NoteRecord) string { return v.ID })
	return s.saveNamed(NotesFile, s.notes)
}

func (s *Store) UpdateNote(item model.NoteRecord) error {
	item.ContentType = normalizeNoteType(item.ContentType)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.notes {
		if s.notes[i].ID == item.ID {
			s.notes[i] = item
			return s.saveNamed(NotesFile, s.notes)
		}
	}
	return nil
}

func (s *Store) DeleteNote(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ok bool
	s.notes, ok = removeById(s.notes, id, func(v model.NoteRecord) string { return v.ID })
	if !ok {
		return nil
	}
	return s.saveNamed(NotesFile, s.notes)
}

func (s *Store) NoteFolders() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneStrings(s.noteFolders)
}

func (s *Store) AddNoteFolder(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteFolders = folderListAdd(s.noteFolders, path)
	return s.saveNamed(NoteFoldersFile, s.noteFolders)
}

func (s *Store) RenameNoteFolder(oldPath, newPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteFolders = folderListRename(s.noteFolders, oldPath, newPath)
	for i := range s.notes {
		s.notes[i].FolderPath = replacePathPrefix(s.notes[i].FolderPath, oldPath, newPath)
	}
	if err := s.saveNamed(NoteFoldersFile, s.noteFolders); err != nil {
		return err
	}
	return s.saveNamed(NotesFile, s.notes)
}

func (s *Store) DeleteNoteFolder(path string) error {
	path = NormalizeFolderPath(path)
	if path == "/" {
		return errRootFolderProtected
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteFolders = folderListRemove(s.noteFolders, path)
	keep := s.notes[:0]
	for _, n := range s.notes {
		if !IsSameOrChild(n.FolderPath, path) {
			keep = append(keep, n)
		}
	}
	s.notes = keep
	if err := s.saveNamed(NoteFoldersFile, s.noteFolders); err != nil {
		return err
	}
	return s.saveNamed(NotesFile, s.notes)
}
