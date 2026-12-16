package nosqlx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"termlink/backend/model"
)

// Conn 单个 NoSQL 连接(按 protocol 持有 Redis / MongoDB / Elasticsearch 客户端)。
type Conn struct {
	id       string
	protocol string
	params   *connParams

	mu          sync.RWMutex
	closed      bool
	redisClient *redis.Client
	redisDB     int
	mongoClient *mongo.Client
	es          *esClient
}

// Manager 按 connectionID 管理 NoSQL 连接。
type Manager struct {
	mu    sync.Mutex
	conns map[string]*Conn
}

// NewManager 创建 NoSQL 连接管理器。
func NewManager() *Manager {
	return &Manager{conns: make(map[string]*Conn)}
}

// Close 关闭连接(幂等)。
func (c *Conn) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	redisClient := c.redisClient
	c.redisClient = nil
	mongoClient := c.mongoClient
	c.mongoClient = nil
	c.mu.Unlock()

	if redisClient != nil {
		_ = redisClient.Close()
	}
	if mongoClient != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = mongoClient.Disconnect(ctx)
		cancel()
	}
}

// Connect 建立并注册连接(已存在则替换旧连接)。
func (m *Manager) Connect(connectionID string, cfg ConnectConfig) error {
	if strings.TrimSpace(connectionID) == "" {
		return errors.New("连接 id 不能为空")
	}
	p, err := parseConnConfig(cfg)
	if err != nil {
		return err
	}
	conn, err := openConnection(connectionID, p)
	if err != nil {
		slog.Warn("nosqlx: 连接失败", "protocol", p.protocol, "host", p.host, "port", p.port, "user", p.username, "err", err)
		return err
	}
	m.mu.Lock()
	old := m.conns[connectionID]
	m.conns[connectionID] = conn
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	slog.Info("nosqlx: 已连接", "connectionId", connectionID, "protocol", p.protocol, "host", p.host, "port", p.port)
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
	slog.Info("nosqlx: 已断开", "connectionId", connectionID)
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

// Conn 获取指定连接。
func (m *Manager) Conn(connectionID string) (*Conn, error) {
	m.mu.Lock()
	conn := m.conns[connectionID]
	m.mu.Unlock()
	if conn == nil {
		return nil, errors.New("NoSQL 连接不存在或已断开")
	}
	return conn, nil
}

func openConnection(id string, p *connParams) (*Conn, error) {
	c := &Conn{
		id:       id,
		protocol: p.protocol,
		params:   p,
		redisDB:  p.redisDB,
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout())
	defer cancel()

	switch p.protocol {
	case "redis":
		client := redis.NewClient(p.redisOptions(p.redisDB))
		if err := client.Ping(ctx).Err(); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("Redis 连接失败: %w", err)
		}
		c.redisClient = client
	case "mongodb":
		opts := options.Client().ApplyURI(p.mongoURI)
		// 高级属性显式配置了超时时以属性为准, 否则使用表单超时。
		if p.propValue("connectTimeoutMS") == "" {
			opts.SetConnectTimeout(p.timeout())
		}
		if p.propValue("serverSelectionTimeoutMS") == "" {
			opts.SetServerSelectionTimeout(p.timeout())
		}
		client, err := mongo.Connect(opts)
		if err != nil {
			return nil, fmt.Errorf("MongoDB 客户端初始化失败: %w", err)
		}
		if err := client.Ping(ctx, nil); err != nil {
			dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = client.Disconnect(dctx)
			dcancel()
			return nil, fmt.Errorf("MongoDB 连接失败: %w", err)
		}
		c.mongoClient = client
	case "elasticsearch":
		es := newEsClient(p)
		if _, _, err := es.request(ctx, "GET", "/", nil, nil); err != nil {
			return nil, fmt.Errorf("Elasticsearch 连接失败: %w", err)
		}
		c.es = es
	default:
		return nil, fmt.Errorf("不支持的 NoSQL 协议: %s", p.protocol)
	}
	return c, nil
}

