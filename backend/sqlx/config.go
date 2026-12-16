package sqlx

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	mysqldriver "github.com/go-sql-driver/mysql"

	"termlink/backend/model"
)

// ConnectConfig 数据库连接参数(由 app 层从会话解析或测试草稿构造)。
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
	dialect     Dialect
	host        string
	port        uint16
	username    string
	password    string
	database    string
	schema      string
	charset     string
	tlsMode     string
	sslMode     string
	appName     string
	instance    string
	encrypt     string
	trustCert   bool
	connectType string
	serviceName string
	sid         string
	ssl         bool
	timeoutSecs int
	// props 高级属性(Extra["props"] JSON 与 ExtraSecrets 合并后的键值)。
	props map[string]string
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
			b, err := json.Marshal(x)
			if err != nil {
				out[key] = fmt.Sprint(x)
			} else {
				out[key] = string(b)
			}
		}
	}
	return out, nil
}

// parseConnConfig 合并 Extra/props/secrets 并校验必填参数。
func parseConnConfig(cfg ConnectConfig) (*connParams, error) {
	dialect, err := dialectOf(cfg.Protocol)
	if err != nil {
		return nil, err
	}
	props, err := parsePropsJSON(cfg.Extra["props"])
	if err != nil {
		return nil, err
	}
	for k, v := range cfg.Secrets {
		key := strings.TrimSpace(k)
		if key != "" {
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
		dialect:     dialect,
		host:        strings.TrimSpace(cfg.Host),
		port:        cfg.Port,
		username:    strings.TrimSpace(cfg.Username),
		password:    cfg.Password,
		database:    get("database"),
		schema:      get("schema"),
		charset:     get("charset"),
		tlsMode:     get("tlsMode"),
		sslMode:     get("sslmode"),
		appName:     get("applicationName"),
		instance:    get("instance"),
		encrypt:     get("encrypt"),
		trustCert:   true,
		connectType: get("connectType"),
		serviceName: get("serviceName"),
		sid:         get("sid"),
		ssl:         false,
		timeoutSecs: cfg.TimeoutSecs,
		props:       props,
	}
	if v := get("trustServerCertificate"); v != "" {
		p.trustCert = !(v == "false" || v == "0" || strings.EqualFold(v, "no"))
	}
	if v := get("ssl"); v != "" {
		p.ssl = v == "true" || v == "1" || strings.EqualFold(v, "enable") || strings.EqualFold(v, "yes")
	}
	if p.port == 0 {
		p.port = dialect.defaultPort()
	}
	if p.host == "" {
		return nil, errors.New("主机地址不能为空")
	}
	if p.timeoutSecs <= 0 {
		p.timeoutSecs = 10
	}
	switch dialect {
	case DialectMySQL:
		if p.charset == "" {
			p.charset = "utf8mb4"
		}
		if p.tlsMode == "" {
			p.tlsMode = "prefer"
		}
		if p.tlsMode != "disable" && p.tlsMode != "prefer" && p.tlsMode != "require" && p.tlsMode != "skip-verify" {
			return nil, fmt.Errorf("MySQL TLS 模式无效: %s(支持 disable/prefer/require/skip-verify)", p.tlsMode)
		}
	case DialectPostgres:
		if p.sslMode == "" {
			p.sslMode = "prefer"
		}
		switch p.sslMode {
		case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		default:
			return nil, fmt.Errorf("PostgreSQL sslmode 无效: %s", p.sslMode)
		}
		defaultDB := "postgres"
		if p.database == "" {
			p.database = defaultDB
		}
	case DialectSQLServer:
		if p.database == "" {
			p.database = "master"
		}
		if p.encrypt == "" {
			p.encrypt = "disable"
		}
		switch p.encrypt {
		case "disable", "true", "strict":
		default:
			return nil, fmt.Errorf("SQL Server 加密模式无效: %s(支持 disable/true/strict)", p.encrypt)
		}
	case DialectOracle:
		if p.connectType == "" {
			p.connectType = "service"
		}
		if p.connectType != "service" && p.connectType != "sid" {
			return nil, fmt.Errorf("Oracle 连接类型无效: %s(支持 service/sid)", p.connectType)
		}
		if p.connectType == "sid" {
			if p.sid == "" {
				p.sid = p.database
			}
			if p.sid == "" {
				return nil, errors.New("Oracle 使用 SID 连接时必须填写 SID")
			}
		} else {
			if p.serviceName == "" {
				p.serviceName = p.database
			}
			if p.serviceName == "" {
				return nil, errors.New("Oracle 使用服务名连接时必须填写服务名")
			}
		}
	}
	return p, nil
}

// buildDSN 按方言构造 DSN; databaseOverride 非空时覆盖连接默认库(用于切换数据库的懒连接)。
func buildDSN(p *connParams, databaseOverride string) string {
	switch p.dialect {
	case DialectMySQL:
		cfg := mysqldriver.NewConfig()
		cfg.User = p.username
		cfg.Passwd = p.password
		cfg.Net = "tcp"
		cfg.Addr = net.JoinHostPort(p.host, strconv.Itoa(int(p.port)))
		cfg.DBName = p.database
		if databaseOverride != "" {
			cfg.DBName = databaseOverride
		}
		cfg.ParseTime = true
		cfg.Timeout = timeSeconds(p.timeoutSecs)
		cfg.ReadTimeout = timeSeconds(maxInt(p.timeoutSecs*6, 30))
		cfg.WriteTimeout = timeSeconds(maxInt(p.timeoutSecs*6, 30))
		cfg.Params = map[string]string{"charset": p.charset}
		switch p.tlsMode {
		case "disable":
			cfg.TLSConfig = "false"
		case "prefer":
			cfg.TLSConfig = "preferred"
		case "require":
			cfg.TLSConfig = "true"
		case "skip-verify":
			cfg.TLSConfig = "skip-verify"
		}
		// 透传高级属性到 DSN 参数(仅非空值)。
		for k, v := range p.props {
			if v == "" || isManagedKey(k) {
				continue
			}
			if cfg.Params != nil {
				cfg.Params[k] = v
			}
		}
		return cfg.FormatDSN()
	case DialectPostgres:
		dbName := p.database
		if databaseOverride != "" {
			dbName = databaseOverride
		}
		u := &url.URL{
			Scheme: "postgres",
			User:   url.UserPassword(p.username, p.password),
			Host:   net.JoinHostPort(p.host, strconv.Itoa(int(p.port))),
			Path:   "/" + dbName,
		}
		q := url.Values{}
		q.Set("sslmode", p.sslMode)
		q.Set("connect_timeout", strconv.Itoa(p.timeoutSecs))
		appName := p.appName
		if appName == "" {
			appName = "TermLink"
		}
		q.Set("application_name", appName)
		if p.schema != "" {
			q.Set("search_path", p.schema)
		}
		for k, v := range p.props {
			if v == "" || isManagedKey(k) {
				continue
			}
			if q.Get(k) == "" {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
		return u.String()
	case DialectSQLServer:
		dbName := p.database
		if databaseOverride != "" {
			dbName = databaseOverride
		}
		u := &url.URL{
			Scheme: "sqlserver",
			User:   url.UserPassword(p.username, p.password),
			Host:   net.JoinHostPort(p.host, strconv.Itoa(int(p.port))),
		}
		if p.instance != "" {
			u.Path = "/" + p.instance
		}
		q := url.Values{}
		q.Set("database", dbName)
		q.Set("encrypt", p.encrypt)
		q.Set("TrustServerCertificate", strconv.FormatBool(p.trustCert))
		q.Set("connection timeout", strconv.Itoa(p.timeoutSecs))
		q.Set("app name", "TermLink")
		for k, v := range p.props {
			if v == "" || isManagedKey(k) {
				continue
			}
			if q.Get(k) == "" {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
		return u.String()
	case DialectOracle:
		u := &url.URL{
			Scheme: "oracle",
			User:   url.UserPassword(p.username, p.password),
			Host:   net.JoinHostPort(p.host, strconv.Itoa(int(p.port))),
		}
		q := u.Query()
		if p.connectType == "sid" {
			q.Set("SID", p.sid)
		} else {
			u.Path = "/" + p.serviceName
		}
		if p.ssl {
			q.Set("ssl", "enable")
			q.Set("ssl verify", "false")
		}
		for k, v := range p.props {
			if v == "" || isManagedKey(k) {
				continue
			}
			if q.Get(k) == "" {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
		return u.String()
	}
	return ""
}

// managedKeys 已由表单控件管理的键集合(避免重复作为 DSN 透传参数)。
var managedKeys = map[string]bool{
	"database": true, "schema": true, "charset": true, "tlsMode": true, "sslmode": true,
	"applicationName": true, "instance": true, "encrypt": true, "trustServerCertificate": true,
	"connectType": true, "serviceName": true, "sid": true, "ssl": true, "props": true,
	"timeoutSecs": true,
}

func isManagedKey(k string) bool { return managedKeys[k] }

// oracleServiceLabel 返回 Oracle 数据库列表展示名。
func (p *connParams) oracleServiceLabel() string {
	if p.connectType == "sid" && p.sid != "" {
		return p.sid
	}
	if p.serviceName != "" {
		return p.serviceName
	}
	if p.sid != "" {
		return p.sid
	}
	return "ORCL"
}

// cellToArg 将单元格转换为 database/sql 参数值。
func cellToArg(cell model.SqlCell) any {
	if cell.IsNull {
		return nil
	}
	return cell.Value
}
