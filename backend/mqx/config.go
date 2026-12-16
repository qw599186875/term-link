package mqx

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"termlink/backend/model"
)

// ConnectConfig 消息队列连接参数(由 app 层从会话解析或测试草稿构造)。
type ConnectConfig struct {
	Protocol    string
	Host        string
	Port        uint16
	Username    string
	Password    string
	Extra       map[string]string
	Secrets     map[string]string
	TimeoutSecs int
}

// connParams 规范化后的连接参数。
type connParams struct {
	protocol    string // emqx | rabbitmq | kafka | rocketmq | activemq | zeromq
	host        string
	port        uint16
	username    string
	password    string
	timeoutSecs int
	extra       map[string]string
	props       map[string]string // 高级属性 JSON + Secrets(合并)
}

func normalizeProtocol(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "emqx", "mqtt", "emq":
		return "emqx"
	case "rabbitmq", "rabbit", "amqp":
		return "rabbitmq"
	case "kafka":
		return "kafka"
	case "rocketmq":
		return "rocketmq"
	case "activemq", "stomp":
		return "activemq"
	case "zeromq", "zmq":
		return "zeromq"
	}
	return ""
}

func defaultPort(protocol string) uint16 {
	switch protocol {
	case "emqx":
		return 1883
	case "rabbitmq":
		return 5672
	case "kafka":
		return 9092
	case "rocketmq":
		return 9876
	case "activemq":
		return 61613
	case "zeromq":
		return 5555
	}
	return 0
}

// parsePropsJSON 解析高级属性 JSON 对象(值统一转为字符串)。
func parsePropsJSON(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]string{}, nil
	}
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("高级属性 JSON 格式错误: %w", err)
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		switch x := v.(type) {
		case nil:
			out[key] = ""
		case string:
			out[key] = x
		case json.Number:
			out[key] = x.String()
		case bool:
			out[key] = strconv.FormatBool(x)
		default:
			if b, err := json.Marshal(x); err == nil {
				out[key] = string(b)
			} else {
				out[key] = fmt.Sprint(x)
			}
		}
	}
	return out, nil
}

func parseBoolValue(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "true" || s == "1" || s == "yes" || s == "on" || s == "enable" || s == "enabled"
}

func parseConnConfig(cfg ConnectConfig) (*connParams, error) {
	proto := normalizeProtocol(cfg.Protocol)
	if proto == "" {
		return nil, fmt.Errorf("不支持的消息队列协议: %s", cfg.Protocol)
	}
	props, err := parsePropsJSON(cfg.Extra["props"])
	if err != nil {
		return nil, err
	}
	for k, v := range cfg.Secrets {
		if key := strings.TrimSpace(k); key != "" {
			props[key] = v
		}
	}
	p := &connParams{
		protocol:    proto,
		host:        strings.TrimSpace(cfg.Host),
		port:        cfg.Port,
		username:    strings.TrimSpace(cfg.Username),
		password:    cfg.Password,
		timeoutSecs: cfg.TimeoutSecs,
		extra:       cfg.Extra,
		props:       props,
	}
	if p.port == 0 {
		p.port = defaultPort(proto)
	}
	if p.timeoutSecs <= 0 {
		p.timeoutSecs = 10
		if ts := p.get("timeoutSecs"); ts != "" {
			if n, perr := strconv.Atoi(ts); perr == nil && n > 0 {
				if n > 300 {
					n = 300
				}
				p.timeoutSecs = n
			}
		}
	}
	if p.timeoutSecs > 300 {
		p.timeoutSecs = 300
	}
	// 去掉主机可能携带的 scheme 前缀(如 mqtt://、amqp://、tcp://)。
	host := p.host
	if idx := strings.Index(host, "://"); idx >= 0 {
		host = host[idx+3:]
	}
	if slash := strings.IndexAny(host, "/"); slash >= 0 {
		host = host[:slash]
	}
	if h, portStr, serr := net.SplitHostPort(host); serr == nil {
		host = h
		if n, perr := strconv.Atoi(portStr); perr == nil && n > 0 && n <= 65535 {
			p.port = uint16(n)
		}
	}
	p.host = strings.Trim(host, "[]")
	if p.host == "" {
		return nil, errors.New("主机地址不能为空")
	}

	// 按协议校验扩展数值项。
	switch proto {
	case "emqx":
		if alive := p.intVal("keepAlive", 60); alive < 1 || alive > 3600 {
			return nil, errors.New("EMQX keepAlive 需在 1-3600 秒之间")
		}
		if mp := p.get("mgmtPort"); mp != "" {
			n, perr := strconv.Atoi(mp)
			if perr != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("EMQX 管理端口无效: %s", mp)
			}
		}
	case "rabbitmq":
		if mp := p.get("mgmtPort"); mp != "" {
			n, perr := strconv.Atoi(mp)
			if perr != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("RabbitMQ 管理端口无效: %s", mp)
			}
		}
	case "kafka":
		switch strings.ToLower(p.get("saslMechanism")) {
		case "", "none", "plain", "scram-sha-256", "scram-sha-512":
		default:
			return nil, fmt.Errorf("不支持的 Kafka SASL 机制: %s", p.get("saslMechanism"))
		}
	case "zeromq":
		mode := strings.ToLower(p.get("zmqMode"))
		if mode != "" && normalizeZmqMode(mode) == "" {
			return nil, fmt.Errorf("不支持的 ZeroMQ 模式: %s", mode)
		}
	}
	return p, nil
}