func (p *connParams) propValue(key string) string {
	if v := strings.TrimSpace(p.extra[key]); v != "" {
		return v
	}
	return strings.TrimSpace(p.props[key])
}

func (c *Conn) ctx(secs, defaultSecs int) (context.Context, context.CancelFunc) {
	if secs <= 0 {
		secs = defaultSecs
	}
	if secs <= 0 {
		secs = 10
	}
	return context.WithTimeout(context.Background(), time.Duration(secs)*time.Second)
}

func (c *Conn) ctxDefault() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), c.params.timeout())
}

func (c *Conn) redis() (*redis.Client, error) {
	if c.protocol != "redis" {
		return nil, errors.New("当前连接不是 Redis 连接")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed || c.redisClient == nil {
		return nil, errors.New("Redis 连接已关闭")
	}
	return c.redisClient, nil
}

func (c *Conn) mongo() (*mongo.Client, error) {
	if c.protocol != "mongodb" {
		return nil, errors.New("当前连接不是 MongoDB 连接")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed || c.mongoClient == nil {
		return nil, errors.New("MongoDB 连接已关闭")
	}
	return c.mongoClient, nil
}

func (c *Conn) esClient() (*esClient, error) {
	if c.protocol != "elasticsearch" {
		return nil, errors.New("当前连接不是 Elasticsearch 连接")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed || c.es == nil {
		return nil, errors.New("Elasticsearch 连接已关闭")
	}
	return c.es, nil
}

// serverVersion 读取服务端版本(用于测试连接报告)。
func (c *Conn) serverVersion(ctx context.Context) (string, error) {
	switch c.protocol {
	case "redis":
		client, err := c.redis()
		if err != nil {
			return "", err
		}
		info, err := client.Info(ctx, "server").Result()
		if err != nil {
			return "", err
		}
		return parseRedisServerVersion(info), nil
	case "mongodb":
		client, err := c.mongo()
		if err != nil {
			return "", err
		}
		var out bson.M
		if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "buildInfo", Value: 1}}).Decode(&out); err != nil {
			return "", err
		}
		if v, ok := out["version"].(string); ok {
			return v, nil
		}
		return "", nil
	case "elasticsearch":
		es, err := c.esClient()
		if err != nil {
			return "", err
		}
		info, err := es.clusterInfo(ctx)
		if err != nil {
			return "", err
		}
		return info.Version, nil
	}
	return "", errors.New("不支持的协议")
}

// Test 测试 NoSQL 连接(步骤化报告, 不注册连接)。
func (m *Manager) Test(cfg ConnectConfig) *model.NosqlTestResult {
	started := time.Now()
	res := &model.NosqlTestResult{}
	add := func(name string, ok bool, detail string, dur time.Duration) {
		res.Steps = append(res.Steps, model.TestConnStep{Name: name, OK: ok, Detail: detail, DurationMs: dur.Milliseconds()})
		if !ok {
			res.OK = false
		}
	}
	res.OK = true
	t0 := time.Now()
	p, err := parseConnConfig(cfg)
	if err != nil {
		add("参数校验", false, err.Error(), time.Since(t0))
		res.Message = err.Error()
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	add("参数校验", true, fmt.Sprintf("%s %s:%d", p.protocol, p.host, p.port), time.Since(t0))

	t1 := time.Now()
	conn, err := openConnection("test", p)
	if err != nil {
		add("建立连接", false, err.Error(), time.Since(t1))
		res.Message = err.Error()
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	defer conn.Close()
	add("建立连接", true, "连接成功", time.Since(t1))

	t2 := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout())
	version, verr := conn.serverVersion(ctx)
	cancel()
	if verr != nil {
		add("读取服务端信息", false, verr.Error(), time.Since(t2))
		res.Message = verr.Error()
	} else {
		res.ServerVersion = version
		add("读取服务端信息", true, version, time.Since(t2))
		res.Message = "连接成功"
	}
	res.DurationMs = time.Since(started).Milliseconds()
	return res
}
