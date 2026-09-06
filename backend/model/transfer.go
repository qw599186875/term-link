package model

// 传输方向与状态(事件/历史)。
const (
	DirUpload   = "upload"
	DirDownload = "download"

	TransferWaiting    = "waiting"
	TransferInProgress = "inProgress"
	TransferCompleted  = "completed"
	TransferFailed     = "failed"
	TransferCancelled  = "cancelled"
	TransferPaused     = "paused"
	TransferQueued     = "queued"
)

// TransferHistoryEntry 传输历史(transfer_history.json, 审计用, 上限 200)。
type TransferHistoryEntry struct {
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	ServerIP   string `json:"serverIp"`
	FileName   string `json:"fileName"`
	RemotePath string `json:"remotePath"`
	LocalPath  string `json:"localPath"`
	Direction  string `json:"direction"`
	FileSize   uint64 `json:"fileSize"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

// TransferProgressPayload 传输进度事件(transfer-progress)负载。
type TransferProgressPayload struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	SessionID  string  `json:"sessionId"`
	ServerIP   string  `json:"serverIp"`
	Direction  string  `json:"direction"`
	LocalPath  string  `json:"localPath"`
	RemotePath string  `json:"remotePath"`
	Progress   float64 `json:"progress"`
	SentBytes  uint64  `json:"sentBytes"`
	TotalBytes uint64  `json:"totalBytes"`
	Status     string  `json:"status"`
	Error      string  `json:"error,omitempty"`
}
