package vncx

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// 服务端矩形编码号。
const (
	encRaw         int32 = 0
	encCopyRect    int32 = 1
	encHextile     int32 = 5
	encTight       int32 = 7
	encZRLE        int32 = 16
	encDesktopSize int32 = -223 // 伪编码: 桌面尺寸变化
	encLastRect    int32 = -224 // 伪编码: 矩形列表结束(Tight)
)

// 尺寸上限: 防止异常/恶意服务端用超大矩形导致内存暴涨。
const (
	maxDim    = 16384
	maxPixels = 64 << 20 // 单矩形/桌面最大像素数(约 8K×8K)
)

// RectUpdate 解码后的一个矩形像素更新(RGBA, 行优先, 长度 W*H*4)。
type RectUpdate struct {
	X    int
	Y    int
	W    int
	H    int
	RGBA []byte
}

// Callbacks 客户端回调(均在读循环协程中同步触发, 实现方不可阻塞)。
type Callbacks struct {
	// OnFrame 每次收到 FramebufferUpdate 后触发; rects 可为空(如仅桌面尺寸变化)。
	OnFrame func(width, height int, rects []RectUpdate)
	// OnClipboard 收到 ServerCutText(远端剪贴板文本)。
	OnClipboard func(text string)
	// OnBell 收到 Bell。
	OnBell func()
}

// Client 单个 RFB(VNC) 客户端连接。
type Client struct {
	conn net.Conn
	br   *bufio.Reader
	opts Options
	cbs  Callbacks

	writeMu sync.Mutex
	closed  atomic.Bool
	// readOnly 运行时只读开关(可由 SetReadOnly 动态切换, 拒绝鼠标/键盘/剪贴板发送)。
	readOnly atomic.Bool

	minor int // 协商后的 RFB 次版本: 3 / 7 / 8
	pf    PixelFormat
	fb    *framebuffer
	name  string

	dimMu sync.RWMutex
	w, h  int

	// 以下解码器仅由 Run 读循环协程访问, 伴随连接生命周期持久(压缩流跨矩形延续)。
	zrle  *zrleDecoder
	tight *tightDecoder
}

