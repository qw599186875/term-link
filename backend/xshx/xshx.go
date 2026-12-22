// Package xshx 解析 Xshell 会话文件(.xsh), 供 TermLink 兼容 xshell.exe xxx.xsh 调用方式。
package xshx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// INI 解析后的节 → 键值表(节名与键名均转为小写)。
type INI map[string]map[string]string

// Session 从 xsh 文件解析出的会话信息。
type Session struct {
	FileName            string // xsh 文件名(不含目录)
	Name                string // 会话名称: 优先 Description, 空则文件名去扩展名
	Description         string
	Protocol            string // 小写协议名(ssh / telnet / ...)
	Host                string
	Port                uint16
	Username            string
	Password            string // 解密得到的明文密码(解密失败为空)
	PasswordWarning     string // 密码不可用原因(为空表示无异常)
	AuthMethodList      string
	UserKey             string
	InitRemoteDirectory string
	FtpPort             uint16
	KeepAlive           bool
	KeepAliveInterval   uint32
	Proxy               string // [CONNECTION:PROXY] 中配置的代理(当前仅记录并提示)
	Version             string // xsh SessionInfo Version
	Warning             string // 不影响加载的警告汇总(多语言以“；”分隔)
}

// DecodeText 将 xsh 文件字节解码为文本。
// 支持 UTF-16LE/BE(带 BOM)、UTF-8(带/不带 BOM)、GB18030 回退及无 BOM 的 UTF-16LE 兜底。
func DecodeText(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", errors.New("文件内容为空")
	}
	var text string
	switch {
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) || bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		order := unicode.LittleEndian
		if raw[0] == 0xFE {
			order = unicode.BigEndian
		}
		decoded, err := unicode.UTF16(order, unicode.UseBOM).NewDecoder().Bytes(raw)
		if err != nil {
			return "", fmt.Errorf("UTF-16 解码失败: %w", err)
		}
		text = string(decoded)
	case bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}):
		text = string(raw[3:])
	case utf8.Valid(raw):
		text = string(raw)
	default:
		// 优先尝试 GB18030(中文 Windows 常见 ANSI 编码), 失败再尝试无 BOM 的 UTF-16LE。
		if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw); err == nil && utf8.Valid(decoded) {
			text = string(decoded)
		} else if len(raw)%2 == 0 && bytes.IndexByte(raw, 0) >= 0 {
			decoded, derr := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder().Bytes(raw)
			if derr != nil {
				return "", errors.New("无法识别 xsh 文件编码")
			}
			text = string(decoded)
		} else {
			return "", errors.New("无法识别 xsh 文件编码")
		}
	}
	return strings.TrimPrefix(text, "\uFEFF"), nil
}

// ParseINI 解析 INI 文本(节名/键名大小写不敏感, 值保留等号等内容)。
func ParseINI(text string) INI {
	ini := INI{}
	section := ""
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(strings.ReplaceAll(rawLine, "\r", ""))
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if ini[section] == nil {
				ini[section] = map[string]string{}
			}
			continue
		}
		if section == "" {
			continue
		}
		idx := strings.Index(line, "=")
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		if key == "" {
			continue
		}
		ini[section][key] = val
	}
	return ini
}

// Get 读取指定节与键的值(大小写不敏感)。
func (ini INI) Get(section, key string) string {
	sec, ok := ini[strings.ToLower(section)]
	if !ok {
		return ""
	}
	return sec[strings.ToLower(key)]
}

// firstNonEmpty 返回多个候选键中第一个非空的值。
func (ini INI) firstNonEmpty(section string, keys ...string) string {
	for _, k := range keys {
		if v := ini.Get(section, k); v != "" {
			return v
		}
	}
	return ""
}

// parsePort 解析端口号, 非法或越界返回默认值(0 表示使用调用方默认值)。
func parsePort(raw string) uint16 {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 || n > 65535 {
		return 0
	}
	return uint16(n)
}

// parsePositiveInt 解析正整数(失败返回 0)。
func parsePositiveInt(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// ParseFile 读取并解析 xsh 会话文件。
func ParseFile(path string) (*Session, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 xsh 文件失败: %w", err)
	}
	return ParseBytes(raw, filepath.Base(path))
}

