package mqx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"termlink/backend/events"
	"termlink/backend/model"
)

// Conn 单个消息队列连接(按 protocol 持有对应客户端状态与订阅表)。
type Conn struct {
	id       string
	protocol string
	params   *connParams
	emit     events.Emitter

	mu     sync.RWMutex
	closed bool

	subsMu sync.Mutex
	subs   map[string]*subscription

	// 各协议状态(仅对应协议非空, 由协议文件定义)。
	mqtt  *mqttState
	amqp  *amqpState
	kafka *kafkaState
	rmq   *rmqState
	stomp *stompState
	zmq   *zmqState
}

// Manager 按 connectionID 管理消息队列连接。
type Manager struct {
	mu    sync.Mutex
	conns map[string]*Conn
	emit  events.Emitter
}

// NewManager 创建消息队列连接管理器(emit 为空时使用 events.NopEmitter)。
func NewManager(emit events.Emitter) *Manager {
	if emit == nil {
		emit = events.NopEmitter
	}
	return &Manager{conns: make(map[string]*Conn), emit: emit}
}

// Connect 建立并注册连接(已存在则替换旧连接)。
func (m *Manager) Connect(connectionID string, cfg ConnectConfig) error {
	if strings.TrimSpace(connectionID) == "" {
		return errors.New("连接 id 不能为空")
	}
	p, err := parseConnConfig(cfg)
	if err != nil {
		return err
	}
	conn, err := openConnection(connectionID, p, m.emit)
	if err != nil {
		slog.Warn("mqx: 连接失败", "protocol", p.protocol, "host", p.host, "port", p.port, "user", p.username, "err", err)
		return err
	}
	m.mu.Lock()
	old := m.conns[connectionID]
	m.conns[connectionID] = conn
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	slog.Info("mqx: 已连接", "connectionId", connectionID, "protocol", p.protocol, "host", p.host, "port", p.port)
	return nil
}

// Disconnect 关闭并移除连接。
func (m *Manager) Disconnect(connectionID string) error {
	m.mu.Lock()
	conn := m.conns[connectionID]
	delete(m.conns, connectionID)
	m.mu.Unlock()
	if conn == nil {
		return nil
	}
	conn.Close()
	slog.Info("mqx: 已断开", "connectionId", connectionID)
	return nil
}

// CloseAll 关闭全部连接(应用退出时调用)。
func (m *Manager) CloseAll() {
	m.mu.Lock()
	list := make([]*Conn, 0, len(m.conns))
	for _, c := range m.conns {
		list = append(list, c)
	}
	m.conns = make(map[string]*Conn)
	m.mu.Unlock()
	for _, c := range list {
		c.Close()
	}
}

// Conn 获取指定连接。
func (m *Manager) Conn(connectionID string) (*Conn, error) {
	m.mu.Lock()
	conn := m.conns[connectionID]
	m.mu.Unlock()
	if conn == nil {
		return nil, errors.New("消息队列连接不存在或已断开")
	}
	return conn, nil
}

func openConnection(id string, p *connParams, emit events.Emitter) (*Conn, error) {
	c := &Conn{
		id:       id,
		protocol: p.protocol,
		params:   p,
		emit:     emit,
		subs:     make(map[string]*subscription),
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout())
	defer cancel()

	var err error
	switch p.protocol {
	case "emqx":
		c.mqtt, err = openMQTT(ctx, p)
	case "rabbitmq":
		c.amqp, err = openAMQP(ctx, p)
	case "kafka":
		c.kafka, err = openKafka(ctx, p)
	case "rocketmq":
		c.rmq, err = openRocketMQ(ctx, p)
	case "activemq":
		c.stomp, err = openStomp(ctx, p)
	case "zeromq":
		c.zmq, err = openZMQ(p)
	default:
		return nil, fmt.Errorf("不支持的消息队列协议: %s", p.protocol)
	}
	if err != nil {
		// 协议初始化失败时清理已创建的部分状态(幂等)。
		c.closeProtocol()
		return nil, err
	}
	return c, nil
}

