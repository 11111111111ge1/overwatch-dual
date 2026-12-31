package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"overwatch-dual-gui/internal/battlenet"
	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/refs"
	"overwatch-dual-gui/internal/winapi"
)

func restoreAppHooks(t *testing.T) {
	t.Helper()
	origList := listMatchingProcessesFn
	origAuth := countLiveAuthFn
	origCreate := getProcessCreationTimeFn
	origKill := forceKillProcessesFn
	origEmit := eventsEmitFn
	origUnmin := windowUnminimiseFn
	origShow := windowShowFn
	origQuit := quitFn
	origOpenURL := browserOpenURLFn
	origLaunchLogin := launchForNewLoginFn
	origCheckDedup := checkSeasonDedupFn
	origDedup := deduplicateFilesFn
	origLoginPoll := waitLoginPollInterval
	origLoginTimeout := waitLoginTimeout
	origThresh := neacStallThreshold
	origPoll := neacPollInterval
	origDelay := neacInitialDelay

	t.Cleanup(func() {
		listMatchingProcessesFn = origList
		countLiveAuthFn = origAuth
		getProcessCreationTimeFn = origCreate
		forceKillProcessesFn = origKill
		eventsEmitFn = origEmit
		windowUnminimiseFn = origUnmin
		windowShowFn = origShow
		quitFn = origQuit
		browserOpenURLFn = origOpenURL
		launchForNewLoginFn = origLaunchLogin
		checkSeasonDedupFn = origCheckDedup
		deduplicateFilesFn = origDedup
		waitLoginPollInterval = origLoginPoll
		waitLoginTimeout = origLoginTimeout
		neacStallThreshold = origThresh
		neacPollInterval = origPoll
		neacInitialDelay = origDelay
	})
}

func newTestApp(t *testing.T) *App {
	t.Helper()
	return &App{
		ctx:     context.Background(),
		cfgPath: filepath.Join(t.TempDir(), "config.json"),
	}
}

func TestGetGameProcessStatus(t *testing.T) {
	restoreAppHooks(t)
	app := newTestApp(t)

	t.Run("no processes running", func(t *testing.T) {
		listMatchingProcessesFn = func(names []string) ([]winapi.ProcessInfo, error) {
			return nil, nil
		}
		st := app.GetGameProcessStatus()
		if st.OverwatchRunning || st.NeacLoaderRunning || len(st.Processes) != 0 {
			t.Fatalf("unexpected status: %+v", st)
		}
	})

	t.Run("overwatch only", func(t *testing.T) {
		listMatchingProcessesFn = func(names []string) ([]winapi.ProcessInfo, error) {
			return []winapi.ProcessInfo{{PID: 100, Name: "Overwatch.exe"}}, nil
		}
		st := app.GetGameProcessStatus()
		if !st.OverwatchRunning || st.NeacLoaderRunning {
			t.Fatalf("unexpected flags: %+v", st)
		}
		if len(st.Processes) != 1 || st.Processes[0] != "Overwatch.exe" {
			t.Fatalf("unexpected processes: %+v", st.Processes)
		}
	})

	t.Run("both running with duplicate PIDs deduplicated", func(t *testing.T) {
		listMatchingProcessesFn = func(names []string) ([]winapi.ProcessInfo, error) {
			return []winapi.ProcessInfo{
				{PID: 101, Name: "NeacLoader.exe"},
				{PID: 102, Name: "NeacLoader.exe"},
				{PID: 201, Name: "Overwatch.exe"},
			}, nil
		}
		st := app.GetGameProcessStatus()
		if !st.OverwatchRunning || !st.NeacLoaderRunning {
			t.Fatalf("expected both running: %+v", st)
		}
		if len(st.Processes) != 2 {
			t.Fatalf("expected 2 unique process names, got %+v", st.Processes)
		}
	})
}

