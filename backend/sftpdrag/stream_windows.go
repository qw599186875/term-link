//go:build windows

package sftpdrag

import (
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// streamState 实现 IStream: 目标壳层读取时按需打开远端文件并流式返回,
// 不预下载、不落临时文件, 支持任意 Seek(目标可能反复探测/重读)。
type streamState struct {
	ptr    uintptr
	ctx    *dragContext
	fs     RemoteFS
	connID string
	entry  ManifestEntry
	refs   atomic.Int32

	mu     sync.Mutex
	file   io.ReadSeekCloser
	pos    int64
	size   int64
	closed bool
}

func newStreamState(ctx *dragContext, fs RemoteFS, connID string, entry ManifestEntry) (*streamState, error) {
	initVtables()
	ptr := allocInterfaceBlock(vtblIStream)
	if ptr == 0 {
		return nil, errMemAlloc
	}
	size := entry.Size
	if size < 0 {
		size = 0
	}
	st := &streamState{
		ptr:    ptr,
		ctx:    ctx,
		fs:     fs,
		connID: connID,
		entry:  entry,
		size:   size,
	}
	st.refs.Store(1)
	registerCom(ptr, st)
	ctx.objCreated()
	return st, nil
}

func (s *streamState) addRef() uintptr {
	n := s.refs.Add(1)
	s.ctx.touch()
	return uintptr(n)
}

func (s *streamState) release() uintptr {
	n := s.refs.Add(-1)
	s.ctx.touch()
	if n <= 0 {
		s.mu.Lock()
		s.closed = true
		if s.file != nil {
			_ = s.file.Close()
			s.file = nil
		}
		s.mu.Unlock()
		unregisterCom(s.ptr)
		globalFree(s.ptr)
		s.ctx.objFreed()
		return 0
	}
	return uintptr(n)
}

func (s *streamState) queryInterface(riid *windows.GUID, ppv *uintptr) uintptr {
	if ppv == nil {
		return hrInvalidArg
	}
	*ppv = 0
	s.ctx.touch()
	if isGUID(riid, iidUnknown) || isGUID(riid, iidIStream) {
		s.addRef()
		*ppv = s.ptr
		return hrOK
	}
	return hrNoInterface
}

// read 实现 IStream::Read(顺序读取到调用方提供的缓冲区)。
func (s *streamState) read(pv uintptr, cb uint32, pcbRead *uint32) uintptr {
	s.ctx.touch()
	if pcbRead != nil {
		*pcbRead = 0
	}
	if cb == 0 {
		return hrOK
	}
	if pv == 0 {
		return hrInvalidArg
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return hrFail
	}
	// 首次读取时创建拖出任务; n=0 用于在阻塞读取前检查用户是否已取消。
	if err := s.ctx.addBytes(0); err != nil {
		slog.Info("sftpdrag: 拖出任务已取消, 中止读取", "path", s.entry.RemotePath)
		return hrFail
	}
	if s.file == nil {
		f, err := s.fs.Open(s.connID, s.entry.RemotePath)
		if err != nil {
			slog.Error("sftpdrag: 打开远端文件失败", "conn", s.connID, "path", s.entry.RemotePath, "err", err)
			s.ctx.recordTaskError(err)
			return hrFail
		}
		s.file = f
		if s.pos != 0 {
			if _, err := f.Seek(s.pos, io.SeekStart); err != nil {
				slog.Error("sftpdrag: 远端文件定位失败", "path", s.entry.RemotePath, "pos", s.pos, "err", err)
				return hrFail
			}
		}
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(pv)), int(cb))
	n, err := s.file.Read(buf)
	if n > 0 {
		if aerr := s.ctx.addBytes(int64(n)); aerr != nil {
			slog.Info("sftpdrag: 拖出任务已取消, 中止读取", "path", s.entry.RemotePath)
			return hrFail
		}
		s.pos += int64(n)
		if pcbRead != nil {
			*pcbRead = uint32(n)
		}
		s.ctx.touch()
		if err != nil && err != io.EOF {
			slog.Warn("sftpdrag: 读取远端文件部分失败", "path", s.entry.RemotePath, "read", n, "err", err)
			s.ctx.recordTaskError(err)
		}
		return hrOK
	}
	if err == io.EOF || err == nil {
		return hrOK
	}
	slog.Error("sftpdrag: 读取远端文件失败", "conn", s.connID, "path", s.entry.RemotePath, "pos", s.pos, "err", err)
	s.ctx.recordTaskError(err)
	return hrFail
}

