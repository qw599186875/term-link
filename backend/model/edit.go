package model

// 本机编辑器编辑会话状态。
const (
	SftpEditEditing  = "editing"
	SftpEditSyncing  = "syncing"
	SftpEditSynced   = "synced"
	SftpEditConflict = "conflict"
	SftpEditFailed   = "failed"
)

// SftpEditSession 远端文件 ↔ 本地临时副本的编辑会话。
// 本机编辑器修改本地副本后由后端轮询检测并同步回远端。
type SftpEditSession struct {
	ID         string `json:"id"`
	ConnID     string `json:"connId"`
	SessionID  string `json:"sessionId,omitempty"`
	RemotePath string `json:"remotePath"`
	LocalPath  string `json:"localPath"`
	// Status: editing | syncing | synced | conflict | failed
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	// RemoteModified/Size 为最近一次成功同步后的远端基线。
	RemoteModified string `json:"remoteModified,omitempty"`
	Size           int64  `json:"size"`
	// LocalModified 本地副本当前修改时间(展示用)。
	LocalModified string `json:"localModified,omitempty"`
	LastSync      string `json:"lastSync,omitempty"`
	// Bom/Crlf 远端原文件特征, 同步时按原样还原。
	Bom  bool `json:"bom,omitempty"`
	Crlf bool `json:"crlf,omitempty"`
}
