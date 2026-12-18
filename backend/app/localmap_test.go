package app

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLocalPathCheck 校验本机路径探测: 目录/文件/不存在/空路径 四类结果。
func TestLocalPathCheck(t *testing.T) {
	a := &App{}
	dir := t.TempDir()
	file := filepath.Join(dir, "demo.txt")
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatalf("准备测试文件失败: %v", err)
	}

	di := a.LocalPathCheck(dir)
	if !di.Exists || di.Kind != "dir" || di.Name != filepath.Base(dir) {
		t.Fatalf("目录探测结果异常: %+v", di)
	}
	fi := a.LocalPathCheck(file)
	if !fi.Exists || fi.Kind != "file" || fi.Name != "demo.txt" {
		t.Fatalf("文件探测结果异常: %+v", fi)
	}
	mi := a.LocalPathCheck(filepath.Join(dir, "not-exist"))
	if mi.Exists || mi.Kind != "" || mi.Error != "路径不存在" {
		t.Fatalf("不存在路径应标记路径不存在: %+v", mi)
	}
	ei := a.LocalPathCheck("   ")
	if ei.Exists || ei.Error == "" {
		t.Fatalf("空路径应返回错误提示: %+v", ei)
	}
}
