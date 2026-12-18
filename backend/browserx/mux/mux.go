// Package mux 实现「单条 SSH exec 通道多路复用 TCP 代理」的通信协议与端点。
//
// 背景: 当 sshd 禁止 TCP 转发(AllowTcpForwarding no / PermitOpen 拒绝)时, 仍可在
// 一条 session exec 通道的标准输入输出上运行远端小代理(内置 Go helper 或内联 Python3
// 脚本), 由其代为连接目标主机。浏览器并发连接多, 不能每个连接开一条 exec 通道
// (sshd MaxSessions 默认仅 10), 因此在本包内做连接级多路复用与信用窗口流控。
//
// 握手: 双方各写 8 字节 Magic(4) + Version(1) + 保留(3); 读取方允许跳过回调/rc 脚本
// 产生的少量噪声后匹配魔数。
//
// 帧格式(大端):
//
//	type(1) | streamID(4) | payloadLen(4) | payload(payloadLen)
//
// 帧类型:
//
//	OPEN(1):     payload = hostLen(2) + host + port(2)  发起一条到 host:port 的连接
//	OPEN_OK(2):  空                                     远端已建立连接
//	OPEN_ERR(3): payload = 错误信息(UTF-8)              远端建连失败
//	DATA(4):     payload = 数据字节                      流数据
//	WINDOW(5):   payload = uint32 增量                   接收方消费后归还发送额度
//	CLOSE(6):    空                                     发送方关闭/半关闭该流
//
// 流控: 每条流建立时双方各持有 InitialWindow 的发送额度; 发送 DATA 前扣减对应字节数,
// 接收方 Read 消费后回 WINDOW 归还; 远端 socket 写完后同样回 WINDOW。额度限制保证
// 单流缓冲有上限, 大文件下载与交互请求互不挤占。
package mux

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	// Magic 协议魔数(前 4 字节)。
	Magic = "TLBX"
	// Version 当前协议版本。
	Version byte = 1

	// InitialWindow 每条流初始发送额度(字节)。
	InitialWindow uint32 = 256 * 1024
	// MaxDataChunk 单个 DATA 帧最大载荷, 避免单帧过大阻塞其它流。
	MaxDataChunk = 32 * 1024

	// maxPayload 单帧最大载荷保护值, 防止异常/损坏数据导致大内存分配。
	maxPayload = 1 << 20
	// maxHandshakeNoise 握手阶段允许跳过的噪声字节上限(远端 shell/rc 启动输出)。
	maxHandshakeNoise = 8 * 1024
	// openTimeout 等待远端 OPEN_OK/OPEN_ERR 的超时时间。
	openTimeout = 15 * time.Second
)

// 帧类型常量。
const (
	FrameOpen    byte = 1
	FrameOpenOK  byte = 2
	FrameOpenErr byte = 3
	FrameData    byte = 4
	FrameWindow  byte = 5
	FrameClose   byte = 6
)

// handshakeHeaderSize 握手字节数: Magic(4)+Version(1)+保留(3)。
const handshakeHeaderSize = 8

// OpenHandler 处理对端 OPEN 请求并建立到 host:port 的出站连接(仅远端 helper/Python 使用)。
type OpenHandler func(host string, port uint16) (net.Conn, error)

// HandshakeBytes 返回本端应发送的 8 字节握手数据。
func HandshakeBytes() []byte {
	b := make([]byte, handshakeHeaderSize)
	copy(b[0:4], Magic)
	b[4] = Version
	return b
}

// WriteHandshake 向 w 写出手握数据。
func WriteHandshake(w io.Writer) error {
	b := HandshakeBytes()
	n, err := w.Write(b)
	if err == nil && n < len(b) {
		err = io.ErrShortWrite
	}
	return err
}

