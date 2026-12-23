package app

import (
	"termlink/backend/model"
	"termlink/backend/nosqlx"
)

func (a *App) nosqlManager() (*nosqlx.Manager, error) {
	if a.nosql == nil {
		return nil, errNoService
	}
	return a.nosql, nil
}

func (a *App) nosqlConn(connectionID string) (*nosqlx.Conn, error) {
	mgr, err := a.nosqlManager()
	if err != nil {
		return nil, err
	}
	return mgr.Conn(connectionID)
}

func toNosqlConfig(req model.NosqlConnectRequest) nosqlx.ConnectConfig {
	return nosqlx.ConnectConfig{
		Protocol:    req.Protocol,
		Host:        req.Host,
		Port:        req.Port,
		Username:    req.Username,
		Password:    req.Password,
		Extra:       req.Extra,
		Secrets:     req.ExtraSecrets,
		TimeoutSecs: req.TimeoutSecs,
	}
}

// NosqlConnect 按会话配置建立 NoSQL 连接(后端解析凭据, 前端不传明文密码)。
func (a *App) NosqlConnect(connectionID string, sessionID string) error {
	mgr, err := a.nosqlManager()
	if err != nil {
		return err
	}
	conn, err := a.resolveSessionConn(sessionID)
	if err != nil {
		return err
	}
	return mgr.Connect(connectionID, nosqlx.ConnectConfig{
		Protocol: conn.Protocol,
		Host:     conn.Host,
		Port:     conn.Port,
		Username: conn.Username,
		Password: conn.Password,
		Extra:    conn.Extra,
		Secrets:  conn.Secrets,
	})
}

// NosqlDisconnect 断开 NoSQL 连接。
func (a *App) NosqlDisconnect(connectionID string) error {
	mgr, err := a.nosqlManager()
	if err != nil {
		return err
	}
	return mgr.Disconnect(connectionID)
}

// NosqlTestConnection 测试 NoSQL 连接(使用表单草稿, 不注册连接)。
func (a *App) NosqlTestConnection(req model.NosqlConnectRequest) (*model.NosqlTestResult, error) {
	mgr, err := a.nosqlManager()
	if err != nil {
		return nil, err
	}
	return mgr.Test(toNosqlConfig(req)), nil
}

/* ---------------- Redis ---------------- */

// RedisSelectDB 切换 Redis 当前逻辑库。
func (a *App) RedisSelectDB(connectionID string, db int) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisSelectDB(db)
}

// RedisInfo 获取 Redis 版本、当前库与 keyspace 统计。
func (a *App) RedisInfo(connectionID string) (*model.RedisInfoResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.RedisInfo()
}

// RedisScan SCAN 游标分页扫描键。
func (a *App) RedisScan(connectionID string, req model.RedisScanRequest) (*model.RedisScanResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.RedisScan(req)
}

// RedisGetKey 读取键详情(按类型返回内容)。
func (a *App) RedisGetKey(connectionID string, key string) (*model.RedisKeyValue, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.RedisGetKey(key)
}

// RedisSetString 写入字符串键(可选秒级 TTL)。
func (a *App) RedisSetString(connectionID string, key string, value string, ttl int64) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisSetString(key, value, ttl)
}

// RedisSetStringRaw 以 Base64 编码的原始字节写入字符串键(Hex/Base64 值写入)。
func (a *App) RedisSetStringRaw(connectionID string, key string, valueBase64 string, ttl int64) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisSetStringRaw(key, valueBase64, ttl)
}

// RedisFlushDB 清空当前逻辑库全部键(FLUSHDB)。
func (a *App) RedisFlushDB(connectionID string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisFlushDB()
}

// RedisDeleteByPattern 按过滤模式删除匹配键。
func (a *App) RedisDeleteByPattern(connectionID string, pattern string) (*model.RedisBatchResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.RedisDeleteByPattern(pattern)
}

// RedisExpireByPattern 按过滤模式为匹配键设置过期时间(秒)。
func (a *App) RedisExpireByPattern(connectionID string, pattern string, ttl int64) (*model.RedisBatchResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.RedisExpireByPattern(pattern, ttl)
}

// RedisDelKey 删除单个键。
func (a *App) RedisDelKey(connectionID string, key string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisDelKey(key)
}

// RedisDeleteKeys 批量删除键。
func (a *App) RedisDeleteKeys(connectionID string, keys []string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisDeleteKeys(keys)
}

// RedisExpireKey 设置键过期时间(秒)。
func (a *App) RedisExpireKey(connectionID string, key string, ttl int64) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisExpireKey(key, ttl)
}

// RedisPersistKey 移除键过期时间。
func (a *App) RedisPersistKey(connectionID string, key string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisPersistKey(key)
}

// RedisRenameKey 重命名键。
func (a *App) RedisRenameKey(connectionID string, key string, newKey string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisRenameKey(key, newKey)
}

// RedisHashSet 设置 Hash 字段。
func (a *App) RedisHashSet(connectionID string, key string, field string, value string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisHashSet(key, field, value)
}

// RedisHashDelete 删除 Hash 字段。
func (a *App) RedisHashDelete(connectionID string, key string, field string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisHashDelete(key, field)
}

// RedisListPush 向 List 头/尾追加元素。
func (a *App) RedisListPush(connectionID string, key string, value string, left bool) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisListPush(key, value, left)
}

// RedisListInsert 在 List 指定下标插入元素。
func (a *App) RedisListInsert(connectionID string, key string, index int, value string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisListInsert(key, index, value)
}

// RedisListSet 修改 List 指定下标元素。
func (a *App) RedisListSet(connectionID string, key string, index int, value string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisListSet(key, index, value)
}

