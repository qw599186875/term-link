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

// pumpIntervalMs 后台 STA 消息泵单次等待上限(毫秒)。
const pumpIntervalMs = 20

// marshalResult 后台 STA 把数据对象编组为跨线程接口流后回传 UI 线程的结果。
type marshalResult struct {
	stream uintptr
	ctx    *dragContext
	err    error
}

// dragOutcome UI 线程执行 DoDragDrop 的结果(供后台 STA 退出等待)。
type dragOutcome struct {
	err error
}

// startNativeDrag 启动 OLE 拖放。
//
// 关键线程模型:
//   - 数据对象与 IStream 全部创建在专用后台 STA 线程(带消息泵)。OLE 壳层的
//     GetData/Read/Seek 调用经 COM 编组到该线程执行, 阻塞的 SFTP 读取不再占用 UI 线程。
//   - UI 主线程只通过 CoGetInterfaceAndReleaseStream 取回数据对象代理并执行 DoDragDrop,
//     DoDragDrop 返回后 UI 即可继续响应界面。
//   - 后台线程持续泵消息服务壳层的异步/同步读取, 直到对象全部释放或空闲超时。
//
// 未提供 RunOnUI 时(非 Wails 环境/测试)退化为在独立 STA 线程上直接拖放(无代理)。
func startNativeDrag(m *Manifest, req Request) error {
	if req.RunOnUI == nil {
		return runStandaloneSTA(m, req)
	}
	return runMarshaledDrag(m, req)
}

// runStandaloneSTA 独立 STA 回退路径: 数据对象与 DoDragDrop 在同一后台线程执行。
func runStandaloneSTA(m *Manifest, req Request) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hrInit, _, _ := procOleInitialize.Call(0)
		if !succeeded(hrInit) {
			done <- fmt.Errorf("OleInitialize 失败: 0x%08X", uint32(hrInit))
			return
		}
		defer procOleUninitialize.Call()

		ctx := newDragContext()
		ctx.setTask(req.NewTask, taskInfoOf(m))
		dataObj, err := newDataObjectState(ctx, req.FS, req.ConnID, m)
		if err != nil {
			done <- err
			return
		}
		hrDrag, _ := doDragDrop(dataObj.base, ctx, m)
		// 释放本次调用持有的初始引用; 其余引用由 OLE/目标壳层持有。
		dataObj.release()
		waitForShellReads(ctx, m)
		ctx.finalizeTask()
		if int32(uint32(hrDrag)) < 0 {
			done <- fmt.Errorf("系统拖放失败: 0x%08X", uint32(hrDrag))
			return
		}
		done <- nil
	}()
	return <-done
}

// runMarshaledDrag 后台 STA 持有数据对象, UI 线程用代理执行 DoDragDrop。
func runMarshaledDrag(m *Manifest, req Request) error {
	marshalCh := make(chan marshalResult, 1)
	doneCh := make(chan dragOutcome, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hrInit, _, _ := procOleInitialize.Call(0)
		if !succeeded(hrInit) {
			marshalCh <- marshalResult{err: fmt.Errorf("OleInitialize 失败: 0x%08X", uint32(hrInit))}
			return
		}
		defer procOleUninitialize.Call()

		ctx := newDragContext()
		ctx.setTask(req.NewTask, taskInfoOf(m))
		dataObj, err := newDataObjectState(ctx, req.FS, req.ConnID, m)
		if err != nil {
			marshalCh <- marshalResult{err: err}
			return
		}

		var stream uintptr
		hrMarshal, _, _ := procCoMarshalInterThread.Call(
			uintptr(unsafe.Pointer(&iidIDataObject)),
			dataObj.base,
			uintptr(unsafe.Pointer(&stream)),
		)
		if !succeeded(hrMarshal) || stream == 0 {
			dataObj.release()
			marshalCh <- marshalResult{err: fmt.Errorf("编组拖放数据对象失败: 0x%08X", uint32(hrMarshal))}
			return
		}
		// 初始引用交给跨线程接口流持有; 后台线程只负责消息泵与对象存续。
		dataObj.release()
		marshalCh <- marshalResult{stream: stream, ctx: ctx}

		pumpUntilDragDone(ctx, doneCh, m)
		ctx.finalizeTask()
	}()

	res := <-marshalCh
	if res.err != nil {
		slog.Error("sftpdrag: 后台拖放初始化失败", "root", m.RootRemotePath, "err", res.err)
		return res.err
	}

	startedAt := time.Now()
	var uiErr error
	req.RunOnUI(func() {
		out := dragOnUIThread(res.stream, res.ctx, m)
		uiErr = out.err
		doneCh <- out
	})
	slog.Info("sftpdrag: UI 拖放循环返回", "root", m.RootName, "elapsed", time.Since(startedAt), "err", uiErr)
	return uiErr
}

