package vncx

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
)

func readU8(r io.Reader) (byte, error) {
	if br, ok := r.(io.ByteReader); ok {
		return br.ReadByte()
	}
	var b [1]byte
	_, err := io.ReadFull(r, b[:])
	return b[0], err
}

func readN(r io.Reader, n int) ([]byte, error) {
	if n < 0 {
		return nil, fmt.Errorf("非法读取长度: %d", n)
	}
	b := make([]byte, n)
	if n == 0 {
		return b, nil
	}
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return b, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func rgbToRGBA(rgb []byte) []byte {
	n := len(rgb) / 3
	out := make([]byte, n*4)
	for i, j := 0, 0; i < n; i, j = i+1, j+3 {
		out[i*4] = rgb[j]
		out[i*4+1] = rgb[j+1]
		out[i*4+2] = rgb[j+2]
		out[i*4+3] = 255
	}
	return out
}

func fillRGBA(w, h int, r, g, b uint8) []byte {
	out := make([]byte, w*h*4)
	for i := 0; i < len(out); i += 4 {
		out[i] = r
		out[i+1] = g
		out[i+2] = b
		out[i+3] = 255
	}
	return out
}

// decodeRaw 解码 Raw(0) 编码矩形。
func decodeRaw(r io.Reader, pf PixelFormat, w, h int) ([]byte, error) {
	n := pf.bytesPerPixel()
	raw, err := readN(r, w*h*n)
	if err != nil {
		return nil, err
	}
	out := make([]byte, w*h*4)
	for i := 0; i < w*h; i++ {
		rr, gg, bb := pf.decodePixel(raw[i*n : (i+1)*n])
		out[i*4] = rr
		out[i*4+1] = gg
		out[i*4+2] = bb
		out[i*4+3] = 255
	}
	return out, nil
}

// decodeHextile 解码 Hextile(5) 编码矩形。
func decodeHextile(r io.Reader, pf PixelFormat, w, h int) ([]byte, error) {
	n := pf.bytesPerPixel()
	out := make([]byte, w*h*4)
	for i := 3; i < len(out); i += 4 {
		out[i] = 255
	}
	pixelBuf := make([]byte, n)
	readPixel := func() (uint8, uint8, uint8, error) {
		if _, err := io.ReadFull(r, pixelBuf); err != nil {
			return 0, 0, 0, err
		}
		rr, gg, bb := pf.decodePixel(pixelBuf)
		return rr, gg, bb, nil
	}
	fillTile := func(tx, ty, tw, th int, rr, gg, bb uint8) {
		for yy := 0; yy < th; yy++ {
			for xx := 0; xx < tw; xx++ {
				i := ((ty+yy)*w + tx + xx) * 4
				out[i] = rr
				out[i+1] = gg
				out[i+2] = bb
				out[i+3] = 255
			}
		}
	}
	// 背景/前景色可跨 tile 继承(RFC 6143 §7.7.4): 未指定时沿用上一 tile 的值;
	// 上一 tile 为 Raw 时两者失效, 上一 tile 带彩色子矩形时前景色失效。
	var bgR, bgG, bgB uint8
	var fgR, fgG, fgB uint8
	fgValid := false
	for ty := 0; ty < h; ty += 16 {
		th := minInt(16, h-ty)
		for tx := 0; tx < w; tx += 16 {
			tw := minInt(16, w-tx)
			sub, err := readU8(r)
			if err != nil {
				return nil, err
			}
			if sub&1 != 0 { // Raw tile: 覆盖整个 tile, 背景/前景不可继承
				for yy := 0; yy < th; yy++ {
					for xx := 0; xx < tw; xx++ {
						if _, err := io.ReadFull(r, pixelBuf); err != nil {
							return nil, err
						}
						rr, gg, bb := pf.decodePixel(pixelBuf)
						i := ((ty+yy)*w + tx + xx) * 4
						out[i] = rr
						out[i+1] = gg
						out[i+2] = bb
						out[i+3] = 255
					}
				}
				bgR, bgG, bgB = 0, 0, 0
				fgR, fgG, fgB = 0, 0, 0
				fgValid = false
				continue
			}
			if sub&2 != 0 {
				bgR, bgG, bgB, err = readPixel()
				if err != nil {
					return nil, err
				}
			}
			if sub&4 != 0 {
				fgR, fgG, fgB, err = readPixel()
				if err != nil {
					return nil, err
				}
				fgValid = true
			}
			fillTile(tx, ty, tw, th, bgR, bgG, bgB)
			if sub&8 == 0 {
				continue
			}
			numSub, err := readU8(r)
			if err != nil {
				return nil, err
			}
			coloured := sub&16 != 0
			if coloured {
				fgValid = false
			}
			if !coloured && !fgValid {
				// 服务端异常: 未提供有效前景色仍下发单色子矩形; 按黑色兜底避免使用脏值
				fgR, fgG, fgB = 0, 0, 0
			}
			for s := 0; s < int(numSub); s++ {
				cr, cg, cb := fgR, fgG, fgB
				if coloured {
					cr, cg, cb, err = readPixel()
					if err != nil {
						return nil, err
					}
				}
				xy, err := readU8(r)
				if err != nil {
					return nil, err
				}
				wh, err := readU8(r)
				if err != nil {
					return nil, err
				}
				sx := tx + int(xy>>4)
				sy := ty + int(xy&0x0F)
				sw := int(wh>>4) + 1
				sh := int(wh&0x0F) + 1
				for yy := 0; yy < sh; yy++ {
					py := sy + yy
					if py < ty || py >= ty+th {
						continue
					}
					for xx := 0; xx < sw; xx++ {
						px := sx + xx
						if px < tx || px >= tx+tw {
							continue
						}
						i := (py*w + px) * 4
						out[i] = cr
						out[i+1] = cg
						out[i+2] = cb
						out[i+3] = 255
					}
				}
			}
		}
	}
	return out, nil
}

// ---- ZRLE(16) ----

// zrleReader 把 RFB 的「U32 长度 + zlib 数据块」流拼成连续压缩字节流。
// 每个矩形分块带独立长度前缀, 但 zlib 流在矩形间不重置。
type zrleReader struct {
	br  *bufio.Reader
	rem uint32
}

func (z *zrleReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if z.rem == 0 {
		var hdr [4]byte
		if _, err := io.ReadFull(z.br, hdr[:]); err != nil {
			return 0, err
		}
		z.rem = binary.BigEndian.Uint32(hdr[:])
		if z.rem == 0 || z.rem > 64<<20 {
			return 0, fmt.Errorf("ZRLE 数据块长度异常: %d", z.rem)
		}
	}
	n := len(p)
	if uint32(n) > z.rem {
		n = int(z.rem)
	}
	if _, err := io.ReadFull(z.br, p[:n]); err != nil {
		return 0, err
	}
	z.rem -= uint32(n)
	return n, nil
}

type zrleDecoder struct {
	zr io.ReadCloser
}

func newZRLEDecoder(br *bufio.Reader) (*zrleDecoder, error) {
	src := &zrleReader{br: br}
	zr, err := zlib.NewReader(src)
	if err != nil {
		return nil, err
	}
	return &zrleDecoder{zr: zr}, nil
}

func (d *zrleDecoder) close() {
	if d.zr != nil {
		_ = d.zr.Close()
		d.zr = nil
	}
}

// decode 解码一个 ZRLE 矩形(压缩字节由持久 zlib 流按需从底层读取)。
func (d *zrleDecoder) decode(pf PixelFormat, w, h int) ([]byte, error) {
	out := make([]byte, w*h*4)
	for i := 3; i < len(out); i += 4 {
		out[i] = 255
	}
	cpSize := pf.cpixelBytes()
	cpBuf := make([]byte, cpSize)
	readCP := func() (uint8, uint8, uint8, error) {
		if _, err := io.ReadFull(d.zr, cpBuf); err != nil {
			return 0, 0, 0, err
		}
		rr, gg, bb := pf.decodeCPixel(cpBuf)
		return rr, gg, bb, nil
	}
	setPixel := func(x, y int, rr, gg, bb uint8) {
		i := (y*w + x) * 4
		out[i] = rr
		out[i+1] = gg
		out[i+2] = bb
		out[i+3] = 255
	}
	for ty := 0; ty < h; ty += 64 {
		th := minInt(64, h-ty)
		for tx := 0; tx < w; tx += 64 {
			tw := minInt(64, w-tx)
			tileSize := tw * th
			sub, err := readU8(d.zr)
			if err != nil {
				return nil, err
			}
			switch {
			case sub == 0: // Raw
				for yy := 0; yy < th; yy++ {
					for xx := 0; xx < tw; xx++ {
						rr, gg, bb, err := readCP()
						if err != nil {
							return nil, err
						}
						setPixel(tx+xx, ty+yy, rr, gg, bb)
					}
				}
			case sub == 1: // Solid
				rr, gg, bb, err := readCP()
				if err != nil {
					return nil, err
				}
				for yy := 0; yy < th; yy++ {
					for xx := 0; xx < tw; xx++ {
						setPixel(tx+xx, ty+yy, rr, gg, bb)
					}
				}
			case sub >= 2 && sub <= 16: // Packed palette
				palSize := int(sub)
				pal := make([][3]uint8, palSize)
				for i := 0; i < palSize; i++ {
					rr, gg, bb, err := readCP()
					if err != nil {
						return nil, err
					}
					pal[i] = [3]uint8{rr, gg, bb}
				}
				bpp := 4
				if palSize <= 2 {
					bpp = 1
				} else if palSize <= 4 {
					bpp = 2
				}
				mask := (1 << bpp) - 1
				rowBytes := (tw*bpp + 7) / 8
				for yy := 0; yy < th; yy++ {
					row, err := readN(d.zr, rowBytes)
					if err != nil {
						return nil, err
					}
					for xx := 0; xx < tw; xx++ {
						bitPos := xx * bpp
						byteIdx := bitPos / 8
						shift := 8 - bpp - (bitPos % 8)
						idx := int(row[byteIdx]>>shift) & mask
						if idx >= palSize {
							return nil, fmt.Errorf("ZRLE 调色板索引越界: %d/%d", idx, palSize)
						}
						c := pal[idx]
						setPixel(tx+xx, ty+yy, c[0], c[1], c[2])
					}
				}
			case sub == 128: // Plain RLE
				pos := 0
				for pos < tileSize {
					rr, gg, bb, err := readCP()
					if err != nil {
						return nil, err
					}
					run, err := d.readRLELength(tileSize)
					if err != nil {
						return nil, err
					}
					if pos+run > tileSize {
						return nil, fmt.Errorf("ZRLE RLE 长度越界: %d+%d>%d", pos, run, tileSize)
					}
					for j := 0; j < run; j++ {
						setPixel(tx+pos%tw, ty+pos/tw, rr, gg, bb)
						pos++
					}
				}
			case sub >= 130: // Palette RLE
				palSize := int(sub - 128)
				pal := make([][3]uint8, palSize)
				for i := 0; i < palSize; i++ {
					rr, gg, bb, err := readCP()
					if err != nil {
						return nil, err
					}
					pal[i] = [3]uint8{rr, gg, bb}
				}
				pos := 0
				for pos < tileSize {
					b, err := readU8(d.zr)
					if err != nil {
						return nil, err
					}
					idx := int(b)
					run := 1
					if b >= 128 {
						idx -= 128
						run, err = d.readRLELength(tileSize)
						if err != nil {
							return nil, err
						}
					}
					if idx >= palSize {
						return nil, fmt.Errorf("ZRLE 调色板 RLE 索引越界: %d/%d", idx, palSize)
					}
					if pos+run > tileSize {
						return nil, fmt.Errorf("ZRLE 调色板 RLE 长度越界: %d+%d>%d", pos, run, tileSize)
					}
					c := pal[idx]
					for j := 0; j < run; j++ {
						setPixel(tx+pos%tw, ty+pos/tw, c[0], c[1], c[2])
						pos++
					}
				}
			default:
				return nil, fmt.Errorf("不支持的 ZRLE 子编码: %d", sub)
			}
		}
	}
	return out, nil
}

func (d *zrleDecoder) readRLELength(limit int) (int, error) {
	total := 0
	for {
		b, err := readU8(d.zr)
		if err != nil {
			return 0, err
		}
		total += int(b)
		if total > limit+255 {
			return 0, fmt.Errorf("ZRLE RLE 长度异常: %d", total+1)
		}
		if b != 255 {
			return total + 1, nil
		}
	}
}

// ---- Tight(7) ----

type tightQueue struct {
	pending []byte
}

func (q *tightQueue) Read(p []byte) (int, error) {
	if len(q.pending) == 0 {
		return 0, errTightUnderrun
	}
	n := copy(p, q.pending)
	q.pending = q.pending[n:]
	return n, nil
}

type tightStream struct {
	q  *tightQueue
	zr io.ReadCloser
}

func (s *tightStream) reset() {
	if s.zr != nil {
		_ = s.zr.Close()
		s.zr = nil
	}
	s.q = nil
}

// inflate 把当前矩形的压缩块追加到持久 zlib 流并解出 size 字节。
func (s *tightStream) inflate(data []byte, size int) ([]byte, error) {
	if s.q == nil {
		s.q = &tightQueue{}
	}
	// pending 为空时直接复用切片, 避免每块都分配。
	if len(s.q.pending) == 0 {
		s.q.pending = append(s.q.pending[:0], data...)
	} else {
		s.q.pending = append(s.q.pending, data...)
	}
	if s.zr == nil {
		zr, err := zlib.NewReader(s.q)
		if err != nil {
			return nil, fmt.Errorf("Tight zlib 初始化失败: %w", err)
		}
		s.zr = zr
	}
	out := make([]byte, size)
	if _, err := io.ReadFull(s.zr, out); err != nil {
		return nil, fmt.Errorf("Tight zlib 解压失败: %w", err)
	}
	return out, nil
}

type tightDecoder struct {
	streams [4]tightStream
}

func (d *tightDecoder) close() {
	for i := range d.streams {
		d.streams[i].reset()
	}
}

func readTightData(r io.Reader) ([]byte, error) {
	b, err := readU8(r)
	if err != nil {
		return nil, err
	}
	length := int(b & 0x7F)
	if b&0x80 != 0 {
		b2, err := readU8(r)
		if err != nil {
			return nil, err
		}
		length |= int(b2&0x7F) << 7
		if b2&0x80 != 0 {
			b3, err := readU8(r)
			if err != nil {
				return nil, err
			}
			length |= int(b3) << 14
		}
	}
	if length < 0 || length > 64<<20 {
		return nil, fmt.Errorf("Tight 数据块长度异常: %d", length)
	}
	return readN(r, length)
}

func imageToRGBA(img image.Image, w, h int) []byte {
	out := make([]byte, w*h*4)
	dst := &image.RGBA{Pix: out, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	draw.Draw(dst, dst.Bounds(), img, img.Bounds().Min, draw.Src)
	for i := 3; i < len(out); i += 4 {
		out[i] = 255
	}
	return out
}

func decodeTightImage(data []byte, w, h int, pngMode bool) ([]byte, error) {
	var img image.Image
	var err error
	if pngMode {
		img, err = png.Decode(bytes.NewReader(data))
	} else {
		img, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, fmt.Errorf("Tight 图像解码失败: %w", err)
	}
	return imageToRGBA(img, w, h), nil
}

// decode 解码一个 Tight 矩形。
func (d *tightDecoder) decode(r io.Reader, pf PixelFormat, w, h int) ([]byte, error) {
	ctlRaw, err := readU8(r)
	if err != nil {
		return nil, err
	}
	for i := 0; i < 4; i++ {
		if ctlRaw&(1<<uint(i)) != 0 {
			d.streams[i].reset()
		}
	}
	ctl := ctlRaw >> 4
	switch {
	case ctl == 0x08: // Fill
		rgb, err := readN(r, 3)
		if err != nil {
			return nil, err
		}
		return fillRGBA(w, h, rgb[0], rgb[1], rgb[2]), nil
	case ctl == 0x09: // JPEG
		data, err := readTightData(r)
		if err != nil {
			return nil, err
		}
		return decodeTightImage(data, w, h, false)
	case ctl == 0x0A: // PNG
		data, err := readTightData(r)
		if err != nil {
			return nil, err
		}
		return decodeTightImage(data, w, h, true)
	case ctl&0x08 == 0: // Basic compression
		filter := byte(0)
		if ctl&0x04 != 0 {
			filter, err = readU8(r)
			if err != nil {
				return nil, err
			}
		}
		streamID := int(ctl & 0x03)
		switch filter {
		case 0:
			return d.copyFilter(r, streamID, w, h)
		case 1:
			return d.paletteFilter(r, streamID, w, h)
		case 2:
			return d.gradientFilter(r, streamID, w, h)
		default:
			return nil, fmt.Errorf("不支持的 Tight 过滤器: %d", filter)
		}
	default:
		return nil, fmt.Errorf("非法的 Tight 压缩控制: 0x%02X", ctlRaw)
	}
}

func (d *tightDecoder) readRGB(r io.Reader, streamID, w, h int) ([]byte, error) {
	size := w * h * 3
	if size == 0 {
		return []byte{}, nil
	}
	if size < 12 {
		return readN(r, size)
	}
	data, err := readTightData(r)
	if err != nil {
		return nil, err
	}
	return d.streams[streamID].inflate(data, size)
}

func (d *tightDecoder) copyFilter(r io.Reader, streamID, w, h int) ([]byte, error) {
	rgb, err := d.readRGB(r, streamID, w, h)
	if err != nil {
		return nil, err
	}
	return rgbToRGBA(rgb), nil
}

func (d *tightDecoder) paletteFilter(r io.Reader, streamID, w, h int) ([]byte, error) {
	cb, err := readU8(r)
	if err != nil {
		return nil, err
	}
	numColors := int(cb) + 1
	pal, err := readN(r, numColors*3)
	if err != nil {
		return nil, err
	}
	bpp := 8
	if numColors <= 2 {
		bpp = 1
	}
	rowSize := (w*bpp + 7) / 8
	size := rowSize * h
	var data []byte
	if size == 0 {
		data = []byte{}
	} else if size < 12 {
		data, err = readN(r, size)
		if err != nil {
			return nil, err
		}
	} else {
		chunk, err := readTightData(r)
		if err != nil {
			return nil, err
		}
		data, err = d.streams[streamID].inflate(chunk, size)
		if err != nil {
			return nil, err
		}
	}
	out := make([]byte, w*h*4)
	if numColors == 2 {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := int((data[y*rowSize+x/8] >> uint(7-x%8)) & 1)
				i := (y*w + x) * 4
				out[i] = pal[idx*3]
				out[i+1] = pal[idx*3+1]
				out[i+2] = pal[idx*3+2]
				out[i+3] = 255
			}
		}
		return out, nil
	}
	for i := 0; i < w*h; i++ {
		idx := int(data[i])
		if idx >= numColors {
			return nil, fmt.Errorf("Tight 调色板索引越界: %d/%d", idx, numColors)
		}
		out[i*4] = pal[idx*3]
		out[i*4+1] = pal[idx*3+1]
		out[i*4+2] = pal[idx*3+2]
		out[i*4+3] = 255
	}
	return out, nil
}

