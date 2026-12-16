package app

import (
	"errors"
	"io"
	"log/slog"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"termlink/backend/model"
	"termlink/backend/sftpdrag"
	"termlink/backend/sshx"
	"termlink/backend/transfer"
)

// sftpDragFS 把 sshx.ConnManager 适配为 sftpdrag.RemoteFS。
type sftpDragFS struct {
	m *sshx.ConnManager
}

func (f sftpDragFS) Stat(connID, remotePath string) (*model.FileEntry, error) {
	return f.m.SftpStat(connID, remotePath)
}

func (f sftpDragFS) ListDir(connID, remotePath string) ([]model.FileEntry, error) {
	return f.m.SftpListDir(connID, remotePath)
}

func (f sftpDragFS) Open(connID, remotePath string) (io.ReadSeekCloser, error) {
	return f.m.SftpOpenRead(connID, remotePath)
}

// SftpBeginDragOut 以 Windows 原生 OLE 拖放把 SFTP 远端文件/文件夹拖出到资源管理器或桌面。
// 目标壳层读取 IStream 时按需从 SFTP 流式下载, 不预下载也不落临时文件;
// 数据读取与对象留在后台 STA 线程执行(不阻塞界面), 本方法在拖放交互结束(松手)后返回,
// 传输进度/取消由传输队列跟踪, 启动失败原因经 Promise 返回前端提示。
func (a *App) SftpBeginDragOut(connID, remotePath, name string) error {
	if a.ssh == nil {
		return errNoService
	}
	if strings.TrimSpace(connID) == "" {
		return errors.New("连接尚未建立")
	}
	if strings.TrimSpace(remotePath) == "" {
		return errors.New("远端路径不能为空")
	}
	return sftpdrag.DragOut(sftpdrag.Request{
		FS:         sftpDragFS{m: a.ssh},
		ConnID:     connID,
		RemotePath: remotePath,
		Name:       name,
		RunOnUI:    func(fn func()) { application.InvokeSync(fn) },
		NewTask:    a.newDragTask,
	})
}

// queueDragTask 把 sftpdrag 的进度/终态回调适配到传输队列。
type queueDragTask struct {
	q  *transfer.Queue
	id string
}

func (t *queueDragTask) AddBytes(n int64) error { return t.q.AddDragBytes(t.id, n) }
func (t *queueDragTask) Fail(err error)         { t.q.FinishDrag(t.id, err) }
func (t *queueDragTask) Done()                  { t.q.FinishDrag(t.id, nil) }

// failedDragTask 队列不可用时返回固定错误, 让壳层读取立即失败。
type failedDragTask struct{ err error }

func (t *failedDragTask) AddBytes(int64) error { return t.err }
func (t *failedDragTask) Fail(error)           {}
func (t *failedDragTask) Done()                {}

// newDragTask 在壳层开始读取文件流时登记一个拖出下载任务(复用传输队列进度与取消)。
func (a *App) newDragTask(info sftpdrag.DragTaskInfo) sftpdrag.DragTask {
	if a.transfer == nil {
		return nil
	}
	id, err := a.transfer.StartDrag("", "", info.Name, info.RemotePath, info.TotalBytes)
	if err != nil {
		slog.Warn("sftpdrag: 创建拖出下载任务失败", "name", info.Name, "path", info.RemotePath, "err", err)
		return &failedDragTask{err: err}
	}
	slog.Info("sftpdrag: 创建拖出下载任务", "id", id, "name", info.Name, "path", info.RemotePath,
		"bytes", info.TotalBytes, "files", info.FileCount, "dirs", info.DirCount)
	return &queueDragTask{q: a.transfer, id: id}
}
