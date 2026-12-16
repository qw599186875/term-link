package mqx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-zeromq/zmq4"

	"termlink/backend/model"
)

// zmqState ZeroMQ 本地端点配置与连接状态(ZeroMQ 无 Broker, 端点配置存会话 Extra)。
type zmqState struct {
	params    *connParams
	mu        sync.Mutex
	endpoints []model.MqZmqEndpoint
}

// normalizeZmqMode 归一化 ZeroMQ socket 模式(空/未知返回空串)。
func normalizeZmqMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "pub":
		return "pub"
	case "sub":
		return "sub"
	case "push":
		return "push"
	case "pull":
		return "pull"
	case "req":
		return "req"
	case "rep":
		return "rep"
	case "dealer":
		return "dealer"
	case "router":
		return "router"
	case "pair":
		return "pair"
	}
	return ""
}

func openZMQ(p *connParams) (*zmqState, error) {
	st := &zmqState{params: p}
	hasConfig := false
	if raw := strings.TrimSpace(p.get("zmqEndpoints")); raw != "" {
		hasConfig = true
		var list []model.MqZmqEndpoint
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			return nil, fmt.Errorf("ZeroMQ 端点配置(zmqEndpoints) JSON 格式错误: %w", err)
		}
		for i, ep := range list {
			if err := validateZmqEndpoint(ep); err != nil {
				return nil, fmt.Errorf("ZeroMQ 端点配置第 %d 项无效: %w", i+1, err)
			}
			list[i].Mode = normalizeZmqMode(ep.Mode)
			list[i].Name = strings.TrimSpace(ep.Name)
			list[i].Endpoint = strings.TrimSpace(ep.Endpoint)
		}
		st.endpoints = list
	}
	if !hasConfig {
		mode := normalizeZmqMode(p.get("zmqMode"))
		if mode == "" {
			mode = "pub"
		}
		name := p.get("zmqEndpointName")
		if name == "" {
			name = "默认端点"
		}
		st.endpoints = []model.MqZmqEndpoint{{
			Name:     name,
			Endpoint: "tcp://" + p.addr(),
			Mode:     mode,
			Bind:     p.boolVal("zmqBind", false),
		}}
	}
	return st, nil
}

func validateZmqEndpoint(ep model.MqZmqEndpoint) error {
	name := strings.TrimSpace(ep.Name)
	if name == "" {
		return errors.New("端点名称不能为空")
	}
	endpoint := strings.TrimSpace(ep.Endpoint)
	if endpoint == "" {
		return errors.New("端点地址不能为空")
	}
	if !strings.HasPrefix(endpoint, "tcp://") && !strings.HasPrefix(endpoint, "ipc://") && !strings.HasPrefix(endpoint, "inproc://") {
		return errors.New("端点地址需以 tcp://、ipc:// 或 inproc:// 开头")
	}
	if normalizeZmqMode(ep.Mode) == "" {
		return fmt.Errorf("不支持的 ZeroMQ 模式: %s（可选 pub/sub/push/pull/req/rep/dealer/router/pair）", ep.Mode)
	}
	return nil
}

func (s *zmqState) close() {}

func (s *zmqState) listEndpoints() []model.MqZmqEndpoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.MqZmqEndpoint, len(s.endpoints))
	copy(out, s.endpoints)
	return out
}

func (s *zmqState) saveEndpoint(ep model.MqZmqEndpoint) error {
	if err := validateZmqEndpoint(ep); err != nil {
		return err
	}
	ep.Name = strings.TrimSpace(ep.Name)
	ep.Endpoint = strings.TrimSpace(ep.Endpoint)
	ep.Mode = normalizeZmqMode(ep.Mode)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.endpoints {
		if s.endpoints[i].Name == ep.Name {
			s.endpoints[i] = ep
			return nil
		}
	}
	s.endpoints = append(s.endpoints, ep)
	return nil
}

