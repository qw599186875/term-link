//go:build windows

package sftpdrag

import (
	"bytes"
	"errors"
	"syscall"
	"testing"
	"unsafe"
)

// comCall 通过 COM vtable 直接调用对象方法(模拟系统壳层的调用路径)。
func comCall(iface uintptr, method int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(iface))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(method)*uintptr(ptrSize)))
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, iface)
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

func addrOf(v any) uintptr { return 0 } // 占位避免误用

func TestDataObjectComCallbacks(t *testing.T) {
	fs := newFakeFS()
	mod := "2026-01-02T03:04:05Z"
	fs.addEntry("c1", "/proj", "proj", true, 0, mod)
	a := fs.addEntry("c1", "/proj/a.txt", "a.txt", false, 12, mod)
	empty := fs.addEntry("c1", "/proj/empty", "empty", true, 0, mod)
	fs.addChild("/proj", a)
	fs.addChild("/proj", empty)
	fs.files["/proj/a.txt"] = []byte("hello world!")

	m, err := BuildManifest(fs, "c1", "/proj", "proj")
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	ctx := newDragContext()
	dobj, err := newDataObjectState(ctx, fs, "c1", m)
	if err != nil {
		t.Fatalf("newDataObjectState: %v", err)
	}
	main := dobj.base

	// QueryInterface(IUnknown / IDataObject)
	ppv := uintptr(0)
	riid := iidIDataObject
	r := comCall(main, 0, uintptr(unsafe.Pointer(&riid)), uintptr(unsafe.Pointer(&ppv)))
	if uint32(r) != 0 || ppv != main {
		t.Fatalf("QI IDataObject: hr=0x%X ppv=%v want=%v", uint32(r), ppv, main)
	}
	comCall(ppv, 2)

	// QueryInterface(IDataObjectAsyncCapability) 返回独立接口槽
	riid = iidIDataObjectAsyncCapability
	ppv = 0
	r = comCall(main, 0, uintptr(unsafe.Pointer(&riid)), uintptr(unsafe.Pointer(&ppv)))
	if uint32(r) != 0 || ppv != dobj.asyncPtr() {
		t.Fatalf("QI async: hr=0x%X ppv=%v want=%v", uint32(r), ppv, dobj.asyncPtr())
	}
	var mode int32
	if r = comCall(ppv, 4, uintptr(unsafe.Pointer(&mode))); uint32(r) != 0 || mode != 1 {
		t.Fatalf("GetAsyncMode: hr=0x%X mode=%d", uint32(r), mode)
	}
	comCall(ppv, 2)

	// QueryInterface 未知接口
	unknown := mustGUID("11111111-2222-3333-4444-555555555555")
	ppv = 1
	r = comCall(main, 0, uintptr(unsafe.Pointer(&unknown)), uintptr(unsafe.Pointer(&ppv)))
	if uint32(r) != uint32(hrNoInterface) || ppv != 0 {
		t.Fatalf("QI unknown: hr=0x%X ppv=%v", uint32(r), ppv)
	}

	// EnumFormatEtc + Next
	var enumPtr uintptr
	r = comCall(main, 8, uintptr(datadirGet), uintptr(unsafe.Pointer(&enumPtr)))
	if uint32(r) != 0 || enumPtr == 0 {
		t.Fatalf("EnumFormatEtc: hr=0x%X ptr=%v", uint32(r), enumPtr)
	}
	var formats [4]formatEtc
	var fetched uint32
	r = comCall(enumPtr, 3, 4, uintptr(unsafe.Pointer(&formats[0])), uintptr(unsafe.Pointer(&fetched)))
	if uint32(r) != uint32(hrFalse) || fetched != 3 {
		t.Fatalf("Enum Next: hr=0x%X fetched=%d", uint32(r), fetched)
	}
	if formats[0].CfFormat != cfFileGroupDescriptorW || formats[0].Tymed != tymedHGlobal {
		t.Fatalf("format0=%+v", formats[0])
	}
	if formats[1].CfFormat != cfFileContents || formats[1].Tymed != tymedIStream || formats[1].Lindex != -1 {
		t.Fatalf("format1=%+v", formats[1])
	}
	comCall(enumPtr, 2)

	// GetData(FileGroupDescriptorW)
	fgdFmt := formatEtc{CfFormat: cfFileGroupDescriptorW, DwAspect: dvaspectContent, Lindex: -1, Tymed: tymedHGlobal}
	var medium stgMedium
	r = comCall(main, 3, uintptr(unsafe.Pointer(&fgdFmt)), uintptr(unsafe.Pointer(&medium)))
	if uint32(r) != 0 || medium.Tymed != tymedHGlobal || medium.Union == 0 {
		t.Fatalf("GetData FGD: hr=0x%X medium=%+v", uint32(r), medium)
	}
	src, _, _ := procGlobalLock.Call(medium.Union)
	if src == 0 {
		t.Fatal("GlobalLock FGD 失败")
	}
	got := make([]byte, len(dobj.fgd))
	copy(got, unsafe.Slice((*byte)(unsafe.Pointer(src)), len(got)))
	_, _, _ = procGlobalUnlock.Call(medium.Union)
	if !bytes.Equal(got, dobj.fgd) {
		t.Fatal("FGD 数据与预期不一致")
	}
	releaseStgMedium(&medium)

	// QueryGetData 识别目录项没有 FileContents
	dirIdx := 0
	for i, e := range m.Entries {
		if e.IsDir {
			dirIdx = i
			break
		}
	}
	var fileIdx = -1
	for i, e := range m.Entries {
		if e.RelPath == `proj\a.txt` {
			fileIdx = i
		}
	}
	if fileIdx < 0 {
		t.Fatal("清单缺少 a.txt")
	}
	dirFmt := formatEtc{CfFormat: cfFileContents, DwAspect: dvaspectContent, Lindex: int32(dirIdx), Tymed: tymedIStream}
	r = comCall(main, 5, uintptr(unsafe.Pointer(&dirFmt)))
	if uint32(r) != uint32(hrDvELindex) {
		t.Fatalf("QueryGetData dir: hr=0x%X", uint32(r))
	}

	// GetData(FileContents) + IStream 读取/Seek/Stat/Clone
	fileFmt := formatEtc{CfFormat: cfFileContents, DwAspect: dvaspectContent, Lindex: int32(fileIdx), Tymed: tymedIStream}
	var streamMedium stgMedium
	r = comCall(main, 3, uintptr(unsafe.Pointer(&fileFmt)), uintptr(unsafe.Pointer(&streamMedium)))
	if uint32(r) != 0 || streamMedium.Tymed != tymedIStream || streamMedium.Union == 0 {
		t.Fatalf("GetData FileContents: hr=0x%X medium=%+v", uint32(r), streamMedium)
	}
	stream := streamMedium.Union

	buf := make([]byte, 5)
	var read uint32
	r = comCall(stream, 3, uintptr(unsafe.Pointer(&buf[0])), 5, uintptr(unsafe.Pointer(&read)))
	if uint32(r) != 0 || read != 5 || string(buf) != "hello" {
		t.Fatalf("Read1: hr=0x%X read=%d data=%q", uint32(r), read, string(buf))
	}

	var newPos uint64
	if r = comCall(stream, 5, 0, 2, uintptr(unsafe.Pointer(&newPos))); uint32(r) != 0 || newPos != 12 {
		t.Fatalf("Seek END: hr=0x%X pos=%d", uint32(r), newPos)
	}
	buf2 := make([]byte, 8)
	read = 99
	if r = comCall(stream, 3, uintptr(unsafe.Pointer(&buf2[0])), 8, uintptr(unsafe.Pointer(&read))); uint32(r) != 0 || read != 0 {
		t.Fatalf("Read EOF: hr=0x%X read=%d", uint32(r), read)
	}
	if r = comCall(stream, 5, 6, 0, uintptr(unsafe.Pointer(&newPos))); uint32(r) != 0 || newPos != 6 {
		t.Fatalf("Seek SET: hr=0x%X pos=%d", uint32(r), newPos)
	}
	buf3 := make([]byte, 6)
	if r = comCall(stream, 3, uintptr(unsafe.Pointer(&buf3[0])), 6, uintptr(unsafe.Pointer(&read))); uint32(r) != 0 || read != 6 || string(buf3) != "world!" {
		t.Fatalf("Read2: hr=0x%X read=%d data=%q", uint32(r), read, string(buf3))
	}

	var st statStg
	if r = comCall(stream, 12, uintptr(unsafe.Pointer(&st)), 0); uint32(r) != 0 || st.Type != stgtyStream || st.CbSize != 12 {
		t.Fatalf("Stat: hr=0x%X st=%+v", uint32(r), st)
	}
	var clone uintptr
	if r = comCall(stream, 13, uintptr(unsafe.Pointer(&clone))); uint32(r) != 0 || clone == 0 {
		t.Fatalf("Clone: hr=0x%X ptr=%v", uint32(r), clone)
	}
	comCall(clone, 2)

	// 目标通过 SetData 写入 HGLOBAL 格式再取回(拖拽预览图路径)
	customCf := uint16(0xC123)
	customFmt := formatEtc{CfFormat: customCf, DwAspect: dvaspectContent, Lindex: -1, Tymed: tymedHGlobal}
	setBytes := []byte{1, 2, 3, 4}
	setMed := stgMedium{Tymed: tymedHGlobal, Union: copyToHGlobal(setBytes)}
	r = comCall(main, 7, uintptr(unsafe.Pointer(&customFmt)), uintptr(unsafe.Pointer(&setMed)), 0)
	if uint32(r) != 0 {
		t.Fatalf("SetData: hr=0x%X", uint32(r))
	}
	globalFree(setMed.Union)
	var outMed stgMedium
	r = comCall(main, 3, uintptr(unsafe.Pointer(&customFmt)), uintptr(unsafe.Pointer(&outMed)))
	if uint32(r) != 0 || outMed.Tymed != tymedHGlobal {
		t.Fatalf("GetData extra: hr=0x%X med=%+v", uint32(r), outMed)
	}
	extra := readHGlobal(outMed.Union)
	if !bytes.Equal(extra, setBytes) {
		t.Fatalf("extra=%v want=%v", extra, setBytes)
	}
	releaseStgMedium(&outMed)

	// 释放流与数据对象, 所有 COM 对象应清零
	releaseStgMedium(&streamMedium)
	r = comCall(main, 2)
	if r != 0 {
		t.Fatalf("dataObj release ret=%d", r)
	}
	if ctx.liveCount() != 0 {
		t.Fatalf("COM 对象未全部释放: live=%d", ctx.liveCount())
	}
	if resolveCom(main) != nil {
		t.Fatal("dataObject 仍注册在 COM 表中")
	}
}

