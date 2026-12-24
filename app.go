package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"overwatch-dual-gui/internal/battlenet"
	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/refs"
	"overwatch-dual-gui/internal/winapi"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type App struct {
	ctx           context.Context
	mu            sync.Mutex
	busy          bool
	cfg           config.Config
	cfgPath       string
	startupMode   StartupMode
	waitLoginStop chan struct{}
	watcherStop   chan struct{}
	watcherOnce   sync.Once
}

var (
	gameProcessNames = []string{"Overwatch.exe", "NeacLoader.exe"}

	listMatchingProcessesFn  = winapi.ListMatchingProcesses
	getProcessCreationTimeFn = winapi.GetProcessCreationTime
	forceKillProcessesFn     = winapi.ForceKillProcesses
	eventsEmitFn             = runtime.EventsEmit
	windowUnminimiseFn       = runtime.WindowUnminimise
	windowShowFn             = runtime.WindowShow
	neacStallThreshold       = 30 * time.Second
	neacPollInterval         = 2 * time.Second
	neacInitialDelay         = 1500 * time.Millisecond
)

type GameProcessStatus struct {
	OverwatchRunning  bool     `json:"overwatchRunning"`
	NeacLoaderRunning bool     `json:"neacLoaderRunning"`
	Processes         []string `json:"processes"`
}

type StartupMode struct {
	Region     string `json:"region"`     // "CN" | "Global"
	Account    string `json:"account"`    // specific account for --switch-account
	RegionCode string `json:"regionCode"` // "CN"|"TW"|"KR"|"US"|"EU"
	NoLaunch   bool   `json:"noLaunch"`
}

type AccountView struct {
	Account               string `json:"account"`
	Region                string `json:"region"`
	GameVersion           string `json:"gameVersion"` // "CN" | "Global"
	Note                  string `json:"note"`
	IsCurrent             bool   `json:"isCurrent"`
	IsDefaultForRegion    bool   `json:"isDefaultForRegion"`
	InBattleNetSavedList  bool   `json:"inBattleNetSavedList"`
	HasSnapshot           bool   `json:"hasSnapshot"`
	SnapshotValueCount    int    `json:"snapshotValueCount"`
	SnapshotUpdatedUtc    string `json:"snapshotUpdatedUtc"`
}

type SystemStatus struct {
	ConfigPath       string                      `json:"configPath"`
	VHDXExists       bool                        `json:"vhdxExists"`
	VHDXSizeBytes    int64                       `json:"vhdxSizeBytes"`
	Volume           winapi.VolumeInfo           `json:"volume"`
	ActiveFolder     refs.FolderStatus           `json:"activeFolder"`
	CNFolder         refs.FolderStatus           `json:"cnFolder"`
	GlobalFolder     refs.FolderStatus           `json:"globalFolder"`
	ActiveMode       string                      `json:"activeMode"` // "CN" | "Global" | "Unknown"
	ProductDB        refs.ProductDBStatus        `json:"productDB"`
	BattleNetConfig  battlenet.ConfigState       `json:"battleNetConfig"`
	UnifiedAuthCount int                         `json:"unifiedAuthCount"`
	UnifiedAuthNames []string                    `json:"unifiedAuthNames"`
	RunningProcesses []winapi.ProcessInfo        `json:"runningProcesses"`
	Accounts         []AccountView               `json:"accounts"`
	Snapshots        []battlenet.SnapshotSummary `json:"snapshots"`
	SnapshotRoot     string                      `json:"snapshotRoot"`
	SeasonDedup      refs.SeasonDedupStatus      `json:"seasonDedup"`
	Busy             bool                        `json:"busy"`
}

