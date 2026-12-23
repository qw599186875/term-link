package nosqlx

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"termlink/backend/model"
)

const (
	redisMaxListScript = `local list = redis.call('LRANGE', KEYS[1], 0, -1)
local n = #list
local idx = tonumber(ARGV[1])
if idx < 0 then idx = n + idx end
if idx < 0 then idx = 0 end
if idx > n then idx = n end
local ttl = redis.call('PTTL', KEYS[1])
table.insert(list, idx + 1, ARGV[2])
redis.call('DEL', KEYS[1])
if #list > 0 then redis.call('RPUSH', KEYS[1], unpack(list)) end
if ttl and ttl > 0 then redis.call('PEXPIRE', KEYS[1], ttl) end
return #list`

	redisRemoveAtScript = `local list = redis.call('LRANGE', KEYS[1], 0, -1)
local n = #list
local idx = tonumber(ARGV[1])
if idx < 0 then idx = n + idx end
if idx < 0 or idx >= n then return 0 end
local ttl = redis.call('PTTL', KEYS[1])
table.remove(list, idx + 1)
redis.call('DEL', KEYS[1])
if #list > 0 then redis.call('RPUSH', KEYS[1], unpack(list)) end
if ttl and ttl > 0 then redis.call('PEXPIRE', KEYS[1], ttl) end
return 1`
)

var (
	scriptListInsert   = redis.NewScript(redisMaxListScript)
	scriptListRemoveAt = redis.NewScript(redisRemoveAtScript)
)

// parseRedisServerVersion 从 INFO server 输出解析 redis_version。
func parseRedisServerVersion(info string) string {
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "redis_version:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "redis_version:"))
		}
	}
	return ""
}

// parseRedisKeyspace 解析 INFO keyspace 行为逻辑库统计。
func parseRedisKeyspace(info string) []model.RedisDBStat {
	out := []model.RedisDBStat{}
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "db") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		db, err := strconv.Atoi(strings.TrimPrefix(parts[0], "db"))
		if err != nil || db < 0 {
			continue
		}
		stat := model.RedisDBStat{DB: db}
		for _, kv := range strings.Split(parts[1], ",") {
			p := strings.SplitN(strings.TrimSpace(kv), "=", 2)
			if len(p) != 2 {
				continue
			}
			n, _ := strconv.ParseInt(p[1], 10, 64)
			switch p[0] {
			case "keys":
				stat.Keys = n
			case "expires":
				stat.Expires = n
			}
		}
		out = append(out, stat)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DB < out[j].DB })
	return out
}

func redisTTL(ctx context.Context, client *redis.Client, key string) int64 {
	v, err := client.Do(ctx, "TTL", key).Int64()
	if err != nil {
		return -1
	}
	return v
}

// 键大小/详情在点击键后由 RedisGetKey 按需读取, 列表扫描不再逐键查询大小与 TTL。

func redisValueString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func formatRedisReply(v any) string {
	switch x := v.(type) {
	case nil:
		return "(nil)"
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	case []any:
		if len(x) == 0 {
			return "(empty array)"
		}
		var sb strings.Builder
		for i, item := range x {
			if i > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(fmt.Sprintf("[%d] %s", i+1, formatRedisReply(item)))
		}
		return sb.String()
	case error:
		return x.Error()
	default:
		return fmt.Sprintf("%v", x)
	}
}

