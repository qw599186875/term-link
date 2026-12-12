package sshx

import (
	"testing"
	"time"
)

// TestAuthMethodsRejectsMissingCredential 凭据缺失时必须报错, 不能退化成空认证列表。
func TestAuthMethodsRejectsMissingCredential(t *testing.T) {
	m := &ConnManager{}
	cases := []ConnectRequest{
		{AuthMethod: "password", Password: "   "},
		{AuthMethod: ""},
		{AuthMethod: "publickey", PrivateKey: "not-a-key"},
	}
	for _, req := range cases {
		if _, err := m.authMethodsWith(req, func(_, _ string, _ []string, _ []bool) ([]string, error) {
			return nil, nil
		}); err == nil {
			t.Fatalf("authMethod=%q 缺少凭据时应返回错误", req.AuthMethod)
		}
	}
}

// TestAuthMethodsPasswordOK 有密码时应同时提供 password 与 keyboard-interactive(兼容堡垒机)。
func TestAuthMethodsPasswordOK(t *testing.T) {
	m := &ConnManager{}
	auth, err := m.authMethodsWith(ConnectRequest{AuthMethod: "password", Password: "secret"}, nil)
	if err != nil {
		t.Fatalf("有密码时不应报错: %v", err)
	}
	if len(auth) != 2 {
		t.Fatalf("期望 2 种认证方式, 实际 %d", len(auth))
	}
}

// TestSuPromptWatch 只识别带冒号的密码提示, 普通文本不触发。
func TestSuPromptWatch(t *testing.T) {
	h := &ConnHandle{}
	w := h.expectSuPrompt()
	defer h.stopSuPrompt()

	h.notifyOutput([]byte("last login: password field changed\n"))
	select {
	case <-w.prompt:
		t.Fatal("普通文本不应触发密码提示")
	case <-time.After(50 * time.Millisecond):
	}

	h.notifyOutput([]byte("Password:"))
	select {
	case <-w.prompt:
	case <-time.After(time.Second):
		t.Fatal("Password: 应触发密码提示")
	}
}

// TestSuPromptWatchFailure 认证失败文案应走失败通道。
func TestSuPromptWatchFailure(t *testing.T) {
	h := &ConnHandle{}
	w := h.expectSuPrompt()
	defer h.stopSuPrompt()

	h.notifyOutput([]byte("su: Authentication failure\r\n"))
	select {
	case <-w.fail:
	case <-time.After(time.Second):
		t.Fatal("Authentication failure 应触发失败信号")
	}
}
