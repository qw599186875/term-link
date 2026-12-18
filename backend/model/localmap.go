package model

// 文件映射条目类型(LocalMapping.Kind)。
const (
	LocalMappingFile = "file" // 本机文件
	LocalMappingDir  = "dir"  // 本机文件夹
)

// LocalMapping 会话侧栏「文件映射」条目: 本机文件/文件夹快捷入口(随会话持久化, 跨会话不共享)。
type LocalMapping struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	LocalPath string `json:"localPath"`
	Kind      string `json:"kind"` // 见 LocalMapping* 常量
	SortOrder int64  `json:"sortOrder,omitempty"`
}

// LocalPathInfo 本机路径探测结果(供「文件映射」校验路径存在性与类型)。
type LocalPathInfo struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // file|dir|空(不存在)
	Exists bool   `json:"exists"`
	Error  string `json:"error,omitempty"`
}
