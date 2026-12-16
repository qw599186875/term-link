//go:build windows

package sftpdrag

import (
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// enumState 实现 IEnumFORMATETC, 向拖放目标枚举数据对象支持的全部剪贴板格式。
type enumState struct {
	ptr     uintptr
	ctx     *dragContext
	refs    atomic.Int32
	mu      sync.Mutex
	formats []formatEtc
	idx     int
}

func newEnumState(ctx *dragContext, formats []formatEtc, idx int) (*enumState, error) {
	initVtables()
	ptr := allocInterfaceBlock(vtblEnumFormatEtc)
	if ptr == 0 {
		return nil, errMemAlloc
	}
	if idx < 0 {
		idx = 0
	}
	if idx > len(formats) {
		idx = len(formats)
	}
	st := &enumState{
		ptr:     ptr,
		ctx:     ctx,
		formats: formats,
		idx:     idx,
	}
	st.refs.Store(1)
	registerCom(ptr, st)
	ctx.objCreated()
	return st, nil
}

func (e *enumState) addRef() uintptr {
	n := e.refs.Add(1)
	e.ctx.touch()
	return uintptr(n)
}

func (e *enumState) release() uintptr {
	n := e.refs.Add(-1)
	e.ctx.touch()
	if n <= 0 {
		unregisterCom(e.ptr)
		globalFree(e.ptr)
		e.ctx.objFreed()
		return 0
	}
	return uintptr(n)
}

func (e *enumState) queryInterface(riid *windows.GUID, ppv *uintptr) uintptr {
	if ppv == nil {
		return hrInvalidArg
	}
	*ppv = 0
	e.ctx.touch()
	if isGUID(riid, iidUnknown) || isGUID(riid, iidIEnumFORMATETC) {
		e.addRef()
		*ppv = e.ptr
		return hrOK
	}
	return hrNoInterface
}

func (e *enumState) next(celt uint32, rgelt *formatEtc, fetched *uint32) uintptr {
	e.ctx.touch()
	e.mu.Lock()
	defer e.mu.Unlock()
	if celt == 0 {
		if fetched != nil {
			*fetched = 0
		}
		return hrOK
	}
	if rgelt == nil {
		return hrInvalidArg
	}
	n := 0
	step := int(unsafe.Sizeof(formatEtc{}))
	for n < int(celt) && e.idx < len(e.formats) {
		dst := (*formatEtc)(unsafe.Add(unsafe.Pointer(rgelt), n*step))
		*dst = e.formats[e.idx]
		e.idx++
		n++
	}
	if fetched != nil {
		*fetched = uint32(n)
	}
	if n == int(celt) {
		return hrOK
	}
	return hrFalse
}

func (e *enumState) skip(celt uint32) uintptr {
	e.ctx.touch()
	e.mu.Lock()
	defer e.mu.Unlock()
	remaining := len(e.formats) - e.idx
	if int(celt) > remaining {
		e.idx = len(e.formats)
		return hrFalse
	}
	e.idx += int(celt)
	return hrOK
}

func resolveEnum(this uintptr) *enumState {
	st, _ := resolveCom(this).(*enumState)
	return st
}

func enumQueryInterface(this, riid, ppv uintptr) uintptr {
	e := resolveEnum(this)
	if e == nil {
		return hrNoInterface
	}
	return e.queryInterface((*windows.GUID)(unsafe.Pointer(riid)), (*uintptr)(unsafe.Pointer(ppv)))
}

func enumAddRef(this uintptr) uintptr {
	if e := resolveEnum(this); e != nil {
		return e.addRef()
	}
	return 0
}

func enumRelease(this uintptr) uintptr {
	if e := resolveEnum(this); e != nil {
		return e.release()
	}
	return 0
}

func enumNext(this, celt, rgelt, fetched uintptr) uintptr {
	e := resolveEnum(this)
	if e == nil {
		return hrFail
	}
	return e.next(uint32(celt), (*formatEtc)(unsafe.Pointer(rgelt)), (*uint32)(unsafe.Pointer(fetched)))
}

func enumSkip(this, celt uintptr) uintptr {
	e := resolveEnum(this)
	if e == nil {
		return hrFail
	}
	return e.skip(uint32(celt))
}

func enumReset(this uintptr) uintptr {
	e := resolveEnum(this)
	if e == nil {
		return hrFail
	}
	e.ctx.touch()
	e.mu.Lock()
	e.idx = 0
	e.mu.Unlock()
	return hrOK
}

func enumClone(this, ppEnum uintptr) uintptr {
	e := resolveEnum(this)
	if e == nil || ppEnum == 0 {
		return hrInvalidArg
	}
	e.ctx.touch()
	e.mu.Lock()
	formats := make([]formatEtc, len(e.formats))
	copy(formats, e.formats)
	idx := e.idx
	e.mu.Unlock()
	clone, err := newEnumState(e.ctx, formats, idx)
	if err != nil {
		return hrOutOfMemory
	}
	*(*uintptr)(unsafe.Pointer(ppEnum)) = clone.ptr
	return hrOK
}