// get 读取扩展属性: Extra 直接键优先, 其次 props JSON / Secrets。
func (p *connParams) get(key string) string {
	if p.extra != nil {
		if v, ok := p.extra[key]; ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if p.props != nil {
		if v, ok := p.props[key]; ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (p *connParams) boolVal(key string, def bool) bool {
	v := p.get(key)
	if v == "" {
		return def
	}
	return parseBoolValue(v)
}

func (p *connParams) intVal(key string, def int) int {
	v := p.get(key)
	if v == "" {
		return def
	}
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return def
}

func (p *connParams) timeout() time.Duration {
	return time.Duration(p.timeoutSecs) * time.Second
}

func (p *connParams) addr() string {
	return net.JoinHostPort(p.host, strconv.Itoa(int(p.port)))
}

func (p *connParams) tlsConfig() *tls.Config {
	return &tls.Config{
		ServerName:         p.host,
		InsecureSkipVerify: p.boolVal("insecureSkipTLS", false), //nolint:gosec // 用户显式配置才能跳过校验
		MinVersion:         tls.VersionTLS12,
	}
}

// resolveSecrets 在 Extra/Secrets 中查找敏感配置(Secrets 优先, 避免打印)。
func (p *connParams) resolveSecrets(key string) string {
	if p.extra != nil {
		if v, ok := p.extra[key]; ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if p.props != nil {
		if v, ok := p.props[key]; ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// newID 生成带前缀的随机标识。
func newID(prefix string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + hex.EncodeToString(b)
}

const maxMessageBodyBytes = 256 * 1024

// encodeMessageBody 将字节编码为可安全 JSON 传输的字符串(文本优先, 二进制 base64)。
func encodeMessageBody(b []byte) (body string, encoding string, truncated bool) {
	if len(b) > maxMessageBodyBytes {
		b = b[:maxMessageBodyBytes]
		truncated = true
	}
	if isMostlyText(b) {
		return string(b), "utf8", truncated
	}
	return base64.StdEncoding.EncodeToString(b), "base64", truncated
}

func isMostlyText(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	// 无 NUL 字节且为合法 UTF-8 视为文本, 否则按 base64 传输。
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	return utf8.Valid(b)
}

// decodePublishBody 按请求编码解析发布消息体。
func decodePublishBody(req model.MqPublishRequest) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(req.Encoding)) {
	case "", "text", "json", "utf8", "utf-8":
		return []byte(req.Body), nil
	case "base64":
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.Body))
		if err != nil {
			return nil, fmt.Errorf("Base64 解码失败: %w", err)
		}
		return b, nil
	case "hex":
		b, err := hex.DecodeString(strings.TrimSpace(req.Body))
		if err != nil {
			return nil, fmt.Errorf("Hex 解码失败: %w", err)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("不支持的消息编码: %s", req.Encoding)
	}
}

// defaultContentType 根据编码推断默认 Content-Type。
func defaultContentType(req model.MqPublishRequest) string {
	if ct := strings.TrimSpace(req.ContentType); ct != "" {
		return ct
	}
	if strings.EqualFold(strings.TrimSpace(req.Encoding), "json") {
		return "application/json"
	}
	return "text/plain"
}
