// Package cygwinx 检测本机 Cygwin/MSYS 安装, 供本地终端选择使用。
package cygwinx

// Info 检测结果。
type Info struct {
	Found   bool   `json:"found"`
	Root    string `json:"root,omitempty"`
	Bash    string `json:"bash,omitempty"`
	Version string `json:"version,omitempty"`
}
