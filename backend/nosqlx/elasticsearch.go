package nosqlx

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"termlink/backend/model"
)

// esClient Elasticsearch REST 客户端(使用标准库 net/http, 兼容 7.x/8.x 常用接口)。
type esClient struct {
	baseURL  string
	http     *http.Client
	apiKey   string
	username string
	password string
}

func newEsClient(p *connParams) *esClient {
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if p.esScheme == "https" {
		tr.TLSClientConfig = &tls.Config{
			InsecureSkipVerify: p.esInsecureTLS, //nolint:gosec // 用户显式配置才能跳过校验
			MinVersion:         tls.VersionTLS12,
		}
	}
	return &esClient{
		baseURL:  strings.TrimRight(p.esBaseURL(), "/"),
		http:     &http.Client{Timeout: p.timeout(), Transport: tr},
		apiKey:   p.esAPIKey,
		username: p.username,
		password: p.password,
	}
}

func (e *esClient) request(ctx context.Context, method, path string, query url.Values, body []byte) (int, []byte, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	target := e.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.apiKey != "" {
		req.Header.Set("Authorization", "ApiKey "+e.apiKey)
	} else if e.username != "" || e.password != "" {
		req.SetBasicAuth(e.username, e.password)
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode >= 400 {
		return resp.StatusCode, data, fmt.Errorf("Elasticsearch 请求失败 [%d]: %s", resp.StatusCode, esErrorDetail(resp.StatusCode, data))
	}
	return resp.StatusCode, data, nil
}

// esErrorDetail 解析 ES 错误 JSON 为友好提示文本。
func esErrorDetail(status int, body []byte) string {
	var env struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil && len(env.Error) > 0 && string(env.Error) != "null" {
		var obj struct {
			Type      string `json:"type"`
			Reason    string `json:"reason"`
			RootCause []struct {
				Type   string `json:"type"`
				Reason string `json:"reason"`
			} `json:"root_cause"`
		}
		if json.Unmarshal(env.Error, &obj) == nil {
			if obj.Type != "" || obj.Reason != "" {
				if obj.Type != "" && obj.Reason != "" {
					return obj.Type + ": " + obj.Reason
				}
				return strings.TrimSpace(obj.Type + obj.Reason)
			}
			for _, rc := range obj.RootCause {
				if rc.Reason != "" {
					return strings.TrimSpace(rc.Type + ": " + rc.Reason)
				}
			}
		}
		var s string
		if json.Unmarshal(env.Error, &s) == nil && s != "" {
			return s
		}
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = http.StatusText(status)
	}
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	return msg
}

func (e *esClient) clusterInfo(ctx context.Context) (*model.EsClusterInfo, error) {
	out := &model.EsClusterInfo{}
	_, root, err := e.request(ctx, http.MethodGet, "/", nil, nil)
	if err != nil {
		return nil, err
	}
	var rootResp struct {
		ClusterName string `json:"cluster_name"`
		Version     struct {
			Number string `json:"number"`
		} `json:"version"`
	}
	if err := json.Unmarshal(root, &rootResp); err == nil {
		out.ClusterName = rootResp.ClusterName
		out.Version = rootResp.Version.Number
	}
	if _, health, herr := e.request(ctx, http.MethodGet, "/_cluster/health", nil, nil); herr == nil {
		var h struct {
			Status        string `json:"status"`
			NumberOfNodes int    `json:"number_of_nodes"`
			ActiveShards  int    `json:"active_shards"`
		}
		if json.Unmarshal(health, &h) == nil {
			out.Status = h.Status
			out.Nodes = h.NumberOfNodes
			out.Shards = h.ActiveShards
		}
	}
	if _, stats, serr := e.request(ctx, http.MethodGet, "/_stats/docs,store", nil, nil); serr == nil {
		var st struct {
			All struct {
				Primaries struct {
					Docs struct {
						Count int64 `json:"count"`
					} `json:"docs"`
					Store struct {
						SizeInBytes int64 `json:"size_in_bytes"`
					} `json:"store"`
				} `json:"primaries"`
				Total struct {
					Docs struct {
						Count int64 `json:"count"`
					} `json:"docs"`
					Store struct {
						SizeInBytes int64 `json:"size_in_bytes"`
					} `json:"store"`
				} `json:"total"`
			} `json:"_all"`
		}
		if json.Unmarshal(stats, &st) == nil {
			if st.All.Primaries.Docs.Count > 0 {
				out.Docs = st.All.Primaries.Docs.Count
				out.StoreBytes = st.All.Primaries.Store.SizeInBytes
			} else {
				out.Docs = st.All.Total.Docs.Count
				out.StoreBytes = st.All.Total.Store.SizeInBytes
			}
		}
	}
	return out, nil
}

func parseEsTotal(raw json.RawMessage) int64 {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return 0
	}
	if trimmed[0] == '{' {
		var obj struct {
			Value int64 `json:"value"`
		}
		if json.Unmarshal(trimmed, &obj) == nil {
			return obj.Value
		}
		return 0
	}
	n, _ := strconv.ParseInt(string(trimmed), 10, 64)
	return n
}