type ActionResult struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func NewApp(startupMode StartupMode) *App {
	cfg, cfgPath, _ := config.Load()
	return &App{
		cfg:         cfg,
		cfgPath:     cfgPath,
		startupMode: startupMode,
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.watcherStop = make(chan struct{})
	go a.watchNeacLoaderLoop(a.watcherStop)
}

func (a *App) shutdown(ctx context.Context) {
	a.watcherOnce.Do(func() {
		if a.watcherStop != nil {
			close(a.watcherStop)
		}
	})
}

// watchNeacLoaderLoop polls every 2s for NeacLoader.exe running without Overwatch.exe.
// If NeacLoader.exe stays running for >= 30s without Overwatch.exe starting, it alerts the UI.
func (a *App) watchNeacLoaderLoop(stopCh <-chan struct{}) {
	stallThreshold := neacStallThreshold
	ticker := time.NewTicker(neacPollInterval)
	defer ticker.Stop()

	var (
		neacStartedAt time.Time
		prompted      bool
		trackedPIDs   map[uint32]bool
	)

	checkOnce := func() {
		procs, err := listMatchingProcessesFn(gameProcessNames)
		if err != nil {
			return
		}
		var (
			owRunning bool
			neacPIDs  []uint32
		)
		for _, p := range procs {
			if strings.EqualFold(p.Name, "Overwatch.exe") {
				owRunning = true
			} else if strings.EqualFold(p.Name, "NeacLoader.exe") {
				neacPIDs = append(neacPIDs, p.PID)
			}
		}

		if owRunning || len(neacPIDs) == 0 {
			if prompted && a.ctx != nil {
				eventsEmitFn(a.ctx, "app:game-launch-stalled-cleared", map[string]any{
					"overwatchRunning": owRunning,
				})
			}
			neacStartedAt = time.Time{}
			prompted = false
			trackedPIDs = nil
			return
		}

		// NeacLoader.exe is running and Overwatch.exe is not.
		// Check if any currently running PID was already tracked; if not, treat as a fresh launch attempt.
		hasOverlap := false
		for _, pid := range neacPIDs {
			if trackedPIDs[pid] {
				hasOverlap = true
				break
			}
		}
		if neacStartedAt.IsZero() || !hasOverlap {
			earliest := time.Now()
			for _, pid := range neacPIDs {
				if ct, err := getProcessCreationTimeFn(pid); err == nil && !ct.IsZero() && ct.Before(earliest) {
					earliest = ct
				}
			}
			neacStartedAt = earliest
			prompted = false
			trackedPIDs = make(map[uint32]bool, len(neacPIDs))
		}
		for _, pid := range neacPIDs {
			trackedPIDs[pid] = true
		}

		elapsed := time.Since(neacStartedAt)
		if !prompted && elapsed >= stallThreshold {
			prompted = true
			sec := int(elapsed.Seconds())
			a.emitLog("info", fmt.Sprintf("检测到 NeacLoader.exe 已运行 %d 秒但 Overwatch.exe 仍未启动，弹出强制关闭提示。", sec))
			if a.ctx != nil {
				windowUnminimiseFn(a.ctx)
				windowShowFn(a.ctx)
				eventsEmitFn(a.ctx, "app:game-launch-stalled", map[string]any{
					"elapsedSeconds": sec,
					"pids":           neacPIDs,
				})
			}
		}
	}

	// Run one check shortly after startup in case NeacLoader.exe was already stuck.
	select {
	case <-stopCh:
		return
	case <-time.After(neacInitialDelay):
		checkOnce()
	}

	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			checkOnce()
		}
	}
}

// GetGameProcessStatus returns live status of Overwatch.exe and NeacLoader.exe.
func (a *App) GetGameProcessStatus() GameProcessStatus {
	procs, _ := listMatchingProcessesFn(gameProcessNames)
	st := GameProcessStatus{Processes: []string{}}
	seen := map[string]bool{}
	for _, p := range procs {
		if strings.EqualFold(p.Name, "Overwatch.exe") {
			st.OverwatchRunning = true
		} else if strings.EqualFold(p.Name, "NeacLoader.exe") {
			st.NeacLoaderRunning = true
		}
		if !seen[p.Name] {
			seen[p.Name] = true
			st.Processes = append(st.Processes, p.Name)
		}
	}
	return st
}