func TestForceKillGame(t *testing.T) {
	restoreAppHooks(t)

	type emittedEvent struct {
		name string
		data []any
	}

	t.Run("no processes found", func(t *testing.T) {
		app := newTestApp(t)
		var events []emittedEvent
		eventsEmitFn = func(ctx context.Context, name string, data ...any) {
			events = append(events, emittedEvent{name: name, data: data})
		}
		forceKillProcessesFn = func(names []string, logFn func(string)) ([]string, []string, error) {
			return nil, nil, nil
		}

		res := app.ForceKillGame()
		if !res.Success {
			t.Fatalf("expected success, got %+v", res)
		}
		for _, ev := range events {
			if ev.name == "app:game-launch-stalled-cleared" {
				t.Fatalf("should not emit stalled-cleared when nothing was killed")
			}
		}
	})

	t.Run("killed successfully emits cleared event", func(t *testing.T) {
		app := newTestApp(t)
		var cleared bool
		eventsEmitFn = func(ctx context.Context, name string, data ...any) {
			if name == "app:game-launch-stalled-cleared" {
				cleared = true
			}
		}
		forceKillProcessesFn = func(names []string, logFn func(string)) ([]string, []string, error) {
			if logFn != nil {
				logFn("mock terminating")
			}
			return []string{"NeacLoader.exe"}, nil, nil
		}

		res := app.ForceKillGame()
		if !res.Success {
			t.Fatalf("expected success, got %+v", res)
		}
		if !cleared {
			t.Fatalf("expected app:game-launch-stalled-cleared event to be emitted")
		}
	})

	t.Run("still alive returns failure without cleared event", func(t *testing.T) {
		app := newTestApp(t)
		var cleared bool
		eventsEmitFn = func(ctx context.Context, name string, data ...any) {
			if name == "app:game-launch-stalled-cleared" {
				cleared = true
			}
		}
		forceKillProcessesFn = func(names []string, logFn func(string)) ([]string, []string, error) {
			return nil, []string{"NeacLoader.exe"}, errors.New("access denied")
		}

		res := app.ForceKillGame()
		if res.Success {
			t.Fatalf("expected failure when processes still alive, got %+v", res)
		}
		if cleared {
			t.Fatalf("should not emit cleared event on failure")
		}
	})
}

func TestWatchNeacLoaderLoop(t *testing.T) {
	restoreAppHooks(t)

	neacStallThreshold = 40 * time.Millisecond
	neacPollInterval = 15 * time.Millisecond
	neacInitialDelay = 10 * time.Millisecond

	app := newTestApp(t)

	var (
		mu            sync.Mutex
		currentProcs  []winapi.ProcessInfo
		creationTimes = map[uint32]time.Time{}
		unminimiseCnt int
		showCnt       int
		stalledCh     = make(chan map[string]any, 4)
		clearedCh     = make(chan map[string]any, 4)
	)

	setProcs := func(procs []winapi.ProcessInfo) {
		mu.Lock()
		defer mu.Unlock()
		currentProcs = procs
	}
	setCreationTime := func(pid uint32, ct time.Time) {
		mu.Lock()
		defer mu.Unlock()
		creationTimes[pid] = ct
	}

	listMatchingProcessesFn = func(names []string) ([]winapi.ProcessInfo, error) {
		mu.Lock()
		defer mu.Unlock()
		out := make([]winapi.ProcessInfo, len(currentProcs))
		copy(out, currentProcs)
		return out, nil
	}
	getProcessCreationTimeFn = func(pid uint32) (time.Time, error) {
		mu.Lock()
		defer mu.Unlock()
		if ct, ok := creationTimes[pid]; ok {
			return ct, nil
		}
		return time.Now(), nil
	}
	windowUnminimiseFn = func(ctx context.Context) {
		mu.Lock()
		unminimiseCnt++
		mu.Unlock()
	}
	windowShowFn = func(ctx context.Context) {
		mu.Lock()
		showCnt++
		mu.Unlock()
	}
	eventsEmitFn = func(ctx context.Context, name string, data ...any) {
		if len(data) == 0 {
			return
		}
		payload, _ := data[0].(map[string]any)
		switch name {
		case "app:game-launch-stalled":
			stalledCh <- payload
		case "app:game-launch-stalled-cleared":
			clearedCh <- payload
		}
	}

	// Start with NeacLoader PID 1001 created 60ms ago (already past 40ms threshold)
	setCreationTime(1001, time.Now().Add(-60*time.Millisecond))
	setProcs([]winapi.ProcessInfo{{PID: 1001, Name: "NeacLoader.exe"}})

	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		app.watchNeacLoaderLoop(stopCh)
	}()

	// 1. Expect stalled alert
	select {
	case payload := <-stalledCh:
		pids, _ := payload["pids"].([]uint32)
		if len(pids) != 1 || pids[0] != 1001 {
			t.Fatalf("unexpected stalled pids: %+v", payload)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for first app:game-launch-stalled event")
	}

	mu.Lock()
	if unminimiseCnt != 1 || showCnt != 1 {
		t.Fatalf("expected WindowUnminimise and WindowShow called once, got %d / %d", unminimiseCnt, showCnt)
	}
	mu.Unlock()

	// 2. Overwatch.exe starts -> expect stalled-cleared with overwatchRunning=true
	setProcs([]winapi.ProcessInfo{
		{PID: 1001, Name: "NeacLoader.exe"},
		{PID: 2001, Name: "Overwatch.exe"},
	})
	select {
	case payload := <-clearedCh:
		if ow, _ := payload["overwatchRunning"].(bool); !ow {
			t.Fatalf("expected overwatchRunning=true, got %+v", payload)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for app:game-launch-stalled-cleared after Overwatch started")
	}

	// 3. New NeacLoader PID 3001 starts fresh (created now) and stalls past 40ms
	setCreationTime(3001, time.Now())
	setProcs([]winapi.ProcessInfo{{PID: 3001, Name: "NeacLoader.exe"}})
	select {
	case payload := <-stalledCh:
		pids, _ := payload["pids"].([]uint32)
		if len(pids) != 1 || pids[0] != 3001 {
			t.Fatalf("unexpected second stalled pids: %+v", payload)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for second app:game-launch-stalled event")
	}

	// 4. NeacLoader exits without Overwatch -> expect stalled-cleared with overwatchRunning=false
	setProcs(nil)
	select {
	case payload := <-clearedCh:
		if ow, _ := payload["overwatchRunning"].(bool); ow {
			t.Fatalf("expected overwatchRunning=false, got %+v", payload)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for app:game-launch-stalled-cleared after NeacLoader exited")
	}

	// 5. Stop loop cleanly
	close(stopCh)
	select {
	case <-doneCh:
	case <-time.After(1 * time.Second):
		t.Fatal("watchNeacLoaderLoop did not exit after stopCh closed")
	}
}

func newIsolatedApp(t *testing.T) (*App, string) {
	t.Helper()
	restoreAppHooks(t)
	eventsEmitFn = func(ctx context.Context, name string, data ...any) {}
	quitFn = func(ctx context.Context) {}
	browserOpenURLFn = func(ctx context.Context, url string) {}
	countLiveAuthFn = func() (int, []string) { return 0, []string{} }
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, nil }

	base := t.TempDir()
	cfgDir := filepath.Join(base, "cfg")
	t.Setenv("OVERWATCH_DUAL_CONFIG_DIR", cfgDir)
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "local"))
	t.Setenv("APPDATA", filepath.Join(base, "roaming"))
	t.Setenv("USERPROFILE", filepath.Join(base, "userprofile"))
	t.Setenv("ProgramData", filepath.Join(base, "progdata"))

	cfg := config.DefaultConfig()
	cfg.CNSource = filepath.Join(base, "src-cn")
	cfg.GlobalSource = filepath.Join(base, "src-global")
	cfg.RuntimeDir = filepath.Join(base, "runtime")
	cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
	cfg.Launcher = filepath.Join(base, "Battle.net Launcher.exe")
	cfg.BattleNetConfigPath = filepath.Join(base, "Battle.net.config")
	cfg.SnapshotRoot = filepath.Join(cfgDir, "Snapshots")

	app := &App{
		ctx:         context.Background(),
		cfg:         cfg,
		cfgPath:     filepath.Join(cfgDir, "config.json"),
		startupMode: StartupMode{Region: "CN", NoLaunch: true},
	}
	return app, base
}

