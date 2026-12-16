//go:build windows

package sftpdrag

import (
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ---- Win32 / OLE 动态绑定 ----

var (
	modOle32    = syscall.NewLazyDLL("ole32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procOleInitialize             = modOle32.NewProc("OleInitialize")
	procOleUninitialize           = modOle32.NewProc("OleUninitialize")
	procDoDragDrop                = modOle32.NewProc("DoDragDrop")
	procCoMarshalInterThread      = modOle32.NewProc("CoMarshalInterThreadInterfaceInStream")
	procCoGetInterfaceAndRelease  = modOle32.NewProc("CoGetInterfaceAndReleaseStream")
	procReleaseStgMedium          = modOle32.NewProc("ReleaseStgMedium")
	procRegisterClipboardFormatW  = modUser32.NewProc("RegisterClipboardFormatW")
	procMsgWaitForMultipleObjects = modUser32.NewProc("MsgWaitForMultipleObjects")
	procPeekMessageW              = modUser32.NewProc("PeekMessageW")
	procTranslateMessage          = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW          = modUser32.NewProc("DispatchMessageW")
	procGetAsyncKeyState          = modUser32.NewProc("GetAsyncKeyState")

	procGlobalAlloc  = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock   = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock = modKernel32.NewProc("GlobalUnlock")
	procGlobalSize   = modKernel32.NewProc("GlobalSize")
	procGlobalFree   = modKernel32.NewProc("GlobalFree")
)

const (
	ptrSize = int(unsafe.Sizeof(uintptr(0)))

	gmemFixed    = 0x0000
	gmemZeroInit = 0x0040

	// HRESULT / OLE 常量
	hrOK                    = uintptr(0)
	hrFalse                 = uintptr(1)
	hrNotImpl               = uintptr(0x80004001)
	hrNoInterface           = uintptr(0x80004002)
	hrFail                  = uintptr(0x80004005)
	hrInvalidArg            = uintptr(0x80070057)
	hrOutOfMemory           = uintptr(0x8007000E)
	hrDataSameFormatEtc     = uintptr(0x00040130)
	hrDvEAspect             = uintptr(0x8004006B)
	hrDvEFormatEtc          = uintptr(0x80040064)
	hrDvELindex             = uintptr(0x80040068)
	hrDvETymed              = uintptr(0x80040069)
	hrOleEAdviseNotSupport  = uintptr(0x80040003)
	hrDragDropSCancel       = uintptr(0x00040101)
	hrDragDropSDrop         = uintptr(0x00040100)
	hrDragDropSUseDefCursor = uintptr(0x00040102)

	dropeffectNone = uint32(0)
	dropeffectCopy = uint32(1)

	dvaspectContent = uint32(1)
	datadirGet      = uint32(1)

	tymedHGlobal uint32 = 1
	tymedIStream uint32 = 4

	cfHDrop = uint16(15)

	stgtyStream = uint32(2)

	mkLButton  = uint32(0x0001)
	vkLButton  = 0x01
	pmRemove   = uint32(0x0001)
	qsAllInput = uint32(0x04FF)
)

var (
	iidUnknown                    = mustGUID("00000000-0000-0000-c000-000000000046")
	iidIDataObject                = mustGUID("0000010e-0000-0000-c000-000000000046")
	iidIDataObjectAsyncCapability = mustGUID("3d8b0590-f691-11d2-8ea9-006097df5bd4")
	iidIStream                    = mustGUID("0000000c-0000-0000-c000-000000000046")
	iidIEnumFORMATETC             = mustGUID("00000103-0000-0000-c000-000000000046")
	iidIDropSource                = mustGUID("00000121-0000-0000-c000-000000000046")
)

func mustGUID(s string) windows.GUID {
	// GUIDFromString 底层 CLSIDFromString 要求花括号格式。
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic("sftpdrag: 非法 GUID " + s + ": " + err.Error())
	}
	return g
}

// isGUID 安全比较 COM 请求的接口 id。
func isGUID(riid *windows.GUID, want windows.GUID) bool {
	return riid != nil && *riid == want
}

func succeeded(hr uintptr) bool { return int32(uint32(hr)) >= 0 }

// ---- COM 内存布局 ----

// formatEtc 对应 Win32 FORMATETC(x64 下 32 字节: cfFormat 后 6 字节对齐填充)。
type formatEtc struct {
	CfFormat uint16
	Ptd      uintptr
	DwAspect uint32
	Lindex   int32
	Tymed    uint32
}

// stgMedium 对应 Win32 STGMEDIUM(x64 下 24 字节)。
type stgMedium struct {
	Tymed          uint32
	_              uint32
	Union          uintptr
	PUnkForRelease uintptr
}

// fileTime 对应 Win32 FILETIME。
type fileTime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

// statStg 对应 Win32 STATSTG(x64 下 80 字节)。
type statStg struct {
	PwcsName          uintptr
	Type              uint32
	_                 uint32
	CbSize            uint64
	Mtime             fileTime
	Ctime             fileTime
	Atime             fileTime
	GrfMode           uint32
	GrfLocksSupported uint32
	Clsid             windows.GUID
	GrfStateBits      uint32
	Reserved          uint32
}

// ---- COM 对象注册表(原生接口指针 → Go 状态) ----

var (
	comRegMu sync.RWMutex
	comReg   = make(map[uintptr]any)
)

func registerCom(ptr uintptr, st any) {
	comRegMu.Lock()
	comReg[ptr] = st
	comRegMu.Unlock()
}

func unregisterCom(ptr uintptr) {
	comRegMu.Lock()
	delete(comReg, ptr)
	comRegMu.Unlock()
}

func resolveCom(ptr uintptr) any {
	comRegMu.RLock()
	st := comReg[ptr]
	comRegMu.RUnlock()
	return st
}

// ---- 全局内存 / COM 对象块分配 ----

func globalAlloc(flags, size uintptr) uintptr {
	if size == 0 {
		size = 1
	}
	r, _, _ := procGlobalAlloc.Call(flags, size)
	return r
}

func globalFree(ptr uintptr) {
	if ptr != 0 {
		_, _, _ = procGlobalFree.Call(ptr)
	}
}

// allocVtable 在进程原生堆上分配 vtable, 填入 COM 回调函数地址。
func allocVtable(fns ...uintptr) uintptr {
	mem := globalAlloc(gmemZeroInit, uintptr(len(fns))*uintptr(ptrSize))
	if mem == 0 {
		panic("sftpdrag: 分配 COM vtable 失败")
	}
	slots := unsafe.Slice((*uintptr)(unsafe.Pointer(mem)), len(fns))
	copy(slots, fns)
	return mem
}

// allocInterfaceBlock 分配原生 COM 接口块(第一个字为 vtable 指针), 返回接口指针。
func allocInterfaceBlock(vtbl uintptr) uintptr {
	mem := globalAlloc(gmemZeroInit, uintptr(ptrSize))
	if mem == 0 {
		return 0
	}
	*(*uintptr)(unsafe.Pointer(mem)) = vtbl
	return mem
}

// replaceVtableSlot 写入接口块指定槽位的 vtable 指针(用于多接口对象)。
func writeSlot(ptr uintptr, slot int, val uintptr) {
	*(*uintptr)(unsafe.Add(unsafe.Pointer(ptr), slot*ptrSize)) = val
}

// copyToHGlobal 把字节切片复制到新分配的 HGLOBAL(供 STGMEDIUM 转移所有权)。
func copyToHGlobal(data []byte) uintptr {
	h := globalAlloc(gmemZeroInit, uintptr(len(data)))
	if h == 0 {
		return 0
	}
	dst, _, _ := procGlobalLock.Call(h)
	if dst == 0 {
		globalFree(h)
		return 0
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(dst)), len(data)), data)
	_, _, _ = procGlobalUnlock.Call(h)
	return h
}