// RedisSelectDB 切换当前连接使用的逻辑库(重建客户端并 PING 校验)。
func (c *Conn) RedisSelectDB(db int) error {
	if db < 0 {
		return errors.New("Redis DB 编号不能为负数")
	}
	if _, err := c.redis(); err != nil {
		return err
	}
	next := redis.NewClient(c.params.redisOptions(db))
	ctx, cancel := c.ctxDefault()
	defer cancel()
	if err := next.Ping(ctx).Err(); err != nil {
		_ = next.Close()
		return fmt.Errorf("切换 Redis DB %d 失败: %w", db, err)
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = next.Close()
		return errors.New("Redis 连接已关闭")
	}
	old := c.redisClient
	c.redisClient = next
	c.redisDB = db
	c.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// RedisInfo 返回服务版本、当前 DB 与各逻辑库键数。
func (c *Conn) RedisInfo() (*model.RedisInfoResult, error) {
	client, err := c.redis()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	out := &model.RedisInfoResult{Keyspace: []model.RedisDBStat{}, Databases: 16}
	c.mu.RLock()
	out.DB = c.redisDB
	c.mu.RUnlock()
	if info, err := client.Info(ctx, "server").Result(); err == nil {
		out.Version = parseRedisServerVersion(info)
	}
	info, err := client.Info(ctx, "keyspace").Result()
	if err != nil {
		return nil, fmt.Errorf("读取 Redis keyspace 失败: %w", err)
	}
	out.Keyspace = parseRedisKeyspace(info)
	if cfg, err := client.ConfigGet(ctx, "databases").Result(); err == nil {
		if v, ok := cfg["databases"]; ok {
			if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
				out.Databases = n
			}
		}
	}
	maxDB := 15
	for _, ks := range out.Keyspace {
		if ks.DB > maxDB {
			maxDB = ks.DB
		}
	}
	if maxDB+1 > out.Databases {
		out.Databases = maxDB + 1
	}
	return out, nil
}

// RedisScan 使用 SCAN 游标迭代键并返回键名与类型摘要。
// 性能优化: 仅用一次 pipeline 批量查询 TYPE, 不再逐键查询大小与 TTL(这些在点击键时由 RedisGetKey 按需读取),
// 避免大库加载键列表时产生 3 次/键 的往返请求。
func (c *Conn) RedisScan(req model.RedisScanRequest) (*model.RedisScanResult, error) {
	client, err := c.redis()
	if err != nil {
		return nil, err
	}
	pattern := strings.TrimSpace(req.Pattern)
	if pattern == "" {
		pattern = "*"
	}
	count := req.Count
	if count <= 0 {
		count = c.params.redisScanCount
	}
	if count > 5000 {
		count = 5000
	}
	filterType := strings.ToLower(strings.TrimSpace(req.Type))
	ctx, cancel := c.ctxDefault()
	defer cancel()

	keys, next, err := client.Scan(ctx, req.Cursor, pattern, int64(count)).Result()
	if err != nil {
		return nil, fmt.Errorf("SCAN 失败: %w", err)
	}
	out := &model.RedisScanResult{Keys: []model.RedisKeyInfo{}, Cursor: next}
	c.mu.RLock()
	out.DB = c.redisDB
	c.mu.RUnlock()
	if len(keys) > 0 {
		// 单次 pipeline 批量获取键类型, 个别键错误不影响其他键。
		pipe := client.Pipeline()
		typeCmds := make([]*redis.StatusCmd, len(keys))
		for i, key := range keys {
			typeCmds[i] = pipe.Type(ctx, key)
		}
		_, _ = pipe.Exec(ctx)
		for i, key := range keys {
			typ, terr := typeCmds[i].Result()
			if terr != nil || typ == "none" {
				continue
			}
			if filterType != "" && filterType != "all" && typ != filterType {
				continue
			}
			out.Keys = append(out.Keys, model.RedisKeyInfo{
				Key:  key,
				Type: typ,
				TTL:  -1,
			})
		}
	}
	sort.Slice(out.Keys, func(i, j int) bool { return out.Keys[i].Key < out.Keys[j].Key })
	return out, nil
}

func requireKey(key string) (string, error) {
	k := strings.TrimSpace(key)
	if k == "" {
		return "", errors.New("键名不能为空")
	}
	return k, nil
}

