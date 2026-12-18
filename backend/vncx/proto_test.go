package vncx

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// startFakeServer 启动本机模拟 RFB 服务端, 返回监听地址(host, port)。
// handler 在独立协程中处理单个连接; 其返回的错误经 errCh 反馈。
func startFakeServer(t *testing.T, handler func(conn net.Conn) error) (string, int, <-chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	errCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		errCh <- handler(conn)
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port, errCh
}

func mustRead(t *testing.T, r io.Reader, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		t.Fatalf("服务端读取 %d 字节失败: %v", n, err)
	}
	return b
}

func expectErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("模拟服务端流程失败: %v", err)
	}
}

// serverInit 构造 ServerInit 消息体(初始像素格式故意用 16bpp 校验客户端会重新协商)。
func serverInit(w, h uint16, name string) []byte {
	pf := make([]byte, 16)
	pf[0] = 16 // bpp
	pf[1] = 16
	pf[3] = 1
	binary.BigEndian.PutUint16(pf[4:6], 31)
	binary.BigEndian.PutUint16(pf[6:8], 63)
	binary.BigEndian.PutUint16(pf[8:10], 31)
	pf[10], pf[11], pf[12] = 11, 5, 0
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, w)
	_ = binary.Write(&buf, binary.BigEndian, h)
	buf.Write(pf)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(name)))
	buf.WriteString(name)
	return buf.Bytes()
}

// rawRectHeader 构造 FramebufferUpdate 中的矩形头。
func rawRectHeader(x, y, w, h uint16, enc int32) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, x)
	_ = binary.Write(&buf, binary.BigEndian, y)
	_ = binary.Write(&buf, binary.BigEndian, w)
	_ = binary.Write(&buf, binary.BigEndian, h)
	_ = binary.Write(&buf, binary.BigEndian, enc)
	return buf.Bytes()
}

// rawPixels 生成 w*h 的 32bpp 小端像素数据 [B,G,R,0]。
func rawPixels(w, h int, r, g, b byte) []byte {
	out := make([]byte, w*h*4)
	for i := 0; i < len(out); i += 4 {
		out[i] = b
		out[i+1] = g
		out[i+2] = r
	}
	return out
}

// handshake38None 模拟 3.8 无认证握手, 并校验客户端发出的 SetPixelFormat / SetEncodings / 首个请求。
func handshake38None(conn net.Conn, w, h uint16, name string) error {
	if _, err := conn.Write([]byte("RFB 003.008\n")); err != nil {
		return err
	}
	ver := make([]byte, 12)
	if _, err := io.ReadFull(conn, ver); err != nil {
		return err
	}
	if string(ver) != "RFB 003.008\n" {
		return fmt.Errorf("客户端版本回复错误: %q", ver)
	}
	if _, err := conn.Write([]byte{1, 1}); err != nil { // 1 种安全类型: None
		return err
	}
	sel := make([]byte, 1)
	if _, err := io.ReadFull(conn, sel); err != nil {
		return err
	}
	if sel[0] != 1 {
		return fmt.Errorf("客户端应选择 None(1), got %d", sel[0])
	}
	var res [4]byte // SecurityResult OK
	if _, err := conn.Write(res[:]); err != nil {
		return err
	}
	ci := make([]byte, 1) // ClientInit
	if _, err := io.ReadFull(conn, ci); err != nil {
		return err
	}
	if _, err := conn.Write(serverInit(w, h, name)); err != nil {
		return err
	}
	// SetPixelFormat
	spf := make([]byte, 20)
	if _, err := io.ReadFull(conn, spf); err != nil {
		return err
	}
	if spf[0] != 0 || !bytes.Equal(spf[4:], requestedPixelFormat()) {
		return fmt.Errorf("SetPixelFormat 内容异常: % x", spf)
	}
	// SetEncodings
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return err
	}
	if hdr[0] != 2 {
		return fmt.Errorf("期望 SetEncodings, got %d", hdr[0])
	}
	n := int(binary.BigEndian.Uint16(hdr[2:4]))
	encs := make([]byte, n*4)
	if _, err := io.ReadFull(conn, encs); err != nil {
		return err
	}
	hasTight, hasZRLE, hasHextile, hasRaw := false, false, false, false
	for i := 0; i < n; i++ {
		e := int32(binary.BigEndian.Uint32(encs[i*4:]))
		switch e {
		case encTight:
			hasTight = true
		case encZRLE:
			hasZRLE = true
		case encHextile:
			hasHextile = true
		case encRaw:
			hasRaw = true
		}
	}
	if !hasTight || !hasZRLE || !hasHextile || !hasRaw {
		return fmt.Errorf("SetEncodings 缺少必要编码: tight=%v zrle=%v hextile=%v raw=%v", hasTight, hasZRLE, hasHextile, hasRaw)
	}
	// 首个 FramebufferUpdateRequest(非增量)
	req := make([]byte, 10)
	if _, err := io.ReadFull(conn, req); err != nil {
		return err
	}
	if req[0] != 3 || req[1] != 0 {
		return fmt.Errorf("首个更新请求应为非增量: % x", req)
	}
	if int(binary.BigEndian.Uint16(req[6:8])) != int(w) || int(binary.BigEndian.Uint16(req[8:10])) != int(h) {
		return fmt.Errorf("更新请求区域应覆盖全屏: % x", req)
	}
	return nil
}

