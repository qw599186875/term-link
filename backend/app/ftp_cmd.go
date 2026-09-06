package app

import (
	"termlink/backend/ftpx"
	"termlink/backend/model"
)

// ---- FTP(窗格级连接; 引擎为标准库实现) ----

func (a *App) FtpConnect(id string, req ftpx.ConnectRequest) error {
	if a.ftp == nil {
		return errNoService
	}
	return a.ftp.Connect(id, req)
}

func (a *App) FtpDisconnect(id string) error {
	if a.ftp == nil {
		return errNoService
	}
	a.ftp.Disconnect(id)
	return nil
}

func (a *App) FtpActive() []string {
	if a.ftp == nil {
		return nil
	}
	return a.ftp.Active()
}

func (a *App) FtpPwd(id string) (string, error) {
	c, err := a.ftpClient(id)
	if err != nil {
		return "", err
	}
	return c.Pwd(), nil
}

func (a *App) FtpList(id, path string) ([]model.FileEntry, error) {
	c, err := a.ftpClient(id)
	if err != nil {
		return nil, err
	}
	return c.List(path)
}

func (a *App) FtpCwd(id, path string) error {
	c, err := a.ftpClient(id)
	if err != nil {
		return err
	}
	return c.Cwd(path)
}

func (a *App) FtpMkdir(id, path string) error {
	c, err := a.ftpClient(id)
	if err != nil {
		return err
	}
	return c.Mkdir(path)
}

func (a *App) FtpDelete(id, path string, isDir bool) error {
	c, err := a.ftpClient(id)
	if err != nil {
		return err
	}
	return c.Remove(path, isDir)
}

func (a *App) FtpRename(id, from, to string) error {
	c, err := a.ftpClient(id)
	if err != nil {
		return err
	}
	return c.Rename(from, to)
}

func (a *App) FtpDownload(id, remotePath, localPath string) error {
	c, err := a.ftpClient(id)
	if err != nil {
		return err
	}
	return c.Download(remotePath, localPath)
}

func (a *App) FtpUpload(id, localPath, remoteName string) error {
	c, err := a.ftpClient(id)
	if err != nil {
		return err
	}
	return c.Upload(localPath, remoteName)
}

func (a *App) ftpClient(id string) (*ftpx.Client, error) {
	if a.ftp == nil {
		return nil, errNoService
	}
	return a.ftp.Client(id)
}
