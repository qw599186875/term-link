package mqx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-stomp/stomp/v3"
	"github.com/go-stomp/stomp/v3/frame"

	"termlink/backend/model"
)

// stompState ActiveMQ(STOMP 1.0/1.1/1.2) 连接状态。
type stompState struct {
	conn   *stomp.Conn
	params *connParams
	mu     sync.Mutex // 串行化发送, 避免多 goroutine 并发写同一帧序列
}

func openStomp(ctx context.Context, p *connParams) (*stompState, error) {
	dialer := &net.Dialer{Timeout: p.timeout()}
	var (
		raw net.Conn
		err error
	)
	if p.boolVal("tls", false) {
		raw, err = tlsDialWithDialer(dialer, p)
	} else {
		raw, err = dialer.DialContext(ctx, "tcp", p.addr())
	}
	if err != nil {
		return nil, fmt.Errorf("ActiveMQ(STOMP) 连接失败: %w", err)
	}
	opts := make([]func(*stomp.Conn) error, 0, 6)
	if p.username != "" {
		opts = append(opts, stomp.ConnOpt.Login(p.username, p.password))
	}
	host := p.get("virtualHost")
	if host == "" {
		host = p.host
	}
	opts = append(opts, stomp.ConnOpt.Host(host), stomp.ConnOpt.MsgSendTimeout(p.timeout()))
	if hbRaw := p.get("heartbeat"); hbRaw != "" {
		n, perr := strconv.Atoi(hbRaw)
		if perr != nil || n < 0 || n > 3600 {
			_ = raw.Close()
			return nil, fmt.Errorf("ActiveMQ heartbeat 无效: %s（0-3600 秒）", hbRaw)
		}
		d := time.Duration(n) * time.Second
		opts = append(opts, stomp.ConnOpt.HeartBeat(d, d))
	}
	conn, err := stomp.ConnectWithContext(ctx, raw, opts...)
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("ActiveMQ(STOMP) 握手失败: %w", err)
	}
	return &stompState{conn: conn, params: p}, nil
}

func (s *stompState) close() {
	if s == nil || s.conn == nil {
		return
	}
	_ = s.conn.Disconnect()
}

// stompAdvisoryName 从 ActiveMQ Advisory 消息头/正文中尽力提取目标名称。
func stompAdvisoryName(msg *stomp.Message) string {
	if msg == nil {
		return ""
	}
	if msg.Header != nil {
		for _, key := range []string{"destination", "amq.destination", "originalDestination", "queue", "topic"} {
			if v := strings.TrimSpace(msg.Header.Get(key)); v != "" {
				return v
			}
		}
	}
	body := strings.TrimSpace(string(msg.Body))
	if strings.HasPrefix(body, "{") {
		var obj struct {
			Destination string `json:"destination"`
			Name        string `json:"name"`
		}
		if json.Unmarshal([]byte(body), &obj) == nil {
			if obj.Destination != "" {
				return obj.Destination
			}
			return obj.Name
		}
	}
	return body
}

// stompListDestinations 通过 ActiveMQ Advisory Topic 尽力收集队列/主题列表(取决于 Broker 是否发送 Advisory)。
func (c *Conn) stompListDestinations(ctx context.Context) ([]model.MqDestination, error) {
	if c.stomp == nil || c.stomp.conn == nil {
		return nil, errors.New("ActiveMQ 连接未就绪")
	}
	type source struct {
		advisory string
		kind     string
		sub      *stomp.Subscription
	}
	sources := []*source{
		{advisory: "/topic/ActiveMQ.Advisory.Queue", kind: "queue"},
		{advisory: "/topic/ActiveMQ.Advisory.Topic", kind: "topic"},
	}
	for _, s := range sources {
		sub, err := c.stomp.conn.Subscribe(s.advisory, stomp.AckAuto)
		if err == nil {
			s.sub = sub
		}
	}
	defer func() {
		for _, s := range sources {
			if s.sub != nil {
				_ = s.sub.Unsubscribe()
			}
		}
	}()
	active := false
	for _, s := range sources {
		if s.sub != nil {
			active = true
		}
	}
	if !active {
		return []model.MqDestination{}, nil
	}
	// 等待 Advisory 消息(窗口 600ms, 受 ctx 截止时间限制)。
	deadline := time.NewTimer(600 * time.Millisecond)
	defer deadline.Stop()
	found := map[string]string{} // name -> kind
	for {
		// 非阻塞收集一轮, 然后等待短暂间隔或超时。
		drained := false
		for _, s := range sources {
			if s.sub == nil {
				continue
			}
			for {
				select {
				case msg, ok := <-s.sub.C:
					if !ok {
						s.sub = nil
						break
					}
					if msg != nil && msg.Err == nil {
						if name := stompAdvisoryName(msg); name != "" {
							k := s.kind
							if strings.HasPrefix(name, "/topic/") {
								k = "topic"
							} else if strings.HasPrefix(name, "/queue/") {
								k = "queue"
							}
							if _, exists := found[name]; !exists {
								found[name] = k
							}
						}
					}
					drained = true
				default:
					goto nextSource
				}
			}
		nextSource:
		}
		if drained {
			continue
		}
		select {
		case <-ctx.Done():
			return buildStompAdvisoryDestinations(found), nil
		case <-deadline.C:
			return buildStompAdvisoryDestinations(found), nil
		case <-time.After(60 * time.Millisecond):
		}
	}
}