// ReadHandshake 从 br 读取并校验对端握手。为容忍远端 shell 启动脚本输出的噪声,
// 最多跳过 maxHandshakeNoise 字节后寻找完整的握手序列。
func ReadHandshake(br *bufio.Reader) error {
	target := HandshakeBytes()
	matched := 0
	skipped := 0
	for {
		b, err := br.ReadByte()
		if err != nil {
			return fmt.Errorf("读取握手失败: %w", err)
		}
		if b == target[matched] {
			matched++
			if matched == len(target) {
				return nil
			}
			continue
		}
		// 失配: 若当前字节等于魔数首字节, 则从这里重新开始匹配。
		if b == target[0] {
			matched = 1
			// 已读取但未匹配的字节计入噪声, 防止异常流无限扫描。
			skipped += len(target[:matched]) // 保守计数
		} else {
			matched = 0
			skipped++
		}
		if skipped > maxHandshakeNoise {
			return errors.New("远端未返回代理握手(可能不支持 exec 或被策略限制)")
		}
	}
}

// WriteFrame 写出一帧。payload 长度不能超过 maxPayload。
func WriteFrame(w io.Writer, typ byte, streamID uint32, payload []byte) error {
	if len(payload) > maxPayload {
		return fmt.Errorf("帧载荷过大: %d", len(payload))
	}
	buf := make([]byte, 9+len(payload))
	buf[0] = typ
	binary.BigEndian.PutUint32(buf[1:5], streamID)
	binary.BigEndian.PutUint32(buf[5:9], uint32(len(payload)))
	copy(buf[9:], payload)
	n, err := w.Write(buf)
	if err == nil && n < len(buf) {
		err = io.ErrShortWrite
	}
	return err
}

// ReadFrame 读取一帧并返回帧类型、流 ID 与载荷副本。
func ReadFrame(r io.Reader) (typ byte, streamID uint32, payload []byte, err error) {
	var hdr [9]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, nil, err
	}
	typ = hdr[0]
	streamID = binary.BigEndian.Uint32(hdr[1:5])
	plen := binary.BigEndian.Uint32(hdr[5:9])
	if plen > maxPayload {
		return 0, 0, nil, fmt.Errorf("帧载荷超出上限: %d", plen)
	}
	if plen == 0 {
		return typ, streamID, nil, nil
	}
	payload = make([]byte, plen)
	if _, err = io.ReadFull(r, payload); err != nil {
		return 0, 0, nil, err
	}
	return typ, streamID, payload, nil
}

// EncodeOpen 编码 OPEN 帧载荷: hostLen(2)+host+port(2)。
func EncodeOpen(host string, port uint16) []byte {
	if len(host) > 0xffff {
		host = host[:0xffff]
	}
	b := make([]byte, 2+len(host)+2)
	binary.BigEndian.PutUint16(b[0:2], uint16(len(host)))
	copy(b[2:2+len(host)], host)
	binary.BigEndian.PutUint16(b[2+len(host):], port)
	return b
}

// DecodeOpen 解码 OPEN 帧载荷。
func DecodeOpen(payload []byte) (host string, port uint16, err error) {
	if len(payload) < 4 {
		return "", 0, errors.New("OPEN 载荷过短")
	}
	hlen := int(binary.BigEndian.Uint16(payload[0:2]))
	if hlen == 0 || 2+hlen+2 > len(payload) {
		return "", 0, errors.New("OPEN 载荷格式错误")
	}
	host = string(payload[2 : 2+hlen])
	port = binary.BigEndian.Uint16(payload[2+hlen : 2+hlen+2])
	if port == 0 {
		return "", 0, errors.New("OPEN 目标端口为空")
	}
	return host, port, nil
}

// encodeUint32 编码 WINDOW 增量。
func encodeUint32(n uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, n)
	return b
}

// decodeUint32 解码 WINDOW 增量。
func decodeUint32(b []byte) (uint32, bool) {
	if len(b) < 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[:4]), true
}

// Peer 多路复用端点。一端为本地 TermLink, 另一端为远端 helper/Python 脚本;
// 两端使用同一套协议与流控实现。
type Peer struct {
	br *bufio.Reader
	w  io.Writer

	writeMu sync.Mutex
	mu      sync.Mutex
	streams map[uint32]*Stream
	nextID  uint32
	onOpen  OpenHandler
	closed  bool
	err     error
}

