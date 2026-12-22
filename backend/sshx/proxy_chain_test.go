package sshx

import (
	"context"
	"errors"
	"strings"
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

// TestProxyChainOf 有效代理链: 多级链优先并过滤空项, 空链回退单代理。
func TestProxyChainOf(t *testing.T) {
	cases := []struct {
		name string
		req  ConnectRequest
		want string
	}{
		{"无代理", ConnectRequest{}, ""},
		{"单代理", ConnectRequest{ProxySessionID: "A"}, "A"},
		{"多级链", ConnectRequest{ProxySessionID: "A", ProxyChain: []string{"A", "B", "C"}}, "A → B → C"},
		{"空链回退单代理", ConnectRequest{ProxySessionID: "A", ProxyChain: []string{}}, "A"},
		{"过滤空项", ConnectRequest{ProxyChain: []string{"", "B", " "}}, "B"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := strings.Join(ProxyChainOf(c.req), " → "); got != c.want {
				t.Fatalf("ProxyChainOf() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestValidateProxyChain 校验自身、重复项与循环引用, 合法链应通过。
func TestValidateProxyChain(t *testing.T) {
	// 引用图: T 自身为当前会话; A -> B; B -> A 构成循环; C 正常。
	upstream := map[string][]string{
		"A": {"B"},
		"B": {"A"},
		"C": {},
	}
	lookup := func(id string) []string { return upstream[id] }

	cases := []struct {
		name    string
		selfID  string
		chain   []string
		wantErr string
	}{
		{"合法多级链", "T", []string{"C"}, ""},
		{"合法链含多个外部会话", "T", []string{"C", "D"}, ""},
		{"禁止自身", "T", []string{"C", "T"}, "不能包含当前会话自身"},
		{"禁止重复项", "T", []string{"C", "C"}, "存在重复项"},
		{"链内循环 A→B→A", "T", []string{"A"}, "循环引用"},
		{"经其他会话回到自身", "T", []string{"T"}, "不能包含当前会话自身"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateProxyChain(c.selfID, c.chain, lookup)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("期望校验通过, 实际: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("期望错误包含 %q, 实际: %v", c.wantErr, err)
			}
		})
	}

	// 其他会话引用当前会话时, 当前会话再把该会话设为代理会构成循环。
	err := ValidateProxyChain("T", []string{"X"}, func(id string) []string {
		if id == "X" {
			return []string{"T"}
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "循环引用") || !strings.Contains(err.Error(), "T → X → T") {
		t.Fatalf("期望检测到 T → X → T 循环, 实际: %v", err)
	}
}

// TestTestConnectionUsesInnermostProxyChain 测试连接应使用最内层代理并经 resolver 自动连接,
// 而不是仅查已连接的 ProxySessionID。
func TestTestConnectionUsesInnermostProxyChain(t *testing.T) {
	m := NewConnManager(nil, t.TempDir())
	var called []string
	m.SetProxyResolver(func(sessionID string) (*ssh.Client, error) {
		called = append(called, sessionID)
		return nil, errors.New("后台自动连接失败")
	})
	rep, err := m.TestConnection(ConnectRequest{
		Host: "10.0.0.1", Port: 22,
		ProxySessionID: "A", ProxyChain: []string{"A", "B", "C"},
	})
	if err != nil {
		t.Fatalf("TestConnection 不应返回错误: %v", err)
	}
	if len(called) != 1 || called[0] != "C" {
		t.Fatalf("resolver 应仅按最内层代理 C 调用一次, 实际: %v", called)
	}
	if rep.OK {
		t.Fatal("代理不可用时测试连接应判定失败")
	}
	if len(rep.Steps) == 0 || !strings.Contains(rep.Steps[0].Detail, "C") ||
		!strings.Contains(rep.Steps[0].Detail, "代理会话") {
		t.Fatalf("首步应说明代理会话 C 不可用, 实际: %+v", rep.Steps)
	}
}

// TestTestConnectionUsesResolverForSingleProxy 单代理旧字段同样经 resolver 解析, 支持自动后台连接。
func TestTestConnectionUsesResolverForSingleProxy(t *testing.T) {
	m := NewConnManager(nil, t.TempDir())
	var called []string
	m.SetProxyResolver(func(sessionID string) (*ssh.Client, error) {
		called = append(called, sessionID)
		return nil, errors.New("自动连接失败")
	})
	rep, err := m.TestConnection(ConnectRequest{Host: "10.0.0.1", Port: 22, ProxySessionID: "P"})
	if err != nil {
		t.Fatalf("TestConnection 不应返回错误: %v", err)
	}
	if len(called) != 1 || called[0] != "P" {
		t.Fatalf("resolver 应按单代理 P 调用一次, 实际: %v", called)
	}
	if rep.OK {
		t.Fatal("代理不可用时测试连接应判定失败")
	}
}

// TestTestConnectionProxyNoResolver 未注入 resolver 且代理未连接时给出明确提示。
func TestTestConnectionProxyNoResolver(t *testing.T) {
	m := NewConnManager(nil, t.TempDir())
	rep, err := m.TestConnection(ConnectRequest{Host: "10.0.0.1", Port: 22, ProxySessionID: "A"})
	if err != nil {
		t.Fatalf("TestConnection 不应返回错误: %v", err)
	}
	if rep.OK || len(rep.Steps) == 0 {
		t.Fatalf("应返回失败报告, 实际: %+v", rep)
	}
	if !strings.Contains(rep.Steps[0].Name, "跳板会话") {
		t.Fatalf("首步名称应为跳板会话, 实际: %+v", rep.Steps[0])
	}
}

// TestDialBackgroundUsesInnermostProxy 后台拨号(隧道/代理自动连接)多级链时同样只解析最内层代理。
func TestDialBackgroundUsesInnermostProxy(t *testing.T) {
	m := NewConnManager(nil, t.TempDir())
	var called []string
	m.SetProxyResolver(func(sessionID string) (*ssh.Client, error) {
		called = append(called, sessionID)
		return nil, errors.New("自动连接失败")
	})
	_, err := m.DialBackground(context.Background(), ConnectRequest{
		Host: "10.0.0.1", Port: 22, Username: "u", AuthMethod: "password", Password: "p",
		ProxySessionID: "A", ProxyChain: []string{"A", "B", "C"},
	})
	if err == nil {
		t.Fatal("期望 resolver 错误上抛")
	}
	if len(called) != 1 || called[0] != "C" {
		t.Fatalf("resolver 应仅按最内层代理 C 调用一次, 实际: %v", called)
	}
}
