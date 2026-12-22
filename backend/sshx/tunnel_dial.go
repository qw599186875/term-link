package sshx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// DialBackground 非交互式建立一个独立 SSH 客户端, 供隧道自动连接/断线重连使用。
// 与 Connect 不同: 不注册连接句柄、不推送交互事件; 认证若需要人工应答(如 OTP)直接失败,
// 由隧道状态回显原因; 主机密钥校验是否开启遵循 req.VerifyHostKey。
func (m *ConnManager) DialBackground(ctx context.Context, req ConnectRequest) (*ssh.Client, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if req.Host == "" {
		return nil, errors.New("会话未配置主机地址")
	}
	if req.Port <= 0 {
		req.Port = 22
	}
	clientVersion := req.ClientVersion
	if clientVersion == "" {
		clientVersion = "SSH-2.0-TermLink_0.1"
	}
	auth, err := m.authMethodsWith(req, func(_, _ string, _ []string, _ []bool) ([]string, error) {
		return nil, errors.New("该 SSH 会话需要交互式认证，无法自动连接")
	})
	if err != nil {
		return nil, err
	}
	connID := "tunnel-" + req.Host
	hostKeyCb := ssh.InsecureIgnoreHostKey()
	if req.VerifyHostKey {
		hostKeyCb = m.hostKeyCallback(connID)
		defer m.clearPendingHostKey(connID)
	}
	cfg := &ssh.ClientConfig{
		User:            req.Username,
		Auth:            auth,
		HostKeyCallback: hostKeyCb,
		Timeout:         reqTimeout(req),
		ClientVersion:   clientVersion,
	}
	timeout := reqTimeout(req)
	addr := net.JoinHostPort(req.Host, strconv.Itoa(req.Port))

	var raw net.Conn
	proxyID := innermostProxy(req)
	if proxyID != "" {
		proxy, resolveErr := m.resolveProxyClient(proxyID)
		if resolveErr != nil {
			return nil, resolveErr
		}
		raw, err = proxy.Dial("tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("经跳板连接 %s 失败: %w", addr, err)
		}
	} else {
		d := net.Dialer{Timeout: timeout}
		raw, err = d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("连接 %s 失败: %w", addr, err)
		}
	}
	if err != nil {
		return nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(timeout))
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = raw.Close()
		case <-stopWatch:
		}
	}()
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	close(stopWatch)
	if err != nil {
		_ = raw.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("SSH 握手失败(%s): %w", addr, err)
	}
	_ = raw.SetDeadline(time.Time{})
	slog.Info("sshx: 建立隧道专用 SSH 连接", "addr", addr, "user", req.Username,
		"proxyChain", strings.Join(ProxyChainOf(req), " → "))
	return ssh.NewClient(conn, chans, reqs), nil
}
