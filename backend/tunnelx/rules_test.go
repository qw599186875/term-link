package tunnelx

import (
	"strings"
	"testing"

	"termlink/backend/model"
)

func testRule(scope, action string, order uint32) model.ProxyRule {
	return model.ProxyRule{Scope: scope, Action: action, SortOrder: order}
}

func mustCompile(t *testing.T, def string, rules ...model.ProxyRule) *ruleSet {
	t.Helper()
	rs, errs := compileRules(rules, def)
	if len(errs) > 0 {
		t.Fatalf("unexpected compile errors: %v", errs)
	}
	return rs
}

func TestMatchActionUserScopeExamples(t *testing.T) {
	rs := mustCompile(t, "proxy",
		testRule("10.0.2.1:10022;192.168.1.1;192.168.5.0/24;192.168.5.6:{1-56,18080}", "direct", 1))

	cases := []struct {
		host string
		port uint16
		want string
	}{
		{"10.0.2.1", 10022, "direct"},
		{"10.0.2.1", 10023, "proxy"},
		{"192.168.1.1", 80, "direct"},
		{"192.168.1.1", 65535, "direct"},
		{"192.168.5.99", 443, "direct"},
		{"192.168.5.6", 1, "direct"},
		// /24 段覆盖整个 192.168.5.0/24 的所有端口, 因此端口集合段在它之后不再影响结果。
		{"192.168.5.6", 57, "direct"},
		{"192.168.6.6", 80, "proxy"},
	}
	for _, c := range cases {
		if got, _, _ := matchAction(rs, c.host, c.port); got != c.want {
			t.Errorf("match(%s:%d) = %q, want %q", c.host, c.port, got, c.want)
		}
	}
}

func TestMatchActionPortSetBoundaries(t *testing.T) {
	rs := mustCompile(t, "proxy", testRule("192.168.5.6:{1-56,18080}", "direct", 1))

	cases := []struct {
		port uint16
		want string
	}{
		{1, "direct"},
		{56, "direct"},
		{57, "proxy"},
		{18079, "proxy"},
		{18080, "direct"},
		{18081, "proxy"},
	}
	for _, c := range cases {
		if got, _, _ := matchAction(rs, "192.168.5.6", c.port); got != c.want {
			t.Errorf("match(192.168.5.6:%d) = %q, want %q", c.port, got, c.want)
		}
	}
	if got, _, _ := matchAction(rs, "192.168.5.7", 1); got != "proxy" {
		t.Errorf("端口集合不应影响其他 host, got %q", got)
	}
}

func TestMatchActionWildcardAndCIDR(t *testing.T) {
	rs := mustCompile(t, "proxy",
		testRule("*.corp", "proxy", 1),
		testRule("192.168.*", "direct", 2),
		testRule("10.0.0.0/8", "direct", 3))

	cases := []struct {
		host string
		want string
	}{
		{"a.corp", "proxy"},
		{"a.b.corp", "proxy"},
		{"corp", "proxy"},         // 不命中 *.corp, 落到默认 proxy
		{"192.168.1.9", "direct"}, // 通配
		{"10.1.2.3", "direct"},    // CIDR
		{"11.1.2.3", "proxy"},
		{"10.0.0.1.corp", "proxy"}, // 域名不做本地解析, 不命中 CIDR
	}
	for _, c := range cases {
		if got, _, _ := matchAction(rs, c.host, 80); got != c.want {
			t.Errorf("match(%s) = %q, want %q", c.host, got, c.want)
		}
	}
}

func TestMatchActionSortOrderAndStability(t *testing.T) {
	// SortOrder 小的先命中: 宽范围会吃掉后面的精确规则。
	rs := mustCompile(t, "direct",
		testRule("10.0.0.0/8", "proxy", 1),
		testRule("10.1.1.1", "direct", 2))
	if got, _, _ := matchAction(rs, "10.1.1.1", 22); got != "proxy" {
		t.Fatalf("宽范围应先命中, got %q", got)
	}

	// 数组顺序与 SortOrder 不一致时, 以 SortOrder 为准。
	rs = mustCompile(t, "direct",
		testRule("10.1.1.1", "direct", 3),
		testRule("10.0.0.0/8", "proxy", 1))
	if got, _, _ := matchAction(rs, "10.1.1.1", 22); got != "proxy" {
		t.Fatalf("应按 SortOrder 排序, got %q", got)
	}

	// 同 SortOrder 保持数组顺序。
	rs = mustCompile(t, "proxy",
		testRule("10.0.0.5", "direct", 0),
		testRule("10.0.0.0/8", "proxy", 0))
	if got, _, _ := matchAction(rs, "10.0.0.5", 22); got != "direct" {
		t.Fatalf("同序应保持数组顺序, got %q", got)
	}
}