func (c *Conn) closeProtocol() {
	if c.mqtt != nil {
		c.mqtt.close()
	}
	if c.amqp != nil {
		c.amqp.close()
	}
	if c.kafka != nil {
		c.kafka.close()
	}
	if c.rmq != nil {
		c.rmq.close()
	}
	if c.stomp != nil {
		c.stomp.close()
	}
}

// Close 关闭连接与全部订阅(幂等)。
func (c *Conn) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()

	c.subsMu.Lock()
	list := make([]*subscription, 0, len(c.subs))
	for _, s := range c.subs {
		list = append(list, s)
	}
	c.subs = make(map[string]*subscription)
	c.subsMu.Unlock()
	for _, s := range list {
		if err := s.stop(); err != nil {
			slog.Warn("mqx: 停止订阅失败", "connectionId", c.id, "subscriptionId", s.id, "err", err)
		}
	}
	c.closeProtocol()
}

func (c *Conn) isClosed() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.closed
}

func (c *Conn) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), c.params.timeout())
}

func (c *Conn) requireProtocol(proto string, name string) error {
	if c.protocol != proto {
		return fmt.Errorf("当前连接不是 %s 连接", name)
	}
	return nil
}

/* ---------------- 订阅管理 ---------------- */

const (
	defaultMaxBuffer = 200
	maxMaxBuffer     = 2000
)

type subscription struct {
	id        string
	connID    string
	protocol  string
	target    string
	mode      string
	group     string
	startedAt string
	maxBuffer int
	autoAck   bool
	canAck    bool
	emit      events.Emitter

	mu          sync.Mutex
	active      bool
	received    int64
	lastErr     string
	messages    []model.MqMessage
	pendingAcks map[string]func(bool) error
	stopFn      func() error
}

func (c *Conn) newSubscription(req model.MqSubscribeRequest, target, mode, group string, autoAck, canAck bool) *subscription {
	buf := req.MaxBuffer
	if buf <= 0 {
		buf = defaultMaxBuffer
	}
	if buf > maxMaxBuffer {
		buf = maxMaxBuffer
	}
	return &subscription{
		id:          newID("mqsub"),
		connID:      c.id,
		protocol:    c.protocol,
		target:      target,
		mode:        mode,
		group:       group,
		startedAt:   time.Now().Format(time.RFC3339),
		maxBuffer:   buf,
		autoAck:     autoAck,
		canAck:      canAck,
		emit:        c.emit,
		active:      true,
		pendingAcks: make(map[string]func(bool) error),
	}
}

func (s *subscription) setStop(fn func() error) {
	s.mu.Lock()
	s.stopFn = fn
	s.mu.Unlock()
}

func (s *subscription) push(msg model.MqMessage) {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}
	if msg.ID == "" {
		msg.ID = newID("mqmsg")
	}
	if msg.Timestamp == "" {
		msg.Timestamp = time.Now().Format(time.RFC3339Nano)
	}
	msg.ConnectionID = s.connID
	msg.SubscriptionID = s.id
	msg.Protocol = s.protocol
	if msg.Destination == "" {
		msg.Destination = s.target
	}
	s.messages = append(s.messages, msg)
	if len(s.messages) > s.maxBuffer {
		s.messages = append([]model.MqMessage(nil), s.messages[len(s.messages)-s.maxBuffer:]...)
	}
	s.received++
	s.mu.Unlock()
	if s.emit != nil {
		s.emit.Emit(events.MqMessage, msg)
	}
}

func (s *subscription) setLastErr(text string) {
	if text == "" {
		return
	}
	s.mu.Lock()
	s.lastErr = text
	s.mu.Unlock()
}

func (s *subscription) addPendingAck(msgID string, fn func(bool) error) {
	s.mu.Lock()
	s.pendingAcks[msgID] = fn
	s.mu.Unlock()
}

func (s *subscription) takeAck(msgID string) (func(bool) error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn, ok := s.pendingAcks[msgID]
	if ok {
		delete(s.pendingAcks, msgID)
	}
	return fn, ok
}

