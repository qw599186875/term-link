// Package transfer 传输队列: 每服务器最大并发 2, 分块读写(64KB),
// 进度事件 transfer-progress, 支持取消与断点续传(基于偏移)。
package transfer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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
	// Stream 单文件流式传输(整文件只打开一次远端句柄)。direction: upload/download。
	// onProgress 每传输一个缓冲块回调累计字节(offset+已拷), 返回 error 时中止。
	Stream(ctx context.Context, connID, direction, localPath, remotePath string, offset int64, onProgress func(done int64) error) (int64, error)
	// Walk 递归枚举远端目录下的普通文件(不跟随目录软链接), 供整目录下载使用。
	Walk(connID, remoteRoot string) ([]model.RemoteFile, error)
	// Mkdir 递归创建远端目录(已存在不报错), 供整目录上传重建层级。
	Mkdir(connID, remotePath string) error
	// Exec 在远端执行一次命令(目录压缩/解包), ctx 取消时中断。
	Exec(ctx context.Context, connID, command string) (string, error)
	// RemoveQuiet 清理远端临时文件(不存在或失败都忽略)。
	RemoveQuiet(connID, remotePath string)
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

	// Kind 任务类型: file | dirDownload | dirUpload。
	Kind string
	// 目录下载聚合进度。
	ItemsTotal  int
	ItemsDone   int
	CurrentFile string

	cancel context.CancelFunc
	// ctx 仅拖出下载任务使用: 壳层按需读取时据此判断是否已被用户取消。
	ctx     context.Context
	mu      sync.Mutex
	Status  string
	Error   string
	Version uint64
	// paused 用户主动暂停标记: 上下文取消后据此把结果改写为 paused(不落历史、可续传)。
	paused bool
	// attempt 运行代次: 暂停后续传会启动新协程, 旧协程迟到的终态/暂停回调据此忽略。
	attempt uint64
	// finished 标记终态已处理(事件已发、历史已记), 保证每个任务只落一条历史。
	finished bool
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
	Kind        string `json:"kind,omitempty"`
	ItemsDone   int    `json:"itemsDone,omitempty"`
	ItemsTotal  int    `json:"itemsTotal,omitempty"`
	CurrentFile string `json:"currentFile,omitempty"`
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
	// historySink 终态回调(由 app 注入落盘, 为 nil 时不记录历史)。
	historySink func(model.TransferHistoryEntry)
}

func NewQueue(io FileIO, emitter events.Emitter) *Queue {
	return &Queue{io: io, emitter: emitter, slots: make(chan struct{}, MaxConcurrent)}
}