// RedisGetKey 读取指定键的完整内容。
func (c *Conn) RedisGetKey(key string) (*model.RedisKeyValue, error) {
	k, err := requireKey(key)
	if err != nil {
		return nil, err
	}
	client, err := c.redis()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	typ, err := client.Type(ctx, k).Result()
	if err != nil {
		return nil, err
	}
	if typ == "none" {
		return nil, errors.New("键不存在或已过期")
	}
	out := &model.RedisKeyValue{Key: k, Type: typ, TTL: redisTTL(ctx, client, k)}
	switch typ {
	case "string":
		// 读取原始字节并额外返回 Base64, 保证二进制内容(Hex/Base64 视图)无损传输。
		data, err := client.Get(ctx, k).Bytes()
		if err != nil {
			return nil, err
		}
		out.StringValue = string(data)
		out.StringBase64 = base64.StdEncoding.EncodeToString(data)
	case "hash":
		m, err := client.HGetAll(ctx, k).Result()
		if err != nil {
			return nil, err
		}
		fields := make([]string, 0, len(m))
		for f := range m {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		for _, f := range fields {
			out.Hash = append(out.Hash, model.RedisFieldValue{Field: f, Value: m[f]})
		}
	case "list":
		v, err := client.LRange(ctx, k, 0, -1).Result()
		if err != nil {
			return nil, err
		}
		out.List = v
	case "set":
		v, err := client.SMembers(ctx, k).Result()
		if err != nil {
			return nil, err
		}
		sort.Strings(v)
		out.Set = v
	case "zset":
		v, err := client.ZRangeWithScores(ctx, k, 0, -1).Result()
		if err != nil {
			return nil, err
		}
		for _, z := range v {
			out.ZSet = append(out.ZSet, model.RedisZItem{Member: fmt.Sprint(z.Member), Score: z.Score})
		}
	case "stream":
		msgs, err := client.XRangeN(ctx, k, "-", "+", 200).Result()
		if err != nil {
			return nil, err
		}
		for _, m := range msgs {
			fields := make([]string, 0, len(m.Values))
			for f := range m.Values {
				fields = append(fields, f)
			}
			sort.Strings(fields)
			entry := model.RedisStreamEntry{ID: m.ID}
			for _, f := range fields {
				entry.Fields = append(entry.Fields, model.RedisFieldValue{Field: f, Value: redisValueString(m.Values[f])})
			}
			out.Stream = append(out.Stream, entry)
		}
	default:
		return nil, fmt.Errorf("暂不支持展示该 Redis 类型: %s", typ)
	}
	return out, nil
}

// RedisSetString 写入字符串键(ttl > 0 秒时设置过期)。
func (c *Conn) RedisSetString(key, value string, ttl int64) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	if ttl < 0 {
		return errors.New("TTL 不能为负数")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	exp := time.Duration(0)
	if ttl > 0 {
		exp = time.Duration(ttl) * time.Second
	}
	return client.Set(ctx, k, value, exp).Err()
}

// RedisSetStringRaw 以 Base64 编码的原始字节写入字符串键(用于 Hex/Base64 等二进制值写入, 避免 JSON 传输损坏)。
func (c *Conn) RedisSetStringRaw(key, valueBase64 string, ttl int64) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	if ttl < 0 {
		return errors.New("TTL 不能为负数")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(valueBase64))
	if err != nil {
		return fmt.Errorf("值不是合法的 Base64 编码: %w", err)
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	exp := time.Duration(0)
	if ttl > 0 {
		exp = time.Duration(ttl) * time.Second
	}
	return client.Set(ctx, k, raw, exp).Err()
}

// RedisFlushDB 清空当前逻辑库的全部键(FLUSHDB), 操作不可恢复。
func (c *Conn) RedisFlushDB() error {
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.contextWithTimeout(60)
	defer cancel()
	return client.FlushDB(ctx).Err()
}

// normalizeRedisPattern 规范化 SCAN 匹配模式, 空模式按 * 处理。
func normalizeRedisPattern(pattern string) string {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return "*"
	}
	return p
}