func TestStreamReadFailurePropagates(t *testing.T) {
	fs := newFakeFS()
	fs.addEntry("c1", "/f.bin", "f.bin", false, 4, "")
	fs.files["/f.bin"] = []byte("data")
	m, err := BuildManifest(fs, "c1", "/f.bin", "f.bin")
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	ctx := newDragContext()
	dobj, err := newDataObjectState(ctx, fs, "c1", m)
	if err != nil {
		t.Fatalf("dataobject: %v", err)
	}
	// 打开时才失败
	fs.openErr = errors.New("connection lost")
	fmtEtc := formatEtc{CfFormat: cfFileContents, DwAspect: dvaspectContent, Lindex: 0, Tymed: tymedIStream}
	var med stgMedium
	if r := comCall(dobj.base, 3, uintptr(unsafe.Pointer(&fmtEtc)), uintptr(unsafe.Pointer(&med))); uint32(r) != 0 {
		t.Fatalf("GetData: hr=0x%X", uint32(r))
	}
	var buf [4]byte
	var read uint32
	r := comCall(med.Union, 3, uintptr(unsafe.Pointer(&buf[0])), 4, uintptr(unsafe.Pointer(&read)))
	if uint32(r) != uint32(hrFail) || read != 0 {
		t.Fatalf("Read failure: hr=0x%X read=%d", uint32(r), read)
	}
	releaseStgMedium(&med)
	comCall(dobj.base, 2)
	if ctx.liveCount() != 0 {
		t.Fatalf("live=%d", ctx.liveCount())
	}
}

func TestDropSourceComCallbacks(t *testing.T) {
	ctx := newDragContext()
	ds, err := newDropSourceState(ctx)
	if err != nil {
		t.Fatalf("newDropSourceState: %v", err)
	}
	if r := comCall(ds.ptr, 3, 0, uintptr(mkLButton)); uint32(r) != 0 {
		t.Fatalf("继续拖拽: hr=0x%X", uint32(r))
	}
	if r := comCall(ds.ptr, 3, 0, 0); uint32(r) != uint32(hrDragDropSDrop) {
		t.Fatalf("松手投放: hr=0x%X", uint32(r))
	}
	if r := comCall(ds.ptr, 3, 1, uintptr(mkLButton)); uint32(r) != uint32(hrDragDropSCancel) {
		t.Fatalf("ESC 取消: hr=0x%X", uint32(r))
	}
	if r := comCall(ds.ptr, 4, 1); uint32(r) != uint32(hrDragDropSUseDefCursor) {
		t.Fatalf("GiveFeedback: hr=0x%X", uint32(r))
	}
	comCall(ds.ptr, 2)
	if ctx.liveCount() != 0 {
		t.Fatalf("live=%d", ctx.liveCount())
	}
}