// parseEsSearchResponse 解析 _search 响应(纯函数便于单测)。
func parseEsSearchResponse(data []byte) (*model.EsSearchResult, error) {
	var resp struct {
		Took     int64 `json:"took"`
		TimedOut bool  `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Total json.RawMessage `json:"total"`
			Hits  []struct {
				Index  string          `json:"_index"`
				ID     string          `json:"_id"`
				Score  *float64        `json:"_score"`
				Source json.RawMessage `json:"_source"`
				Sort   []any           `json:"sort"`
			} `json:"hits"`
		} `json:"hits"`
		Aggregations json.RawMessage `json:"aggregations"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析搜索响应失败: %w", err)
	}
	out := &model.EsSearchResult{
		Total:        parseEsTotal(resp.Hits.Total),
		Took:         resp.Took,
		TimedOut:     resp.TimedOut,
		ShardsFailed: resp.Shards.Failed,
		Hits:         []model.EsHit{},
	}
	for _, h := range resp.Hits.Hits {
		score := 0.0
		if h.Score != nil {
			score = *h.Score
		}
		sortStr := ""
		if len(h.Sort) > 0 {
			if b, err := json.Marshal(h.Sort); err == nil {
				sortStr = string(b)
			}
		}
		source := ""
		if len(h.Source) > 0 && string(h.Source) != "null" {
			source = prettyJSON(string(h.Source))
		}
		out.Hits = append(out.Hits, model.EsHit{
			Index:  h.Index,
			ID:     h.ID,
			Score:  score,
			Source: source,
			Sort:   sortStr,
		})
	}
	if len(resp.Aggregations) > 0 && string(resp.Aggregations) != "null" {
		out.Aggregations = prettyJSON(string(resp.Aggregations))
	}
	return out, nil
}

