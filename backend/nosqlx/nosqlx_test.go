package nosqlx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"termlink/backend/model"
)

func TestParseConnConfigRedis(t *testing.T) {
	p, err := parseConnConfig(ConnectConfig{
		Protocol: "redis",
		Host:     "127.0.0.1",
		Username: "u",
		Password: "p",
		Extra: map[string]string{
			"db":    "3",
			"tls":   "true",
			"props": `{"clientName":"tl","scanCount":50,"db":9}`,
		},
		Secrets: map[string]string{"scanCount": "800"},
	})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if p.port != 6379 {
		t.Fatalf("default port want 6379, got %d", p.port)
	}
	if p.redisDB != 3 {
		t.Fatalf("extra db should take precedence over props, got %d", p.redisDB)
	}
	if p.redisClientName != "tl" {
		t.Fatalf("clientName from props want tl, got %q", p.redisClientName)
	}
	// Secrets 覆盖 props 中的同名键。
	if p.redisScanCount != 800 {
		t.Fatalf("scanCount from secrets want 800, got %d", p.redisScanCount)
	}
	if !p.redisTLS {
		t.Fatalf("tls should be enabled")
	}
	opts := p.redisOptions(p.redisDB)
	if opts.Addr != "127.0.0.1:6379" || opts.DB != 3 || opts.TLSConfig == nil {
		t.Fatalf("unexpected redis options: %+v", opts)
	}

	if _, err := parseConnConfig(ConnectConfig{Protocol: "redis", Host: "h", Extra: map[string]string{"db": "abc"}}); err == nil {
		t.Fatalf("invalid db should fail")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "redis", Host: "h", Extra: map[string]string{"props": "{bad"}}); err == nil {
		t.Fatalf("invalid props json should fail")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "oracle", Host: "h"}); err == nil {
		t.Fatalf("unknown protocol should fail")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "redis", Host: ""}); err == nil {
		t.Fatalf("empty host should fail")
	}
}

func TestParseConnConfigMongo(t *testing.T) {
	p, err := parseConnConfig(ConnectConfig{
		Protocol: "mongodb",
		Host:     "db.local",
		Username: "admin",
		Password: "p@ss",
		Extra: map[string]string{
			"props": `{"authSource":"admin","replicaSet":"rs0","readPreference":"secondary","unknownOpt":"x"}`,
		},
	})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	u, err := url.Parse(p.mongoURI)
	if err != nil {
		t.Fatalf("invalid uri %q: %v", p.mongoURI, err)
	}
	if u.Scheme != "mongodb" || u.Host != "db.local:27017" {
		t.Fatalf("unexpected uri host: %s", p.mongoURI)
	}
	if u.User.Username() != "admin" {
		t.Fatalf("unexpected user: %v", u.User)
	}
	q := u.Query()
	if q.Get("authSource") != "admin" || q.Get("replicaSet") != "rs0" || q.Get("readPreference") != "secondary" {
		t.Fatalf("unexpected uri query: %v", q)
	}
	if q.Get("unknownOpt") != "" {
		t.Fatalf("unknown option should not be passed through")
	}

	// srv 模式不带端口。
	p2, err := parseConnConfig(ConnectConfig{Protocol: "mongodb", Host: "cluster.example.com", Extra: map[string]string{"srv": "true"}})
	if err != nil {
		t.Fatalf("srv parse failed: %v", err)
	}
	if !strings.HasPrefix(p2.mongoURI, "mongodb+srv://cluster.example.com") {
		t.Fatalf("unexpected srv uri: %s", p2.mongoURI)
	}

	// 高级属性 uri 覆盖。
	p3, err := parseConnConfig(ConnectConfig{Protocol: "mongodb", Host: "ignored", Extra: map[string]string{"uri": "mongodb://u:p@h1:27017/db"}})
	if err != nil || p3.mongoURI != "mongodb://u:p@h1:27017/db" {
		t.Fatalf("uri override failed: %q, %v", p3.mongoURI, err)
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "mongodb", Host: "h", Extra: map[string]string{"uri": "http://bad"}}); err == nil {
		t.Fatalf("invalid uri scheme should fail")
	}
}

