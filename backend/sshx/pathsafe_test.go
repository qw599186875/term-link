package sshx

import "testing"

// TestShellQuote 覆盖空格、引号、分号、$ 等特殊字符的单引号转义。
func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"/tmp/a b":          `'/tmp/a b'`,
		"/tmp/it's.log":     `'/tmp/it'\''s.log'`,
		"/tmp/$HOME;rm -rf": `'/tmp/$HOME;rm -rf'`,
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Fatalf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestValidateRemotePath 覆盖绝对路径、尾斜杠、相对路径、换行与 .. 片段。
func TestValidateRemotePath(t *testing.T) {
	ok := []struct{ in, want string }{
		{"/tmp/demo", "/tmp/demo"},
		{"/tmp/demo/", "/tmp/demo"},
		{"/", "/"},
		{"/a//b/../c", "/a/c"},
	}
	for _, c := range ok {
		got, err := validateRemotePath(c.in)
		if err != nil || got != c.want {
			t.Fatalf("validateRemotePath(%q) = %q,%v want %q", c.in, got, err, c.want)
		}
	}
	bad := []string{"", "   ", "tmp/demo", "/tmp/a\nrm -rf /", "/tmp/\x00x"}
	for _, in := range bad {
		if _, err := validateRemotePath(in); err == nil {
			t.Fatalf("validateRemotePath(%q) 期望报错", in)
		}
	}
}

// TestProtectedRootPath 系统一级目录与根目录必须受保护。
func TestProtectedRootPath(t *testing.T) {
	for _, p := range []string{"/", "/etc", "/etc/", "/usr", "/var", "/proc", "/root", "/bin"} {
		if !isProtectedRootPath(p) {
			t.Fatalf("%q 应受保护", p)
		}
	}
	for _, p := range []string{"/etc/nginx/nginx.conf", "/data", "/opt/app", "/home/user/file"} {
		if isProtectedRootPath(p) {
			t.Fatalf("%q 不应被视为受保护一级目录", p)
		}
	}
}

// TestFirstLevelName 仅一级目录返回名称。
func TestFirstLevelName(t *testing.T) {
	if got := firstLevelName("/data"); got != "data" {
		t.Fatalf("firstLevelName(/data) = %q", got)
	}
	for _, p := range []string{"/", "/data/app", "/home/user"} {
		if got := firstLevelName(p); got != "" {
			t.Fatalf("firstLevelName(%q) = %q, want empty", p, got)
		}
	}
}

// TestModeAndOwnership 校验八进制与用户/组字符集。
func TestModeAndOwnership(t *testing.T) {
	for _, m := range []string{"755", "0644", "4755"} {
		if !validOctalMode(m) {
			t.Fatalf("%q 应为合法模式", m)
		}
	}
	for _, m := range []string{"75", "888", "75a", ""} {
		if validOctalMode(m) {
			t.Fatalf("%q 应为非法模式", m)
		}
	}
	for _, v := range []string{"root", "www-data", "1000", "user.name", "a_b@c"} {
		if err := validateOwnershipToken(v, "用户"); err != nil {
			t.Fatalf("%q 应为合法用户/组: %v", v, err)
		}
	}
	for _, v := range []string{"root;rm -rf /", "a b", "用户", "$(id)"} {
		if err := validateOwnershipToken(v, "用户"); err == nil {
			t.Fatalf("%q 应被拒绝", v)
		}
	}
}
