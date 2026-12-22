package xshx

import (
	"crypto/rc4"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// encryptPassword 按指定规则合成 Xshell 密文(末尾 32 字节为明文 SHA-256 校验和)。
func encryptPassword(t *testing.T, plain, rule, user, sid string) string {
	t.Helper()
	var key []byte
	switch rule {
	case "legacy":
		key = legacyPassKey
	case "sid":
		sum := sha256.Sum256([]byte(sid))
		key = sum[:]
	case "userSID":
		sum := sha256.Sum256([]byte(user + sid))
		key = sum[:]
	case "reverseSIDUser":
		sum := sha256.Sum256([]byte(reverseString(sid) + user))
		key = sum[:]
	default:
		t.Fatalf("未知测试加密规则: %s", rule)
	}
	c, err := rc4.NewCipher(key)
	if err != nil {
		t.Fatalf("rc4.NewCipher: %v", err)
	}
	ct := make([]byte, len(plain))
	c.XORKeyStream(ct, []byte(plain))
	sum := sha256.Sum256([]byte(plain))
	buf := append(ct, sum[:]...)
	return base64.StdEncoding.EncodeToString(buf)
}

// 样本 xsh 文本(不含真实凭据, 密码由测试按版本规则合成)。
func sampleXshText(passwordCipher string, version string) string {
	return strings.Join([]string{
		"[CONNECTION]",
		"Description=跳板机测试",
		"Protocol=SSH",
		"Host=127.0.0.1",
		"Port=64187",
		"FtpPort=2121",
		"SendKeepAlive=1",
		"KeepAliveInterval=45",
		"",
		"[CONNECTION:AUTHENTICATION]",
		"UserName=ops",
		"Password=" + passwordCipher,
		"AuthMethodList=01",
		"UserKey=fake_rsa",
		"",
		"[CONNECTION:SSH]",
		"InitRemoteDirectory=/opt/app",
		"",
		"[CONNECTION:PROXY]",
		"StartUp=0",
		"Proxy=",
		"",
		"[SessionInfo]",
		"Version=" + version,
	}, "\r\n")
}

func TestDecodeText(t *testing.T) {
	content := "[CONNECTION]\r\nHost=127.0.0.1\r\nDescription=中文会话\r\n"

	utf16le := func() []byte {
		b, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(content))
		if err != nil {
			t.Fatalf("编码 UTF-16LE 失败: %v", err)
		}
		return b
	}()
	utf16be := func() []byte {
		b, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(content))
		if err != nil {
			t.Fatalf("编码 UTF-16BE 失败: %v", err)
		}
		return b
	}()
	gbk, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(content))
	if err != nil {
		t.Fatalf("编码 GB18030 失败: %v", err)
	}

	cases := []struct {
		name string
		raw  []byte
	}{
		{"UTF-16LE BOM", utf16le},
		{"UTF-16BE BOM", utf16be},
		{"UTF-8 BOM", append([]byte{0xEF, 0xBB, 0xBF}, []byte(content)...)},
		{"UTF-8 无 BOM", []byte(content)},
		{"GB18030", gbk},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeText(tc.raw)
			if err != nil {
				t.Fatalf("DecodeText: %v", err)
			}
			if !strings.Contains(got, "Host=127.0.0.1") || !strings.Contains(got, "中文会话") {
				t.Fatalf("解码内容异常: %q", got)
			}
		})
	}
	if _, err := DecodeText(nil); err == nil {
		t.Fatalf("空内容应报错")
	}
}

func TestParseINI(t *testing.T) {
	text := `; 注释
[CONNECTION]
Host=127.0.0.1
SSHCiphers=a:1,b:2

[SessionInfo]
Version=7.1
Description=含=等号的值
`
	ini := ParseINI(text)
	if got := ini.Get("connection", "host"); got != "127.0.0.1" {
		t.Fatalf("Get host = %q", got)
	}
	if got := ini.Get("CONNECTION", "SSHciphers"); got != "a:1,b:2" {
		t.Fatalf("Get 大小写不敏感失败: %q", got)
	}
	if got := ini.Get("sessioninfo", "description"); got != "含=等号的值" {
		t.Fatalf("值内等号应按首个等号分割: %q", got)
	}
	if got := ini.Get("nope", "x"); got != "" {
		t.Fatalf("不存在的节应返回空: %q", got)
	}
}

