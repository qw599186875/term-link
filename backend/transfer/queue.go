// Package transfer 传输队列: 每服务器最大并发 2, 分块读写(64KB),
// 进度事件 transfer-progress, 支持取消与断点续传(基于偏移)。
package transfer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"termlink/backend/events"
	"termlink/backend/model"
)

const (
	MaxConcurrent = 2
	ChunkSize     = 64 * 1024
	// 方向/状态
	DirUpload   = "upload"
	DirDownload = "download"

	StatusQueued       = "queued"
	StatusTransferring = "transferring"
	StatusPaused       = "paused"
	StatusCompleted    = "completed"
	StatusFailed       = "failed"
	StatusCancelled    = "cancelled"
)

// FileIO 抽象远端 SFTP 基础 IO(由 app 用 sshx 实现注入)。
type FileIO interface {
	Stat(connID, remotePath string) (size int64, err error)
	ReadAt(connID, remotePath string, offset, length int64) ([]byte, error)
	WriteAt(connID, remotePath string, offset int64, data []byte) error
}

// Task 传输任务。
type Task struct {
	ID          string
	ConnID      string
	SessionID   string
	ServerIP    string
	Direction   string
	Name        string
	LocalPath   string
	RemotePath  string
	TotalBytes  int64
	Transferred int64

	cancel  context.CancelFunc
	mu      sync.Mutex
	Status  string
	Error   string
	Version uint64
}

