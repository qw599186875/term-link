//go:build windows

package sftpdrag

import (
	"fmt"
	"log/slog"
	"runtime"
	"time"
	"unsafe"
)

// idleTimeout 拖拽结束后壳层长时间不再发起任何 COM 调用即认为已放弃读取。
const idleTimeout = 15 * time.Minute

// startNativeDrag 在独立 STA 线程启动 OLE 拖放。
// 必须保留该线程直到所有 COM 对象释放, 以支持 Explorer 在 DoDragDrop 返回后异步读取文件流。
func startNativeDrag(m *Manifest, fs RemoteFS, connID string) error {
	// 用户可能已松开鼠标(目录枚举耗时较长): 直接放弃发起拖拽。
	if !leftButtonDown() {
		slog.Info("sftpdrag: 鼠标左键已松开, 放弃拖拽", "root", m.RootRemotePath)
		return nil
	}

	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		done <- runDragOnSTA(m, fs, connID)
	}()
	return <-done
}

// runDragOnSTA 在锁定 OS 线程上初始化 OLE、执行 DoDragDrop 并在结束后维持消息泵。
func runDragOnSTA(m *Manifest, fs RemoteFS, connID string) error {
	hrInit, _, _ := procOleInitialize.Call(0)
	if !succeeded(hrInit) {
		return fmt.Errorf("OleInitialize 失败: 0x%08X", uint32(hrInit))
	}
	defer procOleUninitialize.Call()

	ctx := newDragContext()
	dataObj, err := newDataObjectState(ctx, fs, connID, m)
	if err != nil {
		return err
	}
	dropSrc, err := newDropSourceState(ctx)
	if err != nil {
		dataObj.release()
		return err
	}

	effect := dropeffectCopy
	slog.Info("sftpdrag: 启动系统拖放", "root", m.RootName, "items", len(m.Entries))

	hrDrag, _, _ := procDoDragDrop.Call(
		dataObj.base,
		dropSrc.ptr,
		uintptr(dropeffectCopy),
		uintptr(unsafe.Pointer(&effect)),
	)
	runtime.KeepAlive(&effect)
	dragResult := int32(uint32(hrDrag))
	slog.Info("sftpdrag: 系统拖放返回", "hr", fmt.Sprintf("0x%08X", uint32(hrDrag)), "effect", effect)

	// 释放本次调用持有的初始引用; 其余引用由 OLE/目标壳层持有。
	dataObj.release()
	dropSrc.release()

	if dragResult < 0 {
		return fmt.Errorf("系统拖放失败: 0x%08X", uint32(hrDrag))
	}
	if effect == dropeffectNone {
		// 取消或拖到不接受的位置。
		slog.Info("sftpdrag: 拖拽已取消或目标未接受", "root", m.RootName)
	}

	waitForShellReads(ctx, m)
	return nil
}

// waitForShellReads 在 DoDragDrop 返回后泵 STA 消息, 直到所有 IStream/IDataObject 被壳层释放。
// 若壳层同步完成则立即返回; 异步复制时通过消息泵响应跨公寓 COM 调用。
func waitForShellReads(ctx *dragContext, m *Manifest) {
	if ctx.liveCount() == 0 {
		return
	}
	start := time.Now()
	const qsAllInputMask = uintptr(qsAllInput)
	for ctx.liveCount() > 0 {
		if ctx.idleSince() > idleTimeout {
			slog.Warn("sftpdrag: 等待壳层读取超时, 释放拖拽上下文",
				"root", m.RootName, "live", ctx.liveCount(), "waited", time.Since(start))
			return
		}
		// 阻塞等待输入消息(最多 50ms), 有消息立即醒来处理跨公寓 COM 调用。
		_, _, _ = procMsgWaitForMultipleObjects.Call(0, 0, 0, 50, qsAllInputMask)
		pumpMessages()
	}
	slog.Info("sftpdrag: 壳层读取完成", "root", m.RootName, "elapsed", time.Since(start))
}

// pumpMessages 取出并派发当前线程消息队列中的全部消息(COM 代理调用通过隐藏窗口消息到达)。
func pumpMessages() {
	var buf [8]uintptr // 64 字节, 足够容纳 x64 MSG(48 字节)且 8 字节对齐
	msgPtr := uintptr(unsafe.Pointer(&buf[0]))
	for {
		r, _, _ := procPeekMessageW.Call(msgPtr, 0, 0, 0, uintptr(pmRemove))
		if r == 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(msgPtr)
		_, _, _ = procDispatchMessageW.Call(msgPtr)
	}
	runtime.KeepAlive(&buf)
}

// leftButtonDown 检查物理鼠标左键是否仍按下(GetAsyncKeyState 最高位)。
func leftButtonDown() bool {
	r, _, _ := procGetAsyncKeyState.Call(vkLButton)
	return uint16(r)&0x8000 != 0
}
