package app

import (
	"encoding/json"
	"strings"
	"testing"

	"termlink/backend/model"
	"termlink/backend/mqx"
)

func newMqTestApp(t *testing.T) (*App, model.SessionConfig) {
	t.Helper()
	a, _, _ := newTestApp(t, true)
	a.mq = mqx.NewManager(nil)
	sess := model.SessionConfig{
		ID:       "mq-sess-1",
		Name:     "zmq-demo",
		Protocol: "zeromq",
		Host:     "127.0.0.1",
		Port:     5555,
		Extra:    map[string]string{"zmqMode": "pub"},
	}
	if err := a.AddSession(sess); err != nil {
		t.Fatalf("保存会话失败: %v", err)
	}
	return a, sess
}

func TestMqTestConnectionDraft(t *testing.T) {
	a, _ := newMqTestApp(t)
	// 参数校验失败
	res, err := a.MqTestConnection(model.MqConnectRequest{Protocol: "unknown", Host: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || len(res.Steps) == 0 || res.Steps[0].Name != "参数校验" {
		t.Fatalf("unexpected result: %+v", res)
	}
	// ZeroMQ 无需真实网络即可通过
	res, err = a.MqTestConnection(model.MqConnectRequest{
		Protocol: "zeromq",
		Host:     "127.0.0.1",
		Port:     5555,
		Extra:    map[string]string{"zmqMode": "pull"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK {
		t.Fatalf("zeromq test should pass: %+v", res)
	}
}

func TestMqConnectResolvesSessionAndZmqEndpointPersistence(t *testing.T) {
	a, sess := newMqTestApp(t)
	if err := a.MqConnect("mq-conn-1", sess.ID); err != nil {
		t.Fatalf("MqConnect failed: %v", err)
	}
	endpoints, err := a.MqZmqEndpoints("mq-conn-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(endpoints) != 1 || endpoints[0].Endpoint != "tcp://127.0.0.1:5555" || endpoints[0].Mode != "pub" {
		t.Fatalf("initial endpoints=%+v", endpoints)
	}
	// 新增端点并同步写回会话 Extra
	newEp := model.MqZmqEndpoint{Name: "pull-1", Endpoint: "tcp://127.0.0.1:5556", Mode: "pull", Bind: true}
	if err := a.MqZmqSaveEndpoint("mq-conn-1", sess.ID, newEp); err != nil {
		t.Fatal(err)
	}
	raw := a.store.Sessions()[0].Extra["zmqEndpoints"]
	var saved []model.MqZmqEndpoint
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		t.Fatalf("saved endpoints json=%q err=%v", raw, err)
	}
	if len(saved) != 2 || saved[1].Name != "pull-1" || !saved[1].Bind || saved[1].Mode != "pull" {
		t.Fatalf("saved endpoints=%+v", saved)
	}
	// 会话其他字段(如 zmqMode)保持不变
	if got := a.store.Sessions()[0].Extra["zmqMode"]; got != "pub" {
		t.Fatalf("zmqMode changed: %q", got)
	}
	// 重连后从会话 Extra 恢复端点
	if err := a.MqDisconnect("mq-conn-1"); err != nil {
		t.Fatal(err)
	}
	if err := a.MqConnect("mq-conn-1", sess.ID); err != nil {
		t.Fatal(err)
	}
	endpoints, err = a.MqZmqEndpoints("mq-conn-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(endpoints) != 2 {
		t.Fatalf("endpoints after reconnect=%+v", endpoints)
	}
	// 删除全部自定义端点后, 持久化结果仍保留默认端点
	if err := a.MqZmqDeleteEndpoint("mq-conn-1", sess.ID, "pull-1"); err != nil {
		t.Fatal(err)
	}
	raw = a.store.Sessions()[0].Extra["zmqEndpoints"]
	if !strings.Contains(raw, "默认端点") || strings.Contains(raw, "pull-1") {
		t.Fatalf("persisted endpoints after delete=%q", raw)
	}
	if err := a.MqDisconnect("mq-conn-1"); err != nil {
		t.Fatal(err)
	}
}

func TestMqConnectLockedMasterPasswordRejected(t *testing.T) {
	a, st, mgr := newTestApp(t, true)
	a.mq = mqx.NewManager(nil)
	sess := model.SessionConfig{ID: "mq-lock", Name: "zmq", Protocol: "zeromq", Host: "127.0.0.1", Port: 5555}
	if err := a.AddSession(sess); err != nil {
		t.Fatal(err)
	}
	_ = st
	mgr.Lock()
	if _, ok := a.store.Sessions()[0].Extra["x"]; ok {
		t.Fatal("unexpected extra")
	}
	err := a.MqConnect("mq-conn-lock", sess.ID)
	if err == nil || !strings.Contains(err.Error(), "主密码尚未解锁") {
		t.Fatalf("expected locked master password error, got %v", err)
	}
}
