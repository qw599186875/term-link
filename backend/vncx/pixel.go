package vncx

import (
	"encoding/binary"
	"fmt"
)

// PixelFormat RFB PIXEL_FORMAT(16 字节)。
type PixelFormat struct {
	Bpp        uint8
	Depth      uint8
	BigEndian  bool
	TrueColor  bool
	RMax, GMax uint16
	BMax       uint16
	RShift     uint8
	GShift     uint8
	BShift     uint8
}

func parsePixelFormat(b []byte) (PixelFormat, error) {
	if len(b) < 16 {
		return PixelFormat{}, fmt.Errorf("像素格式长度不足: %d", len(b))
	}
	return PixelFormat{
		Bpp:       b[0],
		Depth:     b[1],
		BigEndian: b[2] != 0,
		TrueColor: b[3] != 0,
		RMax:      binary.BigEndian.Uint16(b[4:6]),
		GMax:      binary.BigEndian.Uint16(b[6:8]),
		BMax:      binary.BigEndian.Uint16(b[8:10]),
		RShift:    b[10],
		GShift:    b[11],
		BShift:    b[12],
	}, nil
}

// requestedPixelFormat 构造客户端请求的 32bpp 真彩色小端像素格式(24 位色)。
func requestedPixelFormat() []byte {
	return requestedPixelFormatFor(24)
}

// requestedPixelFormatFor 按颜色深度构造客户端请求的像素格式。
// 16 → 16bpp 真彩色(5-6-5 小端); 其余(24/32) → 32bpp 小端真彩色。
func requestedPixelFormatFor(colorDepth int) []byte {
	b := make([]byte, 16)
	b[3] = 1 // true-color-flag
	if colorDepth == 16 {
		b[0] = 16
		b[1] = 16
		binary.BigEndian.PutUint16(b[4:6], 31)
		binary.BigEndian.PutUint16(b[6:8], 63)
		binary.BigEndian.PutUint16(b[8:10], 31)
		b[10] = 11
		b[11] = 5
		b[12] = 0
		return b
	}
	b[0] = 32
	b[1] = 24
	binary.BigEndian.PutUint16(b[4:6], 255)
	binary.BigEndian.PutUint16(b[6:8], 255)
	binary.BigEndian.PutUint16(b[8:10], 255)
	b[10] = 16
	b[11] = 8
	b[12] = 0
	return b
}

func (pf PixelFormat) bytesPerPixel() int { return int(pf.Bpp) / 8 }

// validate 校验像素格式可用于解码。
func (pf PixelFormat) validate() error {
	switch pf.Bpp {
	case 8, 16, 24, 32:
	default:
		return fmt.Errorf("不支持的像素位宽: %d", pf.Bpp)
	}
	if !pf.TrueColor {
		return fmt.Errorf("不支持索引色像素格式")
	}
	if pf.RMax == 0 || pf.GMax == 0 || pf.BMax == 0 {
		return fmt.Errorf("像素格式色深无效")
	}
	return nil
}

func scaleChannel(v, max uint32) uint8 {
	if max == 0 {
		return 0
	}
	if max == 255 {
		return uint8(v)
	}
	return uint8((v*255 + max/2) / max)
}

// assemblePixel 按字节序把原始像素字节拼为整数。
func (pf PixelFormat) assemblePixel(raw []byte) uint32 {
	n := pf.bytesPerPixel()
	if n <= 0 || len(raw) < n {
		return 0
	}
	var v uint32
	if pf.BigEndian {
		for i := 0; i < n; i++ {
			v = v<<8 | uint32(raw[i])
		}
	} else {
		for i := n - 1; i >= 0; i-- {
			v = v<<8 | uint32(raw[i])
		}
	}
	return v
}

func (pf PixelFormat) pixelToRGB(v uint32) (uint8, uint8, uint8) {
	r := (v >> pf.RShift) & uint32(pf.RMax)
	g := (v >> pf.GShift) & uint32(pf.GMax)
	b := (v >> pf.BShift) & uint32(pf.BMax)
	return scaleChannel(r, uint32(pf.RMax)), scaleChannel(g, uint32(pf.GMax)), scaleChannel(b, uint32(pf.BMax))
}

// decodePixel 从完整像素字节解码 RGB。
func (pf PixelFormat) decodePixel(raw []byte) (uint8, uint8, uint8) {
	return pf.pixelToRGB(pf.assemblePixel(raw))
}

// cpixelBytes 返回 CPIXEL(ZRLE 用)的字节数。
// 当 32bpp、depth<=24 且颜色位全部落在最低或最高 3 字节时为 3 字节, 否则等于完整像素字节数。
func (pf PixelFormat) cpixelBytes() int {
	if pf.TrueColor && pf.Bpp == 32 && pf.Depth <= 24 {
		maxVal := uint32(pf.RMax)<<pf.RShift | uint32(pf.GMax)<<pf.GShift | uint32(pf.BMax)<<pf.BShift
		if maxVal&0xFF000000 == 0 || maxVal&0x000000FF == 0 {
			return 3
		}
	}
	return pf.bytesPerPixel()
}

