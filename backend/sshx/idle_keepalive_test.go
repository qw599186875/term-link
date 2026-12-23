package sshx

import (
	"testing"
	"time"
)

// TestIdleThresholdReached 空闲保活判定: 零值不触发, 达到/超过 5 分钟才触发。
func TestIdleThresholdReached(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	after := 5 * time.Minute
	cases := []struct {
		name string
		last time.Time
		want bool
	}{
		{name: "未初始化不触发", last: time.Time{}, want: false},
		{name: "刚有活动不触发", last: now.Add(-time.Second), want: false},
		{name: "未到 5 分钟不触发", last: now.Add(-after + time.Second), want: false},
		{name: "正好 5 分钟触发", last: now.Add(-after), want: true},
		{name: "超过 5 分钟触发", last: now.Add(-after - time.Minute), want: true},
	}
	for _, c := range cases {
		if got := idleThresholdReached(c.last, now, after); got != c.want {
			t.Fatalf("%s: idleThresholdReached=%v, 期望 %v", c.name, got, c.want)
		}
	}
}

// TestIdleKeepAliveTouchActivity 交互活动后重新计时, 不再满足空闲条件。
func TestIdleKeepAliveTouchActivity(t *testing.T) {
	h := &ConnHandle{lastActivity: time.Now().Add(-idleKeepAliveAfter - time.Minute)}
	if !h.idleKeepAliveDue(time.Now()) {
		t.Fatal("超过空闲时长应判定为空闲")
	}
	h.touchActivity()
	if h.idleKeepAliveDue(time.Now()) {
		t.Fatal("touchActivity 后不应再判定为空闲")
	}
}

// TestStartKeepAliveIdleOnly 仅开启空闲保活(未开启常规保活)时也会启动保活协程并记录活动时间。
func TestStartKeepAliveIdleOnly(t *testing.T) {
	m := &ConnManager{conns: make(map[string]*ConnHandle)}
	h := &ConnHandle{id: "c1", done: make(chan struct{}), manager: m}
	m.startKeepAlive(h, ConnectRequest{KeepAliveSecs: 0, KeepAliveIdle: true})
	h.mu.Lock()
	stopCh := h.keepAliveStop
	idleOn := h.keepAliveIdle
	last := h.lastActivity
	h.mu.Unlock()
	if stopCh == nil {
		t.Fatal("开启空闲保活后应创建 keepAliveStop")
	}
	if !idleOn {
		t.Fatal("应记录空闲保活已开启")
	}
	if last.IsZero() {
		t.Fatal("启动保活时应初始化最近活动时间")
	}
	// 断线收尾统一关闭保活协程并清理 stop 信号
	m.handleDisconnected(h, "测试断开")
	select {
	case <-stopCh:
	default:
		t.Fatal("断开后 keepAliveStop 应被关闭")
	}
	h.mu.Lock()
	after := h.keepAliveStop
	h.mu.Unlock()
	if after != nil {
		t.Fatal("断开后应清空 keepAliveStop")
	}
}

// TestStartKeepAliveDisabled 常规保活与空闲保活都关闭时不启动 goroutine。
func TestStartKeepAliveDisabled(t *testing.T) {
	m := &ConnManager{conns: make(map[string]*ConnHandle)}
	h := &ConnHandle{id: "c2", done: make(chan struct{}), manager: m}
	m.startKeepAlive(h, ConnectRequest{KeepAliveSecs: 0, KeepAliveIdle: false})
	h.mu.Lock()
	stopCh := h.keepAliveStop
	h.mu.Unlock()
	if stopCh != nil {
		t.Fatal("两种保活都关闭时不应启动保活协程")
	}
}

// TestSendIdleCatWithoutClient 未建立底层客户端时空闲 cat 直接返回, 不 panic。
func TestSendIdleCatWithoutClient(t *testing.T) {
	h := &ConnHandle{id: "c3", done: make(chan struct{})}
	sendIdleCat(h)
}
