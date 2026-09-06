// Package model 定义 TermLink 全部持久化实体与共享类型。
// JSON 序列化契约与旧版 TermLink(~/.termlink) 保持兼容(camelCase)，
// 细节字段来自原版 store/types.rs 规格提取。
package model

// ProtocolType 支持的协议类型。
const (
	ProtoSSH    = "ssh"
	ProtoRDP    = "rdp"
	ProtoVNC    = "vnc"
	ProtoTelnet = "telnet"
	ProtoSerial = "serial"
	ProtoFTP    = "ftp"
)

// AuthMethod 认证方式。
const (
	AuthPassword            = "password"
	AuthPublicKey           = "publickey"
	AuthKeyboardInteractive = "keyboard-interactive"
)

// ConnectionStatus 连接状态(事件/前端圆点用)。
const (
	StatusConnecting   = "connecting"
	StatusConnected    = "connected"
	StatusDisconnected = "disconnected"
	StatusError        = "error"
)

// SessionConfig 会话配置(sessions.json)。password/privateKey/passphrase
// 在未开启主密码时为明文；开启后为 base64(nonce||AES-GCM密文)。
type SessionConfig struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Protocol          string `json:"protocol"`
	Host              string `json:"host"`
	Port              uint16 `json:"port"`
	Username          string `json:"username"`
	AuthMethod        string `json:"authMethod"`
	Password          string `json:"password,omitempty"`
	PrivateKey        string `json:"privateKey,omitempty"`
	Passphrase        string `json:"passphrase,omitempty"`
	ParentFolderID    string `json:"parentFolderId,omitempty"`
	FolderPath        string `json:"folderPath"`
	SortOrder         uint32 `json:"sortOrder"`
	TagColor          string `json:"tagColor,omitempty"`
	EnableX11         bool   `json:"enableX11"`
	KeepAliveInterval uint32 `json:"keepAliveInterval"`
	ProxySessionID    string `json:"proxySessionId,omitempty"`
	// Extra 协议专属扩展参数(串口参数等), 任意 string→string, 原样往返持久化。
	Extra     map[string]string `json:"extra,omitempty"`
	CreatedAt string            `json:"createdAt"`
	UpdatedAt string            `json:"updatedAt"`
}

// SessionFolder 会话文件夹(folders.json)。
type SessionFolder struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ParentFolderID string `json:"parentFolderId,omitempty"`
	FolderPath     string `json:"folderPath"`
	SortOrder      uint32 `json:"sortOrder"`
}

// AppSettings 全局设置(settings.json, 单对象)。
type AppSettings struct {
	Theme                  string `json:"theme"`
	Skin                   string `json:"skin,omitempty"`
	SkinColor              string `json:"skinColor,omitempty"`
	FontSize               uint16 `json:"fontSize"`
	Language               string `json:"language"`
	EditorPath             string `json:"editorPath,omitempty"`
	MonitorInterval        uint32 `json:"monitorInterval"`
	CPUAlertThreshold      uint8  `json:"cpuAlertThreshold"`
	MemoryAlertThreshold   uint8  `json:"memoryAlertThreshold"`
	X11Enabled             bool   `json:"x11Enabled"`
	X11VcxsrvPath          string `json:"x11VcxsrvPath,omitempty"`
	MasterPasswordEnabled  bool   `json:"masterPasswordEnabled"`
	RememberMasterPassword bool   `json:"rememberMasterPassword"`
	PasswordPolicy         string `json:"passwordPolicy,omitempty"`
	PasswordSavePolicy     string `json:"passwordSavePolicy"`
	ProxyTimeout           uint32 `json:"proxyTimeout"`
	ClientFingerprint      string `json:"clientFingerprint"`
	CustomClientBanner     string `json:"customClientBanner"`
}

// DefaultAppSettings 返回默认设置。
func DefaultAppSettings() AppSettings {
	return AppSettings{
		Theme:                 "dark",
		FontSize:              14,
		Language:              "zh-CN",
		MonitorInterval:       5,
		CPUAlertThreshold:     80,
		MemoryAlertThreshold:  85,
		PasswordSavePolicy:    "ask",
		ProxyTimeout:          60,
		ClientFingerprint:     "xshell",
		MasterPasswordEnabled: false,
	}
}

// FileEntry SFTP 目录项(sftp_list_dir 返回)。
type FileEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"isDir"`
	Size        uint64 `json:"size"`
	Modified    string `json:"modified"`
	Permissions string `json:"permissions"`
	Owner       string `json:"owner,omitempty"`
	Group       string `json:"group,omitempty"`
}

// SetDataDirResult set_data_dir 返回。
type SetDataDirResult struct {
	OK             bool `json:"ok"`
	Migrated       int  `json:"migrated"`
	AlreadyHasData bool `json:"alreadyHasData"`
}
