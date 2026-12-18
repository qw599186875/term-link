package model

// ServerType 内置服务器类型(固定 9 种)。
const (
	ServerTFTP   = "tftp"
	ServerFTP    = "ftp"
	ServerHTTP   = "http"
	ServerSSH    = "ssh"
	ServerTelnet = "telnet"
	ServerNFS    = "nfs"
	ServerVNC    = "vnc"
	ServerCron   = "cron"
	ServerIperf  = "iperf"
)

// ServerTypeList 全部内置服务器类型标识。
var ServerTypeList = []string{
	ServerTFTP, ServerFTP, ServerHTTP, ServerSSH, ServerTelnet,
	ServerNFS, ServerVNC, ServerCron, ServerIperf,
}

// ServerConfig 内置服务器配置(servers.json, 单 struct 覆盖 9 类)。
// 每个服务器条目在写入时仅持久化其类型所需字段。
type ServerConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ServerType  string `json:"serverType"`
	Description string `json:"description,omitempty"`
	Running     bool   `json:"running"`
	Port        uint16 `json:"port"`

	// 通用
	AutoStopEnabled bool   `json:"autoStopEnabled"`
	AutoStopSeconds uint32 `json:"autoStopSeconds"`
	OutputLog       string `json:"outputLog,omitempty"`

	// TFTP
	TFTPRoot           string `json:"tftpRoot,omitempty"`
	TFTPBind           string `json:"tftpBind,omitempty"`
	TFTPShowDownloadOK bool   `json:"tftpShowDownloadOk"`
	TFTPShowUploadOK   bool   `json:"tftpShowUploadOk"`
	TFTPBufSize        uint32 `json:"tftpBufSize"`

	// FTP
	FTPRoot                string `json:"ftpRoot,omitempty"`
	FTPUsername            string `json:"ftpUsername,omitempty"`
	FTPPassword            string `json:"ftpPassword,omitempty"`
	FTPAllowAnonymous      bool   `json:"ftpAllowAnonymous"`
	FTPUTF8                bool   `json:"ftpUtf8"`
	FTPPromptBeforeConnect bool   `json:"ftpPromptBeforeConnect"`

	// HTTP
	HTTPRoot              string `json:"httpRoot,omitempty"`
	HTTPBind              string `json:"httpBind,omitempty"`
	HTTPDirectoryListing  bool   `json:"httpDirectoryListing"`
	HTTPEnableTLS         bool   `json:"httpEnableTls"`
	HTTPBasicAuthEnabled  bool   `json:"httpBasicAuthEnabled"`
	HTTPBasicAuthUsername string `json:"httpBasicAuthUsername,omitempty"`
	HTTPBasicAuthPassword string `json:"httpBasicAuthPassword,omitempty"`

	// SSH/SFTP
	SSHBind          string `json:"sshBind,omitempty"`
	SSHRoot          string `json:"sshRoot,omitempty"`
	SSHUsername      string `json:"sshUsername,omitempty"`
	SSHPassword      string `json:"sshPassword,omitempty"`
	SSHAllowPassword bool   `json:"sshAllowPassword"`
	SSHAllowPubkey   bool   `json:"sshAllowPubkey"`

	// Telnet
	TelnetMaxConn uint32 `json:"telnetMaxConn"`

	// NFS
	NFSSharedDir string `json:"nfsSharedDir,omitempty"`
	NFSReadOnly  bool   `json:"nfsReadOnly"`

	// VNC
	VNCPassword string `json:"vncPassword,omitempty"`
	VNCReadOnly bool   `json:"vncReadOnly"`

	// Cron: JSON 文本数组 [{name,schedule,command}]
	CronTasks string `json:"cronTasks,omitempty"`

	// Cygwin 根(自动检测的支撑运行时)
	CygwinRoot string `json:"cygwinRoot,omitempty"`

	UpdatedAt string `json:"updatedAt"`
}

// ServerLogEvent 服务器运行日志事件(server-log)。
type ServerLogEvent struct {
	ServerID  string `json:"serverId"`
	Level     string `json:"level"` // info|warn|error
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}