// SetHistorySink 注入传输历史落盘回调; 任务进入终态(完成/失败/取消)时调用一次。
func (q *Queue) SetHistorySink(fn func(model.TransferHistoryEntry)) {
	q.mu.Lock()
	q.historySink = fn
	q.mu.Unlock()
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

// StartDrag 登记一个“拖出下载”任务(壳层通过 IStream 按需读取, 由后台线程提供数据)。
// 该任务没有队列 goroutine: 进度由 AddDragBytes 累加, 终态由 FinishDrag/Cancel 驱动。
func (q *Queue) StartDrag(connID, sessionID, name, remotePath string, totalBytes int64) (string, error) {
	if totalBytes < 0 {
		totalBytes = 0
	}
	ctx, cancel := context.WithCancel(context.Background())
	q.mu.Lock()
	id := q.nextID()
	task := &Task{
		ID: id, ConnID: connID, SessionID: sessionID, Direction: DirDownload,
		Name: name, RemotePath: remotePath, TotalBytes: totalBytes,
		Kind: model.TransferKindDragDownload, Status: StatusTransferring,
		cancel: cancel, ctx: ctx,
	}
	q.tasks = append(q.tasks, task)
	q.mu.Unlock()

	q.emit(task, StatusTransferring)
	return id, nil
}

// AddDragBytes 累加拖出任务已流式交给壳层的字节数; 任务已取消时返回取消错误以中止读取。
func (q *Queue) AddDragBytes(id string, n int64) error {
	t := q.findTask(id)
	if t == nil {
		return nil
	}
	t.mu.Lock()
	if t.ctx != nil && t.ctx.Err() != nil {
		err := t.ctx.Err()
		t.mu.Unlock()
		return err
	}
	if t.finished {
		t.mu.Unlock()
		return nil
	}
	if n > 0 {
		t.Transferred += n
		if t.TotalBytes > 0 && t.Transferred > t.TotalBytes {
			t.Transferred = t.TotalBytes
		}
	}
	t.mu.Unlock()
	if n > 0 {
		q.report(t)
	}
	return nil
}

// FinishDrag 结束拖出任务: err 非空记为失败, 否则记为完成。重复调用会被终态标记忽略。
func (q *Queue) FinishDrag(id string, err error) {
	t := q.findTask(id)
	if t == nil {
		return
	}
	if err != nil {
		q.finish(t, StatusFailed, err.Error())
		return
	}
	q.finish(t, StatusCompleted, "")
}

func (q *Queue) findTask(id string) *Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, t := range q.tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// StartDir 添加并启动“整目录下载”任务(远端目录 → 本地目录, 保持相对结构)。
func (q *Queue) StartDir(connID, sessionID, serverIP, remotePath, localPath, name string) (string, error) {
	if q.io == nil {
		return "", errors.New("transfer: 传输引擎未就绪")
	}
	id := q.nextID()
	ctx, cancel := context.WithCancel(context.Background())
	task := &Task{
		ID: id, ConnID: connID, SessionID: sessionID, ServerIP: serverIP,
		Direction: DirDownload, Name: name, LocalPath: localPath, RemotePath: remotePath,
		Kind: model.TransferKindDirDownload, Status: StatusQueued, cancel: cancel,
	}
	q.mu.Lock()
	q.tasks = append(q.tasks, task)
	q.mu.Unlock()

	go q.run(ctx, task, 0)
	return id, nil
}

// StartUploadDir 添加并启动“整目录上传”任务(本地目录 → 远端目录, 保持相对结构)。
// 本地层级与文件大小在任务 goroutine 内枚举, 避免阻塞界面调用。
func (q *Queue) StartUploadDir(connID, sessionID, serverIP, localPath, remotePath, name string) (string, error) {
	if q.io == nil {
		return "", errors.New("transfer: 传输引擎未就绪")
	}
	id := q.nextID()
	ctx, cancel := context.WithCancel(context.Background())
	task := &Task{
		ID: id, ConnID: connID, SessionID: sessionID, ServerIP: serverIP,
		Direction: DirUpload, Name: name, LocalPath: localPath, RemotePath: remotePath,
		Kind: model.TransferKindDirUpload, Status: StatusQueued, cancel: cancel,
	}
	q.mu.Lock()
	q.tasks = append(q.tasks, task)
	q.mu.Unlock()

	go q.run(ctx, task, 0)
	return id, nil
}

// StartTarDownload 添加并启动“目录压缩下载”任务: 远端打包 tar.gz → 下载 → 本地解包。
func (q *Queue) StartTarDownload(connID, sessionID, serverIP, remotePath, localPath, name string) (string, error) {
	if q.io == nil {
		return "", errors.New("transfer: 传输引擎未就绪")
	}
	id := q.nextID()
	ctx, cancel := context.WithCancel(context.Background())
	task := &Task{
		ID: id, ConnID: connID, SessionID: sessionID, ServerIP: serverIP,
		Direction: DirDownload, Name: name, LocalPath: localPath, RemotePath: remotePath,
		Kind: model.TransferKindTarDownload, Status: StatusQueued, cancel: cancel,
	}
	q.mu.Lock()
	q.tasks = append(q.tasks, task)
	q.mu.Unlock()

	go q.run(ctx, task, 0)
	return id, nil
}

// StartTarUpload 添加并启动“目录压缩上传”任务: 本地打包 tar.gz → 上传 → 远端解包。
func (q *Queue) StartTarUpload(connID, sessionID, serverIP, localPath, remotePath, name string) (string, error) {
	if q.io == nil {
		return "", errors.New("transfer: 传输引擎未就绪")
	}
	id := q.nextID()
	ctx, cancel := context.WithCancel(context.Background())
	task := &Task{
		ID: id, ConnID: connID, SessionID: sessionID, ServerIP: serverIP,
		Direction: DirUpload, Name: name, LocalPath: localPath, RemotePath: remotePath,
		Kind: model.TransferKindTarUpload, Status: StatusQueued, cancel: cancel,
	}
	q.mu.Lock()
	q.tasks = append(q.tasks, task)
	q.mu.Unlock()

	go q.run(ctx, task, 0)
	return id, nil
}

func (q *Queue) run(ctx context.Context, t *Task, offset int64) {
	t.mu.Lock()
	t.attempt++
	attempt := t.attempt
	t.mu.Unlock()
	q.runAttempt(ctx, t, offset, attempt)
}

// runAttempt 执行一次传输: attempt 为该次运行的代次, 迟到回调据此丢弃。
func (q *Queue) runAttempt(ctx context.Context, t *Task, offset int64, attempt uint64) {
	q.updateStatus(t, StatusQueued)
	select {
	case q.slots <- struct{}{}:
	case <-ctx.Done():
		// 排队阶段被暂停: 保留进度等待续传; 被取消才算一次终态(需要记入历史)。
		if t.isPaused() {
			q.markPaused(t, attempt)
			return
		}
		q.finishAttempt(t, attempt, StatusCancelled, "")
		return
	}
	defer func() { <-q.slots }()

	var err error
	if t.Kind == model.TransferKindDirDownload {
		err = q.downloadDir(ctx, t, offset)
	} else if t.Kind == model.TransferKindDirUpload {
		err = q.uploadDir(ctx, t, offset)
	} else if t.Kind == model.TransferKindTarDownload {
		err = q.tarDownload(ctx, t)
	} else if t.Kind == model.TransferKindTarUpload {
		err = q.tarUpload(ctx, t)
	} else if t.Direction == DirUpload {
		err = q.upload(ctx, t, offset)
	} else {
		err = q.download(ctx, t, offset)
	}
	if err != nil {
		// 暂停造成的取消不是终态: 只稳定为 paused, 由 Resume 从当前进度继续。
		if t.isPaused() {
			q.markPaused(t, attempt)
			return
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			q.finishAttempt(t, attempt, StatusCancelled, "")
		} else {
			q.finishAttempt(t, attempt, StatusFailed, err.Error())
		}
		return
	}
	q.finishAttempt(t, attempt, StatusCompleted, "")
}

func (q *Queue) upload(ctx context.Context, t *Task, offset int64) error {
	// 本地文件总大小(进度用)
	if t.TotalBytes <= 0 {
		if fi, err := os.Stat(t.LocalPath); err == nil {
			t.mu.Lock()
			t.TotalBytes = fi.Size()
			t.mu.Unlock()
		}
	}
	onProgress := func(done int64) error {
		t.mu.Lock()
		t.Transferred = done
		t.mu.Unlock()
		q.report(t)
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	_, err := q.io.Stream(ctx, t.ConnID, DirUpload, t.LocalPath, t.RemotePath, offset, onProgress)
	return err
}

func (q *Queue) download(ctx context.Context, t *Task, offset int64) error {
	// 远端文件总大小(进度用)
	if t.TotalBytes <= 0 {
		if size, err := q.io.Stat(t.ConnID, t.RemotePath); err == nil {
			t.mu.Lock()
			t.TotalBytes = size
			t.mu.Unlock()
		}
	}
	onProgress := func(done int64) error {
		t.mu.Lock()
		t.Transferred = done
		t.mu.Unlock()
		q.report(t)
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	_, err := q.io.Stream(ctx, t.ConnID, DirDownload, t.LocalPath, t.RemotePath, offset, onProgress)
	return err
}

// downloadDir 整目录下载: 先递归枚举得到总文件数/总大小, 再逐文件复用到本地。
// 不跟随目录软链接; 同名本地文件直接覆盖; 取消时保留已完成的文件。
// start>0 表示续传: 累计字节已覆盖的条目跳过, 当前文件从文件内偏移继续。
func (q *Queue) downloadDir(ctx context.Context, t *Task, start int64) error {
	files, err := q.io.Walk(t.ConnID, t.RemotePath)
	if err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	t.mu.Lock()
	t.TotalBytes = total
	t.ItemsTotal = len(files)
	if start <= 0 {
		t.ItemsDone = 0
	}
	t.mu.Unlock()
	q.report(t)

	// 远端目录为空时也要保留本地目标目录
	if err := os.MkdirAll(t.LocalPath, 0o755); err != nil {
		return err
	}

	var doneBytes int64
	for _, f := range files {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		// 续传: 该文件在暂停前已传完(累计字节已覆盖), 跳过重复写盘。
		// 目录条目总是重新创建(幂等), 避免暂停恰好落在建目录前导致空目录遗漏。
		if start > 0 && !f.IsDir && doneBytes+f.Size <= start {
			doneBytes += f.Size
			t.mu.Lock()
			t.ItemsDone++
			t.mu.Unlock()
			q.report(t)
			continue
		}
		t.mu.Lock()
		t.CurrentFile = f.RelPath
		t.mu.Unlock()
		q.report(t)

		dst := filepath.Join(t.LocalPath, filepath.FromSlash(f.RelPath))
		// 目录条目(含空目录)只建目录, 不参与字节进度
		if f.IsDir {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			t.mu.Lock()
			t.ItemsDone++
			t.mu.Unlock()
			q.report(t)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		// 暂停发生在当前文件中间时, 从该文件内的偏移继续
		fileOffset := int64(0)
		if start > 0 && doneBytes < start {
			fileOffset = start - doneBytes
		}
		base := doneBytes
		onProgress := func(done int64) error {
			t.mu.Lock()
			t.Transferred = base + done
			t.mu.Unlock()
			q.report(t)
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
				return nil
			}
		}
		remote := path.Join(t.RemotePath, f.RelPath)
		if _, err := q.io.Stream(ctx, t.ConnID, DirDownload, dst, remote, fileOffset, onProgress); err != nil {
			return err
		}
		doneBytes += f.Size
		t.mu.Lock()
		t.Transferred = doneBytes
		t.ItemsDone++
		t.mu.Unlock()
		q.report(t)
	}
	t.mu.Lock()
	t.CurrentFile = ""
	t.mu.Unlock()
	return nil
}

// uploadDir 整目录上传: 先枚举本地层级得到总文件数/总大小, 再在远端重建目录并逐文件上传。
// 不跟随目录软链接(避免环与越界); 指向文件的链接按目标大小上传(落为普通文件)。
// start>0 表示续传: 已传完的条目跳过, 当前文件从文件内偏移继续。
func (q *Queue) uploadDir(ctx context.Context, t *Task, start int64) error {
	files, err := walkLocal(t.LocalPath)
	if err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	t.mu.Lock()
	t.TotalBytes = total
	t.ItemsTotal = len(files)
	if start <= 0 {
		t.ItemsDone = 0
	}
	t.mu.Unlock()
	q.report(t)

	if err := q.io.Mkdir(t.ConnID, t.RemotePath); err != nil {
		return err
	}

	var doneBytes int64
	for _, f := range files {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		// 续传: 该文件在暂停前已传完, 跳过重复上传。
		// 目录条目总是重新创建(幂等), 避免暂停恰好落在建目录前导致空目录遗漏。
		if start > 0 && !f.IsDir && doneBytes+f.Size <= start {
			doneBytes += f.Size
			t.mu.Lock()
			t.ItemsDone++
			t.mu.Unlock()
			q.report(t)
			continue
		}
		t.mu.Lock()
		t.CurrentFile = f.RelPath
		t.mu.Unlock()
		q.report(t)

		remote := path.Join(t.RemotePath, f.RelPath)
		if f.IsDir {
			if err := q.io.Mkdir(t.ConnID, remote); err != nil {
				return err
			}
			t.mu.Lock()
			t.ItemsDone++
			t.mu.Unlock()
			q.report(t)
			continue
		}
		src := filepath.Join(t.LocalPath, filepath.FromSlash(f.RelPath))
		// 暂停发生在当前文件中间时, 从该文件内的偏移继续
		fileOffset := int64(0)
		if start > 0 && doneBytes < start {
			fileOffset = start - doneBytes
		}
		base := doneBytes
		onProgress := func(done int64) error {
			t.mu.Lock()
			t.Transferred = base + done
			t.mu.Unlock()
			q.report(t)
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
				return nil
			}
		}
		if _, err := q.io.Stream(ctx, t.ConnID, DirUpload, src, remote, fileOffset, onProgress); err != nil {
			return err
		}
		doneBytes += f.Size
		t.mu.Lock()
		t.Transferred = doneBytes
		t.ItemsDone++
		t.mu.Unlock()
		q.report(t)
	}
	t.mu.Lock()
	t.CurrentFile = ""
	t.mu.Unlock()
	return nil
}

// tarDownload 目录压缩下载: 远端 tar 打包 → SFTP 下载 → 本地解包 → 清理临时文件。
// 压缩任务不走断点续传(每次运行重新打包), 暂停后继续相当于重来。
func (q *Queue) tarDownload(ctx context.Context, t *Task) error {
	remoteTar := t.remoteTempTar()
	defer q.io.RemoveQuiet(t.ConnID, remoteTar)
	localTar := localTempTar(t)
	defer func() { _ = os.Remove(localTar) }()

	q.setStage(t, "远端打包中")
	cmd := fmt.Sprintf("tar -czf %s -C %s .", shellQuote(remoteTar), shellQuote(t.RemotePath))
	if _, err := q.io.Exec(ctx, t.ConnID, cmd); err != nil {
		return fmt.Errorf("远端打包失败: %w", err)
	}
	size, err := q.io.Stat(t.ConnID, remoteTar)
	if err != nil {
		return fmt.Errorf("读取压缩包大小失败: %w", err)
	}
	t.mu.Lock()
	t.TotalBytes = size
	t.Transferred = 0
	t.mu.Unlock()

	q.setStage(t, "下载压缩包")
	if _, err := q.io.Stream(ctx, t.ConnID, DirDownload, localTar, remoteTar, 0, q.progressFn(ctx, t)); err != nil {
		return err
	}

	q.setStage(t, "本地解包中")
	if _, err := untarGzTo(localTar, t.LocalPath, nil); err != nil {
		return fmt.Errorf("本地解包失败: %w", err)
	}
	q.setStage(t, "")
	return nil
}

// tarUpload 目录压缩上传: 本地打包 tar.gz → SFTP 上传 → 远端解包 → 清理临时文件。
func (q *Queue) tarUpload(ctx context.Context, t *Task) error {
	localTar := localTempTar(t)
	defer func() { _ = os.Remove(localTar) }()
	remoteTar := t.remoteTempTar()
	defer q.io.RemoveQuiet(t.ConnID, remoteTar)

	q.setStage(t, "本地打包中")
	if _, err := tarGzDir(t.LocalPath, localTar, nil); err != nil {
		return fmt.Errorf("本地打包失败: %w", err)
	}
	fi, err := os.Stat(localTar)
	if err != nil {
		return fmt.Errorf("读取压缩包大小失败: %w", err)
	}
	t.mu.Lock()
	t.TotalBytes = fi.Size()
	t.Transferred = 0
	t.mu.Unlock()

	q.setStage(t, "上传压缩包")
	if _, err := q.io.Stream(ctx, t.ConnID, DirUpload, localTar, remoteTar, 0, q.progressFn(ctx, t)); err != nil {
		return err
	}

	q.setStage(t, "远端解包中")
	if err := q.io.Mkdir(t.ConnID, t.RemotePath); err != nil {
		return err
	}
	cmd := fmt.Sprintf("tar -xzf %s -C %s", shellQuote(remoteTar), shellQuote(t.RemotePath))
	if _, err := q.io.Exec(ctx, t.ConnID, cmd); err != nil {
		return fmt.Errorf("远端解包失败: %w", err)
	}
	q.setStage(t, "")
	return nil
}

// progressFn 生成压缩任务的 Stream 进度回调(写进度、发事件、响应取消)。
func (q *Queue) progressFn(ctx context.Context, t *Task) func(done int64) error {
	return func(done int64) error {
		t.mu.Lock()
		t.Transferred = done
		t.mu.Unlock()
		q.report(t)
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
}

// setStage 更新压缩任务的阶段提示(打包/下载/解包), 占用 CurrentFile 字段。
// 阶段切换必须立即推送, 不能走 report 的每 8 块节流。
func (q *Queue) setStage(t *Task, stage string) {
	t.mu.Lock()
	t.CurrentFile = stage
	t.mu.Unlock()
	q.emit(t, StatusTransferring)
}

// remoteTempTar 远端临时压缩包路径(任务 id + 纳秒保证唯一)。
func (t *Task) remoteTempTar() string {
	return fmt.Sprintf("/tmp/termlink-%s-%d.tar.gz", t.ID, time.Now().UnixNano())
}

// localTempTar 本地临时压缩包路径。
func localTempTar(t *Task) string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("termlink-%s-%d.tar.gz", t.ID, time.Now().UnixNano()))
}

// shellQuote 用单引号包裹 shell 参数, 内部单引号按 '\” 转义。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// walkLocal 递归枚举本地目录内容(相对路径用 /, 目录条目 Size 恒为 0)。// 目录软链接跳过; 文件软链接跟随目标大小(上传后落为普通文件)。
func walkLocal(root string) ([]model.RemoteFile, error) {
	out := make([]model.RemoteFile, 0, 64)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			ti, serr := os.Stat(p)
			if serr != nil || ti.IsDir() {
				return nil // 断链或目录链接: 跳过, 不跟随
			}
			out = append(out, model.RemoteFile{RelPath: rel, Size: ti.Size()})
			return nil
		}
		if d.IsDir() {
			out = append(out, model.RemoteFile{RelPath: rel, IsDir: true})
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, model.RemoteFile{RelPath: rel, Size: fi.Size()})
		return nil
	})
	return out, err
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

