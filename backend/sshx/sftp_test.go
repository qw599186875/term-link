package sshx

import "testing"

// TestResolveLinkTarget 覆盖 SFTP 软链接目标的绝对/相对/多级回退解析。
func TestResolveLinkTarget(t *testing.T) {
	cases := []struct {
		name       string
		remotePath string
		target     string
		want       string
	}{
		{"绝对路径", "/var/log/app.log", "/data/app.log", "/data/app.log"},
		{"同级文件", "/etc/nginx/nginx.conf", "nginx.conf.bak", "/etc/nginx/nginx.conf.bak"},
		{"父级目录", "/usr/local/bin/python", "../../bin/python3", "/usr/bin/python3"},
		{"相对目录加尾斜杠", "/opt/app/current", "../releases/v1.2/", "/opt/releases/v1.2"},
		{"目标为根", "/tmp/rootlink", "/", "/"},
		{"重复斜杠与点", "/a/b/c", "./../../x//y", "/x/y"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveLinkTarget(c.remotePath, c.target); got != c.want {
				t.Fatalf("resolveLinkTarget(%q, %q) = %q, want %q", c.remotePath, c.target, got, c.want)
			}
		})
	}
}
