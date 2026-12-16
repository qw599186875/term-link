package transfer

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"termlink/backend/model"
)

// fakeIO 供队列测试使用的最小 FileIO: 只模拟大小/成功/失败, 不触碰真实文件。
// step>0 时按块回调进度(模拟大文件), blockAt>0 时传输到该累计字节后等待 unblock。
type fakeIO struct {
	size int64
	err  error

	step    int64
	blockAt int64
	unblock chan struct{}

	mu      sync.Mutex
	offsets []int64
	cmds    []string
}

func (f *fakeIO) Stat(connID, remotePath string) (int64, error) { return f.size, nil }

func (f *fakeIO) Walk(connID, remoteRoot string) ([]model.RemoteFile, error) {
	return nil, nil
}

func (f *fakeIO) Mkdir(connID, remotePath string) error { return f.err }

// Exec 记录远端命令(压缩任务的打包/解包命令断言用)。
func (f *fakeIO) Exec(ctx context.Context, connID, command string) (string, error) {
	f.mu.Lock()
	f.cmds = append(f.cmds, command)
	f.mu.Unlock()
	return "", f.err
}

func (f *fakeIO) RemoveQuiet(connID, remotePath string) {}

// offsetsSeen 返回每次 Stream 调用收到的续传偏移(副本)。
func (f *fakeIO) offsetsSeen() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.offsets...)
}

func (f *fakeIO) Stream(
	ctx context.Context, connID, direction, localPath, remotePath string, offset int64,
	onProgress func(done int64) error,
) (int64, error) {
	f.mu.Lock()
	f.offsets = append(f.offsets, offset)
	f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	if f.step <= 0 {
		if err := onProgress(f.size); err != nil {
			return 0, err
		}
		return f.size, nil
	}
	done := offset
	blocked := false
	for done < f.size {
		select {
		case <-ctx.Done():
			return done - offset, ctx.Err()
		default:
		}
		done += f.step
		if done > f.size {
			done = f.size
		}
		if err := onProgress(done); err != nil {
			return done - offset, err
		}
		if f.blockAt > 0 && !blocked && done >= f.blockAt && f.unblock != nil {
			blocked = true
			<-f.unblock
		}
	}
	return done - offset, nil
}

// snapshotOf 读取指定任务快照。
func snapshotOf(q *Queue, id string) (Snapshot, bool) {
	for _, s := range q.List() {
		if s.ID == id {
			return s, true
		}
	}
	return Snapshot{}, false
}

