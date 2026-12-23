// Package events 定义后端 -> 前端的事件名常量与负载结构，
// 与前端 bridge/events.ts 一一对应。
package events

// 事件名常量。
const (
	SshStatus      = "ssh-status"
	SshData        = "ssh-data"
	SshAuthRequest = "ssh-auth-info-request"
	SshShellReady  = "ssh-shell-ready"
	// SshProgress SSH 连接/提权阶段进度, 用于终端连接遮罩逐行展示过程日志。
	SshProgress = "ssh-progress"

	TransferProgress = "transfer-progress"

	// SftpEditStatus 本机编辑器编辑会话状态变化(负载 model.SftpEditSession)。
	SftpEditStatus = "sftp-edit-status"

	// EditorCloseRequest 独立编辑窗口请求关闭但存在未保存修改(前端先确认再关闭)。
	EditorCloseRequest = "editor-close-request"

	// FilesDropped 主窗口收到系统文件拖入, 负载为路径与落点元素信息。
	FilesDropped = "tl-files-dropped"

	LocalTermData   = "local-term-data"
	LocalTermStatus = "local-term-status"

	TelnetData   = "telnet-data"
	TelnetStatus = "telnet-status"

	SerialData   = "serial-data"
	SerialStatus = "serial-status"

	MonitorData = "monitor-data"
	ServerLog   = "server-log"

	// MqMessage 消息队列订阅收到新消息(负载 model.MqMessage)。
	MqMessage = "mq-message"

	// DockerExecData / DockerExecExit 容器交互终端(docker exec -it)输出与退出。
	DockerExecData = "docker-exec-data"
	DockerExecExit = "docker-exec-exit"
	// DockerLogData / DockerLogExit 容器实时日志(docker logs -f)输出与结束。
	DockerLogData = "docker-log-data"
	DockerLogExit = "docker-log-exit"

	// VncStatus / VncFrame / VncClipboard / VncBell 内置 VNC(RFB) 客户端事件。
	VncStatus    = "vnc-status"
	VncFrame     = "vnc-frame"
	VncClipboard = "vnc-clipboard"
	VncBell      = "vnc-bell"

	// PluginStatus 插件状态变化(启动/停止/崩溃/安装/卸载), 负载 model.PluginStatusPayload。
	PluginStatus = "plugin-status"

	// UpdateProgress 在线更新包下载进度, 负载 UpdateProgressPayload。
	UpdateProgress = "update-progress"

	// XshellOpen 收到通过 .xsh 文件启动的临时会话(前端收到后调用 XshellTakeLaunches 取走)。
	XshellOpen = "xshell-open"

	// AISshStream SSH AI 助手流式过程事件(负载 model.AISshStreamPayload)。
	AISshStream = "ai-ssh-stream"

	// MonitorWindowClosed 独立监控窗口已关闭(负载 MonitorWindowClosedPayload),
	// 主窗口收到后清理该连接的监控状态, 避免残留「监控中」。
	MonitorWindowClosed = "monitor-window-closed"
)

// MonitorWindowClosedPayload 独立监控窗口关闭事件负载。
type MonitorWindowClosedPayload struct {
	ConnID string `json:"connId"`
	Window string `json:"window,omitempty"`
}

// UpdateProgressPayload 更新包下载进度负载。
// Total 未知时(服务端未返回 Content-Length)为 -1; Percent 0-100(未知时按已下载字节估算前为 0)。
type UpdateProgressPayload struct {
	Downloaded int64 `json:"downloaded"`
	Total      int64 `json:"total"`
	Percent    int   `json:"percent"`
}

// DockerStreamDataPayload docker exec/logs 流式输出负载(Data 序列化为 base64)。
type DockerStreamDataPayload struct {
	SessionID string `json:"sessionId"`
	Data      []byte `json:"data"`
}

// DockerStreamExitPayload docker exec/logs 会话结束负载。
// Status: exited(正常结束/有退出码) | error(异常) | closed(主动停止)
type DockerStreamExitPayload struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	ExitCode  int    `json:"exitCode,omitempty"`
	Message   string `json:"message,omitempty"`
}

// SshStatusPayload ssh-status 负载。
type SshStatusPayload struct {
	ConnectionID string `json:"connectionId"`
	SessionID    string `json:"sessionId"`
	Status       string `json:"status"`
	Message      string `json:"message,omitempty"`
	// DisconnectedAt 断开/失败时间(RFC3339), 仅 status=disconnected|error 时填充。
	DisconnectedAt string `json:"disconnectedAt,omitempty"`
	// 主机密钥校验失败(仅 status=error): 供前端弹窗展示指纹并决定是否信任。
	HostKeyHost        string `json:"hostKeyHost,omitempty"`
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
	HostKeyType        string `json:"hostKeyType,omitempty"`
	HostKeyChanged     bool   `json:"hostKeyChanged,omitempty"`
	// AuthFailed 认证阶段失败(缺少凭据/私钥不可用/密码错误等), 供前端弹密码框引导重新输入。
	AuthFailed bool `json:"authFailed,omitempty"`
}

