package mqx

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"termlink/backend/model"
)

// kafkaState Kafka 连接状态(主客户端用于生产/管理, 订阅时另建独立客户端避免互相影响)。
type kafkaState struct {
	cl       *kgo.Client
	admin    *kadm.Client
	params   *connParams
	baseOpts []kgo.Opt
}

// kafkaPartitioner 若记录显式指定了合法 Partition(>=0) 则使用该分区, 否则回退到默认粘性键分区器。
type kafkaPartitioner struct {
	fallback kgo.Partitioner
}

func (p kafkaPartitioner) ForTopic(topic string) kgo.TopicPartitioner {
	return kafkaTopicPartitioner{fallback: p.fallback.ForTopic(topic)}
}

type kafkaTopicPartitioner struct {
	fallback kgo.TopicPartitioner
}

func (p kafkaTopicPartitioner) RequiresConsistency(r *kgo.Record) bool {
	return p.fallback.RequiresConsistency(r)
}

func (p kafkaTopicPartitioner) Partition(r *kgo.Record, n int) int {
	if r.Partition >= 0 && int(r.Partition) < n {
		return int(r.Partition)
	}
	return p.fallback.Partition(r, n)
}

// kafkaBaseOpts 构建 Kafka 客户端公共连接选项(种子、TLS、SASL、ClientID)。
func kafkaBaseOpts(p *connParams) []kgo.Opt {
	seeds := make([]string, 0, 2)
	for _, s := range strings.Split(p.get("brokers"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			seeds = append(seeds, s)
		}
	}
	if len(seeds) == 0 {
		seeds = []string{p.addr()}
	}
	clientID := p.get("clientId")
	if clientID == "" {
		clientID = newID("termlink-kafka")
	}
	opts := []kgo.Opt{
		kgo.SeedBrokers(seeds...),
		kgo.ClientID(clientID),
		kgo.DialTimeout(p.timeout()),
	}
	if p.boolVal("tls", false) {
		tlsCfg := p.tlsConfig()
		opts = append(opts, kgo.Dialer(func(ctx context.Context, network, host string) (net.Conn, error) {
			d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: p.timeout()}, Config: tlsCfg}
			return d.DialContext(ctx, network, host)
		}))
	} else {
		opts = append(opts, kgo.Dialer((&net.Dialer{Timeout: p.timeout()}).DialContext))
	}
	switch strings.ToLower(strings.TrimSpace(p.get("saslMechanism"))) {
	case "plain":
		opts = append(opts, kgo.SASL(plain.Auth{User: p.username, Pass: p.password}.AsMechanism()))
	case "scram-sha-256":
		opts = append(opts, kgo.SASL(scram.Auth{User: p.username, Pass: p.password}.AsSha256Mechanism()))
	case "scram-sha-512":
		opts = append(opts, kgo.SASL(scram.Auth{User: p.username, Pass: p.password}.AsSha512Mechanism()))
	}
	return opts
}

func openKafka(ctx context.Context, p *connParams) (*kafkaState, error) {
	base := kafkaBaseOpts(p)
	opts := make([]kgo.Opt, 0, len(base)+1)
	opts = append(opts, base...)
	opts = append(opts, kgo.RecordPartitioner(kafkaPartitioner{fallback: kgo.StickyKeyPartitioner(nil)}))
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("创建 Kafka 客户端失败: %w", err)
	}
	pctx, cancel := context.WithTimeout(ctx, p.timeout())
	defer cancel()
	if err := cl.Ping(pctx); err != nil {
		cl.Close()
		return nil, fmt.Errorf("Kafka 连接失败: %w", err)
	}
	return &kafkaState{cl: cl, admin: kadm.NewClient(cl), params: p, baseOpts: base}, nil
}

func (s *kafkaState) close() {
	if s == nil || s.cl == nil {
		return
	}
	s.cl.Close()
}

func (c *Conn) kafkaListDestinations(ctx context.Context) ([]model.MqDestination, error) {
	details, err := c.kafka.admin.ListTopics(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取 Kafka 主题列表失败: %w", err)
	}
	names := make([]string, 0, len(details))
	for name := range details {
		names = append(names, name)
	}
	sort.Strings(names)
	ops := model.MqDestinationOps{Create: true, Update: true, Delete: true, Publish: true, Subscribe: true}
	out := make([]model.MqDestination, 0, len(names))
	for _, name := range names {
		d := details[name]
		if d.Err != nil {
			out = append(out, model.MqDestination{Name: name, Type: "topic", SupportedOps: ops, Note: "读取元数据失败: " + d.Err.Error()})
			continue
		}
		parts := len(d.Partitions)
		replicas := d.Partitions.NumReplicas()
		note := ""
		if d.IsInternal {
			note = "Kafka 内部主题"
		}
		attrs, _ := jsonMarshalCompact(map[string]any{"partitions": parts, "replicas": replicas})
		out = append(out, model.MqDestination{
			Name:         name,
			Type:         "topic",
			Attrs:        attrs,
			SupportedOps: ops,
			Note:         note,
		})
	}
	return out, nil
}

var kafkaTopicNameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

func validateKafkaTopicName(name string) error {
	if len(name) > 249 {
		return errors.New("Kafka 主题名长度不能超过 249")
	}
	if name == "." || name == ".." {
		return errors.New("Kafka 主题名不能为 . 或 ..")
	}
	if !kafkaTopicNameRe.MatchString(name) {
		return errors.New("Kafka 主题名只能包含字母、数字、点、下划线和短横线")
	}
	return nil
}

func (c *Conn) kafkaCreateDestination(ctx context.Context, req model.MqDestinationRequest) error {
	if err := validateKafkaTopicName(req.Name); err != nil {
		return err
	}
	partitions := req.Partitions
	if partitions <= 0 {
		partitions = 1
	}
	replication := req.ReplicationFactor
	if replication <= 0 {
		replication = 1
	}
	configs := make(map[string]*string, len(req.Configs))
	for k, v := range req.Configs {
		value := v
		configs[k] = &value
	}
	resp, err := c.kafka.admin.CreateTopics(ctx, int32(partitions), int16(replication), configs, req.Name)
	if err != nil {
		return fmt.Errorf("创建 Kafka 主题失败: %w", err)
	}
	if err := resp.Error(); err != nil {
		return fmt.Errorf("创建 Kafka 主题失败: %w", err)
	}
	return nil
}

func (c *Conn) kafkaUpdateDestination(ctx context.Context, req model.MqDestinationRequest) error {
	if req.Partitions <= 0 && len(req.Configs) == 0 {
		return errors.New("请指定要修改的内容（分区数 partitions 或主题配置 configs）")
	}
	if req.Partitions > 0 {
		resp, err := c.kafka.admin.UpdatePartitions(ctx, req.Partitions, req.Name)
		if err != nil {
			return fmt.Errorf("修改 Kafka 分区数失败: %w", err)
		}
		if err := resp.Error(); err != nil {
			return fmt.Errorf("修改 Kafka 分区数失败（仅支持增加分区）: %w", err)
		}
	}
	if len(req.Configs) > 0 {
		keys := make([]string, 0, len(req.Configs))
		for k := range req.Configs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		configs := make([]kadm.AlterConfig, 0, len(keys))
		for _, k := range keys {
			value := req.Configs[k]
			configs = append(configs, kadm.AlterConfig{Op: kadm.SetConfig, Name: k, Value: &value})
		}
		resp, err := c.kafka.admin.AlterTopicConfigs(ctx, configs, req.Name)
		if err != nil {
			return fmt.Errorf("修改 Kafka 主题配置失败: %w", err)
		}
		for _, item := range resp {
			if item.Err != nil {
				return fmt.Errorf("修改 Kafka 主题配置失败: %w", item.Err)
			}
		}
	}
	return nil
}

func (c *Conn) kafkaDeleteDestination(ctx context.Context, req model.MqDestinationRequest) error {
	resp, err := c.kafka.admin.DeleteTopic(ctx, req.Name)
	if err != nil {
		return fmt.Errorf("删除 Kafka 主题失败: %w", err)
	}
	if resp.Err != nil {
		return fmt.Errorf("删除 Kafka 主题失败: %w", resp.Err)
	}
	return nil
}