func TestParseBytesSession(t *testing.T) {
	const user = "admin"
	const sid = "S-1-5-21-111-222-333-1001"
	cipher := encryptPassword(t, "P@ss中文!", "reverseSIDUser", user, sid)
	text := sampleXshText(cipher, "7.1")
	raw, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	s, err := ParseBytes(raw, "xndc(SSH)@10.10.13.3.xsh")
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	if s.Name != "跳板机测试" || s.Protocol != "ssh" || s.Host != "127.0.0.1" || s.Port != 64187 {
		t.Fatalf("基础字段解析异常: %+v", s)
	}
	if s.Username != "ops" || s.AuthMethodList != "01" || s.UserKey != "fake_rsa" || s.FtpPort != 2121 {
		t.Fatalf("认证/端口字段解析异常: %+v", s)
	}
	if s.InitRemoteDirectory != "/opt/app" {
		t.Fatalf("InitRemoteDirectory 解析异常: %q", s.InitRemoteDirectory)
	}
	if !s.KeepAlive || s.KeepAliveInterval != 45 {
		t.Fatalf("保活解析异常: keep=%v interval=%d", s.KeepAlive, s.KeepAliveInterval)
	}
	if s.Version != "7.1" || !strings.Contains(s.Warning, "密码无法自动解密") {
		t.Fatalf("版本/警告异常: version=%q warning=%q", s.Version, s.Warning)
	}
	// 密码解密依赖本机账户/SID: 测试合成的 SID 与当前机器不同, 预期解密失败但不阻断解析。
	if s.Password != "" || s.PasswordWarning == "" {
		t.Fatalf("其他账户 SID 加密的密码应解密失败并给出原因: pwd=%q warn=%q", s.Password, s.PasswordWarning)
	}
}

func TestParseBytesDefaultsAndWarnings(t *testing.T) {
	// 缺少 Description / Protocol / Port 时的默认值
	text := "[CONNECTION]\nHost=10.0.0.5\n[CONNECTION:PROXY]\nStartUp=1\nProxy=socks5://127.0.0.1:1080\n"
	s, err := ParseBytes([]byte(text), "myserver.xsh")
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	if s.Name != "myserver" || s.Protocol != "ssh" || s.Port != 22 {
		t.Fatalf("默认值异常: %+v", s)
	}
	if s.Password != "" || s.PasswordWarning != "" {
		t.Fatalf("无密码时不应有密码告警: %+v", s)
	}
	if s.Proxy == "" || !strings.Contains(s.Warning, "代理") {
		t.Fatalf("代理配置应记录警告: %q", s.Warning)
	}
	// 非 SSH 协议: 记录不支持告警
	telnet := "[CONNECTION]\nProtocol=TELNET\nHost=10.0.0.6\nPort=23\n"
	s2, err := ParseBytes([]byte(telnet), "telnet.xsh")
	if err != nil {
		t.Fatalf("ParseBytes(telnet): %v", err)
	}
	if s2.Protocol != "telnet" || !strings.Contains(s2.Warning, "TELNET") {
		t.Fatalf("非 SSH 协议应记录告警: %+v", s2)
	}
	// 缺少 Host / 非 xsh 内容应报错
	if _, err := ParseBytes([]byte("[CONNECTION]\nPort=22\n"), "bad.xsh"); err == nil {
		t.Fatalf("缺少 Host 应报错")
	}
	if _, err := ParseBytes([]byte("not an ini"), "bad.xsh"); err == nil {
		t.Fatalf("非 xsh 内容应报错")
	}
}

