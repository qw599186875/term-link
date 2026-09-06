// Package tunnelx 实现 SSH 隧道运行时: 本地端口转发与动态 SOCKS5 代理,
// 复用已建立的 SSH 会话(通过 SSHProvider 按会话记录 id 取 *ssh.Client)。
package tunnelx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

// SSHProvider 按会话记录 id 提供已连接客户端。
type SSHProvider func(sessionID string) *ssh.Client

// Manager 隧道运行时管理器。
type Manager struct {
	mu   sync.Mutex
	prov SSHProvider
	runs map[string]*runState
}

type runState struct {
	id    string
	cfg   model.TunnelConfig
	cancel context.CancelFunc
	done  chan struct{}
	start time.Time
	err   error
}

// NewManager 创建隧道管理器。
func NewManager(prov SSHProvider) *Manager {
	return &Manager{prov: prov, runs: make(map[string]*runState)}
}

// Start 启动一个隧道。已运行则返回错误。
func (m *Manager) Start(cfg model.TunnelConfig) error {
	m.mu.Lock()
	if _, ok := m.runs[cfg.ID]; ok {
		m.mu.Unlock()
		return errors.New("隧道已运行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	st := &runState{id: cfg.ID, cfg: cfg, cancel: cancel, done: make(chan struct{}), start: time.Now()}
	m.runs[cfg.ID] = st
	m.mu.Unlock()

	go m.supervise(st, ctx)
	return nil
}

// supervise 循环执行直到出错且不可重连或 Stop。
func (m *Manager) supervise(st *runState, ctx context.Context) {
	defer func() {
		m.mu.Lock()
		delete(m.runs, st.id)
		m.mu.Unlock()
		close(st.done)
	}()
	interval := time.Duration(st.cfg.ReconnectInterval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	for {
		err := m.runOnce(st, ctx)
		if err == nil {
			return // 被 Stop 正常关闭
		}
		st.err = err
		if ctx.Err() != nil || !st.cfg.AutoReconnect {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func (m *Manager) runOnce(st *runState, ctx context.Context) error {
	st.err = nil
	prov := m.prov
	if prov == nil {
		return errors.New("ssh 客户端提供者未初始化")
	}
	client := prov(st.cfg.SSHSessionID)
	if client == nil {
		return errors.New("请先建立对应的 SSH 会话再启动隧道")
	}

	var ln net.Listener
	var err error
	switch st.cfg.TunnelType {
	case model.TunnelLocal:
		ln, err = net.Listen("tcp", net.JoinHostPort(st.cfg.LocalHost, strconv.Itoa(int(st.cfg.LocalPort))))
		if err != nil {
			return fmt.Errorf("本地监听失败: %w", err)
		}
	case model.TunnelDynamic:
		ln, err = net.Listen("tcp", net.JoinHostPort(st.cfg.LocalHost, strconv.Itoa(int(st.cfg.LocalPort))))
		if err != nil {
			return fmt.Errorf("SOCKS 监听失败: %w", err)
		}
	default:
		return errors.New("暂不支持该隧道类型")
	}

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, aerr := ln.Accept()
		if aerr != nil {
			if ctx.Err() != nil {
				return nil
			}
			return aerr
		}
		if st.cfg.TunnelType == model.TunnelDynamic {
			go handleSocks(client, conn)
		} else {
			go handleForward(client, conn, st.cfg.RemoteHost, st.cfg.RemotePort)
		}
	}
}

// handleForward 本地转发: 经 SSH 连接目标 host:port 并桥接。
func handleForward(client *ssh.Client, conn net.Conn, host string, port uint16) {
	defer conn.Close()
	if client == nil || host == "" || port == 0 {
		return
	}
	remote, err := client.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		return
	}
	defer remote.Close()
	relay(conn, remote)
}

// relay 双向拷贝直至任一端关闭。
func relay(a, b net.Conn) {
	done := make(chan struct{}, 2)
	copyOne := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}
	go copyOne(a, b)
	go copyOne(b, a)
	<-done
}

// ---- 动态 SOCKS5 ----

func handleSocks(client *ssh.Client, conn net.Conn) {
	defer conn.Close()
	if client == nil {
		return
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		return
	}
	if head[0] != 0x05 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil {
		return
	}
	if req[0] != 0x05 || req[1] != 0x01 {
		_, _ = conn.Write([]byte{0x05, 0x07, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	host, err := readSocksAddr(conn, req[3])
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x08, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	portB := make([]byte, 2)
	if _, err := io.ReadFull(conn, portB); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portB)

	remote, err := client.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()
	// 回复成功 + 绑定地址(使用连接本地地址)
	resp := []byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	if la, ok := remote.LocalAddr().(*net.TCPAddr); ok && la.IP != nil {
		ip := la.IP.To4()
		if ip != nil {
			copy(resp[4:8], ip)
			binary.BigEndian.PutUint16(resp[8:10], uint16(la.Port))
		}
	}
	if _, err := conn.Write(resp); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	relay(conn, remote)
}

func readSocksAddr(conn net.Conn, atyp byte) (string, error) {
	switch atyp {
	case 0x01: // IPv4
		b := make([]byte, 4)
		if _, err := io.ReadFull(conn, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	case 0x03: // 域名
		lb := make([]byte, 1)
		if _, err := io.ReadFull(conn, lb); err != nil {
			return "", err
		}
		b := make([]byte, int(lb[0]))
		if _, err := io.ReadFull(conn, b); err != nil {
			return "", err
		}
		return string(b), nil
	case 0x04: // IPv6
		b := make([]byte, 16)
		if _, err := io.ReadFull(conn, b); err != nil {
			return "", err
		}
		return net.IP(b).String(), nil
	default:
		return "", errors.New("未知地址类型")
	}
}

// Stop 停止隧道。
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	st, ok := m.runs[id]
	if ok {
		delete(m.runs, id)
	}
	m.mu.Unlock()
	if !ok {
		return errors.New("隧道未在运行")
	}
	st.cancel()
	<-st.done
	return nil
}

// StopAll 停止全部隧道。
func (m *Manager) StopAll() {
	m.mu.Lock()
	list := make([]*runState, 0, len(m.runs))
	for _, st := range m.runs {
		list = append(list, st)
	}
	m.runs = make(map[string]*runState)
	m.mu.Unlock()
	for _, st := range list {
		st.cancel()
		<-st.done
	}
}

// IsRunning 隧道是否运行。
func (m *Manager) IsRunning(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.runs[id]
	return ok
}

// States 全部运行状态。
func (m *Manager) States() []model.TunnelRunState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.TunnelRunState, 0, len(m.runs))
	for id, st := range m.runs {
		out = append(out, model.TunnelRunState{
			ID:        id,
			Running:   true,
			LocalPort: st.cfg.LocalPort,
			StartTime: st.start.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// StartAuto 启动配置中标记自动运行的隧道。
func (m *Manager) StartAuto(list []model.TunnelConfig) {
	for _, t := range list {
		if t.AutoStart {
			_ = m.Start(t)
		}
	}
}
