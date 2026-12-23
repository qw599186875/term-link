// Package app 是 Wails 绑定门面: 将 model/store/crypto 及各业务服务
// 聚合为前端可调用的方法集合。事件推送经 Emit 交给前端。
package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/crypto/ssh"

	"termlink/backend/browserx"
	"termlink/backend/capability"
	"termlink/backend/crypto"
	"termlink/backend/events"
	"termlink/backend/ftpx"
	"termlink/backend/keysx"
	"termlink/backend/localterm"
	"termlink/backend/model"
	"termlink/backend/mqx"
	"termlink/backend/nosqlx"
	"termlink/backend/pluginx"
	"termlink/backend/serialx"
	"termlink/backend/serversx"
	"termlink/backend/sqlx"
	"termlink/backend/sshx"
	"termlink/backend/store"
	"termlink/backend/telnetx"
	"termlink/backend/transfer"
	"termlink/backend/tunnelx"
)

// App 主应用门面。
type App struct {
	store  *store.Store
	crypto *crypto.Manager

	ssh *sshx.ConnManager
	// proxyResolver 代理会话解析器(复用已连接/后台自动连接, 递归支持多级代理)。
	proxyResolver *proxyClientResolver
	telnet        *telnetx.Manager
	serial        *serialx.Manager
	keys          *keysx.Manager
	local         *localterm.Manager
	transfer      *transfer.Queue
	tunnels       *tunnelx.Manager
	// browser 会话浏览器管理器(本地 SOCKS5 + 系统浏览器窗口)。
	browser *browserx.Manager
	ftp     *ftpx.Manager
	servers *serversx.Manager
	// sftpEdits 本机编辑器编辑会话(远端文件 ↔ 本地临时副本)。
	sftpEdits *sftpEditManager
	// editorWin 独立编辑窗口(同进程原生多窗口)管理。
	editorWin *editorWindowManager
	// forwards 网络工具中的本机端口转发管理。
	forwards *netForwardManager
	// sql 数据库(SQL)大类连接管理。
	sql *sqlx.Manager
	// nosql NoSQL(Redis/MongoDB/Elasticsearch)连接管理。
	nosql *nosqlx.Manager
	// mq 消息队列(EMQX/RabbitMQ/Kafka/RocketMQ/ActiveMQ/ZeroMQ)连接管理。
	mq *mqx.Manager
	// dockerStreams 远端 docker 流式会话(exec 交互终端 / logs -f 实时日志)。
	dockerStreams *dockerStreamManager
	// vnc 内置 VNC(RFB) 客户端连接管理。
	vnc *vncManager
	// plugins 插件框架管理器(内置示例插件 + 用户导入插件; 按需拉起插件进程)。
	plugins *pluginx.Manager
	// pluginWin 插件面板独立窗口(同进程原生多窗口)管理。
	pluginWin *pluginWindowManager
	// monitorWin 独立监控窗口(同进程原生多窗口)管理。
	monitorWin *monitorWindowManager
	// capabilities 能力包注册表(汇总已授权启用插件声明的能力包, 供 AI 助手发现/预览/执行)。
	capabilities *capability.Registry

	// aiSshMu/aiSshSessions SSH AI 助手会话状态(按前端窗格 key 维护多轮消息与待确认命令)。
	aiSshMu       sync.Mutex
	aiSshSessions map[string]*sshAIConversation
	// aiSshExec 标准模式命令执行器(单测可注入; 为 nil 时走 ssh.ExecContext)。
	aiSshExec func(ctx context.Context, connID, command string) (string, error)

	// emit 后端事件发送回调(前端界面未就绪时静默忽略)。
	emit events.Func
	// xshellMu/xshellQueue 通过 .xsh 文件启动(xshell.exe xxx.xsh 兼容)的待处理会话队列,
	// 由前端调用 XshellTakeLaunches 取走后注册为内存临时会话(不落盘)。
	xshellMu    sync.Mutex
	xshellQueue []model.XshellLaunch
}