// ParseBytes 解析 xsh 文件内容。
// 文件格式错误或缺少主机地址时返回 error; 密码不可解密、协议不支持等写入 Warning/PasswordWarning。
func ParseBytes(raw []byte, fileName string) (*Session, error) {
	text, err := DecodeText(raw)
	if err != nil {
		return nil, err
	}
	ini := ParseINI(text)
	if len(ini) == 0 {
		return nil, errors.New("文件内容不是有效的 xsh 会话配置")
	}
	if _, ok := ini["connection"]; !ok {
		return nil, errors.New("缺少 [CONNECTION] 配置节，不是有效的 xsh 会话文件")
	}

	s := &Session{
		FileName: fileName,
		Version:  ini.firstNonEmpty("sessioninfo", "version"),
	}
	s.Description = ini.firstNonEmpty("connection", "description")
	if s.Description == "" {
		s.Description = ini.Get("information", "description")
	}
	stem := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	s.Name = strings.TrimSpace(s.Description)
	if s.Name == "" {
		s.Name = strings.TrimSpace(stem)
	}
	if s.Name == "" {
		s.Name = "Xshell 会话"
	}

	protoRaw := strings.ToUpper(strings.TrimSpace(ini.Get("connection", "protocol")))
	if protoRaw == "" {
		protoRaw = "SSH"
	}
	switch protoRaw {
	case "SSH", "SSH2":
		s.Protocol = "ssh"
	case "TELNET":
		s.Protocol = "telnet"
	case "RLOGIN":
		s.Protocol = "rlogin"
	case "SERIAL":
		s.Protocol = "serial"
	default:
		s.Protocol = strings.ToLower(protoRaw)
	}

	s.Host = strings.TrimSpace(ini.Get("connection", "host"))
	if s.Host == "" {
		return nil, errors.New("xsh 会话未配置主机地址 Host")
	}
	s.Port = parsePort(ini.Get("connection", "port"))
	if s.Port == 0 {
		s.Port = 22
	}
	s.FtpPort = parsePort(ini.Get("connection", "ftpport"))

	const authSec = "connection:authentication"
	s.Username = ini.Get(authSec, "username")
	if s.Username == "" {
		s.Username = ini.Get("connection", "username")
	}
	s.AuthMethodList = ini.Get(authSec, "authmethodlist")
	s.UserKey = ini.Get(authSec, "userkey")
	s.InitRemoteDirectory = strings.TrimSpace(ini.Get("connection:ssh", "initremotedirectory"))

	// 保活: SendKeepAlive=1 时按 xsh 间隔开启会话级保活, 否则跟随全局设置。
	keepSec := "connection:keepalive"
	sendKeepAlive := ini.Get(keepSec, "sendkeepalive")
	if sendKeepAlive == "" {
		sendKeepAlive = ini.Get("connection", "sendkeepalive")
	}
	interval := parsePositiveInt(ini.Get(keepSec, "keepaliveinterval"))
	if interval == 0 {
		interval = parsePositiveInt(ini.Get(keepSec, "sendkeepaliveinterval"))
	}
	if interval == 0 {
		interval = parsePositiveInt(ini.Get("connection", "keepaliveinterval"))
	}
	if interval == 0 {
		interval = parsePositiveInt(ini.Get("connection", "sendkeepaliveinterval"))
	}
	if sendKeepAlive == "1" && interval > 0 {
		s.KeepAlive = true
		s.KeepAliveInterval = uint32(interval)
	}

	var warnings []string
	if s.Protocol != "ssh" {
		warnings = append(warnings, fmt.Sprintf("暂不支持 Xshell 协议 %s（当前仅支持 SSH）", protoRaw))
	}
	if ini.Get("connection:proxy", "startup") == "1" {
		if proxy := strings.TrimSpace(ini.Get("connection:proxy", "proxy")); proxy != "" {
			s.Proxy = proxy
			warnings = append(warnings, "xsh 配置了代理，当前暂不支持自动应用，已忽略")
		}
	}

	// 密码解密: 失败只记录原因, 不阻断会话创建(前端提示后仍可手动补齐)。
	if enc := strings.TrimSpace(ini.Get(authSec, "password")); enc != "" {
		pwd, perr := decryptWithCurrentIdentity(enc, s.Version)
		if perr != nil {
			s.PasswordWarning = perr.Error()
			warnings = append(warnings, "密码无法自动解密: "+perr.Error())
		} else {
			s.Password = pwd
		}
	}

	s.Warning = strings.Join(warnings, "；")
	return s, nil
}

// ExtractXshArgs 从命令行参数中提取 .xsh 文件路径(忽略 args[0] 可执行文件自身)。
// 相对路径按 cwd 解析; 去重并保持出现顺序。文件不存在不在此处过滤, 由后续解析提示错误。
func ExtractXshArgs(args []string, cwd string) []string {
	if len(args) <= 1 {
		return nil
	}
	out := make([]string, 0, 2)
	seen := map[string]bool{}
	for i := 1; i < len(args); i++ {
		raw := strings.TrimSpace(args[i])
		raw = strings.Trim(raw, `"'`)
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "-") {
			continue
		}
		if !strings.EqualFold(filepath.Ext(raw), ".xsh") {
			continue
		}
		full := raw
		if !filepath.IsAbs(full) && cwd != "" {
			full = filepath.Join(cwd, full)
		}
		full = filepath.Clean(full)
		key := strings.ToLower(full)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, full)
	}
	return out
}
