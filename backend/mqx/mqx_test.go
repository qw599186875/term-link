package mqx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-zeromq/zmq4"
	"github.com/twmb/franz-go/pkg/kgo"

	"termlink/backend/events"
	"termlink/backend/model"
)

type fakeEmitter struct {
	mu     sync.Mutex
	events []struct {
		name string
		data any
	}
}

func (f *fakeEmitter) Emit(name string, data any) {
	f.mu.Lock()
	f.events = append(f.events, struct {
		name string
		data any
	}{name: name, data: data})
	f.mu.Unlock()
}

func (f *fakeEmitter) list() []struct {
	name string
	data any
} {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]struct {
		name string
		data any
	}, len(f.events))
	copy(out, f.events)
	return out
}

func TestParseConnConfigDefaultsAndAliases(t *testing.T) {
	cases := []struct {
		proto string
		want  string
		port  uint16
	}{
		{"emqx", "emqx", 1883},
		{"mqtt", "emqx", 1883},
		{"EMQ", "emqx", 1883},
		{"rabbitmq", "rabbitmq", 5672},
		{"amqp", "rabbitmq", 5672},
		{"kafka", "kafka", 9092},
		{"rocketmq", "rocketmq", 9876},
		{"activemq", "activemq", 61613},
		{"stomp", "activemq", 61613},
		{"zeromq", "zeromq", 5555},
		{"zmq", "zeromq", 5555},
	}
	for _, tc := range cases {
		p, err := parseConnConfig(ConnectConfig{Protocol: tc.proto, Host: "127.0.0.1"})
		if err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.proto, err)
		}
		if p.protocol != tc.want || p.port != tc.port {
			t.Fatalf("%s: got protocol=%s port=%d, want %s/%d", tc.proto, p.protocol, p.port, tc.want, tc.port)
		}
		if p.timeoutSecs != 10 {
			t.Fatalf("%s: default timeoutSecs=%d want 10", tc.proto, p.timeoutSecs)
		}
	}
}

func TestParseConnConfigRejectsInvalid(t *testing.T) {
	if _, err := parseConnConfig(ConnectConfig{Protocol: "unknown", Host: "127.0.0.1"}); err == nil {
		t.Fatal("expected unsupported protocol error")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "kafka", Host: "   "}); err == nil {
		t.Fatal("expected empty host error")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "kafka", Host: "127.0.0.1", Extra: map[string]string{"props": "{bad"}}); err == nil {
		t.Fatal("expected props JSON error")
	}
}

func TestParseConnConfigHostAndPortNormalization(t *testing.T) {
	p, err := parseConnConfig(ConnectConfig{Protocol: "emqx", Host: "mqtt://broker.example:1884/some/path"})
	if err != nil {
		t.Fatal(err)
	}
	if p.host != "broker.example" || p.port != 1884 {
		t.Fatalf("got %s:%d", p.host, p.port)
	}
	if p.addr() != "broker.example:1884" {
		t.Fatalf("addr=%s", p.addr())
	}
	// IPv6 地址
	p, err = parseConnConfig(ConnectConfig{Protocol: "kafka", Host: "[::1]:9093"})
	if err != nil {
		t.Fatal(err)
	}
	if p.host != "::1" || p.port != 9093 {
		t.Fatalf("ipv6 got host=%q port=%d", p.host, p.port)
	}
}

func TestParseConnConfigExtraPropsSecretsMerge(t *testing.T) {
	cfg := ConnectConfig{
		Protocol:    "emqx",
		Host:        "127.0.0.1",
		TimeoutSecs: 999,
		Extra: map[string]string{
			"props":     `{"keepAlive":"45","mgmtPassword":"fromProps","apiKey":"keyProps"}`,
			"keepAlive": "60", // Extra 直接键优先于 props
		},
		Secrets: map[string]string{
			"mgmtPassword": "fromSecret",
			"apiSecret":    "sec",
		},
	}
	p, err := parseConnConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.get("keepAlive"); got != "60" {
		t.Fatalf("keepAlive=%s want 60 (extra key priority)", got)
	}
	if p.timeoutSecs != 300 {
		t.Fatalf("timeoutSecs=%d want capped 300", p.timeoutSecs)
	}
	if got := p.resolveSecrets("mgmtPassword"); got != "fromSecret" {
		t.Fatalf("mgmtPassword=%s want fromSecret", got)
	}
	if got := p.resolveSecrets("apiKey"); got != "keyProps" {
		t.Fatalf("apiKey=%s want keyProps", got)
	}
}