func (s *subscription) stop() error {
	s.mu.Lock()
	if !s.active && s.stopFn == nil {
		s.mu.Unlock()
		return nil
	}
	s.active = false
	fn := s.stopFn
	s.stopFn = nil
	s.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return nil
}

func (s *subscription) isActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *subscription) info() model.MqSubscriptionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.MqSubscriptionInfo{
		SubscriptionID: s.id,
		Target:         s.target,
		Mode:           s.mode,
		Group:          s.group,
		Active:         s.active,
		Received:       s.received,
		Buffered:       len(s.messages),
		MaxBuffer:      s.maxBuffer,
		AutoAck:        s.autoAck,
		CanAck:         s.canAck,
		LastError:      s.lastErr,
		StartedAt:      s.startedAt,
	}
}

func (s *subscription) snapshotMessages() []model.MqMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.MqMessage, len(s.messages))
	copy(out, s.messages)
	return out
}

func (s *subscription) clearMessages() {
	s.mu.Lock()
	s.messages = nil
	s.mu.Unlock()
}

func (c *Conn) registerSub(sub *subscription) {
	c.subsMu.Lock()
	c.subs[sub.id] = sub
	c.subsMu.Unlock()
}

func (c *Conn) subByID(subscriptionID string) (*subscription, error) {
	c.subsMu.Lock()
	sub := c.subs[subscriptionID]
	c.subsMu.Unlock()
	if sub == nil {
		return nil, errors.New("订阅不存在或已停止")
	}
	return sub, nil
}

var msgCounter atomic.Int64

// nextMsgID 生成可读的消息序号(测试断言稳定)。
func nextMsgID(prefix string) string {
	return fmt.Sprintf("%s-%d-%s", prefix, msgCounter.Add(1), newID("m"))
}

/* ---------------- 统一操作分发 ---------------- */

// ListDestinations 列出目标(队列/主题/交换机/端点)。
func (c *Conn) ListDestinations(ctx context.Context) ([]model.MqDestination, error) {
	switch c.protocol {
	case "emqx":
		return c.mqttListDestinations(ctx)
	case "rabbitmq":
		return c.amqpListDestinations(ctx)
	case "kafka":
		return c.kafkaListDestinations(ctx)
	case "rocketmq":
		return c.rmqListDestinations(ctx)
	case "activemq":
		return c.stompListDestinations(ctx)
	case "zeromq":
		return c.zmqListDestinations(), nil
	}
	return nil, errors.New("当前连接不支持目标列表")
}

// CreateDestination 创建目标。
func (c *Conn) CreateDestination(ctx context.Context, req model.MqDestinationRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return errors.New("目标名称不能为空")
	}
	req.Name = name
	switch c.protocol {
	case "emqx":
		return errors.New("EMQX(MQTT) 无原生 Topic 创建语义，直接发布/订阅对应主题即可")
	case "rabbitmq":
		return c.amqpCreateDestination(ctx, req)
	case "kafka":
		return c.kafkaCreateDestination(ctx, req)
	case "rocketmq":
		return c.rmqCreateDestination(ctx, req)
	case "activemq":
		return errors.New("ActiveMQ(STOMP) 队列/主题在首次发送或订阅时自动创建，不支持单独创建")
	case "zeromq":
		return errors.New("ZeroMQ 无 Broker 队列概念，请在端点管理中添加端点")
	}
	return errors.New("当前连接不支持创建目标")
}

// UpdateDestination 修改目标。
func (c *Conn) UpdateDestination(ctx context.Context, req model.MqDestinationRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return errors.New("目标名称不能为空")
	}
	req.Name = name
	switch c.protocol {
	case "emqx":
		return errors.New("EMQX(MQTT) 不支持修改 Topic")
	case "rabbitmq":
		return c.amqpUpdateDestination(ctx, req)
	case "kafka":
		return c.kafkaUpdateDestination(ctx, req)
	case "rocketmq":
		return errors.New("RocketMQ 客户端管理能力不支持修改主题配置(可在 RocketMQ Dashboard 调整)")
	case "activemq":
		return errors.New("ActiveMQ(STOMP) 不支持修改队列/主题属性(需通过 Web Console 或配置文件)")
	case "zeromq":
		return errors.New("ZeroMQ 端点请通过端点管理保存修改")
	}
	return errors.New("当前连接不支持修改目标")
}

