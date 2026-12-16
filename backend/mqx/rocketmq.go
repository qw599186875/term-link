package mqx

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	rocketmq "github.com/apache/rocketmq-client-go/v2"
	"github.com/apache/rocketmq-client-go/v2/admin"
	"github.com/apache/rocketmq-client-go/v2/consumer"
	"github.com/apache/rocketmq-client-go/v2/primitive"
	"github.com/apache/rocketmq-client-go/v2/producer"

	"termlink/backend/model"
)

// rmqState RocketMQ 连接状态。
type rmqState struct {
	params   *connParams
	admin    admin.Admin
	resolver primitive.NsResolver
	creds    primitive.Credentials
	hasCreds bool
	producer rocketmq.Producer
	closeOne sync.Once
}

func openRocketMQ(_ context.Context, p *connParams) (*rmqState, error) {
	addr := p.addr()
	resolver := primitive.NewPassthroughResolver([]string{addr})
	creds := primitive.Credentials{AccessKey: p.username, SecretKey: p.password}
	hasCreds := p.username != "" || p.password != ""

	adminOpts := []admin.AdminOption{admin.WithResolver(resolver)}
	if hasCreds {
		adminOpts = append(adminOpts, admin.WithCredentials(creds))
	}
	adm, err := admin.NewAdmin(adminOpts...)
	if err != nil {
		return nil, fmt.Errorf("创建 RocketMQ 管理客户端失败: %w", err)
	}

	group := p.get("producerGroup")
	if group == "" {
		group = "termlink-producer"
	}
	prodOpts := []producer.Option{
		producer.WithNsResolver(resolver),
		producer.WithGroupName(group),
		producer.WithRetry(2),
		producer.WithSendMsgTimeout(p.timeout()),
		producer.WithInstanceName(newID("termlink-prod")),
	}
	if hasCreds {
		prodOpts = append(prodOpts, producer.WithCredentials(creds))
	}
	prod, err := rocketmq.NewProducer(prodOpts...)
	if err != nil {
		_ = adm.Close()
		return nil, fmt.Errorf("创建 RocketMQ 生产者失败: %w", err)
	}
	if err := prod.Start(); err != nil {
		_ = adm.Close()
		return nil, fmt.Errorf("启动 RocketMQ 生产者失败: %w", err)
	}
	return &rmqState{
		params:   p,
		admin:    adm,
		resolver: resolver,
		creds:    creds,
		hasCreds: hasCreds,
		producer: prod,
	}, nil
}

func (s *rmqState) close() {
	if s == nil {
		return
	}
	s.closeOne.Do(func() {
		if s.producer != nil {
			_ = s.producer.Shutdown()
		}
		if s.admin != nil {
			_ = s.admin.Close()
		}
	})
}

func isRocketMQSystemTopic(name string) bool {
	if name == "TBW102" || name == "SCHEDULE_TOPIC_XXXX" || name == "SELF_TEST_TOPIC" {
		return true
	}
	return strings.HasPrefix(name, "%RETRY%") || strings.HasPrefix(name, "%DLQ%") || strings.HasPrefix(name, "RMQ_SYS_")
}

func (c *Conn) rmqListDestinations(ctx context.Context) ([]model.MqDestination, error) {
	list, err := c.rmq.admin.FetchAllTopicList(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取 RocketMQ 主题列表失败: %w", err)
	}
	if list == nil {
		return []model.MqDestination{}, nil
	}
	names := append([]string(nil), list.TopicList...)
	sort.Strings(names)
	ops := model.MqDestinationOps{Create: true, Delete: true, Publish: true, Subscribe: true}
	out := make([]model.MqDestination, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		note := "Broker: " + list.BrokerAddr
		if isRocketMQSystemTopic(name) {
			note += "（系统主题）"
		}
		out = append(out, model.MqDestination{
			Name:         name,
			Type:         "topic",
			SupportedOps: ops,
			Note:         note,
		})
	}
	return out, nil
}