func TestMatchActionDefault(t *testing.T) {
	if got, _, _ := matchAction(nil, "1.2.3.4", 80); got != "proxy" {
		t.Fatalf("nil ruleSet 应回落 proxy, got %q", got)
	}
	if got, _, _ := matchAction(mustCompile(t, "direct"), "1.2.3.4", 80); got != "direct" {
		t.Fatalf("空规则应走默认 direct, got %q", got)
	}
	if got, _, _ := matchAction(mustCompile(t, ""), "1.2.3.4", 80); got != "proxy" {
		t.Fatalf("空默认动作应回落 proxy, got %q", got)
	}
	if got, _, _ := matchAction(mustCompile(t, "block"), "1.2.3.4", 80); got != "proxy" {
		t.Fatalf("非法默认动作应回落 proxy, got %q", got)
	}
}

func TestMatchActionLegacyFields(t *testing.T) {
	rs := mustCompile(t, "proxy", model.ProxyRule{
		TargetHost: "10.0.0.5",
		TargetPort: 22,
		Action:     "direct",
	})
	if got, _, _ := matchAction(rs, "10.0.0.5", 22); got != "direct" {
		t.Fatalf("旧字段 targetHost:targetPort 应命中, got %q", got)
	}
	if got, _, _ := matchAction(rs, "10.0.0.5", 23); got != "proxy" {
		t.Fatalf("旧字段端口不匹配应走默认, got %q", got)
	}

	rs = mustCompile(t, "proxy", model.ProxyRule{TargetHost: "*.lan", Action: "direct"})
	if got, _, _ := matchAction(rs, "host.lan", 2222); got != "direct" {
		t.Fatalf("旧字段无端口应表示所有端口, got %q", got)
	}
}

func TestMatchActionIPv6(t *testing.T) {
	rs := mustCompile(t, "proxy",
		testRule("[::1]:22", "direct", 1),
		testRule("fe80::1", "direct", 2))

	if got, _, _ := matchAction(rs, "::1", 22); got != "direct" {
		t.Fatalf("IPv6 带端口应命中, got %q", got)
	}
	if got, _, _ := matchAction(rs, "::1", 23); got != "proxy" {
		t.Fatalf("IPv6 端口不匹配应走默认, got %q", got)
	}
	if got, _, _ := matchAction(rs, "fe80::1", 8080); got != "direct" {
		t.Fatalf("IPv6 无端口应命中所有端口, got %q", got)
	}
}

func TestMatchActionAnyHostWithPort(t *testing.T) {
	rs := mustCompile(t, "proxy", testRule("*:22", "direct", 1))
	if got, _, _ := matchAction(rs, "example.com", 22); got != "direct" {
		t.Fatalf("任意 host + 端口应命中, got %q", got)
	}
	if got, _, _ := matchAction(rs, "example.com", 23); got != "proxy" {
		t.Fatalf("端口不匹配应走默认, got %q", got)
	}
}

func TestScopeToleratesBlankSegments(t *testing.T) {
	rs := mustCompile(t, "proxy", testRule("10.0.0.1;;\n 10.0.0.2 ; ", "direct", 1))
	for _, host := range []string{"10.0.0.1", "10.0.0.2"} {
		if got, _, _ := matchAction(rs, host, 80); got != "direct" {
			t.Errorf("match(%s) = %q, want direct", host, got)
		}
	}
}

func TestMergePortRanges(t *testing.T) {
	out := mergePortRanges([]portRange{{18080, 18080}, {1, 56}, {2, 3}, {57, 60}})
	want := []portRange{{1, 60}, {18080, 18080}}
	if len(out) != len(want) {
		t.Fatalf("merged = %v, want %v", out, want)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("merged = %v, want %v", out, want)
		}
	}
}

