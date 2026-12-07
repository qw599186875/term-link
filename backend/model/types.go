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

// 连接保活模式(SessionConfig.KeepAliveMode)。
const (
	KeepAliveInherit = ""        // 跟随全局设置
	KeepAliveCustom  = "custom"  // 使用会话自己的 keepAliveInterval
	KeepAliveOff     = "off"     // 关闭保活
)

// 连接保活方式(SessionConfig.KeepAliveMethod / AppSettings.KeepAliveMethod)。
const (
	KeepAliveTransport = "transport" // SSH 协议层 keepalive@openssh.com
	KeepAliveNullByte  = "nullByte"  // 向 stdin 写 NUL 空字节(不回显, 不影响输入)
)

// LoginScriptRef 登录脚本引用(命令库命令或宏)。
type LoginScriptRef struct {
	ID    string `json:"id"`
	Type  string `json:"type"` // command | macro
	RefID string `json:"refId"`
}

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

	// KeepAliveMode 保活模式: 空/inherit=跟随全局, custom=用本会话 keepAliveInterval, off=关闭。
	KeepAliveMode string `json:"keepAliveMode,omitempty"`
	// KeepAliveMethod 保活方式: 空=跟随全局, transport=SSH协议层, nullByte=发送空字符。
	KeepAliveMethod string `json:"keepAliveMethod,omitempty"`
	// 全局凭据引用(未填时仍使用上面会话自身填写的凭据)。
	PasswordCredentialID   string `json:"passwordCredentialId,omitempty"`
	PrivateKeyCredentialID string `json:"privateKeyCredentialId,omitempty"`
	// LoginScripts 连接后按顺序自动执行的命令/宏引用。
	LoginScripts []LoginScriptRef `json:"loginScripts,omitempty"`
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

	// KeepAliveEnabled 全局连接保活总开关, 默认开启。
	KeepAliveEnabled bool `json:"keepAliveEnabled"`
	// KeepAliveSecs 全局保活间隔(秒), 默认 30。
	KeepAliveSecs uint32 `json:"keepAliveSecs"`
	// KeepAliveMethod 全局保活方式: transport(SSH协议层) | nullByte(发送空字符)。
	KeepAliveMethod string `json:"keepAliveMethod"`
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
		KeepAliveEnabled:      true,
		KeepAliveSecs:         30,
		KeepAliveMethod:       KeepAliveTransport,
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