func TestDialAndRunRFB38None(t *testing.T) {
	const w, h = 4, 2
	var mu sync.Mutex
	var gotPointer, gotKeyDown, gotKeyUp, gotCut []byte
	done := make(chan struct{})

	host, port, errCh := startFakeServer(t, func(conn net.Conn) error {
		if err := handshake38None(conn, w, h, "测试桌面"); err != nil {
			return err
		}
		// 下发一帧: 1 个 Raw 矩形(红色)
		var fb bytes.Buffer
		fb.Write([]byte{0, 0})
		_ = binary.Write(&fb, binary.BigEndian, uint16(1))
		fb.Write(rawRectHeader(0, 0, w, h, encRaw))
		fb.Write(rawPixels(w, h, 255, 0, 0))
		if _, err := conn.Write(fb.Bytes()); err != nil {
			return err
		}
		// 读取客户端后续的增量请求
		req := make([]byte, 10)
		if _, err := io.ReadFull(conn, req); err != nil {
			return err
		}
		if req[0] != 3 || req[1] != 1 {
			return fmt.Errorf("后续应为增量请求: % x", req)
		}
		// 读取鼠标/键盘/剪贴板消息
		ptr := make([]byte, 6)
		if _, err := io.ReadFull(conn, ptr); err != nil {
			return err
		}
		kd := make([]byte, 8)
		if _, err := io.ReadFull(conn, kd); err != nil {
			return err
		}
		ku := make([]byte, 8)
		if _, err := io.ReadFull(conn, ku); err != nil {
			return err
		}
		cutHdr := make([]byte, 8)
		if _, err := io.ReadFull(conn, cutHdr); err != nil {
			return err
		}
		cutBody := make([]byte, binary.BigEndian.Uint32(cutHdr[4:8]))
		if _, err := io.ReadFull(conn, cutBody); err != nil {
			return err
		}
		mu.Lock()
		gotPointer, gotKeyDown, gotKeyUp, gotCut = ptr, kd, ku, append(cutHdr, cutBody...)
		mu.Unlock()
		close(done)
		// 保持连接直到客户端主动关闭
		_, _ = io.Copy(io.Discard, conn)
		return nil
	})

	frameCh := make(chan VncFrameResult, 4)
	client, err := Dial(ConnectRequest{Host: host, Port: port}, Callbacks{
		OnFrame: func(width, height int, rects []RectUpdate) {
			frameCh <- VncFrameResult{width: width, height: height, rects: rects}
		},
	})
	if err != nil {
		t.Fatalf("Dial 失败: %v", err)
	}
	if client.DesktopName() != "测试桌面" {
		t.Fatalf("桌面名错误: %q", client.DesktopName())
	}
	runErr := make(chan error, 1)
	go func() { runErr <- client.Run() }()

	select {
	case f := <-frameCh:
		if f.width != w || f.height != h || len(f.rects) != 1 {
			t.Fatalf("帧信息错误: %+v", f)
		}
		r := f.rects[0]
		if r.X != 0 || r.Y != 0 || r.W != w || r.H != h || len(r.RGBA) != w*h*4 {
			t.Fatalf("矩形信息错误: %+v", r)
		}
		if r.RGBA[0] != 255 || r.RGBA[1] != 0 || r.RGBA[2] != 0 || r.RGBA[3] != 255 {
			t.Fatalf("像素解码错误: %v", r.RGBA[:4])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待首帧超时")
	}

	if err := client.SendPointer(1, 3, 1); err != nil {
		t.Fatalf("SendPointer: %v", err)
	}
	if err := client.SendKey(0x61, true); err != nil {
		t.Fatalf("SendKey down: %v", err)
	}
	if err := client.SendKey(0x61, false); err != nil {
		t.Fatalf("SendKey up: %v", err)
	}
	if err := client.SendClientCutText("你好"); err != nil {
		t.Fatalf("SendClientCutText: %v", err)
	}

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("等待服务端接收输入超时")
	}
	mu.Lock()
	if gotPointer[0] != 5 || gotPointer[1] != 1 || binary.BigEndian.Uint16(gotPointer[2:4]) != 3 || binary.BigEndian.Uint16(gotPointer[4:6]) != 1 {
		t.Fatalf("PointerEvent 错误: % x", gotPointer)
	}
	if gotKeyDown[0] != 4 || gotKeyDown[1] != 1 || binary.BigEndian.Uint32(gotKeyDown[4:8]) != 0x61 {
		t.Fatalf("KeyEvent down 错误: % x", gotKeyDown)
	}
	if gotKeyUp[0] != 4 || gotKeyUp[1] != 0 || binary.BigEndian.Uint32(gotKeyUp[4:8]) != 0x61 {
		t.Fatalf("KeyEvent up 错误: % x", gotKeyUp)
	}
	if gotCut[0] != 6 || string(gotCut[8:]) != "你好" || binary.BigEndian.Uint32(gotCut[4:8]) != uint32(len("你好")) {
		t.Fatalf("ClientCutText 错误: % x", gotCut)
	}
	mu.Unlock()

	client.Close()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("主动关闭后 Run 应返回 nil, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 Run 退出超时")
	}
	if err := <-errCh; err != nil {
		t.Fatalf("服务端流程失败: %v", err)
	}
}

