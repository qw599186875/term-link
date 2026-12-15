package app

import (
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsevents "github.com/wailsapp/wails/v3/pkg/events"

	"termlink/backend/events"
	"termlink/backend/model"
)

var errEditorWindowMissing = errors.New("编辑窗口不存在或已关闭")

// editorWindowManager 管理"独立编辑窗口"(同进程原生多窗口)。
// Wails v3 支持单进程多窗口, 编辑窗口与主窗口共享同一套连接/读写/设置服务,
// 不再需要子进程、本机 RPC 与 WebView2 数据目录隔离。
type editorWindowManager struct {
	mu     sync.Mutex
	byKey  map[string]*editorWindow // key = connID|remotePath
	byName map[string]*editorWindow // key = 窗口唯一名称
	nextID int
}

// editorWindow 一个独立编辑窗口的状态与上下文。
type editorWindow struct {
	key        string
	name       string
	connID     string
	sessionID  string
	remotePath string
	title      string
	window     *application.WebviewWindow

	// dirty 前端有未保存修改; forceClose 前端已确认关闭。
	dirty      bool
	forceClose bool
}

func newEditorWindowManager() *editorWindowManager {
	return &editorWindowManager{
		byKey:  make(map[string]*editorWindow),
		byName: make(map[string]*editorWindow),
	}
}

// SftpOpenEditorWindow 在新窗口中以原生编辑器打开文件。
// 同一连接 + 同一远端路径已有窗口时聚焦已有窗口并返回 true, 否则创建新窗口返回 false。
func (a *App) SftpOpenEditorWindow(connectionID, sessionID, remotePath string) (bool, error) {
	if a.editorWin == nil {
		return false, errNoService
	}
	if connectionID == "" || remotePath == "" {
		return false, fmt.Errorf("编辑参数不完整")
	}
	name := path.Base(strings.TrimSuffix(remotePath, "/"))
	if name == "/" || name == "." || name == "" {
		name = remotePath
	}
	title := fmt.Sprintf("TermLink 编辑器 - %s (%s)", name, remotePath)
	return a.editorWin.Open(connectionID, sessionID, remotePath, title)
}

// Open 打开独立编辑窗口; 已有同文件窗口时置前并返回 true。
func (m *editorWindowManager) Open(connID, sessionID, remotePath, title string) (bool, error) {
	key := connID + "|" + remotePath
	m.mu.Lock()
	if ew, ok := m.byKey[key]; ok && ew != nil {
		w := ew.window
		m.mu.Unlock()
		if w != nil {
			w.Show()
			w.Focus()
		}
		slog.Info("editor-window: 聚焦已有窗口", "path", remotePath)
		return true, nil
	}
	app := application.Get()
	if app == nil {
		m.mu.Unlock()
		return false, errNoService
	}
	m.nextID++
	name := fmt.Sprintf("editor-%d", m.nextID)
	ew := &editorWindow{
		key:        key,
		name:       name,
		connID:     connID,
		sessionID:  sessionID,
		remotePath: remotePath,
		title:      title,
	}
	// 编辑窗口只携带窗口名, 上下文由后端按窗口名查表(避免 URL 过长与参数被篡改)。
	w := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             name,
		Title:            title,
		Width:            1040,
		Height:           720,
		MinWidth:         640,
		MinHeight:        420,
		BackgroundColour: application.NewRGB(13, 17, 23),
		URL:              "/?editor=1&win=" + name,
	})
	ew.window = w
	// 关闭拦截: 有未保存修改时阻止关闭并通知对应窗口前端弹确认;
	// 无修改或已确认关闭时放行并从管理表移除。
	w.RegisterHook(wailsevents.Common.WindowClosing, func(ev *application.WindowEvent) {
		m.mu.Lock()
		cur, ok := m.byName[name]
		if !ok || cur != ew {
			m.mu.Unlock()
			return
		}
		dirty, force := ew.dirty, ew.forceClose
		m.mu.Unlock()
		if dirty && !force {
			ev.Cancel()
			w.EmitEvent(events.EditorCloseRequest, map[string]any{"window": name})
			return
		}
		m.remove(ew)
	})
	m.byKey[key] = ew
	m.byName[name] = ew
	m.mu.Unlock()
	slog.Info("editor-window: 已打开", "name", name, "path", remotePath)
	return false, nil
}

