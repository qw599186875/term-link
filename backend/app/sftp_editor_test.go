package app

import (
	"strings"
	"testing"
)

func TestLooksBinary(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"empty", nil, false},
		{"ascii", []byte("hello world\n"), false},
		{"chinese", []byte("你好, 世界\n"), false},
		{"nul", []byte("abc\x00def"), true},
		{"invalid-utf8", []byte{0xff, 0xfe, 'a'}, true},
		{"utf16le", []byte{'a', 0, 'b', 0}, true},
	}
	for _, c := range cases {
		if got := looksBinary(c.data); got != c.want {
			t.Errorf("%s: looksBinary=%v, want %v", c.name, got, c.want)
		}
	}
	// 探测窗口截断在多字节字符中间时不应误判为二进制。
	long := strings.Repeat("a", sftpTextProbeBytes-1) + "中"
	if looksBinary([]byte(long)) {
		t.Error("截断在多字节字符中间被误判为二进制")
	}
}

func TestDecodeText(t *testing.T) {
	t.Run("plain-lf", func(t *testing.T) {
		content, bom, crlf, err := decodeText([]byte("a\nb\n"))
		if err != nil || content != "a\nb\n" || bom || crlf {
			t.Fatalf("content=%q bom=%v crlf=%v err=%v", content, bom, crlf, err)
		}
	})
	t.Run("crlf", func(t *testing.T) {
		content, bom, crlf, err := decodeText([]byte("a\r\nb\r\n"))
		if err != nil || content != "a\nb\n" || bom || !crlf {
			t.Fatalf("content=%q bom=%v crlf=%v err=%v", content, bom, crlf, err)
		}
	})
	t.Run("bom-crlf", func(t *testing.T) {
		content, bom, crlf, err := decodeText([]byte(utf8BOM + "中文\r\n"))
		if err != nil || content != "中文\n" || !bom || !crlf {
			t.Fatalf("content=%q bom=%v crlf=%v err=%v", content, bom, crlf, err)
		}
	})
	t.Run("empty", func(t *testing.T) {
		content, bom, crlf, err := decodeText(nil)
		if err != nil || content != "" || bom || crlf {
			t.Fatalf("content=%q bom=%v crlf=%v err=%v", content, bom, crlf, err)
		}
	})
	t.Run("binary", func(t *testing.T) {
		if _, _, _, err := decodeText([]byte("abc\x00")); err != errSftpTextBinary {
			t.Fatalf("err=%v, want errSftpTextBinary", err)
		}
	})
	t.Run("not-utf8", func(t *testing.T) {
		if _, _, _, err := decodeText([]byte{0xc4, 0xe3, 0xba, 0xc3}); err != errSftpTextNotUTF8 {
			t.Fatalf("err=%v, want errSftpTextNotUTF8", err)
		}
	})
}

func TestEncodeTextRoundTrip(t *testing.T) {
	cases := []struct {
		name    string
		content string
		bom     bool
		crlf    bool
	}{
		{"lf", "a\nb\n", false, false},
		{"crlf", "a\nb\n", false, true},
		{"bom-crlf", "中文\nsecond\n", true, true},
		{"bom-lf", "中文\n", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := encodeText(c.content, c.bom, c.crlf)
			if c.crlf && !strings.Contains(string(raw), "\r\n") {
				t.Fatalf("CRLF 未还原: %q", raw)
			}
			if c.bom != strings.HasPrefix(string(raw), utf8BOM) {
				t.Fatalf("BOM 状态不符: %q", raw)
			}
			content, bom, crlf, err := decodeText(raw)
			if err != nil {
				t.Fatalf("decode 失败: %v", err)
			}
			if content != c.content || bom != c.bom || crlf != c.crlf {
				t.Fatalf("往返不一致: content=%q bom=%v crlf=%v", content, bom, crlf)
			}
		})
	}
	// 内容自身带 CRLF 时也应先归一再按目标风格输出, 避免出现 \r\r\n。
	raw := encodeText("a\r\nb", false, true)
	if strings.Contains(string(raw), "\r\r\n") {
		t.Fatalf("重复转换: %q", raw)
	}
}

func TestIsConflict(t *testing.T) {
	cases := []struct {
		name             string
		expectedModified string
		expectedSize     int64
		curModified      string
		curSize          int64
		want             bool
	}{
		{"no-baseline", "", 0, "2026-01-01T00:00:00Z", 10, false},
		{"same", "2026-01-01T00:00:00Z", 10, "2026-01-01T00:00:00Z", 10, false},
		{"mtime-changed", "2026-01-01T00:00:00Z", 10, "2026-01-01T00:00:01Z", 10, true},
		{"size-changed", "2026-01-01T00:00:00Z", 10, "2026-01-01T00:00:00Z", 11, true},
		{"empty-file", "2026-01-01T00:00:00Z", 0, "2026-01-01T00:00:00Z", 0, false},
	}
	for _, c := range cases {
		if got := isConflict(c.expectedModified, c.expectedSize, c.curModified, c.curSize); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