func TestAppConfigModesAndBusyLock(t *testing.T) {
	app, _ := newIsolatedApp(t)

	if sm := app.GetStartupMode(); sm.Region != "CN" || !sm.NoLaunch {
		t.Fatalf("unexpected startupMode: %+v", sm)
	}

	// SaveConfig valid
	cfg := app.GetConfig()
	if res := app.SaveConfig(cfg); !res.Success {
		t.Fatalf("SaveConfig valid failed: %+v", res)
	}

	// SaveConfig invalid
	badCfg := cfg
	badCfg.CapacityGiB = 10
	if res := app.SaveConfig(badCfg); res.Success {
		t.Fatalf("expected SaveConfig invalid to fail")
	}

	// SetDebugMode & SetStreamerMode
	if res := app.SetDebugMode(true); !res.Success || !app.GetConfig().DebugMode {
		t.Fatalf("SetDebugMode failed: %+v", res)
	}
	if res := app.SetStreamerMode(true); !res.Success || !app.GetConfig().StreamerMode {
		t.Fatalf("SetStreamerMode failed: %+v", res)
	}

	// Concurrency guard beginOp / endOp
	if err := app.beginOp(); err != nil {
		t.Fatalf("first beginOp failed: %v", err)
	}
	if err := app.beginOp(); err == nil {
		t.Fatalf("second concurrent beginOp must fail")
	}
	app.endOp()
	if err := app.beginOp(); err != nil {
		t.Fatalf("beginOp after endOp failed: %v", err)
	}
	app.endOp()

	// Quit & CancelWaitForLogin
	quitCalled := false
	quitFn = func(ctx context.Context) { quitCalled = true }
	app.Quit()
	if !quitCalled {
		t.Fatalf("expected quitFn to be called")
	}
	app.CancelWaitForLogin() // nil-safe
}

