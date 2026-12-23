package browserx

import (
	"strings"
	"testing"
)

// TestSanitizeProfileName 验证会话 id 转为安全目录名。
func TestSanitizeProfileName(t *testing.T) {
	cases := map[string]string{
		"abc-123_X":              "abc-123_X",
		"a/b\\c:d":               "a_b_c_d",
		"":                       "default",
		strings.Repeat("z", 100): strings.Repeat("z", 80),
	}
	for in, want := range cases {
		if got := sanitizeProfileName(in); got != want {
			t.Fatalf("sanitizeProfileName(%q) = %q, want %q", in, got, want)
		}
	}
}
