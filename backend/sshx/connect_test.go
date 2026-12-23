package sshx

import (
	"errors"
	"testing"
	"time"

	"termlink/backend/events"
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

// TestSudoOutputWatch sudo 密码提示与各类失败文案识别。
func TestSudoOutputWatch(t *testing.T) {
	h := &ConnHandle{}
	w := h.expectSuPrompt()
	defer h.stopSuPrompt()

	h.notifyOutput([]byte("[sudo] password: "))
	select {
	case <-w.prompt:
	case <-time.After(time.Second):
		t.Fatal("[sudo] password: 应触发密码提示")
	}

	failCases := []string{
		"Sorry, try again.\r\n",
		"sudo: a password is required\r\n",
		"sudo: 1 incorrect password attempt\r\n",
		"user is not in the sudoers file.  This incident will be reported.\r\n",
	}
	for _, text := range failCases {
		h.notifyOutput([]byte(text))
		select {
		case <-w.fail:
		case <-time.After(time.Second):
			t.Fatalf("%q 应触发提权失败信号", text)
		}
	}
}

// TestAuthFailureReason 认证失败分类: 仅认证相关错误标记 authFailed, 网络错误不标记。
func TestAuthFailureReason(t *testing.T) {
	authCases := []error{
		errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password], no supported methods remain"),
		errors.New("未配置登录密码: 请在连接时输入"),
		errors.New("私钥不可用: ssh: no key found"),
		errors.New("未配置登录凭据: 请在连接时输入密码"),
	}
	for _, err := range authCases {
		if authFailureReason(err) == "" {
			t.Fatalf("认证错误 %q 应被识别为认证失败", err)
		}
	}
	netCases := []error{
		errors.New("dial tcp 10.0.0.1:22: connectex: No connection could be made"),
		errors.New("i/o timeout"),
		nil,
	}
	for _, err := range netCases {
		if authFailureReason(err) != "" {
			t.Fatalf("非认证错误 %v 不应被识别为认证失败", err)
		}
	}
}

// TestEmitProgressAndConnectError 验证进度事件字段与认证失败错误事件的 authFailed 标记。
func TestEmitProgressAndConnectError(t *testing.T) {
	type record struct {
		name string
		data any
	}
	var got []record
	m := &ConnManager{emitter: events.Func(func(name string, data any) {
		got = append(got, record{name: name, data: data})
	})}
	h := &ConnHandle{id: "conn-1", sessionID: "sess-1"}

	m.emitProgress(h, "tcp", "建立 TCP 连接 1.2.3.4:22 …", true)
	if len(got) != 1 || got[0].name != events.SshProgress {
		t.Fatalf("应推送 ssh-progress 事件, 实际 %+v", got)
	}
	pp, ok := got[0].data.(events.SshProgressPayload)
	if !ok || pp.ConnectionID != "conn-1" || pp.SessionID != "sess-1" || pp.Stage != "tcp" || !pp.OK || pp.Message == "" {
		t.Fatalf("进度负载字段不匹配: %+v", got[0].data)
	}

	got = nil
	m.emitConnectError(h, errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password]"))
	sp, ok := got[0].data.(events.SshStatusPayload)
	if !ok || !sp.AuthFailed || sp.Status != "error" {
		t.Fatalf("认证失败应标记 AuthFailed: %+v", got[0].data)
	}

	got = nil
	m.emitConnectError(h, errors.New("dial tcp 1.2.3.4:22: i/o timeout"))
	sp, ok = got[0].data.(events.SshStatusPayload)
	if !ok || sp.AuthFailed {
		t.Fatalf("网络超时不应标记 AuthFailed: %+v", got[0].data)
	}
}
