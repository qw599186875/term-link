package mqx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"termlink/backend/model"
)

// mqttState EMQX(MQTT) 连接状态。
type mqttState struct {
	client mqtt.Client
	mgmt   *emqxMgmt
	params *connParams
}

// emqxMgmt EMQX 5 Management HTTP API 客户端(需 apiKey/apiSecret, 可选)。
type emqxMgmt struct {
	baseURL   string
	apiKey    string
	apiSecret string
	client    *http.Client
}

// newEmqxMgmt 构建 EMQX Management API 客户端(未配置 apiKey/apiSecret 时返回 nil)。
func newEmqxMgmt(p *connParams) *emqxMgmt {
	apiKey := p.resolveSecrets("apiKey")
	apiSecret := p.resolveSecrets("apiSecret")
	if apiKey == "" && apiSecret == "" {
		return nil
	}
	port := p.intVal("mgmtPort", 18083)
	scheme := strings.ToLower(p.get("mgmtScheme"))
	if scheme != "https" {
		scheme = "http"
	}
	return &emqxMgmt{
		baseURL:   scheme + "://" + net.JoinHostPort(p.host, strconv.Itoa(port)),
		apiKey:    apiKey,
		apiSecret: apiSecret,
		client:    &http.Client{Timeout: p.timeout()},
	}
}

func (m *emqxMgmt) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if m.apiKey != "" || m.apiSecret != "" {
		req.SetBasicAuth(m.apiKey, m.apiSecret)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 EMQX Management API 失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 EMQX Management API 响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("EMQX Management API %s 返回 HTTP %d: %s", path, resp.StatusCode, trimSnippet(body, 200))
	}
	return body, nil
}

func openMQTT(ctx context.Context, p *connParams) (*mqttState, error) {
	opts := mqtt.NewClientOptions()
	useTLS := p.boolVal("tls", false)
	scheme := "tcp://"
	if useTLS {
		scheme = "ssl://"
	}
	opts.AddBroker(scheme + p.addr())
	clientID := p.get("clientId")
	if clientID == "" {
		clientID = newID("termlink")
	}
	opts.SetClientID(clientID)
	opts.SetCleanSession(p.boolVal("cleanStart", true))
	opts.SetKeepAlive(time.Duration(p.intVal("keepAlive", 60)) * time.Second)
	opts.SetAutoReconnect(true)
	opts.SetMaxReconnectInterval(30 * time.Second)
	opts.SetConnectTimeout(p.timeout())
	opts.SetWriteTimeout(p.timeout())
	if p.username != "" {
		opts.SetUsername(p.username)
		opts.SetPassword(p.password)
	}
	if useTLS {
		opts.SetTLSConfig(p.tlsConfig())
	}
	switch strings.ToLower(p.get("mqttVersion")) {
	case "", "4", "3.1.1", "v3.1.1":
		opts.SetProtocolVersion(4)
	case "3", "3.1", "v3.1":
		opts.SetProtocolVersion(3)
	default:
		return nil, fmt.Errorf("不支持的 MQTT 协议版本: %s（可选 3.1 / 3.1.1）", p.get("mqttVersion"))
	}

	client := mqtt.NewClient(opts)
	tok := client.Connect()
	select {
	case <-tok.Done():
		if err := tok.Error(); err != nil {
			return nil, fmt.Errorf("EMQX(MQTT) 连接失败: %w", err)
		}
	case <-ctx.Done():
		client.Disconnect(0)
		return nil, fmt.Errorf("EMQX(MQTT) 连接超时: %w", ctx.Err())
	}
	return &mqttState{client: client, mgmt: newEmqxMgmt(p), params: p}, nil
}

func (s *mqttState) close() {
	if s == nil || s.client == nil {
		return
	}
	s.client.Disconnect(250)
}

func waitMQTTToken(ctx context.Context, tok mqtt.Token) error {
	select {
	case <-tok.Done():
		return tok.Error()
	case <-ctx.Done():
		return fmt.Errorf("MQTT 操作超时: %w", ctx.Err())
	}
}

func intFromAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	}
	return 0
}