// Dial 建立 TCP 连接并完成 RFB 握手(版本 → 安全协商/认证 → ClientInit → ServerInit → 编码协商)。
// 成功返回已就绪的客户端; 随后需调用 Run 进入消息循环。
func Dial(req ConnectRequest, cbs Callbacks) (*Client, error) {
	host := strings.TrimSpace(req.Host)
	if host == "" {
		return nil, errors.New("VNC 主机地址为空")
	}
	port := req.Port
	if port <= 0 || port > 65535 {
		port = 5900
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("连接 VNC 服务端 %s 失败: %w", addr, err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	// 握手阶段设置总超时, 避免服务端不响应时无限等待。
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	c := &Client{
		conn: conn,
		br:   bufio.NewReaderSize(conn, 64*1024),
		opts: req.Options,
		cbs:  cbs,
	}
	if c.opts.AuthMode == "" {
		c.opts.AuthMode = AuthModeAuto
	}
	c.readOnly.Store(c.opts.ReadOnly)
	if err := c.handshake(req.Password); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return c, nil
}

// handshake 完成 RFB 握手全流程。
func (c *Client) handshake(password string) error {
	// 1. 协议版本交换
	ver := make([]byte, 12)
	if _, err := io.ReadFull(c.br, ver); err != nil {
		return fmt.Errorf("读取 RFB 版本失败(可能不是 VNC 服务): %w", err)
	}
	minor, err := negotiateVersion(ver)
	if err != nil {
		return err
	}
	c.minor = minor
	var reply string
	switch minor {
	case 8:
		reply = "RFB 003.008\n"
	case 7:
		reply = "RFB 003.007\n"
	default:
		reply = "RFB 003.003\n"
	}
	if _, err := c.conn.Write([]byte(reply)); err != nil {
		return fmt.Errorf("发送 RFB 版本失败: %w", err)
	}

	// 2. 安全类型协商与认证
	if err := c.security(password); err != nil {
		return err
	}

	// 3. ClientInit: 共享标志
	shared := byte(0)
	if c.opts.Shared {
		shared = 1
	}
	if _, err := c.conn.Write([]byte{shared}); err != nil {
		return fmt.Errorf("发送 ClientInit 失败: %w", err)
	}

	// 4. ServerInit: 帧缓冲宽高、像素格式、桌面名
	var hdr [4]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return fmt.Errorf("读取 ServerInit 失败: %w", err)
	}
	w := int(binary.BigEndian.Uint16(hdr[0:2]))
	h := int(binary.BigEndian.Uint16(hdr[2:4]))
	if w <= 0 || h <= 0 || w > maxDim || h > maxDim || w*h > maxPixels {
		return fmt.Errorf("远端桌面尺寸异常: %dx%d", w, h)
	}
	pfBytes, err := readN(c.br, 16)
	if err != nil {
		return fmt.Errorf("读取 ServerInit 像素格式失败: %w", err)
	}
	if _, err := parsePixelFormat(pfBytes); err != nil {
		return fmt.Errorf("服务端像素格式无效: %w", err)
	}
	var nameLenBuf [4]byte
	if _, err := io.ReadFull(c.br, nameLenBuf[:]); err != nil {
		return fmt.Errorf("读取桌面名长度失败: %w", err)
	}
	nameLen := binary.BigEndian.Uint32(nameLenBuf[:])
	if nameLen > 1<<20 {
		return fmt.Errorf("桌面名长度异常: %d", nameLen)
	}
	name, err := readN(c.br, int(nameLen))
	if err != nil {
		return fmt.Errorf("读取桌面名失败: %w", err)
	}
	c.name = decodeCutText(name)
	c.fb = newFramebuffer(w, h)
	c.setSize(w, h)

	// 5. 按颜色深度的展示偏好请求像素格式(默认 32bpp 小端真彩, 16 位为 16bpp 5-6-5), 后续解码一律按该格式
	reqPF := requestedPixelFormatFor(c.opts.ColorDepth)
	pfReq, err := parsePixelFormat(reqPF)
	if err != nil {
		return err
	}
	if err := c.sendSetPixelFormat(reqPF); err != nil {
		return err
	}
	c.pf = pfReq

	// 6. 声明客户端支持的编码与服务端能力伪编码
	if err := c.sendSetEncodings(c.opts.Quality, c.opts.Compression); err != nil {
		return err
	}
	return nil
}

// negotiateVersion 解析服务端版本串并返回协商后的次版本(3/7/8)。
func negotiateVersion(b []byte) (int, error) {
	s := string(b)
	if len(s) != 12 || !strings.HasPrefix(s, "RFB ") || s[11] != '\n' {
		return 0, fmt.Errorf("非 RFB 协议响应: %q", strings.TrimSpace(s))
	}
	maj, err1 := strconv.Atoi(strings.TrimSpace(s[4:7]))
	min, err2 := strconv.Atoi(strings.TrimSpace(s[8:11]))
	if err1 != nil || err2 != nil || maj <= 0 || min < 0 {
		return 0, fmt.Errorf("无法解析 RFB 版本: %q", strings.TrimSpace(s))
	}
	if maj != 3 {
		return 0, fmt.Errorf("不支持的 RFB 版本: %d.%d", maj, min)
	}
	switch {
	case min >= 8:
		return 8, nil
	case min == 7:
		return 7, nil
	default:
		return 3, nil
	}
}

// security 完成安全类型选择与 VNC 密码认证(不记录密码/挑战/响应)。
func (c *Client) security(password string) error {
	mode := strings.ToLower(strings.TrimSpace(c.opts.AuthMode))
	if mode == "" {
		mode = AuthModeAuto
	}
	if c.minor == 3 {
		// RFB 3.3: 服务端直接下发 U32 安全类型(单选项)
		var buf [4]byte
		if _, err := io.ReadFull(c.br, buf[:]); err != nil {
			return fmt.Errorf("读取安全类型失败: %w", err)
		}
		typ := binary.BigEndian.Uint32(buf[:])
		switch typ {
		case 0:
			return errors.New("服务端拒绝连接: " + c.readReason())
		case 1:
			if mode == AuthModeVNC {
				return errors.New("服务端不需要密码认证, 请将认证方式改为「自动」或「无认证」")
			}
			return nil
		case 2:
			if mode == AuthModeNone {
				return errors.New("服务端要求 VNC 密码认证, 请将认证方式改为「自动」或「VNC 密码」")
			}
			if err := c.vncAuth(password); err != nil {
				return err
			}
			var res [4]byte
			if _, err := io.ReadFull(c.br, res[:]); err != nil {
				return errors.New("VNC 密码认证失败或服务端已关闭连接")
			}
			if binary.BigEndian.Uint32(res[:]) != 0 {
				return errors.New("VNC 密码认证失败(请检查密码, 注意 VNC 密码仅前 8 位有效)")
			}
			return nil
		default:
			return fmt.Errorf("服务端要求不支持的安全类型: %d(当前仅支持无认证与 VNC 密码认证)", typ)
		}
	}

	// RFB 3.7 / 3.8: 服务端下发安全类型列表
	n, err := readU8(c.br)
	if err != nil {
		return fmt.Errorf("读取安全类型数量失败: %w", err)
	}
	if n == 0 {
		return errors.New("服务端拒绝连接: " + c.readReason())
	}
	types, err := readN(c.br, int(n))
	if err != nil {
		return fmt.Errorf("读取安全类型列表失败: %w", err)
	}
	picked, err := chooseSecurity(types, mode)
	if err != nil {
		return err
	}
	if _, err := c.conn.Write([]byte{picked}); err != nil {
		return fmt.Errorf("发送安全类型选择失败: %w", err)
	}
	if picked == 2 {
		if err := c.vncAuth(password); err != nil {
			return err
		}
	}
	// 3.8 所有安全类型均有 SecurityResult; 3.7 仅 VNC 认证有
	if c.minor >= 8 || picked == 2 {
		var res [4]byte
		if _, err := io.ReadFull(c.br, res[:]); err != nil {
			return fmt.Errorf("读取安全校验结果失败: %w", err)
		}
		if binary.BigEndian.Uint32(res[:]) != 0 {
			if c.minor >= 8 {
				reason := c.readReason()
				if reason != "" && reason != "未提供原因" {
					return fmt.Errorf("认证失败: %s", reason)
				}
			}
			if picked == 2 {
				return errors.New("VNC 密码认证失败(请检查密码, 注意 VNC 密码仅前 8 位有效)")
			}
			return errors.New("安全协商失败")
		}
	}
	return nil
}

// chooseSecurity 按认证方式选择安全类型。
func chooseSecurity(types []byte, mode string) (byte, error) {
	has := func(t byte) bool {
		for _, x := range types {
			if x == t {
				return true
			}
		}
		return false
	}
	switch mode {
	case AuthModeNone:
		if has(1) {
			return 1, nil
		}
		return 0, fmt.Errorf("服务端未提供无认证方式(可用: %s)", securityTypeNames(types))
	case AuthModeVNC:
		if has(2) {
			return 2, nil
		}
		return 0, fmt.Errorf("服务端未提供 VNC 密码认证(可用: %s)", securityTypeNames(types))
	default:
		if has(1) {
			return 1, nil
		}
		if has(2) {
			return 2, nil
		}
		return 0, fmt.Errorf("服务端未提供受支持的安全类型(可用: %s; 当前仅支持无认证与 VNC 密码认证)", securityTypeNames(types))
	}
}

func securityTypeNames(types []byte) string {
	if len(types) == 0 {
		return "无"
	}
	names := make([]string, 0, len(types))
	for _, t := range types {
		switch t {
		case 1:
			names = append(names, "无认证(1)")
		case 2:
			names = append(names, "VNC密码(2)")
		case 16:
			names = append(names, "Tight(16)")
		case 18:
			names = append(names, "TLS(18)")
		case 19:
			names = append(names, "VeNCrypt(19)")
		case 20:
			names = append(names, "SASL(20)")
		case 21:
			names = append(names, "ARD(21)")
		default:
			names = append(names, strconv.Itoa(int(t)))
		}
	}
	return strings.Join(names, ", ")
}

// vncAuth 读取 16 字节挑战并回送 DES 加密响应。
func (c *Client) vncAuth(password string) error {
	challenge, err := readN(c.br, 16)
	if err != nil {
		return fmt.Errorf("读取 VNC 认证挑战失败: %w", err)
	}
	resp, err := vncAuthResponse(password, challenge)
	if err != nil {
		return err
	}
	if _, err := c.conn.Write(resp); err != nil {
		return fmt.Errorf("发送 VNC 认证响应失败: %w", err)
	}
	return nil
}

// readReason 读取服务端拒绝原因(U32 长度 + 文本), 异常时返回占位文案。
func (c *Client) readReason() string {
	var b [4]byte
	if _, err := io.ReadFull(c.br, b[:]); err != nil {
		return "未提供原因"
	}
	n := binary.BigEndian.Uint32(b[:])
	if n == 0 || n > 1<<20 {
		return "未提供原因"
	}
	data, err := readN(c.br, int(n))
	if err != nil {
		return "未提供原因"
	}
	t := strings.TrimSpace(decodeCutText(data))
	if t == "" {
		return "未提供原因"
	}
	return t
}

// sendSetPixelFormat 发送 SetPixelFormat(统一转 32bpp 小端真彩色或 16bpp 真彩色)。
func (c *Client) sendSetPixelFormat(pfBytes []byte) error {
	msg := make([]byte, 20)
	msg[0] = 0
	copy(msg[4:], pfBytes)
	return c.write(msg)
}

// encodingList 构造 SetEncodings 列表: 优先压缩编码, 附带桌面尺寸伪编码与 Tight 画质/压缩等级。
func encodingList(quality, compression int) []int32 {
	list := []int32{encTight, encZRLE, encHextile, encCopyRect, encRaw, encDesktopSize}
	if quality >= 1 && quality <= 9 {
		// Tight QualityLevel: -32(0) .. -23(9)
		list = append(list, int32(-32+quality))
	}
	if compression >= 1 && compression <= 9 {
		// Tight CompressLevel: -256(0) .. -247(9)
		list = append(list, int32(-256+compression))
	}
	return list
}

// sendSetEncodings 发送 SetEncodings。
func (c *Client) sendSetEncodings(quality, compression int) error {
	encs := encodingList(quality, compression)
	buf := make([]byte, 4+4*len(encs))
	buf[0] = 2
	binary.BigEndian.PutUint16(buf[2:4], uint16(len(encs)))
	for i, e := range encs {
		binary.BigEndian.PutUint32(buf[4+i*4:], uint32(e))
	}
	return c.write(buf)
}

// write 线程安全写连接。
func (c *Client) write(b []byte) error {
	if c.closed.Load() {
		return errors.New("VNC 连接已关闭")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return errors.New("VNC 连接已关闭")
	}
	for len(b) > 0 {
		n, err := c.conn.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (c *Client) setSize(w, h int) {
	c.dimMu.Lock()
	c.w, c.h = w, h
	c.dimMu.Unlock()
}

// Size 返回当前远端桌面尺寸。
func (c *Client) Size() (int, int) {
	c.dimMu.RLock()
	defer c.dimMu.RUnlock()
	return c.w, c.h
}

// DesktopName 返回服务端下发的桌面名。
func (c *Client) DesktopName() string { return c.name }

// Closed 是否已主动关闭。
func (c *Client) Closed() bool { return c.closed.Load() }

// SetReadOnly 运行时切换只读模式(只读时拒绝鼠标/键盘/剪贴板发送)。
func (c *Client) SetReadOnly(v bool) { c.readOnly.Store(v) }

// Close 关闭连接(幂等), 使 Run 读循环返回。
func (c *Client) Close() {
	if c.closed.Swap(true) {
		return
	}
	_ = c.conn.Close()
}

// RequestUpdate 发送 FramebufferUpdateRequest(请求全屏区域)。
func (c *Client) RequestUpdate(incremental bool) error {
	w, h := c.Size()
	if w <= 0 || h <= 0 {
		return errors.New("远端桌面尺寸无效")
	}
	var buf [10]byte
	buf[0] = 3
	if incremental {
		buf[1] = 1
	}
	binary.BigEndian.PutUint16(buf[6:8], uint16(w))
	binary.BigEndian.PutUint16(buf[8:10], uint16(h))
	return c.write(buf[:])
}

// UpdateEncodings 运行时更新 Tight 画质/压缩等级并请求一次全屏刷新。
func (c *Client) UpdateEncodings(quality, compression int) error {
	if quality < 0 {
		quality = 0
	}
	if quality > 9 {
		quality = 9
	}
	if compression < 0 {
		compression = 0
	}
	if compression > 9 {
		compression = 9
	}
	if err := c.sendSetEncodings(quality, compression); err != nil {
		return err
	}
	return c.RequestUpdate(false)
}

// SendPointer 发送鼠标事件; mask: bit0 左键, bit1 中键, bit2 右键, bit3 滚轮下, bit4 滚轮上。
func (c *Client) SendPointer(mask uint8, x, y int) error {
	if c.readOnly.Load() {
		return errors.New("只读模式下已禁用鼠标输入")
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x > 65535 {
		x = 65535
	}
	if y > 65535 {
		y = 65535
	}
	var buf [6]byte
	buf[0] = 5
	buf[1] = mask
	binary.BigEndian.PutUint16(buf[2:4], uint16(x))
	binary.BigEndian.PutUint16(buf[4:6], uint16(y))
	return c.write(buf[:])
}

// SendKey 发送键盘事件(keysym 为 X11 keysym)。
func (c *Client) SendKey(keysym uint32, down bool) error {
	if c.readOnly.Load() {
		return errors.New("只读模式下已禁用键盘输入")
	}
	if keysym == 0 {
		return nil
	}
	var buf [8]byte
	buf[0] = 4
	if down {
		buf[1] = 1
	}
	binary.BigEndian.PutUint32(buf[4:8], keysym)
	return c.write(buf[:])
}

// SendClientCutText 发送本地剪贴板文本(ClientCutText, UTF-8 字节)。
func (c *Client) SendClientCutText(text string) error {
	if c.readOnly.Load() {
		return errors.New("只读模式下已禁用剪贴板发送")
	}
	if len(text) > 4<<20 {
		return errors.New("剪贴板文本过长(超过 4MB)")
	}
	data := []byte(text)
	buf := make([]byte, 8+len(data))
	buf[0] = 6
	binary.BigEndian.PutUint32(buf[4:8], uint32(len(data)))
	copy(buf[8:], data)
	return c.write(buf)
}

// Run 处理服务端消息直到连接关闭/出错。被 Close 主动关闭时返回 nil。
func (c *Client) Run() error {
	if err := c.RequestUpdate(false); err != nil {
		if c.closed.Load() {
			return nil
		}
		return fmt.Errorf("请求首帧失败: %w", err)
	}
	for {
		typ, err := readU8(c.br)
		if err != nil {
			if c.closed.Load() {
				return nil
			}
			return fmt.Errorf("读取 VNC 消息失败: %w", err)
		}
		switch typ {
		case 0: // FramebufferUpdate
			if err := c.readFramebufferUpdate(); err != nil {
				if c.closed.Load() {
					return nil
				}
				return err
			}
		case 1: // SetColourMapEntries(真彩色下不会用到, 仅消费保持同步)
			if err := c.skipColourMap(); err != nil {
				if c.closed.Load() {
					return nil
				}
				return fmt.Errorf("读取调色板消息失败: %w", err)
			}
		case 2: // Bell
			if c.cbs.OnBell != nil {
				c.cbs.OnBell()
			}
		case 3: // ServerCutText
			if err := c.readServerCutText(); err != nil {
				if c.closed.Load() {
					return nil
				}
				return fmt.Errorf("读取远端剪贴板失败: %w", err)
			}
		default:
			return fmt.Errorf("未知的 RFB 服务端消息类型: %d", typ)
		}
	}
}

func (c *Client) skipColourMap() error {
	var hdr [5]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint16(hdr[3:5]))
	_, err := readN(c.br, n*6)
	return err
}

// readServerCutText 读取 ServerCutText 并回调。
func (c *Client) readServerCutText() error {
	var hdr [7]byte // 3 字节填充 + U32 长度
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[3:7])
	if n > 16<<20 {
		return fmt.Errorf("剪贴板数据过长: %d", n)
	}
	data, err := readN(c.br, int(n))
	if err != nil {
		return err
	}
	if c.cbs.OnClipboard != nil {
		c.cbs.OnClipboard(decodeCutText(data))
	}
	return nil
}

// decodeCutText 解码剪贴板文本: 优先按 UTF-8, 非法时按 Latin-1 转码。
func decodeCutText(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	runes := make([]rune, len(data))
	for i, b := range data {
		runes[i] = rune(b)
	}
	return string(runes)
}

// readFramebufferUpdate 处理一次 FramebufferUpdate: 解码全部矩形到帧缓冲并回调, 随后请求下一帧。
func (c *Client) readFramebufferUpdate() error {
	// 1 字节填充 + U16 矩形数量
	var hdr [3]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return fmt.Errorf("读取 FramebufferUpdate 头失败: %w", err)
	}
	numRects := int(binary.BigEndian.Uint16(hdr[1:3]))
	rects := make([]RectUpdate, 0, numRects)
	sizeChanged := false

	for i := 0; i < numRects; i++ {
		var rh [12]byte
		if _, err := io.ReadFull(c.br, rh[:]); err != nil {
			return fmt.Errorf("读取矩形头失败: %w", err)
		}
		x := int(binary.BigEndian.Uint16(rh[0:2]))
		y := int(binary.BigEndian.Uint16(rh[2:4]))
		w := int(binary.BigEndian.Uint16(rh[4:6]))
		h := int(binary.BigEndian.Uint16(rh[6:8]))
		enc := int32(binary.BigEndian.Uint32(rh[8:12]))

		switch enc {
		case encDesktopSize:
			// 伪矩形: x/y 忽略, w/h 为新桌面尺寸
			if w <= 0 || h <= 0 || w > maxDim || h > maxDim || w*h > maxPixels {
				return fmt.Errorf("远端桌面尺寸异常: %dx%d", w, h)
			}
			c.fb.resize(w, h)
			c.setSize(w, h)
			sizeChanged = true
			continue
		case encLastRect:
			// 伪矩形: 矩形列表提前结束
			i = numRects
			continue
		case encRaw, encCopyRect, encHextile, encZRLE, encTight:
			if w <= 0 || h <= 0 || w > maxDim || h > maxDim || w*h > maxPixels {
				return fmt.Errorf("矩形尺寸异常: %dx%d", w, h)
			}
			rgba, err := c.decodeRect(enc, x, y, w, h)
			if err != nil {
				return fmt.Errorf("解码矩形失败(编码 %d, %dx%d): %w", enc, w, h, err)
			}
			if enc != encCopyRect {
				c.fb.blit(x, y, w, h, rgba)
			}
			rects = append(rects, RectUpdate{X: x, Y: y, W: w, H: h, RGBA: rgba})
		default:
			return fmt.Errorf("服务端使用了未声明的编码: %d", enc)
		}
	}

	if sizeChanged {
		// 尺寸变化后旧坐标矩形已无效; 清空并立即请求整屏刷新(前端先收到尺寸变化)
		rects = rects[:0]
	}
	w, h := c.Size()
	if c.cbs.OnFrame != nil {
		c.cbs.OnFrame(w, h, rects)
	}
	// 尺寸变化后请求非增量整屏, 否则增量请求下一帧
	return c.RequestUpdate(!sizeChanged)
}

// decodeRect 按编码解码一个矩形, 返回 RGBA 数据(Raw/Hextile/ZRLE/Tight 需写入帧缓冲, 由调用方负责)。
func (c *Client) decodeRect(enc int32, x, y, w, h int) ([]byte, error) {
	switch enc {
	case encRaw:
		return decodeRaw(c.br, c.pf, w, h)
	case encCopyRect:
		var cp [4]byte
		if _, err := io.ReadFull(c.br, cp[:]); err != nil {
			return nil, err
		}
		sx := int(binary.BigEndian.Uint16(cp[0:2]))
		sy := int(binary.BigEndian.Uint16(cp[2:4]))
		c.fb.copyRect(sx, sy, x, y, w, h)
		return c.fb.region(x, y, w, h), nil
	case encHextile:
		return decodeHextile(c.br, c.pf, w, h)
	case encZRLE:
		if c.zrle == nil {
			zr, err := newZRLEDecoder(c.br)
			if err != nil {
				return nil, fmt.Errorf("ZRLE zlib 初始化失败: %w", err)
			}
			c.zrle = zr
		}
		return c.zrle.decode(c.pf, w, h)
	case encTight:
		if c.tight == nil {
			c.tight = &tightDecoder{}
		}
		return c.tight.decode(c.br, c.pf, w, h)
	default:
		return nil, fmt.Errorf("不支持的编码: %d", enc)
	}
}
