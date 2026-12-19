package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// proxyClientResolver 解析代理会话客户端: 优先复用用户已打开的会话,
// 否则按会话配置在后台自动建立 SSH 连接并缓存, 供多级代理逐级复用。
//
// 多级代理语义: 会话的 ProxyChain(从外到内)或 ProxySessionID 指明上游。
// 解析某会话时会先解析它的上游(递归), 上游 client 由 sshx.DialBackground
// 经 proxyResolver 再回调本解析器取得 —— 因此链路天然从第 1 级逐级建立。
type proxyClientResolver struct {
	app *App

	mu     sync.Mutex
	clients map[string]*ssh.Client // sessionID -> 后台自动建立的 client
	// resolving 防止代理链成环(A→B→A)导致无限递归。
	resolving map[string]bool
}

func newProxyClientResolver(a *App) *proxyClientResolver {
	return &proxyClientResolver{
		app:       a,
		clients:   make(map[string]*ssh.Client),
		resolving: make(map[string]bool),
	}
}

// Resolve 实现 sshx 的 proxyResolver 回调签名。
func (r *proxyClientResolver) Resolve(sessionID string) (*ssh.Client, error) {
	if sessionID == "" {
		return nil, errors.New("代理会话 id 为空")
	}
	// 1) 用户已手动打开的会话连接优先复用。
	if c := r.app.ssh.ClientBySession(sessionID); c != nil {
		return c, nil
	}
	// 2) 后台自动连接缓存。
	r.mu.Lock()
	if c := r.clients[sessionID]; c != nil {
		r.mu.Unlock()
		return c, nil
	}
	if r.resolving[sessionID] {
		r.mu.Unlock()
		return nil, fmt.Errorf("代理链存在循环: 会话 %s 被重复引用", sessionID)
	}
	r.resolving[sessionID] = true
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		delete(r.resolving, sessionID)
		r.mu.Unlock()
	}()

	// 3) 从会话配置构建请求并后台连接。
	sess, ok := findSessionByID(r.app.store.Sessions(), sessionID)
	if !ok {
		return nil, fmt.Errorf("代理会话不存在: %s", sessionID)
	}
	if sess.Protocol != "" && sess.Protocol != model.ProtoSSH {
		return nil, fmt.Errorf("代理会话 %s 不是 SSH 会话, 无法作为跳板", sessionID)
	}
	if strings.TrimSpace(sess.Host) == "" {
		return nil, fmt.Errorf("代理会话 %s 未配置主机地址", sessionID)
	}
	req, err := r.app.buildTunnelConnectRequest(sess)
	if err != nil {
		return nil, fmt.Errorf("代理会话 %s 配置解析失败: %w", sessionID, err)
	}
	// 上游代理: 会话自身的 ProxyChain/ProxySessionID 交由 DialBackground
	// 内部的 resolveProxyClient 回调递归解析, 这里原样透传即可。
	req.ProxyChain = sess.ProxyChain
	req.ProxySessionID = sess.ProxySessionID

	client, err := r.app.ssh.DialBackground(context.Background(), req)
	if err != nil {
		return nil, fmt.Errorf("自动连接代理会话 %s 失败: %w", sessionID, err)
	}

	r.mu.Lock()
	// 并发下可能已被其它 goroutine 建好: 保留先到者, 关闭多余连接。
	if existing := r.clients[sessionID]; existing != nil {
		r.mu.Unlock()
		_ = client.Close()
		return existing, nil
	}
	r.clients[sessionID] = client
	r.mu.Unlock()
	slog.Info("proxy: 已自动建立代理会话连接", "sessionID", sessionID, "host", sess.Host)
	return client, nil
}

// CloseAll 关闭全部后台代理连接(应用退出时调用)。
func (r *proxyClientResolver) CloseAll() {
	r.mu.Lock()
	clients := r.clients
	r.clients = make(map[string]*ssh.Client)
	r.mu.Unlock()
	for id, c := range clients {
		_ = c.Close()
		slog.Info("proxy: 已关闭后台代理连接", "sessionID", id)
	}
}
