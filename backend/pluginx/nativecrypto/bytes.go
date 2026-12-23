package nativecrypto

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// normalizeFormat 规范化编码格式名称: hex / base64 / base64url / utf8 / auto。
func normalizeFormat(raw, def string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hex":
		return "hex"
	case "base64", "b64":
		return "base64"
	case "base64url", "base64-url", "b64url", "urlsafe":
		return "base64url"
	case "utf8", "utf-8", "text":
		return "utf8"
	case "auto", "detect", "autodetect", "auto-detect":
		return "auto"
	}
	return def
}

// formatDisplayName 返回编码格式的中文显示名(用于状态提示)。
func formatDisplayName(format string) string {
	switch format {
	case "hex":
		return "Hex"
	case "base64":
		return "Base64"
	case "base64url":
		return "Base64 URL-safe"
	default:
		return "UTF-8 文本"
	}
}

// isHexDigits 判断字符串是否仅包含十六进制字符。
func isHexDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// isBase64Chars 判断字符串是否仅包含 Base64(或 URL-safe Base64)字符集。
func isBase64Chars(s string, urlSafe bool) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '='
		if urlSafe {
			ok = ok || c == '-' || c == '_'
		} else {
			ok = ok || c == '+' || c == '/'
		}
		if !ok {
			return false
		}
	}
	return true
}

// detectInputFormat 探测输入文本最可能的编码格式(用于解密/解码的输入自动识别)。
// 判断顺序: Hex → Base64 / Base64 URL-safe → UTF-8 文本。
// 启发式规则: 纯字母数字且长度不足 8 的文本视为普通文本, 避免把短英文单词误判为 Base64。
func detectInputFormat(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "utf8"
	}
	// 1) Hex: 允许空白、冒号、短横线分隔与 0x 前缀(不吞掉 Base64 URL-safe 的 '_' 与 '-' 之外字符)。
	hexText := strings.Join(strings.Fields(trimmed), "")
	hexText = strings.ReplaceAll(hexText, ":", "")
	hexText = strings.ReplaceAll(hexText, "-", "")
	if strings.HasPrefix(hexText, "0x") || strings.HasPrefix(hexText, "0X") {
		hexText = hexText[2:]
	}
	if len(hexText) >= 2 && len(hexText)%2 == 0 && isHexDigits(hexText) {
		return "hex"
	}
	// 2) Base64 / Base64 URL-safe: 去掉空白后按字符集与可解码性判断。
	b64 := strings.Join(strings.Fields(trimmed), "")
	hasURLChar := strings.ContainsAny(b64, "-_")
	hasStdChar := strings.ContainsAny(b64, "+/")
	hasPad := strings.Contains(b64, "=")
	if hasURLChar && !hasStdChar {
		if len(b64) >= 4 && isBase64Chars(b64, true) {
			if _, err := decodeBase64URLLoose(b64); err == nil {
				return "base64url"
			}
		}
	} else if hasStdChar || hasPad || (len(b64) >= 8 && len(b64)%4 != 1) {
		if isBase64Chars(b64, false) {
			if _, err := decodeBase64Loose(b64); err == nil {
				return "base64"
			}
		}
	}
	// 3) 其余按 UTF-8 文本处理。
	return "utf8"
}

// cleanHex 去除十六进制文本中的空白、冒号、短横线与 0x 前缀。
func cleanHex(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case ' ', '\t', '\r', '\n', ':', '-', '_':
			continue
		}
		b.WriteByte(c)
	}
	out := b.String()
	if strings.HasPrefix(out, "0x") || strings.HasPrefix(out, "0X") {
		out = out[2:]
	}
	return out
}

// decodeBase64Loose 宽松解析标准 Base64(允许空白、缺少末尾填充)。
func decodeBase64Loose(s string) ([]byte, error) {
	cleaned := strings.Join(strings.Fields(s), "")
	if cleaned == "" {
		return []byte{}, nil
	}
	if data, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	if data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
		return data, nil
	}
	if data, err := base64.URLEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	return nil, errors.New("Base64 文本格式不正确")
}

// decodeBase64URLLoose 宽松解析 URL-safe Base64(允许空白、缺少末尾填充)。
func decodeBase64URLLoose(s string) ([]byte, error) {
	cleaned := strings.Join(strings.Fields(s), "")
	if cleaned == "" {
		return []byte{}, nil
	}
	if data, err := base64.URLEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	if data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
		return data, nil
	}
	return nil, errors.New("Base64 URL-safe 文本格式不正确")
}

// decodeData 按格式解析输入数据(hex / base64 / base64url / utf8 / auto)。
func decodeData(text, format, label string) ([]byte, error) {
	switch normalizeFormat(format, "utf8") {
	case "auto":
		// 自动识别: 先探测最可能的格式再按该格式解析(用于解密/解码输入)。
		return decodeData(text, detectInputFormat(text), label)
	case "hex":
		cleaned := cleanHex(text)
		if cleaned == "" {
			return []byte{}, nil
		}
		if len(cleaned)%2 != 0 {
			return nil, fmt.Errorf("%s 的 Hex 长度必须为偶数", label)
		}
		data, err := hex.DecodeString(cleaned)
		if err != nil {
			return nil, fmt.Errorf("%s 不是合法的 Hex 文本: %v", label, err)
		}
		return data, nil
	case "base64":
		data, err := decodeBase64Loose(text)
		if err != nil {
			return nil, fmt.Errorf("%s %v", label, err)
		}
		return data, nil
	case "base64url":
		data, err := decodeBase64URLLoose(text)
		if err != nil {
			return nil, fmt.Errorf("%s %v", label, err)
		}
		return data, nil
	default:
		return []byte(text), nil
	}
}

