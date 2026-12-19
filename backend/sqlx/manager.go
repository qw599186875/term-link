package sqlx

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
	_ "github.com/sijms/go-ora/v2"

	"termlink/backend/model"
)

// 单元格最大展示字节数, 超出截断并标记 Truncated。
const maxCellBytes = 64 * 1024

// Manager 按 connectionID 管理数据库连接。
type Manager struct {
	mu    sync.Mutex
	conns map[string]*Conn
}

// NewManager 创建数据库连接管理器。
func NewManager() *Manager {
	return &Manager{conns: make(map[string]*Conn)}
}

// Conn 单个数据库连接(持有基础库连接及按数据库切换的懒连接)。
type Conn struct {
	cfg     ConnectConfig
	params  *connParams
	dialect Dialect
	base    *sql.DB

	mu       sync.Mutex
	children map[string]*sql.DB
	closed   bool

	// Oracle 默认 schema(当前登录用户, 大写)。
	oracleSchema string

	// 当前执行中的查询取消函数(每个连接串行取消)。
	cancelMu    sync.Mutex
	queryCancel context.CancelFunc
}

// Connect 建立连接并注册到管理器(同 id 旧连接会被关闭)。
func (m *Manager) Connect(connectionID string, cfg ConnectConfig) error {
	if strings.TrimSpace(connectionID) == "" {
		return errors.New("连接 id 不能为空")
	}
	p, err := parseConnConfig(cfg)
	if err != nil {
		return err
	}
	conn, err := openConn(cfg, p)
	if err != nil {
		slog.Warn("sqlx: 连接失败", "protocol", cfg.Protocol, "host", cfg.Host, "port", cfg.Port, "user", cfg.Username, "err", err)
		return err
	}
	m.mu.Lock()
	old := m.conns[connectionID]
	m.conns[connectionID] = conn
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	slog.Info("sqlx: 已连接", "connectionId", connectionID, "protocol", cfg.Protocol, "host", cfg.Host, "port", p.port, "database", p.database)
	return nil
}

// Disconnect 关闭并移除连接。
func (m *Manager) Disconnect(connectionID string) error {
	m.mu.Lock()
	conn := m.conns[connectionID]
	delete(m.conns, connectionID)
	m.mu.Unlock()
	if conn == nil {
		return nil
	}
	conn.Close()
	slog.Info("sqlx: 已断开", "connectionId", connectionID)
	return nil
}

// CloseAll 关闭全部连接(应用退出时调用)。
func (m *Manager) CloseAll() {
	m.mu.Lock()
	list := make([]*Conn, 0, len(m.conns))
	for _, c := range m.conns {
		list = append(list, c)
	}
	m.conns = make(map[string]*Conn)
	m.mu.Unlock()
	for _, c := range list {
		c.Close()
	}
}

// Dialect 返回连接对应的数据库方言(如 mysql / postgresql / oracle / sqlserver)。
func (c *Conn) Dialect() string { return string(c.dialect) }

// Conn 获取指定连接。
func (m *Manager) Conn(connectionID string) (*Conn, error) {
	m.mu.Lock()
	c := m.conns[connectionID]
	m.mu.Unlock()
	if c == nil {
		return nil, errors.New("数据库连接不存在或已断开, 请重新连接")
	}
	return c, nil
}

func openConn(cfg ConnectConfig, p *connParams) (*Conn, error) {
	dsn := buildDSN(p, "")
	db, err := sql.Open(p.dialect.driverName(), dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库驱动失败: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(p.timeoutSecs)*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接失败: %w", err)
	}
	c := &Conn{
		cfg:      cfg,
		params:   p,
		dialect:  p.dialect,
		base:     db,
		children: make(map[string]*sql.DB),
	}
	if p.dialect == DialectOracle {
		var user string
		uctx, ucancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = db.QueryRowContext(uctx, "SELECT USER FROM DUAL").Scan(&user)
		ucancel()
		c.oracleSchema = strings.ToUpper(strings.TrimSpace(user))
	}
	return c, nil
}