// RedisDeleteByPattern 按过滤模式循环 SCAN 并分批删除匹配键, 返回匹配数量与实际删除数量。
func (c *Conn) RedisDeleteByPattern(pattern string) (*model.RedisBatchResult, error) {
	pat := normalizeRedisPattern(pattern)
	client, err := c.redis()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(120)
	defer cancel()
	out := &model.RedisBatchResult{Pattern: pat}
	var cursor uint64
	const batch = 500
	for {
		keys, next, serr := client.Scan(ctx, cursor, pat, batch).Result()
		if serr != nil {
			if out.Affected > 0 {
				return out, fmt.Errorf("扫描匹配键中断(已删除 %d 个): %w", out.Affected, serr)
			}
			return nil, fmt.Errorf("扫描匹配键失败: %w", serr)
		}
		cursor = next
		if len(keys) > 0 {
			out.Matched += int64(len(keys))
			n, derr := client.Del(ctx, keys...).Result()
			if derr != nil {
				return out, fmt.Errorf("删除匹配键中断(已删除 %d 个): %w", out.Affected, derr)
			}
			out.Affected += n
		}
		if cursor == 0 {
			break
		}
	}
	return out, nil
}

// RedisExpireByPattern 按过滤模式循环 SCAN 并为匹配键批量设置过期时间(秒), 返回匹配数量与实际设置数量。
func (c *Conn) RedisExpireByPattern(pattern string, ttl int64) (*model.RedisBatchResult, error) {
	if ttl <= 0 {
		return nil, errors.New("过期时间必须大于 0 秒")
	}
	pat := normalizeRedisPattern(pattern)
	client, err := c.redis()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(120)
	defer cancel()
	out := &model.RedisBatchResult{Pattern: pat}
	dur := time.Duration(ttl) * time.Second
	var cursor uint64
	const batch = 500
	for {
		keys, next, serr := client.Scan(ctx, cursor, pat, batch).Result()
		if serr != nil {
			if out.Affected > 0 {
				return out, fmt.Errorf("扫描匹配键中断(已设置 %d 个): %w", out.Affected, serr)
			}
			return nil, fmt.Errorf("扫描匹配键失败: %w", serr)
		}
		cursor = next
		if len(keys) > 0 {
			out.Matched += int64(len(keys))
			pipe := client.Pipeline()
			cmds := make([]*redis.BoolCmd, len(keys))
			for i, key := range keys {
				cmds[i] = pipe.Expire(ctx, key, dur)
			}
			_, _ = pipe.Exec(ctx)
			for _, cmd := range cmds {
				if ok, cerr := cmd.Result(); cerr == nil && ok {
					out.Affected++
				}
			}
		}
		if cursor == 0 {
			break
		}
	}
	return out, nil
}

// RedisDelKey 删除单个键。
func (c *Conn) RedisDelKey(key string) error {
	return c.RedisDeleteKeys([]string{key})
}

// RedisDeleteKeys 批量删除键。
func (c *Conn) RedisDeleteKeys(keys []string) error {
	clean := make([]string, 0, len(keys))
	for _, k := range keys {
		if v := strings.TrimSpace(k); v != "" {
			clean = append(clean, v)
		}
	}
	if len(clean) == 0 {
		return errors.New("请选择要删除的键")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return client.Del(ctx, clean...).Err()
}

// RedisExpireKey 设置键过期时间(秒)。
func (c *Conn) RedisExpireKey(key string, ttl int64) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	if ttl <= 0 {
		return errors.New("过期时间必须大于 0 秒")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	ok, err := client.Expire(ctx, k, time.Duration(ttl)*time.Second).Result()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("键不存在或已过期")
	}
	return nil
}

// RedisPersistKey 移除键过期时间(永久保存)。
func (c *Conn) RedisPersistKey(key string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	ok, err := client.Persist(ctx, k).Result()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("键不存在或未设置过期时间")
	}
	return nil
}

