package vncx

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"testing"
)

func testReqPF(t *testing.T) PixelFormat {
	t.Helper()
	pf, err := parsePixelFormat(requestedPixelFormat())
	if err != nil {
		t.Fatalf("解析请求像素格式失败: %v", err)
	}
	return pf
}

func TestPixelFormatCPixel(t *testing.T) {
	pf := testReqPF(t)
	if got := pf.cpixelBytes(); got != 3 {
		t.Fatalf("32bpp/24depth 真彩色 CPIXEL 应为 3 字节, got %d", got)
	}
	// 小端 32bpp: 像素字节 [B,G,R,0], CPIXEL 取低 3 字节 [B,G,R]
	r, g, b := pf.decodeCPixel([]byte{0x33, 0x22, 0x11})
	if r != 0x11 || g != 0x22 || b != 0x33 {
		t.Fatalf("CPIXEL 解码错误: r=%02x g=%02x b=%02x", r, g, b)
	}
	// 完整 4 字节像素(含 alpha 占位)同样解码正确
	r, g, b = pf.decodePixel([]byte{0x33, 0x22, 0x11, 0x00})
	if r != 0x11 || g != 0x22 || b != 0x33 {
		t.Fatalf("PIXEL 解码错误: r=%02x g=%02x b=%02x", r, g, b)
	}
}