func TestAppAccountBookAndSnapshots(t *testing.T) {
	app, base := newIsolatedApp(t)

	// AddAccount (before Battle.net.config exists so book contains only explicitly added accounts)
	if res := app.AddAccount("cn@example.com", "CN", "国服主号"); !res.Success {
		t.Fatalf("AddAccount CN failed: %+v", res)
	}
	if res := app.AddAccount("tw@example.com", "TW", "亚服小号"); !res.Success {
		t.Fatalf("AddAccount TW failed: %+v", res)
	}
	_ = os.WriteFile(filepath.Join(base, "Battle.net.config"), []byte(`{"Client":{"SavedAccountNames":"cn@example.com,tw@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`), 0o600)
	// Duplicate add succeeds gracefully
	if res := app.AddAccount("cn@example.com", "CN", ""); !res.Success {
		t.Fatalf("duplicate AddAccount failed: %+v", res)
	}
	// Invalid region fails
	if res := app.AddAccount("x@example.com", "INVALID", ""); res.Success {
		t.Fatalf("expected invalid region to fail")
	}

	// UpdateAccountNote
	if res := app.UpdateAccountNote("tw@example.com", "TW", "新备注"); !res.Success || !strings.Contains(res.Message, "已更新备注") {
		t.Fatalf("UpdateAccountNote failed: %+v", res)
	}
	if res := app.UpdateAccountNote("tw@example.com", "TW", ""); !res.Success || !strings.Contains(res.Message, "清空备注") {
		t.Fatalf("UpdateAccountNote clear failed: %+v", res)
	}
	if res := app.UpdateAccountNote("missing@example.com", "US", "x"); res.Success {
		t.Fatalf("expected missing account note update to fail")
	}

	// Record last-switched accounts (replaces manual default account)
	app.recordLastSwitchedAccount("cn@example.com", "CN")
	app.recordLastSwitchedAccount("tw@example.com", "TW")
	if got := app.GetConfig(); got.CNAccount != "cn@example.com" || got.GlobalAccount != "tw@example.com" || got.GlobalRegion != "TW" {
		t.Fatalf("unexpected last-switched accounts: %+v", got)
	}

	// Seed a snapshot dir and verify RemoveSnapshot & RemoveAccount(deleteSnapshot=true)
	snapDir := battlenet.SnapshotDir(app.GetConfig().EffectiveSnapshotRoot(), "tw@example.com", "TW")
	_ = os.MkdirAll(snapDir, 0o755)
	_ = os.WriteFile(filepath.Join(snapDir, "manifest.json"), []byte(`{"schemaVersion":2,"account":"tw@example.com","region":"TW","unifiedAuthValueCount":2,"updatedUtc":"2026-01-01T00:00:00Z"}`), 0o600)

	st := app.GetStatus()
	if len(st.Accounts) != 2 {
		t.Fatalf("expected 2 accounts in GetStatus, got %+v", st.Accounts)
	}
	var foundTW bool
	for _, a := range st.Accounts {
		if a.Account == "tw@example.com" && a.Region == "TW" {
			foundTW = true
			if !a.HasSnapshot || !a.IsDefaultForRegion || !a.InBattleNetSavedList {
				t.Fatalf("unexpected TW AccountView: %+v", a)
			}
		}
	}
	if !foundTW {
		t.Fatalf("tw@example.com not found in GetStatus.Accounts")
	}

	// Add a second Global account (KR) and a second CN account to verify RemoveAccount fallback
	if res := app.AddAccount("kr@example.com", "KR", "韩服备用"); !res.Success {
		t.Fatalf("AddAccount KR failed: %+v", res)
	}
	if res := app.AddAccount("cn2@example.com", "CN", "国服小号"); !res.Success {
		t.Fatalf("AddAccount CN2 failed: %+v", res)
	}

	// Removing TW (currently GlobalAccount) should fall back to KR
	if res := app.RemoveAccount("tw@example.com", "TW", true); !res.Success {
		t.Fatalf("RemoveAccount TW failed: %+v", res)
	}
	if _, err := os.Stat(snapDir); !os.IsNotExist(err) {
		t.Fatalf("expected snapshot dir to be removed when deleteSnapshot=true")
	}
	if got := app.GetConfig(); got.GlobalAccount != "kr@example.com" || got.GlobalRegion != "KR" {
		t.Fatalf("expected GlobalAccount to fall back to kr@example.com [KR], got %q [%s]", got.GlobalAccount, got.GlobalRegion)
	}

	// Removing last Global account (KR) should clear GlobalAccount
	if res := app.RemoveAccount("kr@example.com", "KR", false); !res.Success {
		t.Fatalf("RemoveAccount KR failed: %+v", res)
	}
	if got := app.GetConfig(); got.GlobalAccount != "" {
		t.Fatalf("expected GlobalAccount to be cleared when no Global account remains, got %q", got.GlobalAccount)
	}

	// Removing CN (currently CNAccount) should fall back to cn2@example.com, then clear when cn2 removed
	if res := app.RemoveAccount("cn@example.com", "CN", false); !res.Success {
		t.Fatalf("RemoveAccount CN failed: %+v", res)
	}
	if got := app.GetConfig(); got.CNAccount != "cn2@example.com" {
		t.Fatalf("expected CNAccount fallback to cn2@example.com, got %q", got.CNAccount)
	}
	if res := app.RemoveAccount("cn2@example.com", "CN", false); !res.Success {
		t.Fatalf("RemoveAccount CN2 failed: %+v", res)
	}
	if got := app.GetConfig(); got.CNAccount != "" {
		t.Fatalf("expected CNAccount to be cleared when no CN account remains, got %q", got.CNAccount)
	}

	if res := app.RemoveSnapshot("cn@example.com", "CN"); !res.Success {
		t.Fatalf("RemoveSnapshot missing should succeed: %+v", res)
	}
}

