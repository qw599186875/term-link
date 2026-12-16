package model

// NetPortForwardStatus 网络工具中的本机端口转发状态。
type NetPortForwardStatus struct {
	ID         string `json:"id"`
	LocalAddr  string `json:"localAddr"`
	TargetAddr string `json:"targetAddr"`
	Running    bool   `json:"running"`
	Conns      int    `json:"conns"`
	Error      string `json:"error,omitempty"`
}

// KeyDeployCheck SSH 界面部署公钥前检查结果。
type KeyDeployCheck struct {
	KeyID    string `json:"keyId"`
	KeyName  string `json:"keyName"`
	Host     string `json:"host"`
	Username string `json:"username"`
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	Matches  int    `json:"matches"`
	Message  string `json:"message,omitempty"`
}

// ZmodemCheck 远端 lrzsz(rz/sz)可用性。
type ZmodemCheck struct {
	HasRz bool `json:"hasRz"`
	HasSz bool `json:"hasSz"`
}

// ZmodemTransferResult rz/sz 文件传输结果(含实际使用通道)。
type ZmodemTransferResult struct {
	// Mode 实际传输通道: zmodem(原生 ZMODEM) | sftp(回退通道)。
	Mode       string `json:"mode"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	Bytes      int64  `json:"bytes"`
	Message    string `json:"message,omitempty"`
}