// encodeData 按格式输出数据(hex / base64 / base64url / utf8)。
func encodeData(data []byte, format string) (string, error) {
	switch normalizeFormat(format, "hex") {
	case "hex":
		return hex.EncodeToString(data), nil
	case "base64":
		return base64.StdEncoding.EncodeToString(data), nil
	case "base64url":
		return base64.URLEncoding.EncodeToString(data), nil
	default:
		if !utf8.Valid(data) {
			return "", errors.New("结果是二进制数据，不是合法 UTF-8 文本，请选择 Hex、Base64 或 Base64 URL-safe 输出")
		}
		return string(data), nil
	}
}

// randomBytes 读取密码学安全随机字节。
func randomBytes(n int) ([]byte, error) {
	if n <= 0 {
		return nil, errors.New("随机字节长度必须大于 0")
	}
	if n > 4096 {
		return nil, errors.New("随机字节长度过大(上限 4096)")
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("生成随机数失败: %w", err)
	}
	return buf, nil
}

// getString 读取字符串参数(去首尾空白)。
func getString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return fmt.Sprintf("%g", t)
	case int:
		return fmt.Sprintf("%d", t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// getRawString 读取字符串参数(保留首尾空白, 用于输入明文等不可裁剪的内容)。
func getRawString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// getInt 读取整数参数(支持 JSON 数字与字符串数字)。
func getInt(m map[string]any, key string, def int) int {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case string:
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(t), "%d", &n); err == nil {
			return n
		}
	}
	return def
}

// pkcs7Pad PKCS7 填充。
func pkcs7Pad(data []byte, blockSize int) ([]byte, error) {
	if blockSize <= 0 || blockSize > 255 {
		return nil, errors.New("分组长度异常")
	}
	pad := blockSize - len(data)%blockSize
	out := make([]byte, len(data)+pad)
	copy(out, data)
	for i := len(data); i < len(out); i++ {
		out[i] = byte(pad)
	}
	return out, nil
}

// pkcs7Unpad 去除并校验 PKCS7 填充。
func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("密文长度不是分组长度的整数倍，无法按 PKCS7 去填充")
	}
	pad := int(data[len(data)-1])
	if pad <= 0 || pad > blockSize || pad > len(data) {
		return nil, errors.New("PKCS7 填充无效(密钥/模式/IV 可能不匹配)")
	}
	for i := len(data) - pad; i < len(data); i++ {
		if int(data[i]) != pad {
			return nil, errors.New("PKCS7 填充校验失败(密钥/模式/IV 可能不匹配)")
		}
	}
	return data[:len(data)-pad], nil
}

// zeroPad 零填充到分组整数倍。
func zeroPad(data []byte, blockSize int) []byte {
	rem := len(data) % blockSize
	if rem == 0 {
		return append([]byte(nil), data...)
	}
	out := make([]byte, len(data)+(blockSize-rem))
	copy(out, data)
	return out
}

// zeroUnpad 去除末尾零字节。
func zeroUnpad(data []byte) []byte {
	end := len(data)
	for end > 0 && data[end-1] == 0 {
		end--
	}
	return data[:end]
}

// iso10126Pad ISO10126 填充: 除最后 1 字节记录填充长度外, 其余填充字节为随机数据。
func iso10126Pad(data []byte, blockSize int) ([]byte, error) {
	if blockSize <= 0 || blockSize > 255 {
		return nil, errors.New("分组长度异常")
	}
	pad := blockSize - len(data)%blockSize
	out := make([]byte, len(data)+pad)
	copy(out, data)
	if pad > 1 {
		if _, err := rand.Read(out[len(data) : len(out)-1]); err != nil {
			return nil, fmt.Errorf("生成 ISO10126 随机填充失败: %w", err)
		}
	}
	out[len(out)-1] = byte(pad)
	return out, nil
}

// iso10126Unpad 去除 ISO10126 填充(仅依据最后 1 字节的长度值校验)。
func iso10126Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("密文长度不是分组长度的整数倍，无法按 ISO10126 去填充")
	}
	pad := int(data[len(data)-1])
	if pad <= 0 || pad > blockSize || pad > len(data) {
		return nil, errors.New("ISO10126 填充无效(密钥/模式/IV 可能不匹配)")
	}
	return data[:len(data)-pad], nil
}

// iso7816Pad ISO/IEC 7816-4 填充: 首字节 0x80, 其后全部填 0x00(至少填充 1 字节)。
func iso7816Pad(data []byte, blockSize int) ([]byte, error) {
	if blockSize <= 0 || blockSize > 255 {
		return nil, errors.New("分组长度异常")
	}
	pad := blockSize - len(data)%blockSize
	out := make([]byte, len(data)+pad)
	copy(out, data)
	out[len(data)] = 0x80
	return out, nil
}

// iso7816Unpad 去除 ISO/IEC 7816-4 填充: 末尾向前跳过 0x00, 必须遇到 0x80。
func iso7816Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("密文长度不是分组长度的整数倍，无法按 ISO7816 去填充")
	}
	i := len(data) - 1
	for i >= 0 && data[i] == 0x00 {
		i--
	}
	if i < 0 || data[i] != 0x80 {
		return nil, errors.New("ISO7816 填充无效(密钥/模式/IV 可能不匹配)")
	}
	if len(data)-i > blockSize {
		return nil, errors.New("ISO7816 填充无效(填充长度超过分组长度)")
	}
	return data[:i], nil
}