func TestLaunchAndWaitForLogin(t *testing.T) {
	t.Run("detects brand-new account appended to SavedAccountNames", func(t *testing.T) {
		app, base := newIsolatedApp(t)
		waitLoginPollInterval = 15 * time.Millisecond
		waitLoginTimeout = 1 * time.Second
		bnetCfg := filepath.Join(base, "Battle.net.config")
		_ = os.WriteFile(bnetCfg, []byte(`{"Client":{"SavedAccountNames":"existing@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`), 0o600)

		launchForNewLoginFn = func(cfg config.Config, regionCode string, logFn func(string)) error {
			return nil
		}
		doneCh := make(chan map[string]any, 1)
		eventsEmitFn = func(ctx context.Context, name string, data ...any) {
			if name == "app:login-wait-done" && len(data) > 0 {
				if m, ok := data[0].(map[string]any); ok {
					doneCh <- m
				}
			}
		}

		res := app.LaunchAndWaitForLogin("TW")
		if !res.Success {
			t.Fatalf("LaunchAndWaitForLogin failed: %+v", res)
		}

		// Simulate Battle.net writing a brand-new account after login
		time.Sleep(30 * time.Millisecond)
		_ = os.WriteFile(bnetCfg, []byte(`{"Client":{"SavedAccountNames":"new_tw@example.com,existing@example.com","LoginSettings":{"SelectedRegion":"TW"}}}`), 0o600)

		select {
		case ev := <-doneCh:
			if found, _ := ev["found"].(bool); !found || ev["account"] != "new_tw@example.com" || ev["region"] != "TW" {
				t.Fatalf("unexpected login-wait-done event: %+v", ev)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for new account detection")
		}
		if got := app.GetConfig(); got.GlobalAccount != "new_tw@example.com" || got.GlobalRegion != "TW" {
			t.Fatalf("expected newly logged-in account recorded as last-switched: %+v", got)
		}
	})

	t.Run("detects already-saved account not yet in local account book when config updates", func(t *testing.T) {
		app, base := newIsolatedApp(t)
		waitLoginPollInterval = 15 * time.Millisecond
		waitLoginTimeout = 1 * time.Second
		bnetCfg := filepath.Join(base, "Battle.net.config")
		// Pre-populate local account book with ONLY cn_only@example.com so remembered@example.com is NOT in local book
		if res := app.AddAccount("cn_only@example.com", "CN", ""); !res.Success {
			t.Fatalf("AddAccount failed: %+v", res)
		}
		// Battle.net.config already remembers remembered@example.com in SavedAccountNames
		_ = os.WriteFile(bnetCfg, []byte(`{"Client":{"SavedAccountNames":"cn_only@example.com,remembered@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`), 0o600)

		launchForNewLoginFn = func(cfg config.Config, regionCode string, logFn func(string)) error {
			return nil
		}
		doneCh := make(chan map[string]any, 1)
		eventsEmitFn = func(ctx context.Context, name string, data ...any) {
			if name == "app:login-wait-done" && len(data) > 0 {
				if m, ok := data[0].(map[string]any); ok {
					doneCh <- m
				}
			}
		}

		res := app.LaunchAndWaitForLogin("US")
		if !res.Success {
			t.Fatalf("LaunchAndWaitForLogin failed: %+v", res)
		}

		// User logs into remembered@example.com -> Battle.net moves it to front & sets SelectedRegion=US
		time.Sleep(30 * time.Millisecond)
		_ = os.WriteFile(bnetCfg, []byte(`{"Client":{"SavedAccountNames":"remembered@example.com,cn_only@example.com","LoginSettings":{"SelectedRegion":"US"}}}`), 0o600)

		select {
		case ev := <-doneCh:
			if found, _ := ev["found"].(bool); !found || ev["account"] != "remembered@example.com" || ev["region"] != "US" {
				t.Fatalf("expected remembered account to be detected, got: %+v", ev)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for already-saved account detection")
		}
	})

	t.Run("cancel stops polling and releases busy lock", func(t *testing.T) {
		app, base := newIsolatedApp(t)
		waitLoginPollInterval = 15 * time.Millisecond
		waitLoginTimeout = 2 * time.Second
		_ = os.WriteFile(filepath.Join(base, "Battle.net.config"), []byte(`{"Client":{"SavedAccountNames":"a@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`), 0o600)
		launchForNewLoginFn = func(cfg config.Config, regionCode string, logFn func(string)) error { return nil }

		doneCh := make(chan map[string]any, 1)
		eventsEmitFn = func(ctx context.Context, name string, data ...any) {
			if name == "app:login-wait-done" && len(data) > 0 {
				if m, ok := data[0].(map[string]any); ok {
					doneCh <- m
				}
			}
		}

		if res := app.LaunchAndWaitForLogin("CN"); !res.Success {
			t.Fatalf("LaunchAndWaitForLogin failed: %+v", res)
		}
		app.CancelWaitForLogin()

		select {
		case ev := <-doneCh:
			if cancelled, _ := ev["cancelled"].(bool); !cancelled {
				t.Fatalf("expected cancelled=true, got %+v", ev)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for cancel event")
		}
		// Busy lock must be released shortly after
		time.Sleep(30 * time.Millisecond)
		if err := app.beginOp(); err != nil {
			t.Fatalf("expected busy lock released after cancel, got: %v", err)
		}
		app.endOp()
	})
}

func TestAppRecordLastSwitchedAndExternalURL(t *testing.T) {
	app, base := newIsolatedApp(t)

	app.recordLastActiveMode("Global")
	if app.GetConfig().LastActiveMode != "Global" {
		t.Fatalf("expected LastActiveMode=Global, got %q", app.GetConfig().LastActiveMode)
	}
	// Invalid mode ignored
	app.recordLastActiveMode("INVALID")
	if app.GetConfig().LastActiveMode != "Global" {
		t.Fatalf("invalid mode should be ignored")
	}

	app.recordLastSwitchedAccount("kr_user@example.com", "KR")
	if got := app.GetConfig(); got.LastActiveMode != "Global" || got.GlobalAccount != "kr_user@example.com" || got.GlobalRegion != "KR" {
		t.Fatalf("unexpected config after recordLastSwitchedAccount KR: %+v", got)
	}
	app.recordLastSwitchedAccount("cn_user@example.com", "CN")
	if got := app.GetConfig(); got.LastActiveMode != "CN" || got.CNAccount != "cn_user@example.com" {
		t.Fatalf("unexpected config after recordLastSwitchedAccount CN: %+v", got)
	}

	// OpenExternalURL security check
	var opened string
	browserOpenURLFn = func(ctx context.Context, url string) { opened = url }
	if res := app.OpenExternalURL("https://evil.example.com/phish"); res.Success || opened != "" {
		t.Fatalf("non-github URL must be rejected: %+v", res)
	}
	if res := app.OpenExternalURL("https://github.com/11111111111ge1/overwatch-dual/releases"); !res.Success || opened == "" {
		t.Fatalf("valid github URL should be opened: %+v", res)
	}

	// GetBuildInfo & LaunchBattleNet missing launcher
	bi := app.GetBuildInfo()
	if bi.Repo == "" {
		t.Fatalf("expected non-empty default repo in BuildInfo")
	}
	if res := app.LaunchBattleNet(); res.Success {
		t.Fatalf("expected LaunchBattleNet to fail when launcher does not exist")
	}

	// DetectGameBranch on missing dir
	if fs := app.DetectGameBranch(filepath.Join(base, "no-such-dir")); fs.Exists {
		t.Fatalf("expected Exists=false for missing dir")
	}
}

func TestCorruptConfigBlocksMutations(t *testing.T) {
	app, _ := newIsolatedApp(t)
	if err := os.MkdirAll(filepath.Dir(app.cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	bad := []byte("{broken")
	if err := os.WriteFile(app.cfgPath, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := app.GetStatus(); st.ConfigError == "" {
		t.Fatal("corruption after startup not reported")
	}
	if got := app.SaveConfig(config.DefaultConfig()); got.Success {
		t.Fatal("running app overwrote newly corrupted config")
	}
	reopened := NewApp(StartupMode{})
	if st := reopened.GetStatus(); st.ConfigError == "" || st.ActiveMode != "Unknown" {
		t.Fatalf("expected config error, got %+v", st)
	}
	if got := reopened.SaveConfig(config.DefaultConfig()); got.Success {
		t.Fatal("corrupt config must not be overwritten")
	}
	if got := reopened.SwitchRegion("CN", true); got.Success {
		t.Fatal("corrupt config must block switching")
	}
	raw, err := os.ReadFile(app.cfgPath)
	if err != nil || string(raw) != string(bad) {
		t.Fatalf("original config lost: %q %v", raw, err)
	}
}

func TestCorruptAccountBookBlocksBeforeSideEffects(t *testing.T) {
	app, _ := newIsolatedApp(t)
	p := battlenet.DefaultAccountBookPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	bad := []byte("{broken")
	if err := os.WriteFile(p, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := app.GetConfig()
	cfg.CNAccount = "same@example.com"
	if got := app.SaveConfig(cfg); !got.Success {
		t.Fatalf("fixture setup: %+v", got)
	}
	if st := app.GetStatus(); st.AccountBookError == "" {
		t.Fatal("status should report account book corruption")
	}
	launchForNewLoginFn = func(config.Config, string, func(string)) error {
		t.Fatal("corrupt book must block launcher")
		return nil
	}
	for _, tc := range []struct {
		name string
		fn   func() ActionResult
	}{
		{"login", func() ActionResult { return app.LaunchAndWaitForLogin("TW") }},
		{"remove", func() ActionResult { return app.RemoveAccount(cfg.CNAccount, "CN", true) }},
		{"switch", func() ActionResult { return app.SwitchAccount(cfg.CNAccount, "CN", true) }},
		{"quick switch", func() ActionResult { return app.SwitchRegion("CN", true) }},
		{"snapshot", app.SaveCurrentSnapshot},
		{"restore", func() ActionResult { return app.RestoreSnapshot(cfg.CNAccount, "CN", true) }},
		{"add", func() ActionResult { return app.AddAccount("other@example.com", "TW", "") }},
	} {
		if got := tc.fn(); got.Success || !strings.Contains(got.Message, "账号本") {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	if app.GetConfig() != cfg {
		t.Fatal("config changed after rejected removal")
	}
	raw, err := os.ReadFile(p)
	if err != nil || string(raw) != string(bad) {
		t.Fatalf("original account book lost: %q %v", raw, err)
	}
}

func TestLoginWaitIgnoresFormattingAndRegionOnly(t *testing.T) {
	app, base := newIsolatedApp(t)
	waitLoginPollInterval = 5 * time.Millisecond
	waitLoginTimeout = 100 * time.Millisecond
	p := filepath.Join(base, "Battle.net.config")
	initial := `{"Client":{"SavedAccountNames":"same@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`
	if err := os.WriteFile(p, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	launchForNewLoginFn = func(config.Config, string, func(string)) error { return nil }
	doneCh := make(chan map[string]any, 1)
	eventsEmitFn = func(_ context.Context, name string, data ...any) {
		if name == "app:login-wait-done" {
			doneCh <- data[0].(map[string]any)
		}
	}
	if got := app.LaunchAndWaitForLogin("TW"); !got.Success {
		t.Fatalf("start: %+v", got)
	}
	if err := os.WriteFile(p, []byte(initial+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	// A region selector can change without a successful login. Same-account logins
	// therefore require manual confirmation rather than recording the old account.
	if err := os.WriteFile(p, []byte(strings.Replace(initial, `"CN"`, `"TW"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-doneCh:
		if ev["found"] != false || ev["timeout"] != true {
			t.Fatalf("false login: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no completion event")
	}
	// Wait for deferred cleanup before restoring shared hooks.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if err := app.beginOp(); err == nil {
			app.endOp()
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := os.Stat(battlenet.DefaultAccountBookPath()); !os.IsNotExist(err) {
		t.Fatalf("account book created on false login: %v", err)
	}
	if app.GetConfig().GlobalAccount != "" {
		t.Fatal("recorded unverified account")
	}
}

func TestStatusDoesNotRecreateDeletedProfile(t *testing.T) {
	app, base := newIsolatedApp(t)
	if err := os.WriteFile(filepath.Join(base, "Battle.net.config"), []byte(`{"Client":{"SavedAccountNames":"saved@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := app.GetStatus(); len(st.Accounts) != 0 || st.AccountBookError != "" {
		t.Fatalf("unexpected imported accounts: %+v", st.Accounts)
	}
	if _, err := os.Stat(battlenet.DefaultAccountBookPath()); !os.IsNotExist(err) {
		t.Fatalf("status recreated profile: %v", err)
	}
}

func TestStatusProcessEnumerationFailure(t *testing.T) {
	app, _ := newIsolatedApp(t)
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) {
		return nil, errors.New("fake process enumeration failure")
	}
	if st := app.GetStatus(); st.ProcessError == "" {
		t.Fatal("lost process enumeration error")
	}
}

func TestDiskLogPrivacy(t *testing.T) {
	app, _ := newIsolatedApp(t)
	app.emitLog("info", "test user private@example.com in C:\\Users\\PrivatePerson\\game\nsecond line")
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(app.cfgPath), "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private@example.com") || strings.Contains(string(raw), "PrivatePerson") {
		t.Fatalf("private data leaked: %s", raw)
	}
	if got := app.SetStreamerMode(true); !got.Success {
		t.Fatalf("setting streamer mode: %+v", got)
	}
	before, err := os.ReadFile(filepath.Join(filepath.Dir(app.cfgPath), "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	app.emitLog("info", "secret remark")
	after, err := os.ReadFile(filepath.Join(filepath.Dir(app.cfgPath), "app.log"))
	if err != nil || string(after) != string(before) {
		t.Fatal("log changed in streamer mode")
	}
}

func TestAutomaticDedupGatesAndNeverClosesBattleNet(t *testing.T) {
	app, _ := newIsolatedApp(t)
	checkSeasonDedupFn = func(config.Config) refs.SeasonDedupStatus { return refs.SeasonDedupStatus{NeedsDedup: true} }
	calls := 0
	deduplicateFilesFn = func(cfg config.Config, _ func(string)) (refs.DedupResult, error) {
		calls++
		if cfg.AutoCloseBattleNet {
			t.Fatal("automatic task must never close Battle.net")
		}
		return refs.DedupResult{Season: "2.99", IdenticalFiles: 1, DeduplicatedBytes: 1234}, nil
	}
	cfg := app.GetConfig()
	cfg.AutoDedupOnSeasonUpdate = false
	cfg.AutoCloseBattleNet = true
	if got := app.SaveConfig(cfg); !got.Success {
		t.Fatalf("fixture: %+v", got)
	}
	if got := app.DeduplicateSeasonFilesAuto(); !got.Success || calls != 0 {
		t.Fatalf("disabled auto: %+v, calls=%d", got, calls)
	}
	cfg.AutoDedupOnSeasonUpdate = true
	if got := app.SaveConfig(cfg); !got.Success {
		t.Fatalf("fixture: %+v", got)
	}
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) {
		return []winapi.ProcessInfo{{Name: "Agent.exe", PID: 123}}, nil
	}
	if got := app.DeduplicateSeasonFilesAuto(); !got.Success || calls != 0 {
		t.Fatalf("busy auto: %+v, calls=%d", got, calls)
	}
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, errors.New("fake error") }
	if got := app.DeduplicateSeasonFilesAuto(); !got.Success || calls != 0 {
		t.Fatalf("unknown status auto: %+v, calls=%d", got, calls)
	}
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, nil }
	if got := app.DeduplicateSeasonFilesAuto(); !got.Success || calls != 1 {
		t.Fatalf("idle auto: %+v, calls=%d", got, calls)
	}
	if next := app.GetConfig(); !next.AutoCloseBattleNet || next.LastDedupSeason != "2.99" || next.LastDedupBytes != 1234 {
		t.Fatalf("wrong persisted configuration: %+v", next)
	}
}

func TestSnapshotMismatchRejectedBeforeProcessOrRegistry(t *testing.T) {
	app, base := newIsolatedApp(t)
	p := filepath.Join(base, "Battle.net.config")
	if err := os.WriteFile(p, []byte(`{"Client":{"SavedAccountNames":"current@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, autoClose := range []bool{false, true} {
		for _, target := range []struct{ account, region string }{{"other@example.com", "CN"}, {"current@example.com", "TW"}} {
			res := app.SaveAccountSnapshot(target.account, target.region, autoClose)
			if res.Success || !strings.Contains(res.Message, "不符") {
				t.Fatalf("mismatch not rejected: %+v", res)
			}
		}
	}
	if _, err := os.Stat(app.GetConfig().EffectiveSnapshotRoot()); !os.IsNotExist(err) {
		t.Fatalf("unexpected snapshot dir: %v", err)
	}
}
