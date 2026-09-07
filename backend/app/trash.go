package app

import (
	"termlink/backend/model"
)

// --- 回收站: 移入(替代原 Delete*) ---
// 旧版直接抹除的删除入口统一改造为移入回收站, 保证「删除必进回收站、彻底删除才抹除」。

// SessionToTrash 会话移入回收站。
func (a *App) SessionToTrash(id string) error { return a.store.MoveSessionToTrash(id) }

// SessionFolderToTrash 会话文件夹(整棵子树)移入回收站。
func (a *App) SessionFolderToTrash(id string) error { return a.store.MoveSessionFolderToTrash(id) }

// CommandToTrash 单条命令移入回收站。
func (a *App) CommandToTrash(id string) error { return a.store.MoveCommandToTrash(id) }

// CommandFolderToTrash 命令库文件夹(整棵子树)移入回收站。
func (a *App) CommandFolderToTrash(path string) error { return a.store.MoveCommandFolderToTrash(path) }

// MacroToTrash 单条宏移入回收站。
func (a *App) MacroToTrash(id string) error { return a.store.MoveMacroToTrash(id) }

// MacroFolderToTrash 宏文件夹(整棵子树)移入回收站。
func (a *App) MacroFolderToTrash(path string) error { return a.store.MoveMacroFolderToTrash(path) }

// NoteToTrash 单条笔记移入回收站。
func (a *App) NoteToTrash(id string) error { return a.store.MoveNoteToTrash(id) }

// NoteFolderToTrash 笔记文件夹(整棵子树)移入回收站。
func (a *App) NoteFolderToTrash(path string) error { return a.store.MoveNoteFolderToTrash(path) }

// --- 回收站管理 ---

// TrashList 返回回收站全部条目(删除时间新→旧)。
func (a *App) TrashList() ([]model.TrashEntry, error) { return a.store.Trash(), nil }

// TrashRestore 还原某条目到原位置(父文件夹缺失自动重建; 路径占用自动避让改名)。
func (a *App) TrashRestore(id string) error { return a.store.RestoreTrash(id) }

// TrashPurge 彻底删除某条目(丢弃快照并清理收藏)。
func (a *App) TrashPurge(id string) error { return a.store.PurgeTrash(id) }

// TrashEmpty 清空回收站。
func (a *App) TrashEmpty() error { return a.store.EmptyTrash() }