// remove 从管理表移除窗口(只移除当前仍指向该实例的记录)。
func (m *editorWindowManager) remove(ew *editorWindow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur := m.byKey[ew.key]; cur == ew {
		delete(m.byKey, ew.key)
	}
	if cur := m.byName[ew.name]; cur == ew {
		delete(m.byName, ew.name)
	}
}

// Info 返回指定编辑窗口的上下文信息。
func (m *editorWindowManager) Info(windowName string) (model.EditorWindowInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ew, ok := m.byName[windowName]
	if !ok || ew == nil {
		return model.EditorWindowInfo{}, errEditorWindowMissing
	}
	return model.EditorWindowInfo{
		Title:      ew.title,
		RemotePath: ew.remotePath,
		ConnID:     ew.connID,
		SessionID:  ew.sessionID,
	}, nil
}

// context 返回窗口固定的连接 id 与远端路径。
func (m *editorWindowManager) context(windowName string) (connID, remotePath string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ew, ok := m.byName[windowName]
	if !ok || ew == nil {
		return "", "", errEditorWindowMissing
	}
	return ew.connID, ew.remotePath, nil
}

// SetDirty 标记指定窗口是否有未保存修改(关闭时用于拦截确认)。
func (m *editorWindowManager) SetDirty(windowName string, dirty bool) {
	m.mu.Lock()
	if ew, ok := m.byName[windowName]; ok && ew != nil {
		ew.dirty = dirty
	}
	m.mu.Unlock()
}

// ConfirmClose 前端确认/保存完成后放行关闭, 并关闭对应窗口。
func (m *editorWindowManager) ConfirmClose(windowName string) error {
	m.mu.Lock()
	ew, ok := m.byName[windowName]
	if !ok || ew == nil {
		m.mu.Unlock()
		return errEditorWindowMissing
	}
	ew.forceClose = true
	w := ew.window
	m.mu.Unlock()
	if w == nil {
		return errEditorWindowMissing
	}
	w.Close()
	return nil
}

/** ---------- 前端绑定方法(独立编辑窗口调用) ---------- */

// EditorInfo 返回当前编辑窗口的上下文信息。
func (a *App) EditorInfo(windowName string) (model.EditorWindowInfo, error) {
	if a.editorWin == nil {
		return model.EditorWindowInfo{}, errNoService
	}
	return a.editorWin.Info(windowName)
}

// EditorReadFile 读取当前编辑窗口对应的远端文本文件。
func (a *App) EditorReadFile(windowName string, maxBytes int64) (model.SftpTextFile, error) {
	if a.editorWin == nil {
		return model.SftpTextFile{}, errNoService
	}
	connID, remotePath, err := a.editorWin.context(windowName)
	if err != nil {
		return model.SftpTextFile{}, err
	}
	return a.readSftpText(connID, remotePath, maxBytes)
}

// EditorSaveFile 保存当前编辑窗口对应的远端文本文件(连接与路径固定为窗口上下文)。
func (a *App) EditorSaveFile(windowName string, req model.SftpSaveRequest) (model.SftpSaveResult, error) {
	if a.editorWin == nil {
		return model.SftpSaveResult{}, errNoService
	}
	connID, remotePath, err := a.editorWin.context(windowName)
	if err != nil {
		return model.SftpSaveResult{}, err
	}
	req.ConnID = connID
	req.RemotePath = remotePath
	return a.saveSftpText(req)
}

// EditorSetDirty 标记编辑窗口是否有未保存修改。
func (a *App) EditorSetDirty(windowName string, dirty bool) {
	if a.editorWin == nil {
		return
	}
	a.editorWin.SetDirty(windowName, dirty)
}

// EditorConfirmClose 前端确认关闭(已处理未保存修改)后放行并关闭编辑窗口。
func (a *App) EditorConfirmClose(windowName string) error {
	if a.editorWin == nil {
		return errNoService
	}
	return a.editorWin.ConfirmClose(windowName)
}
