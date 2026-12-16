package mqx

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// tlsDialWithDialer 使用会话 TLS 配置拨号(校验 ServerName 并应用超时)。
func tlsDialWithDialer(d *net.Dialer, p *connParams) (net.Conn, error) {
	c, err := tls.DialWithDialer(d, "tcp", p.addr(), p.tlsConfig())
	if err != nil {
		return nil, err
	}
	return c, nil
}

// jsonMarshalCompact 将值序列化为紧凑 JSON 字符串(失败返回空串)。
func jsonMarshalCompact(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// deriveTimeout 基于消息发布时间限制派生上下文超时(reqTimeoutMs 优先, 否则默认超时)。
func deriveTimeout(ctx context.Context, def time.Duration, timeoutMs int) (context.Context, context.CancelFunc) {
	d := def
	if timeoutMs > 0 {
		d = time.Duration(timeoutMs) * time.Millisecond
	}
	if d <= 0 {
		d = 10 * time.Second
	}
	return context.WithTimeout(ctx, d)
}

// sortedStringKeys 返回 map 的有序键列表(稳定输出/顺序发送)。
func sortedStringKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// trimSnippet 截断错误片段, 避免把超长响应正文写入错误信息。
func trimSnippet(b []byte, max int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > max {
		s = s[:max] + "..."
	}
	return s
}

// normalizeDestination 解析 ActiveMQ STOMP 目标名(未带 / 前缀时按模式补全)。
func normalizeStompDestination(target, mode string) string {
	t := strings.TrimSpace(target)
	if t == "" {
		return ""
	}
	if strings.HasPrefix(t, "/") {
		return t
	}
	if strings.EqualFold(strings.TrimSpace(mode), "topic") {
		return "/topic/" + t
	}
	return "/queue/" + t
}

// uint8FromString 解析 0-255 的整数字符串(用于优先级等属性)。
func uint8FromString(v string, def uint8) uint8 {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 || n > 255 {
		return def
	}
	return uint8(n)
}
