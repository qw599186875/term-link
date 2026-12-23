package model

// NosqlConnectRequest NoSQL 连接测试草稿请求(SessionID 非空时由后端按会话解析)。
type NosqlConnectRequest struct {
	SessionID    string            `json:"sessionId,omitempty"`
	Protocol     string            `json:"protocol"`
	Host         string            `json:"host"`
	Port         uint16            `json:"port"`
	Username     string            `json:"username"`
	Password     string            `json:"password,omitempty"`
	Extra        map[string]string `json:"extra,omitempty"`
	ExtraSecrets map[string]string `json:"extraSecrets,omitempty"`
	TimeoutSecs  int               `json:"timeoutSecs,omitempty"`
}

// NosqlTestResult NoSQL 连接测试结果。
type NosqlTestResult struct {
	OK            bool           `json:"ok"`
	Steps         []TestConnStep `json:"steps,omitempty"`
	ServerVersion string         `json:"serverVersion,omitempty"`
	DurationMs    int64          `json:"durationMs"`
	Message       string         `json:"message,omitempty"`
}

/* ---------------- Redis ---------------- */

// RedisDBStat 单个逻辑库统计(来自 INFO keyspace)。
type RedisDBStat struct {
	DB      int   `json:"db"`
	Keys    int64 `json:"keys"`
	Expires int64 `json:"expires"`
}

// RedisInfoResult Redis 服务信息(版本/当前库/逻辑库统计)。
type RedisInfoResult struct {
	Version   string        `json:"version,omitempty"`
	DB        int           `json:"db"`
	Databases int           `json:"databases,omitempty"`
	Keyspace  []RedisDBStat `json:"keyspace"`
}

// RedisScanRequest 键扫描请求(SCAN 游标分页)。
type RedisScanRequest struct {
	Pattern string `json:"pattern,omitempty"`
	Cursor  uint64 `json:"cursor,omitempty"`
	Count   int    `json:"count,omitempty"`
	Type    string `json:"type,omitempty"`
}

// RedisKeyInfo 键摘要。
type RedisKeyInfo struct {
	Key  string `json:"key"`
	Type string `json:"type,omitempty"`
	Size int64  `json:"size,omitempty"`
	// TTL 秒; -1 表示永不过期, -2 表示键不存在。
	TTL int64 `json:"ttl"`
}

// RedisScanResult 键扫描结果。
type RedisScanResult struct {
	Keys   []RedisKeyInfo `json:"keys"`
	Cursor uint64         `json:"cursor"`
	DB     int            `json:"db"`
}

// RedisFieldValue 字段/值对(Hash/Stream 通用)。
type RedisFieldValue struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// RedisZItem 有序集合成员。
type RedisZItem struct {
	Member string  `json:"member"`
	Score  float64 `json:"score"`
}

// RedisStreamEntry Stream 条目。
type RedisStreamEntry struct {
	ID     string            `json:"id"`
	Fields []RedisFieldValue `json:"fields"`
}

// RedisKeyValue Redis 键详情(按类型填充对应字段)。
type RedisKeyValue struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	TTL         int64  `json:"ttl"`
	StringValue string `json:"stringValue,omitempty"`
	// StringBase64 字符串值的原始字节 Base64 编码, 用于无损展示/写入二进制内容(Hex/Base64)。
	StringBase64 string             `json:"stringBase64,omitempty"`
	Hash         []RedisFieldValue  `json:"hash,omitempty"`
	List         []string           `json:"list,omitempty"`
	Set          []string           `json:"set,omitempty"`
	ZSet         []RedisZItem       `json:"zset,omitempty"`
	Stream       []RedisStreamEntry `json:"stream,omitempty"`
}

// RedisBatchResult 按过滤模式批量操作的结果。
type RedisBatchResult struct {
	Pattern  string `json:"pattern"`
	Matched  int64  `json:"matched"`
	Affected int64  `json:"affected"`
}

// RedisRawResult 原始命令执行结果。
type RedisRawResult struct {
	Output string `json:"output"`
}

/* ---------------- MongoDB ---------------- */

// MongoDatabase 数据库摘要。
type MongoDatabase struct {
	Name       string `json:"name"`
	SizeOnDisk int64  `json:"sizeOnDisk,omitempty"`
}

// MongoCollection 集合摘要。
type MongoCollection struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// MongoCollectionStats 集合统计。
type MongoCollectionStats struct {
	Namespace   string `json:"namespace,omitempty"`
	Count       int64  `json:"count"`
	Size        int64  `json:"size,omitempty"`
	AvgObjSize  int64  `json:"avgObjSize,omitempty"`
	StorageSize int64  `json:"storageSize,omitempty"`
	Indexes     int    `json:"indexes,omitempty"`
	Extra       string `json:"extra,omitempty"`
}

