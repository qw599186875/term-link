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

// 宏回放延时处理模式(MacroRecord.ReplayDelayMode)。
const (
	MacroDelayAsk       = ""           // 未指定: 回放时弹出选择
	MacroDelayOriginal  = "original"   // 按录制时的延时执行
	MacroDelayEnterOnly = "enter-only" // 只有回车键延时, 其他键不延时
)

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
	// ReplayDelayMode 回放延时模式: 见 MacroDelay* 常量。
	ReplayDelayMode string `json:"replayDelayMode,omitempty"`
}

// 笔记内容类型常量(NoteRecord.ContentType)。
const (
	// NoteTypeText 文本文档: 纯文本, 不渲染。
	NoteTypeText = "text"
	// NoteTypeMarkdown Markdown: 支持源码/所见即所得/分屏预览渲染。
	NoteTypeMarkdown = "markdown"
)

// NoteRecord 笔记(notes.json)。ContentType 见 NoteType* 常量。
type NoteRecord struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	ContentType string `json:"contentType,omitempty"` // text|markdown; 空=旧数据默认 markdown(迁移后不再为空)
	FolderPath  string `json:"folderPath"`
	SortOrder   int64  `json:"sortOrder"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// Favorite 收藏(starred.json)。去重键 = Type+RefID。
type Favorite struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	RefID     string `json:"refId"`
	SortOrder uint32 `json:"sortOrder"`
	CreatedAt string `json:"createdAt"`
}

// 快速处理条目类型(QuickItem.Type)。
const (
	QuickTypeCommand = "command" // 引用命令库
	QuickTypeMacro   = "macro"   // 引用宏
	QuickTypeInline  = "inline"  // 自定义命令(内联文本)
	QuickTypeNote    = "note"    // 引用笔记
)

// QuickItem 会话右侧“快速处理”面板条目(保存在 SessionConfig 内, 每会话独立)。
type QuickItem struct {
	ID   string `json:"id"`
	Type string `json:"type"` // 见 QuickType* 常量
	// RefID 引用对象 id(command/macro/note); inline 时为空。
	RefID string `json:"refId,omitempty"`
	// Name 显示名/别名; inline 必填, 引用类型可留空(取引用对象名称)。
	Name       string `json:"name,omitempty"`
	Content    string `json:"content,omitempty"` // inline 命令内容
	Note       string `json:"note,omitempty"`
	FolderPath string `json:"folderPath"`
	SortOrder  int64  `json:"sortOrder"`
	CreatedAt  string `json:"createdAt"`
}

// TreeFolderOp 空文件夹路径操作参数(前端以完整路径如 "/部署/系统" 传参)。
type TreeFolderOp struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	NewPath string `json:"newPath,omitempty"`
}
