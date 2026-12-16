package keysx

import (
	"encoding/base64"
	"strings"

	"golang.org/x/crypto/ssh"
)

func base64Decode(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

// PublicKeyBody 提取公钥主体(type + base64), 忽略注释与前后空白; 无法解析返回空串。
func PublicKeyBody(authorizedKey string) string {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(authorizedKey)))
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(ssh.MarshalAuthorizedKey(pub)))
	if len(fields) < 2 {
		return ""
	}
	return fields[0] + " " + fields[1]
}

// CountMatchingKeys 统计 authorized_keys 文本中与给定公钥主体相同的行数(忽略注释)。
func CountMatchingKeys(authorizedText, publicKey string) int {
	body := PublicKeyBody(publicKey)
	if body == "" {
		return 0
	}
	count := 0
	for _, line := range strings.Split(authorizedText, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if PublicKeyBody(t) == body {
			count++
		}
	}
	return count
}

// AuthorizedKeyLine 规范化公钥授权行(type + base64 + 可选注释)。
func AuthorizedKeyLine(publicKey, comment string) string {
	body := PublicKeyBody(publicKey)
	if body == "" {
		return strings.TrimSpace(publicKey)
	}
	comment = strings.TrimSpace(comment)
	if comment != "" {
		return body + " " + comment
	}
	return body
}

// DecodeBase64 仅用于集中处理简单解码场景(避免各调用处重复导入)。
func DecodeBase64(s string) ([]byte, error) {
	return base64Decode(s)
}
