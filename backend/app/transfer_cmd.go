package app

import (
	"errors"
	"os/exec"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"termlink/backend/sshx"
	"termlink/backend/transfer"
)

// sshIO 将 sshx.ConnManager 适配为 transfer.FileIO。
type sshIO struct {
	m *sshx.ConnManager
}

func (s *sshIO) Stat(connID, remotePath string) (int64, error) {
	entry, err := s.m.SftpStat(connID, remotePath)
	if err != nil {
		return 0, err
	}
	return int64(entry.Size), nil
}

func (s *sshIO) ReadAt(connID, remotePath string, offset, length int64) ([]byte, error) {
	return s.m.SftpReadAt(connID, remotePath, offset, length)
}

func (s *sshIO) WriteAt(connID, remotePath string, offset int64, data []byte) error {
	return s.m.SftpWriteAt(connID, remotePath, offset, data)
}

// TransferRequest 启动任务入参。
type TransferRequest struct {
	ConnID     string `json:"connId"`
	SessionID  string `json:"sessionId"`
	ServerIP   string `json:"serverIp"`
	Direction  string `json:"direction"`
	Name       string `json:"name"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	Offset     int64  `json:"offset,omitempty"`
}

func (a *App) getQueue() (*transfer.Queue, error) {
	if a.transfer == nil {
		return nil, errors.New("传输队列未就绪")
	}
	return a.transfer, nil
}

// TransferStart 添加并启动传输任务。
func (a *App) TransferStart(req TransferRequest) (string, error) {
	q, err := a.getQueue()
	if err != nil {
		return "", err
	}
	return q.Start(req.ConnID, req.SessionID, req.ServerIP, req.Direction, req.Name,
		req.LocalPath, req.RemotePath, req.Offset)
}

// TransferList 任务快照。
func (a *App) TransferList() ([]transfer.Snapshot, error) {
	q, err := a.getQueue()
	if err != nil {
		return nil, err
	}
	return q.List(), nil
}

// TransferCancel 取消任务。
func (a *App) TransferCancel(id string) error {
	q, err := a.getQueue()
	if err != nil {
		return err
	}
	q.Cancel(id)
	return nil
}

// TransferPause 暂停任务(可续传)。
func (a *App) TransferPause(id string) error {
	q, err := a.getQueue()
	if err != nil {
		return err
	}
	q.Pause(id)
	return nil
}

// TransferRemove 移除已完成任务。
func (a *App) TransferRemove(id string) error {
	q, err := a.getQueue()
	if err != nil {
		return err
	}
	q.Remove(id)
	return nil
}

// PickLocalFile 选择一个本地文件(返回绝对路径, 取消返回空串)。
func (a *App) PickLocalFile(title string) (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
}

// PickSaveFile 选择保存位置(取消返回空串)。
func (a *App) PickSaveFile(title, defaultName string) (string, error) {
	return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: title, DefaultFilename: defaultName,
	})
}

// OpenLocalPath 用系统默认方式打开文件/目录。
func (a *App) OpenLocalPath(path string) error {
	return exec.Command("cmd", "/c", "start", "", path).Start()
}

// RevealInFolder 在资源管理器中定位文件。
func (a *App) RevealInFolder(path string) error {
	return exec.Command("explorer", "/select,", path).Start()
}
