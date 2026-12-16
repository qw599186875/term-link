//go:build windows

package sftpdrag

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dataObjectState 实现 IDataObject + IDataObjectAsyncCapability。
// COM 接口块固定两个字: 槽 0 为主 IDataObject(亦作 IUnknown), 槽 1 为异步能力接口。
type dataObjectState struct {
	base    uintptr
	ctx     *dragContext
	fs      RemoteFS
	connID  string
	entries []ManifestEntry
	fgd     []byte
	formats []formatEtc
	refs    atomic.Int32
	asyncOn atomic.Int32
	inOp    atomic.Int32
	extraMu sync.Mutex
	extra   map[extraKey][]byte
}

type extraKey struct {
	cf     uint16
	lindex int32
}

var errMemAlloc = errors.New("原生内存分配失败")

func newDataObjectState(ctx *dragContext, fs RemoteFS, connID string, m *Manifest) (*dataObjectState, error) {
	initVtables()
	fgd, err := buildFileGroupDescriptor(m.Entries)
	if err != nil {
		return nil, err
	}
	base := globalAlloc(gmemZeroInit, uintptr(2*ptrSize))
	if base == 0 {
		return nil, errMemAlloc
	}
	writeSlot(base, 0, vtblDataObject)
	writeSlot(base, 1, vtblDataObjectAsync)

	st := &dataObjectState{
		base:    base,
		ctx:     ctx,
		fs:      fs,
		connID:  connID,
		entries: m.Entries,
		fgd:     fgd,
		formats: []formatEtc{
			{CfFormat: cfFileGroupDescriptorW, DwAspect: dvaspectContent, Lindex: -1, Tymed: tymedHGlobal},
			{CfFormat: cfFileContents, DwAspect: dvaspectContent, Lindex: -1, Tymed: tymedIStream},
			{CfFormat: cfPreferredDropEffect, DwAspect: dvaspectContent, Lindex: -1, Tymed: tymedHGlobal},
		},
		extra: make(map[extraKey][]byte),
	}
	// 默认允许目标异步取数(Explorer 拖大文件后不阻塞松手)。
	st.asyncOn.Store(1)
	st.refs.Store(1)
	registerCom(base, st)
	registerCom(base+uintptr(ptrSize), st)
	ctx.objCreated()
	return st, nil
}

func (d *dataObjectState) asyncPtr() uintptr { return d.base + uintptr(ptrSize) }

func (d *dataObjectState) addRef() uintptr {
	n := d.refs.Add(1)
	d.ctx.touch()
	return uintptr(n)
}

func (d *dataObjectState) release() uintptr {
	n := d.refs.Add(-1)
	d.ctx.touch()
	if n <= 0 {
		unregisterCom(d.base)
		unregisterCom(d.asyncPtr())
		globalFree(d.base)
		d.ctx.objFreed()
		return 0
	}
	return uintptr(n)
}

func (d *dataObjectState) queryInterface(riid *windows.GUID, ppv *uintptr) uintptr {
	if ppv == nil {
		return hrInvalidArg
	}
	*ppv = 0
	d.ctx.touch()
	switch {
	case isGUID(riid, iidUnknown), isGUID(riid, iidIDataObject):
		d.addRef()
		*ppv = d.base
		return hrOK
	case isGUID(riid, iidIDataObjectAsyncCapability):
		d.addRef()
		*ppv = d.asyncPtr()
		return hrOK
	default:
		return hrNoInterface
	}
}

// getExtra 读取目标通过 SetData 写入的任意 HGLOBAL 格式(例如拖拽预览图)。
func (d *dataObjectState) getExtra(cf uint16, lindex int32) ([]byte, bool) {
	d.extraMu.Lock()
	defer d.extraMu.Unlock()
	b, ok := d.extra[extraKey{cf: cf, lindex: lindex}]
	return b, ok
}

func (d *dataObjectState) setExtra(cf uint16, lindex int32, data []byte) {
	d.extraMu.Lock()
	d.extra[extraKey{cf: cf, lindex: lindex}] = data
	d.extraMu.Unlock()
}