// MongoIndex 索引摘要(Keys 为 JSON 字符串)。
type MongoIndex struct {
	Name   string `json:"name"`
	Keys   string `json:"keys"`
	Unique bool   `json:"unique,omitempty"`
}

// MongoFindRequest 文档查询请求(Filter/Projection/Sort 为 JSON 字符串)。
type MongoFindRequest struct {
	Database   string `json:"database"`
	Collection string `json:"collection"`
	Filter     string `json:"filter,omitempty"`
	Projection string `json:"projection,omitempty"`
	Sort       string `json:"sort,omitempty"`
	Limit      int64  `json:"limit,omitempty"`
	Skip       int64  `json:"skip,omitempty"`
}

// MongoFindResult 文档查询/聚合结果(Documents 为 Extended JSON 字符串数组)。
type MongoFindResult struct {
	Documents []string `json:"documents"`
	Count     int      `json:"count"`
	ElapsedMs int64    `json:"elapsedMs"`
}

// MongoAggregateRequest 聚合管道请求(Pipeline 为 JSON 数组字符串)。
type MongoAggregateRequest struct {
	Database   string `json:"database"`
	Collection string `json:"collection"`
	Pipeline   string `json:"pipeline"`
	Limit      int    `json:"limit,omitempty"`
}

// MongoInsertResult 插入结果。
type MongoInsertResult struct {
	Inserted int      `json:"inserted"`
	IDs      []string `json:"ids,omitempty"`
}

// MongoWriteResult 更新/删除结果。
type MongoWriteResult struct {
	Matched  int64 `json:"matched"`
	Modified int64 `json:"modified,omitempty"`
	Deleted  int64 `json:"deleted,omitempty"`
}

// MongoCreateIndexRequest 创建索引请求(Keys 为 JSON 对象, 如 {"name":1})。
type MongoCreateIndexRequest struct {
	Database   string `json:"database"`
	Collection string `json:"collection"`
	Keys       string `json:"keys"`
	Name       string `json:"name,omitempty"`
	Unique     bool   `json:"unique,omitempty"`
}

/* ---------------- Elasticsearch ---------------- */

// EsClusterInfo 集群概览。
type EsClusterInfo struct {
	ClusterName string `json:"clusterName,omitempty"`
	Version     string `json:"version,omitempty"`
	Status      string `json:"status,omitempty"`
	Nodes       int    `json:"nodes"`
	Shards      int    `json:"shards"`
	Docs        int64  `json:"docs"`
	StoreBytes  int64  `json:"storeBytes"`
}

// EsIndexInfo 索引摘要。
type EsIndexInfo struct {
	Name       string `json:"name"`
	Health     string `json:"health,omitempty"`
	Status     string `json:"status,omitempty"`
	UUID       string `json:"uuid,omitempty"`
	Docs       int64  `json:"docs"`
	StoreBytes int64  `json:"storeBytes"`
}

// EsIndexMapping 索引映射与设置(JSON 文本)。
type EsIndexMapping struct {
	Index    string `json:"index"`
	Mappings string `json:"mappings"`
	Settings string `json:"settings"`
}

// EsSearchRequest 搜索请求(DSL 为完整请求体 JSON)。
type EsSearchRequest struct {
	Index string `json:"index"`
	DSL   string `json:"dsl,omitempty"`
	From  int    `json:"from,omitempty"`
	Size  int    `json:"size,omitempty"`
}

// EsHit 单条搜索命中。
type EsHit struct {
	Index  string  `json:"index"`
	ID     string  `json:"id"`
	Score  float64 `json:"score"`
	Source string  `json:"source"`
	Sort   string  `json:"sort,omitempty"`
}

// EsSearchResult 搜索响应摘要。
type EsSearchResult struct {
	Total        int64   `json:"total"`
	Took         int64   `json:"took"`
	TimedOut     bool    `json:"timedOut,omitempty"`
	ShardsFailed int     `json:"shardsFailed,omitempty"`
	Aggregations string  `json:"aggregations,omitempty"`
	Hits         []EsHit `json:"hits"`
}

// EsDoc 单个文档。
type EsDoc struct {
	Index   string `json:"index"`
	ID      string `json:"id"`
	Found   bool   `json:"found"`
	Source  string `json:"source,omitempty"`
	Version int64  `json:"version,omitempty"`
	Result  string `json:"result,omitempty"`
}
