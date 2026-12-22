package app

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsevents "github.com/wailsapp/wails/v3/pkg/events"

	"termlink/backend/model"
)

var errMonitorWindowMissing = errors.New("监控窗口不存在或已关闭")

// monitorWindowManager 管理「独立监控窗口」(同进程原生多窗口)。
// 独立窗口通过 URL 参数 monitor=1&win=<name> 区分, 上下文由后端按窗口名查表,
// 与主窗口的简版监控条互不干涉(各自持有独立的轮询与页签状态)。
type monitorWindowManager struct {
	mu     sync.Mutex
	byConn map[string]*monitorWindow // key = connID, 同一连接只打开一个监控窗口
	byName map[string]*monitorWindow // key = 窗口唯一名称
	nextID int
}

// monitorWindow 单个独立监控窗口的上下文。
type monitorWindow struct {
	name      string
	connID    string
	sessionID string
	title     string
	window    *application.WebviewWindow
}

func newMonitorWindowManager() *monitorWindowManager {
	return &monitorWindowManager{
		byConn: make(map[string]*monitorWindow),
		byName: make(map[string]*monitorWindow),
	}
}

// Open 打开指定连接的独立监控窗口; 已存在时置前并返回已有窗口名。
func (m *monitorWindowManager) Open(connID, sessionID, title string) (string, error) {
	connID = strings.TrimSpace(connID)
	if connID == "" {
		return "", errors.New("缺少连接标识, 无法打开监控窗口")
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID = connID
	}
	if strings.TrimSpace(title) == "" {
		title = "远程监控"
	}
	m.mu.Lock()
	if mw, ok := m.byConn[connID]; ok && mw != nil {
		w := mw.window
		name := mw.name
		m.mu.Unlock()
		if w != nil {
			if w.IsMinimised() {
				w.UnMinimise()
			}
			w.Show()
			w.Focus()
		}
		slog.Info("monitor-window: 聚焦已有窗口", "name", name, "conn", connID)
		return name, nil
	}
	app := application.Get()
	if app == nil {
		m.mu.Unlock()
		return "", errNoService
	}
	m.nextID++
	name := fmt.Sprintf("monitor-%d", m.nextID)
	mw := &monitorWindow{name: name, connID: connID, sessionID: sessionID, title: title}
	w := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             name,
		Title:            "监控 - " + title,
		Width:            1180,
		Height:           760,
		MinWidth:         760,
		MinHeight:        520,
		BackgroundColour: application.NewRGB(13, 17, 23),
		URL:              "/?monitor=1&win=" + name,
	})
	mw.window = w
	// 窗口关闭后从管理表移除; 不影响主窗口的简版监控条。
	w.RegisterHook(wailsevents.Common.WindowClosing, func(_ *application.WindowEvent) {
		m.remove(mw)
	})
	m.byConn[connID] = mw
	m.byName[name] = mw
	m.mu.Unlock()
	slog.Info("monitor-window: 已打开", "name", name, "conn", connID, "session", sessionID, "title", title)
	return name, nil
}

// remove 从管理表移除窗口(只移除当前仍指向该实例的记录)。
func (m *monitorWindowManager) remove(mw *monitorWindow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur := m.byName[mw.name]; cur == mw {
		delete(m.byName, mw.name)
	}
	if cur := m.byConn[mw.connID]; cur == mw {
		delete(m.byConn, mw.connID)
	}
}

// Info 返回指定监控窗口的上下文信息。
func (m *monitorWindowManager) Info(windowName string) (model.MonitorWindowInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mw, ok := m.byName[windowName]
	if !ok || mw == nil {
		return model.MonitorWindowInfo{}, errMonitorWindowMissing
	}
	return model.MonitorWindowInfo{
		Window:    mw.name,
		ConnID:    mw.connID,
		SessionID: mw.sessionID,
		Title:     mw.title,
	}, nil
}

// Close 关闭指定监控窗口并从管理表移除。
func (m *monitorWindowManager) Close(windowName string) error {
	m.mu.Lock()
	mw, ok := m.byName[windowName]
	if !ok || mw == nil {
		m.mu.Unlock()
		return errMonitorWindowMissing
	}
	w := mw.window
	m.remove(mw)
	m.mu.Unlock()
	if w != nil {
		w.Close()
	}
	slog.Info("monitor-window: 已关闭", "name", windowName)
	return nil
}

// CloseAll 关闭全部监控窗口(应用退出时调用)。
func (m *monitorWindowManager) CloseAll() {
	m.mu.Lock()
	list := make([]*monitorWindow, 0, len(m.byName))
	for _, mw := range m.byName {
		list = append(list, mw)
	}
	m.byConn = make(map[string]*monitorWindow)
	m.byName = make(map[string]*monitorWindow)
	m.mu.Unlock()
	for _, mw := range list {
		if mw != nil && mw.window != nil {
			mw.window.Close()
		}
	}
}

/** ---------- 独立监控窗口绑定方法 ---------- */

// MonitorWindowOpen 打开指定连接的独立监控窗口(已打开时聚焦并去重)。
// 返回窗口唯一名称, 供前端知悉或在需要时关闭。
func (a *App) MonitorWindowOpen(connID, sessionID, title string) (string, error) {
	if a.monitorWin == nil {
		return "", errNoService
	}
	return a.monitorWin.Open(connID, sessionID, title)
}

// MonitorWindowInfo 返回独立监控窗口对应的连接上下文(窗口前端初始化用)。
func (a *App) MonitorWindowInfo(windowName string) (model.MonitorWindowInfo, error) {
	if a.monitorWin == nil {
		return model.MonitorWindowInfo{}, errNoService
	}
	return a.monitorWin.Info(windowName)
}

// MonitorWindowClose 关闭独立监控窗口(窗口内关闭按钮调用)。
func (a *App) MonitorWindowClose(windowName string) error {
	if a.monitorWin == nil {
		return errNoService
	}
	return a.monitorWin.Close(windowName)
}