// Close 关闭基础连接与懒连接。
func (c *Conn) Close() {
	c.cancelMu.Lock()
	if c.queryCancel != nil {
		c.queryCancel()
		c.queryCancel = nil
	}
	c.cancelMu.Unlock()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	children := c.children
	c.children = make(map[string]*sql.DB)
	c.mu.Unlock()
	for _, db := range children {
		_ = db.Close()
	}
	_ = c.base.Close()
}

// dbFor 返回目标数据库对应的 *sql.DB; 非默认库按需打开子连接并缓存。
func (c *Conn) dbFor(database string) (*sql.DB, error) {
	dbName := strings.TrimSpace(database)
	if c.dialect == DialectOracle || dbName == "" || dbName == c.params.database {
		return c.base, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("数据库连接已关闭")
	}
	if db, ok := c.children[dbName]; ok {
		return db, nil
	}
	dsn := buildDSN(c.params, dbName)
	db, err := sql.Open(c.dialect.driverName(), dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库 %s 失败: %w", dbName, err)
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(30 * time.Minute)
	c.children[dbName] = db
	return db, nil
}

// ctxTimeout 生成带超时的上下文(defaultSecs <= 0 时使用 30s)。
func ctxTimeout(secs, defaultSecs int) (context.Context, context.CancelFunc) {
	if secs <= 0 {
		secs = defaultSecs
	}
	return context.WithTimeout(context.Background(), time.Duration(secs)*time.Second)
}

// setCancel 注册当前查询取消函数; 返回清理函数。
func (c *Conn) setCancel(cancel context.CancelFunc) func() {
	c.cancelMu.Lock()
	c.queryCancel = cancel
	c.cancelMu.Unlock()
	return func() {
		c.cancelMu.Lock()
		c.queryCancel = nil
		c.cancelMu.Unlock()
	}
}

// CancelQuery 取消当前执行中的查询。
func (c *Conn) CancelQuery() {
	c.cancelMu.Lock()
	cancel := c.queryCancel
	c.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Test 连接测试: 参数校验 / 建连认证 / 查询版本, 返回逐步诊断结果。
func (m *Manager) Test(cfg ConnectConfig) *model.SqlTestResult {
	start := time.Now()
	res := &model.SqlTestResult{}
	addStep := func(name string, ok bool, detail string, dur time.Duration) {
		res.Steps = append(res.Steps, model.TestConnStep{
			Name:       name,
			OK:         ok,
			Detail:     detail,
			DurationMs: dur.Milliseconds(),
		})
		if !ok {
			res.OK = false
		}
	}
	res.OK = true

	t0 := time.Now()
	p, err := parseConnConfig(cfg)
	if err != nil {
		addStep("参数校验", false, err.Error(), time.Since(t0))
		res.Message = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	addStep("参数校验", true, fmt.Sprintf("%s → %s:%d", p.dialect, p.host, p.port), time.Since(t0))

	t1 := time.Now()
	dsn := buildDSN(p, "")
	db, err := sql.Open(p.dialect.driverName(), dsn)
	if err != nil {
		addStep("建立连接并认证", false, err.Error(), time.Since(t1))
		res.Message = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(p.timeoutSecs)*time.Second)
	pingErr := db.PingContext(ctx)
	cancel()
	if pingErr != nil {
		addStep("建立连接并认证", false, pingErr.Error(), time.Since(t1))
		res.Message = pingErr.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	addStep("建立连接并认证", true, "TCP 与认证成功", time.Since(t1))

	t2 := time.Now()
	vctx, vcancel := context.WithTimeout(context.Background(), 15*time.Second)
	version, verr := queryServerVersion(vctx, db, p.dialect)
	vcancel()
	if verr != nil {
		addStep("查询服务端版本", false, verr.Error(), time.Since(t2))
		res.Message = verr.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	version = strings.TrimSpace(version)
	if idx := strings.IndexByte(version, '\n'); idx > 0 {
		version = strings.TrimSpace(version[:idx])
	}
	if len(version) > 200 {
		version = version[:200]
	}
	res.ServerVersion = version
	addStep("查询服务端版本", true, version, time.Since(t2))
	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

func queryServerVersion(ctx context.Context, db *sql.DB, d Dialect) (string, error) {
	var q string
	switch d {
	case DialectMySQL:
		q = "SELECT VERSION()"
	case DialectPostgres:
		q = "SELECT version()"
	case DialectSQLServer:
		q = "SELECT @@VERSION"
	case DialectOracle:
		q = "SELECT product || ' ' || version FROM product_component_version WHERE ROWNUM = 1"
	}
	var out sql.NullString
	err := db.QueryRowContext(ctx, q).Scan(&out)
	if err != nil && d == DialectOracle {
		var b sql.NullString
		if err2 := db.QueryRowContext(ctx, "SELECT banner FROM v$version WHERE ROWNUM = 1").Scan(&b); err2 == nil {
			return b.String, nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("查询版本失败: %w", err)
	}
	return out.String, nil
}

// scanRows 将 *sql.Rows 转为列信息与单元格行; maxRows>0 时最多读取 maxRows 行并标记截断。
func scanRows(rows *sql.Rows, maxRows int) ([]model.SqlResultColumn, [][]model.SqlCell, bool, error) {
	defer func() { _ = rows.Close() }()
	colTypes, err := rows.ColumnTypes()
	if err != nil {
		return nil, nil, false, err
	}
	cols := make([]model.SqlResultColumn, len(colTypes))
	for i, ct := range colTypes {
		cols[i] = model.SqlResultColumn{Name: ct.Name(), DataType: ct.DatabaseTypeName()}
	}
	var out [][]model.SqlCell
	truncated := false
	vals := make([]any, len(colTypes))
	ptrs := make([]any, len(colTypes))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if maxRows > 0 && len(out) >= maxRows {
			truncated = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, false, err
		}
		line := make([]model.SqlCell, len(colTypes))
		for i, v := range vals {
			line[i] = toCell(v)
		}
		out = append(out, line)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	return cols, out, truncated, nil
}

// toCell 将驱动返回值转为统一单元格表示。
func toCell(v any) model.SqlCell {
	switch x := v.(type) {
	case nil:
		return model.SqlCell{IsNull: true}
	case []byte:
		if utf8.Valid(x) && !containsNUL(x) {
			return textCell(string(x))
		}
		raw := x
		truncated := false
		if len(raw) > maxCellBytes*3/4 {
			raw = raw[:maxCellBytes*3/4]
			truncated = true
		}
		return model.SqlCell{Value: base64.StdEncoding.EncodeToString(raw), IsBinary: true, Truncated: truncated}
	case string:
		return textCell(x)
	case time.Time:
		s := x.Format("2006-01-02 15:04:05")
		if x.Nanosecond() != 0 {
			s = x.Format("2006-01-02 15:04:05.999999999")
		}
		return model.SqlCell{Value: s}
	case bool:
		return model.SqlCell{Value: strconv.FormatBool(x)}
	case int64:
		return model.SqlCell{Value: strconv.FormatInt(x, 10)}
	case int32:
		return model.SqlCell{Value: strconv.FormatInt(int64(x), 10)}
	case int:
		return model.SqlCell{Value: strconv.Itoa(x)}
	case uint64:
		return model.SqlCell{Value: strconv.FormatUint(x, 10)}
	case float64:
		return model.SqlCell{Value: strconv.FormatFloat(x, 'g', -1, 64)}
	case float32:
		return model.SqlCell{Value: strconv.FormatFloat(float64(x), 'g', -1, 32)}
	default:
		return textCell(fmt.Sprint(x))
	}
}

func containsNUL(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return true
		}
	}
	return false
}

func textCell(s string) model.SqlCell {
	if len(s) > maxCellBytes {
		// 截断到合法 UTF-8 边界。
		cut := maxCellBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return model.SqlCell{Value: s[:cut], Truncated: true}
	}
	return model.SqlCell{Value: s}
}

// Ping 检查连接是否可用(重连测试用)。
func (c *Conn) Ping(secs int) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(secs)*time.Second)
	defer cancel()
	return c.base.PingContext(ctx)
}

// timeSeconds 整秒转 time.Duration。
func timeSeconds(secs int) time.Duration { return time.Duration(secs) * time.Second }

// maxInt 取较大值。
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
