// Package editorwin 实现"独立编辑窗口"子进程的 Wails 应用。
// 主进程通过环境变量 TL_EDITOR_* 传入本机 RPC 地址/令牌与目标文件; 子进程不直接持有 SSH 连接,
// 远端读写与全局设置全部经主进程 RPC 完成, 从而支持脱离主窗口的独立原生窗口编辑。
package editorwin

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"termlink/backend/events"
	"termlink/backend/model"
)

const tokenHeader = "X-TL-Token"

// App 独立编辑窗口的绑定对象(前端经 window.go.editorwin.App.* 调用)。
type App struct {
	ctx context.Context

	rpcURL     string
	token      string
	connID     string
	sessionID  string
	remotePath string
	title      string
	/** 主窗口进程 pid; 主窗口退出后子窗口需同步关闭。 */
	parentPID int

	client     *http.Client
	pingClient *http.Client

	mu         sync.Mutex
	dirty      bool
	forceClose bool
}

// New 从环境变量读取主窗口传递的上下文。
func New() *App {
	parentPID, err := strconv.Atoi(os.Getenv("TL_EDITOR_PPID"))
	if err != nil || parentPID <= 0 {
		// 兼容旧主进程或环境变量缺失: 回退到系统记录的父进程 pid。
		parentPID = os.Getppid()
	}
	return &App{
		rpcURL:     os.Getenv("TL_EDITOR_RPC"),
		token:      os.Getenv("TL_EDITOR_TOKEN"),
		connID:     os.Getenv("TL_EDITOR_CONN"),
		sessionID:  os.Getenv("TL_EDITOR_SESSION"),
		remotePath: os.Getenv("TL_EDITOR_PATH"),
		title:      os.Getenv("TL_EDITOR_TITLE"),
		parentPID:  parentPID,
		client:     &http.Client{Timeout: 60 * time.Second},
		pingClient: &http.Client{Timeout: 1500 * time.Millisecond},
	}
}

/** ---------- 前端绑定方法 ---------- */

// Info 返回窗口上下文信息(标题/远端路径)。
func (a *App) Info() (model.EditorWindowInfo, error) {
	return model.EditorWindowInfo{
		Title:      a.title,
		RemotePath: a.remotePath,
		ConnID:     a.connID,
		SessionID:  a.sessionID,
	}, nil
}

// Settings 读取主窗口当前全局设置(皮肤/自动保存/上限等)。
func (a *App) Settings() (model.AppSettings, error) {
	var s model.AppSettings
	if err := a.call(http.MethodGet, "/settings", nil, &s); err != nil {
		return model.AppSettings{}, err
	}
	return s, nil
}

// ReadFile 通过主窗口读取远端文本文件。
func (a *App) ReadFile(maxBytes int64) (model.SftpTextFile, error) {
	var f model.SftpTextFile
	body := map[string]any{
		"connId":     a.connID,
		"remotePath": a.remotePath,
		"maxBytes":   maxBytes,
	}
	if err := a.call(http.MethodPost, "/read", body, &f); err != nil {
		return model.SftpTextFile{}, err
	}
	return f, nil
}

// SaveFile 通过主窗口保存远端文本文件; 连接与路径固定为窗口上下文, 防止前端参数被篡改。
func (a *App) SaveFile(req model.SftpSaveRequest) (model.SftpSaveResult, error) {
	req.ConnID = a.connID
	req.RemotePath = a.remotePath
	var res model.SftpSaveResult
	if err := a.call(http.MethodPost, "/save", req, &res); err != nil {
		return model.SftpSaveResult{}, err
	}
	return res, nil
}

// SetDirty 标记是否有未保存修改(窗口关闭时用于拦截确认)。
func (a *App) SetDirty(dirty bool) {
	a.mu.Lock()
	a.dirty = dirty
	a.mu.Unlock()
}

// ConfirmClose 允许本次关闭通过 OnBeforeClose 校验(前端确认/保存完成后调用)。
func (a *App) ConfirmClose() {
	a.mu.Lock()
	a.forceClose = true
	a.mu.Unlock()
}

// Quit 关闭编辑窗口。
func (a *App) Quit() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// Ping 探测主窗口是否仍在线(主窗口退出后前端提示无法保存)。
func (a *App) Ping() bool {
	req, err := http.NewRequest(http.MethodGet, a.rpcURL+"/ping", nil)
	if err != nil {
		return false
	}
	req.Header.Set(tokenHeader, a.token)
	resp, err := a.pingClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

/** ---------- 生命周期 ---------- */

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// 主窗口退出(含异常退出)后, 监听父进程句柄并关闭当前编辑窗口。
	go a.watchParent(ctx)
}

// watchParent 等待主窗口进程退出, 然后无条件关闭编辑窗口。
// 即使有未保存修改也不弹确认(主窗口已不存在, 无法继续保存), 2 秒未退出则强制结束进程兜底。
func (a *App) watchParent(ctx context.Context) {
	if a.parentPID <= 0 {
		return
	}
	waitProcessExit(a.parentPID)
	a.mu.Lock()
	a.dirty = false
	a.forceClose = true
	a.mu.Unlock()
	slog.Info("editorwin: 主窗口已退出, 关闭编辑窗口", "parentPID", a.parentPID)
	time.AfterFunc(2*time.Second, func() {
		os.Exit(0)
	})
	runtime.Quit(ctx)
}

// beforeClose 窗口关闭前回调。
// 注意 Wails v2 语义: 返回 true 表示阻止关闭, 返回 false 才放行。
// 有未保存修改时阻止关闭并通知前端弹出确认; 前端确认/保存后调用 ConfirmClose 放行。
func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.Lock()
	dirty, force := a.dirty, a.forceClose
	a.mu.Unlock()
	if dirty && !force {
		runtime.EventsEmit(ctx, events.EditorCloseRequest)
		return true
	}
	return false
}

// editorWebviewDataDir 独立编辑窗口专用的 WebView2 用户数据目录。
// 主窗口与编辑窗口同程序启动, 默认都会使用 %APPDATA%\<exe名>; 两个进程共用同一
// WebView2 数据目录会互相干扰(主窗口 Focus 失败时 Wails 会直接退出进程),
// 因此编辑窗口使用独立目录, 与主窗口完全隔离。
func editorWebviewDataDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "TermLinkEditor", "WebView2")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// Run 启动独立编辑窗口(阻塞至窗口关闭)。
func Run(assets embed.FS) error {
	app := New()
	if app.rpcURL == "" || app.token == "" {
		return errors.New("editorwin: 缺少主窗口 RPC 配置")
	}
	slog.Info("editorwin: 打开编辑窗口", "path", app.remotePath, "title", app.title)
	return wails.Run(&options.App{
		Title:            app.title,
		Width:            1040,
		Height:           720,
		MinWidth:         640,
		MinHeight:        420,
		BackgroundColour: &options.RGBA{R: 13, G: 17, B: 23, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnBeforeClose:    app.beforeClose,
		Bind:             []interface{}{app},
		Windows: &windows.Options{
			WebviewUserDataPath: editorWebviewDataDir(),
		},
	})
}

/** ---------- RPC 客户端 ---------- */

func (a *App) call(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.rpcURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set(tokenHeader, a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("无法连接主窗口(主程序可能已关闭)")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var eb struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&eb)
		if eb.Error != "" {
			return errors.New(eb.Error)
		}
		return fmt.Errorf("主窗口返回错误(%d)", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
