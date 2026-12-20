//go:build !windows && !linux && !darwin

package crypto

// BootID 返回当前系统启动标识; 其余平台暂不提供启动标识, 固定返回 unknown。
func BootID() string {
	return "unknown"
}
