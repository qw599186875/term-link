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

// SshElevate 在交互 shell 就绪后执行提权(sudo/su)。
func (a *App) SshElevate(connectionID string) (model.ElevateResult, error) {
	if a.ssh == nil {
		return model.ElevateResult{}, errNoService
	}
	ok, msg, err := a.ssh.ElevateShell(connectionID)
	return model.ElevateResult{OK: ok, Message: msg}, err
}

// SshElevateSu 手动按需执行 su 提权(SSH 面板提权开关调用), 无需会话预配置自动提权。
func (a *App) SshElevateSu(connectionID string, user string, password string) (model.ElevateResult, error) {
	if a.ssh == nil {
		return model.ElevateResult{}, errNoService
	}
	ok, msg, err := a.ssh.ElevateSu(connectionID, user, password)
	return model.ElevateResult{OK: ok, Message: msg}, err
}

// SshTestConnection 同步测试连接(不注册连接、不发状态事件), 返回逐步诊断报告。
func (a *App) SshTestConnection(req sshx.ConnectRequest) (*model.TestConnReport, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	return a.ssh.TestConnection(req)
}

// SftpElevationError 返回提权 SFTP 启动失败原因(空串表示正常/未启用)。
func (a *App) SftpElevationError(connectionID string) string {
	if a.ssh == nil {
		return ""
	}
	return a.ssh.SftpElevationError(connectionID)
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

// SftpHomeDir 返回 SFTP 登录目录(通常为用户家目录), 供 SFTP 起始目录与 ~/ 路径提示使用。
func (a *App) SftpHomeDir(connectionID string) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	return a.ssh.SftpHomeDir(connectionID)
}

// SshPendingHostKey 返回连接待确认的未知主机密钥(用于指纹确认弹窗)。
func (a *App) SshPendingHostKey(connectionID string) (sshx.HostKeyInfo, error) {
	if a.ssh == nil {
		return sshx.HostKeyInfo{}, errNoService
	}
	return a.ssh.PendingHostKey(connectionID)
}

// SshTrustHostKey 信任当前连接缓存的主机密钥并写入 known_hosts(仅首次未知主机)。
func (a *App) SshTrustHostKey(connectionID string) error {
	if a.ssh == nil {
		return errNoService
	}
	return a.ssh.TrustHostKey(connectionID)
}

// SftpSessionConnect 建立"独立 SFTP"会话(无终端), 返回连接 id 供 SftpListDir 等使用。
func (a *App) SftpSessionConnect(connectionID, sessionID string, req sshx.ConnectRequest) (string, error) {
	if a.ssh == nil {
		return "", errNoService
	}
	if connectionID == "" {
		connectionID = fmt.Sprintf("sftp-%d", time.Now().UnixNano())
	}
	if err := a.ssh.ConnectSftpOnly(connectionID, sessionID, req); err != nil {
		return connectionID, err
	}
	return connectionID, nil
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

// SftpChmodEx 修改权限(支持递归与目录 setgid 继承), mode 为八进制字符串。
func (a *App) SftpChmodEx(connectionID, remotePath, mode string, recursive, inherit bool) error {
	if a.ssh == nil {
		return errNoService
	}
	return a.ssh.SftpChmodEx(connectionID, remotePath, mode, recursive, inherit)
}

// SftpChownEx 修改归属(用户/组可只填一个; 支持递归与目录组继承)。
func (a *App) SftpChownEx(connectionID, remotePath, user, group string, recursive, inherit bool) error {
	if a.ssh == nil {
		return errNoService
	}
	return a.ssh.SftpChownEx(connectionID, remotePath, user, group, recursive, inherit)
}

// SftpDeleteFast 用 rm -rf 快速删除; 一级目录需 confirm 与目录名一致。
func (a *App) SftpDeleteFast(connectionID, remotePath, confirm string) error {
	if a.ssh == nil {
		return errNoService
	}
	return a.ssh.SftpDeleteFast(connectionID, remotePath, confirm)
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

// KeyReorder 按给定 id 顺序重排托管密钥并持久化 sortOrder。
func (a *App) KeyReorder(ids []string) error {
	if a.keys == nil {
		return errNoService
	}
	return a.keys.Reorder(ids)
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
