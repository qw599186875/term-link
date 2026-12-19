package main

import (
	"fmt"
	"reflect"
	"testing"
)

// TestSanitizeDroppedFiles 拖入路径过滤: 去空/去重/丢弃伪协议/限制数量。
func TestSanitizeDroppedFiles(t *testing.T) {
	in := []string{
		"",
		"C:\\Users\\admin\\a.txt",
		"C:\\Users\\admin\\a.txt", // 重复
		"zip://C:/x.zip/inner.txt", // 伪协议
		"file:///C:/x.txt",         // 伪协议
		"D:\\data\\报告.pdf",
	}
	want := []string{
		"C:\\Users\\admin\\a.txt",
		"D:\\data\\报告.pdf",
	}
	got := sanitizeDroppedFiles(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sanitizeDroppedFiles() = %#v, want %#v", got, want)
	}
}

// TestSanitizeDroppedFilesLimit 单次拖入数量上限。
func TestSanitizeDroppedFilesLimit(t *testing.T) {
	in := make([]string, maxDroppedFiles+50)
	for i := range in {
		in[i] = fmt.Sprintf("C:\\f%d.txt", i)
	}
	got := sanitizeDroppedFiles(in)
	if len(got) != maxDroppedFiles {
		t.Fatalf("数量上限应为 %d, 实际 %d", maxDroppedFiles, len(got))
	}
}