type VncFrameResult struct {
	width, height int
	rects         []RectUpdate
}

func TestDialRFB38VncAuth(t *testing.T) {
	challenge := bytes.Repeat([]byte{0x5A, 0xA5}, 8)
	host, port, errCh := startFakeServer(t, func(conn net.Conn) error {
		if _, err := conn.Write([]byte("RFB 003.008\n")); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, make([]byte, 12)); err != nil {
			return err
		}
		if _, err := conn.Write([]byte{1, 2}); err != nil { // 仅 VNC 密码认证
			return err
		}
		sel := make([]byte, 1)
		if _, err := io.ReadFull(conn, sel); err != nil {
			return err
		}
		if sel[0] != 2 {
			return fmt.Errorf("应选择 VNC 认证(2), got %d", sel[0])
		}
		if _, err := conn.Write(challenge); err != nil {
			return err
		}
		resp := make([]byte, 16)
		if _, err := io.ReadFull(conn, resp); err != nil {
			return err
		}
		want, _ := vncAuthResponse("secret", challenge)
		if !bytes.Equal(resp, want) {
			return fmt.Errorf("认证响应不匹配: %x", resp)
		}
		if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil { // SecurityResult OK
			return err
		}
		if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil { // ClientInit
			return err
		}
		if _, err := conn.Write(serverInit(2, 2, "auth")); err != nil {
			return err
		}
		// 消费 SetPixelFormat + SetEncodings + 首个请求
		if _, err := io.ReadFull(conn, make([]byte, 20)); err != nil {
			return err
		}
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(conn, hdr); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, make([]byte, int(binary.BigEndian.Uint16(hdr[2:4]))*4)); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, make([]byte, 10)); err != nil {
			return err
		}
		return nil // 关闭连接, 触发客户端断线
	})

	client, err := Dial(ConnectRequest{Host: host, Port: port, Password: "secret", Options: Options{AuthMode: AuthModeAuto}}, Callbacks{})
	if err != nil {
		t.Fatalf("Dial 失败: %v", err)
	}
	defer client.Close()
	// 服务端关闭后 Run 应返回读取错误
	runErr := make(chan error, 1)
	go func() { runErr <- client.Run() }()
	select {
	case err := <-runErr:
		if err == nil {
			t.Fatal("远端关闭后 Run 应返回错误")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 Run 返回超时")
	}
	if err := <-errCh; err != nil {
		t.Fatalf("服务端流程失败: %v", err)
	}
}