// ForceKillGame forcefully terminates Overwatch.exe and NeacLoader.exe (with UAC fallback if elevated).
func (a *App) ForceKillGame() ActionResult {
	a.emitLog("info", "正在强制关闭游戏与 NeacLoader.exe 进程…")
	killed, stillAlive, err := forceKillProcessesFn(gameProcessNames, func(m string) {
		a.emitLog("info", m)
	})
	if len(killed) == 0 && len(stillAlive) == 0 && err == nil {
		msg := "当前未检测到运行中的游戏（Overwatch.exe）或 NeacLoader.exe 进程"
		a.emitLog("info", msg)
		return ActionResult{Success: true, Message: msg}
	}
	if len(stillAlive) > 0 {
		msg := fmt.Sprintf("部分进程未能结束（%s）", strings.Join(stillAlive, ", "))
		if err != nil {
			msg += "：" + err.Error()
		}
		a.emitLog("err", msg)
		return ActionResult{Success: false, Message: msg}
	}
	if a.ctx != nil {
		eventsEmitFn(a.ctx, "app:game-launch-stalled-cleared", map[string]any{"killed": killed})
	}
	msg := "已强制关闭：" + strings.Join(killed, ", ")
	a.emitLog("ok", msg)
	return ActionResult{Success: true, Message: msg}
}

func (a *App) emitLog(level, msg string) {
	ts := time.Now().Format("15:04:05")
	// Also append to local log file (never logs raw tokens)
	if logDir := filepath.Dir(a.cfgPath); logDir != "" {
		_ = os.MkdirAll(logDir, 0o755)
		if f, err := os.OpenFile(filepath.Join(logDir, "app.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), level, msg)
			f.Close()
		}
	}
	if a.ctx == nil {
		return
	}
	eventsEmitFn(a.ctx, "app:log", map[string]string{
		"time":  ts,
		"level": level,
		"text":  msg,
	})
}

func (a *App) beginOp() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy {
		return fmt.Errorf("已有任务正在执行，请等待完成")
	}
	a.busy = true
	return nil
}

func (a *App) endOp() {
	a.mu.Lock()
	a.busy = false
	a.mu.Unlock()
}

func (a *App) GetStartupMode() StartupMode {
	return a.startupMode
}

func (a *App) Quit() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

func (a *App) GetConfig() config.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func (a *App) SaveConfig(cfg config.Config) ActionResult {
	if err := config.Save(cfg); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.mu.Lock()
	a.cfg = cfg
	a.mu.Unlock()
	a.emitLog("ok", "设置已保存到 "+a.cfgPath)
	return ActionResult{Success: true, Message: "设置已保存"}
}

