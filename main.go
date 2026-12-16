package main

import (
	"embed"
	"log"
	"log/slog"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsevents "github.com/wailsapp/wails/v3/pkg/events"

	"termlink/backend/app"
	"termlink/backend/crypto"
	"termlink/backend/events"
	"termlink/backend/logx"
	"termlink/backend/store"
)

//go:embed all:frontend/dist
var assets embed.FS

// appVersion 与前端「关于」保持一致, 仅用于日志标识。
const appVersion = "0.1.0-dev"

func main() {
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

	core := app.New(st, crypto.NewManager())

	// Wails v3 单进程多窗口: 主窗口与编辑窗口由同一进程创建, 所有窗口共享后端服务。
	wailsApp := application.New(application.Options{
		Name: "TermLink",
		Services: []application.Service{
			application.NewService(core),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		OnShutdown: func() {
			core.ShutdownExternalEdits()
			core.ShutdownDataServices()
		},
	})

	// 主窗口: 无边框、可拖入系统文件(上传用)。
	mainWindow := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "TermLink",
		Width:            1400,
		Height:           900,
		MinWidth:         1024,
		MinHeight:        700,
		Frameless:        true,
		BackgroundColour: application.NewRGB(11, 15, 20),
		EnableFileDrop:   true,
		URL:              "/",
	})

	// 主窗口关闭(含系统 Alt+F4 / 关闭按钮)即退出整个应用, 同进程内的编辑窗口随之关闭。
	mainWindow.RegisterHook(wailsevents.Common.WindowClosing, func(_ *application.WindowEvent) {
		go wailsApp.Quit()
	})

	// 系统文件拖入: v3 需要在元素上声明 data-file-drop-target, 落点信息由窗口事件带回,
	// 这里转发为前端事件, 由 useNativeFileDrop 按落点定位到具体 SFTP 面板。
	mainWindow.OnWindowEvent(wailsevents.Common.WindowFilesDropped, func(ev *application.WindowEvent) {
		ctx := ev.Context()
		if ctx == nil {
			return
		}
		files := ctx.DroppedFiles()
		if len(files) == 0 {
			return
		}
		payload := map[string]any{"paths": files}
		if dt := ctx.DropTargetDetails(); dt != nil {
			payload["x"] = dt.X
			payload["y"] = dt.Y
			payload["elementId"] = dt.ElementID
		}
		mainWindow.EmitEvent(events.FilesDropped, payload)
	})

	if err := wailsApp.Run(); err != nil {
		slog.Error("app: Wails 运行失败", "err", err)
	}
}