func (c *Conn) kafkaPublish(ctx context.Context, req model.MqPublishRequest) (*model.MqPublishResult, error) {
	if req.Target == "" {
		return nil, errors.New("Kafka 主题不能为空")
	}
	payload, err := decodePublishBody(req)
	if err != nil {
		return nil, err
	}
	rec := &kgo.Record{
		Topic:     req.Target,
		Value:     payload,
		Partition: int32(req.Partition),
		Timestamp: time.Now(),
	}
	if req.Key != "" {
		rec.Key = []byte(req.Key)
	}
	if len(req.Headers) > 0 {
		keys := sortedStringKeys(req.Headers)
		rec.Headers = make([]kgo.RecordHeader, 0, len(keys))
		for _, k := range keys {
			rec.Headers = append(rec.Headers, kgo.RecordHeader{Key: k, Value: []byte(req.Headers[k])})
		}
	}
	started := time.Now()
	pctx, cancel := deriveTimeout(ctx, c.params.timeout(), req.TimeoutMs)
	defer cancel()
	results := c.kafka.cl.ProduceSync(pctx, rec)
	if err := results.FirstErr(); err != nil {
		return nil, fmt.Errorf("Kafka 发布失败: %w", err)
	}
	res := results[0].Record
	return &model.MqPublishResult{
		OK:        true,
		Target:    res.Topic,
		ID:        fmt.Sprintf("%s-%d@%d", res.Topic, res.Partition, res.Offset),
		Partition: int(res.Partition),
		Offset:    res.Offset,
		ElapsedMs: time.Since(started).Milliseconds(),
		Detail:    fmt.Sprintf("已写入主题 %s 分区 %d 偏移 %d, %d 字节", res.Topic, res.Partition, res.Offset, len(payload)),
	}, nil
}

func (c *Conn) kafkaStartSubscribe(req model.MqSubscribeRequest) (*subscription, error) {
	rawMode := strings.ToLower(strings.TrimSpace(req.Mode))
	mode := "group"
	switch rawMode {
	case "", "group", "consumer-group", "clustering":
		mode = "group"
	case "partition", "assign", "manual":
		mode = "partition"
	default:
		return nil, fmt.Errorf("未知的 Kafka 订阅模式: %s（可选 group/partition）", req.Mode)
	}
	group := strings.TrimSpace(req.Group)
	if mode == "group" && group == "" {
		group = newID("termlink-grp")
	}
	if mode == "partition" {
		group = ""
		if req.Partition < 0 {
			return nil, errors.New("按分区消费时请指定分区号（>=0）")
		}
	}
	offset := kgo.NewOffset().AtEnd()
	switch strings.ToLower(strings.TrimSpace(req.Offset)) {
	case "earliest", "start", "beginning":
		offset = kgo.NewOffset().AtStart()
	}
	sub := c.newSubscription(req, req.Target, mode, group, req.AutoAck, false)
	opts := make([]kgo.Opt, 0, len(c.kafka.baseOpts)+4)
	opts = append(opts, c.kafka.baseOpts...)
	if mode == "group" {
		opts = append(opts,
			kgo.ConsumerGroup(group),
			kgo.ConsumeTopics(req.Target),
			kgo.ConsumeResetOffset(offset),
			kgo.DisableAutoCommit(),
		)
	} else {
		opts = append(opts, kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{
			req.Target: {int32(req.Partition): offset},
		}))
	}
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("创建 Kafka 消费客户端失败: %w", err)
	}
	pctx, pcancel := context.WithTimeout(context.Background(), c.params.timeout())
	perr := cl.Ping(pctx)
	pcancel()
	if perr != nil {
		cl.Close()
		return nil, fmt.Errorf("Kafka 订阅连接失败: %w", perr)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			fetches := cl.PollFetches(ctx)
			if ctx.Err() != nil || fetches.IsClientClosed() {
				return
			}
			fetches.EachError(func(t string, p int32, ferr error) {
				if ferr != nil && !errors.Is(ferr, context.Canceled) {
					sub.setLastErr(fmt.Sprintf("%s[%d]: %v", t, p, ferr))
				}
			})
			fetches.EachRecord(func(r *kgo.Record) {
				body, enc, truncated := encodeMessageBody(r.Value)
				headers := make(map[string]string, len(r.Headers))
				for _, h := range r.Headers {
					headers[h.Key] = string(h.Value)
				}
				props := map[string]string{"topic": r.Topic}
				if len(r.Key) > 0 {
					props["key"] = string(r.Key)
				}
				ts := r.Timestamp
				if ts.IsZero() {
					ts = time.Now()
				}
				sub.push(model.MqMessage{
					ID:           nextMsgID("kafka"),
					Destination:  r.Topic,
					Body:         body,
					BodyEncoding: enc,
					Size:         len(r.Value),
					Truncated:    truncated,
					Headers:      headers,
					Properties:   props,
					Timestamp:    ts.Format(time.RFC3339Nano),
					Partition:    int(r.Partition),
					Offset:       r.Offset,
				})
			})
		}
	}()
	sub.setStop(func() error {
		cancel()
		cl.Close()
		return nil
	})
	return sub, nil
}
