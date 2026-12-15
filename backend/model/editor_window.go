package model

// EditorWindowInfo 独立编辑窗口的上下文信息(窗口标题/远端路径)。
type EditorWindowInfo struct {
	Title      string `json:"title"`
	RemotePath string `json:"remotePath"`
	ConnID     string `json:"connId"`
	SessionID  string `json:"sessionId,omitempty"`
}