// waitTransferred 等待任务累计字节达到 want, 超时返回 false。
func waitTransferred(q *Queue, id string, want int64, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if s, ok := snapshotOf(q, id); ok && s.Transferred >= want {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// waitStatus 等待任务进入指定状态, 超时返回 false。
func waitStatus(q *Queue, id, status string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if s, ok := snapshotOf(q, id); ok && s.Status == status {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// waitEntry 等待一条历史记录, 超时视为失败。
func waitEntry(t *testing.T, ch <-chan model.TransferHistoryEntry) model.TransferHistoryEntry {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("等待传输历史超时")
		return model.TransferHistoryEntry{}
	}
}

// TestHistoryOnCompleted 正常完成后应落一条 completed 历史。
func TestHistoryOnCompleted(t *testing.T) {
	q := NewQueue(&fakeIO{size: 2048}, nil)
	ch := make(chan model.TransferHistoryEntry, 4)
	q.SetHistorySink(func(e model.TransferHistoryEntry) { ch <- e })

	id, err := q.Start("c1", "s1", "10.0.0.1", DirDownload, "a.txt", "D:/tmp/a.txt", "/tmp/a.txt", 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	e := waitEntry(t, ch)
	if e.ID == "" || e.ID == id {
		t.Fatalf("历史 id 应为任务 id + 时间戳后缀, 得到 %q", e.ID)
	}
	if e.Status != model.TransferCompleted {
		t.Fatalf("状态应为 completed, 得到 %q", e.Status)
	}
	if e.Direction != DirDownload || e.FileName != "a.txt" || e.ServerIP != "10.0.0.1" {
		t.Fatalf("历史字段不完整: %+v", e)
	}
	if e.FileSize != 2048 {
		t.Fatalf("文件大小应为 2048, 得到 %d", e.FileSize)
	}
	if e.CreatedAt == "" {
		t.Fatal("CreatedAt 不应为空")
	}
}

// TestHistoryOnFailed 传输失败应落 failed 历史并带错误信息。
func TestHistoryOnFailed(t *testing.T) {
	q := NewQueue(&fakeIO{size: 10, err: errors.New("sftp: 权限不足")}, nil)
	ch := make(chan model.TransferHistoryEntry, 4)
	q.SetHistorySink(func(e model.TransferHistoryEntry) { ch <- e })

	if _, err := q.Start("c1", "s1", "10.0.0.2", DirDownload, "b.bin", "D:/tmp/b.bin", "/tmp/b.bin", 0); err != nil {
		t.Fatalf("Start: %v", err)
	}
	e := waitEntry(t, ch)
	if e.Status != model.TransferFailed {
		t.Fatalf("状态应为 failed, 得到 %q", e.Status)
	}
	if e.Error == "" {
		t.Fatal("失败历史应带错误信息")
	}
}

// TestFinishRecordsOnce 同一任务重复进入终态只记一次历史(取消与错误竞态)。
func TestFinishRecordsOnce(t *testing.T) {
	q := NewQueue(nil, nil)
	ch := make(chan model.TransferHistoryEntry, 4)
	q.SetHistorySink(func(e model.TransferHistoryEntry) { ch <- e })

	task := &Task{ID: "t9", Name: "c.txt", Direction: DirDownload, Status: StatusQueued, TotalBytes: 1}
	q.finish(task, StatusCancelled, "")
	q.finish(task, StatusFailed, "迟到的错误")

	if n := len(ch); n != 1 {
		t.Fatalf("应只记录 1 条历史, 实际 %d", n)
	}
	e := <-ch
	if e.Status != model.TransferCancelled {
		t.Fatalf("历史状态应保持首次终态 cancelled, 得到 %q", e.Status)
	}
}

// TestHistorySinkOptional 未注入回调时任务仍可正常跑完(不 panic)。
func TestHistorySinkOptional(t *testing.T) {
	q := NewQueue(&fakeIO{size: 1}, nil)
	if _, err := q.Start("c1", "s1", "10.0.0.3", DirDownload, "d.txt", "D:/tmp/d.txt", "/tmp/d.txt", 0); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list := q.List()
		if len(list) == 1 && list[0].Status == StatusCompleted {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("任务未在限期内完成: %+v", q.List())
}

// TestPauseResumeKeepsProgress 暂停后状态应稳定为 paused(不被 cancelled 覆盖),
// 续传应从暂停时的字节偏移继续而不是从头开始。
func TestPauseResumeKeepsProgress(t *testing.T) {
	io := &fakeIO{size: 300, step: 100, blockAt: 100, unblock: make(chan struct{})}
	q := NewQueue(io, nil)
	hist := make(chan model.TransferHistoryEntry, 4)
	q.SetHistorySink(func(e model.TransferHistoryEntry) { hist <- e })

	id, err := q.Start("c1", "s1", "10.0.0.5", DirDownload, "big.bin", "D:/tmp/big.bin", "/tmp/big.bin", 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !waitTransferred(q, id, 100, 2*time.Second) {
		t.Fatalf("未收到首块进度: %+v", q.List())
	}

	q.Pause(id)
	close(io.unblock)

	if !waitStatus(q, id, StatusPaused, 2*time.Second) {
		t.Fatalf("暂停后状态应为 paused: %+v", q.List())
	}
	if n := len(hist); n != 0 {
		t.Fatalf("暂停不应写历史, 实际 %d 条", n)
	}
	paused, _ := snapshotOf(q, id)
	if paused.Transferred != 100 {
		t.Fatalf("暂停时应保留 100 字节进度, 得到 %d", paused.Transferred)
	}

	if err := q.Resume(id); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	e := waitEntry(t, hist)
	if e.Status != model.TransferCompleted {
		t.Fatalf("续传后状态应为 completed, 得到 %q (错误: %s)", e.Status, e.Error)
	}
	offs := io.offsetsSeen()
	if len(offs) != 2 {
		t.Fatalf("应发生 2 次 Stream 调用, 实际 %d 次: %v", len(offs), offs)
	}
	if offs[1] != paused.Transferred {
		t.Fatalf("续传偏移应为 %d, 得到 %d", paused.Transferred, offs[1])
	}
}

// TestCancelPausedTask 已暂停任务取消后应落 cancelled 终态, 且不能再继续。
func TestCancelPausedTask(t *testing.T) {
	io := &fakeIO{size: 300, step: 100, blockAt: 100, unblock: make(chan struct{})}
	q := NewQueue(io, nil)
	hist := make(chan model.TransferHistoryEntry, 4)
	q.SetHistorySink(func(e model.TransferHistoryEntry) { hist <- e })

	id, err := q.Start("c1", "s1", "10.0.0.6", DirUpload, "big.bin", "D:/tmp/big.bin", "/tmp/big.bin", 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !waitTransferred(q, id, 100, 2*time.Second) {
		t.Fatalf("未收到首块进度: %+v", q.List())
	}
	q.Pause(id)
	close(io.unblock)
	if !waitStatus(q, id, StatusPaused, 2*time.Second) {
		t.Fatalf("暂停后状态应为 paused: %+v", q.List())
	}

	q.Cancel(id)
	e := waitEntry(t, hist)
	if e.Status != model.TransferCancelled {
		t.Fatalf("取消暂停任务应落 cancelled 历史, 得到 %q", e.Status)
	}
	if err := q.Resume(id); err == nil {
		t.Fatal("已取消的任务不应允许继续")
	}
}

// TestDragTaskLifecycle 拖出下载任务: 登记/进度累加封顶/取消回调/终态只落一次。
func TestDragTaskLifecycle(t *testing.T) {
	q := NewQueue(nil, nil)
	id, err := q.StartDrag("c1", "s1", "大文件.bin", "/tmp/大文件.bin", 100)
	if err != nil {
		t.Fatalf("StartDrag: %v", err)
	}
	if err := q.AddDragBytes(id, 60); err != nil {
		t.Fatalf("AddDragBytes(60): %v", err)
	}
	if err := q.AddDragBytes(id, 80); err != nil {
		t.Fatalf("AddDragBytes(80): %v", err)
	}
	list := q.List()
	if len(list) != 1 || list[0].Kind != model.TransferKindDragDownload || list[0].Transferred != 100 {
		t.Fatalf("进度未按总字节封顶: %+v", list)
	}
	// 暂停对拖出任务无效, 状态保持 transferring。
	q.Pause(id)
	if list = q.List(); list[0].Status != StatusTransferring {
		t.Fatalf("拖出任务不应被暂停: %s", list[0].Status)
	}
	// 取消后后续读取应收到取消错误, 并落 cancelled 终态。
	q.Cancel(id)
	if err := q.AddDragBytes(id, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后 AddDragBytes err=%v, want context.Canceled", err)
	}
	if list = q.List(); list[0].Status != StatusCancelled {
		t.Fatalf("取消后状态=%s", list[0].Status)
	}
	// 取消后迟到的 FinishDrag 不应覆盖终态。
	q.FinishDrag(id, nil)
	if list = q.List(); list[0].Status != StatusCancelled {
		t.Fatalf("迟到 FinishDrag 覆盖了终态: %s", list[0].Status)
	}

	// 正常完成/失败路径。
	id2, _ := q.StartDrag("c1", "", "a.txt", "/a.txt", 10)
	if err := q.AddDragBytes(id2, 4); err != nil {
		t.Fatalf("AddDragBytes: %v", err)
	}
	q.FinishDrag(id2, nil)
	list = q.List()
	if list[1].Status != StatusCompleted || list[1].Transferred != 4 {
		t.Fatalf("完成状态异常: %+v", list[1])
	}
	id3, _ := q.StartDrag("c1", "", "b.txt", "/b.txt", 10)
	q.FinishDrag(id3, errors.New("断线"))
	list = q.List()
	if list[2].Status != StatusFailed || list[2].Error != "断线" {
		t.Fatalf("失败状态异常: %+v", list[2])
	}
}
