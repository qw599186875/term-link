package transfer

import (
	"context"
	"errors"
	"testing"
	"time"

	"termlink/backend/model"
)

// fakeIO 供队列测试使用的最小 FileIO: 只模拟大小/成功/失败, 不触碰真实文件。
type fakeIO struct {
	size int64
	err  error
}

func (f *fakeIO) Stat(connID, remotePath string) (int64, error) { return f.size, nil }

func (f *fakeIO) Walk(connID, remoteRoot string) ([]model.RemoteFile, error) {
	return nil, nil
}

func (f *fakeIO) Mkdir(connID, remotePath string) error { return f.err }

func (f *fakeIO) Stream(
	ctx context.Context, connID, direction, localPath, remotePath string, offset int64,
	onProgress func(done int64) error,
) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	if err := onProgress(f.size); err != nil {
		return 0, err
	}
	return f.size, nil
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
