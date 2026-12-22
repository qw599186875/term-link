package app

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"termlink/backend/events"
	"termlink/backend/model"
	"termlink/backend/store"
	"termlink/backend/xshx"
)

// HandleXshellArgs 处理命令行中的 .xsh 文件参数(首次启动与第二实例转发均调用)。
// 解析成功的会话以临时会话形式入队, 并通过 xshell-open 事件通知前端取走打开。
func (a *App) HandleXshellArgs(args []string, cwd string) {
	if a == nil {
		return
	}
	paths := xshx.ExtractXshArgs(args, cwd)
	if len(paths) == 0 {
		return
	}
	launches := make([]model.XshellLaunch, 0, len(paths))
	for _, p := range paths {
		launches = append(launches, buildXshellLaunch(p))
	}
	a.xshellMu.Lock()
	a.xshellQueue = append(a.xshellQueue, launches...)
	queued := len(a.xshellQueue)
	a.xshellMu.Unlock()

	slog.Info("xshell: 收到 .xsh 启动参数", "count", len(launches), "queued", queued)
	if a.emit != nil {
		a.emit(events.XshellOpen, map[string]any{})
	}
	bringMainWindowToFront()
}

// buildXshellLaunch 解析单个 xsh 文件为待打开记录; 失败也返回带 Error 的记录供前端提示。
func buildXshellLaunch(path string) model.XshellLaunch {
	launch := model.XshellLaunch{SourcePath: path}
	sess, err := xshx.ParseFile(path)
	if err != nil {
		launch.Error = err.Error()
		slog.Warn("xshell: 解析 xsh 失败", "path", path, "err", err)
		return launch
	}
	launch.Session = xshellSessionConfig(sess)
	launch.Warning = sess.Warning
	if sess.Protocol != "ssh" {
		launch.Error = fmt.Sprintf("暂不支持 Xshell 协议 %s（当前仅支持 SSH）", strings.ToUpper(sess.Protocol))
		slog.Warn("xshell: 协议不支持", "path", path, "protocol", sess.Protocol)
		return launch
	}
	// 日志只记录连接信息与是否解密成功, 绝不记录明文密码。
	slog.Info("xshell: 已解析临时会话",
		"path", path,
		"sessionId", launch.Session.ID,
		"host", sess.Host,
		"port", sess.Port,
		"username", sess.Username,
		"passwordDecrypted", sess.Password != "",
		"warning", sess.Warning,
	)
	return launch
}

// xshellSessionConfig 将解析结果转换为前端可直接使用的临时会话配置(不落盘)。
func xshellSessionConfig(s *xshx.Session) model.SessionConfig {
	now := model.NowISO()
	cfg := model.SessionConfig{
		ID:             "xsh-" + store.NewID(),
		Name:           s.Name,
		Protocol:       "ssh",
		Host:           s.Host,
		Port:           s.Port,
		Username:       s.Username,
		AuthMethod:     "password",
		Password:       s.Password,
		FolderPath:     "/",
		SftpInitialDir: s.InitRemoteDirectory,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if s.Protocol != "ssh" {
		cfg.Protocol = s.Protocol
	}
	if s.KeepAlive && s.KeepAliveInterval > 0 {
		cfg.KeepAliveMode = model.KeepAliveCustom
		cfg.KeepAliveInterval = s.KeepAliveInterval
	}
	return cfg
}

// XshellTakeLaunches 取出并清空待处理的 .xsh 启动记录(前端在启动与收到 xshell-open 时调用)。
func (a *App) XshellTakeLaunches() []model.XshellLaunch {
	if a == nil {
		return []model.XshellLaunch{}
	}
	a.xshellMu.Lock()
	defer a.xshellMu.Unlock()
	if len(a.xshellQueue) == 0 {
		return []model.XshellLaunch{}
	}
	out := make([]model.XshellLaunch, len(a.xshellQueue))
	copy(out, a.xshellQueue)
	a.xshellQueue = nil
	return out
}

// bringMainWindowToFront 将主窗口恢复并置前聚焦(第二实例或命令行 xsh 启动时)。
func bringMainWindowToFront() {
	app := application.Get()
	if app == nil || app.Window == nil {
		return
	}
	w, ok := app.Window.GetByName("main")
	if !ok || w == nil {
		return
	}
	if w.IsMinimised() {
		w.UnMinimise()
	}
	w.Show()
	w.Focus()
}
