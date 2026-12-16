//go:build windows

package sftpdrag

import (
	"errors"
	"testing"
)

type fakeDragTask struct {
	calls   int
	bytes   int64
	done    int
	failed  int
	failErr error
	cancel  bool
}

func (f *fakeDragTask) AddBytes(n int64) error {
	f.calls++
	if f.cancel {
		return errors.New("已取消")
	}
	f.bytes += n
	return nil
}

func (f *fakeDragTask) Fail(err error) {
	f.failed++
	f.failErr = err
}

func (f *fakeDragTask) Done() { f.done++ }

// TestDragContextTaskLifecycle 任务惰性创建(首次读取)、字节上报、取消/失败与终态只落一次。
func TestDragContextTaskLifecycle(t *testing.T) {
	ctx := newDragContext()
	created := 0
	ft := &fakeDragTask{}
	ctx.setTask(func(info DragTaskInfo) DragTask {
		created++
		if info.Name != "proj" || info.TotalBytes != 12 {
			t.Fatalf("任务信息异常: %+v", info)
		}
		return ft
	}, DragTaskInfo{Name: "proj", TotalBytes: 12})

	ctx.touch()
	if ft.calls != 0 {
		t.Fatal("未读取前不应创建任务")
	}
	if err := ctx.addBytes(0); err != nil {
		t.Fatalf("addBytes(0): %v", err)
	}
	if created != 1 || ft.calls != 1 {
		t.Fatalf("首次读取应创建任务一次: created=%d calls=%d", created, ft.calls)
	}
	if err := ctx.addBytes(5); err != nil || ft.bytes != 5 {
		t.Fatalf("addBytes(5): err=%v bytes=%d", err, ft.bytes)
	}
	// 取消后 AddBytes 返回错误, 应记录为任务失败。
	ft.cancel = true
	if err := ctx.addBytes(1); err == nil {
		t.Fatal("取消后 addBytes 应返回错误")
	}
	ctx.finalizeTask()
	ctx.finalizeTask()
	if ft.failed != 1 || ft.done != 0 || ft.failErr == nil {
		t.Fatalf("终态异常: failed=%d done=%d err=%v", ft.failed, ft.done, ft.failErr)
	}
}

// TestDragContextTaskDoneWithoutError 无错误读取完成: 终态记为完成。
func TestDragContextTaskDoneWithoutError(t *testing.T) {
	ctx := newDragContext()
	ft := &fakeDragTask{}
	ctx.setTask(func(DragTaskInfo) DragTask { return ft }, DragTaskInfo{Name: "a"})
	if err := ctx.addBytes(3); err != nil {
		t.Fatalf("addBytes: %v", err)
	}
	ctx.finalizeTask()
	if ft.done != 1 || ft.failed != 0 {
		t.Fatalf("终态异常: done=%d failed=%d", ft.done, ft.failed)
	}
}