func (a *App) GetStatus() SystemStatus {
	a.mu.Lock()
	cfg := a.cfg
	busy := a.busy
	cfgPath := a.cfgPath
	a.mu.Unlock()

	st := SystemStatus{
		ConfigPath:   cfgPath,
		Volume:       winapi.GetVolumeInfo(cfg.DriveRoot()),
		ProductDB:    refs.CheckProductDB(cfg.ActiveDir()),
		SnapshotRoot: cfg.EffectiveSnapshotRoot(),
		Busy:         busy,
		ActiveMode:   "Unknown",
	}
	if fi, err := os.Stat(cfg.VHDXPath()); err == nil && !fi.IsDir() {
		st.VHDXExists = true
		st.VHDXSizeBytes = fi.Size()
	}
	if st.Volume.Ready {
		st.ActiveFolder = refs.ReadBuildInfo(cfg.ActiveDir())
		st.CNFolder = refs.ReadBuildInfo(cfg.CNDir())
		st.GlobalFolder = refs.ReadBuildInfo(cfg.GlobalDir())
		if st.ActiveFolder.Exists && st.ActiveFolder.Error == "" {
			if st.ActiveFolder.Branch == cfg.CNBranch {
				st.ActiveMode = "CN"
			} else if st.ActiveFolder.Branch == cfg.GlobalBranch {
				st.ActiveMode = "Global"
			}
		}
	}
	st.BattleNetConfig = battlenet.ReadConfigState(cfg.EffectiveBattleNetConfigPath())
	st.UnifiedAuthCount, st.UnifiedAuthNames = battlenet.CountLiveUnifiedAuthValues()
	procs, _ := winapi.ListMatchingProcesses([]string{"Overwatch.exe", "NeacLoader.exe", "Battle.net.exe", "Battle.net Launcher.exe", "Agent.exe"})
	if procs == nil {
		procs = []winapi.ProcessInfo{}
	}
	st.RunningProcesses = procs
	st.Snapshots = battlenet.ListSnapshots(cfg.EffectiveSnapshotRoot())

	// Build rich multi-account view
	snapMap := map[string]battlenet.SnapshotSummary{}
	for _, s := range st.Snapshots {
		snapMap[strings.ToLower(s.Account)+"::"+strings.ToUpper(s.Region)] = s
	}
	savedSet := map[string]bool{}
	for _, acc := range st.BattleNetConfig.SavedAccounts {
		savedSet[strings.ToLower(acc)] = true
	}

	book := battlenet.LoadAccountBook(cfg.EffectiveBattleNetConfigPath(), cfg.CNAccount, cfg.GlobalAccount, cfg.GlobalRegion)
	views := make([]AccountView, 0, len(book))
	for _, e := range book {
		key := strings.ToLower(e.Account) + "::" + strings.ToUpper(e.Region)
		snap, hasSnap := snapMap[key]
		gv := battlenet.GameVersionForRegion(e.Region)
		isDefault := (gv == "CN" && strings.EqualFold(cfg.CNAccount, e.Account)) ||
			(gv == "Global" && strings.EqualFold(cfg.GlobalAccount, e.Account) && strings.EqualFold(cfg.GlobalRegion, e.Region))
		views = append(views, AccountView{
			Account:              e.Account,
			Region:               e.Region,
			GameVersion:          gv,
			Note:                 e.Note,
			IsCurrent:            strings.EqualFold(st.BattleNetConfig.CurrentAccount, e.Account) && strings.EqualFold(st.BattleNetConfig.SelectedRegion, e.Region),
			IsDefaultForRegion:   isDefault,
			InBattleNetSavedList: savedSet[strings.ToLower(e.Account)],
			HasSnapshot:          hasSnap,
			SnapshotValueCount:   snap.UnifiedAuthValueCount,
			SnapshotUpdatedUtc:   snap.UpdatedUtc,
		})
	}
	st.Accounts = views
	st.SeasonDedup = refs.CheckSeasonDedup(cfg)
	return st
}

// SetDebugMode updates debugMode in config.json immediately.
func (a *App) SetDebugMode(enabled bool) ActionResult {
	cfg := a.GetConfig()
	cfg.DebugMode = enabled
	return a.SaveConfig(cfg)
}