func TestDialVncAuthFailure(t *testing.T) {
	host, port, errCh := startFakeServer(t, func(conn net.Conn) error {
		_, _ = conn.Write([]byte("RFB 003.008\n"))
		_, _ = io.ReadFull(conn, make([]byte, 12))
		_, _ = conn.Write([]byte{1, 2})
		_, _ = io.ReadFull(conn, make([]byte, 1))
		_, _ = conn.Write(make([]byte, 16)) // challenge
		_, _ = io.ReadFull(conn, make([]byte, 16))
		// SecurityResult=1 + 原因
		reason := "Authentication failed"
		var buf bytes.Buffer
		_ = binary.Write(&buf, binary.BigEndian, uint32(1))
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(reason)))
		buf.WriteString(reason)
		_, _ = conn.Write(buf.Bytes())
		return nil
	})
	_, err := Dial(ConnectRequest{Host: host, Port: port, Password: "wrong"}, Callbacks{})
	if err == nil || !strings.Contains(err.Error(), "Authentication failed") {
		t.Fatalf("应返回认证失败原因, got %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("服务端流程失败: %v", err)
	}
}

func TestDialUnsupportedSecurity(t *testing.T) {
	host, port, errCh := startFakeServer(t, func(conn net.Conn) error {
		_, _ = conn.Write([]byte("RFB 003.008\n"))
		_, _ = io.ReadFull(conn, make([]byte, 12))
		_, _ = conn.Write([]byte{1, 19}) // 仅 VeNCrypt
		return nil
	})
	_, err := Dial(ConnectRequest{Host: host, Port: port}, Callbacks{})
	if err == nil || !strings.Contains(err.Error(), "安全类型") {
		t.Fatalf("应提示不支持的安全类型, got %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("服务端流程失败: %v", err)
	}
}

func TestDialRFB33None(t *testing.T) {
	host, port, errCh := startFakeServer(t, func(conn net.Conn) error {
		_, _ = conn.Write([]byte("RFB 003.003\n"))
		ver := make([]byte, 12)
		if _, err := io.ReadFull(conn, ver); err != nil {
			return err
		}
		if string(ver) != "RFB 003.003\n" {
			return fmt.Errorf("3.3 客户端版本回复错误: %q", ver)
		}
		var sec [4]byte
		binary.BigEndian.PutUint32(sec[:], 1) // None
		if _, err := conn.Write(sec[:]); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil { // ClientInit
			return err
		}
		if _, err := conn.Write(serverInit(2, 2, "v33")); err != nil {
			return err
		}
		// 消费 SetPixelFormat + SetEncodings(首帧请求在 Run 中发出, 本用例未启动 Run)
		if _, err := io.ReadFull(conn, make([]byte, 20)); err != nil {
			return err
		}
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(conn, hdr); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, make([]byte, int(binary.BigEndian.Uint16(hdr[2:4]))*4)); err != nil {
			return err
		}
		return nil
	})
	client, err := Dial(ConnectRequest{Host: host, Port: port}, Callbacks{})
	if err != nil {
		t.Fatalf("RFB 3.3 Dial 失败: %v", err)
	}
	client.Close()
	if err := <-errCh; err != nil {
		t.Fatalf("服务端流程失败: %v", err)
	}
}