// DeleteDestination 删除目标。
func (c *Conn) DeleteDestination(ctx context.Context, req model.MqDestinationRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return errors.New("目标名称不能为空")
	}
	req.Name = name
	switch c.protocol {
	case "emqx":
		return errors.New("EMQX(MQTT) 不支持删除 Topic")
	case "rabbitmq":
		return c.amqpDeleteDestination(ctx, req)
	case "kafka":
		return c.kafkaDeleteDestination(ctx, req)
	case "rocketmq":
		return c.rmqDeleteDestination(ctx, req)
	case "activemq":
		return errors.New("ActiveMQ(STOMP) 不支持删除队列/主题(需通过 Web Console 或 Jolokia 管理)")
	case "zeromq":
		return errors.New("ZeroMQ 端点请通过端点管理删除")
	}
	return errors.New("当前连接不支持删除目标")
}

// PurgeDestination 清空目标消息(仅 RabbitMQ 支持)。
func (c *Conn) PurgeDestination(ctx context.Context, req model.MqDestinationRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return errors.New("目标名称不能为空")
	}
	req.Name = name
	switch c.protocol {
	case "rabbitmq":
		return c.amqpPurgeDestination(ctx, req)
	case "kafka":
		return errors.New("Kafka 不支持清空主题消息(可调整 retention 配置或删除主题)")
	case "rocketmq":
		return errors.New("RocketMQ 客户端不支持清空主题消息")
	case "emqx", "activemq":
		return errors.New("当前协议不支持清空目标")
	case "zeromq":
		return errors.New("ZeroMQ 无 Broker 队列可清空")
	}
	return errors.New("当前连接不支持清空目标")
}

// Publish 发布消息(ZeroMQ 请使用 ZmqSend)。
func (c *Conn) Publish(ctx context.Context, req model.MqPublishRequest) (*model.MqPublishResult, error) {
	if c.isClosed() {
		return nil, errors.New("消息队列连接已关闭")
	}
	req.Target = strings.TrimSpace(req.Target)
	switch c.protocol {
	case "emqx":
		return c.mqttPublish(ctx, req)
	case "rabbitmq":
		return c.amqpPublish(ctx, req)
	case "kafka":
		return c.kafkaPublish(ctx, req)
	case "rocketmq":
		return c.rmqPublish(ctx, req)
	case "activemq":
		return c.stompPublish(ctx, req)
	case "zeromq":
		return nil, errors.New("ZeroMQ 请使用端点发送面板发送消息")
	}
	return nil, errors.New("当前连接不支持发布消息")
}

// StartSubscribe 启动订阅/消费。
func (c *Conn) StartSubscribe(req model.MqSubscribeRequest) (*model.MqSubscribeHandle, error) {
	if c.isClosed() {
		return nil, errors.New("消息队列连接已关闭")
	}
	req.Target = strings.TrimSpace(req.Target)
	if req.Target == "" {
		return nil, errors.New("请选择或输入订阅目标")
	}
	var (
		sub *subscription
		err error
	)
	switch c.protocol {
	case "emqx":
		sub, err = c.mqttStartSubscribe(req)
	case "rabbitmq":
		sub, err = c.amqpStartSubscribe(req)
	case "kafka":
		sub, err = c.kafkaStartSubscribe(req)
	case "rocketmq":
		sub, err = c.rmqStartSubscribe(req)
	case "activemq":
		sub, err = c.stompStartSubscribe(req)
	case "zeromq":
		sub, err = c.zmqStartSubscribe(req)
	default:
		return nil, errors.New("当前连接不支持订阅")
	}
	if err != nil {
		return nil, err
	}
	c.registerSub(sub)
	slog.Info("mqx: 订阅已启动", "connectionId", c.id, "protocol", c.protocol, "subscriptionId", sub.id, "target", sub.target, "mode", sub.mode)
	return &model.MqSubscribeHandle{
		SubscriptionID: sub.id,
		ConnectionID:   c.id,
		Protocol:       c.protocol,
		Target:         sub.target,
		Mode:           sub.mode,
		Group:          sub.group,
		StartedAt:      sub.startedAt,
	}, nil
}

