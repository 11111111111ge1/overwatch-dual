package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"overwatch-dual-gui/internal/winapi"
)

func restoreAppHooks(t *testing.T) {
	t.Helper()
	origList := listMatchingProcessesFn
	origCreate := getProcessCreationTimeFn
	origKill := forceKillProcessesFn
	origEmit := eventsEmitFn
	origUnmin := windowUnminimiseFn
	origShow := windowShowFn
	origThresh := neacStallThreshold
	origPoll := neacPollInterval
	origDelay := neacInitialDelay

	t.Cleanup(func() {
		listMatchingProcessesFn = origList
		getProcessCreationTimeFn = origCreate
		forceKillProcessesFn = origKill
		eventsEmitFn = origEmit
		windowUnminimiseFn = origUnmin
		windowShowFn = origShow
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
		mu             sync.Mutex
		currentProcs   []winapi.ProcessInfo
		creationTimes  = map[uint32]time.Time{}
		unminimiseCnt  int
		showCnt        int
		stalledCh      = make(chan map[string]any, 4)
		clearedCh      = make(chan map[string]any, 4)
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
