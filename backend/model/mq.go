package model

// MqConnectRequest 消息队列连接测试草稿请求(SessionID 非空时由后端按会话解析)。
type MqConnectRequest struct {
	SessionID    string            `json:"sessionId,omitempty"`
	Protocol     string            `json:"protocol"`
	Host         string            `json:"host"`
	Port         uint16            `json:"port"`
	Username     string            `json:"username"`
	Password     string            `json:"password,omitempty"`
	Extra        map[string]string `json:"extra,omitempty"`
	ExtraSecrets map[string]string `json:"extraSecrets,omitempty"`
	TimeoutSecs  int               `json:"timeoutSecs,omitempty"`
}

// MqTestResult 消息队列连接测试结果。
type MqTestResult struct {
	OK            bool           `json:"ok"`
	Steps         []TestConnStep `json:"steps,omitempty"`
	ServerVersion string         `json:"serverVersion,omitempty"`
	DurationMs    int64          `json:"durationMs"`
	Message       string         `json:"message,omitempty"`
}

// MqDestinationOps 目标支持的操作集合(按协议真实能力声明, UI 据此禁用/提示)。
type MqDestinationOps struct {
	Create    bool `json:"create,omitempty"`
	Update    bool `json:"update,omitempty"`
	Delete    bool `json:"delete,omitempty"`
	Purge     bool `json:"purge,omitempty"`
	Publish   bool `json:"publish,omitempty"`
	Subscribe bool `json:"subscribe,omitempty"`
}

// MqDestination 统一目标(queue/topic/exchange/endpoint)。
type MqDestination struct {
	Name          string           `json:"name"`
	Type          string           `json:"type"`
	Attrs         string           `json:"attrs,omitempty"`
	Durable       bool             `json:"durable,omitempty"`
	MessageCount  int64            `json:"messageCount,omitempty"`
	ConsumerCount int              `json:"consumerCount,omitempty"`
	SupportedOps  MqDestinationOps `json:"supportedOps"`
	Note          string           `json:"note,omitempty"`
}

// MqDestinationRequest 目标创建/修改/删除/清空请求。
type MqDestinationRequest struct {
	Name              string            `json:"name"`
	Type              string            `json:"type,omitempty"`
	Vhost             string            `json:"vhost,omitempty"`
	Durable           bool              `json:"durable"`
	AutoDelete        bool              `json:"autoDelete"`
	Arguments         string            `json:"arguments,omitempty"`
	ExchangeType      string            `json:"exchangeType,omitempty"`
	Partitions        int               `json:"partitions,omitempty"`
	ReplicationFactor int               `json:"replicationFactor,omitempty"`
	Configs           map[string]string `json:"configs,omitempty"`
	Order             bool              `json:"order,omitempty"`
}