// readHGlobal 复制 HGLOBAL 内容(用于 SetData 暂存任意 HGLOBAL 格式如拖拽预览图)。
func readHGlobal(h uintptr) []byte {
	if h == 0 {
		return nil
	}
	size, _, _ := procGlobalSize.Call(h)
	if size == 0 {
		return nil
	}
	src, _, _ := procGlobalLock.Call(h)
	if src == 0 {
		return nil
	}
	out := make([]byte, size)
	copy(out, unsafe.Slice((*byte)(unsafe.Pointer(src)), size))
	_, _, _ = procGlobalUnlock.Call(h)
	return out
}

// comRelease 调用任意 COM 接口指针的 IUnknown::Release(vtable 槽 2)。
func comRelease(ptr uintptr) {
	if ptr == 0 {
		return
	}
	vtbl := *(*uintptr)(unsafe.Pointer(ptr))
	release := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), 2*ptrSize))
	_, _, _ = syscall.SyscallN(release, ptr)
}

// releaseStgMedium 释放平台分配的数据媒介(测试/异常清理用)。
func releaseStgMedium(m *stgMedium) {
	if m != nil {
		_, _, _ = procReleaseStgMedium.Call(uintptr(unsafe.Pointer(m)))
	}
}

// ---- 剪贴板格式 id(进程内注册一次) ----

var (
	cfInitOnce             sync.Once
	cfFileGroupDescriptorW uint16
	cfFileContents         uint16
	cfPreferredDropEffect  uint16
)

func initClipboardFormats() {
	cfInitOnce.Do(func() {
		cfFileGroupDescriptorW = registerClipboardFormat("FileGroupDescriptorW")
		cfFileContents = registerClipboardFormat("FileContents")
		cfPreferredDropEffect = registerClipboardFormat("Preferred DropEffect")
	})
}

func registerClipboardFormat(name string) uint16 {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	return uint16(r)
}

// ---- COM vtable(全局仅注册一次) ----

var (
	vtblOnce            sync.Once
	vtblDataObject      uintptr
	vtblDataObjectAsync uintptr
	vtblIStream         uintptr
	vtblEnumFormatEtc   uintptr
	vtblDropSource      uintptr
)