func (c *Conn) rmqBrokerAddr(ctx context.Context) (string, error) {
	list, err := c.rmq.admin.FetchAllTopicList(ctx)
	if err != nil {
		return "", fmt.Errorf("获取 RocketMQ Broker 地址失败: %w", err)
	}
	if list == nil || strings.TrimSpace(list.BrokerAddr) == "" {
		return "", errors.New("未获取到 RocketMQ Broker 地址（请确认 NameServer 可达）")
	}
	addr := strings.TrimSpace(list.BrokerAddr)
	// FetchAllTopicList 可能返回多个 Broker(分号分隔), 创建/删除取第一个。
	if idx := strings.IndexAny(addr, ";,"); idx >= 0 {
		addr = strings.TrimSpace(addr[:idx])
	}
	return addr, nil
}

func (c *Conn) rmqCreateDestination(ctx context.Context, req model.MqDestinationRequest) error {
	broker, err := c.rmqBrokerAddr(ctx)
	if err != nil {
		return err
	}
	n := req.Partitions
	if n <= 0 {
		n = 4
	}
	opts := []admin.OptionCreate{
		admin.WithTopicCreate(req.Name),
		admin.WithBrokerAddrCreate(broker),
		admin.WithReadQueueNums(n),
		admin.WithWriteQueueNums(n),
		admin.WithPerm(6),
		admin.WithOrder(req.Order),
	}
	if err := c.rmq.admin.CreateTopic(ctx, opts...); err != nil {
		return fmt.Errorf("创建 RocketMQ 主题失败: %w", err)
	}
	return nil
}

func (c *Conn) rmqDeleteDestination(ctx context.Context, req model.MqDestinationRequest) error {
	broker, err := c.rmqBrokerAddr(ctx)
	if err != nil {
		return err
	}
	opts := []admin.OptionDelete{
		admin.WithTopicDelete(req.Name),
		admin.WithBrokerAddrDelete(broker),
		admin.WithNameSrvAddr([]string{c.rmq.params.addr()}),
	}
	if err := c.rmq.admin.DeleteTopic(ctx, opts...); err != nil {
		return fmt.Errorf("删除 RocketMQ 主题失败: %w", err)
	}
	return nil
}

func (c *Conn) rmqPublish(ctx context.Context, req model.MqPublishRequest) (*model.MqPublishResult, error) {
	if req.Target == "" {
		return nil, errors.New("RocketMQ 主题不能为空")
	}
	payload, err := decodePublishBody(req)
	if err != nil {
		return nil, err
	}
	msg := primitive.NewMessage(req.Target, payload)
	tag := strings.TrimSpace(req.Tags)
	if tag == "" {
		tag = strings.TrimSpace(req.RoutingKey)
	}
	if tag != "" {
		msg.WithTag(tag)
	}
	if len(req.Keys) > 0 {
		msg.WithKeys(req.Keys)
	}
	if req.DelayLevel > 0 {
		msg.WithDelayTimeLevel(req.DelayLevel)
	}
	props := make(map[string]string, len(req.Headers)+len(req.Properties))
	for k, v := range req.Headers {
		props[k] = v
	}
	for k, v := range req.Properties {
		props[k] = v
	}
	if len(props) > 0 {
		msg.WithProperties(props)
	}
	started := time.Now()
	pctx, cancel := deriveTimeout(ctx, c.params.timeout(), req.TimeoutMs)
	defer cancel()
	res, err := c.rmq.producer.SendSync(pctx, msg)
	if err != nil {
		return nil, fmt.Errorf("RocketMQ 发布失败: %w", err)
	}
	if res == nil {
		return nil, errors.New("RocketMQ 发布失败: 服务端未返回结果")
	}
	if res.Status != primitive.SendOK {
		return nil, fmt.Errorf("RocketMQ 发布失败: 发送状态 %v", res.Status)
	}
	partition := 0
	if res.MessageQueue != nil {
		partition = res.MessageQueue.QueueId
	}
	return &model.MqPublishResult{
		OK:        true,
		Target:    req.Target,
		ID:        res.MsgID,
		Partition: partition,
		Offset:    res.QueueOffset,
		ElapsedMs: time.Since(started).Milliseconds(),
		Detail:    fmt.Sprintf("status=%v, queueId=%d, offset=%d, %d 字节", res.Status, partition, res.QueueOffset, len(payload)),
	}, nil
}