func TestParseConnConfigProtocolValidations(t *testing.T) {
	// EMQX keepAlive 范围
	if _, err := parseConnConfig(ConnectConfig{Protocol: "emqx", Host: "127.0.0.1", Extra: map[string]string{"keepAlive": "0"}}); err == nil {
		t.Fatal("expected keepAlive=0 error")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "emqx", Host: "127.0.0.1", Extra: map[string]string{"keepAlive": "3601"}}); err == nil {
		t.Fatal("expected keepAlive>3600 error")
	}
	// EMQX/RabbitMQ 管理端口范围
	if _, err := parseConnConfig(ConnectConfig{Protocol: "emqx", Host: "127.0.0.1", Extra: map[string]string{"mgmtPort": "70000"}}); err == nil {
		t.Fatal("expected emqx mgmtPort error")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "rabbitmq", Host: "127.0.0.1", Extra: map[string]string{"mgmtPort": "abc"}}); err == nil {
		t.Fatal("expected rabbitmq mgmtPort error")
	}
	// Kafka SASL 机制
	if _, err := parseConnConfig(ConnectConfig{Protocol: "kafka", Host: "127.0.0.1", Extra: map[string]string{"saslMechanism": "gssapi"}}); err == nil {
		t.Fatal("expected kafka saslMechanism error")
	}
	for _, m := range []string{"", "none", "plain", "scram-sha-256", "scram-sha-512", "PLAIN"} {
		if _, err := parseConnConfig(ConnectConfig{Protocol: "kafka", Host: "127.0.0.1", Extra: map[string]string{"saslMechanism": m}}); err != nil {
			t.Fatalf("saslMechanism %q should be valid: %v", m, err)
		}
	}
	// ZeroMQ 模式
	if _, err := parseConnConfig(ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Extra: map[string]string{"zmqMode": "badmode"}}); err == nil {
		t.Fatal("expected zmqMode error")
	}
	if _, err := parseConnConfig(ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Extra: map[string]string{"zmqMode": "PUB"}}); err != nil {
		t.Fatalf("zmqMode PUB should be valid: %v", err)
	}
}

func TestEncodeAndDecodeBody(t *testing.T) {
	body, enc, trunc := encodeMessageBody([]byte("hello 你好"))
	if body != "hello 你好" || enc != "utf8" || trunc {
		t.Fatalf("text encode got %q %s %v", body, enc, trunc)
	}
	raw := []byte{0x00, 0xff, 0x10}
	body, enc, trunc = encodeMessageBody(raw)
	if enc != "base64" || body != base64.StdEncoding.EncodeToString(raw) || trunc {
		t.Fatalf("binary encode got %q %s %v", body, enc, trunc)
	}
	big := make([]byte, maxMessageBodyBytes+100)
	for i := range big {
		big[i] = 'a'
	}
	body, enc, trunc = encodeMessageBody(big)
	if !trunc || len(body) != maxMessageBodyBytes || enc != "utf8" {
		t.Fatalf("truncate got len=%d enc=%s trunc=%v", len(body), enc, trunc)
	}

	payload, err := decodePublishBody(model.MqPublishRequest{Body: "plain", Encoding: "text"})
	if err != nil || string(payload) != "plain" {
		t.Fatalf("text decode: %q %v", payload, err)
	}
	payload, err = decodePublishBody(model.MqPublishRequest{Body: base64.StdEncoding.EncodeToString(raw), Encoding: "base64"})
	if err != nil || string(payload) != string(raw) {
		t.Fatalf("base64 decode: %x %v", payload, err)
	}
	payload, err = decodePublishBody(model.MqPublishRequest{Body: "6869", Encoding: "hex"})
	if err != nil || string(payload) != "hi" {
		t.Fatalf("hex decode: %q %v", payload, err)
	}
	if _, err := decodePublishBody(model.MqPublishRequest{Body: "!!!", Encoding: "base64"}); err == nil {
		t.Fatal("expected base64 error")
	}
	if _, err := decodePublishBody(model.MqPublishRequest{Body: "zz", Encoding: "hex"}); err == nil {
		t.Fatal("expected hex error")
	}
	if _, err := decodePublishBody(model.MqPublishRequest{Body: "x", Encoding: "gzip"}); err == nil {
		t.Fatal("expected unsupported encoding error")
	}
	if ct := defaultContentType(model.MqPublishRequest{Encoding: "json"}); ct != "application/json" {
		t.Fatalf("ct=%s", ct)
	}
	if ct := defaultContentType(model.MqPublishRequest{Encoding: "json", ContentType: "text/custom"}); ct != "text/custom" {
		t.Fatalf("ct=%s", ct)
	}
	if ct := defaultContentType(model.MqPublishRequest{}); ct != "text/plain" {
		t.Fatalf("ct=%s", ct)
	}
}

