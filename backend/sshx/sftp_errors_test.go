package sshx

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

func TestSftpFriendlyErrorStatusCodes(t *testing.T) {
	tests := []struct {
		name string
		code uint32
		want string
	}{
		{"no-such-file", 2, "目标不存在"},
		{"permission", 3, "权限不足"},
		{"failure", 4, "服务器拒绝执行"},
		{"connection-lost", 7, "连接已断开"},
		{"no-connection", 6, "连接已断开"},
		{"unsupported", 8, "不支持"},
	}
	for _, c := range tests {
		err := &sftp.StatusError{Code: c.code}
		got := sftpFriendlyError(err)
		if got == nil || !strings.Contains(got.Error(), c.want) {
			t.Errorf("%s: got %v, want contains %q", c.name, got, c.want)
		}
	}
	// nil 保持 nil
	if sftpFriendlyError(nil) != nil {
		t.Error("nil 错误应返回 nil")
	}
}

func TestSftpFriendlyErrorMessages(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"open /x: permission denied", "权限不足"},
		{"The system cannot find the file specified.", "目标不存在"},
		{"mkdir /x: file exists", "目标已存在同名文件或目录"},
		{"remove /x: directory not empty", "目录非空"},
		{"open /x: read-only file system", "只读"},
		{"write /x: no space left on device", "空间不足"},
		{"read: connection lost", "连接已断开"},
	}
	for _, c := range cases {
		got := sftpFriendlyError(errors.New(c.raw))
		if got == nil || !strings.Contains(got.Error(), c.want) {
			t.Errorf("%q: got %v, want contains %q", c.raw, got, c.want)
		}
	}
	// 无法归类的错误原样保留
	raw := errors.New("some server specific failure")
	if got := sftpFriendlyError(raw); got != raw {
		t.Errorf("未知错误应原样返回, got %v", got)
	}
	// 包装链上的 StatusError 也能识别
	wrapped := fmt.Errorf("wrap: %w", &sftp.StatusError{Code: 3})
	if got := sftpFriendlyError(wrapped); !strings.Contains(got.Error(), "权限不足") {
		t.Errorf("包装错误未识别: %v", got)
	}
}

func TestRemoteCommandReason(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"chmod: changing permissions of '/x': Operation not permitted", "权限不足"},
		{"chown: changing ownership of '/x': Permission denied", "权限不足"},
		{"chmod: cannot access '/x': No such file or directory", "目标不存在"},
		{"chown: invalid user: 'nobody2'", "用户或组不存在"},
		{"rm: cannot remove '/x': Read-only file system", "只读"},
		{"custom remote failure", "custom remote failure"},
	}
	for _, c := range cases {
		got := remoteCommandReason(errors.New(c.raw))
		if !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want contains %q", c.raw, got, c.want)
		}
	}
	// 中文原因后保留原始信息便于排查
	got := remoteCommandReason(errors.New("chmod: Operation not permitted"))
	if !strings.Contains(got, "chmod: Operation not permitted") {
		t.Errorf("应保留原始 stderr: %q", got)
	}
	if remoteCommandReason(nil) != "" {
		t.Error("nil 错误原因应为空串")
	}
}