func initVtables() {
	vtblOnce.Do(func() {
		initClipboardFormats()
		// IDataObject: IUnknown(3) + GetData/GetDataHere/QueryGetData/GetCanonicalFormatEtc/
		// SetData/EnumFormatEtc/DAdvise/DUnadvise/EnumDAdvise(9)
		vtblDataObject = allocVtable(
			windows.NewCallback(dobjQueryInterface),
			windows.NewCallback(dobjAddRef),
			windows.NewCallback(dobjRelease),
			windows.NewCallback(dobjGetData),
			windows.NewCallback(dobjGetDataHere),
			windows.NewCallback(dobjQueryGetData),
			windows.NewCallback(dobjGetCanonicalFormatEtc),
			windows.NewCallback(dobjSetData),
			windows.NewCallback(dobjEnumFormatEtc),
			windows.NewCallback(dobjDAdvise),
			windows.NewCallback(dobjDUnadvise),
			windows.NewCallback(dobjEnumDAdvise),
		)
		// IDataObjectAsyncCapability: IUnknown(3) + SetAsyncMode/GetAsyncMode/StartOperation/InOperation/EndOperation(5)
		vtblDataObjectAsync = allocVtable(
			windows.NewCallback(dobjQueryInterface),
			windows.NewCallback(dobjAddRef),
			windows.NewCallback(dobjRelease),
			windows.NewCallback(dobjAsyncSetAsyncMode),
			windows.NewCallback(dobjAsyncGetAsyncMode),
			windows.NewCallback(dobjAsyncStartOperation),
			windows.NewCallback(dobjAsyncInOperation),
			windows.NewCallback(dobjAsyncEndOperation),
		)
		// IStream: IUnknown(3) + Read/Write/Seek/SetSize/CopyTo/Commit/Revert/LockRegion/
		// UnlockRegion/Stat/Clone(11)
		vtblIStream = allocVtable(
			windows.NewCallback(streamQueryInterface),
			windows.NewCallback(streamAddRef),
			windows.NewCallback(streamRelease),
			windows.NewCallback(streamRead),
			windows.NewCallback(streamWrite),
			windows.NewCallback(streamSeek),
			windows.NewCallback(streamSetSize),
			windows.NewCallback(streamCopyTo),
			windows.NewCallback(streamCommit),
			windows.NewCallback(streamRevert),
			windows.NewCallback(streamLockRegion),
			windows.NewCallback(streamUnlockRegion),
			windows.NewCallback(streamStat),
			windows.NewCallback(streamClone),
		)
		// IEnumFORMATETC: IUnknown(3) + Next/Skip/Reset/Clone(4)
		vtblEnumFormatEtc = allocVtable(
			windows.NewCallback(enumQueryInterface),
			windows.NewCallback(enumAddRef),
			windows.NewCallback(enumRelease),
			windows.NewCallback(enumNext),
			windows.NewCallback(enumSkip),
			windows.NewCallback(enumReset),
			windows.NewCallback(enumClone),
		)
		// IDropSource: IUnknown(3) + QueryContinueDrag/GiveFeedback(2)
		vtblDropSource = allocVtable(
			windows.NewCallback(dropSourceQueryInterface),
			windows.NewCallback(dropSourceAddRef),
			windows.NewCallback(dropSourceRelease),
			windows.NewCallback(dropSourceQueryContinueDrag),
			windows.NewCallback(dropSourceGiveFeedback),
		)
	})
}

// ---- 单次拖拽的 COM 对象生命周期上下文 ----

// dragContext 跟踪本次拖拽创建的 COM 对象数量与最近活动时间。
// DoDragDrop 返回后, Explorer 可能异步读取流; 需保持 STA 消息泵直到对象全部释放。
type dragContext struct {
	live         atomic.Int32
	lastActivity atomic.Int64

	// 拖出下载任务(可选): 壳层首次读取文件流时惰性创建, 用于进度/失败/完成上报。
	taskMu        sync.Mutex
	taskCreated   bool
	taskFactory   func(DragTaskInfo) DragTask
	taskInfo      DragTaskInfo
	task          DragTask
	taskErr       error
	taskFinalized bool
}

func newDragContext() *dragContext {
	c := &dragContext{}
	c.touch()
	return c
}

func (c *dragContext) touch() {
	if c != nil {
		c.lastActivity.Store(time.Now().UnixNano())
	}
}

func (c *dragContext) objCreated() {
	if c != nil {
		c.live.Add(1)
		c.touch()
	}
}

func (c *dragContext) objFreed() {
	if c != nil {
		c.live.Add(-1)
		c.touch()
	}
}

func (c *dragContext) liveCount() int32 {
	if c == nil {
		return 0
	}
	return c.live.Load()
}

func (c *dragContext) idleSince() time.Duration {
	if c == nil {
		return 0
	}
	last := c.lastActivity.Load()
	if last == 0 {
		return 0
	}
	return time.Since(time.Unix(0, last))
}
