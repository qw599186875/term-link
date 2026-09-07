// 回收站模型: 会话/命令/宏/笔记(含各自文件夹)删除先进回收站, 彻底删除才抹除。
package model

// TrashKind 回收站条目类型常量。
const (
	TrashSession       = "session"       // 单个会话
	TrashSessionFolder = "sessionFolder" // 会话文件夹(整棵子树)
	TrashCommand       = "command"       // 单条命令
	TrashCommandFolder = "commandFolder" // 命令库文件夹(整棵子树)
	TrashMacro         = "macro"         // 单条宏
	TrashMacroFolder   = "macroFolder"   // 宏文件夹(整棵子树)
	TrashNote          = "note"          // 单条笔记
	TrashNoteFolder    = "noteFolder"    // 笔记文件夹(整棵子树)
)

// TrashEntry 回收站条目。每条保存整份原始快照:
// 叶子条目用 Session/Command/Macro/Note 单指针; 文件夹整棵条目用 Folders+Sessions(会话夹)
// 或 FolderPaths+Commands/Macros/Notes(命令/宏/笔记夹) 组。
// 还原 = 从 trash 移除并把快照按原 id/原路径写回对应数据集合; 彻底删除 = 丢弃快照。
type TrashEntry struct {
	ID        string `json:"id"`        // 回收站内部标识
	Kind      string `json:"kind"`      // 见 TrashKind
	Name      string `json:"name"`      // 展示名(叶子=名称/标题; 文件夹=顶层文件夹名)
	Origin    string `json:"origin"`    // 原位置(叶子=所在 FolderPath; 文件夹=顶层文件夹 FolderPath)
	DeletedAt string `json:"deletedAt"` // 删除时间 ISO8601, 列表按此新→旧排序

	// 叶子快照(按 Kind 仅使用其一)。
	Session *SessionConfig `json:"session,omitempty"`
	Command *Command       `json:"command,omitempty"`
	Macro   *MacroRecord   `json:"macro,omitempty"`
	Note    *NoteRecord    `json:"note,omitempty"`

	// 会话文件夹整棵: 该文件夹与全部子孙文件夹(自顶向下含层级) + 其中全部会话。
	Folders  []SessionFolder `json:"folders,omitempty"`
	Sessions []SessionConfig `json:"sessions,omitempty"`

	// 命令/宏/笔记文件夹整棵: 被删目录路径(含子孙目录) + 目录树内全部记录。
	FolderPaths []string      `json:"folderPaths,omitempty"`
	Commands    []Command     `json:"commands,omitempty"`
	Macros      []MacroRecord `json:"macros,omitempty"`
	Notes       []NoteRecord  `json:"notes,omitempty"`
}