func TestParseConnConfigES(t *testing.T) {
	p, err := parseConnConfig(ConnectConfig{
		Protocol: "elasticsearch",
		Host:     "https://es.local:9443/base/",
		Username: "elastic",
		Password: "secret",
		Extra:    map[string]string{"props": `{"insecureSkipTLS":"true"}`},
		Secrets:  map[string]string{"apiKey": "key-123"},
	})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if p.esScheme != "https" || p.host != "es.local" || p.port != 9443 || p.esPathPrefix != "/base" {
		t.Fatalf("unexpected es params: %+v", p)
	}
	if p.esBaseURL() != "https://es.local:9443/base" {
		t.Fatalf("unexpected base url: %s", p.esBaseURL())
	}
	if p.esAPIKey != "key-123" || !p.esInsecureTLS {
		t.Fatalf("unexpected es auth/tls: key=%q insecure=%v", p.esAPIKey, p.esInsecureTLS)
	}
}

func TestRedisInfoParsers(t *testing.T) {
	info := "# Server\r\nredis_version:7.2.4\r\nos:Linux\r\n"
	if v := parseRedisServerVersion(info); v != "7.2.4" {
		t.Fatalf("version want 7.2.4, got %q", v)
	}
	ks := parseRedisKeyspace("db1:keys=5,expires=2,avg_ttl=0\r\ndb0:keys=10,expires=0,avg_ttl=0\r\n")
	if len(ks) != 2 || ks[0].DB != 0 || ks[0].Keys != 10 || ks[1].DB != 1 || ks[1].Expires != 2 {
		t.Fatalf("unexpected keyspace: %+v", ks)
	}
}

func TestRedisArgValidationWithoutClient(t *testing.T) {
	c := &Conn{protocol: "redis"}
	if _, err := c.RedisGetKey(" "); err == nil || !strings.Contains(err.Error(), "键名不能为空") {
		t.Fatalf("empty key should fail: %v", err)
	}
	if err := c.RedisSetString("k", "v", -1); err == nil || !strings.Contains(err.Error(), "TTL") {
		t.Fatalf("negative ttl should fail: %v", err)
	}
	if err := c.RedisSetStringRaw("k", "!!!", 0); err == nil || !strings.Contains(err.Error(), "Base64") {
		t.Fatalf("invalid base64 should fail: %v", err)
	}
	if _, err := c.RedisExpireByPattern("k:*", 0); err == nil || !strings.Contains(err.Error(), "过期时间") {
		t.Fatalf("zero pattern ttl should fail: %v", err)
	}
	if err := c.RedisFlushDB(); err == nil || !strings.Contains(err.Error(), "已关闭") {
		t.Fatalf("flush without client should fail: %v", err)
	}
	if got := normalizeRedisPattern("  "); got != "*" {
		t.Fatalf("empty pattern should normalize to *, got %q", got)
	}
	if err := c.RedisExpireKey("k", 0); err == nil || !strings.Contains(err.Error(), "过期时间") {
		t.Fatalf("zero ttl should fail: %v", err)
	}
	if err := c.RedisRenameKey("k", "k"); err == nil || !strings.Contains(err.Error(), "相同") {
		t.Fatalf("same rename should fail: %v", err)
	}
	if err := c.RedisDeleteKeys([]string{"", "  "}); err == nil || !strings.Contains(err.Error(), "请选择") {
		t.Fatalf("empty delete keys should fail: %v", err)
	}
	if err := c.RedisHashSet("k", "", "v"); err == nil || !strings.Contains(err.Error(), "字段名") {
		t.Fatalf("empty hash field should fail: %v", err)
	}
	if err := c.RedisZSetSet("k", "", 1); err == nil || !strings.Contains(err.Error(), "成员") {
		t.Fatalf("empty zset member should fail: %v", err)
	}
	if _, err := c.RedisStreamAdd("k", nil); err == nil || !strings.Contains(err.Error(), "字段") {
		t.Fatalf("empty stream fields should fail: %v", err)
	}
	if _, err := c.RedisRawCommand(nil); err == nil || !strings.Contains(err.Error(), "命令") {
		t.Fatalf("empty raw command should fail: %v", err)
	}
	// 协议不匹配。
	mc := &Conn{protocol: "mongodb"}
	if _, err := mc.RedisInfo(); err == nil || !strings.Contains(err.Error(), "不是 Redis") {
		t.Fatalf("protocol mismatch should fail: %v", err)
	}
}

