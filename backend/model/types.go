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

	// 数据库(SQL)大类。
	ProtoMySQL      = "mysql"
	ProtoPostgreSQL = "postgresql"
	ProtoSQLServer  = "sqlserver"
	ProtoOracle     = "oracle"

	// NoSQL 大类。
	ProtoRedis         = "redis"
	ProtoMongoDB       = "mongodb"
	ProtoElasticsearch = "elasticsearch"

	// 消息队列大类。
	ProtoEMQX     = "emqx"
	ProtoRabbitMQ = "rabbitmq"
	ProtoKafka    = "kafka"
	ProtoRocketMQ = "rocketmq"
	ProtoActiveMQ = "activemq"
	ProtoZeroMQ   = "zeromq"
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
	KeepAliveInherit = ""       // 跟随全局设置
	KeepAliveCustom  = "custom" // 使用会话自己的 keepAliveInterval
	KeepAliveOff     = "off"    // 关闭保活
)

// 连接保活方式(SessionConfig.KeepAliveMethod / AppSettings.KeepAliveMethod)。
const (
	KeepAliveTransport = "transport" // SSH 协议层 keepalive@openssh.com(要求服务端应答)
	KeepAliveNullByte  = "nullByte"  // 额外向 shell stdin 写 NUL 模拟输入; 协议层探测始终执行
)

// LoginScriptRef 登录脚本引用(命令库命令、宏或内联自定义脚本)。
type LoginScriptRef struct {
	ID    string `json:"id"`
	Type  string `json:"type"` // command | macro | inline
	RefID string `json:"refId,omitempty"`
	// Content 内联自定义脚本内容(inline 时使用, 多行按顺序逐行执行)。
	Content string `json:"content,omitempty"`
}

// SessionAccount SSH/SFTP 登录账号(支持多账号配置, 列表第一个为默认账号)。
// 密码与私钥分字段保存: 无论当前 AuthMethod 是密码还是公钥, 两套数据都保留, 认证方式来回切换不丢数据。
// 敏感字段(Password/PrivateKey/Passphrase)与 SessionConfig 顶层字段同样在开启主密码时加密存储。
type SessionAccount struct {
	Username               string `json:"username"`
	AuthMethod             string `json:"authMethod,omitempty"`
	Password               string `json:"password,omitempty"`
	PrivateKey             string `json:"privateKey,omitempty"`
	Passphrase             string `json:"passphrase,omitempty"`
	PasswordCredentialID   string `json:"passwordCredentialId,omitempty"`
	PrivateKeyCredentialID string `json:"privateKeyCredentialId,omitempty"`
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
	// ProxyChain 多级代理会话 id 列表(从最外层到最内层), 仅 SSH/SFTP 使用。
	// 单代理仍走 ProxySessionID; 多级时按本列表逐级拨号, 最后一级直连目标。
	ProxyChain []string `json:"proxyChain,omitempty"`
	// Extra 协议专属扩展参数(串口参数、数据库/NoSQL/MQ 连接参数等), 任意 string→string, 原样往返持久化。
	Extra map[string]string `json:"extra,omitempty"`
	// ExtraSecrets 高级属性中的敏感键值(Token/API Secret/管理密码等), 加解密规则与 Password 一致。
	ExtraSecrets map[string]string `json:"extraSecrets,omitempty"`
	CreatedAt    string            `json:"createdAt"`
	UpdatedAt    string            `json:"updatedAt"`

	// KeepAliveMode 保活模式: 空/inherit=跟随全局, custom=用本会话 keepAliveInterval, off=关闭。
	KeepAliveMode string `json:"keepAliveMode,omitempty"`
	// KeepAliveMethod 保活方式: 空=跟随全局, transport=SSH协议层, nullByte=发送空字符。
	KeepAliveMethod string `json:"keepAliveMethod,omitempty"`
	// KeepAliveIdle 空闲连接保活开关: 空闲时每 5 分钟在独立会话执行一次 cat 命令, 避免被服务器空闲断开。
	KeepAliveIdle bool `json:"keepAliveIdle,omitempty"`
	// 全局凭据引用(未填时仍使用上面会话自身填写的凭据)。
	PasswordCredentialID   string `json:"passwordCredentialId,omitempty"`
	PrivateKeyCredentialID string `json:"privateKeyCredentialId,omitempty"`
	// LoginScripts 连接后按顺序自动执行的命令/宏引用。
	LoginScripts []LoginScriptRef `json:"loginScripts,omitempty"`

	// 提权(仅 SSH): 登录后自动切换到高权限账号, 供终端/监控/SFTP 使用。
	ElevateEnabled bool `json:"elevateEnabled,omitempty"`
	// ElevateMode 提权方式: sudo(终端+监控+SFTP) | su(仅终端)。
	ElevateMode string `json:"elevateMode,omitempty"`
	// ElevateUser 提权目标用户, 空默认 root。
	ElevateUser string `json:"elevateUser,omitempty"`
	// ElevatePassword 提权密码(与登录密码同样加密存储); 空表示 sudo -n(NOPASSWD)。
	ElevatePassword string `json:"elevatePassword,omitempty"`
	// ElevatePasswordCredentialID 提权密码引用全局密码凭据。
	ElevatePasswordCredentialID string `json:"elevatePasswordCredentialId,omitempty"`
	// 提权用途开关: 终端/监控/SFTP 分别控制; su 模式下监控与 SFTP 不生效。
	ElevateTerminal bool `json:"elevateTerminal,omitempty"`
	ElevateMonitor  bool `json:"elevateMonitor,omitempty"`
	ElevateSftp     bool `json:"elevateSftp,omitempty"`

	// QuickFolders/QuickItems 本会话右侧“快速处理”面板的树形数据。
	QuickFolders []string    `json:"quickFolders,omitempty"`
	QuickItems   []QuickItem `json:"quickItems,omitempty"`

	// LocalMappings 本会话右侧“文件映射”面板: 关联的本机文件/文件夹快捷入口。
	LocalMappings []LocalMapping `json:"localMappings,omitempty"`

	// MonitorPinnedProcesses/MonitorPinnedServices 远程监控详情页的置顶项(进程名/服务名),
	// 随会话持久化, 下次打开监控时置顶内容保持最上方。
	MonitorPinnedProcesses []string `json:"monitorPinnedProcesses,omitempty"`
	MonitorPinnedServices  []string `json:"monitorPinnedServices,omitempty"`
	// MonitorTablePins 监控中心其他表格(端口/磁盘/网卡/防火墙)的置顶项, key 为表名。
	MonitorTablePins map[string][]string `json:"monitorTablePins,omitempty"`

	// SftpInitialDir SFTP 面板默认起始目录: 空=用户家目录; 支持 /abs、~/sub、相对家目录的 sub。
	SftpInitialDir string `json:"sftpInitialDir,omitempty"`

	// Accounts SSH/SFTP 多账号列表: 第一个为默认账号; 顶层 username/password/privateKey 等字段
	// 始终作为默认账号的镜像(兼容旧数据与后台连接链路), 旧 sessions.json 无该字段时回退顶层字段。
	Accounts []SessionAccount `json:"accounts,omitempty"`
}

