package model

// XshellLaunch 一次通过 .xsh 文件启动连接的结果。
// 由前端取走后注册为内存临时会话并打开标签(不写入 sessions.json)。
type XshellLaunch struct {
	// Session 解析出的临时会话配置(ID 以 xsh- 开头, 仅本次运行有效)。
	Session SessionConfig `json:"session"`
	// SourcePath 来源 xsh 文件绝对路径。
	SourcePath string `json:"sourcePath"`
	// Warning 不影响加载但需要提示用户的警告(密码无法解密、代理忽略等)。
	Warning string `json:"warning,omitempty"`
	// Error 无法打开该 xsh 会话的原因(解析失败、协议不支持等)。
	Error string `json:"error,omitempty"`
}