// finish 处理终态(完成/失败/取消): 只处理一次, 先发事件再落一条历史。
// 重复调用(如取消后 goroutine 又返回错误)会被 finished 标记拦掉, 避免历史重复。
func (q *Queue) finish(t *Task, status, errMsg string) {
	q.finishAttempt(t, 0, status, errMsg)
}

// finishAttempt 按运行代次处理终态: attempt>0 时旧协程的结果(代次不匹配)直接丢弃,
// 避免续传后的新协程与暂停前的旧协程互相覆盖状态与历史。
func (q *Queue) finishAttempt(t *Task, attempt uint64, status, errMsg string) {
	t.mu.Lock()
	if t.finished || (attempt > 0 && t.attempt != attempt) {
		t.mu.Unlock()
		return
	}
	t.finished = true
	t.Status = status
	t.paused = false
	if errMsg != "" {
		t.Error = errMsg
	}
	snap := t.snapshotLocked()
	t.mu.Unlock()

	q.emit(t, status)
	q.recordHistory(snap)
}

// recordHistory 把终态快照转成历史条目交给注入的落盘回调。
func (q *Queue) recordHistory(s Snapshot) {
	q.mu.Lock()
	sink := q.historySink
	q.mu.Unlock()
	if sink == nil {
		return
	}
	now := time.Now()
	sink(model.TransferHistoryEntry{
		// 任务 id 每次启动从 t1 重新计数, 用时间戳后缀保证历史条目全局唯一。
		ID:         fmt.Sprintf("%s-%d", s.ID, now.UnixNano()),
		SessionID:  s.SessionID,
		ServerIP:   s.ServerIP,
		FileName:   s.Name,
		RemotePath: s.RemotePath,
		LocalPath:  s.LocalPath,
		Direction:  s.Direction,
		FileSize:   uint64(max(s.TotalBytes, 0)),
		Status:     s.Status,
		Error:      s.Error,
		CreatedAt:  now.Format(time.RFC3339),
	})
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
		Kind: snap.Kind, ItemsDone: snap.ItemsDone, ItemsTotal: snap.ItemsTotal,
		CurrentFile: snap.CurrentFile,
		Status:      status, Error: snap.Error,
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
		TotalBytes: t.TotalBytes, Transferred: t.Transferred,
		Kind: t.Kind, ItemsDone: t.ItemsDone, ItemsTotal: t.ItemsTotal, CurrentFile: t.CurrentFile,
		Status: t.Status, Error: t.Error,
	}
}

