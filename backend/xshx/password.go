package xshx

import (
	"crypto/md5"
	"crypto/rc4"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrPasswordUnavailable 表示 Xshell 密码无法用当前机器账户解密。
var ErrPasswordUnavailable = errors.New("无法解密 Xshell 密码")

// legacyPassKey Xshell 5.0 及更早版本使用的固定 RC4 密钥(MD5("!X@s#h$e%l^l&"))。
var legacyPassKey = func() []byte {
	sum := md5.Sum([]byte("!X@s#h$e%l^l&"))
	return sum[:]
}()

// parseXshellVersion 解析 "7.1" / "7.0.0123" 形式版本号, 返回主/次版本。
func parseXshellVersion(version string) (major, minor int, ok bool) {
	v := strings.TrimSpace(version)
	if v == "" {
		return 0, 0, false
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 {
		return 0, 0, false
	}
	maj, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, false
	}
	major = maj
	if len(parts) > 1 {
		if mn, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
			minor = mn
		}
	}
	return major, minor, true
}

// reverseString 反转字符串字节序(SID 等 ASCII 文本等价于反转字符)。
func reverseString(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// passKey 描述一种 RC4 候选密钥及其生成方式。
type passKey struct {
	name string
	key  []byte
}

// candidateKeys 按 xsh 版本返回候选密钥顺序(优先对应版本规则, 再尝试其它规则兜底)。
func candidateKeys(version, user, sid string) []passKey {
	legacy := passKey{"legacy", legacyPassKey}
	var bySID, byUserSID, byRevSIDUser *passKey
	if sid != "" {
		sum := sha256.Sum256([]byte(sid))
		bySID = &passKey{"sid", sum[:]}
	}
	if user != "" && sid != "" {
		sumUser := sha256.Sum256([]byte(user + sid))
		byUserSID = &passKey{"user+sid", sumUser[:]}
		sumRev := sha256.Sum256([]byte(reverseString(sid) + user))
		byRevSIDUser = &passKey{"reverse(sid)+user", sumRev[:]}
	}
	var order []passKey
	add := func(k *passKey) {
		if k != nil {
			order = append(order, *k)
		}
	}
	major, minor, ok := parseXshellVersion(version)
	switch {
	case ok && (major > 7 || (major == 7 && minor >= 1)):
		add(byRevSIDUser)
		add(byUserSID)
		add(bySID)
		add(&legacy)
	case ok && (major > 5 || (major == 5 && minor > 2)):
		add(byUserSID)
		add(byRevSIDUser)
		add(bySID)
		add(&legacy)
	case ok && (major == 5 && minor >= 1):
		add(bySID)
		add(byUserSID)
		add(byRevSIDUser)
		add(&legacy)
	default:
		add(&legacy)
		add(bySID)
		add(byUserSID)
		add(byRevSIDUser)
	}
	return order
}

// rc4Crypt 执行 RC4 加解密(加解密同一操作)。
func rc4Crypt(key, data []byte) ([]byte, error) {
	c, err := rc4.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out, nil
}

// isPrintablePassword 判断解密结果是否为可读文本(拒绝二进制/控制字符乱码)。
func isPrintablePassword(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// DecryptPassword 解密 Xshell 密码密文。
// 密文 Base64 解码后末尾 32 字节为明文 SHA-256 校验和, 前段为 RC4 密文;
// 依次尝试按版本规则生成的候选密钥, 校验和命中后还要求明文为可读文本。
// user 为当前 Windows 账户名(不含域名), sid 为当前用户 SID 字符串。
func DecryptPassword(encoded, version, user, sid string) (string, error) {
	cleaned := strings.Join(strings.Fields(encoded), "")
	if cleaned == "" {
		return "", fmt.Errorf("%w：密码密文为空", ErrPasswordUnavailable)
	}
	raw, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		if r, rerr := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); rerr == nil {
			raw = r
		} else {
			return "", fmt.Errorf("%w：密文不是合法的 Base64 文本", ErrPasswordUnavailable)
		}
	}
	if len(raw) < sha256.Size {
		return "", fmt.Errorf("%w：密文长度异常", ErrPasswordUnavailable)
	}
	cipherText := raw[:len(raw)-sha256.Size]
	checksum := raw[len(raw)-sha256.Size:]

	var plain []byte
	matched := false
	for _, cand := range candidateKeys(version, user, sid) {
		if len(cand.key) == 0 {
			continue
		}
		dec, derr := rc4Crypt(cand.key, cipherText)
		if derr != nil {
			continue
		}
		sum := sha256.Sum256(dec)
		if len(sum) == len(checksum) && string(sum[:]) == string(checksum) {
			plain = dec
			matched = true
			break
		}
	}
	if !matched {
		return "", fmt.Errorf("%w：校验未通过（可能由其他机器/账户生成，或受 Xshell 主密码保护）", ErrPasswordUnavailable)
	}
	if !isPrintablePassword(plain) {
		return "", fmt.Errorf("%w：解密结果不是可读文本（可能受主密码或二次加密保护）", ErrPasswordUnavailable)
	}
	return string(plain), nil
}
