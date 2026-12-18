// Package socksx 提供最小可复用的 SOCKS5 CONNECT 服务端处理逻辑。
// 供动态隧道(tunnelx)与会话浏览器(browserx)共用, 避免各自维护一套握手/转发实现。
package socksx

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"
)

// handshakeTimeout 握手阶段(协商 + CONNECT 请求)的超时时间, 防止半开连接长期占用 goroutine。
const handshakeTimeout = 15 * time.Second

// DialFunc 按 SOCKS5 请求目标建立出站连接。
// host 为域名或 IP 字面量(由调用方决定是否交给远端解析), port 为目标端口。
type DialFunc func(host string, port uint16) (net.Conn, error)

// Serve 在监听器上循环接受连接并交给 Handle 并发处理。
// 监听器被关闭后 Accept 返回错误, Serve 随之返回。
func Serve(ln net.Listener, dial DialFunc) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go Handle(conn, dial)
	}
}

// Handle 完成一条 SOCKS5 连接的握手与 CONNECT, 随后在客户端与出站连接之间双向转发。
// 仅支持无认证方式与 CONNECT 命令(浏览器 HTTP/HTTPS/WebSocket 均经 CONNECT 使用)。
// 连接生命周期由本函数管理: 返回前关闭客户端连接与出站连接。
func Handle(conn net.Conn, dial DialFunc) {
	if conn == nil {
		return
	}
	if dial == nil {
		_ = conn.Close()
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))

	// 1. 协商阶段: 版本 5 + 方法列表, 服务端固定选择「无认证(0x00)」。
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

	// 2. 请求阶段: 仅接受 CONNECT(0x01)。
	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil {
		return
	}
	if req[0] != 0x05 || req[1] != 0x01 {
		_, _ = conn.Write(Reply(0x07))
		return
	}
	host, err := readAddr(conn, req[3])
	if err != nil {
		_, _ = conn.Write(Reply(0x08))
		return
	}
	portB := make([]byte, 2)
	if _, err := io.ReadFull(conn, portB); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portB)

	// 3. 建立出站连接; 失败回 0x05(连接被拒)。
	remote, err := dial(host, port)
	if err != nil {
		_, _ = conn.Write(Reply(0x05))
		return
	}
	defer func() { _ = remote.Close() }()

	// 4. 回复成功 + 绑定地址(使用出站连接本地地址, 不可得时回 0.0.0.0:0)。
	resp := []byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	if la, ok := remote.LocalAddr().(*net.TCPAddr); ok && la.IP != nil {
		if ip := la.IP.To4(); ip != nil {
			copy(resp[4:8], ip)
			binary.BigEndian.PutUint16(resp[8:10], uint16(la.Port))
		}
	}
	if _, err := conn.Write(resp); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})

	// 5. 数据转发直到任一端结束。
	Relay(conn, remote)
}

// Reply 生成 SOCKS5 应答帧(固定 ATYP=IPv4, 绑定地址 0.0.0.0:0)。
func Reply(code byte) []byte {
	return []byte{0x05, code, 0, 1, 0, 0, 0, 0, 0, 0}
}

// readAddr 按 ATYP 读取目标地址: IPv4 / 域名 / IPv6。
func readAddr(conn net.Conn, atyp byte) (string, error) {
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

// Relay 双向拷贝直至任一方向结束。
func Relay(a, b net.Conn) {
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
