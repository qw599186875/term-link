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

// startNativeDrag 启动 OLE 拖放。
//
// Windows 的 DoDragDrop 必须在拥有窗口与消息循环的 UI 线程(STA)上调用:
// 它内部会创建隐藏窗口并捕获鼠标, 之后依赖该线程的消息队列接收 WM_MOUSEMOVE/
// WM_LBUTTONUP 与拖放目标回调。此前在独立锁定的 OS 线程上调用时, 后台线程不是
// 前台窗口线程, 捕获不到鼠标, DoDragDrop 永远不返回(日志只有“启动系统拖放”,
// 没有“系统拖放返回”), 表现为没有拖拽光标/拖拽效果。
//
// 因此由调用方通过 RunOnUI 把执行派发到 Wails 主线程(拥有窗口与消息循环)。
// 未提供 RunOnUI 时(非 Wails 环境/测试)退化为独立锁定 OS 线程。
func startNativeDrag(m *Manifest, fs RemoteFS, connID string, runOnUI func(func())) error {
	if runOnUI != nil {
		var res error
		runOnUI(func() {
			res = runDragOnUIThread(m, fs, connID)
		})
		return res
	}

	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		done <- runDragOnDedicatedSTA(m, fs, connID)
	}()
	return <-done
}

// runDragOnUIThread 在 UI 主线程上初始化 OLE 并执行拖放。
// DoDragDrop 返回后不调用 OleUninitialize: 目标壳层(资源管理器/桌面)可能仍在
// 异步读取 IStream, 需要保持该 STA 及主线程消息循环存活以响应跨公寓 COM 调用。
func runDragOnUIThread(m *Manifest, fs RemoteFS, connID string) error {
	hrInit, _, _ := procOleInitialize.Call(0)
	if !succeeded(hrInit) {
		return fmt.Errorf("OleInitialize 失败: 0x%08X", uint32(hrInit))
	}
	_, err := doDragDrop(m, fs, connID)
	return err
}

// runDragOnDedicatedSTA 回退路径: 在独立锁定的 OS 线程上执行拖放并维持消息泵。
func runDragOnDedicatedSTA(m *Manifest, fs RemoteFS, connID string) error {
	hrInit, _, _ := procOleInitialize.Call(0)
	if !succeeded(hrInit) {
		return fmt.Errorf("OleInitialize 失败: 0x%08X", uint32(hrInit))
	}
	defer procOleUninitialize.Call()

	ctx, err := doDragDrop(m, fs, connID)
	if err != nil || ctx == nil {
		return err
	}
	waitForShellReads(ctx, m)
	return nil
}

// doDragDrop 创建数据对象与拖放源并同步执行 DoDragDrop。
// 返回拖拽上下文供回退线程路径继续等待壳层读取; UI 主线程路径由主循环继续泵消息。
func doDragDrop(m *Manifest, fs RemoteFS, connID string) (*dragContext, error) {
	// 用户可能在清单枚举/线程派发期间已松开鼠标: 直接放弃, 避免 OLE 等待不会再来的松手消息。
	if !leftButtonDown() {
		slog.Info("sftpdrag: 鼠标左键已松开, 放弃拖拽", "root", m.RootRemotePath)
		return nil, nil
	}

	ctx := newDragContext()
	dataObj, err := newDataObjectState(ctx, fs, connID, m)
	if err != nil {
		return nil, err
	}
	dropSrc, err := newDropSourceState(ctx)
	if err != nil {
		dataObj.release()
		return nil, err
	}

	effect := dropeffectCopy
	slog.Info("sftpdrag: 启动系统拖放", "root", m.RootName, "items", len(m.Entries))
	startedAt := time.Now()

	hrDrag, _, _ := procDoDragDrop.Call(
		dataObj.base,
		dropSrc.ptr,
		uintptr(dropeffectCopy),
		uintptr(unsafe.Pointer(&effect)),
	)
	runtime.KeepAlive(&effect)
	dragResult := int32(uint32(hrDrag))
	slog.Info("sftpdrag: 系统拖放返回",
		"hr", fmt.Sprintf("0x%08X", uint32(hrDrag)),
		"effect", effect,
		"elapsed", time.Since(startedAt),
		"live", ctx.liveCount())

	// 释放本次调用持有的初始引用; 其余引用由 OLE/目标壳层持有。
	dataObj.release()
	dropSrc.release()

	if dragResult < 0 {
		return ctx, fmt.Errorf("系统拖放失败: 0x%08X", uint32(hrDrag))
	}
	if effect == dropeffectNone {
		// 取消或拖到不接受的位置。
		slog.Info("sftpdrag: 拖拽已取消或目标未接受", "root", m.RootName)
	}
	return ctx, nil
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
