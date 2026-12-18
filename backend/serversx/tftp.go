package serversx

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// TFTP 操作码(RFC 1350/2347)。
const (
	tftpOpRRQ   = 1
	tftpOpWRQ   = 2
	tftpOpDATA  = 3
	tftpOpACK   = 4
	tftpOpERROR = 5
	tftpOpOACK  = 6
)

const (
	tftpDefBlock   = 512
	tftpMaxBlock   = 65464
	tftpRetries    = 5
	tftpRetryDelay = 2 * time.Second
)

// tftpRequest TFTP 读写请求解析结果。
type tftpRequest struct {
	op       uint16
	filename string
	mode     string
	opts     map[string]string
	order    []string // 选项原始顺序, 用于 OACK 按序回复
}

// parseTFTPRequest 解析 RRQ/WRQ 报文: opcode + filename\0 + mode\0 + [opt\0 val\0]*。
func parseTFTPRequest(pkt []byte) (*tftpRequest, error) {
	if len(pkt) < 4 {
		return nil, errors.New("报文过短")
	}
	op := binary.BigEndian.Uint16(pkt[:2])
	if op != tftpOpRRQ && op != tftpOpWRQ {
		return nil, fmt.Errorf("不支持的操作码 %d", op)
	}
	parts := bytes.Split(pkt[2:], []byte{0})
	// 末尾通常有一个空段(结尾 0 字节), 过滤后按顺序取字段
	fields := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		fields = append(fields, string(p))
	}
	if len(fields) < 2 {
		return nil, errors.New("缺少文件名或传输模式")
	}
	req := &tftpRequest{op: op, filename: fields[0], mode: strings.ToLower(fields[1]), opts: map[string]string{}}
	for i := 2; i+1 < len(fields); i += 2 {
		k := strings.ToLower(fields[i])
		if _, dup := req.opts[k]; !dup {
			req.order = append(req.order, k)
		}
		req.opts[k] = fields[i+1]
	}
	return req, nil
}

func tftpErrorPacket(code uint16, msg string) []byte {
	if len(msg) > 256 {
		msg = msg[:256]
	}
	buf := make([]byte, 4+len(msg)+1)
	binary.BigEndian.PutUint16(buf[:2], tftpOpERROR)
	binary.BigEndian.PutUint16(buf[2:4], code)
	copy(buf[4:], msg)
	return buf
}

func tftpDataPacket(block uint16, data []byte) []byte {
	buf := make([]byte, 4+len(data))
	binary.BigEndian.PutUint16(buf[:2], tftpOpDATA)
	binary.BigEndian.PutUint16(buf[2:4], block)
	copy(buf[4:], data)
	return buf
}

func tftpAckPacket(block uint16) []byte {
	buf := make([]byte, 4)
	binary.BigEndian.PutUint16(buf[:2], tftpOpACK)
	binary.BigEndian.PutUint16(buf[2:4], block)
	return buf
}

func tftpOACKPacket(o *tftpRequest, blk int, tsize int64) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(tftpOpOACK))
	// 只回显协商成功的选项, 按客户端请求顺序
	for _, k := range o.order {
		switch k {
		case "blksize":
			b.WriteString("blksize\x00" + strconv.Itoa(blk) + "\x00")
		case "tsize":
			if tsize >= 0 {
				b.WriteString("tsize\x00" + strconv.FormatInt(tsize, 10) + "\x00")
			}
		case "timeout":
			b.WriteString("timeout\x00" + o.opts[k] + "\x00")
		}
	}
	return b.Bytes()
}

// startTFTP 启动 TFTP 服务端(RRQ 下载 / WRQ 上传, octet 模式, 支持 blksize/tsize/timeout 选项)。
func (m *Manager) startTFTP(ctx context.Context, r *runner) error {
	root := r.cfg.TFTPRoot
	if root == "" {
		root = filepath.Join(os.TempDir(), "termlink-tftp-root")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	pc, err := net.ListenPacket("udp", hostPort(r.cfg.TFTPBind, r.cfg.Port))
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		_ = pc.Close()
	}()
	go func() {
		defer close(r.done)
		m.addLog(r, "info", fmt.Sprintf("TFTP 监听: udp://%s 根目录 %s", pc.LocalAddr(), root))
		buf := make([]byte, 65536)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			pkt := append([]byte(nil), buf[:n]...)
			go m.handleTFTPRequest(r, root, addr, pkt)
		}
	}()
	return nil
}