func parseEsCatInt(v string) int64 {
	s := strings.TrimSpace(v)
	if s == "" || strings.EqualFold(s, "null") {
		return 0
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func validateEsIndexName(index string) (string, error) {
	name := strings.TrimSpace(index)
	if name == "" {
		return "", errors.New("索引名不能为空")
	}
	if strings.ContainsAny(name, "*?, ") {
		return "", errors.New("索引名不能包含通配符、逗号或空格")
	}
	return name, nil
}

func esPathIndex(index string) string {
	return url.PathEscape(index)
}

// EsClusterInfo 获取集群概览(版本/健康状态/节点/分片/文档数/存储)。
func (c *Conn) EsClusterInfo() (*model.EsClusterInfo, error) {
	es, err := c.esClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(20)
	defer cancel()
	return es.clusterInfo(ctx)
}

// EsListIndices 列出索引摘要。
func (c *Conn) EsListIndices() ([]model.EsIndexInfo, error) {
	es, err := c.esClient()
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("format", "json")
	q.Set("bytes", "b")
	q.Set("h", "index,health,status,uuid,docs.count,store.size")
	q.Set("s", "index:asc")
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	_, body, err := es.request(ctx, http.MethodGet, "/_cat/indices", q, nil)
	if err != nil {
		if strings.Contains(err.Error(), "[404]") {
			return []model.EsIndexInfo{}, nil
		}
		return nil, err
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return []model.EsIndexInfo{}, nil
	}
	var rows []struct {
		Index  string `json:"index"`
		Health string `json:"health"`
		Status string `json:"status"`
		UUID   string `json:"uuid"`
		Docs   string `json:"docs.count"`
		Store  string `json:"store.size"`
	}
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		return nil, fmt.Errorf("解析索引列表失败: %w", err)
	}
	out := make([]model.EsIndexInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.EsIndexInfo{
			Name:       r.Index,
			Health:     r.Health,
			Status:     r.Status,
			UUID:       r.UUID,
			Docs:       parseEsCatInt(r.Docs),
			StoreBytes: parseEsCatInt(r.Store),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// EsGetMapping 获取索引映射与设置(JSON 文本)。
func (c *Conn) EsGetMapping(index string) (*model.EsIndexMapping, error) {
	es, err := c.esClient()
	if err != nil {
		return nil, err
	}
	name, err := validateEsIndexName(index)
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	out := &model.EsIndexMapping{Index: name}
	_, mapBody, err := es.request(ctx, http.MethodGet, "/"+esPathIndex(name)+"/_mapping", nil, nil)
	if err != nil {
		return nil, err
	}
	var mappingResp map[string]struct {
		Mappings json.RawMessage `json:"mappings"`
	}
	if err := json.Unmarshal(mapBody, &mappingResp); err == nil {
		if entry, ok := mappingResp[name]; ok && len(entry.Mappings) > 0 {
			out.Mappings = prettyJSON(string(entry.Mappings))
		} else {
			for _, entry := range mappingResp {
				if len(entry.Mappings) > 0 {
					out.Mappings = prettyJSON(string(entry.Mappings))
					break
				}
			}
		}
	}
	if out.Mappings == "" {
		out.Mappings = prettyJSON(string(mapBody))
	}
	_, setBody, serr := es.request(ctx, http.MethodGet, "/"+esPathIndex(name)+"/_settings", nil, nil)
	if serr == nil {
		var settingsResp map[string]struct {
			Settings json.RawMessage `json:"settings"`
		}
		if json.Unmarshal(setBody, &settingsResp) == nil {
			if entry, ok := settingsResp[name]; ok && len(entry.Settings) > 0 {
				out.Settings = prettyJSON(string(entry.Settings))
			} else {
				for _, entry := range settingsResp {
					if len(entry.Settings) > 0 {
						out.Settings = prettyJSON(string(entry.Settings))
						break
					}
				}
			}
		}
		if out.Settings == "" {
			out.Settings = prettyJSON(string(setBody))
		}
	}
	return out, nil
}

// EsSearch 执行搜索(DSL 为完整请求体 JSON, 支持原始 DSL 透传)。
func (c *Conn) EsSearch(req model.EsSearchRequest) (*model.EsSearchResult, error) {
	es, err := c.esClient()
	if err != nil {
		return nil, err
	}
	index := strings.TrimSpace(req.Index)
	if index == "" {
		index = "_all"
	}
	bodyMap := map[string]any{}
	if raw := strings.TrimSpace(req.DSL); raw != "" {
		if err := json.Unmarshal([]byte(raw), &bodyMap); err != nil {
			return nil, fmt.Errorf("查询 DSL JSON 格式错误: %w", err)
		}
	} else {
		bodyMap["query"] = map[string]any{"match_all": map[string]any{}}
	}
	if req.From > 0 {
		bodyMap["from"] = req.From
	}
	if req.Size > 0 {
		bodyMap["size"] = req.Size
	}
	body, err := json.Marshal(bodyMap)
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(60)
	defer cancel()
	_, respBody, err := es.request(ctx, http.MethodPost, "/"+esPathIndex(index)+"/_search", nil, body)
	if err != nil {
		return nil, err
	}
	return parseEsSearchResponse(respBody)
}

// EsGetDoc 按 _id 读取文档; 文档不存在返回 Found=false。
func (c *Conn) EsGetDoc(index, id string) (*model.EsDoc, error) {
	es, err := c.esClient()
	if err != nil {
		return nil, err
	}
	name, err := validateEsIndexName(index)
	if err != nil {
		return nil, err
	}
	docID := strings.TrimSpace(id)
	if docID == "" {
		return nil, errors.New("文档 _id 不能为空")
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	status, body, err := es.request(ctx, http.MethodGet, "/"+esPathIndex(name)+"/_doc/"+url.PathEscape(docID), nil, nil)
	if err != nil {
		if status == http.StatusNotFound {
			return &model.EsDoc{Index: name, ID: docID, Found: false}, nil
		}
		return nil, err
	}
	var resp struct {
		Index   string          `json:"_index"`
		ID      string          `json:"_id"`
		Version int64           `json:"_version"`
		Found   bool            `json:"found"`
		Source  json.RawMessage `json:"_source"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析文档响应失败: %w", err)
	}
	out := &model.EsDoc{Index: resp.Index, ID: resp.ID, Version: resp.Version, Found: resp.Found}
	if len(resp.Source) > 0 && string(resp.Source) != "null" {
		out.Source = prettyJSON(string(resp.Source))
	}
	if out.Index == "" {
		out.Index = name
	}
	if out.ID == "" {
		out.ID = docID
	}
	return out, nil
}

func requireJSONObject(raw, what string) (map[string]any, error) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, fmt.Errorf("%s必须为合法 JSON 对象: %w", what, err)
	}
	if obj == nil {
		return nil, fmt.Errorf("%s必须为 JSON 对象", what)
	}
	return obj, nil
}

// EsIndexDoc 新增/覆盖文档(id 为空时由 ES 自动生成 _id)。
func (c *Conn) EsIndexDoc(index, id, source string) (*model.EsDoc, error) {
	es, err := c.esClient()
	if err != nil {
		return nil, err
	}
	name, err := validateEsIndexName(index)
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(source)
	if raw == "" {
		return nil, errors.New("文档内容不能为空")
	}
	if _, err := requireJSONObject(raw, "文档内容"); err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	path := "/" + esPathIndex(name) + "/_doc"
	method := http.MethodPost
	docID := strings.TrimSpace(id)
	if docID != "" {
		path += "/" + url.PathEscape(docID)
		method = http.MethodPut
	}
	_, body, err := es.request(ctx, method, path, nil, []byte(raw))
	if err != nil {
		return nil, err
	}
	var resp struct {
		Index   string `json:"_index"`
		ID      string `json:"_id"`
		Version int64  `json:"_version"`
		Result  string `json:"result"`
	}
	_ = json.Unmarshal(body, &resp)
	out := &model.EsDoc{
		Index:   resp.Index,
		ID:      resp.ID,
		Version: resp.Version,
		Result:  resp.Result,
		Found:   true,
		Source:  prettyJSON(raw),
	}
	if out.Index == "" {
		out.Index = name
	}
	if out.ID == "" {
		out.ID = docID
	}
	return out, nil
}

// EsUpdateDoc 局部更新文档(doc 为部分文档 JSON)。
func (c *Conn) EsUpdateDoc(index, id, doc string) (*model.EsDoc, error) {
	es, err := c.esClient()
	if err != nil {
		return nil, err
	}
	name, err := validateEsIndexName(index)
	if err != nil {
		return nil, err
	}
	docID := strings.TrimSpace(id)
	if docID == "" {
		return nil, errors.New("文档 _id 不能为空")
	}
	raw := strings.TrimSpace(doc)
	if raw == "" {
		return nil, errors.New("更新内容不能为空")
	}
	obj, err := requireJSONObject(raw, "更新内容")
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{"doc": obj})
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	_, body, err := es.request(ctx, http.MethodPost, "/"+esPathIndex(name)+"/_update/"+url.PathEscape(docID), nil, payload)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Index   string `json:"_index"`
		ID      string `json:"_id"`
		Version int64  `json:"_version"`
		Result  string `json:"result"`
	}
	_ = json.Unmarshal(body, &resp)
	out := &model.EsDoc{Index: resp.Index, ID: resp.ID, Version: resp.Version, Result: resp.Result, Found: true, Source: prettyJSON(raw)}
	if out.Index == "" {
		out.Index = name
	}
	if out.ID == "" {
		out.ID = docID
	}
	return out, nil
}

// EsDeleteDoc 按 _id 删除文档。
func (c *Conn) EsDeleteDoc(index, id string) error {
	es, err := c.esClient()
	if err != nil {
		return err
	}
	name, err := validateEsIndexName(index)
	if err != nil {
		return err
	}
	docID := strings.TrimSpace(id)
	if docID == "" {
		return errors.New("文档 _id 不能为空")
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	if _, _, err := es.request(ctx, http.MethodDelete, "/"+esPathIndex(name)+"/_doc/"+url.PathEscape(docID), nil, nil); err != nil {
		return err
	}
	return nil
}

// EsCreateIndex 创建索引(可选 mappings/settings 请求体)。
func (c *Conn) EsCreateIndex(index, body string) error {
	es, err := c.esClient()
	if err != nil {
		return err
	}
	name, err := validateEsIndexName(index)
	if err != nil {
		return err
	}
	payload := []byte("{}")
	if raw := strings.TrimSpace(body); raw != "" {
		if _, err := requireJSONObject(raw, "索引配置"); err != nil {
			return err
		}
		payload = []byte(raw)
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	if _, _, err := es.request(ctx, http.MethodPut, "/"+esPathIndex(name), nil, payload); err != nil {
		return err
	}
	return nil
}

// EsDeleteIndex 删除索引(禁止通配/多索引批量删除以避免误删)。
func (c *Conn) EsDeleteIndex(index string) error {
	es, err := c.esClient()
	if err != nil {
		return err
	}
	name, err := validateEsIndexName(index)
	if err != nil {
		return err
	}
	ctx, cancel := c.contextWithTimeout(30)
	defer cancel()
	if _, _, err := es.request(ctx, http.MethodDelete, "/"+esPathIndex(name), nil, nil); err != nil {
		return err
	}
	return nil
}