// SessionFolder 会话文件夹(folders.json)。
type SessionFolder struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ParentFolderID string `json:"parentFolderId,omitempty"`
	FolderPath     string `json:"folderPath"`
	SortOrder      uint32 `json:"sortOrder"`
}

// TerminalHighlightRule 终端输出高亮规则: 关键字或正则命中后按指定颜色显示文字。
type TerminalHighlightRule struct {
	ID      string `json:"id"`
	Pattern string `json:"pattern"`
	// Regex 为 true 时按 Go 正则编译; 否则按纯文本匹配。
	Regex bool `json:"regex"`
	// Color 前景色, 仅支持 #RRGGBB(xterm decoration 限制)。
	Color   string `json:"color"`
	Enabled bool   `json:"enabled"`
}

// TerminalCommandTip 命令语法提示(内置字典与用户自定义共用结构)。
type TerminalCommandTip struct {
	Name string `json:"name"`
	// Usage 语法示例, 如 "tar -czf <目标.tar.gz> <源目录...>"。
	Usage string `json:"usage"`
	Desc  string `json:"desc"`
}

// DefaultTerminalHighlights 内置高亮规则(日志级别/凭据/连接串/中文提示与 IP), 可在设置中增删改。
// 注意: 关键字不加前后词边界, 以便命中 RuntimeException、SQLException 等复合类名;
// (?i) 为 Go 风格行内标志, 前端会转换为 JS 的 i 标志。
func DefaultTerminalHighlights() []TerminalHighlightRule {
	return []TerminalHighlightRule{
		{ID: "builtin-error", Pattern: `(?i)(exception|error|fatal|panic|traceback|fail(ed|ure)?|denied|refused|timed?[ _-]?out|abort(ed)?|deadlock|leak(ed|ing)?|out of memory|no space|disk full|permission denied|disconnect(ed)?|异常|错误|失败|超时|拒绝|锁定|崩溃|无法|不能)`, Regex: true, Color: "#F87171", Enabled: true},
		{ID: "builtin-warn", Pattern: `(?i)(warn(ing)?|deprecated|retry(ing)?|slow|degraded|警告|重试|降级|缓慢)`, Regex: true, Color: "#FBBF24", Enabled: true},
		{ID: "builtin-info", Pattern: `(?i)(info|notice|debug|trace|verbose)`, Regex: true, Color: "#38BDF8", Enabled: true},
		{ID: "builtin-success", Pattern: `(?i)(success(ful(ly)?)?|succeed(ed)?|\bok\b|done\b|成功|完成|正常)`, Regex: true, Color: "#34D399", Enabled: true},
		{ID: "builtin-credential", Pattern: `(?i)(username|user(name)?|passwd|password|passphrase|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential|auth\b|用户名|用户|密码|口令|密钥|凭据|账号|权限|授权)`, Regex: true, Color: "#FB923C", Enabled: true},
		{ID: "builtin-url", Pattern: `(?i)(jdbc:[a-z0-9]+://|mongodb://|redis://|mysql://|postgres(ql)?://|https?://|ftp://|ssh://)`, Regex: true, Color: "#22D3EE", Enabled: true},
		{ID: "builtin-ip", Pattern: `\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`, Regex: true, Color: "#C084FC", Enabled: true},
	}
}

