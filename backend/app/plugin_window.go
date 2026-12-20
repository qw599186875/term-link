package app

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsevents "github.com/wailsapp/wails/v3/pkg/events"

	"termlink/backend/model"
)

var errPluginWindowMissing = errors.New("插件窗口不存在或已关闭")

// pluginWindowManager 管理插件面板的「独立窗口」(同进程原生多窗口)。
// 窗口只携带窗口名, 面板上下文由后端按窗口名查表, 避免 URL 过长或被篡改。
type pluginWindowManager struct {
	mu     sync.Mutex
	byName map[string]*pluginWindow
	byKey  map[string]*pluginWindow // key = pluginID|panelID, 同一面板只开一个窗口
	nextID int
}

// pluginWindow 单个插件窗口的上下文。
type pluginWindow struct {
	name     string
	key      string
	pluginID string
	panelID  string
	title    string
	window   *application.WebviewWindow
}

func newPluginWindowManager() *pluginWindowManager {
	return &pluginWindowManager{
		byName: make(map[string]*pluginWindow),
		byKey:  make(map[string]*pluginWindow),
	}
}

// Open 打开指定插件面板的独立窗口; 已存在时置前并返回已有窗口名。
// 返回的窗口名供前端提示与后续绑定调用使用(新窗口 URL 自带窗口名, 无需前端传参)。
func (m *pluginWindowManager) Open(pluginID, panelID, title string) (string, error) {
	key := pluginID + "|" + panelID
	m.mu.Lock()
	if pw, ok := m.byKey[key]; ok && pw != nil {
		w := pw.window
		name := pw.name
		m.mu.Unlock()
		if w != nil {
			w.Show()
			w.Focus()
		}
		return name, nil
	}
	app := application.Get()
	if app == nil {
		m.mu.Unlock()
		return "", errNoService
	}
	m.nextID++
	name := fmt.Sprintf("plugin-%d", m.nextID)
	if title == "" {
		title = "插件面板"
	}
	pw := &pluginWindow{
		name:     name,
		key:      key,
		pluginID: pluginID,
		panelID:  panelID,
		title:    title,
	}
	w := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             name,
		Title:            title,
		Width:            1180,
		Height:           760,
		MinWidth:         760,
		MinHeight:        520,
		BackgroundColour: application.NewRGB(13, 17, 23),
		URL:              "/?plugin=1&win=" + name,
	})
	pw.window = w
	// 窗口关闭后从管理表移除, 下次可重新打开。
	w.RegisterHook(wailsevents.Common.WindowClosing, func(_ *application.WindowEvent) {
		m.remove(pw)
	})
	m.byName[name] = pw
	m.byKey[key] = pw
	m.mu.Unlock()
	slog.Info("plugin-window: 已打开", "name", name, "plugin", pluginID, "panel", panelID)
	return name, nil
}

// remove 从管理表移除窗口(只移除当前仍指向该实例的记录)。
func (m *pluginWindowManager) remove(pw *pluginWindow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur := m.byName[pw.name]; cur == pw {
		delete(m.byName, pw.name)
	}
	if cur := m.byKey[pw.key]; cur == pw {
		delete(m.byKey, pw.key)
	}
}

// Context 返回窗口对应的插件与面板 id。
func (m *pluginWindowManager) Context(windowName string) (pluginID, panelID string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pw, ok := m.byName[windowName]
	if !ok || pw == nil {
		return "", "", errPluginWindowMissing
	}
	return pw.pluginID, pw.panelID, nil
}

// Close 关闭指定插件窗口并从管理表移除。
func (m *pluginWindowManager) Close(windowName string) error {
	m.mu.Lock()
	pw, ok := m.byName[windowName]
	if !ok || pw == nil {
		m.mu.Unlock()
		return errPluginWindowMissing
	}
	w := pw.window
	m.remove(pw)
	m.mu.Unlock()
	if w != nil {
		w.Close()
	}
	return nil
}

// CloseAll 关闭全部插件窗口(应用退出时调用)。
func (m *pluginWindowManager) CloseAll() {
	m.mu.Lock()
	list := make([]*pluginWindow, 0, len(m.byName))
	for _, pw := range m.byName {
		list = append(list, pw)
	}
	m.byName = make(map[string]*pluginWindow)
	m.byKey = make(map[string]*pluginWindow)
	m.mu.Unlock()
	for _, pw := range list {
		if pw != nil && pw.window != nil {
			pw.window.Close()
		}
	}
}

/** ---------- 插件独立窗口绑定 ---------- */

// PluginWindowOpen 以独立窗口打开指定插件面板; 已打开时聚焦已有窗口并返回窗口名。
func (a *App) PluginWindowOpen(pluginID, panelID string) (string, error) {
	m, err := a.requirePlugins()
	if err != nil {
		return "", err
	}
	if a.pluginWin == nil {
		return "", errNoService
	}
	info, err := m.PanelGet(pluginID, panelID)
	if err != nil {
		return "", err
	}
	title := info.PluginName
	if info.Panel.Title != "" {
		title = info.Panel.Title + " - " + info.PluginName
	}
	return a.pluginWin.Open(pluginID, panelID, title)
}

// PluginWindowInfo 返回插件窗口对应的面板定义(供独立窗口前端渲染)。
func (a *App) PluginWindowInfo(windowName string) (model.PluginPanelInfo, error) {
	if a.pluginWin == nil || a.plugins == nil {
		return model.PluginPanelInfo{}, errNoService
	}
	pluginID, panelID, err := a.pluginWin.Context(windowName)
	if err != nil {
		return model.PluginPanelInfo{}, err
	}
	return a.plugins.PanelGet(pluginID, panelID)
}

// PluginWindowClose 关闭插件独立窗口(窗口内关闭按钮调用)。
func (a *App) PluginWindowClose(windowName string) error {
	if a.pluginWin == nil {
		return errNoService
	}
	return a.pluginWin.Close(windowName)
}