// RedisRenameKey 重命名键。
func (c *Conn) RedisRenameKey(key, newKey string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	nk, err := requireKey(newKey)
	if err != nil {
		return errors.New("新键名不能为空")
	}
	if k == nk {
		return errors.New("新键名与原键名相同")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	if err := client.Rename(ctx, k, nk).Err(); err != nil {
		if errors.Is(err, redis.Nil) {
			return errors.New("键不存在或已过期")
		}
		return err
	}
	return nil
}

// RedisHashSet 设置 Hash 字段。
func (c *Conn) RedisHashSet(key, field, value string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	if field == "" {
		return errors.New("Hash 字段名不能为空")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return client.HSet(ctx, k, field, value).Err()
}

// RedisHashDelete 删除 Hash 字段。
func (c *Conn) RedisHashDelete(key, field string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	if field == "" {
		return errors.New("Hash 字段名不能为空")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return client.HDel(ctx, k, field).Err()
}

// RedisListPush 在 List 头部(left=true)或尾部追加元素。
func (c *Conn) RedisListPush(key, value string, left bool) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	if left {
		return client.LPush(ctx, k, value).Err()
	}
	return client.RPush(ctx, k, value).Err()
}

// RedisListInsert 在指定下标插入元素(Lua 原子重建列表并保留 TTL)。
func (c *Conn) RedisListInsert(key string, index int, value string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return scriptListInsert.Run(ctx, client, []string{k}, index, value).Err()
}

// RedisListSet 修改指定下标元素。
func (c *Conn) RedisListSet(key string, index int, value string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	if err := client.LSet(ctx, k, int64(index), value).Err(); err != nil {
		return fmt.Errorf("设置 List 下标 %d 失败: %w", index, err)
	}
	return nil
}

// RedisListRemove 删除指定下标元素(Lua 原子重建列表并保留 TTL)。
func (c *Conn) RedisListRemove(key string, index int) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	removed, err := scriptListRemoveAt.Run(ctx, client, []string{k}, index).Int64()
	if err != nil {
		return err
	}
	if removed == 0 {
		return fmt.Errorf("List 下标 %d 不存在", index)
	}
	return nil
}

// RedisSetAdd 向 Set 添加成员。
func (c *Conn) RedisSetAdd(key, member string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return client.SAdd(ctx, k, member).Err()
}

// RedisSetRemove 从 Set 移除成员。
func (c *Conn) RedisSetRemove(key, member string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return client.SRem(ctx, k, member).Err()
}

// RedisZSetSet 新增/更新 ZSet 成员分数。
func (c *Conn) RedisZSetSet(key, member string, score float64) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	if member == "" {
		return errors.New("ZSet 成员不能为空")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return client.ZAdd(ctx, k, redis.Z{Score: score, Member: member}).Err()
}

// RedisZSetRemove 删除 ZSet 成员。
func (c *Conn) RedisZSetRemove(key, member string) error {
	k, err := requireKey(key)
	if err != nil {
		return err
	}
	if member == "" {
		return errors.New("ZSet 成员不能为空")
	}
	client, err := c.redis()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	return client.ZRem(ctx, k, member).Err()
}

// RedisStreamAdd 向 Stream 追加条目。
func (c *Conn) RedisStreamAdd(key string, fields map[string]string) (string, error) {
	k, err := requireKey(key)
	if err != nil {
		return "", err
	}
	if len(fields) == 0 {
		return "", errors.New("Stream 条目至少需要一个字段")
	}
	values := make(map[string]any, len(fields))
	for f, v := range fields {
		values[f] = v
	}
	client, err := c.redis()
	if err != nil {
		return "", err
	}
	ctx, cancel := c.ctxDefault()
	defer cancel()
	id, err := client.XAdd(ctx, &redis.XAddArgs{Stream: k, Values: values}).Result()
	if err != nil {
		return "", err
	}
	return id, nil
}

// RedisRawCommand 执行原始 Redis 命令并格式化输出。
func (c *Conn) RedisRawCommand(args []string) (*model.RedisRawResult, error) {
	clean := make([]string, 0, len(args))
	for _, a := range args {
		clean = append(clean, strings.TrimSpace(a))
	}
	if len(clean) == 0 || clean[0] == "" {
		return nil, errors.New("请输入 Redis 命令")
	}
	client, err := c.redis()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	cmdArgs := make([]any, len(clean))
	for i, a := range clean {
		cmdArgs[i] = a
	}
	res, err := client.Do(ctx, cmdArgs...).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	return &model.RedisRawResult{Output: formatRedisReply(res)}, nil
}

func (c *Conn) contextWithTimeout(secs int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), time.Duration(secs)*time.Second)
}