// AppSettings 全局设置(settings.json, 单对象)。
type AppSettings struct {
	Theme      string `json:"theme"`
	Skin       string `json:"skin,omitempty"`
	SkinColor  string `json:"skinColor,omitempty"`
	FontSize   uint16 `json:"fontSize"`
	Language   string `json:"language"`
	EditorPath string `json:"editorPath,omitempty"`
	// SftpEditorAutoSave 内置远程编辑器是否在停止输入后自动保存。
	SftpEditorAutoSave bool `json:"sftpEditorAutoSave"`
	// SftpEditorAutoSaveMs 自动保存延迟(毫秒, 500-5000)。
	SftpEditorAutoSaveMs uint32 `json:"sftpEditorAutoSaveMs"`
	// SftpEditorMaxBytes 可在线编辑的文件大小上限(字节, 1MB-20MB)。
	SftpEditorMaxBytes uint32 `json:"sftpEditorMaxBytes"`
	MonitorInterval    uint32 `json:"monitorInterval"`
	// MonitorIntervalMigrated 标记采集间隔已完成「旧默认 5s → 新默认 10s」一次性迁移。
	MonitorIntervalMigrated bool   `json:"monitorIntervalMigrated,omitempty"`
	CPUAlertThreshold       uint8  `json:"cpuAlertThreshold"`
	MemoryAlertThreshold    uint8  `json:"memoryAlertThreshold"`
	X11Enabled              bool   `json:"x11Enabled"`
	X11VcxsrvPath           string `json:"x11VcxsrvPath,omitempty"`
	MasterPasswordEnabled   bool   `json:"masterPasswordEnabled"`
	RememberMasterPassword  bool   `json:"rememberMasterPassword"`
	PasswordPolicy          string `json:"passwordPolicy,omitempty"`
	PasswordSavePolicy      string `json:"passwordSavePolicy"`
	ProxyTimeout            uint32 `json:"proxyTimeout"`
	ClientFingerprint       string `json:"clientFingerprint"`
	CustomClientBanner      string `json:"customClientBanner"`

	// KeepAliveEnabled 全局连接保活总开关, 默认开启。
	KeepAliveEnabled bool `json:"keepAliveEnabled"`
	// KeepAliveSecs 全局保活间隔(秒), 默认 30。
	KeepAliveSecs uint32 `json:"keepAliveSecs"`
	// KeepAliveMethod 全局保活方式: transport(SSH协议层) | nullByte(发送空字符)。
	KeepAliveMethod string `json:"keepAliveMethod"`

	// SSHDefaultAuthMethod SSH 新建会话默认认证方式: password | publickey | keyboard-interactive。
	SSHDefaultAuthMethod string `json:"sshDefaultAuthMethod,omitempty"`
	// SSHPasswordCredentialID 密码认证未指定凭据时使用的全局默认密码凭据。
	SSHPasswordCredentialID string `json:"sshPasswordCredentialId,omitempty"`
	// SSHPrivateKeyCredentialID 公钥认证未指定凭据时使用的全局默认私钥凭据。
	SSHPrivateKeyCredentialID string `json:"sshPrivateKeyCredentialId,omitempty"`
	// VerifySSHHostKey 是否校验 SSH 服务器主机密钥(known_hosts, 首次连接需确认指纹)。
	// 默认关闭: 本机/内网直达场景不弹确认、不写 known_hosts; 开启后启用 TOFU 校验。
	VerifySSHHostKey bool `json:"verifySshHostKey"`

	// TerminalTheme 终端配色方案 id(terminalThemes 预设), 默认 termlink。
	TerminalTheme string `json:"terminalTheme,omitempty"`
	// TerminalHighlightEnabled 终端输出关键字/正则高亮总开关。
	TerminalHighlightEnabled bool `json:"terminalHighlightEnabled"`
	// TerminalHighlights 高亮规则(内置 4 条, 可增删改)。
	TerminalHighlights []TerminalHighlightRule `json:"terminalHighlights,omitempty"`
	// TerminalCompletionEnabled 命令/路径候选提示总开关。
	TerminalCompletionEnabled bool `json:"terminalCompletionEnabled"`
	// TerminalInlineSuggestion 行尾内联幽灵建议(灰色补全后缀, → 接受)。
	TerminalInlineSuggestion bool `json:"terminalInlineSuggestion"`
	// TerminalCustomCommands 用户追加的命令语法提示(优先于内置字典展示)。
	TerminalCustomCommands []TerminalCommandTip `json:"terminalCustomCommands,omitempty"`

	// AISshMaxSteps SSH AI 助手单次对话最大工具调用轮次(0 表示默认 30, 后端上限 200)。
	AISshMaxSteps int `json:"aiSshMaxSteps,omitempty"`

	// PluginPythonPath 插件 Python 脚本运行时路径(留空自动在 PATH 中探测 python / python3)。
	PluginPythonPath string `json:"pluginPythonPath,omitempty"`

	// BrowserAgent 代理浏览器选择: edge | chrome | 360 | custom; 留空自动探测 Edge → Chrome。
	BrowserAgent string `json:"browserAgent,omitempty"`
	// BrowserCustomPath 自定义浏览器可执行文件路径(BrowserAgent=custom 时生效)。
	BrowserCustomPath string `json:"browserCustomPath,omitempty"`
	// BrowserProfileMode 浏览器 profile 默认模式: session(会话独立) | global(日常浏览器 profile)。
	BrowserProfileMode string `json:"browserProfileMode,omitempty"`
}

