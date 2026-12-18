package app

import "testing"

// TestParseUIDOutput 校验 `id -u` 输出解析:
// 远端 shell 启动脚本噪声(如 nvm 提示)会被 CombinedOutput 合并到输出前面, 必须以最后一个纯数字行为准,
// 避免 root(0) 被噪声污染后误判为非 root 而提示权限不足。
func TestParseUIDOutput(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want int
		ok   bool
	}{
		{"stdout 0", "0\n", 0, true},
		{"噪声前缀 + 0", "N/A: version \"N/A -> N/A\" is not yet installed.\nYou need to run \"nvm install N/A\" to install it before using it.\n0\n", 0, true},
		{"普通用户 1000", "1000\n", 1000, true},
		{"噪声 + 1000", "some shell noise\n1000\n", 1000, true},
		{"空输出", "", 0, false},
		{"只有噪声", "some shell noise\n", 0, false},
		{"尾部空行噪声", "1000\n \n\n", 1000, true},
	}
	for _, c := range cases {
		got, ok := parseUIDOutput(c.out)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%s: parseUIDOutput(%q) = (%d,%v), want (%d,%v)", c.name, c.out, got, ok, c.want, c.ok)
		}
	}
}