func (d *tightDecoder) gradientFilter(r io.Reader, streamID, w, h int) ([]byte, error) {
	rgb, err := d.readRGB(r, streamID, w, h)
	if err != nil {
		return nil, err
	}
	out := make([]byte, w*h*4)
	dataIndex := 0
	var left [3]uint8
	for x := 0; x < w; x++ {
		for c := 0; c < 3; c++ {
			v := uint8(int(rgb[dataIndex]) + int(left[c]))
			dataIndex++
			left[c] = v
			out[x*4+c] = v
		}
		out[x*4+3] = 255
	}
	upperIndex := 0
	var upper, upperleft [3]uint8
	for y := 1; y < h; y++ {
		left = [3]uint8{}
		upperleft = [3]uint8{}
		for x := 0; x < w; x++ {
			for c := 0; c < 3; c++ {
				upper[c] = out[upperIndex]
				upperIndex++
				pred := int(left[c]) + int(upper[c]) - int(upperleft[c])
				if pred < 0 {
					pred = 0
				} else if pred > 255 {
					pred = 255
				}
				v := uint8(int(rgb[dataIndex]) + pred)
				dataIndex++
				out[(y*w+x)*4+c] = v
				upperleft[c] = upper[c]
				left[c] = v
			}
			out[(y*w+x)*4+3] = 255
			upperIndex++ // 跳过上一行该像素的 alpha 字节
		}
	}
	return out, nil
}
