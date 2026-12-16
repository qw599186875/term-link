package app

import (
	"errors"
	"io"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"termlink/backend/model"
	"termlink/backend/sftpdrag"
	"termlink/backend/sshx"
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
// 此方法阻塞到用户松开鼠标且壳层完成/放弃读取, 失败原因经 Promise 返回前端提示。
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
	})
}
