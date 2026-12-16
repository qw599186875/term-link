package sftpdrag

import (
	"encoding/binary"
	"testing"
	"time"
	"unicode/utf16"
)

func TestBuildFileGroupDescriptorLayout(t *testing.T) {
	mod := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	entries := []ManifestEntry{
		{RelPath: "proj", IsDir: true, ModTime: mod},
		{RelPath: `proj\a.txt`, Size: 0x123456789, ModTime: mod},
	}
	buf, err := buildFileGroupDescriptor(entries)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	wantSize := 4 + 2*filedescriptorWSize
	if len(buf) != wantSize {
		t.Fatalf("len=%d, want %d", len(buf), wantSize)
	}
	if got := binary.LittleEndian.Uint32(buf[0:4]); got != 2 {
		t.Fatalf("cItems=%d", got)
	}

	// 第一条: 目录
	off := 4
	if flags := binary.LittleEndian.Uint32(buf[off+fdOffFlags : off+fdOffFlags+4]); flags&fdAttributes == 0 || flags&fdFileSize == 0 || flags&fdProgressUI != 0 {
		t.Fatalf("dir flags=0x%08X", flags)
	}
	if attrs := binary.LittleEndian.Uint32(buf[off+fdOffAttributes : off+fdOffAttributes+4]); attrs != fileAttributeDirectory {
		t.Fatalf("dir attrs=0x%X", attrs)
	}
	if lo, hi := binary.LittleEndian.Uint32(buf[off+fdOffSizeLow:]), binary.LittleEndian.Uint32(buf[off+fdOffSizeHigh:]); lo != 0 || hi != 0 {
		t.Fatalf("dir size=%d/%d", hi, lo)
	}
	nameUnits := make([]uint16, 0, 8)
	for i := 0; i < 8; i++ {
		u := binary.LittleEndian.Uint16(buf[off+fdOffFileName+i*2:])
		if u == 0 {
			break
		}
		nameUnits = append(nameUnits, u)
	}
	if string(utf16.Decode(nameUnits)) != "proj" {
		t.Fatalf("dir name=%q", string(utf16.Decode(nameUnits)))
	}

	// 第二条: 文件
	off = 4 + filedescriptorWSize
	if attrs := binary.LittleEndian.Uint32(buf[off+fdOffAttributes : off+fdOffAttributes+4]); attrs != fileAttributeNormal {
		t.Fatalf("file attrs=0x%X", attrs)
	}
	hi := binary.LittleEndian.Uint32(buf[off+fdOffSizeHigh : off+fdOffSizeHigh+4])
	lo := binary.LittleEndian.Uint32(buf[off+fdOffSizeLow : off+fdOffSizeLow+4])
	if uint64(hi)<<32|uint64(lo) != 0x123456789 {
		t.Fatalf("file size=%d", uint64(hi)<<32|uint64(lo))
	}
	ft := binary.LittleEndian.Uint64(buf[off+fdOffWriteTime : off+fdOffWriteTime+8])
	if ft == 0 {
		t.Fatal("ftLastWriteTime 未写入")
	}
	// 2026-01-02T03:04:05Z 对应 FILETIME 应可反向验证: 1970 后约 56 年
	if ft < filetimeEpochDiff {
		t.Fatalf("filetime too small: %d", ft)
	}
	// 文件名用 UTF-16 写入, 含反斜杠相对路径
	nameUnits = nameUnits[:0]
	for i := 0; i < 32; i++ {
		u := binary.LittleEndian.Uint16(buf[off+fdOffFileName+i*2:])
		if u == 0 {
			break
		}
		nameUnits = append(nameUnits, u)
	}
	if got := string(utf16.Decode(nameUnits)); got != `proj\a.txt` {
		t.Fatalf("file name=%q", got)
	}
}

func TestBuildFileGroupDescriptorRejectsEmptyAndLong(t *testing.T) {
	if _, err := buildFileGroupDescriptor(nil); err == nil {
		t.Fatal("空清单应报错")
	}
	long := make([]byte, 260)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := buildFileGroupDescriptor([]ManifestEntry{{RelPath: string(long)}}); err == nil {
		t.Fatal("超长文件名应报错")
	}
}
