package nosqlx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"termlink/backend/model"
)

func prettyJSON(raw string) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(raw), "", "  "); err != nil {
		return raw
	}
	return buf.String()
}

func toExtJSON(v any) string {
	b, err := bson.MarshalExtJSON(v, false, false)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func parseMongoDoc(s string, allowEmpty bool) (bson.D, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		if allowEmpty {
			return bson.D{}, nil
		}
		return nil, errors.New("JSON 内容不能为空")
	}
	var d bson.D
	if err := bson.UnmarshalExtJSON([]byte(raw), false, &d); err != nil {
		return nil, fmt.Errorf("JSON 格式错误: %w", err)
	}
	return d, nil
}

// parseMongoDocs 解析单个文档或文档数组(用于批量插入)。
func parseMongoDocs(s string) ([]bson.D, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return nil, errors.New("文档内容不能为空")
	}
	if strings.HasPrefix(raw, "[") {
		var arr []bson.D
		if err := bson.UnmarshalExtJSON([]byte(raw), false, &arr); err != nil {
			return nil, fmt.Errorf("JSON 数组格式错误: %w", err)
		}
		if len(arr) == 0 {
			return nil, errors.New("文档数组不能为空")
		}
		if len(arr) > 1000 {
			return nil, errors.New("单次最多插入 1000 个文档")
		}
		return arr, nil
	}
	d, err := parseMongoDoc(raw, false)
	if err != nil {
		return nil, err
	}
	return []bson.D{d}, nil
}

// parseMongoPipeline 解析聚合管道 JSON 数组。
func parseMongoPipeline(s string) ([]bson.D, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return nil, errors.New("聚合管道不能为空")
	}
	if !strings.HasPrefix(raw, "[") {
		return nil, errors.New("聚合管道必须为 JSON 数组, 如 [{\"$match\":{}}]")
	}
	var arr []bson.D
	if err := bson.UnmarshalExtJSON([]byte(raw), false, &arr); err != nil {
		return nil, fmt.Errorf("聚合管道 JSON 格式错误: %w", err)
	}
	if len(arr) == 0 {
		return nil, errors.New("聚合管道至少包含一个阶段")
	}
	return arr, nil
}

// parseMongoIDValue 解析界面的 _id 文本: 支持 24 位 ObjectId 十六进制、JSON 字符串/数字/布尔与 {"$oid":...}。
func parseMongoIDValue(s string) any {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return raw
	}
	if oid, err := bson.ObjectIDFromHex(raw); err == nil {
		return oid
	}
	if strings.HasPrefix(raw, "\"") {
		var str string
		if json.Unmarshal([]byte(raw), &str) == nil {
			return str
		}
	}
	if raw == "true" {
		return true
	}
	if raw == "false" {
		return false
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil {
			if oidStr, ok := m["$oid"].(string); ok {
				if oid, err := bson.ObjectIDFromHex(oidStr); err == nil {
					return oid
				}
			}
		}
		return raw
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return f
	}
	return raw
}

func validateDbColl(database, collection string) (string, string, error) {
	db := strings.TrimSpace(database)
	coll := strings.TrimSpace(collection)
	if db == "" {
		return "", "", errors.New("数据库名不能为空")
	}
	if coll == "" {
		return "", "", errors.New("集合名不能为空")
	}
	return db, coll, nil
}

