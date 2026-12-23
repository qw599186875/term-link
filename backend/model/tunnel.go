package model

// TunnelType 隧道类型。
const (
	TunnelLocal   = "local"
	TunnelRemote  = "remote"
	TunnelDynamic = "dynamic"
)

// 动态隧道转发模式。
const (
	// ForwardModeDirect 经 SSH direct-tcpip 直接转发(旧配置缺失字段时的兼容默认值)。
	ForwardModeDirect = "direct"
	// ForwardModeExec 强制经 SSH exec 通道多路复用转发(服务器禁止 TCP 转发时可用)。
	ForwardModeExec = "exec"
	// ForwardModeAuto 优先 direct-tcpip, 探测/连接发现服务端禁止转发时自动降级为 exec。
	ForwardModeAuto = "auto"
)

// ProxyRule 动态 SOCKS 隧道分流规则。
type ProxyRule struct {
	ID string `json:"id"`
	// Name 规则名(可空, 空时用范围文本代替, 仅用于展示与日志)。
	Name string `json:"name"`
	// Application 备注字段, 暂不参与匹配(SOCKS5 不携带进程信息)。
	Application string `json:"application"`
	// Scope 代理范围表达式, 如 "10.0.2.1:10022;192.168.5.0/24;*.corp"。
	// 分段用分号分隔, 单段 host[:portspec]; 不写端口表示所有端口。
	Scope string `json:"scope,omitempty"`
	// TargetHost/TargetPort 兼容旧数据: Scope 为空时按 host + port 还原为一段范围。
	TargetHost string `json:"targetHost"`
	TargetPort uint16 `json:"targetPort"`
	Action     string `json:"action"` // "proxy" | "direct"
	SortOrder  uint32 `json:"sortOrder"`
}

// TunnelConfig SSH 隧道配置(tunnels.json)。
type TunnelConfig struct {
	ID                 string      `json:"id"`
	Name               string      `json:"name"`
	TunnelType         string      `json:"tunnelType"`
	SSHSessionID       string      `json:"sshSessionId"`
	LocalHost          string      `json:"localHost"`
	LocalPort          uint16      `json:"localPort"`
	RemoteHost         string      `json:"remoteHost"`
	RemotePort         uint16      `json:"remotePort"`
	AutoStart          bool        `json:"autoStart"`
	AutoReconnect      bool        `json:"autoReconnect"`
	ReconnectInterval  uint32      `json:"reconnectInterval"`
	Active             bool        `json:"active"`
	ProxyRules         []ProxyRule `json:"proxyRules"`
	ProxyDefaultAction string      `json:"proxyDefaultAction"`
	// ForwardMode 动态隧道转发模式: direct | exec | auto; 空值按 direct 兼容旧配置。
	ForwardMode string `json:"forwardMode,omitempty"`
	SortOrder   uint32 `json:"sortOrder"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// TunnelRunState 隧道运行状态(不持久化)。
type TunnelRunState struct {
	ID        string `json:"id"`
	Running   bool   `json:"running"`
	PID       uint32 `json:"pid,omitempty"`
	LocalPort uint16 `json:"localPort,omitempty"`
	Error     string `json:"error,omitempty"`
	StartTime string `json:"startTime,omitempty"`
	// ForwardMode 动态隧道当前实际承载模式: direct | exec(非动态隧道为空)。
	ForwardMode string `json:"forwardMode,omitempty"`
	// ForwardBackend exec 模式下远端后端标识: python3 | python | helper。
	ForwardBackend string `json:"forwardBackend,omitempty"`
	// NeedsRestart 运行中但配置里的监听/会话/类型/转发模式已改, 需重启才生效。
	NeedsRestart bool `json:"needsRestart,omitempty"`
}