// getData 按 FORMATETC 渲染数据。
func (d *dataObjectState) getData(f *formatEtc, medium *stgMedium) uintptr {
	if f == nil || medium == nil {
		return hrInvalidArg
	}
	*medium = stgMedium{}
	d.ctx.touch()
	if f.DwAspect != dvaspectContent {
		return hrDvEAspect
	}

	switch f.CfFormat {
	case cfFileGroupDescriptorW:
		if f.Tymed&tymedHGlobal == 0 {
			return hrDvETymed
		}
		h := copyToHGlobal(d.fgd)
		if h == 0 {
			return hrOutOfMemory
		}
		*medium = stgMedium{Tymed: tymedHGlobal, Union: h}
		return hrOK

	case cfPreferredDropEffect:
		if f.Tymed&tymedHGlobal == 0 {
			return hrDvETymed
		}
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], dropeffectCopy)
		h := copyToHGlobal(buf[:])
		if h == 0 {
			return hrOutOfMemory
		}
		*medium = stgMedium{Tymed: tymedHGlobal, Union: h}
		return hrOK

	case cfFileContents:
		if f.Tymed&tymedIStream == 0 {
			return hrDvETymed
		}
		idx := int(f.Lindex)
		if idx < 0 || idx >= len(d.entries) {
			return hrDvELindex
		}
		e := d.entries[idx]
		if e.IsDir {
			return hrDvELindex
		}
		s, err := newStreamState(d.ctx, d.fs, d.connID, e)
		if err != nil {
			slog.Error("sftpdrag: 创建远端文件流失败", "conn", d.connID, "path", e.RemotePath, "err", err)
			return hrFail
		}
		*medium = stgMedium{Tymed: tymedIStream, Union: s.ptr}
		return hrOK
	}

	// 非内置格式: 返回目标通过 SetData 写入的 HGLOBAL 数据。
	if data, ok := d.getExtra(f.CfFormat, f.Lindex); ok {
		if f.Tymed&tymedHGlobal == 0 {
			return hrDvETymed
		}
		h := copyToHGlobal(data)
		if h == 0 {
			return hrOutOfMemory
		}
		*medium = stgMedium{Tymed: tymedHGlobal, Union: h}
		return hrOK
	}
	return hrDvEFormatEtc
}

func (d *dataObjectState) queryGetData(f *formatEtc) uintptr {
	if f == nil {
		return hrInvalidArg
	}
	d.ctx.touch()
	if f.DwAspect != dvaspectContent {
		return hrDvEAspect
	}
	switch f.CfFormat {
	case cfFileGroupDescriptorW, cfPreferredDropEffect:
		if f.Tymed&tymedHGlobal == 0 {
			return hrDvETymed
		}
		return hrOK
	case cfFileContents:
		if f.Tymed&tymedIStream == 0 {
			return hrDvETymed
		}
		idx := int(f.Lindex)
		// lindex=-1 表示“该格式整体存在”, 枚举阶段目标可能以此探测; 实际取数必须给合法索引。
		if idx == -1 && len(d.entries) > 0 {
			return hrOK
		}
		if idx < 0 || idx >= len(d.entries) || d.entries[idx].IsDir {
			return hrDvELindex
		}
		return hrOK
	}
	if _, ok := d.getExtra(f.CfFormat, f.Lindex); ok {
		if f.Tymed&tymedHGlobal == 0 {
			return hrDvETymed
		}
		return hrOK
	}
	return hrDvEFormatEtc
}

func (d *dataObjectState) getCanonicalFormatEtc(in, out *formatEtc) uintptr {
	if in == nil || out == nil {
		return hrInvalidArg
	}
	d.ctx.touch()
	*out = *in
	out.Ptd = 0
	return hrDataSameFormatEtc
}

func (d *dataObjectState) setData(f *formatEtc, medium *stgMedium, release bool) uintptr {
	if f == nil || medium == nil {
		return hrInvalidArg
	}
	d.ctx.touch()
	if medium.Tymed&tymedHGlobal != 0 {
		data := readHGlobal(medium.Union)
		if data == nil {
			data = []byte{}
		}
		d.setExtra(f.CfFormat, f.Lindex, data)
		if release {
			releaseStgMedium(medium)
			*medium = stgMedium{}
		}
		return hrOK
	}
	return hrNotImpl
}

func (d *dataObjectState) enumFormatEtc(dwDirection uint32, ppEnum *uintptr) uintptr {
	if ppEnum == nil {
		return hrInvalidArg
	}
	*ppEnum = 0
	d.ctx.touch()
	if dwDirection != datadirGet {
		return hrNotImpl
	}
	formats := make([]formatEtc, len(d.formats))
	copy(formats, d.formats)
	e, err := newEnumState(d.ctx, formats, 0)
	if err != nil {
		return hrOutOfMemory
	}
	*ppEnum = e.ptr
	return hrOK
}

