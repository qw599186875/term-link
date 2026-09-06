// Package app 是 Wails 绑定门面: 将 model/store/crypto 及各业务服务
// 聚合为前端可调用的方法集合。事件推送经 Emit 交给前端。
package app

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"

	"termlink/backend/crypto"
	"termlink/backend/events"
	"termlink/backend/ftpx"
	"termlink/backend/keysx"
	"termlink/backend/localterm"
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
}

// New 创建应用实例(组装全部服务)。
func New(st *store.Store, mgr *crypto.Manager) *App {
	a := &App{store: st, crypto: mgr}
	emit := events.Func(func(name string, data any) {
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, name, data)
		}
	})
	a.ssh = sshx.NewConnManager(emit)
	a.telnet = telnetx.NewManager(emit)
	a.serial = serialx.NewManager(emit)
	a.local = localterm.NewManager(emit)
	a.transfer = transfer.NewQueue(&sshIO{m: a.ssh}, emit)
	a.tunnels = tunnelx.NewManager(func(sessionID string) *ssh.Client {
		return a.ssh.ClientBySession(sessionID)
	})
	a.ftp = ftpx.NewManager()
	a.servers = serversx.NewManager()
	if km, err := keysx.NewManager(st.ConfigDir()); err == nil {
		a.keys = km
	}
	a.tunnels.StartAuto(st.Tunnels())
	return a
}

// Startup Wails 启动回调, 保存上下文用于事件推送。
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
}

// Store 暴露存储(供其他服务使用)。
func (a *App) Store() *store.Store { return a.store }

// Crypto 暴露加密管理器。
func (a *App) Crypto() *crypto.Manager { return a.crypto }

// SSH 暴露连接管理器。
func (a *App) SSH() *sshx.ConnManager { return a.ssh }

// Keys 暴露密钥管理器。
func (a *App) Keys() *keysx.Manager { return a.keys }