// MongoListDatabases 列出数据库。
func (c *Conn) MongoListDatabases() ([]model.MongoDatabase, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	res, err := client.ListDatabases(ctx, bson.D{})
	if err != nil {
		return nil, fmt.Errorf("列出数据库失败: %w", err)
	}
	out := make([]model.MongoDatabase, 0, len(res.Databases))
	for _, d := range res.Databases {
		out = append(out, model.MongoDatabase{Name: d.Name, SizeOnDisk: d.SizeOnDisk})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// MongoListCollections 列出集合/视图。
func (c *Conn) MongoListCollections(database string) ([]model.MongoCollection, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db := strings.TrimSpace(database)
	if db == "" {
		return nil, errors.New("数据库名不能为空")
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	cursor, err := client.Database(db).ListCollections(ctx, bson.D{})
	if err != nil {
		return nil, fmt.Errorf("列出集合失败: %w", err)
	}
	defer func() { _ = cursor.Close(ctx) }()
	out := []model.MongoCollection{}
	for cursor.Next(ctx) {
		var doc struct {
			Name string `bson:"name"`
			Type string `bson:"type"`
		}
		if err := cursor.Decode(&doc); err != nil {
			return nil, err
		}
		out = append(out, model.MongoCollection{Name: doc.Name, Type: doc.Type})
	}
	if err := cursor.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// MongoCollectionStats 获取集合统计信息(collStats)。
func (c *Conn) MongoCollectionStats(database, collection string) (*model.MongoCollectionStats, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, coll, err := validateDbColl(database, collection)
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	var stats bson.M
	if err := client.Database(db).RunCommand(ctx, bson.D{{Key: "collStats", Value: coll}}).Decode(&stats); err != nil {
		return nil, fmt.Errorf("读取集合统计失败: %w", err)
	}
	out := &model.MongoCollectionStats{
		Namespace:   fmt.Sprint(stats["ns"]),
		Count:       bsonInt64(stats["count"]),
		Size:        bsonInt64(stats["size"]),
		AvgObjSize:  bsonInt64(stats["avgObjSize"]),
		StorageSize: bsonInt64(stats["storageSize"]),
		Indexes:     int(bsonInt64(stats["nindexes"])),
	}
	return out, nil
}

func bsonInt64(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case json.Number:
		n, _ := x.Int64()
		return n
	}
	return 0
}

// MongoListIndexes 列出集合索引。
func (c *Conn) MongoListIndexes(database, collection string) ([]model.MongoIndex, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, coll, err := validateDbColl(database, collection)
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	specs, err := client.Database(db).Collection(coll).Indexes().ListSpecifications(ctx)
	if err != nil {
		return nil, fmt.Errorf("列出索引失败: %w", err)
	}
	out := make([]model.MongoIndex, 0, len(specs))
	for _, sp := range specs {
		unique := sp.Unique != nil && *sp.Unique
		out = append(out, model.MongoIndex{
			Name:   sp.Name,
			Keys:   prettyJSON(toExtJSON(sp.KeysDocument)),
			Unique: unique,
		})
	}
	return out, nil
}

// MongoFind 查询文档(默认最多 100 条, 上限 1000)。
func (c *Conn) MongoFind(req model.MongoFindRequest) (*model.MongoFindResult, error) {
	started := time.Now()
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, collName, err := validateDbColl(req.Database, req.Collection)
	if err != nil {
		return nil, err
	}
	filter, err := parseMongoDoc(req.Filter, true)
	if err != nil {
		return nil, fmt.Errorf("过滤条件错误: %w", err)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	skip := req.Skip
	if skip < 0 {
		skip = 0
	}
	findOpts := options.Find().SetLimit(limit)
	if skip > 0 {
		findOpts.SetSkip(skip)
	}
	if p := strings.TrimSpace(req.Projection); p != "" {
		proj, perr := parseMongoDoc(p, false)
		if perr != nil {
			return nil, fmt.Errorf("投影(projection)错误: %w", perr)
		}
		findOpts.SetProjection(proj)
	}
	if s := strings.TrimSpace(req.Sort); s != "" {
		sortDoc, serr := parseMongoDoc(s, false)
		if serr != nil {
			return nil, fmt.Errorf("排序(sort)错误: %w", serr)
		}
		findOpts.SetSort(sortDoc)
	}
	ctx, cancel := c.contextWithTimeout(60)
	defer cancel()
	cursor, err := client.Database(db).Collection(collName).Find(ctx, filter, findOpts)
	if err != nil {
		return nil, fmt.Errorf("查询失败: %w", err)
	}
	defer func() { _ = cursor.Close(ctx) }()
	docs := []string{}
	for cursor.Next(ctx) {
		var d bson.D
		if err := cursor.Decode(&d); err != nil {
			return nil, fmt.Errorf("解析文档失败: %w", err)
		}
		docs = append(docs, prettyJSON(toExtJSON(d)))
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("读取结果失败: %w", err)
	}
	return &model.MongoFindResult{Documents: docs, Count: len(docs), ElapsedMs: time.Since(started).Milliseconds()}, nil
}

// MongoAggregate 执行聚合管道。
func (c *Conn) MongoAggregate(req model.MongoAggregateRequest) (*model.MongoFindResult, error) {
	started := time.Now()
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, collName, err := validateDbColl(req.Database, req.Collection)
	if err != nil {
		return nil, err
	}
	pipeline, err := parseMongoPipeline(req.Pipeline)
	if err != nil {
		return nil, err
	}
	maxDocs := 200
	if req.Limit > 0 {
		maxDocs = req.Limit
		if maxDocs > 1000 {
			maxDocs = 1000
		}
	}
	stages := make([]any, len(pipeline))
	for i := range pipeline {
		stages[i] = pipeline[i]
	}
	ctx, cancel := c.contextWithTimeout(60)
	defer cancel()
	cursor, err := client.Database(db).Collection(collName).Aggregate(ctx, stages, options.Aggregate())
	if err != nil {
		return nil, fmt.Errorf("聚合执行失败: %w", err)
	}
	defer func() { _ = cursor.Close(ctx) }()
	docs := []string{}
	for cursor.Next(ctx) {
		var d bson.D
		if err := cursor.Decode(&d); err != nil {
			return nil, fmt.Errorf("解析聚合结果失败: %w", err)
		}
		docs = append(docs, prettyJSON(toExtJSON(d)))
		if len(docs) >= maxDocs {
			break
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("读取聚合结果失败: %w", err)
	}
	return &model.MongoFindResult{Documents: docs, Count: len(docs), ElapsedMs: time.Since(started).Milliseconds()}, nil
}

// MongoCreateCollection 创建集合。
func (c *Conn) MongoCreateCollection(database, collection string) error {
	client, err := c.mongo()
	if err != nil {
		return err
	}
	db, coll, err := validateDbColl(database, collection)
	if err != nil {
		return err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	if err := client.Database(db).CreateCollection(ctx, coll); err != nil {
		return fmt.Errorf("创建集合失败: %w", err)
	}
	return nil
}

// MongoDropCollection 删除集合。
func (c *Conn) MongoDropCollection(database, collection string) error {
	client, err := c.mongo()
	if err != nil {
		return err
	}
	db, coll, err := validateDbColl(database, collection)
	if err != nil {
		return err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	if err := client.Database(db).Collection(coll).Drop(ctx); err != nil {
		return fmt.Errorf("删除集合失败: %w", err)
	}
	return nil
}

// MongoInsert 插入单个文档或文档数组。
func (c *Conn) MongoInsert(database, collection, documents string) (*model.MongoInsertResult, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, collName, err := validateDbColl(database, collection)
	if err != nil {
		return nil, err
	}
	docs, err := parseMongoDocs(documents)
	if err != nil {
		return nil, err
	}
	coll := client.Database(db).Collection(collName)
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	if len(docs) == 1 {
		res, err := coll.InsertOne(ctx, docs[0])
		if err != nil {
			return nil, fmt.Errorf("插入失败: %w", err)
		}
		return &model.MongoInsertResult{Inserted: 1, IDs: []string{fmt.Sprint(res.InsertedID)}}, nil
	}
	docsAny := make([]any, len(docs))
	for i := range docs {
		docsAny[i] = docs[i]
	}
	res, err := coll.InsertMany(ctx, docsAny)
	if err != nil {
		return nil, fmt.Errorf("批量插入失败: %w", err)
	}
	ids := make([]string, 0, len(res.InsertedIDs))
	for _, id := range res.InsertedIDs {
		ids = append(ids, fmt.Sprint(id))
	}
	return &model.MongoInsertResult{Inserted: len(ids), IDs: ids}, nil
}

// MongoReplace 按 _id 替换文档。
func (c *Conn) MongoReplace(database, collection, id, document string) (*model.MongoWriteResult, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, collName, err := validateDbColl(database, collection)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("文档 _id 不能为空")
	}
	replacement, err := parseMongoDoc(document, false)
	if err != nil {
		return nil, fmt.Errorf("替换文档错误: %w", err)
	}
	filter := bson.D{{Key: "_id", Value: parseMongoIDValue(id)}}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	res, err := client.Database(db).Collection(collName).ReplaceOne(ctx, filter, replacement)
	if err != nil {
		return nil, fmt.Errorf("替换文档失败: %w", err)
	}
	return &model.MongoWriteResult{Matched: res.MatchedCount, Modified: res.ModifiedCount}, nil
}

// MongoUpdate 按 _id 局部更新文档(更新文档需包含 $set 等操作符)。
func (c *Conn) MongoUpdate(database, collection, id, update string) (*model.MongoWriteResult, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, collName, err := validateDbColl(database, collection)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("文档 _id 不能为空")
	}
	updateDoc, err := parseMongoDoc(update, false)
	if err != nil {
		return nil, fmt.Errorf("更新文档错误: %w", err)
	}
	filter := bson.D{{Key: "_id", Value: parseMongoIDValue(id)}}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	res, err := client.Database(db).Collection(collName).UpdateOne(ctx, filter, updateDoc)
	if err != nil {
		return nil, fmt.Errorf("更新文档失败: %w", err)
	}
	return &model.MongoWriteResult{Matched: res.MatchedCount, Modified: res.ModifiedCount}, nil
}

// MongoDelete 按 _id 删除文档。
func (c *Conn) MongoDelete(database, collection, id string) (*model.MongoWriteResult, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, collName, err := validateDbColl(database, collection)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("文档 _id 不能为空")
	}
	filter := bson.D{{Key: "_id", Value: parseMongoIDValue(id)}}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	res, err := client.Database(db).Collection(collName).DeleteOne(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("删除文档失败: %w", err)
	}
	return &model.MongoWriteResult{Matched: res.DeletedCount, Deleted: res.DeletedCount}, nil
}

// MongoCreateIndex 创建索引(Keys 为 JSON 对象, 如 {"name":1})。
func (c *Conn) MongoCreateIndex(req model.MongoCreateIndexRequest) (*model.MongoIndex, error) {
	client, err := c.mongo()
	if err != nil {
		return nil, err
	}
	db, collName, err := validateDbColl(req.Database, req.Collection)
	if err != nil {
		return nil, err
	}
	keysDoc, err := parseMongoDoc(req.Keys, false)
	if err != nil {
		return nil, fmt.Errorf("索引键(keys)错误: %w", err)
	}
	if len(keysDoc) == 0 {
		return nil, errors.New("索引键不能为空对象")
	}
	idxOpts := options.Index()
	if strings.TrimSpace(req.Name) != "" {
		idxOpts.SetName(strings.TrimSpace(req.Name))
	}
	if req.Unique {
		idxOpts.SetUnique(true)
	}
	modelIdx := mongo.IndexModel{Keys: keysDoc, Options: idxOpts}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	name, err := client.Database(db).Collection(collName).Indexes().CreateOne(ctx, modelIdx)
	if err != nil {
		return nil, fmt.Errorf("创建索引失败: %w", err)
	}
	return &model.MongoIndex{Name: name, Keys: prettyJSON(toExtJSON(keysDoc)), Unique: req.Unique}, nil
}

// MongoDropIndex 删除索引。
func (c *Conn) MongoDropIndex(database, collection, name string) error {
	client, err := c.mongo()
	if err != nil {
		return err
	}
	db, collName, err := validateDbColl(database, collection)
	if err != nil {
		return err
	}
	idxName := strings.TrimSpace(name)
	if idxName == "" {
		return errors.New("索引名不能为空")
	}
	if idxName == "_id_" {
		return errors.New("不能删除默认的 _id_ 索引")
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	if err := client.Database(db).Collection(collName).Indexes().DropOne(ctx, idxName); err != nil {
		return fmt.Errorf("删除索引失败: %w", err)
	}
	return nil
}