// DeduplicateSeasonFiles scans CN & Global folders on ReFS, hashes matching-size files,
// re-clones identical files via CopyFileW + atomic Replace, and persists LastDedupSeason.
func (a *App) DeduplicateSeasonFiles() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	cfg := a.GetConfig()
	res, err := refs.DeduplicateIdenticalFiles(cfg, func(m string) { a.emitLog("info", m) })
	if err != nil {
		a.emitLog("err", "块克隆去重失败："+err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	if res.Season != "" {
		cfg.LastDedupSeason = res.Season
		cfg.LastDedupTime = time.Now().UTC().Format(time.RFC3339)
		cfg.LastDedupBytes = res.DeduplicatedBytes
		_ = config.Save(cfg)
		a.mu.Lock()
		a.cfg = cfg
		a.mu.Unlock()
	}
	msg := fmt.Sprintf("去重完成：重新块克隆 %d 个完全相同文件（%.2f GiB），已记录赛季 %s",
		res.IdenticalFiles, float64(res.DeduplicatedBytes)/(1024*1024*1024), res.Season)
	a.emitLog("ok", msg)
	return ActionResult{Success: true, Message: msg}
}

// AddAccount adds an (account, regionCode) entry to the multi-account book.
func (a *App) AddAccount(account, regionCode, note string) ActionResult {
	cfg := a.GetConfig()
	book := battlenet.LoadAccountBook(cfg.EffectiveBattleNetConfigPath(), cfg.CNAccount, cfg.GlobalAccount, cfg.GlobalRegion)
	_, added, err := battlenet.AddAccountEntry(book, account, regionCode, note)
	if err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	if !added {
		return ActionResult{Success: true, Message: fmt.Sprintf("%s [%s] 已在账号本中", account, strings.ToUpper(regionCode))}
	}
	msg := fmt.Sprintf("已添加账号：%s [%s]", strings.TrimSpace(account), strings.ToUpper(strings.TrimSpace(regionCode)))
	a.emitLog("ok", msg)
	return ActionResult{Success: true, Message: msg}
}

// RemoveAccount removes an (account, regionCode) entry from the multi-account book (and optionally its snapshot).
func (a *App) RemoveAccount(account, regionCode string, deleteSnapshot bool) ActionResult {
	cfg := a.GetConfig()
	book := battlenet.LoadAccountBook(cfg.EffectiveBattleNetConfigPath(), cfg.CNAccount, cfg.GlobalAccount, cfg.GlobalRegion)
	_, removed, err := battlenet.RemoveAccountEntry(book, account, regionCode)
	if err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	if deleteSnapshot {
		_ = battlenet.RemoveSnapshot(cfg.EffectiveSnapshotRoot(), account, regionCode)
	}
	if !removed {
		return ActionResult{Success: true, Message: "该账号不在本地账号本中"}
	}
	msg := fmt.Sprintf("已移除账号：%s [%s]", account, strings.ToUpper(regionCode))
	a.emitLog("info", msg)
	return ActionResult{Success: true, Message: msg}
}

// SetDefaultAccount sets a specific account as the default quick-switch account for CN or Global shortcuts.
func (a *App) SetDefaultAccount(account, regionCode string) ActionResult {
	cfg := a.GetConfig()
	reg, err := battlenet.NormalizeRegion(regionCode)
	if err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	cfg.EnableAccountSwitch = true
	if reg == "CN" {
		cfg.CNAccount = strings.TrimSpace(account)
		cfg.CNRegion = "CN"
	} else {
		cfg.GlobalAccount = strings.TrimSpace(account)
		cfg.GlobalRegion = reg
	}
	return a.SaveConfig(cfg)
}

// SwitchRegion switches CN or Global using the default account for that version.
func (a *App) SwitchRegion(region string, noLaunch bool) ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	cfg := a.GetConfig()
	a.emitLog("info", fmt.Sprintf("开始切换到 %s 默认账号（不启动战网=%v）…", region, noLaunch))
	err := refs.SwitchRegion(cfg, region, noLaunch, func(m string) {
		a.emitLog("info", m)
	})
	if err != nil {
		a.emitLog("err", "切换失败："+err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("ok", fmt.Sprintf("切换 %s 完成！", region))
	return ActionResult{Success: true, Message: fmt.Sprintf("已成功切换到 %s", region)}
}

// SwitchAccount switches to ANY specific (account, regionCode) across CN/TW/KR/US/EU.
func (a *App) SwitchAccount(account, regionCode string, noLaunch bool) ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	cfg := a.GetConfig()
	normReg, err := battlenet.NormalizeRegion(regionCode)
	if err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("info", fmt.Sprintf("开始切换到账号 %s [%s]（对应 ReFS %s）…", account, normReg, battlenet.GameVersionForRegion(normReg)))
	err = refs.SwitchAccount(cfg, account, normReg, noLaunch, func(m string) {
		a.emitLog("info", m)
	})
	if err != nil {
		a.emitLog("err", "切换失败："+err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	// Ensure switched account is recorded in account book
	book := battlenet.LoadAccountBook(cfg.EffectiveBattleNetConfigPath(), cfg.CNAccount, cfg.GlobalAccount, cfg.GlobalRegion)
	_, _, _ = battlenet.AddAccountEntry(book, account, normReg, "")
	a.emitLog("ok", fmt.Sprintf("已切换到 %s [%s]！", account, normReg))
	return ActionResult{Success: true, Message: fmt.Sprintf("已切换到 %s [%s]", account, normReg)}
}

// SaveCurrentSnapshot detects the currently logged-in (account, region) from Battle.net.config,
// closes Battle.net gracefully, waits for Agent, and saves/refreshes its UnifiedAuth snapshot.
func (a *App) SaveCurrentSnapshot() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	cfg := a.GetConfig()
	if err := winapi.WaitUntilIdle(true, 45*time.Second, func(m string) { a.emitLog("info", m) }); err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	cur := battlenet.ReadConfigState(cfg.EffectiveBattleNetConfigPath())
	if !cur.Exists || cur.CurrentAccount == "" {
		return ActionResult{Success: false, Message: "未能从 Battle.net.config 读取到当前登录账号"}
	}
	info, err := battlenet.SaveSnapshot(cfg.EffectiveSnapshotRoot(), cfg.EffectiveBattleNetConfigPath(), cur.CurrentAccount, cur.SelectedRegion)
	if err != nil {
		a.emitLog("err", "保存当前快照失败："+err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	book := battlenet.LoadAccountBook(cfg.EffectiveBattleNetConfigPath(), cfg.CNAccount, cfg.GlobalAccount, cfg.GlobalRegion)
	_, _, _ = battlenet.AddAccountEntry(book, cur.CurrentAccount, cur.SelectedRegion, "")
	msg := fmt.Sprintf("已更新当前快照：%s [%s]（%d 个 UnifiedAuth 凭证）", info.Account, info.Region, info.UnifiedAuthValueCount)
	a.emitLog("ok", msg)
	return ActionResult{Success: true, Message: msg}
}

// SaveAccountSnapshot saves/refreshes snapshot for an explicit (account, regionCode).
func (a *App) SaveAccountSnapshot(account, regionCode string, autoClose bool) ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	cfg := a.GetConfig()
	normReg, err := battlenet.NormalizeRegion(regionCode)
	if err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	if autoClose {
		if err := winapi.WaitUntilIdle(true, 45*time.Second, func(m string) { a.emitLog("info", m) }); err != nil {
			a.emitLog("err", err.Error())
			return ActionResult{Success: false, Message: err.Error()}
		}
	} else {
		if err := winapi.WaitUntilIdle(false, 2*time.Second, func(m string) { a.emitLog("info", m) }); err != nil {
			a.emitLog("err", err.Error())
			return ActionResult{Success: false, Message: err.Error()}
		}
	}
	info, err := battlenet.SaveSnapshot(cfg.EffectiveSnapshotRoot(), cfg.EffectiveBattleNetConfigPath(), account, normReg)
	if err != nil {
		a.emitLog("err", "保存快照失败："+err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	msg := fmt.Sprintf("已保存快照：%s [%s]（%d 个 UnifiedAuth 凭证）", info.Account, info.Region, info.UnifiedAuthValueCount)
	a.emitLog("ok", msg)
	return ActionResult{Success: true, Message: msg}
}

// LaunchAndWaitForLogin launches Battle.net for a chosen region (after aligning ReFS folder)
// and polls Battle.net.config SavedAccountNames every 800ms for up to 3 minutes to auto-detect a new login.
func (a *App) LaunchAndWaitForLogin(regionCode string) ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	cfg := a.GetConfig()
	normReg, err := battlenet.NormalizeRegion(regionCode)
	if err != nil {
		a.endOp()
		return ActionResult{Success: false, Message: err.Error()}
	}

	bnetCfgPath := cfg.EffectiveBattleNetConfigPath()
	before := battlenet.ReadConfigState(bnetCfgPath)
	baseline := map[string]bool{}
	for _, acc := range before.SavedAccounts {
		baseline[strings.ToLower(acc)] = true
	}

	a.emitLog("info", fmt.Sprintf("准备以 [%s] 启动战网以登录新账号（请务必勾选“记住密码”）…", normReg))
	if err := refs.LaunchForNewLogin(cfg, normReg, func(m string) { a.emitLog("info", m) }); err != nil {
		a.endOp()
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}

	stopCh := make(chan struct{})
	a.mu.Lock()
	a.waitLoginStop = stopCh
	a.mu.Unlock()

	go func() {
		defer a.endOp()
		defer func() {
			a.mu.Lock()
			a.waitLoginStop = nil
			a.mu.Unlock()
		}()
		deadline := time.Now().Add(3 * time.Minute)
		ticker := time.NewTicker(800 * time.Millisecond)
		defer ticker.Stop()
		for time.Now().Before(deadline) {
			select {
			case <-stopCh:
				a.emitLog("info", "已取消新账号登录监听。")
				if a.ctx != nil {
					runtime.EventsEmit(a.ctx, "app:login-wait-done", map[string]any{"found": false, "cancelled": true})
				}
				return
			case <-ticker.C:
				cur := battlenet.ReadConfigState(bnetCfgPath)
				for _, acc := range cur.SavedAccounts {
					if !baseline[strings.ToLower(acc)] {
						book := battlenet.LoadAccountBook(bnetCfgPath, cfg.CNAccount, cfg.GlobalAccount, cfg.GlobalRegion)
						_, _, _ = battlenet.AddAccountEntry(book, acc, normReg, "")
						a.emitLog("ok", fmt.Sprintf("检测到新登录账号 %s，已自动加入 [%s] 账号本！", acc, normReg))
						if a.ctx != nil {
							runtime.EventsEmit(a.ctx, "app:login-wait-done", map[string]any{"found": true, "account": acc, "region": normReg})
						}
						return
					}
				}
			}
		}
		a.emitLog("err", "等待新账号登录超时（3 分钟）。请确认登录时已勾选“记住密码”，或手动输入账号添加。")
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "app:login-wait-done", map[string]any{"found": false, "timeout": true})
		}
	}()

	return ActionResult{Success: true, Message: "已启动战网，正在监听新账号登录（最长 3 分钟）…"}
}

func (a *App) CancelWaitForLogin() {
	a.mu.Lock()
	ch := a.waitLoginStop
	a.waitLoginStop = nil
	a.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (a *App) CloseBattleNet() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	a.emitLog("info", "正在优雅关闭战网客户端并等待 Agent 退出…")
	err := winapi.WaitUntilIdle(true, 45*time.Second, func(m string) {
		a.emitLog("info", m)
	})
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("ok", "战网与 Agent 已全部安全退出。")
	return ActionResult{Success: true, Message: "战网与 Agent 已安全退出"}
}

func (a *App) RestoreSnapshot(account, regionCode string, replace bool) ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	cfg := a.GetConfig()
	if err := winapi.WaitUntilIdle(cfg.AutoCloseBattleNet, 45*time.Second, func(m string) { a.emitLog("info", m) }); err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	ok, err := battlenet.RestoreSnapshot(cfg.EffectiveSnapshotRoot(), account, regionCode, replace)
	if err != nil {
		a.emitLog("err", "恢复快照失败："+err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	if !ok {
		return ActionResult{Success: false, Message: "未找到对应快照"}
	}
	mode := "合并模式"
	if replace {
		mode = "覆盖模式"
	}
	msg := fmt.Sprintf("已恢复快照（%s）：%s [%s]", mode, account, regionCode)
	a.emitLog("ok", msg)
	return ActionResult{Success: true, Message: msg}
}

func (a *App) RemoveSnapshot(account, regionCode string) ActionResult {
	cfg := a.GetConfig()
	if err := battlenet.RemoveSnapshot(cfg.EffectiveSnapshotRoot(), account, regionCode); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	msg := fmt.Sprintf("已删除快照：%s [%s]", account, regionCode)
	a.emitLog("info", msg)
	return ActionResult{Success: true, Message: msg}
}

func (a *App) RunPreflight() refs.PreflightReport {
	return refs.RunPreflight(a.GetConfig())
}

func (a *App) MountVHDX() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	err := refs.MountVHDX(a.GetConfig(), func(m string) { a.emitLog("info", m) })
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("ok", "ReFS 虚拟盘挂载完成。")
	return ActionResult{Success: true, Message: "ReFS 虚拟盘挂载完成"}
}

func (a *App) CreateVHDX() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	err := refs.CreateVHDX(a.GetConfig(), func(m string) { a.emitLog("info", m) })
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("ok", "新建 ReFS Dev Drive 虚拟磁盘完成。")
	return ActionResult{Success: true, Message: "新建 ReFS 虚拟磁盘完成"}
}

func (a *App) TestBlockClone() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	summary, err := refs.TestBlockClone(a.GetConfig(), func(m string) { a.emitLog("info", m) })
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("ok", "块克隆自检通过："+summary)
	return ActionResult{Success: true, Message: summary}
}