func TestDecryptPasswordRules(t *testing.T) {
	const user = "admin"
	const sid = "S-1-5-21-772486788-3484093489-2546263820-1001"
	cases := []struct {
		name    string
		version string
		rule    string
		plain   string
	}{
		{"5.0 legacy", "5.0", "legacy", "legacy-pass-123"},
		{"5.1 sid", "5.1", "sid", "sid-pass"},
		{"5.2 sid", "5.2", "sid", "sid-pass-52"},
		{"6.0 userSID", "6.0", "userSID", "P@ssw0rd!"},
		{"7.0 userSID", "7.0", "userSID", "P@ssw0rd!70"},
		{"7.1 reverseSIDUser", "7.1", "reverseSIDUser", "P@ss中文!"},
		{"7.2 reverseSIDUser", "7.2", "reverseSIDUser", "another"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cipher := encryptPassword(t, tc.plain, tc.rule, user, sid)
			got, err := DecryptPassword(cipher, tc.version, user, sid)
			if err != nil {
				t.Fatalf("DecryptPassword: %v", err)
			}
			if got != tc.plain {
				t.Fatalf("解密结果 = %q, 期望 %q", got, tc.plain)
			}
		})
	}

	// 空密码可正确解密为 ""
	emptyCipher := encryptPassword(t, "", "reverseSIDUser", user, sid)
	if got, err := DecryptPassword(emptyCipher, "7.1", user, sid); err != nil || got != "" {
		t.Fatalf("空密码解密异常: got=%q err=%v", got, err)
	}

	// 错误账户/损坏密文/非 Base64 应返回 ErrPasswordUnavailable
	valid := encryptPassword(t, "secret", "reverseSIDUser", user, sid)
	if _, err := DecryptPassword(valid, "7.1", "other", sid); !errors.Is(err, ErrPasswordUnavailable) {
		t.Fatalf("错误账户应返回 ErrPasswordUnavailable: %v", err)
	}
	if _, err := DecryptPassword("not-base64!!!", "7.1", user, sid); !errors.Is(err, ErrPasswordUnavailable) {
		t.Fatalf("非法 Base64 应返回 ErrPasswordUnavailable: %v", err)
	}
	if _, err := DecryptPassword(base64.StdEncoding.EncodeToString([]byte("short")), "7.1", user, sid); !errors.Is(err, ErrPasswordUnavailable) {
		t.Fatalf("长度异常应返回 ErrPasswordUnavailable: %v", err)
	}

	// 校验和匹配但明文为二进制(例如二次保护): 应拒绝并提示非可读文本
	binPlain := []byte{0x00, 0x01, 0x02, 0xFF, 0xFE}
	key := sha256.Sum256([]byte(reverseString(sid) + user))
	c, _ := rc4.NewCipher(key[:])
	ct := make([]byte, len(binPlain))
	c.XORKeyStream(ct, binPlain)
	sum := sha256.Sum256(binPlain)
	binCipher := base64.StdEncoding.EncodeToString(append(ct, sum[:]...))
	if _, err := DecryptPassword(binCipher, "7.1", user, sid); !errors.Is(err, ErrPasswordUnavailable) || !strings.Contains(err.Error(), "不是可读文本") {
		t.Fatalf("二进制明文应被拒绝: %v", err)
	}
}

func TestExtractXshArgs(t *testing.T) {
	got := ExtractXshArgs([]string{
		`C:\Program Files\TermLink\TermLink.exe`,
		`"C:\Users\admin\Sessions\a.xsh"`,
		"-flag",
		"relative.xsh",
		"relative.XSH",
		`C:\Users\admin\Sessions\a.xsh`,
		"not-a-session.txt",
		`D:\other\b.xsh`,
	}, `C:\work`)
	want := []string{
		`C:\Users\admin\Sessions\a.xsh`,
		`C:\work\relative.xsh`,
		`D:\other\b.xsh`,
	}
	if len(got) != len(want) {
		t.Fatalf("提取数量 = %d, 期望 %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 项 = %q, 期望 %q", i, got[i], want[i])
		}
	}
	if got := ExtractXshArgs([]string{"termlink.exe"}, ""); got != nil {
		t.Fatalf("无参数应返回 nil: %#v", got)
	}
}
