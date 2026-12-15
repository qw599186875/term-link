// Package app 是 Wails 绑定门面: 将 model/store/crypto 及各业务服务
// 聚合为前端可调用的方法集合。事件推送经 Emit 交给前端。
package app

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"

	"termlink/backend/crypto"
	"termlink/backend/events"
	"termlink/backend/ftpx"
	"termlink/backend/keysx"
	"termlink/backend/localterm"
	"termlink/backend/model"
	"termlink/backend/serialx"
	"termlink/backend/serversx"
	"termlink/backend/sshx"
	"termlink/backend/store"
	"termlink/backend/telnetx"
	"termlink/backend/transfer"
	"termlink/backend/tunnelx"
)

// App 主应用门面。
type App struct {
	ctx    context.Context
	store  *store.Store
	crypto *crypto.Manager

	ssh      *sshx.ConnManager
	telnet   *telnetx.Manager
	serial   *serialx.Manager
	keys     *keysx.Manager
	local    *localterm.Manager
	transfer *transfer.Queue
	tunnels  *tunnelx.Manager
	ftp      *ftpx.Manager
	servers  *serversx.Manager
	// sftpEdits 本机编辑器编辑会话(远端文件 ↔ 本地临时副本)。
	sftpEdits *sftpEditManager
	// editorWin 独立编辑窗口(子进程)管理与本机 RPC。
	editorWin *editorWindowManager
}

// New 创建应用实例(组装全部服务)。
func New(st *store.Store, mgr *crypto.Manager) *App {
	a := &App{store: st, crypto: mgr}
	emit := events.Func(func(name string, data any) {
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, name, data)
		}
	})
	a.ssh = sshx.NewConnManager(emit, st.DataDir())
	a.telnet = telnetx.NewManager(emit)
	a.serial = serialx.NewManager(emit)
	a.local = localterm.NewManager(emit)
	a.transfer = transfer.NewQueue(&sshIO{m: a.ssh}, emit)
	// 传输终态落盘到数据目录 transfer_history.json(上限 200), 供「传输历史」页签审计回看。
	a.transfer.SetHistorySink(func(e model.TransferHistoryEntry) {
		if err := a.store.AppendTransferHistory(e); err != nil {
			slog.Error("transfer: 写入传输历史失败", "id", e.ID, "file", e.FileName, "err", err)
		}
	})
	a.tunnels = tunnelx.NewManager(func(sessionID string) *ssh.Client {
		return a.ssh.ClientBySession(sessionID)
	})
	a.ftp = ftpx.NewManager()
	a.servers = serversx.NewManager()
	// 本机编辑器编辑会话: 复用同一套 SFTP 文本读写与全局设置(大小上限/编辑器路径)。
	a.sftpEdits = newSftpEditManager(
		emit,
		filepath.Join(st.DataDir(), "edit"),
		st.Settings,
		a.readSftpText,
		a.saveSftpText,
	)
	// 独立编辑窗口: 子进程通过本机回环 RPC 复用同一套文本读写与全局设置。
	a.editorWin = newEditorWindowManager(
		st.Settings,
		a.readSftpText,
		a.saveSftpText,
	)
	if km, err := keysx.NewManager(st.ConfigDir(), filepath.Join(st.DataDir(), sshx.KnownHostsFile)); err == nil {
		a.keys = km
	}
	a.tunnels.StartAuto(st.Tunnels())
	return a
}

// Startup Wails 启动回调, 保存上下文用于事件推送。
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	// 清理超过保留期的外部编辑临时副本(仍被编辑器占用的文件不会被删, 仅清 7 天前目录)。
	if a.sftpEdits != nil {
		a.sftpEdits.CleanupOld()
	}
}

// Store 暴露存储(供其他服务使用)。
func (a *App) Store() *store.Store { return a.store }

// Crypto 暴露加密管理器。
func (a *App) Crypto() *crypto.Manager { return a.crypto }

// SSH 暴露连接管理器。
func (a *App) SSH() *sshx.ConnManager { return a.ssh }

// Keys 暴露密钥管理器。
func (a *App) Keys() *keysx.Manager { return a.keys }
