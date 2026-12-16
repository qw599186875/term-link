package nosqlx

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ConnectConfig NoSQL 连接参数(由 app 层从会话解析或测试草稿构造)。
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
	protocol    string // redis | mongodb | elasticsearch
	host        string
	port        uint16
	username    string
	password    string
	timeoutSecs int
	extra       map[string]string
	props       map[string]string

	// redis
	redisDB              int
	redisClientName      string
	redisTLS             bool
	redisInsecureTLS     bool
	redisScanCount       int
	redisDialTimeoutSecs int

	// mongodb
	mongoURI string

	// elasticsearch
	esScheme      string
	esPathPrefix  string
	esAPIKey      string
	esInsecureTLS bool
}

func normalizeProtocol(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "redis":
		return "redis"
	case "mongodb", "mongo":
		return "mongodb"
	case "elasticsearch", "es":
		return "elasticsearch"
	}
	return ""
}

func defaultPort(protocol string) uint16 {
	switch protocol {
	case "redis":
		return 6379
	case "mongodb":
		return 27017
	case "elasticsearch":
		return 9200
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
		return nil, fmt.Errorf("不支持的 NoSQL 协议: %s", cfg.Protocol)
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
	get := func(key string) string {
		if v, ok := cfg.Extra[key]; ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		if v, ok := props[key]; ok {
			return strings.TrimSpace(v)
		}
		return ""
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
		if ts := get("timeoutSecs"); ts != "" {
			if n, perr := strconv.Atoi(ts); perr == nil && n > 0 {
				if n > 300 {
					n = 300
				}
				p.timeoutSecs = n
			}
		}
	}
	if p.host == "" {
		return nil, errors.New("主机地址不能为空")
	}

	switch proto {
	case "redis":
		if dbStr := get("db"); dbStr != "" {
			n, perr := strconv.Atoi(dbStr)
			if perr != nil || n < 0 {
				return nil, fmt.Errorf("Redis DB 编号无效: %s", dbStr)
			}
			p.redisDB = n
		}
		p.redisClientName = get("clientName")
		p.redisTLS = parseBoolValue(get("tls"))
		p.redisInsecureTLS = parseBoolValue(get("insecureSkipTLS")) || parseBoolValue(get("tlsSkipVerify"))
		p.redisScanCount = 200
		if sc := get("scanCount"); sc != "" {
			n, perr := strconv.Atoi(sc)
			if perr != nil || n <= 0 {
				return nil, fmt.Errorf("Redis scanCount 无效: %s", sc)
			}
			if n < 10 {
				n = 10
			}
			if n > 5000 {
				n = 5000
			}
			p.redisScanCount = n
		}
		p.redisDialTimeoutSecs = p.timeoutSecs
		if ts := get("dialTimeoutSecs"); ts != "" {
			if n, perr := strconv.Atoi(ts); perr == nil && n > 0 {
				p.redisDialTimeoutSecs = n
			}
		}
	case "mongodb":
		uri, uerr := buildMongoURI(p, get)
		if uerr != nil {
			return nil, uerr
		}
		p.mongoURI = uri
	case "elasticsearch":
		p.esScheme = "http"
		if s := strings.ToLower(get("scheme")); s == "https" || s == "http" {
			p.esScheme = s
		}
		p.esPathPrefix = strings.TrimRight(get("pathPrefix"), "/")
		p.esAPIKey = get("apiKey")
		p.esInsecureTLS = parseBoolValue(get("insecureSkipTLS")) || parseBoolValue(get("tlsSkipVerify"))
		// 允许主机字段直接携带 http(s):// 前缀与路径。
		if strings.HasPrefix(strings.ToLower(p.host), "http://") || strings.HasPrefix(strings.ToLower(p.host), "https://") {
			if u, perr := url.Parse(p.host); perr == nil && u.Host != "" {
				p.esScheme = strings.ToLower(u.Scheme)
				p.host = u.Hostname()
				if u.Port() != "" {
					if n, e := strconv.Atoi(u.Port()); e == nil && n > 0 && n <= 65535 {
						p.port = uint16(n)
					}
				}
				if pref := strings.TrimRight(u.Path, "/"); pref != "" {
					p.esPathPrefix = pref
				}
			}
		}
	}
	return p, nil
}

// buildMongoURI 合并主机/认证与扩展属性构造 MongoDB 连接串。
func buildMongoURI(p *connParams, get func(string) string) (string, error) {
	if raw := get("uri"); raw != "" {
		if !strings.HasPrefix(raw, "mongodb://") && !strings.HasPrefix(raw, "mongodb+srv://") {
			return "", errors.New("MongoDB 高级属性 uri 必须以 mongodb:// 或 mongodb+srv:// 开头")
		}
		return raw, nil
	}
	srv := parseBoolValue(get("srv"))
	scheme := "mongodb"
	if srv {
		scheme = "mongodb+srv"
	}
	hostPart := p.host
	if !srv {
		hostPart = net.JoinHostPort(p.host, strconv.Itoa(int(p.port)))
	}
	u := &url.URL{Scheme: scheme, Host: hostPart}
	if p.username != "" || p.password != "" {
		u.User = url.UserPassword(p.username, p.password)
	}
	q := url.Values{}
	// 仅透传驱动支持的常用选项, 未知扩展属性忽略。
	allowed := map[string]string{
		"authSource":               "authSource",
		"authMechanism":            "authMechanism",
		"replicaSet":               "replicaSet",
		"readPreference":           "readPreference",
		"directConnection":         "directConnection",
		"tls":                      "tls",
		"tlsInsecure":              "tlsInsecure",
		"retryWrites":              "retryWrites",
		"appName":                  "appName",
		"connectTimeoutMS":         "connectTimeoutMS",
		"serverSelectionTimeoutMS": "serverSelectionTimeoutMS",
	}
	for src, dst := range allowed {
		if v := get(src); v != "" {
			q.Set(dst, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (p *connParams) timeout() time.Duration {
	return time.Duration(p.timeoutSecs) * time.Second
}

func (p *connParams) redisAddr() string {
	return net.JoinHostPort(p.host, strconv.Itoa(int(p.port)))
}

// redisOptions 构造 go-redis 选项(SelectDB 时复用并替换 DB)。
func (p *connParams) redisOptions(db int) *redis.Options {
	o := &redis.Options{
		Addr:         p.redisAddr(),
		Username:     p.username,
		Password:     p.password,
		DB:           db,
		ClientName:   p.redisClientName,
		DialTimeout:  time.Duration(p.redisDialTimeoutSecs) * time.Second,
		ReadTimeout:  p.timeout(),
		WriteTimeout: p.timeout(),
	}
	if p.redisTLS {
		o.TLSConfig = &tls.Config{
			InsecureSkipVerify: p.redisInsecureTLS, //nolint:gosec // 用户显式配置才能跳过校验
			MinVersion:         tls.VersionTLS12,
		}
	}
	return o
}

func (p *connParams) esBaseURL() string {
	host := net.JoinHostPort(p.host, strconv.Itoa(int(p.port)))
	return p.esScheme + "://" + host + p.esPathPrefix
}