func (s *zmqState) deleteEndpoint(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("端点名称不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.endpoints {
		if s.endpoints[i].Name == name {
			s.endpoints = append(s.endpoints[:i], s.endpoints[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("端点不存在: %s", name)
}

func (s *zmqState) findEndpoint(target string) (model.MqZmqEndpoint, bool) {
	target = strings.TrimSpace(target)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ep := range s.endpoints {
		if ep.Name == target || ep.Endpoint == target {
			return ep, true
		}
	}
	return model.MqZmqEndpoint{}, false
}

func (c *Conn) zmqListDestinations() []model.MqDestination {
	eps := c.zmq.listEndpoints()
	ops := model.MqDestinationOps{Publish: true, Subscribe: true}
	out := make([]model.MqDestination, 0, len(eps))
	for _, ep := range eps {
		out = append(out, model.MqDestination{
			Name:         ep.Name,
			Type:         "endpoint",
			Attrs:        fmt.Sprintf("mode=%s endpoint=%s bind=%t", ep.Mode, ep.Endpoint, ep.Bind),
			SupportedOps: ops,
			Note:         "ZeroMQ 无 Broker 队列，端点配置保存在会话属性中",
		})
	}
	return out
}

func newZmqSocket(ctx context.Context, mode string, timeout time.Duration, withTimeout bool) (zmq4.Socket, error) {
	opts := []zmq4.Option{
		zmq4.WithAutomaticReconnect(false),
	}
	if timeout > 0 {
		opts = append(opts, zmq4.WithDialerTimeout(timeout))
	}
	if withTimeout && timeout > 0 {
		opts = append(opts, zmq4.WithTimeout(timeout))
	}
	switch mode {
	case "pub":
		return zmq4.NewPub(ctx, opts...), nil
	case "sub":
		return zmq4.NewSub(ctx, opts...), nil
	case "push":
		return zmq4.NewPush(ctx, opts...), nil
	case "pull":
		return zmq4.NewPull(ctx, opts...), nil
	case "req":
		return zmq4.NewReq(ctx, opts...), nil
	case "rep":
		return zmq4.NewRep(ctx, opts...), nil
	case "dealer":
		return zmq4.NewDealer(ctx, opts...), nil
	case "router":
		return zmq4.NewRouter(ctx, opts...), nil
	case "pair":
		return zmq4.NewPair(ctx, opts...), nil
	}
	return nil, fmt.Errorf("不支持的 ZeroMQ 模式: %s", mode)
}

func zmqConnectSocket(sock zmq4.Socket, ep model.MqZmqEndpoint) error {
	if ep.Bind {
		if err := sock.Listen(ep.Endpoint); err != nil {
			return fmt.Errorf("监听端点 %s 失败: %w", ep.Endpoint, err)
		}
		return nil
	}
	if err := sock.Dial(ep.Endpoint); err != nil {
		return fmt.Errorf("连接端点 %s 失败: %w", ep.Endpoint, err)
	}
	return nil
}

func zmqFrameString(b []byte) string {
	if isMostlyText(b) {
		return string(b)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func zmqFramesString(frames [][]byte) []string {
	out := make([]string, 0, len(frames))
	for _, f := range frames {
		out = append(out, zmqFrameString(f))
	}
	return out
}

func (c *Conn) zmqSend(ctx context.Context, req model.MqZmqSendRequest) (*model.MqZmqSendResult, error) {
	if c.zmq == nil {
		return nil, errors.New("ZeroMQ 连接未就绪")
	}
	ep, ok := c.zmq.findEndpoint(req.Endpoint)
	if !ok {
		return nil, fmt.Errorf("端点不存在: %s（请先在端点管理中添加）", strings.TrimSpace(req.Endpoint))
	}
	mode := normalizeZmqMode(ep.Mode)
	switch mode {
	case "pub", "push", "dealer", "pair", "req", "router":
	default:
		return nil, fmt.Errorf("端点 %s 的模式 %s 不支持发送（接收型模式请使用订阅接收）", ep.Name, mode)
	}
	frames := make([][]byte, 0, len(req.Frames))
	if len(req.Frames) > 0 {
		for _, f := range req.Frames {
			frames = append(frames, []byte(f))
		}
	} else {
		frames = append(frames, []byte(req.Body))
	}
	timeout := c.params.timeout()
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
	}
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	sock, err := newZmqSocket(sctx, mode, timeout, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sock.Close() }()
	if err := zmqConnectSocket(sock, ep); err != nil {
		return nil, err
	}
	if ep.Bind && (mode == "pub" || mode == "push") {
		// PUB/PUSH 绑定后立即断开时订阅方可能尚未建立连接, 稍作等待提高单次发送可达性。
		select {
		case <-sctx.Done():
			return nil, fmt.Errorf("ZeroMQ 发送超时: %w", sctx.Err())
		case <-time.After(150 * time.Millisecond):
		}
	}
	started := time.Now()
	if len(frames) == 1 {
		err = sock.Send(zmq4.NewMsg(frames[0]))
	} else {
		err = sock.SendMulti(zmq4.NewMsgFrom(frames...))
	}
	if err != nil {
		return nil, fmt.Errorf("ZeroMQ %s 发送失败: %w", strings.ToUpper(mode), err)
	}
	if mode == "req" {
		reply, rerr := sock.Recv()
		if rerr != nil {
			return nil, fmt.Errorf("ZeroMQ REQ 等待应答失败: %w", rerr)
		}
		replyFrames := zmqFramesString(reply.Frames)
		return &model.MqZmqSendResult{
			OK:          true,
			ReplyFrames: replyFrames,
			ElapsedMs:   time.Since(started).Milliseconds(),
			Detail:      fmt.Sprintf("REQ 已发送 %d 帧并收到 %d 帧应答", len(frames), len(replyFrames)),
		}, nil
	}
	return &model.MqZmqSendResult{
		OK:        true,
		ElapsedMs: time.Since(started).Milliseconds(),
		Detail:    fmt.Sprintf("%s 已发送 %d 帧到 %s", strings.ToUpper(mode), len(frames), ep.Endpoint),
	}, nil
}

func (c *Conn) zmqStartSubscribe(req model.MqSubscribeRequest) (*subscription, error) {
	if c.zmq == nil {
		return nil, errors.New("ZeroMQ 连接未就绪")
	}
	ep, ok := c.zmq.findEndpoint(req.Target)
	if !ok {
		return nil, fmt.Errorf("端点不存在: %s（请先在端点管理中添加）", strings.TrimSpace(req.Target))
	}
	mode := normalizeZmqMode(ep.Mode)
	switch mode {
	case "sub", "pull", "dealer", "pair", "rep", "router":
	default:
		return nil, fmt.Errorf("端点 %s 的模式 %s 不支持订阅接收（PUB/PUSH/REQ 请使用发送面板）", ep.Name, mode)
	}
	sub := c.newSubscription(req, ep.Name, mode, "", true, false)
	ctx, cancel := context.WithCancel(context.Background())
	sock, err := newZmqSocket(ctx, mode, 0, false)
	if err != nil {
		cancel()
		return nil, err
	}
	if err := zmqConnectSocket(sock, ep); err != nil {
		cancel()
		_ = sock.Close()
		return nil, err
	}
	if mode == "sub" {
		filters := make([]string, 0, 2)
		for _, f := range strings.Split(req.Filter, ",") {
			filters = append(filters, strings.TrimSpace(f))
		}
		if len(filters) == 0 || (len(filters) == 1 && filters[0] == "" && strings.TrimSpace(req.Filter) == "") {
			filters = []string{""}
		}
		for _, f := range filters {
			if err := sock.SetOption(zmq4.OptionSubscribe, f); err != nil {
				cancel()
				_ = sock.Close()
				return nil, fmt.Errorf("设置 ZeroMQ 订阅前缀失败: %w", err)
			}
		}
	}
	repPayload := []byte(req.Filter)
	go func() {
		for {
			msg, rerr := sock.Recv()
			if rerr != nil {
				if ctx.Err() == nil {
					sub.setLastErr(rerr.Error())
				}
				return
			}
			frames := zmqFramesString(msg.Frames)
			totalSize := 0
			for _, f := range msg.Frames {
				totalSize += len(f)
			}
			body := ""
			encoding := "utf8"
			truncated := false
			if len(msg.Frames) > 0 {
				body, encoding, truncated = encodeMessageBody(msg.Frames[0])
			}
			sub.push(model.MqMessage{
				ID:           nextMsgID("zmq"),
				Destination:  ep.Endpoint,
				Body:         body,
				BodyEncoding: encoding,
				Size:         totalSize,
				Truncated:    truncated,
				Frames:       frames,
				Headers: map[string]string{
					"mode":       mode,
					"frameCount": fmt.Sprintf("%d", len(msg.Frames)),
				},
			})
			if mode == "rep" {
				// REP 必须回复后才能继续接收下一条请求: 默认回复空帧, Filter 非空时回复其内容。
				_ = sock.Send(zmq4.NewMsg(repPayload))
			}
		}
	}()
	sub.setStop(func() error {
		cancel()
		_ = sock.Close()
		return nil
	})
	return sub, nil
}
