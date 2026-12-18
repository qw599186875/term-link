package serversx

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"termlink/backend/model"
)

// freeUDPPort 申请一个临时 UDP 端口(用于测试)。
func freeUDPPort(t *testing.T) uint16 {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("申请 UDP 端口失败: %v", err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()
	return uint16(port)
}

// startTestTFTP 启动测试用 TFTP 服务并返回管理器与地址。
func startTestTFTP(t *testing.T, root string, bufSize uint32) (*Manager, string, uint16) {
	t.Helper()
	port := freeUDPPort(t)
	m := NewManager()
	cfg := model.ServerConfig{
		ID: "tftp-test", ServerType: model.ServerTFTP, Port: port,
		TFTPRoot: root, TFTPBind: "127.0.0.1", TFTPBufSize: bufSize,
		TFTPShowDownloadOK: true, TFTPShowUploadOK: true,
	}
	if err := m.Start(cfg); err != nil {
		t.Fatalf("启动 TFTP 失败: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(cfg.ID) })
	return m, net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))), port
}

// buildTFTPRequest 构造 RRQ/WRQ 报文。
func buildTFTPRequest(op uint16, filename, mode string, kvs ...string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, op)
	b.WriteString(filename)
	b.WriteByte(0)
	b.WriteString(mode)
	b.WriteByte(0)
	for _, kv := range kvs {
		p := strings.SplitN(kv, "=", 2)
		b.WriteString(p[0])
		b.WriteByte(0)
		b.WriteString(p[1])
		b.WriteByte(0)
	}
	return b.Bytes()
}

// tftpTestClient 未连接的 UDP 客户端(服务端传输使用新端口作为 TID)。
type tftpTestClient struct {
	t      *testing.T
	c      *net.UDPConn
	server *net.UDPAddr
	tid    *net.UDPAddr
}

func newTFTPTestClient(t *testing.T, addr string) *tftpTestClient {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("创建 UDP 客户端失败: %v", err)
	}
	srv, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return &tftpTestClient{t: t, c: c, server: srv, tid: srv}
}

func (c *tftpTestClient) close() { _ = c.c.Close() }

// sendToServer 发送到初始监听端口(请求)。
func (c *tftpTestClient) sendToServer(b []byte) {
	c.t.Helper()
	if _, err := c.c.WriteToUDP(b, c.server); err != nil {
		c.t.Fatalf("发送请求失败: %v", err)
	}
}

// send 发送到最近一次收到报文的地址(传输 TID)。
func (c *tftpTestClient) send(b []byte) {
	c.t.Helper()
	if _, err := c.c.WriteToUDP(b, c.tid); err != nil {
		c.t.Fatalf("发送应答失败: %v", err)
	}
}

// read 读取一个报文并记录服务端 TID, 返回操作码与负载(去掉操作码)。
func (c *tftpTestClient) read() (uint16, []byte) {
	c.t.Helper()
	_ = c.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 70000)
	n, addr, err := c.c.ReadFromUDP(buf)
	if err != nil {
		c.t.Fatalf("读 UDP 包失败: %v", err)
	}
	if n < 4 {
		c.t.Fatalf("UDP 包过短: %d", n)
	}
	c.tid = addr
	return binary.BigEndian.Uint16(buf[:2]), buf[2:n]
}