// RedisListRemove 删除 List 指定下标元素。
func (a *App) RedisListRemove(connectionID string, key string, index int) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisListRemove(key, index)
}

// RedisSetAdd 向 Set 添加成员。
func (a *App) RedisSetAdd(connectionID string, key string, member string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisSetAdd(key, member)
}

// RedisSetRemove 从 Set 移除成员。
func (a *App) RedisSetRemove(connectionID string, key string, member string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisSetRemove(key, member)
}

// RedisZSetSet 设置 ZSet 成员及分数。
func (a *App) RedisZSetSet(connectionID string, key string, member string, score float64) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisZSetSet(key, member, score)
}

// RedisZSetRemove 移除 ZSet 成员。
func (a *App) RedisZSetRemove(connectionID string, key string, member string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.RedisZSetRemove(key, member)
}

// RedisStreamAdd 向 Stream 追加条目。
func (a *App) RedisStreamAdd(connectionID string, key string, fields map[string]string) (string, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return "", err
	}
	return c.RedisStreamAdd(key, fields)
}

// RedisRawCommand 执行原始 Redis 命令。
func (a *App) RedisRawCommand(connectionID string, args []string) (*model.RedisRawResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.RedisRawCommand(args)
}

/* ---------------- MongoDB ---------------- */

// MongoListDatabases 列出 MongoDB 数据库。
func (a *App) MongoListDatabases(connectionID string) ([]model.MongoDatabase, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoListDatabases()
}

// MongoListCollections 列出数据库下的集合。
func (a *App) MongoListCollections(connectionID string, database string) ([]model.MongoCollection, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoListCollections(database)
}

// MongoCollectionStats 获取集合统计。
func (a *App) MongoCollectionStats(connectionID string, database string, collection string) (*model.MongoCollectionStats, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoCollectionStats(database, collection)
}

// MongoListIndexes 获取集合索引列表。
func (a *App) MongoListIndexes(connectionID string, database string, collection string) ([]model.MongoIndex, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoListIndexes(database, collection)
}

// MongoFind 查询文档。
func (a *App) MongoFind(connectionID string, req model.MongoFindRequest) (*model.MongoFindResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoFind(req)
}

// MongoAggregate 执行聚合管道。
func (a *App) MongoAggregate(connectionID string, req model.MongoAggregateRequest) (*model.MongoFindResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoAggregate(req)
}

// MongoCreateCollection 创建集合。
func (a *App) MongoCreateCollection(connectionID string, database string, collection string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.MongoCreateCollection(database, collection)
}

// MongoDropCollection 删除集合。
func (a *App) MongoDropCollection(connectionID string, database string, collection string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.MongoDropCollection(database, collection)
}

// MongoInsert 插入文档。
func (a *App) MongoInsert(connectionID string, database string, collection string, documents string) (*model.MongoInsertResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoInsert(database, collection, documents)
}

// MongoReplace 替换文档。
func (a *App) MongoReplace(connectionID string, database string, collection string, id string, document string) (*model.MongoWriteResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoReplace(database, collection, id, document)
}

// MongoUpdate 局部更新文档。
func (a *App) MongoUpdate(connectionID string, database string, collection string, id string, update string) (*model.MongoWriteResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoUpdate(database, collection, id, update)
}

// MongoDelete 删除文档。
func (a *App) MongoDelete(connectionID string, database string, collection string, id string) (*model.MongoWriteResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoDelete(database, collection, id)
}

// MongoCreateIndex 创建索引。
func (a *App) MongoCreateIndex(connectionID string, req model.MongoCreateIndexRequest) (*model.MongoIndex, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.MongoCreateIndex(req)
}

// MongoDropIndex 删除索引。
func (a *App) MongoDropIndex(connectionID string, database string, collection string, name string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.MongoDropIndex(database, collection, name)
}

/* ---------------- Elasticsearch ---------------- */

// EsClusterInfo 获取 ES 集群概览。
func (a *App) EsClusterInfo(connectionID string) (*model.EsClusterInfo, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.EsClusterInfo()
}

// EsListIndices 列出 ES 索引。
func (a *App) EsListIndices(connectionID string) ([]model.EsIndexInfo, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.EsListIndices()
}

// EsGetMapping 获取 ES 索引映射与设置。
func (a *App) EsGetMapping(connectionID string, index string) (*model.EsIndexMapping, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.EsGetMapping(index)
}

// EsSearch 执行 ES DSL 搜索。
func (a *App) EsSearch(connectionID string, req model.EsSearchRequest) (*model.EsSearchResult, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.EsSearch(req)
}

// EsGetDoc 读取 ES 文档。
func (a *App) EsGetDoc(connectionID string, index string, id string) (*model.EsDoc, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.EsGetDoc(index, id)
}

// EsIndexDoc 写入/覆盖 ES 文档。
func (a *App) EsIndexDoc(connectionID string, index string, id string, source string) (*model.EsDoc, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.EsIndexDoc(index, id, source)
}

// EsUpdateDoc 局部更新 ES 文档。
func (a *App) EsUpdateDoc(connectionID string, index string, id string, doc string) (*model.EsDoc, error) {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.EsUpdateDoc(index, id, doc)
}

// EsDeleteDoc 删除 ES 文档。
func (a *App) EsDeleteDoc(connectionID string, index string, id string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.EsDeleteDoc(index, id)
}

// EsCreateIndex 创建 ES 索引。
func (a *App) EsCreateIndex(connectionID string, index string, body string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.EsCreateIndex(index, body)
}

// EsDeleteIndex 删除 ES 索引。
func (a *App) EsDeleteIndex(connectionID string, index string) error {
	c, err := a.nosqlConn(connectionID)
	if err != nil {
		return err
	}
	return c.EsDeleteIndex(index)
}