// dragOnUIThread 在 UI 主线程取回数据对象代理并执行 DoDragDrop。
// 数据读取由代理编组回后台 STA, 因此这里只承担拖拽交互本身。
func dragOnUIThread(marshalStream uintptr, ctx *dragContext, m *Manifest) (out dragOutcome) {
	defer func() {
		if r := recover(); r != nil {
			out.err = fmt.Errorf("系统拖放异常: %v", r)
		}
	}()
	// UI 主线程需处于 OLE STA 才能取回跨线程代理并执行 DoDragDrop; 与之前一致不调用 OleUninitialize。
	if hrInit, _, _ := procOleInitialize.Call(0); !succeeded(hrInit) {
		return dragOutcome{err: fmt.Errorf("OleInitialize 失败: 0x%08X", uint32(hrInit))}
	}
	var proxy uintptr
	hr, _, _ := procCoGetInterfaceAndRelease.Call(
		marshalStream,
		uintptr(unsafe.Pointer(&iidIDataObject)),
		uintptr(unsafe.Pointer(&proxy)),
	)
	if !succeeded(hr) || proxy == 0 {
		return dragOutcome{err: fmt.Errorf("获取拖放数据对象失败: 0x%08X", uint32(hr))}
	}
	defer comRelease(proxy)

	// 用户可能在后台初始化/线程派发期间已松开鼠标: 直接放弃, 避免 OLE 等待不会再来的松手消息。
	if !leftButtonDown() {
		slog.Info("sftpdrag: 鼠标左键已松开, 放弃拖拽", "root", m.RootRemotePath)
		return dragOutcome{}
	}
	hrDrag, _ := doDragDrop(proxy, ctx, m)
	if int32(uint32(hrDrag)) < 0 {
		return dragOutcome{err: fmt.Errorf("系统拖放失败: 0x%08X", uint32(hrDrag))}
	}
	return dragOutcome{}
}

