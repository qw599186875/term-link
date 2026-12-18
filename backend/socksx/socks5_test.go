package socksx

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// socksConnectTest 以域名方式向测试 SOCKS5 服务端发起 CONNECT, 返回应答码。
func socksConnectTest(t *testing.T, conn net.Conn, host string, port uint16) byte {
	t.Helper()
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatalf("写协商请求失败: %v", err)
	}
	methodReply := make([]byte, 2)
	if _, err := io.ReadFull(conn, methodReply); err != nil {
		t.Fatalf("读协商应答失败: %v", err)
	}
	if methodReply[0] != 0x05 || methodReply[1] != 0x00 {
		t.Fatalf("协商应答异常: %v", methodReply)
	}
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}
	req = append(req, []byte(host)...)
	portB := make([]byte, 2)
	binary.BigEndian.PutUint16(portB, port)
	req = append(req, portB...)
	if _, err := conn.Write(req); err != nil {
		t.Fatalf("写 CONNECT 请求失败: %v", err)
	}
	resp := make([]byte, 10)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatalf("读 CONNECT 应答失败: %v", err)
	}
	if resp[0] != 0x05 {
		t.Fatalf("应答版本异常: %v", resp)
	}
	return resp[1]
}

// TestServeConnectRelay 验证: 域名解析透传、CONNECT 成功应答、双向数据转发。
func TestServeConnectRelay(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	defer func() { _ = ln.Close() }()

	type dialInfo struct {
		host string
		port uint16
	}
	dialed := make(chan dialInfo, 1)
	go func() {
		_ = Serve(ln, func(host string, port uint16) (net.Conn, error) {
			dialed <- dialInfo{host: host, port: port}
			serverSide, clientSide := net.Pipe()
			// 回显服务: 把收到的数据原样写回
			go func() {
				defer func() { _ = serverSide.Close() }()
				_, _ = io.Copy(serverSide, serverSide)
			}()
			return clientSide, nil
		})
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("连接 SOCKS 服务失败: %v", err)
	}
	defer func() { _ = conn.Close() }()

	code := socksConnectTest(t, conn, "example.internal", 8443)
	if code != 0x00 {
		t.Fatalf("CONNECT 应答码应为 0x00, 实际 0x%02x", code)
	}
	info := <-dialed
	if info.host != "example.internal" || info.port != 8443 {
		t.Fatalf("拨号目标透传错误: %+v", info)
	}

	payload := []byte("hello-socks5")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("写数据失败: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("读回显数据失败: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("回显数据不一致: %q", got)
	}
}

// TestHandleDialFailure 验证: 出站拨号失败时回 0x05 应答。
func TestHandleDialFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		_ = Serve(ln, func(string, uint16) (net.Conn, error) {
			return nil, errors.New("模拟建连失败")
		})
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("连接 SOCKS 服务失败: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if code := socksConnectTest(t, conn, "127.0.0.1", 1); code != 0x05 {
		t.Fatalf("拨号失败应答码应为 0x05, 实际 0x%02x", code)
	}
}
