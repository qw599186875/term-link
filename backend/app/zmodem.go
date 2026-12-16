package app

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"termlink/backend/model"
)

const zmodemSFTPTimeout = 10 * time.Minute

// SshZmodemCheck 检测当前 SSH 会话远端是否安装 rz/sz(lrzsz)。
func (a *App) SshZmodemCheck(connectionID string) (*model.ZmodemCheck, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	if strings.TrimSpace(connectionID) == "" {
		return nil, errors.New("SSH 连接尚未建立")
	}
	info, err := a.ssh.ZmodemCheck(connectionID)
	if err != nil {
		return nil, err
	}
	return &model.ZmodemCheck{HasRz: info.HasRz, HasSz: info.HasSz}, nil
}

// SshRzUpload 弹出本地文件选择框并通过 rz(优先原生 ZMODEM, 否则回退 SFTP)上传到远端目录。
// remoteDir 为空时上传到登录用户家目录; 用户取消选择文件返回 nil, nil。
func (a *App) SshRzUpload(connectionID, remoteDir string) (*model.ZmodemTransferResult, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	if strings.TrimSpace(connectionID) == "" {
		return nil, errors.New("SSH 连接尚未建立")
	}
	localPath, err := openFileDialog("选择要上传的文件", nil)
	if err != nil {
		return nil, err
	}
	if localPath == "" {
		return nil, nil
	}
	dir := strings.TrimSpace(remoteDir)
	resolved, err := a.resolveRemoteDir(connectionID, dir)
	if err != nil {
		return nil, err
	}
	remotePath := path.Join(resolved, filepath.Base(localPath))

	var nativeErr error
	chk, cerr := a.ssh.ZmodemCheck(connectionID)
	if cerr == nil && chk.HasRz {
		n, nerr := a.ssh.ZmodemSend(connectionID, localPath, resolved)
		if nerr == nil {
			return &model.ZmodemTransferResult{
				Mode: "zmodem", LocalPath: localPath, RemotePath: remotePath, Bytes: n,
				Message: "已通过原生 ZMODEM(rz) 上传",
			}, nil
		}
		nativeErr = nerr
	}
	// 回退 SFTP 通道
	ctx, cancel := context.WithTimeout(context.Background(), zmodemSFTPTimeout)
	defer cancel()
	n, serr := a.ssh.SftpStreamCopy(ctx, connectionID, "upload", localPath, remotePath, 0, nil)
	if serr != nil {
		if nativeErr != nil {
			return nil, errors.New("ZMODEM 上传失败: " + nativeErr.Error() + "; SFTP 回退也失败: " + serr.Error())
		}
		return nil, serr
	}
	msg := "远端未安装 rz，已自动回退 SFTP 通道上传"
	if nativeErr != nil {
		msg = "原生 ZMODEM 上传失败(" + nativeErr.Error() + ")，已自动回退 SFTP 通道上传"
	}
	return &model.ZmodemTransferResult{
		Mode: "sftp", LocalPath: localPath, RemotePath: remotePath, Bytes: n, Message: msg,
	}, nil
}

// SshSzDownload 弹出保存对话框并通过 sz(优先原生 ZMODEM, 否则回退 SFTP)下载远端文件到本地。
// 用户取消保存返回 nil, nil。
func (a *App) SshSzDownload(connectionID, remoteFile string) (*model.ZmodemTransferResult, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	if strings.TrimSpace(connectionID) == "" {
		return nil, errors.New("SSH 连接尚未建立")
	}
	remoteFile = strings.TrimSpace(remoteFile)
	if remoteFile == "" {
		return nil, errors.New("请输入要下载的远端文件路径")
	}
	defaultName := path.Base(strings.TrimRight(remoteFile, "/"))
	if defaultName == "" || defaultName == "." || defaultName == "/" {
		defaultName = "download.bin"
	}
	localPath, err := saveFileDialog("保存下载文件", defaultName, nil)
	if err != nil {
		return nil, err
	}
	if localPath == "" {
		return nil, nil
	}

	var nativeErr error
	chk, cerr := a.ssh.ZmodemCheck(connectionID)
	if cerr == nil && chk.HasSz {
		n, nerr := a.ssh.ZmodemReceive(connectionID, remoteFile, localPath)
		if nerr == nil {
			return &model.ZmodemTransferResult{
				Mode: "zmodem", LocalPath: localPath, RemotePath: remoteFile, Bytes: n,
				Message: "已通过原生 ZMODEM(sz) 下载",
			}, nil
		}
		nativeErr = nerr
		// 清理可能的不完整本地文件
		_ = os.Remove(localPath)
	}
	ctx, cancel := context.WithTimeout(context.Background(), zmodemSFTPTimeout)
	defer cancel()
	fallbackRemote, rerr := a.resolveRemoteFile(connectionID, remoteFile)
	if rerr != nil {
		return nil, rerr
	}
	n, serr := a.ssh.SftpStreamCopy(ctx, connectionID, "download", localPath, fallbackRemote, 0, nil)
	if serr != nil {
		if nativeErr != nil {
			return nil, errors.New("ZMODEM 下载失败: " + nativeErr.Error() + "; SFTP 回退也失败: " + serr.Error())
		}
		return nil, serr
	}
	msg := "远端未安装 sz，已自动回退 SFTP 通道下载"
	if nativeErr != nil {
		msg = "原生 ZMODEM 下载失败(" + nativeErr.Error() + ")，已自动回退 SFTP 通道下载"
	}
	return &model.ZmodemTransferResult{
		Mode: "sftp", LocalPath: localPath, RemotePath: remoteFile, Bytes: n, Message: msg,
	}, nil
}

// resolveRemoteDir 将空/~ /相对路径解析为绝对路径, 用于 SFTP 与远端命令。
func (a *App) resolveRemoteDir(connectionID, dir string) (string, error) {
	if dir == "" || dir == "~" || strings.HasPrefix(dir, "~/") || !strings.HasPrefix(dir, "/") {
		home, err := a.ssh.SftpHomeDir(connectionID)
		if err != nil {
			return "", errors.New("获取远端家目录失败: " + err.Error())
		}
		switch {
		case dir == "" || dir == "~":
			return home, nil
		case strings.HasPrefix(dir, "~/"):
			return path.Join(home, strings.TrimPrefix(dir, "~/")), nil
		default:
			return path.Join(home, dir), nil
		}
	}
	return path.Clean(dir), nil
}

// resolveRemoteFile 将远端文件路径(支持 ~/ 与相对家目录)解析为绝对路径, 用于 SFTP 回退。
func (a *App) resolveRemoteFile(connectionID, file string) (string, error) {
	if strings.HasPrefix(file, "/") {
		return path.Clean(file), nil
	}
	home, err := a.ssh.SftpHomeDir(connectionID)
	if err != nil {
		return "", errors.New("获取远端家目录失败: " + err.Error())
	}
	switch {
	case file == "~":
		return home, nil
	case strings.HasPrefix(file, "~/"):
		return path.Join(home, strings.TrimPrefix(file, "~/")), nil
	default:
		return path.Join(home, file), nil
	}
}