func (c *Conn) rmqStartSubscribe(req model.MqSubscribeRequest) (*subscription, error) {
	mode := "cluster"
	consumerModel := consumer.Clustering
	switch strings.ToLower(strings.TrimSpace(req.Mode)) {
	case "broadcast", "broadcasting":
		mode = "broadcast"
		consumerModel = consumer.BroadCasting
	case "", "cluster", "clustering":
	default:
		return nil, fmt.Errorf("未知的 RocketMQ 订阅模式: %s（可选 cluster/broadcast）", req.Mode)
	}
	group := strings.TrimSpace(req.Group)
	if group == "" {
		group = "termlink-consumer"
	}
	where := consumer.ConsumeFromLastOffset
	switch strings.ToLower(strings.TrimSpace(req.Offset)) {
	case "earliest", "first":
		where = consumer.ConsumeFromFirstOffset
	}
	opts := []consumer.Option{
		consumer.WithNsResolver(c.rmq.resolver),
		consumer.WithGroupName(group),
		consumer.WithConsumerModel(consumerModel),
		consumer.WithConsumeFromWhere(where),
		consumer.WithAutoCommit(req.AutoAck),
		consumer.WithInstance(newID("termlink-sub")),
	}
	if c.rmq.hasCreds {
		opts = append(opts, consumer.WithCredentials(c.rmq.creds))
	}
	pc, err := rocketmq.NewPushConsumer(opts...)
	if err != nil {
		return nil, fmt.Errorf("创建 RocketMQ 消费者失败: %w", err)
	}
	// RocketMQ Go 客户端不支持逐条手动 Ack, 只能通过 WithAutoCommit 控制自动提交。
	sub := c.newSubscription(req, req.Target, mode, group, req.AutoAck, false)
	selector := consumer.MessageSelector{Type: consumer.TAG, Expression: "*"}
	if f := strings.TrimSpace(req.Filter); f != "" {
		selector.Expression = f
	}
	target := req.Target
	callback := func(_ context.Context, msgs ...*primitive.MessageExt) (consumer.ConsumeResult, error) {
		for _, m := range msgs {
			if m == nil {
				continue
			}
			body, enc, truncated := encodeMessageBody(m.Body)
			props := make(map[string]string)
			for k, v := range m.GetProperties() {
				props[k] = v
			}
			headers := map[string]string{
				"msgId": m.MsgId,
				"tag":   m.GetTags(),
				"keys":  m.GetKeys(),
			}
			if m.BornHost != "" {
				headers["bornHost"] = m.BornHost
			}
			ts := time.Now()
			if m.BornTimestamp > 0 {
				ts = time.UnixMilli(m.BornTimestamp)
			}
			partition := 0
			if m.Queue != nil {
				partition = m.Queue.QueueId
			}
			sub.push(model.MqMessage{
				ID:           nextMsgID("rocketmq"),
				Destination:  target,
				Body:         body,
				BodyEncoding: enc,
				Size:         len(m.Body),
				Truncated:    truncated,
				Headers:      headers,
				Properties:   props,
				Timestamp:    ts.Format(time.RFC3339Nano),
				Partition:    partition,
				Offset:       m.QueueOffset,
				Redelivered:  m.ReconsumeTimes > 0,
			})
		}
		return consumer.ConsumeSuccess, nil
	}
	if err := pc.Subscribe(target, selector, callback); err != nil {
		_ = pc.Shutdown()
		return nil, fmt.Errorf("RocketMQ 订阅主题失败: %w", err)
	}
	if err := pc.Start(); err != nil {
		_ = pc.Shutdown()
		return nil, fmt.Errorf("启动 RocketMQ 消费者失败: %w", err)
	}
	var stopOnce sync.Once
	var stopErr error
	sub.setStop(func() error {
		stopOnce.Do(func() {
			_ = pc.Unsubscribe(target)
			stopErr = pc.Shutdown()
		})
		return stopErr
	})
	return sub, nil
}
