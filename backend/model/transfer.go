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

// 传输任务类型。
const (
	TransferKindFile         = "file"         // 单文件
	TransferKindDirDownload  = "dirDownload"  // 目录递归下载(聚合进度)
	TransferKindDirUpload    = "dirUpload"    // 目录递归上传(聚合进度)
	TransferKindTarDownload  = "tarDownload"  // 目录压缩下载(远端打包 tar.gz → 下载 → 本地解包)
	TransferKindTarUpload    = "tarUpload"    // 目录压缩上传(本地打包 tar.gz → 上传 → 远端解包)
	TransferKindDragDownload = "dragDownload" // 拖出下载(壳层按需读取 IStream, 后台流式传输)
)

// RemoteFile 远端文件枚举结果(目录下载用, RelPath 相对下载根目录)。
// IsDir 为 true 时表示空目录(需要本地重建), Size 恒为 0。
type RemoteFile struct {
	RelPath string `json:"relPath"`
	Size    int64  `json:"size"`
	IsDir   bool   `json:"isDir,omitempty"`
}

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
	// Kind 任务类型: file | dirDownload | dirUpload | tarDownload | tarUpload。
	Kind string `json:"kind,omitempty"`
	// 目录任务聚合进度: 已传文件数 / 总文件数 / 当前文件相对路径(压缩任务用于阶段提示)。
	ItemsDone   int    `json:"itemsDone,omitempty"`
	ItemsTotal  int    `json:"itemsTotal,omitempty"`
	CurrentFile string `json:"currentFile,omitempty"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
}