func TestSubscriptionBufferEventsAndStop(t *testing.T) {
	emit := &fakeEmitter{}
	c := &Conn{id: "conn-1", protocol: "rabbitmq", emit: emit, subs: map[string]*subscription{}}
	sub := c.newSubscription(model.MqSubscribeRequest{Target: "q1", MaxBuffer: 3}, "q1", "queue", "", true, false)
	c.registerSub(sub)
	stopCalled := 0
	sub.setStop(func() error {
		stopCalled++
		return nil
	})
	for i := 0; i < 5; i++ {
		sub.push(model.MqMessage{ID: string(rune('a' + i)), Body: "m"})
	}
	evs := emit.list()
	if len(evs) != 5 {
		t.Fatalf("emitted %d want 5", len(evs))
	}
	if evs[0].name != events.MqMessage {
		t.Fatalf("event name=%s", evs[0].name)
	}
	msg, ok := evs[0].data.(model.MqMessage)
	if !ok {
		t.Fatalf("event payload type %T", evs[0].data)
	}
	if msg.ConnectionID != "conn-1" || msg.SubscriptionID != sub.id || msg.Protocol != "rabbitmq" || msg.Destination != "q1" || msg.Timestamp == "" {
		t.Fatalf("unexpected payload: %+v", msg)
	}
	msgs, err := c.Messages(sub.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 || msgs[0].ID != "c" || msgs[2].ID != "e" {
		t.Fatalf("buffer=%+v", msgs)
	}
	info := sub.info()
	if info.Received != 5 || info.Buffered != 3 || info.MaxBuffer != 3 || !info.Active {
		t.Fatalf("info=%+v", info)
	}
	if err := c.ClearMessages(sub.id); err != nil {
		t.Fatal(err)
	}
	msgs, _ = c.Messages(sub.id)
	if len(msgs) != 0 {
		t.Fatalf("buffer after clear len=%d", len(msgs))
	}
	if err := c.StopSubscription(sub.id); err != nil {
		t.Fatal(err)
	}
	if stopCalled != 1 {
		t.Fatalf("stopCalled=%d", stopCalled)
	}
	// 停止后 push 不再计入
	sub.push(model.MqMessage{ID: "after", Body: "x"})
	if len(emit.list()) != 5 {
		t.Fatal("push after stop should be ignored")
	}
	if _, err := c.Messages(sub.id); err == nil {
		t.Fatal("expected error for stopped subscription")
	}
}

func TestSubscriptionMaxBufferClamp(t *testing.T) {
	c := &Conn{id: "c", protocol: "kafka", emit: events.NopEmitter, subs: map[string]*subscription{}}
	sub := c.newSubscription(model.MqSubscribeRequest{Target: "t"}, "t", "group", "g", true, false)
	if sub.maxBuffer != defaultMaxBuffer {
		t.Fatalf("default maxBuffer=%d", sub.maxBuffer)
	}
	big := c.newSubscription(model.MqSubscribeRequest{Target: "t", MaxBuffer: 999999}, "t", "group", "g", true, false)
	if big.maxBuffer != maxMaxBuffer {
		t.Fatalf("clamped maxBuffer=%d", big.maxBuffer)
	}
}

func TestConnAckPending(t *testing.T) {
	c := &Conn{id: "c", protocol: "rabbitmq", emit: events.NopEmitter, subs: map[string]*subscription{}}
	sub := c.newSubscription(model.MqSubscribeRequest{Target: "q", AutoAck: false}, "q", "queue", "", false, true)
	c.registerSub(sub)
	got := make([]bool, 0, 2)
	sub.addPendingAck("m1", func(ack bool) error {
		got = append(got, ack)
		return nil
	})
	if err := c.Ack(sub.id, "m1", true); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0] {
		t.Fatalf("ack calls=%v", got)
	}
	if err := c.Ack(sub.id, "m1", true); err == nil {
		t.Fatal("expected error for already acked message")
	}
	if err := c.Ack(sub.id, "missing", true); err == nil {
		t.Fatal("expected error for missing message")
	}
	autoSub := c.newSubscription(model.MqSubscribeRequest{Target: "q", AutoAck: true}, "q", "queue", "", true, false)
	c.registerSub(autoSub)
	if err := c.Ack(autoSub.id, "x", true); err == nil {
		t.Fatal("expected error for auto ack subscription")
	}
}

