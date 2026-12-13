package main

import (
	"context"
	"embed"
	"log"
	"log/slog"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"termlink/backend/app"
	"termlink/backend/crypto"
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