func TestMongoParsers(t *testing.T) {
	if _, err := parseMongoDoc("{bad", false); err == nil {
		t.Fatalf("invalid json should fail")
	}
	if _, err := parseMongoDoc("", false); err == nil {
		t.Fatalf("empty doc should fail when allowEmpty=false")
	}
	if d, err := parseMongoDoc("", true); err != nil || len(d) != 0 {
		t.Fatalf("empty filter should produce empty doc: %v", err)
	}
	if docs, err := parseMongoDocs(`{"a":1}`); err != nil || len(docs) != 1 {
		t.Fatalf("single doc parse failed: %v", err)
	}
	if docs, err := parseMongoDocs(`[{"a":1},{"a":2}]`); err != nil || len(docs) != 2 {
		t.Fatalf("array doc parse failed: %v", err)
	}
	if _, err := parseMongoDocs("[]"); err == nil {
		t.Fatalf("empty array should fail")
	}
	if _, err := parseMongoPipeline(`{"$match":{}}`); err == nil {
		t.Fatalf("non-array pipeline should fail")
	}
	if _, err := parseMongoPipeline("[]"); err == nil {
		t.Fatalf("empty pipeline should fail")
	}
	pipe, err := parseMongoPipeline(`[{"$match":{"a":1}},{"$limit":5}]`)
	if err != nil || len(pipe) != 2 {
		t.Fatalf("pipeline parse failed: %v", err)
	}

	oidHex := "507f1f77bcf86cd799439011"
	if v, ok := parseMongoIDValue(oidHex).(bson.ObjectID); !ok || v.Hex() != oidHex {
		t.Fatalf("hex id should parse to ObjectID")
	}
	if v := parseMongoIDValue(`{"$oid":"` + oidHex + `"}`); v == nil {
		t.Fatalf("extended json oid should parse")
	}
	if v, ok := parseMongoIDValue(`"abc"`).(string); !ok || v != "abc" {
		t.Fatalf("quoted string id should parse to string")
	}
	if v, ok := parseMongoIDValue("123").(int64); !ok || v != 123 {
		t.Fatalf("numeric id should parse to int64")
	}
}

func TestEsErrorAndSearchParsers(t *testing.T) {
	if got := esErrorDetail(400, []byte(`{"error":{"type":"index_not_found_exception","reason":"no such index [x]"},"status":400}`)); got != "index_not_found_exception: no such index [x]" {
		t.Fatalf("unexpected error detail: %q", got)
	}
	if got := esErrorDetail(500, []byte(`{"error":"plain failure"}`)); got != "plain failure" {
		t.Fatalf("unexpected string error detail: %q", got)
	}
	if got := esErrorDetail(502, []byte(`bad gateway`)); got != "bad gateway" {
		t.Fatalf("unexpected fallback detail: %q", got)
	}

	resp := `{
		"took": 7,
		"timed_out": false,
		"_shards": {"total": 1, "successful": 1, "failed": 0},
		"hits": {
			"total": {"value": 42, "relation": "eq"},
			"hits": [
				{"_index":"logs","_id":"1","_score":1.5,"_source":{"msg":"hi"},"sort":[123]},
				{"_index":"logs","_id":"2","_score":null,"_source":{"msg":"ok"}}
			]
		},
		"aggregations": {"by_level": {"buckets": []}}
	}`
	out, err := parseEsSearchResponse([]byte(resp))
	if err != nil {
		t.Fatalf("parse search failed: %v", err)
	}
	if out.Total != 42 || out.Took != 7 || len(out.Hits) != 2 {
		t.Fatalf("unexpected search result: %+v", out)
	}
	if out.Hits[0].Score != 1.5 || out.Hits[1].Score != 0 || out.Hits[0].Sort == "" {
		t.Fatalf("unexpected hit fields: %+v", out.Hits)
	}
	if !strings.Contains(out.Aggregations, "by_level") {
		t.Fatalf("aggregations should be present: %q", out.Aggregations)
	}
	if parseEsTotal(json.RawMessage(`15`)) != 15 {
		t.Fatalf("legacy numeric total parse failed")
	}
}

