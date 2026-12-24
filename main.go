package main

import (
	"embed"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func parseStartupArgs(args []string) StartupMode {
	mode := StartupMode{}
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		low := strings.ToLower(a)
		switch {
		case low == "--nolaunch" || low == "-nolaunch":
			mode.NoLaunch = true
		case (low == "--switch" || low == "-switch") && i+1 < len(args):
			v := strings.ToLower(strings.TrimSpace(args[i+1]))
			if v == "cn" {
				mode.Region = "CN"
			} else if v == "global" {
				mode.Region = "Global"
			}
			i++
		case strings.HasPrefix(low, "--switch="):
			v := strings.ToLower(strings.TrimSpace(strings.SplitN(a, "=", 2)[1]))
			if v == "cn" {
				mode.Region = "CN"
			} else if v == "global" {
				mode.Region = "Global"
			}
		case (low == "--switch-account" || low == "--account" || low == "-account") && i+1 < len(args):
			mode.Account = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(low, "--switch-account=") || strings.HasPrefix(low, "--account="):
			mode.Account = strings.TrimSpace(strings.SplitN(a, "=", 2)[1])
		case (low == "--region" || low == "-region" || low == "-r") && i+1 < len(args):
			mode.RegionCode = strings.ToUpper(strings.TrimSpace(args[i+1]))
			i++
		case strings.HasPrefix(low, "--region="):
			mode.RegionCode = strings.ToUpper(strings.TrimSpace(strings.SplitN(a, "=", 2)[1]))
		}
	}
	return mode
}

func main() {
	startupMode := parseStartupArgs(os.Args[1:])
	app := NewApp(startupMode)

	width, height := 1060, 760
	if startupMode.Region != "" || startupMode.Account != "" {
		width, height = 780, 520
	}

	err := wails.Run(&options.App{
		Title:     "守望先锋双服 ReFS & 多账号管理器",
		Width:     width,
		Height:    height,
		MinWidth:  760,
		MinHeight: 500,
		BackgroundColour: &options.RGBA{R: 15, G: 20, B: 28, A: 255},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			Theme:                windows.Dark,
		},
	})
	if err != nil {
		os.Exit(1)
	}
}