func (a *App) MigrateDualVersions() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	err := refs.MigrateDualVersions(a.GetConfig(), func(m string) { a.emitLog("info", m) })
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("ok", "双服 ReFS 克隆迁移与校验全部完成！")
	return ActionResult{Success: true, Message: "双服克隆迁移与校验完成"}
}

func (a *App) CreateDesktopShortcuts() ActionResult {
	err := refs.CreateDesktopShortcuts(a.GetConfig(), func(m string) { a.emitLog("ok", m) })
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	return ActionResult{Success: true, Message: "桌面双快捷方式已更新为无黑框 GUI 启动"}
}

func (a *App) CreateAccountShortcut(account, regionCode, note string) ActionResult {
	err := refs.CreateAccountDesktopShortcut(a.GetConfig(), account, regionCode, note, func(m string) { a.emitLog("ok", m) })
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	return ActionResult{Success: true, Message: "已创建账号专属桌面快捷方式"}
}

func (a *App) BrowseDirectory(title string) string {
	if a.ctx == nil {
		return ""
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: title})
	if err != nil {
		return ""
	}
	return dir
}

func (a *App) BrowseFile(title string, pattern string) string {
	if a.ctx == nil {
		return ""
	}
	file, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: title,
		Filters: []runtime.FileFilter{
			{DisplayName: pattern, Pattern: pattern},
		},
	})
	if err != nil {
		return ""
	}
	return file
}

