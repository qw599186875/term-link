package sftpdrag

import (
	"encoding/binary"
	"errors"
	"strings"
	"time"
	"unicode/utf16"
)

// FILEDESCRIPTORW 固定 592 字节(全部成员 4 字节对齐, 无额外填充)。
const filedescriptorWSize = 592

// FILEDESCRIPTORW.dwFlags
const (
	fdAttributes = 0x00000004
	fdWriteSTime = 0x00000020
	fdFileSize   = 0x00000040
	// fdProgressUI 保留常量仅用于断言描述符未设置该标志。
	fdProgressUI = 0x00004000
)

// 文件属性
const (
	fileAttributeDirectory = 0x00000010
	fileAttributeNormal    = 0x00000080
)

// FILEDESCRIPTORW 字段偏移(按 Windows 头文件布局逐字段写入, 避免 Go 结构体对齐差异)。
const (
	fdOffFlags      = 0  // DWORD dwFlags
	fdOffAttributes = 36 // DWORD dwFileAttributes
	fdOffWriteTime  = 56 // FILETIME ftLastWriteTime (8 字节)
	fdOffSizeHigh   = 64 // DWORD nFileSizeHigh
	fdOffSizeLow    = 68 // DWORD nFileSizeLow
	fdOffFileName   = 72 // WCHAR cFileName[260] (520 字节)
)

// filetimeEpochDiff 1601-01-01 到 1970-01-01 的 100ns 间隔数。
const filetimeEpochDiff = 116444736000000000

// buildFileGroupDescriptor 构建 CFSTR_FILEDESCRIPTORW("FileGroupDescriptorW") 数据:
// 4 字节 cItems + n * 592 字节 FILEDESCRIPTORW。
func buildFileGroupDescriptor(entries []ManifestEntry) ([]byte, error) {
	if len(entries) == 0 {
		return nil, errors.New("拖拽清单为空")
	}
	buf := make([]byte, 4+len(entries)*filedescriptorWSize)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(entries)))

	for i, e := range entries {
		off := 4 + i*filedescriptorWSize
		// 不带 FD_PROGRESSUI: 避免壳层为该项额外弹出系统复制进度框(传输进度由应用队列展示)。
		flags := uint32(fdAttributes | fdFileSize)
		if !e.ModTime.IsZero() {
			flags |= fdWriteSTime
		}
		putU32(buf, off+fdOffFlags, flags)

		attrs := uint32(fileAttributeNormal)
		if e.IsDir {
			attrs = fileAttributeDirectory
		}
		putU32(buf, off+fdOffAttributes, attrs)

		if !e.ModTime.IsZero() {
			putU64(buf, off+fdOffWriteTime, unixNanoToFiletime(e.ModTime))
		}
		size := uint64(0)
		if !e.IsDir && e.Size > 0 {
			size = uint64(e.Size)
		}
		putU32(buf, off+fdOffSizeHigh, uint32(size>>32))
		putU32(buf, off+fdOffSizeLow, uint32(size))

		name := strings.ReplaceAll(e.RelPath, "/", `\`)
		units := utf16.Encode([]rune(name))
		if len(units) > maxDescriptorPathUnits {
			return nil, errors.New("路径或名称过长, 超出 FILEDESCRIPTORW 限制: " + name)
		}
		for j, u := range units {
			binary.LittleEndian.PutUint16(buf[off+fdOffFileName+j*2:off+fdOffFileName+j*2+2], u)
		}
	}
	return buf, nil
}

func putU32(b []byte, off int, v uint32) {
	binary.LittleEndian.PutUint32(b[off:off+4], v)
}

func putU64(b []byte, off int, v uint64) {
	binary.LittleEndian.PutUint64(b[off:off+8], v)
}

// unixNanoToFiletime 将时间转换为 Windows FILETIME(自 1601-01-01 起的 100ns 数)。
func unixNanoToFiletime(t time.Time) uint64 {
	ticks := t.UTC().UnixNano()/100 + filetimeEpochDiff
	if ticks < 0 {
		return 0
	}
	return uint64(ticks)
}