func TestWildcardMatch(t *testing.T) {
	cases := []struct {
		pattern string
		s       string
		want    bool
	}{
		{"*", "", true},
		{"*", "abc", true},
		{"*.corp", "a.corp", true},
		{"*.corp", "a.b.corp", true},
		{"*.corp", "corp", false},
		{"192.168.*", "192.168.1.1", true},
		{"192.168.*", "192.169.1.1", false},
		{"a*b", "axxb", true},
		{"a*b", "axxbc", false},
		{"a*b*", "axxbc", true},
	}
	for _, c := range cases {
		if got := wildcardMatch(c.pattern, c.s); got != c.want {
			t.Errorf("wildcardMatch(%q, %q) = %v, want %v", c.pattern, c.s, got, c.want)
		}
	}
}

func TestValidateRulesRejectsBadInput(t *testing.T) {
	cases := []struct {
		name string
		rule model.ProxyRule
		want string
	}{
		{"端口 0", model.ProxyRule{Scope: "10.0.2.1:0", Action: "direct"}, "端口"},
		{"端口越界", model.ProxyRule{Scope: "10.0.2.1:70000", Action: "direct"}, "超出 1-65535"},
		{"区间缺右值", model.ProxyRule{Scope: "10.0.2.1:1-", Action: "direct"}, "不是数字"},
		{"空集合", model.ProxyRule{Scope: "10.0.2.1:{}", Action: "direct"}, "端口集合为空"},
		{"区间倒置", model.ProxyRule{Scope: "10.0.2.1:{56-1}", Action: "direct"}, "无效"},
		{"CIDR 越界", model.ProxyRule{Scope: "10.0.0.0/33", Action: "direct"}, "CIDR"},
		{"IPv6 缺括号", model.ProxyRule{Scope: "[::1", Action: "direct"}, "缺少 ]"},
		{"IPv6 空端口", model.ProxyRule{Scope: "[::1]:", Action: "direct"}, "] 之后"},
		{"IPv6 未加括号", model.ProxyRule{Scope: "gg::1", Action: "direct"}, "IPv6"},
		{"空范围", model.ProxyRule{Scope: " ;; ", Action: "direct"}, "空白"},
		{"非法动作", model.ProxyRule{Scope: "10.0.0.1", Action: "block"}, "动作"},
	}
	for _, c := range cases {
		err := ValidateRules([]model.ProxyRule{c.rule})
		if err == nil {
			t.Errorf("%s: 期望报错", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: 错误信息 %q 不含 %q", c.name, err.Error(), c.want)
		}
	}
}

func TestValidateRulesAcceptsValidScopes(t *testing.T) {
	rules := []model.ProxyRule{
		{Scope: "10.0.2.1:10022", Action: "direct"},
		{Scope: "192.168.5.6:{1-56,18080}", Action: "direct"},
		{Scope: "*.corp;192.168.*", Action: "proxy"},
		{Scope: "*:22", Action: "direct"},
		{Scope: "[::1]:22", Action: "direct"},
		{Scope: "fe80::1", Action: "direct"},
		{Scope: "10.0.0.0/8", Action: "proxy"},
		{Scope: "10.0.0.1", Action: ""},
	}
	if err := ValidateRules(rules); err != nil {
		t.Fatalf("合法范围不应报错: %v", err)
	}
}

func TestCompileRulesSkipsInvalidRule(t *testing.T) {
	rs, errs := compileRules([]model.ProxyRule{
		{Scope: "bad:0", Action: "direct", SortOrder: 1},
		{Scope: "10.0.0.1", Action: "direct", SortOrder: 2},
	}, "proxy")
	if len(errs) != 1 {
		t.Fatalf("期望 1 条错误, got %v", errs)
	}
	if len(rs.rules) != 1 {
		t.Fatalf("非法规则应被跳过, got %d", len(rs.rules))
	}
	if got, _, _ := matchAction(rs, "10.0.0.1", 80); got != "direct" {
		t.Fatalf("合法规则仍应生效, got %q", got)
	}
}