// Snapshot 前端任务快照。
type Snapshot struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	SessionID   string `json:"sessionId"`
	ServerIP    string `json:"serverIp"`
	Direction   string `json:"direction"`
	LocalPath   string `json:"localPath"`
	RemotePath  string `json:"remotePath"`
	TotalBytes  int64  `json:"totalBytes"`
	Transferred int64  `json:"transferredBytes"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
}

// Queue 传输队列。
type Queue struct {
	mu      sync.Mutex
	tasks   []*Task
	io      FileIO
	emitter events.Emitter
	slots   chan struct{}
	seq     int
}

func NewQueue(io FileIO, emitter events.Emitter) *Queue {
	return &Queue{io: io, emitter: emitter, slots: make(chan struct{}, MaxConcurrent)}
}

func (q *Queue) nextID() string {
	q.seq++
	return "t" + itoa(q.seq)
}

// Start 添加并启动任务。offset>0 表示断点续传起点。
func (q *Queue) Start(connID, sessionID, serverIP, direction, name, localPath, remotePath string, offset int64) (string, error) {
	if q.io == nil {
		return "", errors.New("transfer: 传输引擎未就绪")
	}
	id := q.nextID()
	ctx, cancel := context.WithCancel(context.Background())
	task := &Task{
		ID: id, ConnID: connID, SessionID: sessionID, ServerIP: serverIP,
		Direction: direction, Name: name, LocalPath: localPath, RemotePath: remotePath,
		Transferred: offset, Status: StatusQueued, cancel: cancel,
	}
	if offset <= 0 {
		offset = 0
	}
	q.mu.Lock()
	q.tasks = append(q.tasks, task)
	q.mu.Unlock()

	go q.run(ctx, task, offset)
	return id, nil
}

func (q *Queue) run(ctx context.Context, t *Task, offset int64) {
	q.updateStatus(t, StatusQueued)
	select {
	case q.slots <- struct{}{}:
	case <-ctx.Done():
		q.updateStatus(t, StatusCancelled)
		return
	}
	defer func() { <-q.slots }()

	var err error
	if t.Direction == DirUpload {
		err = q.upload(ctx, t, offset)
	} else {
		err = q.download(ctx, t, offset)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			q.updateStatus(t, StatusCancelled)
		} else {
			q.fail(t, err.Error())
		}
		return
	}
	q.updateStatus(t, StatusCompleted)
}

func (q *Queue) upload(ctx context.Context, t *Task, offset int64) error {
	f, err := os.Open(t.LocalPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	if t.TotalBytes <= 0 {
		if fi, err := f.Stat(); err == nil {
			t.mu.Lock()
			t.TotalBytes = fi.Size()
			t.mu.Unlock()
		}
	}
	buf := make([]byte, ChunkSize)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			if werr := q.io.WriteAt(t.ConnID, t.RemotePath, offset, buf[:n]); werr != nil {
				return werr
			}
			offset += int64(n)
			t.mu.Lock()
			t.Transferred = offset
			t.mu.Unlock()
			q.report(t)
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

func (q *Queue) download(ctx context.Context, t *Task, offset int64) error {
	dir := filepath.Dir(t.LocalPath)
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(t.LocalPath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	if t.TotalBytes <= 0 {
		if size, err := q.io.Stat(t.ConnID, t.RemotePath); err == nil {
			t.mu.Lock()
			t.TotalBytes = size
			t.mu.Unlock()
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		data, rerr := q.io.ReadAt(t.ConnID, t.RemotePath, offset, ChunkSize)
		if len(data) > 0 {
			if _, werr := f.Write(data); werr != nil {
				return werr
			}
			offset += int64(len(data))
			t.mu.Lock()
			t.Transferred = offset
			t.mu.Unlock()
			q.report(t)
		}
		if rerr == io.EOF || (rerr == nil && len(data) == 0) {
			return nil
		}
		if rerr != nil {
			if len(data) == 0 {
				// io.ReadFull 在文件末端返回 ErrUnexpectedEOF, 视为完成
				return nil
			}
			return rerr
		}
	}
}

func (q *Queue) report(t *Task) {
	// 进度节流: 第一块立即推送, 之后每 8 块(64KB*8 = 512KB)推一次
	v := atomic.AddUint64(&t.Version, 1)
	if v > 1 && v%8 != 0 {
		return
	}
	q.emit(t, StatusTransferring)
}

func (q *Queue) updateStatus(t *Task, status string) {
	t.mu.Lock()
	t.Status = status
	t.mu.Unlock()
	q.emit(t, status)
}

func (q *Queue) fail(t *Task, msg string) {
	t.mu.Lock()
	t.Status = StatusFailed
	t.Error = msg
	t.mu.Unlock()
	q.emit(t, StatusFailed)
}

func (q *Queue) emit(t *Task, status string) {
	if q.emitter == nil {
		return
	}
	t.mu.Lock()
	snap := t.snapshotLocked()
	snap.Status = status
	t.mu.Unlock()
	p := model.TransferProgressPayload{
		ID: snap.ID, Name: snap.Name, SessionID: snap.SessionID, ServerIP: snap.ServerIP,
		Direction: snap.Direction, LocalPath: snap.LocalPath, RemotePath: snap.RemotePath,
		TotalBytes: uint64(snap.TotalBytes), SentBytes: uint64(snap.Transferred),
		Status: status, Error: snap.Error,
	}
	if snap.TotalBytes > 0 {
		p.Progress = float64(snap.Transferred) / float64(snap.TotalBytes)
	}
	q.emitter.Emit(events.TransferProgress, p)
}

func (t *Task) snapshotLocked() Snapshot {
	return Snapshot{
		ID: t.ID, Name: t.Name, SessionID: t.SessionID, ServerIP: t.ServerIP,
		Direction: t.Direction, LocalPath: t.LocalPath, RemotePath: t.RemotePath,
		TotalBytes: t.TotalBytes, Transferred: t.Transferred, Status: t.Status, Error: t.Error,
	}
}

// Cancel 取消任务。
func (q *Queue) Cancel(id string) {
	q.mu.Lock()
	var t *Task
	for _, x := range q.tasks {
		if x.ID == id {
			t = x
			break
		}
	}
	q.mu.Unlock()
	if t != nil && t.cancel != nil {
		t.cancel()
	}
}

// Pause 暂停(通过取消上下文; 进度保留, 重新 Start 传入 offset 续传)。
func (q *Queue) Pause(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, t := range q.tasks {
		if t.ID == id && (t.Status == StatusQueued || t.Status == StatusTransferring) {
			if t.cancel != nil {
				t.cancel()
			}
			t.mu.Lock()
			t.Status = StatusPaused
			t.mu.Unlock()
			q.emit(t, StatusPaused)
		}
	}
}

// Remove 移除已完成/失败/取消的任务。
func (q *Queue) Remove(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	keep := q.tasks[:0]
	for _, t := range q.tasks {
		if t.ID != id {
			keep = append(keep, t)
		}
	}
	q.tasks = keep
}

// List 全部任务快照(活跃中优先)。
func (q *Queue) List() []Snapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Snapshot, 0, len(q.tasks))
	for _, t := range q.tasks {
		t.mu.Lock()
		out = append(out, t.snapshotLocked())
		t.mu.Unlock()
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var d [12]byte
	i := len(d)
	for n > 0 {
		i--
		d[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		d[i] = '-'
	}
	return string(d[i:])
}
