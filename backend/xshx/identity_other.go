//go:build !windows

package xshx

import "errors"

// currentIdentity 非 Windows 平台不支持读取 Windows 用户 SID。
func currentIdentity() (userName, sid string, err error) {
	return "", "", errors.New("仅 Windows 支持读取当前账户 SID 解密 Xshell 密码")
}

// decryptWithCurrentIdentity 非 Windows 平台直接返回不可用。
func decryptWithCurrentIdentity(encoded, version string) (string, error) {
	_, _, err := currentIdentity()
	return "", err
}