// doDragDrop 创建拖放源并同步执行 DoDragDrop(调用线程必须已有 OLE STA)。
// dataObj 为当前公寓可直接使用的 IDataObject(原始对象或跨线程代理)。
func doDragDrop(dataObj uintptr, ctx *dragContext, m *Manifest) (uintptr, uint32) {
	// 用户可能已松开鼠标: 直接放弃, 避免 OLE 等待不会再来的松手消息。
	if !leftButtonDown() {
		slog.Info("sftpdrag: 鼠标左键已松开, 放弃拖拽", "root", m.RootRemotePath)
		return hrDragDropSCancel, dropeffectNone
	}
	dropSrc, err := newDropSourceState(ctx)
	if err != nil {
		slog.Error("sftpdrag: 创建拖放源失败", "err", err)
		return hrFail, dropeffectNone
	}
	defer dropSrc.release()

	effect := dropeffectCopy
	slog.Info("sftpdrag: 启动系统拖放", "root", m.RootName, "items", len(m.Entries))
	startedAt := time.Now()

	hrDrag, _, _ := procDoDragDrop.Call(
		dataObj,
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

	if dragResult < 0 {
		return hrDrag, effect
	}
	if effect == dropeffectNone {
		// 取消或拖到不接受的位置。
		slog.Info("sftpdrag: 拖拽已取消或目标未接受", "root", m.RootName)
	}
	return hrDrag, effect
}

// pumpUntilDragDone 后台 STA 消息泵: 持续派发跨公寓 COM 调用, 直到 UI 侧拖放结束且
// 壳层释放全部数据对象/流, 或空闲超时放弃等待。
func pumpUntilDragDone(ctx *dragContext, doneCh <-chan dragOutcome, m *Manifest) {
	start := time.Now()
	done := false
	for {
		pumpMessages()
		if !done {
			select {
			case out := <-doneCh:
				done = true
				slog.Info("sftpdrag: 后台开始等待壳层读取", "root", m.RootName, "live", ctx.liveCount(), "uiErr", out.err)
			default:
			}
		}
		if done {
			if ctx.liveCount() == 0 {
				slog.Info("sftpdrag: 壳层读取完成", "root", m.RootName, "elapsed", time.Since(start))
				return
			}
			if ctx.idleSince() > idleTimeout {
				slog.Warn("sftpdrag: 等待壳层读取超时, 释放拖拽上下文",
					"root", m.RootName, "live", ctx.liveCount(), "waited", time.Since(start))
				return
			}
		}
		waitForMessage(pumpIntervalMs)
	}
}

// waitForShellReads 独立 STA 回退路径: 在 DoDragDrop 返回后泵消息直到对象全部释放。
func waitForShellReads(ctx *dragContext, m *Manifest) {
	if ctx.liveCount() == 0 {
		return
	}
	start := time.Now()
	for ctx.liveCount() > 0 {
		if ctx.idleSince() > idleTimeout {
			slog.Warn("sftpdrag: 等待壳层读取超时, 释放拖拽上下文",
				"root", m.RootName, "live", ctx.liveCount(), "waited", time.Since(start))
			return
		}
		waitForMessage(50)
		pumpMessages()
	}
	slog.Info("sftpdrag: 壳层读取完成", "root", m.RootName, "elapsed", time.Since(start))
}

// waitForMessage 阻塞等待新输入消息或超时(毫秒)。
func waitForMessage(timeoutMs uintptr) {
	_, _, _ = procMsgWaitForMultipleObjects.Call(0, 0, 0, timeoutMs, uintptr(qsAllInput))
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

// ---- 拖出任务(进度/失败/完成) ----

func taskInfoOf(m *Manifest) DragTaskInfo {
	return DragTaskInfo{
		Name:       m.RootName,
		RemotePath: m.RootRemotePath,
		TotalBytes: m.TotalBytes,
		FileCount:  m.FileCount,
		DirCount:   m.DirCount,
	}
}

// setTask 记录任务工厂与清单信息; 任务在壳层首次读取文件流时惰性创建(取消拖拽不产生空任务)。
func (c *dragContext) setTask(factory func(DragTaskInfo) DragTask, info DragTaskInfo) {
	c.taskFactory = factory
	c.taskInfo = info
}

// ensureTask 首次调用时创建任务; 未配置工厂时返回 nil。
func (c *dragContext) ensureTask() DragTask {
	c.taskMu.Lock()
	defer c.taskMu.Unlock()
	if !c.taskCreated {
		c.taskCreated = true
		if c.taskFactory != nil {
			c.task = c.taskFactory(c.taskInfo)
		}
	}
	return c.task
}

func (c *dragContext) currentTask() DragTask {
	c.taskMu.Lock()
	t := c.task
	c.taskMu.Unlock()
	return t
}

// addBytes 上报已读字节; 返回错误表示任务已取消(调用方应中止流读取)。
func (c *dragContext) addBytes(n int64) error {
	task := c.ensureTask()
	if task == nil {
		return nil
	}
	if err := task.AddBytes(n); err != nil {
		c.recordTaskError(err)
		return err
	}
	return nil
}

// recordTaskError 记录首个导致拖出失败的错误原因。
func (c *dragContext) recordTaskError(err error) {
	if err == nil {
		return
	}
	c.taskMu.Lock()
	if c.taskErr == nil {
		c.taskErr = err
	}
	c.taskMu.Unlock()
}

// finalizeTask 上报任务终态(仅一次): 有错误记失败, 否则记完成。
func (c *dragContext) finalizeTask() {
	c.taskMu.Lock()
	if c.taskFinalized {
		c.taskMu.Unlock()
		return
	}
	c.taskFinalized = true
	task := c.task
	err := c.taskErr
	c.taskMu.Unlock()
	if task == nil {
		return
	}
	if err != nil {
		slog.Info("sftpdrag: 拖出任务失败", "err", err)
		task.Fail(err)
		return
	}
	task.Done()
}