// StopSubscription 停止订阅并释放底层资源。
func (c *Conn) StopSubscription(subscriptionID string) error {
	c.subsMu.Lock()
	sub := c.subs[subscriptionID]
	delete(c.subs, subscriptionID)
	c.subsMu.Unlock()
	if sub == nil {
		return errors.New("订阅不存在或已停止")
	}
	err := sub.stop()
	slog.Info("mqx: 订阅已停止", "connectionId", c.id, "subscriptionId", subscriptionID, "err", err)
	return err
}

// Subscriptions 列出当前活跃订阅摘要。
func (c *Conn) Subscriptions() []model.MqSubscriptionInfo {
	c.subsMu.Lock()
	list := make([]*subscription, 0, len(c.subs))
	for _, s := range c.subs {
		list = append(list, s)
	}
	c.subsMu.Unlock()
	out := make([]model.MqSubscriptionInfo, 0, len(list))
	for _, s := range list {
		out = append(out, s.info())
	}
	return out
}

// Messages 读取订阅内存缓冲中的消息副本(按到达顺序)。
func (c *Conn) Messages(subscriptionID string) ([]model.MqMessage, error) {
	sub, err := c.subByID(subscriptionID)
	if err != nil {
		return nil, err
	}
	return sub.snapshotMessages(), nil
}

// ClearMessages 清空订阅内存缓冲(不影响服务端)。
func (c *Conn) ClearMessages(subscriptionID string) error {
	sub, err := c.subByID(subscriptionID)
	if err != nil {
		return err
	}
	sub.clearMessages()
	return nil
}

// Ack 确认/拒绝消息(仅支持手动确认的协议: RabbitMQ/ActiveMQ STOMP)。
func (c *Conn) Ack(subscriptionID, messageID string, ack bool) error {
	sub, err := c.subByID(subscriptionID)
	if err != nil {
		return err
	}
	if !sub.canAck {
		return errors.New("当前订阅为自动确认模式，不支持手动 ack/nack")
	}
	fn, ok := sub.takeAck(messageID)
	if !ok {
		return errors.New("消息不存在或已确认")
	}
	return fn(ack)
}

// EmqxOverview 读取 EMQX Management API 概览(需配置 apiKey/apiSecret)。
func (c *Conn) EmqxOverview(ctx context.Context) (*model.MqEmqxOverview, error) {
	if err := c.requireProtocol("emqx", "EMQX"); err != nil {
		return nil, err
	}
	return c.mqttOverview(ctx), nil
}

// ZmqEndpoints 列出 ZeroMQ 本地端点配置。
func (c *Conn) ZmqEndpoints() ([]model.MqZmqEndpoint, error) {
	if err := c.requireProtocol("zeromq", "ZeroMQ"); err != nil {
		return nil, err
	}
	return c.zmq.listEndpoints(), nil
}

// ZmqSaveEndpoint 新增/修改 ZeroMQ 本地端点配置。
func (c *Conn) ZmqSaveEndpoint(ep model.MqZmqEndpoint) error {
	if err := c.requireProtocol("zeromq", "ZeroMQ"); err != nil {
		return err
	}
	return c.zmq.saveEndpoint(ep)
}

// ZmqDeleteEndpoint 删除 ZeroMQ 本地端点配置。
func (c *Conn) ZmqDeleteEndpoint(name string) error {
	if err := c.requireProtocol("zeromq", "ZeroMQ"); err != nil {
		return err
	}
	return c.zmq.deleteEndpoint(name)
}