// GetInstallWizardState returns environment readiness, detected paths, and per-step completion for the Install Wizard.
func (a *App) GetInstallWizardState() refs.InstallWizardState {
	return refs.GetInstallWizardState(a.GetConfig())
}

// LaunchBattleNet starts the configured Battle.net launcher (used in Install Wizard to locate the game folder).
func (a *App) LaunchBattleNet() ActionResult {
	cfg := a.GetConfig()
	if _, err := os.Stat(cfg.Launcher); err != nil {
		msg := "未找到战网启动器：" + cfg.Launcher
		a.emitLog("err", msg)
		return ActionResult{Success: false, Message: msg}
	}
	if err := winapi.LaunchDetached(cfg.Launcher); err != nil {
		msg := "启动战网失败：" + err.Error()
		a.emitLog("err", msg)
		return ActionResult{Success: false, Message: msg}
	}
	a.emitLog("ok", "已启动战网客户端，请在《守望先锋》页面定位游戏目录为 "+cfg.ActiveDir())
	return ActionResult{Success: true, Message: "已启动战网客户端"}
}

// DismountVHDX safely dismounts the ReFS virtual disk via UAC.
func (a *App) DismountVHDX() ActionResult {
	if err := a.beginOp(); err != nil {
		return ActionResult{Success: false, Message: err.Error()}
	}
	defer a.endOp()

	err := refs.DismountVHDX(a.GetConfig(), func(m string) { a.emitLog("info", m) })
	if err != nil {
		a.emitLog("err", err.Error())
		return ActionResult{Success: false, Message: err.Error()}
	}
	a.emitLog("ok", "ReFS 虚拟盘已安全卸载。")
	return ActionResult{Success: true, Message: "ReFS 虚拟盘已安全卸载"}
}

