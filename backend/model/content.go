package model

// FavoriteType 收藏对象类型。
const (
	FavoriteSession = "session"
	FavoriteCommand = "command"
	FavoriteMacro   = "macro"
	FavoriteNote    = "note"
)

// Command 命令库条目(commands.json, 旧版文件名为 favorites.json)。
type Command struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Command    string `json:"command"`
	Note       string `json:"note"`
	FolderPath string `json:"folderPath"`
	SortOrder  uint32 `json:"sortOrder"`
	CreatedAt  string `json:"createdAt"`
}

// MacroEvent 宏事件序列元素。
type MacroEvent struct {
	KeyChar string `json:"keyChar"`
	DelayMs uint64 `json:"delayMs"`
}

// MacroRecord 宏(macros.json)。
type MacroRecord struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Note       string       `json:"note"`
	Events     []MacroEvent `json:"events"`
	FolderPath string       `json:"folderPath"`
	SortOrder  int64        `json:"sortOrder"`
	CreatedAt  string       `json:"createdAt"`
	UpdatedAt  string       `json:"updatedAt"`
}

// NoteRecord 笔记(notes.json, Markdown 源码)。
type NoteRecord struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	FolderPath string `json:"folderPath"`
	SortOrder  int64  `json:"sortOrder"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// Favorite 收藏(starred.json)。去重键 = Type+RefID。
type Favorite struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	RefID     string `json:"refId"`
	SortOrder uint32 `json:"sortOrder"`
	CreatedAt string `json:"createdAt"`
}

// TreeFolderOp 空文件夹路径操作参数(前端以完整路径如 "/部署/系统" 传参)。
type TreeFolderOp struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	NewPath string `json:"newPath,omitempty"`
}