func TestDecodeRaw(t *testing.T) {
	pf := testReqPF(t)
	// 2x1: 红 [B=0,G=0,R=255,0] + 绿 [B=0,G=255,R=0,0]
	raw := []byte{0, 0, 255, 0, 0, 255, 0, 0}
	out, err := decodeRaw(bytes.NewReader(raw), pf, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{255, 0, 0, 255, 0, 255, 0, 255}
	if !bytes.Equal(out, want) {
		t.Fatalf("Raw 解码错误: %v", out)
	}
}

func TestDecodeHextileBackgroundInherit(t *testing.T) {
	pf := testReqPF(t)
	// 32x16 = 两个 16x16 tile: 第二个 tile 未指定背景色, 须继承第一个 tile 的蓝色背景
	// tile1: sub=2(BackgroundSpecified) + 蓝色像素 [B=255,G=0,R=0,0]
	// tile2: sub=0(沿用背景, 无子矩形)
	data := []byte{2, 255, 0, 0, 0, 0}
	out, err := decodeHextile(bytes.NewReader(data), pf, 32, 16)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []int{0, 16} {
		i := p * 4
		if out[i] != 0 || out[i+1] != 0 || out[i+2] != 255 || out[i+3] != 255 {
			t.Fatalf("位置 %d 背景色错误: %v", p, out[i:i+4])
		}
	}
}

func TestDecodeHextileSubrects(t *testing.T) {
	pf := testReqPF(t)
	// 16x16 单 tile: sub=2|8|16 (背景 + 子矩形 + 彩色子矩形)
	// 背景白 [255,255,255,0]; 第一个子矩形颜色红 [0,0,255,0], 位置(3,2) 宽高 4x5
	data := []byte{
		2 | 8 | 16,
		255, 255, 255, 0, // bg 白 (B,G,R)
		1,                // 1 个子矩形
		0, 0, 255, 0, // 红
		3<<4 | 2, // x=3, y=2
		3<<4 | 4, // w=4, h=5
	}
	out, err := decodeHextile(bytes.NewReader(data), pf, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	// (3,2) 应为红色
	i := (2*16 + 3) * 4
	if out[i] != 255 || out[i+1] != 0 || out[i+2] != 0 || out[i+3] != 255 {
		t.Fatalf("子矩形颜色错误: %v", out[i:i+4])
	}
	// (0,0) 应为白色背景
	if out[0] != 255 || out[1] != 255 || out[2] != 255 {
		t.Fatalf("背景颜色错误: %v", out[:4])
	}
}

// TestZRLEStreamAcrossRects 验证 ZRLE 持久 zlib 流跨矩形解码, 且不会预读消耗下一矩形字节。
func TestZRLEStreamAcrossRects(t *testing.T) {
	pf := testReqPF(t)
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	// 矩形1: 64x64 纯色红(CPIXEL=BGR 0,0,255) → sub=1
	if _, err := zw.Write([]byte{1, 0x00, 0x00, 0xFF}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	n1 := zb.Len()
	// 矩形2: 2x2 纯 RLE 绿(CPIXEL 0,255,0), run=4 → 长度字节 3
	if _, err := zw.Write([]byte{128, 0x00, 0xFF, 0x00, 3}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	n2 := zb.Len() - n1
	all := zb.Bytes()

	var wire bytes.Buffer
	_ = binary.Write(&wire, binary.BigEndian, uint32(n1))
	wire.Write(all[:n1])
	_ = binary.Write(&wire, binary.BigEndian, uint32(n2))
	wire.Write(all[n1:])

	br := bufio.NewReader(&wire)
	d, err := newZRLEDecoder(br)
	if err != nil {
		t.Fatal(err)
	}
	out1, err := d.decode(pf, 64, 64)
	if err != nil {
		t.Fatalf("第一矩形解码失败: %v", err)
	}
	if len(out1) != 64*64*4 || out1[0] != 255 || out1[1] != 0 || out1[2] != 0 {
		t.Fatalf("第一矩形像素错误: %v", out1[:4])
	}
	out2, err := d.decode(pf, 2, 2)
	if err != nil {
		t.Fatalf("第二矩形解码失败: %v", err)
	}
	if len(out2) != 16 {
		t.Fatalf("第二矩形长度错误: %d", len(out2))
	}
	for i := 0; i < 16; i += 4 {
		if out2[i] != 0 || out2[i+1] != 255 || out2[i+2] != 0 {
			t.Fatalf("第二矩形像素错误: %v", out2[i:i+4])
		}
	}
	if br.Buffered() != 0 {
		t.Fatalf("存在未消费的多余字节: %d", br.Buffered())
	}
}

func TestZRLEPackedPalette(t *testing.T) {
	pf := testReqPF(t)
	// 3x2 瓦片: 调色板 3 色(红/绿/蓝), 2bit 索引每行对齐到 1 字节:
	// row0: idx 0,1,2 → 00 01 10 xx = 0x18
	// row1: idx 2,0,1 → 10 00 01 xx = 0x84
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	data := []byte{
		3,                // Packed palette, paletteSize=3
		0, 0, 255, // 红
		0, 255, 0, // 绿
		255, 0, 0, // 蓝
		0x18, 0x84, // packed pixels
	}
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	chunk := zb.Bytes()
	var wire bytes.Buffer
	_ = binary.Write(&wire, binary.BigEndian, uint32(len(chunk)))
	wire.Write(chunk)

	d, err := newZRLEDecoder(bufio.NewReader(&wire))
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.decode(pf, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := [][3]byte{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {0, 0, 255}, {255, 0, 0}, {0, 255, 0}}
	for i, w := range want {
		p := i * 4
		if out[p] != w[0] || out[p+1] != w[1] || out[p+2] != w[2] {
			t.Fatalf("第 %d 像素错误: %v, want %v", i, out[p:p+3], w)
		}
	}
}

func TestZRLEPaletteRLE(t *testing.T) {
	pf := testReqPF(t)
	// 2x2 瓦片: Palette RLE, paletteSize=2(sub=130):
	// 红(paletteIndex 0) run=3: index|128=128, 长度字节 2; 绿(index 1) run=1: 直接字节 1
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	data := []byte{
		130,
		0, 0, 255, // 红
		0, 255, 0, // 绿
		128, 2, // 索引0, run=3
		1, // 索引1, run=1
	}
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	chunk := zb.Bytes()
	var wire bytes.Buffer
	_ = binary.Write(&wire, binary.BigEndian, uint32(len(chunk)))
	wire.Write(chunk)

	d, err := newZRLEDecoder(bufio.NewReader(&wire))
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.decode(pf, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		p := i * 4
		if out[p] != 255 || out[p+1] != 0 || out[p+2] != 0 {
			t.Fatalf("第 %d 像素应为红: %v", i, out[p:p+3])
		}
	}
	if out[12] != 0 || out[13] != 255 || out[14] != 0 {
		t.Fatalf("第 4 像素应为绿: %v", out[12:15])
	}
}

func TestTightFill(t *testing.T) {
	pf := testReqPF(t)
	// Fill: 控制字节 0x80(高 4 位 0x8, 低 4 位为流重置标志) + RGB 3 字节
	d := &tightDecoder{}
	out, err := d.decode(bytes.NewReader([]byte{0x80, 0x11, 0x22, 0x33}), pf, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i += 4 {
		if out[i] != 0x11 || out[i+1] != 0x22 || out[i+2] != 0x33 || out[i+3] != 255 {
			t.Fatalf("Fill 像素错误: %v", out[i:i+4])
		}
	}
}

func tightChunk(data []byte) []byte {
	// Tight 紧凑长度前缀(数据块小于 128 字节时单字节)
	return append([]byte{byte(len(data))}, data...)
}

func TestTightCopyFilterStreamAcrossRects(t *testing.T) {
	pf := testReqPF(t)
	// 4x4 => 48 字节 RGB(>=12, 走 zlib); 两个矩形共享 stream 0 且不重置
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	// 矩形1: 全红 RGB
	red := bytes.Repeat([]byte{255, 0, 0}, 16)
	if _, err := zw.Write(red); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	n1 := zb.Len()
	green := bytes.Repeat([]byte{0, 255, 0}, 16)
	if _, err := zw.Write(green); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	all := zb.Bytes()

	wire := bytes.Buffer{}
	// ctl=0x00 (basic, 显式 filter 位未置 => 隐式 CopyFilter, stream 0)
	wire.WriteByte(0x00)
	wire.Write(tightChunk(all[:n1]))
	wire.WriteByte(0x00)
	wire.Write(tightChunk(all[n1:]))

	d := &tightDecoder{}
	br := bufio.NewReader(&wire)
	out1, err := d.decode(br, pf, 4, 4)
	if err != nil {
		t.Fatalf("矩形1解码失败: %v", err)
	}
	if out1[0] != 255 || out1[1] != 0 || out1[2] != 0 || out1[3] != 255 {
		t.Fatalf("矩形1像素错误: %v", out1[:4])
	}
	out2, err := d.decode(br, pf, 4, 4)
	if err != nil {
		t.Fatalf("矩形2解码失败: %v", err)
	}
	if out2[0] != 0 || out2[1] != 255 || out2[2] != 0 || out2[3] != 255 {
		t.Fatalf("矩形2像素错误: %v", out2[:4])
	}
}

func TestTightGradientFilter(t *testing.T) {
	pf := testReqPF(t)
	// 2x2 => 12 字节(>=12, 走 zlib): 原始差值全 0, 预测器推出整屏同色
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	// 第一像素 RGB(10,20,30) 差值; 其余差值 0
	data := []byte{10, 20, 30, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	wire := bytes.Buffer{}
	// ctl: 高 4 位 bit2 置位表示显式指定 filter(0x40) + stream 0; 随后 filter=2(Gradient)
	wire.WriteByte(0x40)
	wire.WriteByte(2)
	wire.Write(tightChunk(zb.Bytes()))

	d := &tightDecoder{}
	out, err := d.decode(bufio.NewReader(&wire), pf, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i += 4 {
		if out[i] != 10 || out[i+1] != 20 || out[i+2] != 30 || out[i+3] != 255 {
			t.Fatalf("Gradient 像素 %d 错误: %v", i/4, out[i:i+4])
		}
	}
}

func TestTightStreamReset(t *testing.T) {
	pf := testReqPF(t)
	d := &tightDecoder{}
	// 先建立 stream 0 的 zlib 状态
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	if _, err := zw.Write(bytes.Repeat([]byte{1, 2, 3}, 16)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Flush(); err != nil {
		t.Fatal(err)
	}
	wire := bytes.Buffer{}
	wire.WriteByte(0x00)
	wire.Write(tightChunk(zb.Bytes()))
	if _, err := d.decode(bufio.NewReader(&wire), pf, 4, 4); err != nil {
		t.Fatalf("初始解码失败: %v", err)
	}
	// 发送重置位(bit0) 后使用全新 zlib 流
	var zb2 bytes.Buffer
	zw2 := zlib.NewWriter(&zb2)
	if _, err := zw2.Write(bytes.Repeat([]byte{9, 8, 7}, 16)); err != nil {
		t.Fatal(err)
	}
	if err := zw2.Flush(); err != nil {
		t.Fatal(err)
	}
	wire2 := bytes.Buffer{}
	wire2.WriteByte(0x01) // 重置 stream 0
	wire2.Write(tightChunk(zb2.Bytes()))
	out, err := d.decode(bufio.NewReader(&wire2), pf, 4, 4)
	if err != nil {
		t.Fatalf("重置后解码失败: %v", err)
	}
	if out[0] != 9 || out[1] != 8 || out[2] != 7 {
		t.Fatalf("重置后像素错误: %v", out[:4])
	}
}
