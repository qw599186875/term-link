//go:build windows

package xshx

import (
	"errors"
	"os"
	"os/user"
	"strings"

	"golang.org/x/sys/windows"
)

// currentIdentity 获取当前 Windows 账户名(不含域名)与用户 SID。
func currentIdentity() (userName, sid string, err error) {
	token := windows.GetCurrentProcessToken()
	if token == 0 {
		return "", "", errors.New("无法打开当前进程令牌")
	}
	tu, err := token.GetTokenUser()
	if err != nil || tu == nil || tu.User.Sid == nil {
		return "", "", errors.New("获取当前用户 SID 失败")
	}
	sid = tu.User.Sid.String()

	// 账户名取当前登录用户名并去掉域名前缀。
	name := ""
	if u, uerr := user.Current(); uerr == nil {
		name = u.Username
	}
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		name = os.Getenv("USERNAME")
	}
	if name == "" {
		return "", "", errors.New("获取当前账户名失败")
	}
	return name, sid, nil
}

// decryptWithCurrentIdentity 使用当前 Windows 账户与 SID 解密密文。
func decryptWithCurrentIdentity(encoded, version string) (string, error) {
	u, sid, err := currentIdentity()
	if err != nil {
		return "", err
	}
	return DecryptPassword(encoded, version, u, sid)
}
