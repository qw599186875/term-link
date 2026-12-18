package vncx

import "errors"

var (
	errBadChallenge = errors.New("VNC 认证挑战长度错误")
	// errTightUnderrun Tight zlib 流在服务端 flush 数据之外仍需输入(协议异常)。
	errTightUnderrun = errors.New("Tight 压缩流过短")
)