// ---- IDataObject 回调入口(参数统一按机器字传入, 内部转具体类型) ----

func resolveDataObject(this uintptr) *dataObjectState {
	st, _ := resolveCom(this).(*dataObjectState)
	return st
}

func dobjQueryInterface(this, riid, ppv uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil {
		return hrNoInterface
	}
	return d.queryInterface((*windows.GUID)(unsafe.Pointer(riid)), (*uintptr)(unsafe.Pointer(ppv)))
}

func dobjAddRef(this uintptr) uintptr {
	if d := resolveDataObject(this); d != nil {
		return d.addRef()
	}
	return 0
}

func dobjRelease(this uintptr) uintptr {
	if d := resolveDataObject(this); d != nil {
		return d.release()
	}
	return 0
}

func dobjGetData(this, fmtPtr, mediumPtr uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil {
		return hrFail
	}
	return d.getData((*formatEtc)(unsafe.Pointer(fmtPtr)), (*stgMedium)(unsafe.Pointer(mediumPtr)))
}

func dobjGetDataHere(this, fmtPtr, mediumPtr uintptr) uintptr { return hrNotImpl }

func dobjQueryGetData(this, fmtPtr uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil {
		return hrFail
	}
	return d.queryGetData((*formatEtc)(unsafe.Pointer(fmtPtr)))
}

func dobjGetCanonicalFormatEtc(this, inPtr, outPtr uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil {
		return hrFail
	}
	return d.getCanonicalFormatEtc((*formatEtc)(unsafe.Pointer(inPtr)), (*formatEtc)(unsafe.Pointer(outPtr)))
}

func dobjSetData(this, fmtPtr, mediumPtr, release uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil {
		return hrFail
	}
	return d.setData((*formatEtc)(unsafe.Pointer(fmtPtr)), (*stgMedium)(unsafe.Pointer(mediumPtr)), release != 0)
}

func dobjEnumFormatEtc(this, dwDirection, ppEnum uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil {
		return hrFail
	}
	return d.enumFormatEtc(uint32(dwDirection), (*uintptr)(unsafe.Pointer(ppEnum)))
}

func dobjDAdvise(this, fmtPtr, advf, sink, conn uintptr) uintptr { return hrOleEAdviseNotSupport }
func dobjDUnadvise(this, conn uintptr) uintptr                   { return hrNotImpl }
func dobjEnumDAdvise(this, ppEnum uintptr) uintptr               { return hrNotImpl }

// ---- IDataObjectAsyncCapability 回调入口 ----

func dobjAsyncSetAsyncMode(this, v uintptr) uintptr {
	if d := resolveDataObject(this); d != nil {
		d.ctx.touch()
		if v != 0 {
			d.asyncOn.Store(1)
		} else {
			d.asyncOn.Store(0)
		}
	}
	return hrOK
}

func dobjAsyncGetAsyncMode(this, outPtr uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil || outPtr == 0 {
		return hrInvalidArg
	}
	d.ctx.touch()
	*(*int32)(unsafe.Pointer(outPtr)) = d.asyncOn.Load()
	return hrOK
}

func dobjAsyncStartOperation(this, pbc uintptr) uintptr {
	if d := resolveDataObject(this); d != nil {
		d.ctx.touch()
		d.inOp.Store(1)
	}
	return hrOK
}

func dobjAsyncInOperation(this, outPtr uintptr) uintptr {
	d := resolveDataObject(this)
	if d == nil || outPtr == 0 {
		return hrInvalidArg
	}
	d.ctx.touch()
	*(*int32)(unsafe.Pointer(outPtr)) = d.inOp.Load()
	return hrOK
}

func dobjAsyncEndOperation(this, hr, pbc, effects uintptr) uintptr {
	if d := resolveDataObject(this); d != nil {
		d.ctx.touch()
		d.inOp.Store(0)
		slog.Info("sftpdrag: 壳层异步取数结束", "hr", uint32(hr), "effects", uint32(effects))
		if int32(uint32(hr)) < 0 {
			d.ctx.recordTaskError(fmt.Errorf("系统复制失败: 0x%08X", uint32(hr)))
		}
		// 壳层异步操作结束: 立即落任务终态, 避免队列长期停留在 transferring。
		d.ctx.finalizeTask()
	}
	return hrOK
}
