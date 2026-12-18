// Package events 定义后端 -> 前端的事件名常量与负载结构，
// 与前端 bridge/events.ts 一一对应。
package events

// 事件名常量。
const (
	SshStatus      = "ssh-status"
	SshData        = "ssh-data"
	SshAuthRequest = "ssh-auth-info-request"
	SshShellReady  = "ssh-shell-ready"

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
)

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