func TestEmqxOverviewWithManagementAPI(t *testing.T) {
	var gotAuth string
	var gotPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPaths = append(gotPaths, r.URL.Path)
		switch r.URL.Path {
		case "/api/v5/status":
			_, _ = io.WriteString(w, "emqx is running")
		case "/api/v5/stats":
			_, _ = io.WriteString(w, `[{"live_connections":12,"subscriptions":34,"topics":5}]`)
		case "/api/v5/nodes":
			_, _ = io.WriteString(w, `[{"node":"emqx@127.0.0.1","node_status":"running","version":"5.3.0"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Conn{
		id:       "c",
		protocol: "emqx",
		params:   &connParams{timeoutSecs: 5},
		mqtt: &mqttState{mgmt: &emqxMgmt{
			baseURL:   srv.URL,
			apiKey:    "key",
			apiSecret: "secret",
			client:    srv.Client(),
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ov := c.mqttOverview(ctx)
	if !ov.Available {
		t.Fatalf("overview not available: %+v", ov)
	}
	if ov.Connections != 12 || ov.Subscriptions != 34 || ov.Topics != 5 || ov.Version != "5.3.0" {
		t.Fatalf("overview=%+v", ov)
	}
	if !strings.Contains(ov.NodeStatus, "emqx is running") || !strings.Contains(ov.NodeStatus, "running") {
		t.Fatalf("nodeStatus=%q", ov.NodeStatus)
	}
	if gotAuth == "" || !strings.HasPrefix(gotAuth, "Basic ") {
		t.Fatalf("missing basic auth: %q", gotAuth)
	}
	if len(gotPaths) != 3 {
		t.Fatalf("paths=%v", gotPaths)
	}

	// 未配置 Management API
	noMgmt := &Conn{id: "c2", protocol: "emqx", params: &connParams{timeoutSecs: 5}, mqtt: &mqttState{}}
	ov2 := noMgmt.mqttOverview(ctx)
	if ov2.Available || ov2.Error == "" {
		t.Fatalf("expected unavailable overview: %+v", ov2)
	}

	// API 返回错误
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer bad.Close()
	cBad := &Conn{id: "c3", protocol: "emqx", params: &connParams{timeoutSecs: 5}, mqtt: &mqttState{
		mgmt: &emqxMgmt{baseURL: bad.URL, apiKey: "k", apiSecret: "s", client: bad.Client()},
	}}
	ov3 := cBad.mqttOverview(ctx)
	if ov3.Available || !strings.Contains(ov3.Error, "401") {
		t.Fatalf("expected 401 error overview: %+v", ov3)
	}
}

func TestNewRabbitMgmtConfig(t *testing.T) {
	base, _ := parseConnConfig(ConnectConfig{Protocol: "rabbitmq", Host: "10.0.0.1", Username: "u", Password: "p"})
	if newRabbitMgmt(base) != nil {
		t.Fatal("expected nil mgmt without mgmt* config")
	}
	cfg := ConnectConfig{
		Protocol: "rabbitmq",
		Host:     "10.0.0.1",
		Username: "u",
		Password: "p",
		Extra: map[string]string{
			"vhost":    "vh",
			"mgmtPort": "15673",
		},
		Secrets: map[string]string{"mgmtPassword": "mp"},
	}
	p, err := parseConnConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m := newRabbitMgmt(p)
	if m == nil {
		t.Fatal("expected mgmt client")
	}
	if m.baseURL != "http://10.0.0.1:15673" || m.user != "u" || m.pass != "mp" || m.vhost != "vh" {
		t.Fatalf("mgmt=%+v", m)
	}
	// 回退到主密码/默认用户与端口
	p2, err := parseConnConfig(ConnectConfig{Protocol: "rabbitmq", Host: "h", Password: "mainpass", Extra: map[string]string{"mgmtScheme": "https"}})
	if err != nil {
		t.Fatal(err)
	}
	m2 := newRabbitMgmt(p2)
	if m2 == nil || m2.baseURL != "https://h:15672" || m2.user != "guest" || m2.pass != "mainpass" || m2.vhost != "/" {
		t.Fatalf("mgmt2=%+v", m2)
	}
}

func TestRabbitManagementDestinationsAndOps(t *testing.T) {
	type rec struct {
		method string
		path   string
		body   string
	}
	var (
		mu   sync.Mutex
		recs []rec
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		recs = append(recs, rec{method: r.Method + " " + r.URL.Path, path: r.URL.Path, body: string(body)})
		mu.Unlock()
		if u, p, ok := r.BasicAuth(); !ok || u != "admin" || p != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/queues//":
			_, _ = io.WriteString(w, `[{"name":"orders","durable":true,"auto_delete":false,"messages":5,"consumers":2,"arguments":{"x-max-length":100}}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/exchanges//":
			_, _ = io.WriteString(w, `[{"name":"amq.topic","type":"topic","durable":true,"auto_delete":false,"arguments":{}}]`)
		case r.Method == http.MethodPut:
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/api/exchanges///amq.topic":
			_, _ = io.WriteString(w, `{"name":"amq.topic","type":"topic","durable":true,"auto_delete":false,"arguments":{}}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p, _ := parseConnConfig(ConnectConfig{Protocol: "rabbitmq", Host: "127.0.0.1"})
	c := &Conn{
		id:       "c",
		protocol: "rabbitmq",
		params:   p,
		amqp: &amqpState{
			params: p,
			mgmt: &rabbitMgmt{
				baseURL: srv.URL,
				user:    "admin",
				pass:    "secret",
				vhost:   "/",
				client:  srv.Client(),
			},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dests, err := c.amqpListDestinations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(dests) != 2 {
		t.Fatalf("destinations=%+v", dests)
	}
	var queue, exchange *model.MqDestination
	for i := range dests {
		if dests[i].Type == "queue" {
			queue = &dests[i]
		} else if dests[i].Type == "exchange" {
			exchange = &dests[i]
		}
	}
	if queue == nil || queue.Name != "orders" || queue.MessageCount != 5 || queue.ConsumerCount != 2 || !queue.SupportedOps.Purge || !queue.SupportedOps.Create {
		t.Fatalf("queue=%+v", queue)
	}
	if exchange == nil || exchange.Name != "amq.topic" || exchange.SupportedOps.Purge || !exchange.SupportedOps.Publish {
		t.Fatalf("exchange=%+v", exchange)
	}

	// 创建队列
	if err := c.amqpCreateDestination(ctx, model.MqDestinationRequest{Name: "newq", Type: "queue", Durable: true, AutoDelete: false, Arguments: `{"x-max-length":10}`}); err != nil {
		t.Fatal(err)
	}
	// 创建交换机(默认 direct)
	if err := c.amqpCreateDestination(ctx, model.MqDestinationRequest{Name: "ex1", Type: "exchange", Durable: true}); err != nil {
		t.Fatal(err)
	}
	// 修改交换机但未指定类型: 应先 GET 现有类型 topic 再 PUT
	if err := c.amqpUpdateDestination(ctx, model.MqDestinationRequest{Name: "amq.topic", Type: "exchange", Durable: true, Arguments: `{"a":1}`}); err != nil {
		t.Fatal(err)
	}
	// 非法参数
	if err := c.amqpCreateDestination(ctx, model.MqDestinationRequest{Name: "bad", Type: "queue", Arguments: "[1,2]"}); err == nil {
		t.Fatal("expected arguments error")
	}
	if err := c.amqpCreateDestination(ctx, model.MqDestinationRequest{Name: "bad2", Type: "exchange", ExchangeType: "weird"}); err == nil {
		t.Fatal("expected exchange type error")
	}
	// 删除与清空
	if err := c.amqpDeleteDestination(ctx, model.MqDestinationRequest{Name: "orders", Type: "queue"}); err != nil {
		t.Fatal(err)
	}
	if err := c.amqpDeleteDestination(ctx, model.MqDestinationRequest{Name: "amq.topic", Type: "exchange"}); err != nil {
		t.Fatal(err)
	}
	if err := c.amqpPurgeDestination(ctx, model.MqDestinationRequest{Name: "orders"}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	snapshot := append([]rec(nil), recs...)
	mu.Unlock()
	var putQueueBody, putExchangeBody string
	var sawPurge, sawGetExchangeType bool
	for _, r := range snapshot {
		if r.method == "PUT /api/queues///newq" {
			putQueueBody = r.body
		}
		if r.method == "PUT /api/exchanges///amq.topic" {
			putExchangeBody = r.body
		}
		if r.method == "DELETE /api/queues///orders/contents" {
			sawPurge = true
		}
		if r.method == "GET /api/exchanges///amq.topic" {
			sawGetExchangeType = true
		}
	}
	var qb map[string]any
	if err := json.Unmarshal([]byte(putQueueBody), &qb); err != nil {
		t.Fatalf("put queue body=%q err=%v", putQueueBody, err)
	}
	if qb["durable"] != true || qb["auto_delete"] != false {
		t.Fatalf("put queue body=%s", putQueueBody)
	}
	args, _ := qb["arguments"].(map[string]any)
	if len(args) != 1 || args["x-max-length"] == nil {
		t.Fatalf("put queue arguments=%v", qb["arguments"])
	}
	var eb map[string]any
	if err := json.Unmarshal([]byte(putExchangeBody), &eb); err != nil {
		t.Fatalf("put exchange body=%q err=%v", putExchangeBody, err)
	}
	if eb["type"] != "topic" {
		t.Fatalf("update exchange should keep existing type topic: %s", putExchangeBody)
	}
	if !sawPurge || !sawGetExchangeType {
		t.Fatalf("sawPurge=%v sawGetExchangeType=%v recs=%+v", sawPurge, sawGetExchangeType, snapshot)
	}

	// 未配置 Management API 时操作应明确报错
	cNoMgmt := &Conn{id: "c2", protocol: "rabbitmq", params: p, amqp: &amqpState{params: p}}
	if _, err := cNoMgmt.amqpListDestinations(ctx); err == nil {
		t.Fatal("expected mgmt required error for list")
	}
	if err := cNoMgmt.amqpDeleteDestination(ctx, model.MqDestinationRequest{Name: "q"}); err == nil {
		t.Fatal("expected mgmt required error for delete")
	}
	if err := cNoMgmt.amqpPurgeDestination(ctx, model.MqDestinationRequest{Name: "q"}); err == nil {
		t.Fatal("expected mgmt required error for purge")
	}
}

func TestZmqEndpointConfigAndCRUD(t *testing.T) {
	if normalizeZmqMode(" PUB ") != "pub" || normalizeZmqMode("unknown") != "" {
		t.Fatal("normalizeZmqMode mismatch")
	}
	// 默认端点来自 host:port + zmqMode/zmqBind
	p, err := parseConnConfig(ConnectConfig{
		Protocol: "zeromq",
		Host:     "127.0.0.1",
		Port:     6000,
		Extra:    map[string]string{"zmqMode": "pull", "zmqBind": "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := openZMQ(p)
	if err != nil {
		t.Fatal(err)
	}
	eps := st.listEndpoints()
	if len(eps) != 1 || eps[0].Name != "默认端点" || eps[0].Endpoint != "tcp://127.0.0.1:6000" || eps[0].Mode != "pull" || !eps[0].Bind {
		t.Fatalf("endpoints=%+v", eps)
	}
	// 无效端点配置
	badCfg, _ := parseConnConfig(ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Extra: map[string]string{"zmqEndpoints": "[{bad"}})
	if _, err := openZMQ(badCfg); err == nil {
		t.Fatal("expected invalid json error")
	}
	badModeCfg, _ := parseConnConfig(ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Extra: map[string]string{"zmqEndpoints": `[{"name":"a","endpoint":"tcp://x:1","mode":"bogus"}]`}})
	if _, err := openZMQ(badModeCfg); err == nil {
		t.Fatal("expected invalid endpoint mode error")
	}
	// 显式空列表保持为空(不回退默认端点)
	emptyCfg, _ := parseConnConfig(ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Extra: map[string]string{"zmqEndpoints": "[]"}})
	emptySt, err := openZMQ(emptyCfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(emptySt.listEndpoints()) != 0 {
		t.Fatal("expected zero endpoints for explicit []")
	}

	// CRUD 与校验
	if err := st.saveEndpoint(model.MqZmqEndpoint{Name: "", Endpoint: "tcp://127.0.0.1:6001", Mode: "pub"}); err == nil {
		t.Fatal("expected empty name error")
	}
	if err := st.saveEndpoint(model.MqZmqEndpoint{Name: "a", Endpoint: "http://x", Mode: "pub"}); err == nil {
		t.Fatal("expected endpoint prefix error")
	}
	if err := st.saveEndpoint(model.MqZmqEndpoint{Name: "a", Endpoint: "tcp://127.0.0.1:6001", Mode: "pub"}); err != nil {
		t.Fatal(err)
	}
	if err := st.saveEndpoint(model.MqZmqEndpoint{Name: "a", Endpoint: "tcp://127.0.0.1:6002", Mode: "PUSH", Bind: true}); err != nil {
		t.Fatal(err)
	}
	eps = st.listEndpoints()
	if len(eps) != 2 || eps[1].Endpoint != "tcp://127.0.0.1:6002" || eps[1].Mode != "push" || !eps[1].Bind {
		t.Fatalf("after upsert=%+v", eps)
	}
	if err := st.deleteEndpoint("missing"); err == nil {
		t.Fatal("expected delete missing error")
	}
	if err := st.deleteEndpoint("a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.findEndpoint("tcp://127.0.0.1:6000"); !ok {
		t.Fatal("findEndpoint by endpoint failed")
	}
	if _, ok := st.findEndpoint("nope"); ok {
		t.Fatal("unexpected endpoint found")
	}
}

func TestZmqDestinationsAndSendValidation(t *testing.T) {
	p, _ := parseConnConfig(ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Port: 5555, Extra: map[string]string{"zmqMode": "sub"}})
	st, err := openZMQ(p)
	if err != nil {
		t.Fatal(err)
	}
	c := &Conn{id: "c", protocol: "zeromq", params: p, zmq: st, subs: map[string]*subscription{}, emit: events.NopEmitter}
	dests := c.zmqListDestinations()
	if len(dests) != 1 || dests[0].Type != "endpoint" || !dests[0].SupportedOps.Publish {
		t.Fatalf("dests=%+v", dests)
	}
	ctx := context.Background()
	if _, err := c.ZmqSend(ctx, model.MqZmqSendRequest{Endpoint: "不存在", Body: "x"}); err == nil {
		t.Fatal("expected endpoint not found error")
	}
	// SUB 端点不支持发送
	if _, err := c.ZmqSend(ctx, model.MqZmqSendRequest{Endpoint: "默认端点", Body: "x"}); err == nil {
		t.Fatal("expected mode not support send error")
	}
	// 非 ZeroMQ 连接调用 ZeroMQ 方法应报错
	cOther := &Conn{id: "c2", protocol: "other"}
	if _, err := cOther.ZmqEndpoints(); err == nil {
		t.Fatal("expected protocol mismatch error")
	}
	if _, err := cOther.EmqxOverview(ctx); err == nil {
		t.Fatal("expected protocol mismatch error for overview")
	}
	if _, err := cOther.StartSubscribe(model.MqSubscribeRequest{Target: "t"}); err == nil {
		t.Fatal("expected unsupported protocol subscribe error")
	}
	cZmqNoParams := &Conn{id: "c3", protocol: "zeromq"}
	if _, err := cZmqNoParams.Publish(ctx, model.MqPublishRequest{Target: "t", Body: "x"}); err == nil {
		t.Fatal("expected zeromq publish guidance error")
	}
}

func TestZmqReqRepLoopback(t *testing.T) {
	repCtx, repCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer repCancel()
	rep := zmq4.NewRep(repCtx)
	if err := rep.Listen("tcp://127.0.0.1:0"); err != nil {
		t.Fatalf("REP listen failed: %v", err)
	}
	defer rep.Close()
	addr := rep.Addr()
	if addr == nil {
		t.Fatal("REP listener has no addr")
	}
	serverErr := make(chan error, 1)
	go func() {
		msg, err := rep.Recv()
		if err != nil {
			serverErr <- err
			return
		}
		if string(msg.Bytes()) != "ping" {
			serverErr <- errors.New("unexpected request body: " + string(msg.Bytes()))
			return
		}
		serverErr <- rep.Send(zmq4.NewMsgString("pong"))
	}()

	params := &connParams{protocol: "zeromq", host: "127.0.0.1", port: 5555, timeoutSecs: 3}
	st := &zmqState{params: params, endpoints: []model.MqZmqEndpoint{{
		Name:     "req",
		Endpoint: "tcp://" + addr.String(),
		Mode:     "req",
	}}}
	c := &Conn{id: "c", protocol: "zeromq", params: params, zmq: st, subs: map[string]*subscription{}, emit: events.NopEmitter}
	res, err := c.ZmqSend(context.Background(), model.MqZmqSendRequest{Endpoint: "req", Body: "ping", TimeoutMs: 3000})
	if err != nil {
		t.Fatalf("REQ send failed: %v", err)
	}
	if !res.OK || len(res.ReplyFrames) != 1 || res.ReplyFrames[0] != "pong" {
		t.Fatalf("send result=%+v", res)
	}
	select {
	case err := <-serverErr:
		if err != nil {
			t.Fatalf("server side error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server goroutine did not finish")
	}
}

func TestManagerTestValidationAndZeromq(t *testing.T) {
	mgr := NewManager(nil)
	res := mgr.Test(ConnectConfig{Protocol: "nope", Host: "127.0.0.1"})
	if res.OK {
		t.Fatal("expected validation failure")
	}
	if len(res.Steps) == 0 || res.Steps[0].Name != "参数校验" || res.Steps[0].OK {
		t.Fatalf("steps=%+v", res.Steps)
	}
	if res.Message == "" {
		t.Fatal("expected message")
	}
	// ZeroMQ 不建立真实连接, Test 可完整通过
	res = mgr.Test(ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Port: 5555, Extra: map[string]string{"zmqMode": "pub"}})
	if !res.OK {
		t.Fatalf("zeromq test failed: %+v", res)
	}
	if len(res.Steps) < 3 {
		t.Fatalf("zeromq steps=%+v", res.Steps)
	}
	if res.Message != "连接成功" {
		t.Fatalf("message=%s", res.Message)
	}
	// 错误协议在建立连接阶段失败(外部服务不可达)时仍返回结构化结果
	res = mgr.Test(ConnectConfig{Protocol: "kafka", Host: "127.0.0.1", Port: 1, TimeoutSecs: 1})
	if res.OK {
		t.Fatal("expected kafka connect failure to 127.0.0.1:1")
	}
	if len(res.Steps) < 2 || res.Steps[1].Name != "建立连接" || res.Steps[1].OK {
		t.Fatalf("steps=%+v", res.Steps)
	}
}

func TestManagerConnectDisconnectState(t *testing.T) {
	mgr := NewManager(nil)
	// ZeroMQ 连接无真实网络, 可用于验证 Manager 生命周期
	if err := mgr.Connect("zmq-1", ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1", Port: 5555}); err != nil {
		t.Fatal(err)
	}
	conn, err := mgr.Conn("zmq-1")
	if err != nil {
		t.Fatal(err)
	}
	eps, err := conn.ZmqEndpoints()
	if err != nil || len(eps) != 1 {
		t.Fatalf("eps=%+v err=%v", eps, err)
	}
	if err := conn.ZmqSaveEndpoint(model.MqZmqEndpoint{Name: "extra", Endpoint: "tcp://127.0.0.1:5556", Mode: "pub"}); err != nil {
		t.Fatal(err)
	}
	eps, _ = conn.ZmqEndpoints()
	if len(eps) != 2 {
		t.Fatalf("eps after save=%+v", eps)
	}
	if _, err := conn.StartSubscribe(model.MqSubscribeRequest{Target: "默认端点"}); err == nil {
		t.Fatal("expected subscribe error for PUB endpoint")
	}
	if err := mgr.Disconnect("zmq-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Conn("zmq-1"); err == nil {
		t.Fatal("expected conn gone after disconnect")
	}
	if err := mgr.Connect("", ConnectConfig{Protocol: "zeromq", Host: "127.0.0.1"}); err == nil {
		t.Fatal("expected empty id error")
	}
}

func TestStompDestinationNormalizeAndReservedHeaders(t *testing.T) {
	if got := normalizeStompDestination("demo", "queue"); got != "/queue/demo" {
		t.Fatalf("got=%s", got)
	}
	if got := normalizeStompDestination("news", "topic"); got != "/topic/news" {
		t.Fatalf("got=%s", got)
	}
	if got := normalizeStompDestination("/queue/x", "topic"); got != "/queue/x" {
		t.Fatalf("got=%s", got)
	}
	if got := normalizeStompDestination("  ", "queue"); got != "" {
		t.Fatalf("got=%q", got)
	}
	if !stompReservedHeaders["content-length"] || stompReservedHeaders["x-custom"] {
		t.Fatal("reserved headers mismatch")
	}
	if uint8FromString("5", 0) != 5 || uint8FromString("999", 1) != 1 || uint8FromString("x", 2) != 2 {
		t.Fatal("uint8FromString mismatch")
	}
}

func TestKafkaTopicNameValidation(t *testing.T) {
	for _, name := range []string{"orders", "orders.v1", "a_b-c", "A1"} {
		if err := validateKafkaTopicName(name); err != nil {
			t.Fatalf("%q should be valid: %v", name, err)
		}
	}
	for _, name := range []string{".", "..", "bad space", "bad/name", strings.Repeat("a", 250)} {
		if err := validateKafkaTopicName(name); err == nil {
			t.Fatalf("%q should be invalid", name)
		}
	}
}

func TestKafkaPartitionerUsesExplicitPartition(t *testing.T) {
	p := kafkaPartitioner{fallback: kgo.StickyKeyPartitioner(nil)}
	tp := p.ForTopic("t")
	if got := tp.Partition(&kgo.Record{Partition: -1}, 4); got < 0 || got >= 4 {
		t.Fatalf("fallback partition=%d", got)
	}
	if got := tp.Partition(&kgo.Record{Partition: 2}, 4); got != 2 {
		t.Fatalf("explicit partition=%d", got)
	}
	if got := tp.Partition(&kgo.Record{Partition: 9}, 4); got < 0 || got >= 4 {
		t.Fatalf("out of range partition fallback=%d", got)
	}
}
