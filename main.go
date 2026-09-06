package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"termlink/backend/app"
	"termlink/backend/crypto"
	"termlink/backend/store"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	st, err := store.Open(store.Options{})
	if err != nil {
		log.Fatalf("初始化数据存储失败: %v", err)
	}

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
		OnStartup:        application.Startup,
		Bind: []interface{}{
			application,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}