// seek 实现 IStream::Seek(whence: 0=SET, 1=CUR, 2=END)。
func (s *streamState) seek(move int64, origin uint32, newPos *uint64) uintptr {
	s.ctx.touch()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return hrFail
	}
	var target int64
	switch origin {
	case 0:
		target = move
	case 1:
		target = s.pos + move
	case 2:
		target = s.size + move
	default:
		return hrInvalidArg
	}
	if target < 0 {
		return hrInvalidArg
	}
	if s.file != nil {
		if _, err := s.file.Seek(target, io.SeekStart); err != nil {
			slog.Error("sftpdrag: 远端文件 Seek 失败", "path", s.entry.RemotePath, "target", target, "err", err)
			return hrFail
		}
	}
	s.pos = target
	if newPos != nil {
		*newPos = uint64(target)
	}
	return hrOK
}

// stat 实现 IStream::Stat, 供目标获取流大小/类型。
func (s *streamState) stat(pstat *statStg) uintptr {
	if pstat == nil {
		return hrInvalidArg
	}
	s.ctx.touch()
	s.mu.Lock()
	size := s.size
	mod := s.entry.ModTime
	s.mu.Unlock()
	*pstat = statStg{
		Type:    stgtyStream,
		CbSize:  uint64(max(size, 0)),
		GrfMode: 0,
	}
	if !mod.IsZero() {
		ft := unixNanoToFiletime(mod)
		pstat.Mtime = fileTime{LowDateTime: uint32(ft), HighDateTime: uint32(ft >> 32)}
	}
	return hrOK
}

// clone 实现 IStream::Clone: 新流从同一位置继续读取(各自延迟打开新句柄)。
func (s *streamState) clone(ppstm *uintptr) uintptr {
	if ppstm == nil {
		return hrInvalidArg
	}
	s.ctx.touch()
	s.mu.Lock()
	entry := s.entry
	pos := s.pos
	s.mu.Unlock()
	ns, err := newStreamState(s.ctx, s.fs, s.connID, entry)
	if err != nil {
		return hrOutOfMemory
	}
	ns.pos = pos
	*ppstm = ns.ptr
	return hrOK
}

// ---- IStream 回调入口 ----

func resolveStream(this uintptr) *streamState {
	st, _ := resolveCom(this).(*streamState)
	return st
}

func streamQueryInterface(this, riid, ppv uintptr) uintptr {
	s := resolveStream(this)
	if s == nil {
		return hrNoInterface
	}
	return s.queryInterface((*windows.GUID)(unsafe.Pointer(riid)), (*uintptr)(unsafe.Pointer(ppv)))
}

func streamAddRef(this uintptr) uintptr {
	if s := resolveStream(this); s != nil {
		return s.addRef()
	}
	return 0
}

func streamRelease(this uintptr) uintptr {
	if s := resolveStream(this); s != nil {
		return s.release()
	}
	return 0
}

func streamRead(this, pv, cb, pcbRead uintptr) uintptr {
	s := resolveStream(this)
	if s == nil {
		return hrFail
	}
	var fetched *uint32
	if pcbRead != 0 {
		fetched = (*uint32)(unsafe.Pointer(pcbRead))
	}
	return s.read(pv, uint32(cb), fetched)
}

func streamWrite(this, pv, cb, pcbWritten uintptr) uintptr { return hrNotImpl }

func streamSeek(this, move, origin, newPos uintptr) uintptr {
	s := resolveStream(this)
	if s == nil {
		return hrFail
	}
	var out *uint64
	if newPos != 0 {
		out = (*uint64)(unsafe.Pointer(newPos))
	}
	return s.seek(int64(move), uint32(origin), out)
}

func streamSetSize(this, newSize uintptr) uintptr { return hrNotImpl }

func streamCopyTo(this, pstm, cb, pcbRead, pcbWritten uintptr) uintptr { return hrNotImpl }

func streamCommit(this, flags uintptr) uintptr { return hrNotImpl }
func streamRevert(this uintptr) uintptr        { return hrNotImpl }

func streamLockRegion(this, offset, cb, lockType uintptr) uintptr   { return hrNotImpl }
func streamUnlockRegion(this, offset, cb, lockType uintptr) uintptr { return hrNotImpl }

func streamStat(this, pstatstg, grfStatFlag uintptr) uintptr {
	s := resolveStream(this)
	if s == nil || pstatstg == 0 {
		return hrInvalidArg
	}
	return s.stat((*statStg)(unsafe.Pointer(pstatstg)))
}

func streamClone(this, ppstm uintptr) uintptr {
	s := resolveStream(this)
	if s == nil || ppstm == 0 {
		return hrInvalidArg
	}
	return s.clone((*uintptr)(unsafe.Pointer(ppstm)))
}