func TestTFTPDownloadWithOptions(t *testing.T) {
	root := t.TempDir()
	content := make([]byte, 1500)
	for i := range content {
		content[i] = byte(i % 251)
	}
	if err := os.WriteFile(filepath.Join(root, "hello.bin"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	m, addr, _ := startTestTFTP(t, root, 4096)
	c := newTFTPTestClient(t, addr)
	defer c.close()

	c.sendToServer(buildTFTPRequest(tftpOpRRQ, "hello.bin", "octet", "blksize=1024", "tsize=0"))
	// 期望 OACK: blksize=1024, tsize=1500
	op, payload := c.read()
	if op != tftpOpOACK {
		t.Fatalf("期望 OACK(6), 实际 %d (%q)", op, payload)
	}
	if !strings.Contains(string(payload), "blksize\x001024") || !strings.Contains(string(payload), "tsize\x001500") {
		t.Fatalf("OACK 内容异常: %q", payload)
	}
	c.send(tftpAckPacket(0))
	var got []byte
	expectBlock := uint16(1)
	for {
		op, payload = c.read()
		if op != tftpOpDATA {
			t.Fatalf("期望 DATA, 实际 %d", op)
		}
		block := binary.BigEndian.Uint16(payload[:2])
		if block != expectBlock {
			t.Fatalf("块号 %d, 期望 %d", block, expectBlock)
		}
		data := payload[2:]
		got = append(got, data...)
		c.send(tftpAckPacket(block))
		if len(data) < 1024 {
			break
		}
		expectBlock++
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("下载内容不一致: 期望 %d 字节, 实际 %d 字节", len(content), len(got))
	}
	// 等待服务端写完日志
	time.Sleep(50 * time.Millisecond)
	logs := strings.Join(m.Logs("tftp-test"), "\n")
	if !strings.Contains(logs, "TFTP 下载完成: hello.bin") {
		t.Errorf("缺少下载日志: %s", logs)
	}
}

func TestTFTPDownloadNoOptions(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "small.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, addr, _ := startTestTFTP(t, root, 512)
	c := newTFTPTestClient(t, addr)
	defer c.close()
	c.sendToServer(buildTFTPRequest(tftpOpRRQ, "small.txt", "octet"))
	op, payload := c.read()
	if op != tftpOpDATA || len(payload) < 2 || binary.BigEndian.Uint16(payload[:2]) != 1 {
		t.Fatalf("期望 DATA 块 1, 实际 op=%d payload=%q", op, payload)
	}
	if string(payload[2:]) != "hi" {
		t.Fatalf("数据异常: %q", payload[2:])
	}
	c.send(tftpAckPacket(1))
}

func TestTFTPUpload(t *testing.T) {
	root := t.TempDir()
	_, addr, _ := startTestTFTP(t, root, 4096)
	c := newTFTPTestClient(t, addr)
	defer c.close()
	c.sendToServer(buildTFTPRequest(tftpOpWRQ, "up/sub.bin", "octet", "blksize=512"))
	op, payload := c.read()
	if op != tftpOpOACK || !strings.Contains(string(payload), "blksize\x00512") {
		t.Fatalf("期望 OACK blksize=512, 实际 op=%d payload=%q", op, payload)
	}
	block1 := bytes.Repeat([]byte("A"), 512)
	block2 := []byte("tail-data")
	c.send(tftpDataPacket(1, block1))
	op, payload = c.read()
	if op != tftpOpACK || len(payload) < 2 || binary.BigEndian.Uint16(payload[:2]) != 1 {
		t.Fatalf("期望 ACK 1, 实际 op=%d payload=%q", op, payload)
	}
	c.send(tftpDataPacket(2, block2))
	op, payload = c.read()
	if op != tftpOpACK || len(payload) < 2 || binary.BigEndian.Uint16(payload[:2]) != 2 {
		t.Fatalf("期望 ACK 2, 实际 op=%d payload=%q", op, payload)
	}
	time.Sleep(150 * time.Millisecond)
	got, err := os.ReadFile(filepath.Join(root, "up", "sub.bin"))
	if err != nil {
		t.Fatalf("读取上传文件失败: %v", err)
	}
	want := append(append([]byte{}, block1...), block2...)
	if !bytes.Equal(got, want) {
		t.Fatalf("上传内容不一致: 期望 %d 字节, 实际 %d 字节", len(want), len(got))
	}
}

func TestTFTPPathEscapeRejected(t *testing.T) {
	root := t.TempDir()
	_, addr, _ := startTestTFTP(t, root, 512)
	c := newTFTPTestClient(t, addr)
	defer c.close()
	// 盘符路径应被直接拒绝(错误码 2 Access violation)
	c.sendToServer(buildTFTPRequest(tftpOpRRQ, "C:/Windows/win.ini", "octet"))
	op, _ := c.read()
	if op != tftpOpERROR {
		t.Fatalf("期望 ERROR(5), 实际 %d", op)
	}
}