// MqPublishRequest 发布消息请求(各协议按字段语义取用)。
type MqPublishRequest struct {
	Target      string            `json:"target"`
	Body        string            `json:"body"`
	Encoding    string            `json:"encoding,omitempty"`
	ContentType string            `json:"contentType,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Properties  map[string]string `json:"properties,omitempty"`
	Key         string            `json:"key,omitempty"`
	Partition   int               `json:"partition"`
	QoS         int               `json:"qos,omitempty"`
	Retain      bool              `json:"retain,omitempty"`
	Tags        string            `json:"tags,omitempty"`
	Keys        []string          `json:"keys,omitempty"`
	DelayLevel  int               `json:"delayLevel,omitempty"`
	Exchange    string            `json:"exchange,omitempty"`
	RoutingKey  string            `json:"routingKey,omitempty"`
	TimeoutMs   int               `json:"timeoutMs,omitempty"`
}

// MqPublishResult 发布结果。
type MqPublishResult struct {
	OK        bool   `json:"ok"`
	Target    string `json:"target,omitempty"`
	ID        string `json:"id,omitempty"`
	Partition int    `json:"partition"`
	Offset    int64  `json:"offset,omitempty"`
	ElapsedMs int64  `json:"elapsedMs"`
	Detail    string `json:"detail,omitempty"`
}

// MqSubscribeRequest 订阅/消费请求。
type MqSubscribeRequest struct {
	Target    string `json:"target"`
	Mode      string `json:"mode,omitempty"`
	Group     string `json:"group,omitempty"`
	Offset    string `json:"offset,omitempty"`
	AutoAck   bool   `json:"autoAck"`
	QoS       int    `json:"qos,omitempty"`
	Filter    string `json:"filter,omitempty"`
	Partition int    `json:"partition"`
	MaxBuffer int    `json:"maxBuffer,omitempty"`
}

// MqSubscribeHandle 订阅启动结果。
type MqSubscribeHandle struct {
	SubscriptionID string `json:"subscriptionId"`
	ConnectionID   string `json:"connectionId"`
	Protocol       string `json:"protocol"`
	Target         string `json:"target"`
	Mode           string `json:"mode,omitempty"`
	Group          string `json:"group,omitempty"`
	StartedAt      string `json:"startedAt"`
}

// MqSubscriptionInfo 订阅状态摘要(不含消息内容)。
type MqSubscriptionInfo struct {
	SubscriptionID string `json:"subscriptionId"`
	Target         string `json:"target"`
	Mode           string `json:"mode,omitempty"`
	Group          string `json:"group,omitempty"`
	Active         bool   `json:"active"`
	Received       int64  `json:"received"`
	Buffered       int    `json:"buffered"`
	MaxBuffer      int    `json:"maxBuffer,omitempty"`
	AutoAck        bool   `json:"autoAck,omitempty"`
	CanAck         bool   `json:"canAck,omitempty"`
	LastError      string `json:"lastError,omitempty"`
	StartedAt      string `json:"startedAt"`
}

// MqMessage 统一消息模型(订阅消息同时通过 mq-message 事件推送)。
type MqMessage struct {
	ID             string            `json:"id"`
	ConnectionID   string            `json:"connectionId,omitempty"`
	SubscriptionID string            `json:"subscriptionId,omitempty"`
	Protocol       string            `json:"protocol,omitempty"`
	Destination    string            `json:"destination"`
	Body           string            `json:"body"`
	BodyEncoding   string            `json:"bodyEncoding,omitempty"`
	Size           int               `json:"size"`
	Truncated      bool              `json:"truncated,omitempty"`
	ContentType    string            `json:"contentType,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Properties     map[string]string `json:"properties,omitempty"`
	Timestamp      string            `json:"timestamp,omitempty"`
	Partition      int               `json:"partition,omitempty"`
	Offset         int64             `json:"offset,omitempty"`
	QoS            int               `json:"qos,omitempty"`
	Retain         bool              `json:"retain,omitempty"`
	DeliveryTag    uint64            `json:"deliveryTag,omitempty"`
	Frames         []string          `json:"frames,omitempty"`
	Redelivered    bool              `json:"redelivered,omitempty"`
}

// MqZmqEndpoint ZeroMQ 本地端点配置。
type MqZmqEndpoint struct {
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	Mode     string `json:"mode"`
	Bind     bool   `json:"bind"`
}

// MqZmqSendRequest ZeroMQ 单次发送/请求/应答请求。
type MqZmqSendRequest struct {
	Endpoint  string   `json:"endpoint"`
	Frames    []string `json:"frames,omitempty"`
	Body      string   `json:"body,omitempty"`
	TimeoutMs int      `json:"timeoutMs,omitempty"`
}

// MqZmqSendResult ZeroMQ 单次操作结果。
type MqZmqSendResult struct {
	OK             bool     `json:"ok"`
	ReplyFrames    []string `json:"replyFrames,omitempty"`
	ReceivedFrames []string `json:"receivedFrames,omitempty"`
	ElapsedMs      int64    `json:"elapsedMs"`
	Detail         string   `json:"detail,omitempty"`
}

// MqEmqxOverview EMQX Management API 概览(未配置/不可用时 Available=false)。
type MqEmqxOverview struct {
	Available     bool   `json:"available"`
	NodeStatus    string `json:"nodeStatus,omitempty"`
	Version       string `json:"version,omitempty"`
	Connections   int    `json:"connections"`
	Subscriptions int    `json:"subscriptions"`
	Topics        int    `json:"topics"`
	Error         string `json:"error,omitempty"`
}
