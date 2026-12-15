package main

import (
	"context"
	"embed"
	"log"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"termlink/backend/app"
	"termlink/backend/crypto"
	"termlink/backend/editorwin"
	"termlink/backend/logx"
	"termlink/backend/store"
)

//go:embed all:frontend/dist
var assets embed.FS

// appVersion 与前端「关于」保持一致, 仅用于日志标识。
const appVersion = "0.1.0-dev"

func main() {
	// 独立编辑窗口子进程: 不装载主窗口业务数据, 直接运行编辑器 Wails 界面。
	if isEditorWindow() {
		runEditorWindow()
		return
	}

	st, err := store.Open(store.Options{})
	if err != nil {
		log.Fatalf("初始化数据存储失败: %v", err)
	}

	// 日志落盘: 数据目录/logs/termlink.log, 单文件 10MB、保留 5 份, 同时输出到控制台。
	// 初始化失败不影响启动, 退化为仅 stderr 输出。
	logsDir := filepath.Join(st.DataDir(), "logs")
	closeLogs, logErr := logx.Setup(logx.Options{Dir: logsDir})
	if logErr != nil {
		log.Printf("初始化日志文件失败(仅输出到控制台): %v", logErr)
		closeLogs = func() {}
	}
	defer func() {
		slog.Info("app: 退出")
		closeLogs()
	}()
	slog.Info("app: 启动", "version", appVersion, "dataDir", st.DataDir(), "logDir", logsDir)

	application := app.New(st, crypto.NewManager())

	// Create application with options
	err = wails.Run(&options.App{
		Title:     "TermLink",
		Width:     1400,
		Height:    900,
		MinWidth:  1024,
		MinHeight: 700,
		Frameless: true,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 11, G: 15, B: 20, A: 255},
		// 系统文件拖放: 默认关闭, 开启后才能拿到拖入文件的真实本地路径(SFTP 上传用)。
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true},
		OnStartup:   application.Startup,
		OnShutdown:  func(_ context.Context) { application.ShutdownExternalEdits() },
		Bind: []interface{}{
			application,
		},
	})

	if err != nil {
		slog.Error("app: Wails 运行失败", "err", err)
	}
}

// isEditorWindow 判断当前进程是否为"独立编辑窗口"子进程。
func isEditorWindow() bool {
	for _, arg := range os.Args[1:] {
		if arg == "--editor-window" {
			return true
		}
	}
	return os.Getenv("TL_EDITOR_MODE") == "1"
}

// runEditorWindow 启动独立编辑窗口(阻塞至窗口关闭)。
// 日志写入主窗口同一数据目录下的 logs, 便于统一排查。
func runEditorWindow() {
	// 移除自定义参数, 避免 Wails dev 模式解析命令行时把未知参数当作错误输出 usage。
	os.Args = filterEditorArgs(os.Args)

	dataDir, err := store.ResolveDataDir(store.Options{})
	if err != nil {
		log.Printf("解析数据目录失败(仅输出到控制台): %v", err)
	}
	var logsDir string
	closeLogs := func() {}
	if dataDir != "" {
		logsDir = filepath.Join(dataDir, "logs")
		if c, logErr := logx.Setup(logx.Options{Dir: logsDir}); logErr != nil {
			log.Printf("初始化日志文件失败(仅输出到控制台): %v", logErr)
		} else {
			closeLogs = c
		}
	}
	defer func() {
		slog.Info("editorwin: 退出")
		closeLogs()
	}()
	slog.Info("editorwin: 启动", "version", appVersion, "dataDir", dataDir, "logDir", logsDir)

	if err := editorwin.Run(assets); err != nil {
		slog.Error("editorwin: Wails 运行失败", "err", err)
	}
}

// filterEditorArgs 过滤独立编辑窗口自定义参数。
func filterEditorArgs(in []string) []string {
	out := make([]string, 0, len(in))
	for i, a := range in {
		if i == 0 || a != "--editor-window" {
			out = append(out, a)
		}
	}
	return out
}