// handleTFTPRequest 处理一次 RRQ/WRQ(每个传输使用独立 UDP 端口作为 TID)。
func (m *Manager) handleTFTPRequest(r *runner, root string, addr net.Addr, pkt []byte) {
	req, err := parseTFTPRequest(pkt)
	if err != nil {
		return
	}
	// 新开一个临时 UDP socket 与客户端通信(新 TID)
	conn, err := net.DialUDP("udp", nil, addr.(*net.UDPAddr))
	if err != nil {
		m.addLog(r, "error", fmt.Sprintf("TFTP 建立会话失败: %v", err))
		return
	}
	defer conn.Close()

	full, err := resolveUnder(root, req.filename)
	if err != nil {
		_, _ = conn.Write(tftpErrorPacket(2, "Access violation"))
		m.addLog(r, "warn", fmt.Sprintf("TFTP 拒绝越界访问: %s (%s)", req.filename, addr))
		return
	}
	// 协商块大小: 默认 512, 客户端请求时取 min(请求值, 配置上限)
	maxBlock := int(r.cfg.TFTPBufSize)
	if maxBlock < tftpDefBlock {
		maxBlock = tftpDefBlock
	}
	if maxBlock > tftpMaxBlock {
		maxBlock = tftpMaxBlock
	}
	blkSize := tftpDefBlock
	negotiated := false
	if v, ok := req.opts["blksize"]; ok {
		if n, perr := strconv.Atoi(v); perr == nil && n >= 8 {
			if n > maxBlock {
				n = maxBlock
			}
			blkSize = n
			negotiated = true
		}
	}
	if _, ok := req.opts["tsize"]; ok {
		negotiated = true
	}
	if _, ok := req.opts["timeout"]; ok {
		negotiated = true
	}

	if req.op == tftpOpRRQ {
		m.tftpSendFile(r, conn, req, full, blkSize, negotiated)
	} else {
		m.tftpRecvFile(r, conn, req, full, blkSize, negotiated)
	}
}

// tftpWaitPacket 等待应答报文(带超时), 返回操作码与负载。
func tftpWaitPacket(conn *net.UDPConn, timeout time.Duration) (uint16, []byte, error) {
	buf := make([]byte, 65536)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(timeout))
		n, err := conn.Read(buf)
		if err != nil {
			return 0, nil, err
		}
		if n < 2 {
			continue
		}
		op := binary.BigEndian.Uint16(buf[:2])
		if op == tftpOpERROR {
			return op, nil, errors.New("客户端返回错误")
		}
		return op, append([]byte(nil), buf[2:n]...), nil
	}
}

// tftpWaitAck 等待指定块号的 ACK(超时重发由调用方处理)。
func tftpWaitAck(conn *net.UDPConn, block uint16) bool {
	op, payload, err := tftpWaitPacket(conn, tftpRetryDelay)
	if err != nil || op != tftpOpACK || len(payload) < 2 {
		return false
	}
	return binary.BigEndian.Uint16(payload[:2]) == block
}