// SshProgressPayload ssh-progress 负载: 连接/提权阶段进度消息。
type SshProgressPayload struct {
	ConnectionID string `json:"connectionId"`
	SessionID    string `json:"sessionId"`
	// Stage 阶段标识: prepare/auth/tcp/proxy/handshake/connected/ready/elevate。
	Stage   string `json:"stage"`
	Message string `json:"message"`
	// OK false 表示该阶段失败/中止。
	OK bool `json:"ok"`
}

// SshShellReadyPayload ssh-shell-ready 负载: shell 与 stdin 已就绪, 可安全执行登录脚本。
type SshShellReadyPayload struct {
	ConnectionID string `json:"connectionId"`
	SessionID    string `json:"sessionId"`
}

// TerminalDataPayload ssh-data 负载。Data 序列化为 base64(Go 默认 []byte JSON 规则)，
// 前端解码为 Uint8Array 写入 xterm。
type TerminalDataPayload struct {
	ConnectionID string `json:"connectionId"`
	SessionID    string `json:"sessionId"`
	Data         []byte `json:"data"`
}

// AuthPromptItem 键盘交互认证提示项。
type AuthPromptItem struct {
	Prompt string `json:"prompt"`
	Echo   bool   `json:"echo"`
}

// AuthInfoPayload ssh-auth-info-request 负载。
type AuthInfoPayload struct {
	RequestID    string           `json:"requestId"`
	Name         string           `json:"name"`
	Instructions string           `json:"instructions"`
	Prompts      []AuthPromptItem `json:"prompts"`
}

// LocalTermDataPayload local-term-data 负载。
type LocalTermDataPayload struct {
	TerminalID string `json:"terminalId"`
	Data       []byte `json:"data"`
}

// LocalTermStatusPayload local-term-status 负载。
// Status: "started" | "exited" | "error"
type LocalTermStatusPayload struct {
	TerminalID string `json:"terminalId"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
	ExitCode   *int32 `json:"exitCode,omitempty"`
}

// TelnetDataPayload telnet-data 负载。
type TelnetDataPayload struct {
	SessionID string `json:"sessionId"`
	Data      []byte `json:"data"`
}

// TelnetStatusPayload telnet-status 负载。
// Status: "connected" | "disconnected" | "error"
type TelnetStatusPayload struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
}

// SerialDataPayload serial-data 负载。
type SerialDataPayload struct {
	SessionID string `json:"sessionId"`
	Data      []byte `json:"data"`
}

// SerialStatusPayload serial-status 负载。
// Status: "connected" | "disconnected" | "error"
type SerialStatusPayload struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
}

// VncRect 一帧画面更新中的单个矩形, Data 为 RGBA 像素(宽*高*4, JSON base64)。
type VncRect struct {
	X    int    `json:"x"`
	Y    int    `json:"y"`
	W    int    `json:"w"`
	H    int    `json:"h"`
	Data []byte `json:"data"`
}

// VncFramePayload vnc-frame 负载: 桌面尺寸 + 本次更新的矩形列表(可空, 仅表示尺寸变化)。
type VncFramePayload struct {
	ConnectionID string    `json:"connectionId"`
	SessionID    string    `json:"sessionId,omitempty"`
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	Rects        []VncRect `json:"rects,omitempty"`
}

// VncStatusPayload vnc-status 负载。
// Status: "connecting" | "connected" | "disconnected" | "error"
type VncStatusPayload struct {
	ConnectionID string `json:"connectionId"`
	SessionID    string `json:"sessionId,omitempty"`
	Status       string `json:"status"`
	Message      string `json:"message,omitempty"`
	DesktopName  string `json:"desktopName,omitempty"`
}

// VncClipboardPayload vnc-clipboard 负载(远端剪贴板文本)。
type VncClipboardPayload struct {
	ConnectionID string `json:"connectionId"`
	SessionID    string `json:"sessionId,omitempty"`
	Text         string `json:"text"`
}

// VncBellPayload vnc-bell 负载(远端响铃提示)。
type VncBellPayload struct {
	ConnectionID string `json:"connectionId"`
	SessionID    string `json:"sessionId,omitempty"`
}