func TestDesktopSizePseudoRect(t *testing.T) {
	const nw, nh = 8, 4
	host, port, errCh := startFakeServer(t, func(conn net.Conn) error {
		if err := handshake38None(conn, 4, 2, "resize"); err != nil {
			return err
		}
		// 第一次更新: DesktopSize 伪矩形(8x4) + 一个 8x4 Raw 矩形(与伪矩形同一包, 客户端应清空并请求整屏)
		var fb bytes.Buffer
		fb.Write([]byte{0, 0})
		_ = binary.Write(&fb, binary.BigEndian, uint16(2))
		fb.Write(rawRectHeader(0, 0, nw, nh, encDesktopSize))
		fb.Write(rawRectHeader(0, 0, nw, nh, encRaw))
		fb.Write(rawPixels(nw, nh, 0, 0, 255))
		if _, err := conn.Write(fb.Bytes()); err != nil {
			return err
		}
		// 下一请求应为非增量整屏(尺寸变化)
		req := make([]byte, 10)
		if _, err := io.ReadFull(conn, req); err != nil {
			return err
		}
		if req[1] != 0 || int(binary.BigEndian.Uint16(req[6:8])) != nw || int(binary.BigEndian.Uint16(req[8:10])) != nh {
			return fmt.Errorf("尺寸变化后应请求非增量整屏: % x", req)
		}
		// 发送整屏 Raw 蓝色
		fb.Reset()
		fb.Write([]byte{0, 0})
		_ = binary.Write(&fb, binary.BigEndian, uint16(1))
		fb.Write(rawRectHeader(0, 0, nw, nh, encRaw))
		fb.Write(rawPixels(nw, nh, 0, 0, 255))
		if _, err := conn.Write(fb.Bytes()); err != nil {
			return err
		}
		_, _ = io.ReadFull(conn, make([]byte, 10)) // 增量请求
		return nil
	})

	frameCh := make(chan VncFrameResult, 4)
	client, err := Dial(ConnectRequest{Host: host, Port: port}, Callbacks{
		OnFrame: func(width, height int, rects []RectUpdate) {
			frameCh <- VncFrameResult{width: width, height: height, rects: rects}
		},
	})
	if err != nil {
		t.Fatalf("Dial 失败: %v", err)
	}
	defer client.Close()
	go func() { _ = client.Run() }()

	// 第 1 帧: 仅尺寸变化(rects 为空)
	select {
	case f := <-frameCh:
		if f.width != nw || f.height != nh || len(f.rects) != 0 {
			t.Fatalf("尺寸变化帧错误: %+v", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待尺寸变化帧超时")
	}
	// 第 2 帧: 整屏蓝色
	select {
	case f := <-frameCh:
		if f.width != nw || f.height != nh || len(f.rects) != 1 {
			t.Fatalf("整屏帧错误: %+v", f)
		}
		r := f.rects[0]
		if len(r.RGBA) != nw*nh*4 || r.RGBA[0] != 0 || r.RGBA[1] != 0 || r.RGBA[2] != 255 {
			t.Fatalf("整屏像素错误: %v", r.RGBA[:4])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待整屏帧超时")
	}
	if w, h := client.Size(); w != nw || h != nh {
		t.Fatalf("客户端尺寸未更新: %dx%d", w, h)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("服务端流程失败: %v", err)
	}
}

func TestNegotiateVersion(t *testing.T) {
	cases := []struct {
		in   string
		want int
		bad  bool
	}{
		{"RFB 003.003\n", 3, false},
		{"RFB 003.007\n", 7, false},
		{"RFB 003.008\n", 8, false},
		{"RFB 003.889\n", 8, false},
		{"RFB 004.001\n", 0, true},
		{"SSH-2.0-xx\n\n", 0, true},
		{"garbage", 0, true},
	}
	for _, c := range cases {
		got, err := negotiateVersion([]byte(c.in))
		if c.bad {
			if err == nil {
				t.Fatalf("%q 应报错", c.in)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("%q -> %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	// 端口默认值处理
	if _, err := Dial(ConnectRequest{Host: ""}, Callbacks{}); err == nil {
		t.Fatal("空主机应报错")
	}
}