// New 创建应用实例(组装全部服务)。
func New(st *store.Store, mgr *crypto.Manager) *App {
	a := &App{store: st, crypto: mgr}
	// Wails v3 事件经全局应用实例广播到所有窗口; 应用尚未创建时(如单元测试)静默忽略。
	emit := events.Func(func(name string, data any) {
		if app := application.Get(); app != nil {
			app.Event.Emit(name, data)
		}
	})
	a.emit = emit
	a.ssh = sshx.NewConnManager(emit, st.DataDir())
	// 注入代理解析器: 单代理/多级代理在承载会话未连接时自动后台连接, 失败原因回显到连接状态。
	a.proxyResolver = newProxyClientResolver(a)
	a.ssh.SetProxyResolver(a.proxyResolver.Resolve)
	a.dockerStreams = newDockerStreamManager(emit)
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
	a.tunnels = tunnelx.NewManager(
		func(sessionID string) *ssh.Client {
			return a.ssh.ClientBySession(sessionID)
		},
		a.dialTunnelSession,
	)
	a.browser = browserx.NewManager(browserx.Options{
		DataDir: st.DataDir(),
		GetClient: func(sessionID string) *ssh.Client {
			return a.ssh.ClientBySession(sessionID)
		},
		GetSettings: func() model.AppSettings {
			return a.store.Settings()
		},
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
	// 独立编辑窗口: 单进程原生多窗口, 共享同一套连接/文本读写与全局设置。
	a.editorWin = newEditorWindowManager()
	// 独立监控窗口管理: 与主窗口简版监控条互不干涉。
	a.monitorWin = newMonitorWindowManager(a.emit)
	a.forwards = newNetForwardManager()
	a.sql = sqlx.NewManager()
	a.nosql = nosqlx.NewManager()
	a.mq = mqx.NewManager(emit)
	a.vnc = newVncManager(emit)
	if km, err := keysx.NewManager(st.ConfigDir(), filepath.Join(st.DataDir(), sshx.KnownHostsFile)); err == nil {
		a.keys = km
	}
	a.tunnels.StartAuto(st.Tunnels())
	// 插件框架: 同步内置示例插件, 扫描已安装插件(不主动拉起进程, 首次调用/重启时按需启动)。
	a.plugins = newPluginManager(st, emit)
	a.pluginWin = newPluginWindowManager()
	a.capabilities = newCapabilityRegistry(a.plugins)
	return a
}

// ServiceStartup Wails v3 服务启动回调(应用启动完成前调用一次)。
func (a *App) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	// 清理超过保留期的外部编辑临时副本(仍被编辑器占用的文件不会被删, 仅清 7 天前目录)。
	if a.sftpEdits != nil {
		a.sftpEdits.CleanupOld()
	}
	return nil
}

// Store 暴露存储(供其他服务使用)。
func (a *App) Store() *store.Store { return a.store }

// Crypto 暴露加密管理器。
func (a *App) Crypto() *crypto.Manager { return a.crypto }

// SSH 暴露连接管理器。
func (a *App) SSH() *sshx.ConnManager { return a.ssh }

// Keys 暴露密钥管理器。
func (a *App) Keys() *keysx.Manager { return a.keys }

// ShutdownDataServices 关闭数据库/NoSQL/消息队列等长连接资源(应用退出时调用)。
func (a *App) ShutdownDataServices() {
	if a.dockerStreams != nil {
		a.dockerStreams.CloseAll()
	}
	if a.sql != nil {
		a.sql.CloseAll()
	}
	if a.nosql != nil {
		a.nosql.CloseAll()
	}
	if a.mq != nil {
		a.mq.CloseAll()
	}
	if a.vnc != nil {
		a.vnc.CloseAll()
	}
	// 关闭后台自动连接的代理会话连接。
	if a.proxyResolver != nil {
		a.proxyResolver.CloseAll()
	}
	// 结束仍存活的会话浏览器窗口并停止其本地代理。
	if a.browser != nil {
		a.browser.CloseAll()
	}
	// 关闭独立监控窗口(窗口内轮询随窗口销毁自然停止)。
	if a.monitorWin != nil {
		a.monitorWin.CloseAll()
	}
	// 停止全部插件进程(含等待其子进程退出)并关闭插件独立窗口。
	if a.pluginWin != nil {
		a.pluginWin.CloseAll()
	}
	if a.plugins != nil {
		a.plugins.Shutdown()
	}
}