// mqttOverview 读取 EMQX Management API 概览(未配置或请求失败时 Available=false, 不返回错误)。
func (c *Conn) mqttOverview(ctx context.Context) *model.MqEmqxOverview {
	ov := &model.MqEmqxOverview{}
	if c.mqtt == nil || c.mqtt.mgmt == nil {
		ov.Error = "未配置 EMQX Management API（需在高级属性中提供 apiKey/apiSecret）"
		return ov
	}
	m := c.mqtt.mgmt

	statusBody, err := m.get(ctx, "/api/v5/status")
	if err != nil {
		ov.Error = err.Error()
		return ov
	}
	var statusObj struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(statusBody, &statusObj) == nil && statusObj.Status != "" {
		ov.NodeStatus = statusObj.Status
	} else {
		ov.NodeStatus = trimSnippet(statusBody, 80)
	}

	statsBody, err := m.get(ctx, "/api/v5/stats")
	if err != nil {
		ov.Error = err.Error()
		return ov
	}
	var statsArr []map[string]any
	var statsObj map[string]any
	switch {
	case json.Unmarshal(statsBody, &statsArr) == nil:
		for _, item := range statsArr {
			ov.Connections += intFromAny(item["live_connections"])
			ov.Subscriptions += intFromAny(item["subscriptions"])
			ov.Topics += intFromAny(item["topics"])
		}
	case json.Unmarshal(statsBody, &statsObj) == nil:
		ov.Connections = intFromAny(statsObj["live_connections"])
		ov.Subscriptions = intFromAny(statsObj["subscriptions"])
		ov.Topics = intFromAny(statsObj["topics"])
	default:
		ov.Error = "解析 EMQX /api/v5/stats 响应失败"
		return ov
	}

	nodesBody, err := m.get(ctx, "/api/v5/nodes")
	if err != nil {
		ov.Error = err.Error()
		return ov
	}
	var nodes []map[string]any
	if json.Unmarshal(nodesBody, &nodes) == nil && len(nodes) > 0 {
		n := nodes[0]
		if v, ok := n["version"].(string); ok {
			ov.Version = v
		}
		if ns, ok := n["node_status"].(string); ok && ns != "" {
			if ov.NodeStatus == "" {
				ov.NodeStatus = ns
			} else {
				ov.NodeStatus += " (" + ns + ")"
			}
		}
	}
	ov.Available = true
	return ov
}

func (c *Conn) mqttListDestinations(_ context.Context) ([]model.MqDestination, error) {
	ops := model.MqDestinationOps{Publish: true, Subscribe: true}
	c.subsMu.Lock()
	seen := make(map[string]bool, len(c.subs))
	names := make([]string, 0, len(c.subs))
	for _, s := range c.subs {
		if s.target != "" && !seen[s.target] {
			seen[s.target] = true
			names = append(names, s.target)
		}
	}
	c.subsMu.Unlock()
	sort.Strings(names)
	out := make([]model.MqDestination, 0, len(names))
	for _, name := range names {
		out = append(out, model.MqDestination{
			Name:         name,
			Type:         "topic",
			SupportedOps: ops,
			Note:         "EMQX(MQTT) 主题由发布/订阅即时使用，无原生创建/删除；列表展示当前订阅中的主题",
		})
	}
	return out, nil
}

func (c *Conn) mqttPublish(ctx context.Context, req model.MqPublishRequest) (*model.MqPublishResult, error) {
	if req.Target == "" {
		return nil, errors.New("发布主题(Topic)不能为空")
	}
	if req.QoS < 0 || req.QoS > 2 {
		return nil, fmt.Errorf("MQTT QoS 需为 0/1/2，当前为 %d", req.QoS)
	}
	payload, err := decodePublishBody(req)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	pctx, cancel := deriveTimeout(ctx, c.params.timeout(), req.TimeoutMs)
	defer cancel()
	tok := c.mqtt.client.Publish(req.Target, byte(req.QoS), req.Retain, payload)
	if err := waitMQTTToken(pctx, tok); err != nil {
		return nil, fmt.Errorf("MQTT 发布失败: %w", err)
	}
	return &model.MqPublishResult{
		OK:        true,
		Target:    req.Target,
		ElapsedMs: time.Since(started).Milliseconds(),
		Detail:    fmt.Sprintf("已发布 %d 字节, QoS %d, retain=%t", len(payload), req.QoS, req.Retain),
	}, nil
}

func (c *Conn) mqttStartSubscribe(req model.MqSubscribeRequest) (*subscription, error) {
	if req.QoS < 0 || req.QoS > 2 {
		return nil, fmt.Errorf("MQTT QoS 需为 0/1/2，当前为 %d", req.QoS)
	}
	sub := c.newSubscription(req, req.Target, "topic", "", true, false)
	callback := func(_ mqtt.Client, m mqtt.Message) {
		payload := m.Payload()
		body, enc, truncated := encodeMessageBody(payload)
		sub.push(model.MqMessage{
			ID:           nextMsgID("mqtt"),
			Destination:  m.Topic(),
			Body:         body,
			BodyEncoding: enc,
			Size:         len(payload),
			Truncated:    truncated,
			Headers: map[string]string{
				"duplicate": strconv.FormatBool(m.Duplicate()),
				"messageId": strconv.Itoa(int(m.MessageID())),
			},
			QoS:    int(m.Qos()),
			Retain: m.Retained(),
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.params.timeout())
	defer cancel()
	tok := c.mqtt.client.Subscribe(req.Target, byte(req.QoS), callback)
	if err := waitMQTTToken(ctx, tok); err != nil {
		return nil, fmt.Errorf("MQTT 订阅失败: %w", err)
	}
	topic := req.Target
	sub.setStop(func() error {
		uctx, ucancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ucancel()
		utok := c.mqtt.client.Unsubscribe(topic)
		return waitMQTTToken(uctx, utok)
	})
	return sub, nil
}
