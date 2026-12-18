package model

// 会话浏览器代理模式。
const (
	// BrowserModeDirect 服务器允许 TCP 转发, 走 direct-tcpip 通道。
	BrowserModeDirect = "direct"
	// BrowserModeExec 服务器禁止 TCP 转发, 经 exec 通道兼容代理。
	BrowserModeExec = "exec"
)

// BrowserStatus 会话浏览器运行状态。
type BrowserStatus struct {
	SessionID  string `json:"sessionId"`
	Running    bool   `json:"running"`
	Mode       string `json:"mode,omitempty"`
	Backend    string `json:"backend,omitempty"` // exec 模式下实际后端: python3 / python / helper
	Browser    string `json:"browser,omitempty"` // 实际拉起的浏览器: Edge / Chrome
	PID        int    `json:"pid,omitempty"`
	Port       int    `json:"port,omitempty"`
	ProfileDir string `json:"profileDir,omitempty"`
	StartTime  string `json:"startTime,omitempty"`
}

// BrowserOpenResult 打开会话浏览器的结果。
type BrowserOpenResult struct {
	// NeedExecConfirm 为 true 表示探测到服务器禁止 TCP 转发, 需要前端二次确认后
	// 以 allowExec=true 重新调用才会启用 exec 兼容模式。
	NeedExecConfirm bool `json:"needExecConfirm"`
	// Message 探测/确认提示信息(如服务器拒绝原因)。
	Message string `json:"message,omitempty"`
	// Status 浏览器当前状态(已启动或已存在时返回)。
	Status BrowserStatus `json:"status"`
}