// Cancel 取消任务。已暂停的任务没有运行中的 goroutine, 直接落 cancelled 终态。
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
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.Kind == model.TransferKindDragDownload {
		cancel := t.cancel
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		q.finish(t, StatusCancelled, "")
		return
	}
	paused := t.Status == StatusPaused
	cancel := t.cancel
	t.mu.Unlock()
	if paused {
		q.finish(t, StatusCancelled, "")
		return
	}
	if cancel != nil {
		cancel()
	}
}

// Pause 暂停任务: 标记暂停后取消上下文, 运行中的 goroutine 返回时改写为 paused
// 而不落终态, 进度保留给 Resume 续传。
func (q *Queue) Pause(id string) {
	q.mu.Lock()
	var t *Task
	for _, x := range q.tasks {
		if x.ID == id {
			t = x
			break
		}
	}
	q.mu.Unlock()
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.Kind == model.TransferKindDragDownload {
		t.mu.Unlock()
		return
	}
	active := t.Status == StatusQueued || t.Status == StatusTransferring
	if active {
		t.paused = true
		t.Status = StatusPaused
	}
	cancel := t.cancel
	t.mu.Unlock()
	if !active {
		return
	}
	if cancel != nil {
		cancel()
	}
	q.emit(t, StatusPaused)
}