// DefaultAppSettings 返回默认设置。
func DefaultAppSettings() AppSettings {
	return AppSettings{
		Theme: "dark",
		// 默认应用皮肤改为 One Dark(2026-12-19 需求); 老配置 skin 为空时前端亦回退到 one-dark。
		Skin:                      "one-dark",
		FontSize:                  14,
		Language:                  "zh-CN",
		MonitorInterval:           10,
		SftpEditorAutoSave:        true,
		SftpEditorAutoSaveMs:      1200,
		SftpEditorMaxBytes:        5 << 20,
		CPUAlertThreshold:         80,
		MemoryAlertThreshold:      85,
		PasswordSavePolicy:        "ask",
		ProxyTimeout:              60,
		ClientFingerprint:         "xshell",
		MasterPasswordEnabled:     false,
		KeepAliveEnabled:          true,
		KeepAliveSecs:             30,
		KeepAliveMethod:           KeepAliveTransport,
		SSHDefaultAuthMethod:      AuthPassword,
		TerminalTheme:             "termlink",
		TerminalHighlightEnabled:  true,
		TerminalHighlights:        DefaultTerminalHighlights(),
		TerminalCompletionEnabled: true,
		TerminalInlineSuggestion:  true,
		AISshMaxSteps:             30,
		BrowserAgent:              BrowserAgentEdge,
		BrowserProfileMode:        BrowserProfileSession,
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
	// UID/GID 数值属主(用于权限/归属弹窗预填, 名称解析失败时回退展示)。
	UID uint32 `json:"uid,omitempty"`
	GID uint32 `json:"gid,omitempty"`
	// 软链接信息: IsSymlink 表示条目本身是符号链接(IsDir 对链接恒为 false)。
	IsSymlink bool `json:"isSymlink,omitempty"`
	// LinkTarget 链接指向的绝对路径(相对目标已按所在目录解析)。
	LinkTarget string `json:"linkTarget,omitempty"`
	// LinkIsDir 链接目标是否为目录(断链时为 false)。
	LinkIsDir bool `json:"linkIsDir,omitempty"`
	// LinkBroken 链接目标不存在或无法读取。
	LinkBroken bool `json:"linkBroken,omitempty"`
}

// ElevateResult SSH 提权执行结果(前端用于提示)。
type ElevateResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// SetDataDirResult set_data_dir 返回。
type SetDataDirResult struct {
	OK             bool `json:"ok"`
	Migrated       int  `json:"migrated"`
	AlreadyHasData bool `json:"alreadyHasData"`
}