// decodeCPixel 从 CPIXEL 字节解码 RGB(自动处理高低 3 字节与字节序)。
func (pf PixelFormat) decodeCPixel(raw []byte) (uint8, uint8, uint8) {
	if pf.cpixelBytes() != 3 {
		return pf.decodePixel(raw)
	}
	var v uint32
	if pf.BigEndian {
		v = uint32(raw[0])<<16 | uint32(raw[1])<<8 | uint32(raw[2])
	} else {
		v = uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16
	}
	maxVal := uint32(pf.RMax)<<pf.RShift | uint32(pf.GMax)<<pf.GShift | uint32(pf.BMax)<<pf.BShift
	rShift, gShift, bShift := pf.RShift, pf.GShift, pf.BShift
	if maxVal&0x000000FF == 0 {
		// 颜色位在最高 3 字节: 3 字节值相对原 32 位字右移了 8 位。
		if rShift >= 8 {
			rShift -= 8
		}
		if gShift >= 8 {
			gShift -= 8
		}
		if bShift >= 8 {
			bShift -= 8
		}
	}
	r := (v >> rShift) & uint32(pf.RMax)
	g := (v >> gShift) & uint32(pf.GMax)
	b := (v >> bShift) & uint32(pf.BMax)
	return scaleChannel(r, uint32(pf.RMax)), scaleChannel(g, uint32(pf.GMax)), scaleChannel(b, uint32(pf.BMax))
}

// framebuffer 远端桌面 RGBA 缓冲。
type framebuffer struct {
	w, h int
	pix  []byte // RGBA, 长度 w*h*4
}

func newFramebuffer(w, h int) *framebuffer {
	fb := &framebuffer{w: w, h: h}
	fb.pix = make([]byte, w*h*4)
	for i := 3; i < len(fb.pix); i += 4 {
		fb.pix[i] = 255
	}
	return fb
}

func (fb *framebuffer) resize(w, h int) {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	nfb := newFramebuffer(w, h)
	// 保留重叠区域, 减少尺寸变化瞬间闪烁。
	mw, mh := fb.w, fb.h
	if w < mw {
		mw = w
	}
	if h < mh {
		mh = h
	}
	for y := 0; y < mh; y++ {
		copy(nfb.pix[y*w*4:y*w*4+mw*4], fb.pix[y*fb.w*4:y*fb.w*4+mw*4])
	}
	*fb = *nfb
}

// blit 把 w*h 的 RGBA 数据写入 fb 的 (x,y), 自动裁剪越界部分(按行拷贝)。
func (fb *framebuffer) blit(x, y, w, h int, rgba []byte) {
	if w <= 0 || h <= 0 {
		return
	}
	x0, y0 := x, y
	x1, y1 := x+w, y+h
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > fb.w {
		x1 = fb.w
	}
	if y1 > fb.h {
		y1 = fb.h
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	rowBytes := (x1 - x0) * 4
	for dy := y0; dy < y1; dy++ {
		si := ((dy-y)*w + (x0 - x)) * 4
		if si < 0 || si+rowBytes > len(rgba) {
			continue
		}
		di := (dy*fb.w + x0) * 4
		copy(fb.pix[di:di+rowBytes], rgba[si:si+rowBytes])
	}
}

func (fb *framebuffer) fill(x, y, w, h int, r, g, b uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	x0, y0 := x, y
	x1, y1 := x+w, y+h
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > fb.w {
		x1 = fb.w
	}
	if y1 > fb.h {
		y1 = fb.h
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	row := make([]byte, (x1-x0)*4)
	for i := 0; i < len(row); i += 4 {
		row[i] = r
		row[i+1] = g
		row[i+2] = b
		row[i+3] = 255
	}
	for dy := y0; dy < y1; dy++ {
		di := (dy*fb.w + x0) * 4
		copy(fb.pix[di:di+len(row)], row)
	}
}

// copyRect 把源矩形像素复制到目标矩形(允许重叠)。
func (fb *framebuffer) copyRect(srcX, srcY, dstX, dstY, w, h int) {
	tmp := make([]byte, w*h*4)
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			sx, sy := srcX+col, srcY+row
			si := (row*w + col) * 4
			if sx < 0 || sx >= fb.w || sy < 0 || sy >= fb.h {
				continue
			}
			di := (sy*fb.w + sx) * 4
			copy(tmp[si:si+4], fb.pix[di:di+4])
		}
	}
	fb.blit(dstX, dstY, w, h, tmp)
}

// region 读取指定矩形的 RGBA 拷贝(越界区域填黑/透明)。
func (fb *framebuffer) region(x, y, w, h int) []byte {
	out := make([]byte, w*h*4)
	if w <= 0 || h <= 0 {
		return out
	}
	x0, y0 := x, y
	x1, y1 := x+w, y+h
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > fb.w {
		x1 = fb.w
	}
	if y1 > fb.h {
		y1 = fb.h
	}
	if x0 >= x1 || y0 >= y1 {
		return out
	}
	rowBytes := (x1 - x0) * 4
	for sy := y0; sy < y1; sy++ {
		si := (sy*fb.w + x0) * 4
		di := ((sy-y)*w + (x0 - x)) * 4
		copy(out[di:di+rowBytes], fb.pix[si:si+rowBytes])
	}
	return out
}
