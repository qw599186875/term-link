package sshx

import (
	"errors"
	"testing"

	"golang.org/x/crypto/ssh"
)

// TestInnermostProxy 多级代理取最内层(离目标最近)一级, 单代理回退 ProxySessionID, 无代理返回空。
func TestInnermostProxy(t *testing.T) {
	cases := []struct {
		name string
		req  ConnectRequest
		want string
	}{
		{"无代理", ConnectRequest{}, ""},
		{"单代理", ConnectRequest{ProxySessionID: "A"}, "A"},
		{"多级链取末级", ConnectRequest{ProxySessionID: "A", ProxyChain: []string{"A", "B", "C"}}, "C"},
		{"空链回退单代理", ConnectRequest{ProxySessionID: "A", ProxyChain: []string{}}, "A"},
		{"单元素链", ConnectRequest{ProxyChain: []string{"B"}}, "B"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := innermostProxy(c.req); got != c.want {
				t.Fatalf("innermostProxy() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestResolveProxyClientNoResolver 未注入 resolver 时, 未连接的代理会话给出明确错误。
func TestResolveProxyClientNoResolver(t *testing.T) {
	m := NewConnManager(nil, t.TempDir())
	_, err := m.resolveProxyClient("not-connected")
	if err == nil {
		t.Fatal("期望未连接代理会话时返回错误")
	}
	if !errors.Is(err, errProxySessionNotConnected) {
		t.Fatalf("错误信息应为跳板未连接提示, 实际: %v", err)
	}
}

// TestResolveProxyClientWithResolver 注入 resolver 后可解析未连接代理会话。
func TestResolveProxyClientWithResolver(t *testing.T) {
	m := NewConnManager(nil, t.TempDir())
	called := false
	m.SetProxyResolver(func(sessionID string) (*ssh.Client, error) {
		called = true
		if sessionID != "P" {
			t.Fatalf("resolver 收到错误的 sessionID: %s", sessionID)
		}
		return nil, errors.New("自动连接失败") // 仅验证被调用与错误上抛, 不构造真实 client
	})
	_, err := m.resolveProxyClient("P")
	if !called {
		t.Fatal("resolver 未被调用")
	}
	if err == nil || err.Error() != "自动连接失败" {
		t.Fatalf("期望 resolver 错误上抛, 实际: %v", err)
	}
}