// tftpSendFile 处理 RRQ: 发送 OACK(可选) 后按块发送文件内容并等待 ACK。
func (m *Manager) tftpSendFile(r *runner, conn *net.UDPConn, req *tftpRequest, full string, blkSize int, negotiated bool) {
	f, err := os.Open(full)
	if err != nil {
		_, _ = conn.Write(tftpErrorPacket(1, "File not found"))
		if r.cfg.TFTPShowDownloadOK {
			m.addLog(r, "warn", fmt.Sprintf("TFTP 下载失败 %s: %v", req.filename, err))
		}
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		_, _ = conn.Write(tftpErrorPacket(1, "File not found"))
		return
	}
	if negotiated {
		tsize := int64(-1)
		if _, ok := req.opts["tsize"]; ok {
			tsize = st.Size()
		}
		oack := tftpOACKPacket(req, blkSize, tsize)
		for i := 0; i < tftpRetries; i++ {
			if _, err = conn.Write(oack); err != nil {
				return
			}
			if op, payload, werr := tftpWaitPacket(conn, tftpRetryDelay); werr == nil && op == tftpOpACK && len(payload) >= 2 && binary.BigEndian.Uint16(payload[:2]) == 0 {
				break
			}
			if i == tftpRetries-1 {
				return
			}
		}
	}
	buf := make([]byte, blkSize)
	var block uint16
	for {
		n, rerr := io.ReadFull(f, buf)
		if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
			m.addLog(r, "error", fmt.Sprintf("TFTP 读取文件失败 %s: %v", req.filename, rerr))
			return
		}
		block++
		pkt := tftpDataPacket(block, buf[:n])
		acked := false
		for i := 0; i < tftpRetries; i++ {
			if _, werr := conn.Write(pkt); werr != nil {
				return
			}
			if tftpWaitAck(conn, block) {
				acked = true
				break
			}
		}
		if !acked {
			m.addLog(r, "warn", fmt.Sprintf("TFTP 下载超时 %s (块 %d)", req.filename, block))
			return
		}
		if n < blkSize {
			break
		}
		if rerr == io.EOF {
			break
		}
	}
	if r.cfg.TFTPShowDownloadOK {
		m.addLog(r, "info", fmt.Sprintf("TFTP 下载完成: %s (%d 字节, 块大小 %d)", req.filename, st.Size(), blkSize))
	}
}

// tftpRecvFile 处理 WRQ: 发送 OACK 或 ACK 0, 接收 DATA 并写文件, 每块回 ACK。
func (m *Manager) tftpRecvFile(r *runner, conn *net.UDPConn, req *tftpRequest, full string, blkSize int, negotiated bool) {
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		_, _ = conn.Write(tftpErrorPacket(2, "Access violation"))
		return
	}
	f, err := os.Create(full)
	if err != nil {
		_, _ = conn.Write(tftpErrorPacket(2, "Access violation"))
		m.addLog(r, "warn", fmt.Sprintf("TFTP 上传失败 %s: %v", req.filename, err))
		return
	}
	defer f.Close()
	if negotiated {
		tsize := int64(-1)
		if v, ok := req.opts["tsize"]; ok {
			if n, perr := strconv.ParseInt(v, 10, 64); perr == nil {
				tsize = n
			}
		}
		oack := tftpOACKPacket(req, blkSize, tsize)
		if _, err = conn.Write(oack); err != nil {
			return
		}
	} else {
		if _, err = conn.Write(tftpAckPacket(0)); err != nil {
			return
		}
	}
	var block uint16
	var total int64
	for {
		var op uint16
		var payload []byte
		var werr error
		for i := 0; i < tftpRetries; i++ {
			op, payload, werr = tftpWaitPacket(conn, tftpRetryDelay)
			if werr == nil {
				break
			}
		}
		if werr != nil || op != tftpOpDATA || len(payload) < 2 {
			m.addLog(r, "warn", fmt.Sprintf("TFTP 上传中断 %s: 等待数据超时", req.filename))
			return
		}
		bnum := binary.BigEndian.Uint16(payload[:2])
		if bnum == block {
			// 重复块(ACK 丢失导致), 只重发 ACK
			_, _ = conn.Write(tftpAckPacket(block))
			continue
		}
		if bnum != block+1 {
			_, _ = conn.Write(tftpErrorPacket(5, "Unknown transfer ID"))
			return
		}
		block = bnum
		data := payload[2:]
		if len(data) > 0 {
			if _, err = f.Write(data); err != nil {
				_, _ = conn.Write(tftpErrorPacket(3, "Disk full or allocation exceeded"))
				m.addLog(r, "error", fmt.Sprintf("TFTP 写入失败 %s: %v", req.filename, err))
				return
			}
			total += int64(len(data))
		}
		_, _ = conn.Write(tftpAckPacket(block))
		if len(data) < blkSize {
			break
		}
	}
	if r.cfg.TFTPShowUploadOK {
		m.addLog(r, "info", fmt.Sprintf("TFTP 上传完成: %s (%d 字节)", req.filename, total))
	}
}
