// Package vncx 实现内置 RFB(VNC) 客户端: 握手、安全认证、帧缓冲解码与输入事件发送。
// 一期支持 RFB 3.3/3.7/3.8、None / VNC Authentication(DES)、Raw/CopyRect/Hextile/ZRLE/Tight 编码。
package vncx

// 安全认证模式(会话配置 authMode)。
const (
	AuthModeAuto = "auto" // 自动探测: 优先 None, 其次 VNC 密码
	AuthModeNone = "none" // 无认证
	AuthModeVNC  = "vnc"  // VNC 密码(DES 挑战)
)

// 状态值(与前端/events 约定一致)。
const (
	StatusConnecting   = "connecting"
	StatusConnected    = "connected"
	StatusDisconnected = "disconnected"
	StatusError        = "error"
)

// Options VNC 会话参数(前端解析 extra["vnc"] 后传入, 不落日志)。
type Options struct {
	// AuthMode auto | none | vnc
	AuthMode string `json:"authMode,omitempty"`
	// Shared true=共享会话(不踢掉其它客户端), false=独占。
	Shared bool `json:"shared"`
	// ReadOnly 只读模式: 后端同时拒绝鼠标/键盘输入。
	ReadOnly bool `json:"readOnly,omitempty"`
	// ClipboardSync 是否允许剪贴板双向同步(前端提示用, 后端总是接受发送请求)。
	ClipboardSync bool `json:"clipboardSync"`
	// Quality Tight JPEG 质量等级 0-9(0 表示不指定, 使用服务端默认)。
	Quality int `json:"quality,omitempty"`
	// Compression Tight 压缩等级 0-9(0 表示不指定)。
	Compression int `json:"compression,omitempty"`
	// ScaleMode / CustomScale / ColorDepth 为前端展示偏好, 后端仅原样接收不参与协议。
	ScaleMode   string  `json:"scaleMode,omitempty"`
	CustomScale float64 `json:"customScale,omitempty"`
	ColorDepth  int     `json:"colorDepth,omitempty"`
}

// ConnectRequest VNC 连接请求(由前端按会话配置/临时目标构造)。
type ConnectRequest struct {
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Username string  `json:"username,omitempty"`
	Password string  `json:"password,omitempty"`
	Options  Options `json:"options"`
}
