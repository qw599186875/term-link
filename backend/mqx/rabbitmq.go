package mqx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	amqp091 "github.com/rabbitmq/amqp091-go"

	"termlink/backend/model"
)

// amqpState RabbitMQ(AMQP 0-9-1) 连接状态。
type amqpState struct {
	conn   *amqp091.Connection
	pubCh  *amqp091.Channel
	mgmt   *rabbitMgmt
	params *connParams
	mu     sync.Mutex // 串行化发布, 避免通道并发写冲突
}

// rabbitMgmt RabbitMQ Management HTTP API 客户端(需显式配置 mgmt* 扩展属性)。
type rabbitMgmt struct {
	baseURL string
	user    string
	pass    string
	vhost   string
	client  *http.Client
}

// newRabbitMgmt 构建 Management API 客户端(未配置任何 mgmt* 扩展属性时返回 nil)。
func newRabbitMgmt(p *connParams) *rabbitMgmt {
	hasMgmtConfig := p.get("mgmtPort") != "" || p.get("mgmtScheme") != "" ||
		p.get("mgmtUsername") != "" || p.get("mgmtPassword") != "" ||
		p.get("mgmtVhost") != "" || p.boolVal("enableMgmt", false)
	if !hasMgmtConfig {
		return nil
	}
	port := p.intVal("mgmtPort", 15672)
	scheme := strings.ToLower(p.get("mgmtScheme"))
	if scheme != "https" {
		scheme = "http"
	}
	user := p.get("mgmtUsername")
	if user == "" {
		user = p.username
	}
	if user == "" {
		user = "guest"
	}
	pass := p.resolveSecrets("mgmtPassword")
	if pass == "" {
		pass = p.password
	}
	if pass == "" {
		pass = "guest"
	}
	vhost := p.get("vhost")
	if vhost == "" {
		vhost = "/"
	}
	return &rabbitMgmt{
		baseURL: scheme + "://" + net.JoinHostPort(p.host, strconv.Itoa(port)),
		user:    user,
		pass:    pass,
		vhost:   vhost,
		client:  &http.Client{Timeout: p.timeout()},
	}
}

func (m *rabbitMgmt) do(ctx context.Context, method, path string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.SetBasicAuth(m.user, m.pass)
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 RabbitMQ Management API 失败: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 RabbitMQ Management API 响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return data, fmt.Errorf("RabbitMQ Management API %s %s 返回 HTTP %d: %s", method, path, resp.StatusCode, trimSnippet(data, 300))
	}
	return data, nil
}

func (m *rabbitMgmt) check(ctx context.Context) error {
	_, err := m.do(ctx, http.MethodGet, "/api/overview", nil)
	return err
}

func (m *rabbitMgmt) resolveVhost(vhost string) string {
	if v := strings.TrimSpace(vhost); v != "" {
		return v
	}
	if m.vhost != "" {
		return m.vhost
	}
	return "/"
}

func (m *rabbitMgmt) queuePath(vhost, name string) string {
	p := "/api/queues/" + url.PathEscape(m.resolveVhost(vhost))
	if name != "" {
		p += "/" + url.PathEscape(name)
	}
	return p
}

func (m *rabbitMgmt) exchangePath(vhost, name string) string {
	p := "/api/exchanges/" + url.PathEscape(m.resolveVhost(vhost))
	if name != "" {
		p += "/" + url.PathEscape(name)
	}
	return p
}

type rabbitQueueInfo struct {
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Durable    bool           `json:"durable"`
	AutoDelete bool           `json:"auto_delete"`
	Messages   int64          `json:"messages"`
	Consumers  int            `json:"consumers"`
	Arguments  map[string]any `json:"arguments"`
}

type rabbitExchangeInfo struct {
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Durable    bool           `json:"durable"`
	AutoDelete bool           `json:"auto_delete"`
	Internal   bool           `json:"internal"`
	Arguments  map[string]any `json:"arguments"`
}

func openAMQP(_ context.Context, p *connParams) (*amqpState, error) {
	vhost := p.get("vhost")
	if vhost == "" {
		vhost = "/"
	}
	hb := 0
	if raw := p.get("heartbeat"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 3600 {
			return nil, fmt.Errorf("RabbitMQ heartbeat 无效: %s（0-3600 秒）", raw)
		}
		hb = n
	}
	cfg := amqp091.Config{
		Vhost:     vhost,
		Heartbeat: time.Duration(hb) * time.Second,
		Dial: func(network, addr string) (net.Conn, error) {
			return net.DialTimeout(network, addr, p.timeout())
		},
	}
	if p.username != "" {
		cfg.SASL = []amqp091.Authentication{&amqp091.PlainAuth{Username: p.username, Password: p.password}}
	}
	scheme := "amqp"
	if p.boolVal("tls", false) {
		scheme = "amqps"
		cfg.TLSClientConfig = p.tlsConfig()
	}
	conn, err := amqp091.DialConfig(scheme+"://"+p.addr(), cfg)
	if err != nil {
		return nil, fmt.Errorf("RabbitMQ 连接失败: %w", err)
	}
	pubCh, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("创建 RabbitMQ 发布通道失败: %w", err)
	}
	return &amqpState{conn: conn, pubCh: pubCh, mgmt: newRabbitMgmt(p), params: p}, nil
}