// ZmqSend 执行 ZeroMQ 单次发送/请求应答操作。
func (c *Conn) ZmqSend(ctx context.Context, req model.MqZmqSendRequest) (*model.MqZmqSendResult, error) {
	if err := c.requireProtocol("zeromq", "ZeroMQ"); err != nil {
		return nil, err
	}
	if c.isClosed() {
		return nil, errors.New("消息队列连接已关闭")
	}
	return c.zmqSend(ctx, req)
}

/* ---------------- 连接测试 ---------------- */

// Test 测试消息队列连接(步骤化报告, 不注册连接)。
func (m *Manager) Test(cfg ConnectConfig) *model.MqTestResult {
	started := time.Now()
	res := &model.MqTestResult{}
	res.OK = true
	add := func(name string, ok bool, detail string, dur time.Duration, required bool) {
		res.Steps = append(res.Steps, model.TestConnStep{Name: name, OK: ok, Detail: detail, DurationMs: dur.Milliseconds()})
		if required && !ok {
			res.OK = false
		}
	}
	t0 := time.Now()
	p, err := parseConnConfig(cfg)
	if err != nil {
		add("参数校验", false, err.Error(), time.Since(t0), true)
		res.Message = err.Error()
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	add("参数校验", true, fmt.Sprintf("%s %s:%d", p.protocol, p.host, p.port), time.Since(t0), true)

	t1 := time.Now()
	conn, err := openConnection("test", p, m.emit)
	if err != nil {
		add("建立连接", false, err.Error(), time.Since(t1), true)
		res.Message = err.Error()
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	defer conn.Close()
	add("建立连接", true, "连接成功", time.Since(t1), true)

	ctx, cancel := context.WithTimeout(context.Background(), p.timeout())
	defer cancel()
	switch p.protocol {
	case "emqx":
		if conn.mqtt.mgmt != nil {
			t2 := time.Now()
			ov := conn.mqttOverview(ctx)
			if ov.Available {
				res.ServerVersion = ov.Version
				add("Management API 检查(可选)", true, fmt.Sprintf("节点 %s, 版本 %s, 连接 %d, 订阅 %d", ov.NodeStatus, ov.Version, ov.Connections, ov.Subscriptions), time.Since(t2), false)
			} else {
				add("Management API 检查(可选)", false, ov.Error, time.Since(t2), false)
			}
		} else {
			add("管理能力说明", true, "未配置 Management API(apiKey/apiSecret): 仅支持发布/订阅收发消息, 管理概览不可用", 0, false)
		}
	case "rabbitmq":
		if conn.amqp.mgmt != nil {
			t2 := time.Now()
			if err := conn.amqp.mgmt.check(ctx); err != nil {
				add("Management API 检查(可选)", false, err.Error(), time.Since(t2), false)
			} else {
				add("Management API 检查(可选)", true, "Management API 可用", time.Since(t2), false)
			}
		}
	case "kafka":
		t2 := time.Now()
		brokers, berr := conn.kafka.admin.ListBrokers(ctx)
		if berr != nil {
			add("读取集群元数据", false, berr.Error(), time.Since(t2), false)
		} else {
			add("读取集群元数据", true, fmt.Sprintf("broker 数量: %d", len(brokers)), time.Since(t2), false)
		}
	case "rocketmq":
		t2 := time.Now()
		list, lerr := conn.rmq.admin.FetchAllTopicList(ctx)
		if lerr != nil {
			add("读取主题列表", false, lerr.Error(), time.Since(t2), false)
		} else {
			add("读取主题列表", true, fmt.Sprintf("主题数量: %d, Broker: %s", len(list.TopicList), list.BrokerAddr), time.Since(t2), false)
		}
	case "activemq":
		res.ServerVersion = conn.stomp.conn.Server()
		add("读取服务端信息", true, "STOMP 服务端: "+conn.stomp.conn.Server(), 0, false)
	case "zeromq":
		add("校验端点配置", true, fmt.Sprintf("本地端点: tcp://%s (模式 %s)", p.addr(), normalizeZmqMode(p.get("zmqMode"))), 0, false)
	}
	res.DurationMs = time.Since(started).Milliseconds()
	if res.OK {
		res.Message = "连接成功"
	}
	return res
}
