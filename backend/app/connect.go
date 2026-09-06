package app

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"termlink/backend/model"
	"termlink/backend/serialx"
	"termlink/backend/sshx"
)

var errNoService = errors.New("服务未就绪")

func fileModeFromUint(m uint32) os.FileMode { return os.FileMode(m) }

// ---- SSH ----

// SshConnect 异步发起 SSH 连接(状态经 ssh-status 事件)。
func (a *App) SshConnect(connectionID string, sessionID string, req sshx.ConnectRequest) error {
	if a.ssh == nil {
		return errNoService
	}
	a.ssh.Connect(connectionID, sessionID, req)
	return nil
}

// SshOpenShell 开启交互 shell(幂等)。
func (a *App) SshOpenShell(connectionID string, cols, rows int) error {
	return a.ssh.OpenShell(connectionID, cols, rows)
}

// SshWrite 写入终端输入。
func (a *App) SshWrite(connectionID string, data []byte) error {
	return a.ssh.Write(connectionID, data)
}

// SshResize 同步终端尺寸。
func (a *App) SshResize(connectionID string, cols, rows int) error {
	return a.ssh.Resize(connectionID, cols, rows)
}

// SshDisconnect 断开连接。
func (a *App) SshDisconnect(connectionID string) error {
	a.ssh.Disconnect(connectionID)
	return nil
}

// SshAuthRespond 键盘交互认证答复。
func (a *App) SshAuthRespond(requestID string, answers []string) error {
	return a.ssh.AuthRespond(requestID, &sshx.AuthAnswers{Answers: answers})
}

// GetActiveConnections 活跃 SSH 连接 id。
func (a *App) GetActiveConnections() []string {
	return a.ssh.Active()
}

// ---- SFTP ----

func (a *App) SftpListDir(connectionID, remotePath string) ([]model.FileEntry, error) {
	return a.ssh.SftpListDir(connectionID, remotePath)
}

// SftpSessionConnect 建立"独立 SFTP"会话(无终端), 返回连接 id 供 SftpListDir 等使用。
func (a *App) SftpSessionConnect(sessionID string, req sshx.ConnectRequest) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	connID := fmt.Sprintf("sftp-%d", time.Now().UnixNano())
	if err := a.ssh.ConnectSftpOnly(connID, sessionID, req); err != nil {
		return "", err
	}
	return connID, nil
}

func (a *App) SftpReadAt(connectionID, remotePath string, offset, length int64) ([]byte, error) {
	return a.ssh.SftpReadAt(connectionID, remotePath, offset, length)
}

func (a *App) SftpWriteAt(connectionID, remotePath string, offset int64, data []byte) error {
	return a.ssh.SftpWriteAt(connectionID, remotePath, offset, data)
}

func (a *App) SftpMkdir(connectionID, remotePath string) error {
	return a.ssh.SftpMkdir(connectionID, remotePath)
}

func (a *App) SftpRename(connectionID, oldPath, newPath string) error {
	return a.ssh.SftpRename(connectionID, oldPath, newPath)
}

func (a *App) SftpDelete(connectionID, remotePath string) error {
	return a.ssh.SftpDelete(connectionID, remotePath)
}

func (a *App) SftpChmod(connectionID, remotePath string, mode string) error {
	m, err := strconv.ParseUint(mode, 8, 32)
	if err != nil {
		return err
	}
	return a.ssh.SftpChmod(connectionID, remotePath, fileModeFromUint(uint32(m)))
}

func (a *App) SftpStat(connectionID, remotePath string) (*model.FileEntry, error) {
	return a.ssh.SftpStat(connectionID, remotePath)
}

// ---- Telnet ----

func (a *App) TelnetConnect(sessionID string, host string, port int) error {
	return a.telnet.Connect(sessionID, host, port)
}

func (a *App) TelnetWrite(sessionID string, data []byte) error {
	return a.telnet.Write(sessionID, data)
}

func (a *App) TelnetClose(sessionID string) error {
	a.telnet.Close(sessionID)
	return nil
}

// ---- Serial ----

func (a *App) SerialListPorts() ([]serialx.ListItem, error) {
	return a.serial.ListPorts()
}

func (a *App) SerialConnect(sessionID string, opt serialx.PortOption) error {
	return a.serial.Connect(sessionID, opt)
}

func (a *App) SerialWrite(sessionID string, data []byte) error {
	return a.serial.Write(sessionID, data)
}

func (a *App) SerialClose(sessionID string) error {
	a.serial.Close(sessionID)
	return nil
}

// ---- Keys ----

func (a *App) KeyList() ([]model.KeyMeta, error) {
	if a.keys == nil {
		return nil, errNoService
	}
	return a.keys.List(), nil
}

func (a *App) KeyGenerate(req model.KeyGenerateRequest) (*model.KeyMeta, error) {
	return a.keys.Generate(req)
}

func (a *App) KeyImport(name string, content string) (*model.KeyMeta, error) {
	return a.keys.Import(name, content)
}

func (a *App) KeyDelete(id string) error {
	return a.keys.Delete(id)
}

func (a *App) KeyGetPublic(id string) (string, error) {
	return a.keys.GetPublic(id)
}

func (a *App) KeyGetPrivate(id string) (string, error) {
	return a.keys.GetPrivate(id)
}

func (a *App) KeyGetPath(id string) (string, error) {
	return a.keys.GetPath(id)
}

func (a *App) KeyDeploy(req model.KeyDeployRequest) error {
	return a.keys.Deploy(req)
}