// NewPeer 创建复用端点。r/w 对应 exec 通道的 stdout/stdin。
// onOpen 仅远端侧需要提供(本地侧传 nil, 收到 OPEN 会直接拒绝)。
func NewPeer(r io.Reader, w io.Writer, onOpen OpenHandler) *Peer {
	return &Peer{
		br:      bufio.NewReaderSize(r, 64*1024),
		w:       w,
		streams: make(map[uint32]*Stream),
		nextID:  1,
		onOpen:  onOpen,
	}
}

// Handshake 写出本端握手并校验对端握手。调用方应自行设置超时(例如在独立 goroutine 中调用)。
func (p *Peer) Handshake() error {
	if err := WriteHandshake(p.w); err != nil {
		return fmt.Errorf("发送握手失败: %w", err)
	}
	if err := ReadHandshake(p.br); err != nil {
		return err
	}
	return nil
}

// Run 进入读帧循环, 直到连接关闭或出错。返回后所有流都会收到错误并唤醒等待者。
func (p *Peer) Run() error {
	for {
		typ, id, payload, err := ReadFrame(p.br)
		if err != nil {
			if errors.Is(err, io.EOF) {
				p.fail(io.ErrUnexpectedEOF)
			} else {
				p.fail(err)
			}
			return err
		}
		p.dispatch(typ, id, payload)
	}
}

// Close 标记端点为关闭状态并终止所有未完成流(不关闭底层 r/w, 由调用方关闭 SSH session)。
func (p *Peer) Close() error {
	p.fail(net.ErrClosed)
	return nil
}

// Err 返回端点关闭原因; 端点仍存活时返回 nil。
func (p *Peer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		return nil
	}
	return p.err
}

// fail 记录端点级错误并让全部流与等待中的 Open 立即失败。
func (p *Peer) fail(err error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.err = err
	list := make([]*Stream, 0, len(p.streams))
	for id, st := range p.streams {
		list = append(list, st)
		delete(p.streams, id)
	}
	p.mu.Unlock()
	for _, st := range list {
		st.fail(err)
	}
}

// writeFrame 串行写出一帧; 写失败时让端点整体进入失败状态。
func (p *Peer) writeFrame(typ byte, id uint32, payload []byte) error {
	p.writeMu.Lock()
	err := WriteFrame(p.w, typ, id, payload)
	p.writeMu.Unlock()
	if err != nil {
		p.fail(fmt.Errorf("写入代理通道失败: %w", err))
	}
	return err
}

// dispatch 处理一条已读取的帧。
func (p *Peer) dispatch(typ byte, id uint32, payload []byte) {
	switch typ {
	case FrameOpen:
		host, port, err := DecodeOpen(payload)
		if err != nil {
			_ = p.writeFrame(FrameOpenErr, id, []byte(err.Error()))
			return
		}
		go p.handleOpen(id, host, port)
	case FrameOpenOK:
		if st := p.lookup(id); st != nil && st.openCh != nil {
			select {
			case st.openCh <- nil:
			default:
			}
		}
	case FrameOpenErr:
		if st := p.lookup(id); st != nil && st.openCh != nil {
			msg := string(payload)
			if msg == "" {
				msg = "远端建立连接失败"
			}
			select {
			case st.openCh <- errors.New(msg):
			default:
			}
		}
	case FrameData:
		if st := p.lookup(id); st != nil {
			st.pushData(payload)
		}
	case FrameWindow:
		if n, ok := decodeUint32(payload); ok {
			if st := p.lookup(id); st != nil {
				st.addCredit(n)
			}
		}
	case FrameClose:
		if st := p.lookup(id); st != nil {
			st.markRemoteClosed()
		}
	}
}

// handleOpen 远端侧处理对端发起的建连请求。
func (p *Peer) handleOpen(id uint32, host string, port uint16) {
	if p.onOpen == nil {
		_ = p.writeFrame(FrameOpenErr, id, []byte("当前端不支持发起连接"))
		return
	}
	conn, err := p.onOpen(host, port)
	if err != nil {
		_ = p.writeFrame(FrameOpenErr, id, []byte(err.Error()))
		return
	}
	st := newStream(p, id)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = conn.Close()
		return
	}
	p.streams[id] = st
	p.mu.Unlock()
	if err := p.writeFrame(FrameOpenOK, id, nil); err != nil {
		p.removeStream(id, st)
		_ = conn.Close()
		st.fail(err)
		return
	}
	st.attach(conn)
}

