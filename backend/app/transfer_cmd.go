package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"termlink/backend/model"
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

func (s *sshIO) Stream(ctx context.Context, connID, direction, localPath, remotePath string, offset int64, onProgress func(done int64) error) (int64, error) {
	return s.m.SftpStreamCopy(ctx, connID, direction, localPath, remotePath, offset, onProgress)
}

func (s *sshIO) Walk(connID, remoteRoot string) ([]model.RemoteFile, error) {
	return s.m.SftpWalkFiles(connID, remoteRoot)
}

func (s *sshIO) Mkdir(connID, remotePath string) error {
	return s.m.SftpMkdirAll(connID, remotePath)
}

func (s *sshIO) Exec(ctx context.Context, connID, command string) (string, error) {
	return s.m.ExecContext(ctx, connID, command)
}

func (s *sshIO) RemoveQuiet(connID, remotePath string) {
	s.m.SftpRemoveQuiet(connID, remotePath)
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

// TransferDirRequest 整目录下载入参(LocalPath 为本地目标根目录)。
type TransferDirRequest struct {
	ConnID     string `json:"connId"`
	SessionID  string `json:"sessionId"`
	ServerIP   string `json:"serverIp"`
	Name       string `json:"name"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
}

// TransferStartDir 启动整目录下载(递归枚举 + 聚合进度)。
func (a *App) TransferStartDir(req TransferDirRequest) (string, error) {
	q, err := a.getQueue()
	if err != nil {
		return "", err
	}
	return q.StartDir(req.ConnID, req.SessionID, req.ServerIP, req.RemotePath, req.LocalPath, req.Name)
}

// TransferStartTarDownload 启动目录压缩下载(远端打包 tar.gz → 下载 → 本地解包)。
func (a *App) TransferStartTarDownload(req TransferDirRequest) (string, error) {
	q, err := a.getQueue()
	if err != nil {
		return "", err
	}
	return q.StartTarDownload(req.ConnID, req.SessionID, req.ServerIP, req.RemotePath, req.LocalPath, req.Name)
}

// TransferStartTarUpload 启动目录压缩上传(本地打包 tar.gz → 上传 → 远端解包)。
func (a *App) TransferStartTarUpload(req TransferDirRequest) (string, error) {
	q, err := a.getQueue()
	if err != nil {
		return "", err
	}
	return q.StartTarUpload(req.ConnID, req.SessionID, req.ServerIP, req.LocalPath, req.RemotePath, req.Name)
}

// TransferUploadPaths 按本地路径批量上传: 目录走整目录任务, 文件走单文件任务。
// localPaths 来自系统文件拖放(可含文件夹)或「上传文件夹」对话框; remoteDir 为远端目标目录。
// 返回已入队的任务 id 列表, 便于调用方统计与提示。
func (a *App) TransferUploadPaths(connID, sessionID string, localPaths []string, remoteDir string) ([]string, error) {
	q, err := a.getQueue()
	if err != nil {
		return nil, err
	}
	if connID == "" {
		return nil, errors.New("连接尚未建立")
	}
	ids := make([]string, 0, len(localPaths))
	for _, lp := range localPaths {
		if lp == "" {
			continue
		}
		fi, serr := os.Stat(lp)
		if serr != nil {
			return ids, fmt.Errorf("读取本地路径失败(%s): %w", lp, serr)
		}
		name := filepath.Base(lp)
		remote := path.Join(remoteDir, name)
		if fi.IsDir() {
			id, herr := q.StartUploadDir(connID, sessionID, "", lp, remote, name)
			if herr != nil {
				return ids, herr
			}
			ids = append(ids, id)
			continue
		}
		id, herr := q.Start(connID, sessionID, "", transfer.DirUpload, name, lp, remote, 0)
		if herr != nil {
			return ids, herr
		}
		ids = append(ids, id)
	}
	return ids, nil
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

// TransferResume 继续已暂停的任务(会话内断点续传, 从头开始的任务不受影响)。
func (a *App) TransferResume(id string) error {
	q, err := a.getQueue()
	if err != nil {
		return err
	}
	return q.Resume(id)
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

// PickLocalDir 选择本地目录(整目录下载目标), 取消返回空串。
func (a *App) PickLocalDir(title string) (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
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
