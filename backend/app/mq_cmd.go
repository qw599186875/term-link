package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"termlink/backend/model"
	"termlink/backend/mqx"
)

const (
	// mqOpTimeout 管理类/查询类操作上下文超时(各连接自身还有更短超时)。
	mqOpTimeout = 20 * time.Second
	// mqPublishTimeout 发布/发送操作上下文兜底超时(请求内 timeoutMs 优先)。
	mqPublishTimeout = 60 * time.Second
)

func (a *App) mqManager() (*mqx.Manager, error) {
	if a.mq == nil {
		return nil, errNoService
	}
	return a.mq, nil
}

func (a *App) mqConn(connectionID string) (*mqx.Conn, error) {
	mgr, err := a.mqManager()
	if err != nil {
		return nil, err
	}
	return mgr.Conn(connectionID)
}

func toMqConfig(req model.MqConnectRequest) mqx.ConnectConfig {
	return mqx.ConnectConfig{
		Protocol:    req.Protocol,
		Host:        req.Host,
		Port:        req.Port,
		Username:    req.Username,
		Password:    req.Password,
		Extra:       req.Extra,
		Secrets:     req.ExtraSecrets,
		TimeoutSecs: req.TimeoutSecs,
	}
}

// MqConnect 按会话配置建立消息队列连接(后端解析凭据, 前端不传明文密码)。
func (a *App) MqConnect(connectionID string, sessionID string) error {
	mgr, err := a.mqManager()
	if err != nil {
		return err
	}
	conn, err := a.resolveSessionConn(sessionID)
	if err != nil {
		return err
	}
	return mgr.Connect(connectionID, mqx.ConnectConfig{
		Protocol: conn.Protocol,
		Host:     conn.Host,
		Port:     conn.Port,
		Username: conn.Username,
		Password: conn.Password,
		Extra:    conn.Extra,
		Secrets:  conn.Secrets,
	})
}

// MqDisconnect 断开消息队列连接。
func (a *App) MqDisconnect(connectionID string) error {
	mgr, err := a.mqManager()
	if err != nil {
		return err
	}
	return mgr.Disconnect(connectionID)
}

// MqTestConnection 测试消息队列连接(使用表单草稿, 不注册连接)。
func (a *App) MqTestConnection(req model.MqConnectRequest) (*model.MqTestResult, error) {
	mgr, err := a.mqManager()
	if err != nil {
		return nil, err
	}
	return mgr.Test(toMqConfig(req)), nil
}

/* ---------------- 目标管理 ---------------- */

// MqListDestinations 列出目标(队列/主题/交换机/端点)。
func (a *App) MqListDestinations(connectionID string) ([]model.MqDestination, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqOpTimeout)
	defer cancel()
	return c.ListDestinations(ctx)
}

// MqCreateDestination 创建目标。
func (a *App) MqCreateDestination(connectionID string, req model.MqDestinationRequest) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqOpTimeout)
	defer cancel()
	return c.CreateDestination(ctx, req)
}

// MqUpdateDestination 修改目标。
func (a *App) MqUpdateDestination(connectionID string, req model.MqDestinationRequest) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqOpTimeout)
	defer cancel()
	return c.UpdateDestination(ctx, req)
}

// MqDeleteDestination 删除目标。
func (a *App) MqDeleteDestination(connectionID string, req model.MqDestinationRequest) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqOpTimeout)
	defer cancel()
	return c.DeleteDestination(ctx, req)
}

// MqPurgeDestination 清空目标消息。
func (a *App) MqPurgeDestination(connectionID string, req model.MqDestinationRequest) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqOpTimeout)
	defer cancel()
	return c.PurgeDestination(ctx, req)
}

/* ---------------- 发布/订阅 ---------------- */

// MqPublish 发布消息。
func (a *App) MqPublish(connectionID string, req model.MqPublishRequest) (*model.MqPublishResult, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqPublishTimeout)
	defer cancel()
	return c.Publish(ctx, req)
}

// MqStartSubscribe 启动订阅/消费。
func (a *App) MqStartSubscribe(connectionID string, req model.MqSubscribeRequest) (*model.MqSubscribeHandle, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.StartSubscribe(req)
}

// MqStopSubscription 停止订阅。
func (a *App) MqStopSubscription(connectionID string, subscriptionID string) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	return c.StopSubscription(subscriptionID)
}

// MqSubscriptions 列出当前连接的活跃订阅。
func (a *App) MqSubscriptions(connectionID string) ([]model.MqSubscriptionInfo, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.Subscriptions(), nil
}

// MqMessages 读取订阅内存缓冲中的消息列表。
func (a *App) MqMessages(connectionID string, subscriptionID string) ([]model.MqMessage, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.Messages(subscriptionID)
}

// MqClearMessages 清空订阅内存缓冲(不影响服务端消息)。
func (a *App) MqClearMessages(connectionID string, subscriptionID string) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	return c.ClearMessages(subscriptionID)
}

// MqAck 手动确认/拒绝消息(仅 RabbitMQ / ActiveMQ 手动确认订阅可用)。
func (a *App) MqAck(connectionID string, subscriptionID string, messageID string, ack bool) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	return c.Ack(subscriptionID, messageID, ack)
}

/* ---------------- EMQX 概览 ---------------- */

// MqEmqxOverview 读取 EMQX Management API 概览(未配置 apiKey/apiSecret 时返回 Available=false)。
func (a *App) MqEmqxOverview(connectionID string) (*model.MqEmqxOverview, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqOpTimeout)
	defer cancel()
	return c.EmqxOverview(ctx)
}

/* ---------------- ZeroMQ 端点管理 ---------------- */

// MqZmqEndpoints 列出 ZeroMQ 本地端点配置。
func (a *App) MqZmqEndpoints(connectionID string) ([]model.MqZmqEndpoint, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.ZmqEndpoints()
}

// persistZmqEndpoints 将端点列表写回会话 Extra["zmqEndpoints"](运行时同步已由连接状态更新)。
func (a *App) persistZmqEndpoints(sessionID string, endpoints []model.MqZmqEndpoint) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	raw, err := json.Marshal(endpoints)
	if err != nil {
		return err
	}
	return a.store.UpdateSessionExtraKey(sessionID, "zmqEndpoints", string(raw))
}

// MqZmqSaveEndpoint 新增/修改 ZeroMQ 本地端点配置(传入 sessionID 时同步写回会话 Extra)。
func (a *App) MqZmqSaveEndpoint(connectionID string, sessionID string, ep model.MqZmqEndpoint) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	if err := c.ZmqSaveEndpoint(ep); err != nil {
		return err
	}
	endpoints, err := c.ZmqEndpoints()
	if err != nil {
		return err
	}
	return a.persistZmqEndpoints(sessionID, endpoints)
}

// MqZmqDeleteEndpoint 删除 ZeroMQ 本地端点配置(传入 sessionID 时同步写回会话 Extra)。
func (a *App) MqZmqDeleteEndpoint(connectionID string, sessionID string, name string) error {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return err
	}
	if err := c.ZmqDeleteEndpoint(name); err != nil {
		return err
	}
	endpoints, err := c.ZmqEndpoints()
	if err != nil {
		return err
	}
	return a.persistZmqEndpoints(sessionID, endpoints)
}

// MqZmqSend 执行 ZeroMQ 单次发送/请求应答。
func (a *App) MqZmqSend(connectionID string, req model.MqZmqSendRequest) (*model.MqZmqSendResult, error) {
	c, err := a.mqConn(connectionID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mqPublishTimeout)
	defer cancel()
	return c.ZmqSend(ctx, req)
}