func (s *amqpState) close() {
	if s == nil {
		return
	}
	if s.pubCh != nil {
		_ = s.pubCh.Close()
	}
	if s.conn != nil {
		_ = s.conn.Close()
	}
}

func parseArgumentsMap(raw string) (map[string]any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "-" {
		return map[string]any{}, nil
	}
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("参数(arguments)需为 JSON 对象: %w", err)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, nil
}

func (c *Conn) amqpListDestinations(ctx context.Context) ([]model.MqDestination, error) {
	if c.amqp.mgmt == nil {
		return nil, errors.New("RabbitMQ 目标列表需要配置 Management API：请在高级属性中设置 mgmtPort（默认 15672）、mgmtUsername、mgmtPassword")
	}
	m := c.amqp.mgmt
	out := make([]model.MqDestination, 0, 16)

	qBody, err := m.do(ctx, http.MethodGet, m.queuePath("", ""), nil)
	if err != nil {
		return nil, err
	}
	var queues []rabbitQueueInfo
	if err := json.Unmarshal(qBody, &queues); err != nil {
		return nil, fmt.Errorf("解析 RabbitMQ 队列列表失败: %w", err)
	}
	queueOps := model.MqDestinationOps{Create: true, Update: true, Delete: true, Purge: true, Publish: true, Subscribe: true}
	for _, q := range queues {
		attrs, _ := json.Marshal(map[string]any{
			"type":        "queue",
			"auto_delete": q.AutoDelete,
			"arguments":   q.Arguments,
		})
		out = append(out, model.MqDestination{
			Name:          q.Name,
			Type:          "queue",
			Attrs:         string(attrs),
			Durable:       q.Durable,
			MessageCount:  q.Messages,
			ConsumerCount: q.Consumers,
			SupportedOps:  queueOps,
		})
	}

	eBody, err := m.do(ctx, http.MethodGet, m.exchangePath("", ""), nil)
	if err != nil {
		return nil, err
	}
	var exchanges []rabbitExchangeInfo
	if err := json.Unmarshal(eBody, &exchanges); err != nil {
		return nil, fmt.Errorf("解析 RabbitMQ 交换机列表失败: %w", err)
	}
	exchangeOps := model.MqDestinationOps{Create: true, Update: true, Delete: true, Publish: true, Subscribe: true}
	for _, e := range exchanges {
		attrs, _ := json.Marshal(map[string]any{
			"type":        e.Type,
			"internal":    e.Internal,
			"auto_delete": e.AutoDelete,
			"arguments":   e.Arguments,
		})
		out = append(out, model.MqDestination{
			Name:         e.Name,
			Type:         "exchange",
			Attrs:        string(attrs),
			Durable:      e.Durable,
			SupportedOps: exchangeOps,
			Note:         "交换机类型: " + e.Type,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (c *Conn) requireRabbitMgmt() (*rabbitMgmt, error) {
	if c.amqp.mgmt == nil {
		return nil, errors.New("该操作需要 RabbitMQ Management API：请在高级属性中设置 mgmtPort（默认 15672）、mgmtUsername、mgmtPassword")
	}
	return c.amqp.mgmt, nil
}

func (c *Conn) amqpUpsertDestination(ctx context.Context, req model.MqDestinationRequest, update bool) error {
	if c.amqp == nil {
		return errors.New("RabbitMQ 连接未就绪")
	}
	m, err := c.requireRabbitMgmt()
	if err != nil {
		return err
	}
	args, err := parseArgumentsMap(req.Arguments)
	if err != nil {
		return err
	}
	typ := strings.ToLower(strings.TrimSpace(req.Type))
	if typ == "" {
		typ = "queue"
	}
	switch typ {
	case "queue":
		body := map[string]any{
			"durable":     req.Durable,
			"auto_delete": req.AutoDelete,
			"arguments":   args,
		}
		_, err = m.do(ctx, http.MethodPut, m.queuePath(req.Vhost, req.Name), body)
		return err
	case "exchange":
		kind := strings.ToLower(strings.TrimSpace(req.ExchangeType))
		if kind == "" {
			if update {
				// 修改交换机时未指定类型, 沿用当前类型避免被误改为 direct。
				data, gerr := m.do(ctx, http.MethodGet, m.exchangePath(req.Vhost, req.Name), nil)
				if gerr != nil {
					return gerr
				}
				var cur rabbitExchangeInfo
				if jerr := json.Unmarshal(data, &cur); jerr == nil && cur.Type != "" {
					kind = strings.ToLower(cur.Type)
				}
			}
			if kind == "" {
				kind = "direct"
			}
		}
		switch kind {
		case "direct", "fanout", "topic", "headers":
		default:
			return fmt.Errorf("不支持的交换机类型: %s（可选 direct/fanout/topic/headers）", kind)
		}
		body := map[string]any{
			"type":        kind,
			"durable":     req.Durable,
			"auto_delete": req.AutoDelete,
			"arguments":   args,
		}
		_, err = m.do(ctx, http.MethodPut, m.exchangePath(req.Vhost, req.Name), body)
		return err
	default:
		return fmt.Errorf("不支持的 RabbitMQ 目标类型: %s（可选 queue/exchange）", req.Type)
	}
}

func (c *Conn) amqpCreateDestination(ctx context.Context, req model.MqDestinationRequest) error {
	return c.amqpUpsertDestination(ctx, req, false)
}

func (c *Conn) amqpUpdateDestination(ctx context.Context, req model.MqDestinationRequest) error {
	return c.amqpUpsertDestination(ctx, req, true)
}

func (c *Conn) amqpDeleteDestination(ctx context.Context, req model.MqDestinationRequest) error {
	m, err := c.requireRabbitMgmt()
	if err != nil {
		return err
	}
	typ := strings.ToLower(strings.TrimSpace(req.Type))
	if typ == "exchange" {
		_, err = m.do(ctx, http.MethodDelete, m.exchangePath(req.Vhost, req.Name), nil)
		return err
	}
	_, err = m.do(ctx, http.MethodDelete, m.queuePath(req.Vhost, req.Name), nil)
	return err
}

func (c *Conn) amqpPurgeDestination(ctx context.Context, req model.MqDestinationRequest) error {
	m, err := c.requireRabbitMgmt()
	if err != nil {
		return err
	}
	_, err = m.do(ctx, http.MethodDelete, m.queuePath(req.Vhost, req.Name)+"/contents", nil)
	return err
}

func (c *Conn) amqpPublish(ctx context.Context, req model.MqPublishRequest) (*model.MqPublishResult, error) {
	if c.amqp == nil || c.amqp.pubCh == nil {
		return nil, errors.New("RabbitMQ 连接未就绪")
	}
	payload, err := decodePublishBody(req)
	if err != nil {
		return nil, err
	}
	exchange := strings.TrimSpace(req.Exchange)
	routingKey := strings.TrimSpace(req.RoutingKey)
	if routingKey == "" {
		routingKey = req.Target
	}
	if exchange == "" && routingKey == "" {
		return nil, errors.New("请指定目标队列(或交换机+路由键)")
	}
	headers := amqp091.Table{}
	for k, v := range req.Headers {
		headers[k] = v
	}
	msgID := nextMsgID("amqp")
	pub := amqp091.Publishing{
		Headers:      headers,
		ContentType:  defaultContentType(req),
		DeliveryMode: 2,
		MessageId:    msgID,
		Timestamp:    time.Now(),
		Body:         payload,
	}
	for k, v := range req.Properties {
		switch k {
		case "deliveryMode":
			if n, perr := strconv.Atoi(strings.TrimSpace(v)); perr == nil && (n == 1 || n == 2) {
				pub.DeliveryMode = uint8(n)
			}
		case "priority":
			pub.Priority = uint8FromString(v, 0)
		case "correlationId":
			pub.CorrelationId = v
		case "replyTo":
			pub.ReplyTo = v
		case "expiration":
			pub.Expiration = v
		case "messageId":
			if strings.TrimSpace(v) != "" {
				pub.MessageId = strings.TrimSpace(v)
			}
		case "type":
			pub.Type = v
		case "appId":
			pub.AppId = v
		case "contentEncoding":
			pub.ContentEncoding = v
		case "userId":
			pub.UserId = v
		default:
			headers[k] = v
		}
	}
	started := time.Now()
	pctx, cancel := deriveTimeout(ctx, c.params.timeout(), req.TimeoutMs)
	defer cancel()
	c.amqp.mu.Lock()
	err = c.amqp.pubCh.PublishWithContext(pctx, exchange, routingKey, false, false, pub)
	c.amqp.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("RabbitMQ 发布失败: %w", err)
	}
	target := req.Target
	if target == "" {
		target = routingKey
	}
	return &model.MqPublishResult{
		OK:        true,
		Target:    target,
		ID:        pub.MessageId,
		ElapsedMs: time.Since(started).Milliseconds(),
		Detail:    fmt.Sprintf("exchange=%q routingKey=%q, %d 字节", exchange, routingKey, len(payload)),
	}, nil
}

func (c *Conn) amqpStartSubscribe(req model.MqSubscribeRequest) (*subscription, error) {
	if c.amqp == nil || c.amqp.conn == nil {
		return nil, errors.New("RabbitMQ 连接未就绪")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "queue"
	}
	if mode != "queue" && mode != "exchange" {
		return nil, fmt.Errorf("未知的 RabbitMQ 订阅模式: %s（可选 queue/exchange）", req.Mode)
	}
	autoAck := req.AutoAck
	group := strings.TrimSpace(req.Group)
	sub := c.newSubscription(req, req.Target, mode, group, autoAck, !autoAck)
	ch, err := c.amqp.conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("创建 RabbitMQ 消费通道失败: %w", err)
	}
	queueName := req.Target
	exclusive := false
	if mode == "exchange" {
		q, derr := ch.QueueDeclare("", false, true, true, false, nil)
		if derr != nil {
			_ = ch.Close()
			return nil, fmt.Errorf("声明临时队列失败: %w", derr)
		}
		bindingKey := strings.TrimSpace(req.Filter)
		if berr := ch.QueueBind(q.Name, bindingKey, req.Target, false, nil); berr != nil {
			_ = ch.Close()
			return nil, fmt.Errorf("绑定交换机失败: %w", berr)
		}
		queueName = q.Name
		exclusive = true
	}
	tag := group
	if tag == "" {
		tag = sub.id
	}
	deliveries, err := ch.Consume(queueName, tag, autoAck, exclusive, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("RabbitMQ 开始消费失败: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case d, ok := <-deliveries:
				if !ok {
					if ctx.Err() == nil {
						sub.setLastErr("AMQP 消费通道已关闭")
					}
					return
				}
				body, enc, truncated := encodeMessageBody(d.Body)
				msgID := nextMsgID("amqp")
				headers := make(map[string]string, len(d.Headers))
				for k, v := range d.Headers {
					headers[k] = fmt.Sprint(v)
				}
				props := map[string]string{
					"exchange":     d.Exchange,
					"routingKey":   d.RoutingKey,
					"deliveryMode": strconv.Itoa(int(d.DeliveryMode)),
				}
				if d.DeliveryTag > 0 {
					props["deliveryTag"] = strconv.FormatUint(d.DeliveryTag, 10)
				}
				if d.CorrelationId != "" {
					props["correlationId"] = d.CorrelationId
				}
				if d.ReplyTo != "" {
					props["replyTo"] = d.ReplyTo
				}
				if d.MessageId != "" {
					props["messageId"] = d.MessageId
				}
				if d.Type != "" {
					props["type"] = d.Type
				}
				if d.AppId != "" {
					props["appId"] = d.AppId
				}
				if d.ContentEncoding != "" {
					props["contentEncoding"] = d.ContentEncoding
				}
				if d.Priority > 0 {
					props["priority"] = strconv.Itoa(int(d.Priority))
				}
				ts := d.Timestamp
				if ts.IsZero() {
					ts = time.Now()
				}
				msg := model.MqMessage{
					ID:           msgID,
					Destination:  sub.target,
					Body:         body,
					BodyEncoding: enc,
					Size:         len(d.Body),
					Truncated:    truncated,
					ContentType:  d.ContentType,
					Headers:      headers,
					Properties:   props,
					Timestamp:    ts.Format(time.RFC3339Nano),
					DeliveryTag:  d.DeliveryTag,
					Redelivered:  d.Redelivered,
				}
				if !autoAck {
					dd := d
					sub.addPendingAck(msgID, func(ack bool) error {
						if ack {
							return dd.Ack(false)
						}
						return dd.Nack(false, true)
					})
				}
				sub.push(msg)
			}
		}
	}()
	sub.setStop(func() error {
		cancel()
		err := ch.Cancel(tag, false)
		cerr := ch.Close()
		if err != nil && !errors.Is(err, amqp091.ErrClosed) {
			return err
		}
		if cerr != nil && !errors.Is(cerr, amqp091.ErrClosed) {
			return cerr
		}
		return nil
	})
	return sub, nil
}
