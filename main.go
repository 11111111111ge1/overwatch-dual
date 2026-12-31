package main

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/refs"
	"overwatch-dual-gui/internal/updater"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

// ConfirmUpdateReady runs only after the frontend has loaded its initial state.
func (a *App) ConfirmUpdateReady() error {
	if err := updater.ConfirmUpdateReady(); err != nil {
		a.emitLog("err", "无法确认更新已启动："+err.Error())
		return err
	}
	return nil
}

func parseAutoMountArgs(args []string) (autoMount bool, configPath string) {
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		low := strings.ToLower(a)
		switch {
		case low == "--auto-mount" || low == "-auto-mount":
			autoMount = true
		case (low == "--config" || low == "-config") && i+1 < len(args):
			configPath = strings.Trim(strings.TrimSpace(args[i+1]), `"`)
			i++
		case strings.HasPrefix(low, "--config=") || strings.HasPrefix(low, "-config="):
			configPath = strings.Trim(strings.TrimSpace(strings.SplitN(a, "=", 2)[1]), `"`)
		}
	}
	return autoMount, configPath
}

func runAutoMountMode(configPath string) int {
	if strings.TrimSpace(configPath) == "" {
		configPath = config.DefaultConfigPath()
	}
	logPath := filepath.Join(filepath.Dir(configPath), "auto-mount.log")
	logLine := func(level, msg string) {
		_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), level, privateLogText(msg))
			f.Close()
		}
	}

	logLine("info", "开始执行开机自动挂载（config="+configPath+"）")
	cfg, err := config.LoadFromPath(configPath)
	if err != nil {
		logLine("err", "加载配置失败："+err.Error())
		return 1
	}
	mode := refs.DetectedStorageMode(cfg)
	if mode == "" {
		logLine("info", "未检测到已部署的 VHDX 文件，跳过挂载。")
		return 0
	}
	if _, err := refs.AssertActiveVolume(cfg, mode); err == nil {
		logLine("ok", "目标 VHDX 文件夹已处于挂载状态，无需重复挂载："+cfg.EffectiveMountDir())
		return 0
	}
	if err := refs.MountVHDX(cfg, func(m string) { logLine("info", m) }); err != nil {
		logLine("err", "开机自动挂载失败："+err.Error())
		return 1
	}
	logLine("ok", "开机自动挂载完成："+cfg.EffectiveMountDir())
	return 0
}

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
	if autoMount, cfgPath := parseAutoMountArgs(os.Args[1:]); autoMount {
		os.Exit(runAutoMountMode(cfgPath))
	}

	startupMode := parseStartupArgs(os.Args[1:])
	app := NewApp(startupMode)

	width, height := 500, 760
	if startupMode.Region != "" || startupMode.Account != "" {
		width, height = 460, 500
	}

	err := wails.Run(&options.App{
		Title:            "守望先锋双服 ReFS & 多账号管理器",
		Width:            width,
		Height:           height,
		MinWidth:         420,
		MinHeight:        560,
		BackgroundColour: &options.RGBA{R: 21, G: 23, B: 30, A: 255},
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