// Resume 继续已暂停的任务(会话内断点续传): 单文件按字节偏移继续,
// 整目录任务跳过已传完的条目并从当前文件的中间位置继续。
func (q *Queue) Resume(id string) error {
	q.mu.Lock()
	var t *Task
	for _, x := range q.tasks {
		if x.ID == id {
			t = x
			break
		}
	}
	q.mu.Unlock()
	if t == nil {
		return errors.New("transfer: 任务不存在")
	}

	t.mu.Lock()
	if t.Kind == model.TransferKindDragDownload {
		t.mu.Unlock()
		return errors.New("transfer: 拖出任务不支持暂停续传")
	}
	if t.finished {
		t.mu.Unlock()
		return errors.New("transfer: 任务已结束, 无法继续")
	}
	if t.Status != StatusPaused {
		t.mu.Unlock()
		return errors.New("transfer: 任务未处于暂停状态")
	}
	start := t.Transferred
	if start < 0 {
		start = 0
	}
	t.paused = false
	// 目录任务的条目计数在恢复时重新累计, 最终仍与 ItemsTotal 对齐
	if t.Kind == model.TransferKindDirDownload || t.Kind == model.TransferKindDirUpload {
		t.ItemsDone = 0
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.Status = StatusQueued
	// 代次必须在解锁前推进: 旧协程可能立刻返回并尝试落终态, 不能让它抢先命中。
	t.attempt++
	attempt := t.attempt
	t.mu.Unlock()

	go q.runAttempt(ctx, t, start, attempt)
	return nil
}

// markPaused 把暂停转为稳定状态: 不写历史、不落终态, 保留进度等待续传。
// attempt 用于丢弃旧协程迟到的暂停回调(续传已启动新协程时)。
func (q *Queue) markPaused(t *Task, attempt uint64) {
	t.mu.Lock()
	if t.finished || t.attempt != attempt {
		t.mu.Unlock()
		return
	}
	t.Status = StatusPaused
	t.mu.Unlock()
	q.emit(t, StatusPaused)
}

// isPaused 读取用户暂停标记(与任务状态分开判断, 避免终态覆盖)。
func (t *Task) isPaused() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.paused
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