// Open 请求建立一条到 host:port 的远端连接, 返回实现 net.Conn 的流。
func (p *Peer) Open(host string, port uint16) (net.Conn, error) {
	if host == "" || port == 0 {
		return nil, errors.New("目标地址无效")
	}
	p.mu.Lock()
	if p.closed {
		err := p.err
		p.mu.Unlock()
		if err == nil {
			err = net.ErrClosed
		}
		return nil, err
	}
	id := p.nextID
	p.nextID++
	st := newStream(p, id)
	st.openCh = make(chan error, 1)
	p.streams[id] = st
	p.mu.Unlock()

	if err := p.writeFrame(FrameOpen, id, EncodeOpen(host, port)); err != nil {
		p.removeStream(id, st)
		st.fail(err)
		return nil, err
	}
	timer := time.NewTimer(openTimeout)
	defer timer.Stop()
	select {
	case err := <-st.openCh:
		if err != nil {
			p.removeStream(id, st)
			st.fail(err)
			return nil, err
		}
		return st, nil
	case <-timer.C:
		p.removeStream(id, st)
		err := errors.New("远端连接超时")
		st.fail(err)
		_ = p.writeFrame(FrameClose, id, nil)
		return nil, err
	}
}

// lookup 按流 ID 查找流。
func (p *Peer) lookup(id uint32) *Stream {
	p.mu.Lock()
	st := p.streams[id]
	p.mu.Unlock()
	return st
}

// removeStream 移除指定流(仅当表项仍是该流时)。
func (p *Peer) removeStream(id uint32, st *Stream) {
	p.mu.Lock()
	if cur := p.streams[id]; cur == st {
		delete(p.streams, id)
	}
	p.mu.Unlock()
}

// Stream 一条多路复用流, 实现 net.Conn(供本地 SOCKS5 转发或远端 TCP 桥接使用)。
type Stream struct {
	peer *Peer
	id   uint32

	mu         sync.Mutex
	cond       *sync.Cond
	buf        []byte
	readClosed bool
	readErr    error
	closed     bool
	sendCredit uint32
	writeMu    sync.Mutex
	openCh     chan error // 仅 Open 发起端使用: 等待 OPEN_OK/OPEN_ERR
}

// newStream 创建一条初始发送额度为 InitialWindow 的流。
func newStream(p *Peer, id uint32) *Stream {
	st := &Stream{peer: p, id: id, sendCredit: InitialWindow}
	st.cond = sync.NewCond(&st.mu)
	return st
}

