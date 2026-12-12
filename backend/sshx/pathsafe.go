// 远端命令与路径安全工具: 所有通过 shell 执行的 SFTP 扩展操作
// (递归 chmod/chown、rm 快速删除)都必须经过这里的校验与引用, 防止命令注入与误删。
package sshx

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// 提权方式常量(ConnectRequest.ElevateMode)。
const (
	modeSudo = "sudo"
	modeSu   = "su"
)

// 禁止删除/递归修改的一级系统目录。
// 仅拦截“一级目录本身”, 允许操作这些目录下的具体子项(例如 /etc/nginx/nginx.conf)。
var protectedRootDirs = map[string]bool{
	"bin": true, "boot": true, "dev": true, "etc": true,
	"lib": true, "lib32": true, "lib64": true, "libx32": true,
	"proc": true, "root": true, "run": true, "sbin": true,
	"sys": true, "usr": true, "var": true,
}

// shellQuote 以 POSIX 单引号规则引用任意字符串:
// 单引号本身写成 '\” , 其余字符(含空格/$/反引号/分号/换行外的特殊符)原样保留。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// validateRemotePath 校验远端路径: 必须为绝对路径, 不含 NUL/换行/回车,
// 并返回 path.Clean 归一化后的结果。拒绝空路径与未归一化的相对片段,
// 避免 shell 层面出现歧义或注入。
func validateRemotePath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("路径为空")
	}
	if strings.ContainsAny(raw, "\x00\r\n") {
		return "", errors.New("路径包含非法字符(空字符/换行)")
	}
	if !strings.HasPrefix(raw, "/") {
		return "", errors.New("路径必须是绝对路径")
	}
	clean := path.Clean(raw)
	if clean != "/" && strings.HasSuffix(raw, "/") {
		// 允许用户输入尾斜杠, 统一去掉
		raw = strings.TrimRight(raw, "/")
	}
	if strings.Contains(clean, "/../") || strings.HasSuffix(clean, "/..") {
		return "", errors.New("路径不允许包含 .. 片段")
	}
	return clean, nil
}

// isRootPath 判断归一化路径是否为根目录。
func isRootPath(p string) bool {
	return p == "" || p == "/"
}

// firstLevelName 返回一级目录名; 非一级路径返回空串。
func firstLevelName(p string) string {
	t := strings.Trim(p, "/")
	if t == "" || strings.Contains(t, "/") {
		return ""
	}
	return t
}

// isProtectedRootPath 判断是否是不允许删除的系统一级目录。
func isProtectedRootPath(p string) bool {
	return isRootPath(p) || protectedRootDirs[firstLevelName(p)]
}

// validateOwnershipToken 校验用户名/组名/数字 id。
// 允许字母、数字、_ . @ -, 数字 id 与名称共用同一套字符集。
func validateOwnershipToken(v, kind string) error {
	if v == "" {
		return nil
	}
	for _, r := range v {
		ok := r == '_' || r == '.' || r == '@' || r == '-' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return fmt.Errorf("%s包含非法字符", kind)
		}
	}
	return nil
}

// validOctalMode 校验权限八进制: 3~4 位, 仅 0-7。
func validOctalMode(mode string) bool {
	if len(mode) < 3 || len(mode) > 4 {
		return false
	}
	for _, r := range mode {
		if r < '0' || r > '7' {
			return false
		}
	}
	return true
}
