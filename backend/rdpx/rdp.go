// Package rdpx RDP 连接: Windows 通过 cmdkey 写入凭据并拉起系统 mstsc.exe,
// 其他平台返回不支持提示。
package rdpx

// Request RDP 连接参数(来源: RDP 会话配置)。
type Request struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	Fullscreen bool   `json:"fullscreen"`
}

// CredName 返回 cmdkey 通用凭据名(按 host 唯一)。
func CredName(host string) string {
	if host == "" {
		return "TermLink_RDP"
	}
	return "TermLink_RDP_" + host
}
