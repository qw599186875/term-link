package model

import (
	"regexp"
	"testing"
)

// TestDefaultTerminalHighlightsRegexp 内置高亮规则必须是合法正则, 且能命中常见复合类名/中文提示。
func TestDefaultTerminalHighlightsRegexp(t *testing.T) {
	rules := DefaultTerminalHighlights()
	if len(rules) == 0 {
		t.Fatal("内置高亮规则不应为空")
	}
	compiled := make(map[string]*regexp.Regexp, len(rules))
	ids := make(map[string]bool, len(rules))
	for _, r := range rules {
		if ids[r.ID] {
			t.Fatalf("内置高亮规则 ID 重复: %s", r.ID)
		}
		ids[r.ID] = true
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			t.Fatalf("内置规则 %s 正则非法: %v", r.ID, err)
		}
		compiled[r.ID] = re
		if !r.Enabled {
			t.Fatalf("内置规则 %s 默认应启用", r.ID)
		}
	}

	// RuntimeException 这类复合类名没有词边界, 必须能命中。
	if !compiled["builtin-error"].MatchString("Caused by: java.lang.RuntimeException: 用户已锁定") {
		t.Fatal("builtin-error 应命中 RuntimeException")
	}
	if !compiled["builtin-error"].MatchString("用户已锁定，请联系管理员！") {
		t.Fatal("builtin-error 应命中中文错误提示")
	}
	if !compiled["builtin-credential"].MatchString("username=root password=123 pwd=/tmp") {
		t.Fatal("builtin-credential 应命中账号/密码键名")
	}
	if !compiled["builtin-url"].MatchString("jdbc:mysql://10.0.0.1:3306/db") {
		t.Fatal("builtin-url 应命中 jdbc 连接串")
	}
	if !compiled["builtin-ip"].MatchString("10.0.0.1:3306") {
		t.Fatal("builtin-ip 应命中带端口的 IP")
	}
	if !compiled["builtin-success"].MatchString("success") {
		t.Fatal("builtin-success 应命中 success")
	}
}