func buildStompAdvisoryDestinations(found map[string]string) []model.MqDestination {
	if len(found) == 0 {
		return []model.MqDestination{}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	sort.Strings(names)
	ops := model.MqDestinationOps{Publish: true, Subscribe: true}
	out := make([]model.MqDestination, 0, len(names))
	for _, name := range names {
		out = append(out, model.MqDestination{
			Name:         name,
			Type:         found[name],
			SupportedOps: ops,
			Note:         "来自 ActiveMQ Advisory（队列/主题由 Broker 动态创建，不支持客户端删除/清空）",
		})
	}
	return out
}

var stompReservedHeaders = map[string]bool{
	"destination":    true,
	"content-type":   true,
	"content-length": true,
	"receipt":        true,
	"transaction":    true,
}

func (c *Conn) stompPublish(_ context.Context, req model.MqPublishRequest) (*model.MqPublishResult, error) {
	if c.stomp == nil || c.stomp.conn == nil {
		return nil, errors.New("ActiveMQ 连接未就绪")
	}
	dest := normalizeStompDestination(req.Target, "queue")
	if dest == "" {
		return nil, errors.New("目标(Destination)不能为空，例如 /queue/demo 或 /topic/news")
	}
	payload, err := decodePublishBody(req)
	if err != nil {
		return nil, err
	}
	contentType := defaultContentType(req)
	merged := make(map[string]string, len(req.Headers)+len(req.Properties))
	for k, v := range req.Headers {
		merged[k] = v
	}
	for k, v := range req.Properties {
		merged[k] = v
	}
	opts := make([]func(*frame.Frame) error, 0, len(merged))
	for _, k := range sortedStringKeys(merged) {
		if k == "" || stompReservedHeaders[strings.ToLower(k)] {
			continue
		}
		opts = append(opts, stomp.SendOpt.Header(k, merged[k]))
	}
	started := time.Now()
	c.stomp.mu.Lock()
	err = c.stomp.conn.Send(dest, contentType, payload, opts...)
	c.stomp.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("ActiveMQ(STOMP) 发送失败: %w", err)
	}
	return &model.MqPublishResult{
		OK:        true,
		Target:    dest,
		ID:        nextMsgID("stomp"),
		ElapsedMs: time.Since(started).Milliseconds(),
		Detail:    fmt.Sprintf("STOMP SEND 到 %s, contentType=%s, %d 字节, %d 个自定义头", dest, contentType, len(payload), len(opts)),
	}, nil
}

func (c *Conn) stompStartSubscribe(req model.MqSubscribeRequest) (*subscription, error) {
	if c.stomp == nil || c.stomp.conn == nil {
		return nil, errors.New("ActiveMQ 连接未就绪")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		if strings.HasPrefix(strings.TrimSpace(req.Target), "/topic/") {
			mode = "topic"
		} else {
			mode = "queue"
		}
	}
	if mode != "queue" && mode != "topic" {
		return nil, fmt.Errorf("未知的 ActiveMQ 订阅模式: %s（可选 queue/topic）", req.Mode)
	}
	dest := normalizeStompDestination(req.Target, mode)
	if dest == "" {
		return nil, errors.New("订阅目标(Destination)不能为空")
	}
	autoAck := req.AutoAck
	ackMode := stomp.AckAuto
	if !autoAck {
		ackMode = stomp.AckClientIndividual
	}
	stSub, err := c.stomp.conn.Subscribe(dest, ackMode)
	if err != nil {
		return nil, fmt.Errorf("ActiveMQ(STOMP) 订阅失败: %w", err)
	}
	sub := c.newSubscription(req, dest, mode, strings.TrimSpace(req.Group), autoAck, !autoAck)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		conn := c.stomp.conn
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-stSub.C:
				if !ok {
					return
				}
				if msg == nil {
					continue
				}
				if msg.Err != nil {
					sub.setLastErr(msg.Err.Error())
					continue
				}
				headers := make(map[string]string)
				if msg.Header != nil {
					for i := 0; i < msg.Header.Len(); i++ {
						k, v := msg.Header.GetAt(i)
						headers[k] = v
					}
				}
				body, enc, truncated := encodeMessageBody(msg.Body)
				msgID := nextMsgID("stomp")
				if !autoAck {
					m := msg
					sub.addPendingAck(msgID, func(ack bool) error {
						if ack {
							return conn.Ack(m)
						}
						return conn.Nack(m)
					})
				}
				ts := strings.TrimSpace(headers["timestamp"])
				if ts == "" {
					ts = time.Now().Format(time.RFC3339Nano)
				}
				sub.push(model.MqMessage{
					ID:           msgID,
					Destination:  msg.Destination,
					Body:         body,
					BodyEncoding: enc,
					Size:         len(msg.Body),
					Truncated:    truncated,
					ContentType:  msg.ContentType,
					Headers:      headers,
					Timestamp:    ts,
					Redelivered:  strings.EqualFold(strings.TrimSpace(headers["redelivered"]), "true"),
				})
			}
		}
	}()
	sub.setStop(func() error {
		cancel()
		if err := stSub.Unsubscribe(); err != nil && !errors.Is(err, stomp.ErrCompletedSubscription) && !errors.Is(err, stomp.ErrAlreadyClosed) {
			return err
		}
		return nil
	})
	return sub, nil
}
