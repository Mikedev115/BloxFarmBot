package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

// The UI is plain HTML/CSS/JS served straight from this folder — no Node, no bundler, no build step.
//
//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	err := wails.Run(&options.App{
		Title:            "BloxFarmBot",
		Width:            1240,
		Height:           800,
		MinWidth:         1020,
		MinHeight:        660,
		BackgroundColour: &options.RGBA{R: 10, G: 20, B: 18, A: 255}, // #0A1412
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		OnBeforeClose:    app.beforeClose,
		Bind:             []interface{}{app},
		// two copies would fight over the mouse
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "c8a4f6e2-bloxfarmbot-single-instance"},
		Windows: &windows.Options{
			// The page paints its own "Midnight Fern" scene, so the window itself stays opaque and dark.
			Theme: windows.Dark,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
