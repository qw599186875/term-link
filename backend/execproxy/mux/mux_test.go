package mux

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// tcpPair 建立一对全双工 TCP 连接, 用于模拟同一条 SSH 通道的两端。
func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	defer func() { _ = ln.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	c1, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("拨号失败: %v", err)
	}
	c2 := <-accepted
	if c2 == nil {
		t.Fatalf("accept 未返回连接")
	}
	return c1, c2
}

// startEchoTarget 启动一个本机 TCP 回显服务, 返回端口。
func startEchoTarget(t *testing.T) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动回显服务失败: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	return port, func() { _ = ln.Close() }
}

// dialTarget 构造远端侧 OPEN 处理器: 实际连接本机测试目标。
func dialTarget(host string, port uint16) (net.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(int(port)))
	return net.DialTimeout("tcp", addr, 3*time.Second)
}

// testPeers 创建一对已握手并运行读循环的复用端点。
func testPeers(t *testing.T) (*Peer, *Peer, func()) {
	t.Helper()
	c1, c2 := tcpPair(t)
	local := NewPeer(c1, c1, nil)
	remote := NewPeer(c2, c2, dialTarget)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs <- local.Handshake() }()
	go func() { defer wg.Done(); errs <- remote.Handshake() }()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("握手失败: %v", err)
		}
	}
	go func() { _ = local.Run() }()
	go func() { _ = remote.Run() }()
	cleanup := func() {
		_ = local.Close()
		_ = remote.Close()
		_ = c1.Close()
		_ = c2.Close()
	}
	return local, remote, cleanup
}

// TestHandshakeSkipsNoise 验证握手能从远端 shell 启动噪声中定位魔数且不吞掉后续数据。
func TestHandshakeSkipsNoise(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("Welcome to test server\r\nmotd noise ")
	buf.Write(HandshakeBytes())
	buf.WriteString("TAIL")
	br := bufio.NewReader(&buf)
	if err := ReadHandshake(br); err != nil {
		t.Fatalf("应跳过噪声完成握手: %v", err)
	}
	tail := make([]byte, 4)
	if _, err := io.ReadFull(br, tail); err != nil {
		t.Fatalf("读取握手后数据失败: %v", err)
	}
	if string(tail) != "TAIL" {
		t.Fatalf("握手后数据丢失/错位: %q", tail)
	}
}

// TestHandshakeRejectsGarbage 验证纯噪声流在超过上限后报错而不是无限等待。
func TestHandshakeRejectsGarbage(t *testing.T) {
	br := bufio.NewReader(bytes.NewReader(bytes.Repeat([]byte("x"), maxHandshakeNoise+16)))
	if err := ReadHandshake(br); err == nil {
		t.Fatalf("纯噪声流应握手失败")
	}
}

// TestOpenEcho 验证基本 OPEN、双向转发与流关闭。
func TestOpenEcho(t *testing.T) {
	port, stop := startEchoTarget(t)
	defer stop()
	local, _, cleanup := testPeers(t)
	defer cleanup()

	conn, err := local.Open("127.0.0.1", uint16(port))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	msg := []byte("hello-mux")
	if _, err := conn.Write(msg); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	got := make([]byte, len(msg))
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("读取回显失败: %v", err)
	}
	if string(got) != string(msg) {
		t.Fatalf("回显不一致: %q", got)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("关闭流失败: %v", err)
	}
}

// TestOpenFailure 验证远端建连失败时 Open 返回 OPEN_ERR 中的错误信息。
func TestOpenFailure(t *testing.T) {
	// 找一个已关闭端口
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	local, _, cleanup := testPeers(t)
	defer cleanup()
	if _, err := local.Open("127.0.0.1", uint16(closedPort)); err == nil {
		t.Fatalf("连接关闭端口应失败")
	}
}

// TestFlowControlLargeTransfer 验证超过初始窗口(256KB)的大数据传输能通过 WINDOW 归还额度
// 完成, 且并发流之间不互相饿死。
func TestFlowControlLargeTransfer(t *testing.T) {
	port, stop := startEchoTarget(t)
	defer stop()
	local, _, cleanup := testPeers(t)
	defer cleanup()

	const total = InitialWindow*3 + 12345
	payload := make([]byte, total)
	for i := range payload {
		payload[i] = byte(i % 251)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	// 流 1: 边写边读超大 echo, 覆盖窗口归还与双向同时收发
	wg.Add(1)
	go func() {
		defer wg.Done()
		conn, err := local.Open("127.0.0.1", uint16(port))
		if err != nil {
			errCh <- fmt.Errorf("大流量流 Open 失败: %w", err)
			return
		}
		defer func() { _ = conn.Close() }()
		go func() {
			_, _ = conn.Write(payload)
		}()
		got := make([]byte, total)
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		if _, err := io.ReadFull(conn, got); err != nil {
			errCh <- fmt.Errorf("大流量读取失败(已读 %d/%d): %w", len(got), total, err)
			return
		}
		if !bytes.Equal(got, payload) {
			errCh <- errors.New("大流量回显内容不一致")
		}
	}()

	// 流 2: 并发小请求, 验证不会因流 1 占满额度而饿死
	wg.Add(1)
	go func() {
		defer wg.Done()
		conn, err := local.Open("127.0.0.1", uint16(port))
		if err != nil {
			errCh <- fmt.Errorf("小流量流 Open 失败: %w", err)
			return
		}
		defer func() { _ = conn.Close() }()
		for i := 0; i < 5; i++ {
			msg := []byte(strings.Repeat("ping", 8) + strconv.Itoa(i))
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Write(msg); err != nil {
				errCh <- fmt.Errorf("小流量写入失败: %w", err)
				return
			}
			got := make([]byte, len(msg))
			if _, err := io.ReadFull(conn, got); err != nil {
				errCh <- fmt.Errorf("小流量读取失败: %w", err)
				return
			}
			if !bytes.Equal(got, msg) {
				errCh <- errors.New("小流量回显不一致")
				return
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
}