// attach 远端侧将流与真实 TCP 连接桥接: 双向拷贝, 结束时关闭流与连接。
func (s *Stream) attach(conn net.Conn) {
	// 远端 TCP → 本地: 读 socket 写入流(发送 DATA 帧)。
	go func() {
		buf := make([]byte, MaxDataChunk)
		for {
			n, err := conn.Read(buf)
			if n > 0 {
				if _, werr := s.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		_ = s.Close()
		_ = conn.Close()
	}()
	// 本地 → 远端 TCP: 从流读取(消费 DATA 帧)写入 socket。
	go func() {
		buf := make([]byte, MaxDataChunk)
		for {
			n, err := s.Read(buf)
			if n > 0 {
				if _, werr := conn.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		_ = s.Close()
		_ = conn.Close()
	}()
}

// pushData 收到对端 DATA 帧, 追加到接收缓冲并唤醒读者。
func (s *Stream) pushData(p []byte) {
	if len(p) == 0 {
		return
	}
	s.mu.Lock()
	if !s.closed && !s.readClosed {
		s.buf = append(s.buf, p...)
	}
	s.cond.Broadcast()
	s.mu.Unlock()
}

// addCredit 收到对端 WINDOW 帧, 归还发送额度。
func (s *Stream) addCredit(n uint32) {
	if n == 0 {
		return
	}
	s.mu.Lock()
	s.sendCredit += n
	s.cond.Broadcast()
	s.mu.Unlock()
}

// markRemoteClosed 收到对端 CLOSE 帧: 标记对端已结束, 读者读完缓冲后得到 EOF。
func (s *Stream) markRemoteClosed() {
	s.mu.Lock()
	s.readClosed = true
	s.cond.Broadcast()
	s.mu.Unlock()
}

// fail 端点失效时让流立即失败。
func (s *Stream) fail(err error) {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		if s.readErr == nil {
			s.readErr = err
		}
		s.readClosed = true
		s.cond.Broadcast()
	}
	ch := s.openCh
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- err:
		default:
		}
	}
}

/** ---------- net.Conn 实现 ---------- */

// Read 读取流数据; 消费后回 WINDOW 帧归还对端发送额度。
func (s *Stream) Read(p []byte) (int, error) {
	s.mu.Lock()
	for len(s.buf) == 0 && !s.readClosed && !s.closed && s.readErr == nil {
		s.cond.Wait()
	}
	if len(s.buf) > 0 {
		n := copy(p, s.buf)
		s.buf = s.buf[n:]
		if len(s.buf) == 0 {
			s.buf = nil
		}
		s.mu.Unlock()
		_ = s.peer.writeFrame(FrameWindow, s.id, encodeUint32(uint32(n)))
		return n, nil
	}
	if s.closed {
		err := s.readErr
		s.mu.Unlock()
		if err == nil {
			err = net.ErrClosed
		}
		return 0, err
	}
	if s.readErr != nil {
		err := s.readErr
		s.mu.Unlock()
		return 0, err
	}
	s.mu.Unlock()
	return 0, io.EOF
}

// Write 写入流数据; 按发送额度分片发送 DATA 帧, 额度不足时等待 WINDOW。
func (s *Stream) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	written := 0
	for len(p) > 0 {
		s.mu.Lock()
		for s.sendCredit == 0 && !s.closed && !s.readClosed && s.readErr == nil {
			s.cond.Wait()
		}
		if s.closed || s.readClosed || s.readErr != nil {
			err := s.readErr
			if err == nil {
				err = net.ErrClosed
			}
			s.mu.Unlock()
			return written, err
		}
		n := uint32(len(p))
		if n > s.sendCredit {
			n = s.sendCredit
		}
		if n > MaxDataChunk {
			n = MaxDataChunk
		}
		s.sendCredit -= n
		s.mu.Unlock()
		if err := s.peer.writeFrame(FrameData, s.id, p[:n]); err != nil {
			return written, err
		}
		written += int(n)
		p = p[n:]
	}
	return written, nil
}

// Close 关闭流: 通知对端并唤醒本端阻塞的读写。可重复调用。
func (s *Stream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cond.Broadcast()
	s.mu.Unlock()
	s.peer.removeStream(s.id, s)
	_ = s.peer.writeFrame(FrameClose, s.id, nil)
	return nil
}

// LocalAddr 返回占位地址(多路复用流没有真实本地地址)。
func (s *Stream) LocalAddr() net.Addr { return muxAddr("tlbx-local") }

// RemoteAddr 返回占位地址。
func (s *Stream) RemoteAddr() net.Addr { return muxAddr("tlbx-remote") }

// SetDeadline 多路复用流不支持截止时间, 保留接口以兼容 net.Conn。
func (s *Stream) SetDeadline(time.Time) error { return nil }

// SetReadDeadline 多路复用流不支持读截止时间。
func (s *Stream) SetReadDeadline(time.Time) error { return nil }

// SetWriteDeadline 多路复用流不支持写截止时间。
func (s *Stream) SetWriteDeadline(time.Time) error { return nil }

// muxAddr 占位 net.Addr。
type muxAddr string

// Network 返回网络名。
func (a muxAddr) Network() string { return "tlbx-mux" }

// String 返回地址文本。
func (a muxAddr) String() string { return string(a) }

// 编译期校验: *Stream 必须实现 net.Conn。
var _ net.Conn = (*Stream)(nil)
