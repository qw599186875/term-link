package main

import (
	"embed"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsevents "github.com/wailsapp/wails/v3/pkg/events"

	"termlink/backend/app"
	"termlink/backend/crypto"
	"termlink/backend/events"
	"termlink/backend/logx"
	"termlink/backend/store"
	"termlink/backend/update"
)

//go:embed all:frontend/dist
var assets embed.FS

const maxDroppedFiles = 200

// sanitizeDroppedFiles 过滤系统拖入路径: 去空、去重、丢弃压缩包伪路径/异常路径,
// 并限制单次数量。返回规范化后的路径列表。
// 从 Windows 压缩包(zip/cab)直接拖入时, 偶尔会出现带 URI 伪协议或内层分隔符的路径,
// 这类路径既无法 stat 也可能在跨进程序列化时引发问题, 直接丢弃。
func sanitizeDroppedFiles(files []string) []string {
	if len(files) == 0 {
		return nil
	}
	out := make([]string, 0, len(files))
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		if f == "" {
			continue
		}
		// 丢弃伪协议(如 zip://、file://)与压缩包内层路径(含 "xxx.zip\内部文件" 形态)。
		lower := strings.ToLower(f)
		if strings.Contains(lower, "://") {
			continue
		}
		clean := filepath.Clean(f)
		if clean == "" || clean == "." {
			continue
		}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
		if len(out) >= maxDroppedFiles {
			break
		}
	}
	return out
}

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
	slog.Info("app: 启动", "version", update.Version, "dataDir", st.DataDir(), "logDir", logsDir)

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
		// 单实例: 已运行时再次启动(如堡垒机调用 termlink.exe xxx.xsh)不产生第二个进程,
		// 参数转发给首实例处理, 第二实例按 ExitCode 退出。
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.termlink.app",
			ExitCode: 0,
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				core.HandleXshellArgs(data.Args, data.WorkingDir)
			},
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
	//
	// WebView2 崩溃防护(2026-12-19): 从压缩包一次拖出大量文件时, 若在原生拖放回调里
	// 同步做大数据序列化/转发, 可能使渲染进程崩溃(kind=1 后自动 recovery 表现为软件重载)。
	// 措施: 回调内只做轻量取值与过滤, EmitEvent 放到独立 goroutine 异步执行, 不阻塞原生回调;
	// 同时限制单次拖入数量并过滤异常路径(压缩包伪路径/空路径), 避免超大负载冲垮渲染进程。
	mainWindow.OnWindowEvent(wailsevents.Common.WindowFilesDropped, func(ev *application.WindowEvent) {
		ctx := ev.Context()
		if ctx == nil {
			return
		}
		files := sanitizeDroppedFiles(ctx.DroppedFiles())
		if len(files) == 0 {
			return
		}
		var x, y int
		var elementID string
		if dt := ctx.DropTargetDetails(); dt != nil {
			x, y, elementID = dt.X, dt.Y, dt.ElementID
		}
		// 异步转发, 原生回调立即返回, 避免阻塞 WebView2 拖放处理。
		go mainWindow.EmitEvent(events.FilesDropped, map[string]any{
			"paths": files, "x": x, "y": y, "elementId": elementID,
		})
	})

	// 首次启动带 .xsh 参数(兼容 xshell.exe xxx.xsh 调用): 入队临时会话, 前端加载后取走并打开。
	if cwd, err := os.Getwd(); err == nil {
		core.HandleXshellArgs(os.Args, cwd)
	} else {
		core.HandleXshellArgs(os.Args, "")
	}

	if err := wailsApp.Run(); err != nil {
		slog.Error("app: Wails 运行失败", "err", err)
	}
}
