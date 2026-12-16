//go:build windows

package sftpdrag

import (
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dropSourceState 实现 IDropSource: 控制拖拽何时结束(松手/ESC)并使用默认光标。
type dropSourceState struct {
	ptr   uintptr
	ctx   *dragContext
	refs  atomic.Int32
	esc   bool
	keyUp bool
}

func newDropSourceState(ctx *dragContext) (*dropSourceState, error) {
	initVtables()
	ptr := allocInterfaceBlock(vtblDropSource)
	if ptr == 0 {
		return nil, errMemAlloc
	}
	st := &dropSourceState{ptr: ptr, ctx: ctx}
	st.refs.Store(1)
	registerCom(ptr, st)
	ctx.objCreated()
	return st, nil
}

func (d *dropSourceState) addRef() uintptr {
	n := d.refs.Add(1)
	d.ctx.touch()
	return uintptr(n)
}

func (d *dropSourceState) release() uintptr {
	n := d.refs.Add(-1)
	d.ctx.touch()
	if n <= 0 {
		unregisterCom(d.ptr)
		globalFree(d.ptr)
		d.ctx.objFreed()
		return 0
	}
	return uintptr(n)
}

func (d *dropSourceState) queryInterface(riid *windows.GUID, ppv *uintptr) uintptr {
	if ppv == nil {
		return hrInvalidArg
	}
	*ppv = 0
	d.ctx.touch()
	if isGUID(riid, iidUnknown) || isGUID(riid, iidIDropSource) {
		d.addRef()
		*ppv = d.ptr
		return hrOK
	}
	return hrNoInterface
}

// queryContinueDrag 拖拽过程中由 OLE 循环调用: ESC 取消, 左键松开即投放, 否则继续。
func (d *dropSourceState) queryContinueDrag(escapePressed bool, keyState uint32) uintptr {
	d.ctx.touch()
	if escapePressed {
		d.esc = true
		return hrDragDropSCancel
	}
	if keyState&mkLButton == 0 {
		d.keyUp = true
		return hrDragDropSDrop
	}
	return hrOK
}

func resolveDropSource(this uintptr) *dropSourceState {
	st, _ := resolveCom(this).(*dropSourceState)
	return st
}

func dropSourceQueryInterface(this, riid, ppv uintptr) uintptr {
	d := resolveDropSource(this)
	if d == nil {
		return hrNoInterface
	}
	return d.queryInterface((*windows.GUID)(unsafe.Pointer(riid)), (*uintptr)(unsafe.Pointer(ppv)))
}

func dropSourceAddRef(this uintptr) uintptr {
	if d := resolveDropSource(this); d != nil {
		return d.addRef()
	}
	return 0
}

func dropSourceRelease(this uintptr) uintptr {
	if d := resolveDropSource(this); d != nil {
		return d.release()
	}
	return 0
}

func dropSourceQueryContinueDrag(this, escapePressed, keyState uintptr) uintptr {
	d := resolveDropSource(this)
	if d == nil {
		return hrDragDropSCancel
	}
	return d.queryContinueDrag(escapePressed != 0, uint32(keyState))
}

func dropSourceGiveFeedback(this, effect uintptr) uintptr {
	if d := resolveDropSource(this); d != nil {
		d.ctx.touch()
	}
	return hrDragDropSUseDefCursor
}