// GetUninstallPreview returns all managed artifacts (shortcuts, VHDX, snapshots, config) for review before uninstalling.
func (a *App) GetUninstallPreview() refs.UninstallPreview {
	return refs.GetUninstallPreview(a.GetConfig())
}

// RunUninstall removes only the selected managed items without touching original game sources or Battle.net config.
func (a *App) RunUninstall(opts refs.UninstallOptions) refs.UninstallResult {
	if err := a.beginOp(); err != nil {
		return refs.UninstallResult{Success: false, Message: err.Error(), Errors: []string{err.Error()}}
	}
	defer a.endOp()

	emitUI := func(level, msg string) {
		if opts.RemoveConfig {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "app:log", map[string]string{
					"time":  time.Now().Format("15:04:05"),
					"level": level,
					"text":  msg,
				})
			}
			return
		}
		a.emitLog(level, msg)
	}

	cfg := a.GetConfig()
	res, err := refs.RunUninstall(cfg, opts, func(m string) { emitUI("info", m) })
	if opts.RemoveConfig && err == nil {
		a.mu.Lock()
		a.cfg = config.DefaultConfig()
		a.mu.Unlock()
	}
	if err != nil {
		emitUI("err", res.Message)
	} else {
		emitUI("ok", res.Message)
	}
	return res
}
