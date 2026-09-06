package model

// TunnelType 隧道类型。
const (
	TunnelLocal   = "local"
	TunnelRemote  = "remote"
	TunnelDynamic = "dynamic"
)

// ProxyRule 动态 SOCKS 隧道分流规则。
type ProxyRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Application string `json:"application"`
	TargetHost  string `json:"targetHost"`
	TargetPort  uint16 `json:"targetPort"`
	Action      string `json:"action"` // "proxy" | "direct"
	SortOrder   uint32 `json:"sortOrder"`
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
	SortOrder          uint32      `json:"sortOrder"`
	CreatedAt          string      `json:"createdAt"`
	UpdatedAt          string      `json:"updatedAt"`
}

// TunnelRunState 隧道运行状态(不持久化)。
type TunnelRunState struct {
	ID        string `json:"id"`
	Running   bool   `json:"running"`
	PID       uint32 `json:"pid,omitempty"`
	LocalPort uint16 `json:"localPort,omitempty"`
	Error     string `json:"error,omitempty"`
	StartTime string `json:"startTime,omitempty"`
}
