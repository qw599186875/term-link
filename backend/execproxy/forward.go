package execproxy

import (
	"errors"

	"golang.org/x/crypto/ssh"
)

// probeTarget 转发能力探测目标: 只用来区分「通道被策略拒绝」与「目标不可达」,
// 127.0.0.1:9(discard) 通常无服务监听, 允许转发时服务端会返回 connect failed。
const probeTarget = "127.0.0.1:9"

// IsForwardProhibited 判断错误是否为服务端策略禁止 TCP 转发(Prohibited)。
func IsForwardProhibited(err error) bool {
	var oce *ssh.OpenChannelError
	return errors.As(err, &oce) && oce.Reason == ssh.Prohibited
}

// ProbeForwarding 探测服务器是否允许 direct-tcpip 转发。
// 返回 allowed=false 时 message 为服务器拒绝原因; 其它建连失败(如连接被拒)
// 说明转发通道本身可用, 按允许处理。
func ProbeForwarding(client *ssh.Client) (allowed bool, message string) {
	if client == nil {
		return false, "SSH 会话未连接"
	}
	conn, err := client.Dial("tcp", probeTarget)
	if err == nil {
		_ = conn.Close()
		return true, ""
	}
	var oce *ssh.OpenChannelError
	if errors.As(err, &oce) && oce.Reason == ssh.Prohibited {
		return false, "服务器禁止 TCP 转发(" + oce.Error() + ")"
	}
	return true, ""
}