func TestEsClientHttptest(t *testing.T) {
	var apiKeyAuth string
	var searchBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiKeyAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/base/":
			_, _ = w.Write([]byte(`{"cluster_name":"test-cluster","version":{"number":"8.12.0"}}`))
		case "/base/_cluster/health":
			_, _ = w.Write([]byte(`{"status":"green","number_of_nodes":2,"active_shards":8}`))
		case "/base/_stats/docs,store":
			_, _ = w.Write([]byte(`{"_all":{"primaries":{"docs":{"count":12},"store":{"size_in_bytes":1024}}}}`))
		case "/base/_cat/indices":
			_, _ = w.Write([]byte(`[{"index":"logs-2","health":"green","status":"open","uuid":"u2","docs.count":"5","store.size":"512"},{"index":"logs-1","health":"yellow","status":"open","uuid":"u1","docs.count":null,"store.size":null}]`))
		case "/base/logs/_search":
			if r.Method != http.MethodPost {
				http.Error(w, "mock only", http.StatusMethodNotAllowed)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&searchBody)
			_, _ = w.Write([]byte(`{"took":2,"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_index":"logs","_id":"a","_score":1.0,"_source":{"x":1}}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	port, _ := strconv.Atoi(u.Port())
	p, err := parseConnConfig(ConnectConfig{
		Protocol: "elasticsearch",
		Host:     "127.0.0.1",
		Port:     uint16(port),
		Extra:    map[string]string{"pathPrefix": "/base", "apiKey": "secret-key"},
	})
	if err != nil {
		t.Fatalf("parse es config failed: %v", err)
	}
	c := &Conn{protocol: "elasticsearch", params: p, es: newEsClient(p)}
	info, err := c.EsClusterInfo()
	if err != nil {
		t.Fatalf("cluster info failed: %v", err)
	}
	if info.ClusterName != "test-cluster" || info.Version != "8.12.0" || info.Status != "green" || info.Nodes != 2 || info.Docs != 12 || info.StoreBytes != 1024 {
		t.Fatalf("unexpected cluster info: %+v", info)
	}
	if apiKeyAuth != "ApiKey secret-key" {
		t.Fatalf("expected ApiKey auth header, got %q", apiKeyAuth)
	}
	indices, err := c.EsListIndices()
	if err != nil {
		t.Fatalf("list indices failed: %v", err)
	}
	if len(indices) != 2 || indices[0].Name != "logs-1" || indices[0].Docs != 0 || indices[1].Docs != 5 || indices[1].StoreBytes != 512 {
		t.Fatalf("unexpected indices: %+v", indices)
	}
	res, err := c.EsSearch(model.EsSearchRequest{Index: "logs", DSL: `{"query":{"match_all":{}}}`, From: 5, Size: 3})
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if res.Total != 1 || len(res.Hits) != 1 {
		t.Fatalf("unexpected search result: %+v", res)
	}
	if got, _ := searchBody["from"].(float64); got != 5 {
		t.Fatalf("from override not applied: %v", searchBody)
	}
	if got, _ := searchBody["size"].(float64); got != 3 {
		t.Fatalf("size override not applied: %v", searchBody)
	}
}

func TestEsClientBasicAuthAndError(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		http.Error(w, `{"error":{"type":"security_exception","reason":"unauthorized"}}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	p, err := parseConnConfig(ConnectConfig{Protocol: "elasticsearch", Host: "127.0.0.1", Port: uint16(port), Username: "elastic", Password: "pw"})
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}
	es := newEsClient(p)
	_, _, err = es.request(context.Background(), http.MethodGet, "/", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "security_exception") {
		t.Fatalf("expected parsed es error, got %v", err)
	}
	if !strings.HasPrefix(auth, "Basic ") {
		t.Fatalf("expected basic auth header, got %q", auth)
	}
}

func TestValidateEsIndexName(t *testing.T) {
	if _, err := validateEsIndexName(""); err == nil {
		t.Fatalf("empty index should fail")
	}
	if _, err := validateEsIndexName("*"); err == nil {
		t.Fatalf("wildcard index should fail")
	}
	if _, err := validateEsIndexName("a,b"); err == nil {
		t.Fatalf("multi index should fail")
	}
	if n, err := validateEsIndexName(" logs-2026 "); err != nil || n != "logs-2026" {
		t.Fatalf("valid index failed: %q %v", n, err)
	}
}
