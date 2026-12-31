package refs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func TestResolveStorageMode(t *testing.T) {
	base := t.TempDir()

	t.Run("fresh auto picks refs when devdrive supported", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "fresh-win11")
		cfg.StorageMode = config.StorageModeAuto
		if got := ResolveStorageMode(cfg, true); got != config.StorageModeReFS {
			t.Fatalf("got %q, want refs", got)
		}
	})

	t.Run("fresh auto picks diff when devdrive unsupported (Win10)", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "fresh-win10")
		cfg.StorageMode = config.StorageModeAuto
		if got := ResolveStorageMode(cfg, false); got != config.StorageModeDiff {
			t.Fatalf("got %q, want diff", got)
		}
	})

	t.Run("fresh explicit diff overrides devdrive", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "explicit-diff")
		cfg.StorageMode = config.StorageModeDiff
		if got := ResolveStorageMode(cfg, true); got != config.StorageModeDiff {
			t.Fatalf("got %q, want diff", got)
		}
	})

	t.Run("existing disk files take precedence", func(t *testing.T) {
		dirDiff := filepath.Join(base, "deployed-diff")
		_ = os.MkdirAll(dirDiff, 0o755)
		cfgDiff := config.DefaultConfig()
		cfgDiff.RuntimeDir = dirDiff
		cfgDiff.StorageMode = config.StorageModeAuto
		_ = os.WriteFile(cfgDiff.BaseVHDXPath(), []byte("base"), 0o600)
		if got := ResolveStorageMode(cfgDiff, true); got != config.StorageModeDiff {
			t.Fatalf("expected diff from existing Base VHDX, got %q", got)
		}

		dirReFS := filepath.Join(base, "deployed-refs")
		_ = os.MkdirAll(dirReFS, 0o755)
		cfgReFS := config.DefaultConfig()
		cfgReFS.RuntimeDir = dirReFS
		cfgReFS.StorageMode = config.StorageModeAuto
		_ = os.WriteFile(cfgReFS.VHDXPath(), []byte("refs"), 0o600)
		if got := ResolveStorageMode(cfgReFS, false); got != config.StorageModeReFS {
			t.Fatalf("expected refs from existing ReFS VHDX, got %q", got)
		}
	})
}

func TestCreateVHDXAutoFallback(t *testing.T) {
	restoreRefsHooks(t)

	t.Run("Win10 unsupported DevDrive directly creates NTFS Base VHDX", func(t *testing.T) {
		base := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "win10")
		cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
		cfg.StorageMode = config.StorageModeAuto

		runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
			return "10.0.19045.0|False", 0, nil
		}
		getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"}
		}
		mounted := false
		getVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: mounted, MountPath: path, FileSystem: "NTFS", VolumeLabel: cfg.VolumeLabel}
		}
		var captured string
		runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
			raw, _ := os.ReadFile(scriptPath)
			captured = string(raw)
			_ = os.WriteFile(cfg.BaseVHDXPath(), []byte("base-ntfs"), 0o600)
			mounted = true
			return 0, nil
		}

		if err := CreateVHDX(cfg, func(string) {}); err != nil {
			t.Fatalf("CreateVHDX failed on Win10 fallback: %v", err)
		}
		if !strings.Contains(captured, "-FileSystem NTFS") || strings.Contains(captured, "-DevDrive") {
			t.Fatalf("expected NTFS base script without -DevDrive, got:\n%s", captured)
		}
		if DetectedStorageMode(cfg) != config.StorageModeDiff {
			t.Fatalf("expected detected mode diff, got %q", DetectedStorageMode(cfg))
		}
	})

	t.Run("Win11 ReFS failure in elevated script falls back to NTFS Base VHDX", func(t *testing.T) {
		base := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "win11-fallback")
		cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
		cfg.StorageMode = config.StorageModeAuto

		runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
			return "10.0.22631.0|True", 0, nil
		}
		getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"}
		}
		mountedFS := ""
		mounted := false
		getVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: mounted, MountPath: path, FileSystem: mountedFS, VolumeLabel: cfg.VolumeLabel}
		}
		var captured string
		runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
			raw, _ := os.ReadFile(scriptPath)
			captured = string(raw)
			// Simulate script catching ReFS failure and creating Base NTFS VHDX instead
			_ = os.WriteFile(cfg.BaseVHDXPath(), []byte("base-fallback"), 0o600)
			mountedFS = "NTFS"
			mounted = true
			return 0, nil
		}

		var logs []string
		if err := CreateVHDX(cfg, func(m string) { logs = append(logs, m) }); err != nil {
			t.Fatalf("CreateVHDX auto-fallback failed: %v", err)
		}
		if !strings.Contains(captured, "-DevDrive") || !strings.Contains(captured, "New-OverwatchVHDX -targetVhd $baseVhd -fs 'NTFS'") {
			t.Fatalf("expected combined ReFS+fallback script, got:\n%s", captured)
		}
		if DetectedStorageMode(cfg) != config.StorageModeDiff {
			t.Fatalf("expected detected mode diff after fallback, got %q", DetectedStorageMode(cfg))
		}
	})

	t.Run("Only fresh empty ReFS volumes may fall back, preserving the original", func(t *testing.T) {
		base := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "clone-fallback")
		cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
		cfg.StorageMode = config.StorageModeAuto
		_ = os.MkdirAll(cfg.MountDir, 0o755)
		_ = os.WriteFile(cfg.VHDXPath(), []byte("refs-vhdx"), 0o600)

		waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
		activeDirFn = func(c config.Config) string { return c.ActiveDir() }
		cnDirFn = func(c config.Config) string { return c.CNDir() }
		globalDirFn = func(c config.Config) string { return c.GlobalDir() }

		volFS := "ReFS"
		freeBytes := uint64(100 << 30)
		getVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: true, MountPath: path, FileSystem: volFS, VolumeLabel: cfg.VolumeLabel, FreeBytes: freeBytes}
		}
		// Simulate robocopy actually copying the full 64 MiB (delta = 64 MiB -> block clone NOT working!)
		runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
			if strings.EqualFold(exe, "robocopy.exe") && len(args) >= 2 {
				src := filepath.Join(args[0], "test.bin")
				dst := filepath.Join(args[1], "test.bin")
				if err := copyFile(src, dst); err != nil {
					return "", 16, err
				}
				freeBytes -= 64 << 20
				return "", 1, nil
			}
			return "", 0, nil
		}
		mounted := true
		getVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: mounted, MountPath: path, FileSystem: volFS, VolumeLabel: cfg.VolumeLabel, FreeBytes: freeBytes}
		}
		getHostVolumeInfoFn = func(string) winapi.VolumeInfo { return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"} }
		calls := 0
		runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
			calls++
			if calls == 1 {
				mounted = false
				return 0, nil
			}
			_ = os.WriteFile(cfg.BaseVHDXPath(), []byte("base-ntfs"), 0o600)
			mounted = true
			volFS = "NTFS"
			return 0, nil
		}
		if _, err := TestBlockClone(cfg, func(string) {}); err == nil || calls != 0 {
			t.Fatal("standalone test must never replace an existing image")
		}
		p := filepath.Join(cfg.MountDir, "unrelated.txt")
		if err := os.WriteFile(p, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := fallbackReFSToDiffVHDX(cfg, func(string) {}); err == nil || calls != 0 {
			t.Fatal("must not touch nonempty mount")
		}
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		summary, err := testBlockCloneLocked(cfg, true, func(string) {})
		if err != nil || calls != 2 || DetectedStorageMode(cfg) != config.StorageModeDiff || !strings.Contains(summary, "差分 VHDX") {
			t.Fatalf("fresh fallback: %v %d %s", err, calls, summary)
		}
		backups, _ := filepath.Glob(cfg.VHDXPath() + ".preserved-*")
		if len(backups) != 1 {
			t.Fatal("expected preserved disk")
		}
		data, err := os.ReadFile(backups[0])
		if err != nil || string(data) != "refs-vhdx" {
			t.Fatalf("backup: %q, %v", data, err)
		}
	})

	t.Run("TestBlockClone negative delta (background trim freed space) passes without fallback", func(t *testing.T) {
		base := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "clone-neg-delta")
		cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
		cfg.StorageMode = config.StorageModeAuto
		_ = os.MkdirAll(cfg.MountDir, 0o755)
		_ = os.WriteFile(cfg.VHDXPath(), []byte("refs-vhdx"), 0o600)

		waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
		freeBytes := uint64(100 << 30)
		getVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: true, MountPath: path, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel, FreeBytes: freeBytes}
		}
		// Simulate robocopy block-cloning while ReFS background trim increases freeBytes by 2 MiB (delta = -2 MiB)
		runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
			if strings.EqualFold(exe, "robocopy.exe") && len(args) >= 2 {
				src := filepath.Join(args[0], "test.bin")
				dst := filepath.Join(args[1], "test.bin")
				if err := copyFile(src, dst); err != nil {
					return "", 16, err
				}
				freeBytes += 2 << 20
				return "", 1, nil
			}
			return "", 0, nil
		}
		fallbackInvoked := false
		runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
			fallbackInvoked = true
			return 0, nil
		}

		summary, err := TestBlockClone(cfg, func(string) {})
		if err != nil {
			t.Fatalf("expected negative delta to pass TestBlockClone, got err=%v", err)
		}
		if fallbackInvoked || DetectedStorageMode(cfg) != config.StorageModeReFS {
			t.Fatalf("negative delta must NOT trigger diff fallback: invoked=%v mode=%q", fallbackInvoked, DetectedStorageMode(cfg))
		}
		if !strings.Contains(summary, "写时复制隔离通过") {
			t.Fatalf("unexpected summary: %s", summary)
		}
	})
}

func TestOverlayDiffTreeZeroWriteIdentical(t *testing.T) {
	base := t.TempDir()
	srcRoot := filepath.Join(base, "global-src")
	dstRoot := filepath.Join(base, "diff-dst")

	// Prepare source (Global)
	_ = os.MkdirAll(filepath.Join(srcRoot, "Data", "data"), 0o755)
	_ = os.WriteFile(filepath.Join(srcRoot, "Data", "data", "data.000"), []byte("HUGE-IDENTICAL-CASC-PAYLOAD"), 0o600)
	_ = os.WriteFile(filepath.Join(srcRoot, "Overwatch.exe"), []byte("GLOBAL-BINARY-NEW"), 0o600)
	_ = os.WriteFile(filepath.Join(srcRoot, "global-only.dat"), []byte("ONLY-IN-GLOBAL"), 0o600)

	// Prepare destination (initial CN copy inside diff VHDX)
	_ = os.MkdirAll(filepath.Join(dstRoot, "Data", "data"), 0o755)
	_ = os.MkdirAll(filepath.Join(dstRoot, "cn-extra-dir"), 0o755)
	sameDst := filepath.Join(dstRoot, "Data", "data", "data.000")
	_ = os.WriteFile(sameDst, []byte("HUGE-IDENTICAL-CASC-PAYLOAD"), 0o600)
	// Set an older mtime on identical file to prove overlayDiffTree does NOT rewrite or touch it!
	oldTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	_ = os.Chtimes(sameDst, oldTime, oldTime)

	_ = os.WriteFile(filepath.Join(dstRoot, "Overwatch.exe"), []byte("CN-BINARY-OLD----"), 0o600) // same size, different bytes
	_ = os.WriteFile(filepath.Join(dstRoot, "cn-extra-dir", "cn-only.dat"), []byte("CN-ONLY"), 0o600)

	copied, skipped, deleted, err := overlayDiffTree(srcRoot, dstRoot, func(string) {})
	if err != nil {
		t.Fatalf("overlayDiffTree error: %v", err)
	}
	if skipped != 1 || copied != 2 || deleted != 1 {
		t.Fatalf("unexpected counts: copied=%d skipped=%d deleted=%d (want 2, 1, 1)", copied, skipped, deleted)
	}

	// Identical file mtime must remain untouched (proving zero writes to differencing disk)
	fi, err := os.Stat(sameDst)
	if err != nil || !fi.ModTime().Equal(oldTime) {
		t.Fatalf("identical file should not have been rewritten: err=%v mtime=%v want=%v", err, fi.ModTime(), oldTime)
	}

	// Changed & new files must match Global source
	if got, _ := os.ReadFile(filepath.Join(dstRoot, "Overwatch.exe")); string(got) != "GLOBAL-BINARY-NEW" {
		t.Errorf("Overwatch.exe not updated: %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(dstRoot, "global-only.dat")); string(got) != "ONLY-IN-GLOBAL" {
		t.Errorf("global-only.dat missing: %q", string(got))
	}
	// Extra CN-only file & empty parent dir must be removed
	if _, err := os.Stat(filepath.Join(dstRoot, "cn-extra-dir")); !os.IsNotExist(err) {
		t.Errorf("expected empty cn-extra-dir to be pruned")
	}
}

func TestMountDiffVHDXGuardsAndSwitchAccount(t *testing.T) {
	restoreRefsHooks(t)
	base, _, _, progData := isolateWizardEnv(t)

	runtimeDir := filepath.Join(base, "runtime")
	mountDir := filepath.Join(runtimeDir, "Mount")
	launcherPath := filepath.Join(base, "Battle.net Launcher.exe")
	_ = os.MkdirAll(mountDir, 0o755)
	_ = os.WriteFile(launcherPath, []byte("exe"), 0o600)

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = mountDir
	cfg.Launcher = launcherPath

	writeVHDXHeaderFixture(t, cfg.BaseVHDXPath())
	writeVHDXHeaderFixture(t, cfg.CNVHDXPath())
	writeVHDXHeaderFixture(t, cfg.GlobalVHDXPath())
	if err := writeMigrationRecord(cfg, cfg.DiffStatePath(), true); err != nil {
		t.Fatal(err)
	}

	getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"}
	}

	// Must refuse mounting Base VHDX directly once differencing children exist
	if err := MountDiffVHDX(cfg, "Base", func(string) {}); err == nil || !strings.Contains(err.Error(), "禁止直接挂载") {
		t.Fatalf("expected error refusing direct Base mount when children exist, got: %v", err)
	}

	// SwitchAccount in diff mode: when already on CN, skips UAC completely!
	activeDir := filepath.Join(mountDir, "Overwatch")
	writeBuildInfo(t, activeDir, "cn", "2.26.0.1.156318N")
	dbDir := filepath.Join(progData, "Battle.net", "Agent")
	_ = os.MkdirAll(dbDir, 0o755)
	_ = os.WriteFile(filepath.Join(dbDir, "product.db"), productRecord("pro", activeDir), 0o600)

	getVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: path, FileSystem: "NTFS", VolumeLabel: cfg.VolumeLabel}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, nil }

	uacCalls := 0
	var lastScript string
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		uacCalls++
		raw, _ := os.ReadFile(scriptPath)
		lastScript = string(raw)
		// Simulate mounting Global child VHDX
		mountedImagesFn = func(config.Config, winapi.VolumeInfo) (mountedImages, error) {
			return mountedImages{leaf: cfg.GlobalVHDXPath(), parent: cfg.BaseVHDXPath()}, nil
		}
		writeBuildInfo(t, activeDir, "kr", "2.26.0.1.156318")
		return 0, nil
	}

	// Switch to CN with noLaunch=true while already CN -> 0 UAC calls!
	if err := SwitchAccount(cfg, "", "CN", true, func(string) {}); err != nil {
		t.Fatalf("SwitchAccount CN (already active) failed: %v", err)
	}
	if uacCalls != 0 {
		t.Fatalf("expected 0 UAC calls when already on CN diff VHDX, got %d", uacCalls)
	}

	// Switch to TW (Global) -> 1 UAC call, enforces Base read-only and mounts Global child!
	if err := SwitchAccount(cfg, "", "TW", true, func(string) {}); err != nil {
		t.Fatalf("SwitchAccount TW failed: %v", err)
	}
	if uacCalls != 1 {
		t.Fatalf("expected 1 UAC call to swap CN->Global diff VHDX, got %d", uacCalls)
	}
	if !strings.Contains(lastScript, "IsReadOnly=$true") || !strings.Contains(lastScript, "Overwatch-Global.vhdx") {
		t.Fatalf("expected diff mount script to enforce Base read-only and mount Global child:\n%s", lastScript)
	}
}

func TestDiffWizardProgressionAndUninstallReadOnlyBase(t *testing.T) {
	restoreRefsHooks(t)
	base, userProfile, _, progData := isolateWizardEnv(t)

	runtimeDir := filepath.Join(base, "runtime")
	_ = os.MkdirAll(runtimeDir, 0o755)
	launcherPath := filepath.Join(base, "Battle.net Launcher.exe")
	_ = os.WriteFile(launcherPath, []byte("exe"), 0o600)

	cnSource := filepath.Join(base, "src-cn")
	glSource := filepath.Join(base, "src-gl")
	writeBuildInfo(t, cnSource, "cn", "2.26.0.1.156318N")
	writeBuildInfo(t, glSource, "kr", "2.26.0.1.156318")

	activeDir := filepath.Join(base, "diff-mount", "Overwatch")
	activeDirFn = func(config.Config) string { return activeDir }

	cfg := config.DefaultConfig()
	cfg.StorageMode = config.StorageModeAuto
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = filepath.Join(runtimeDir, "Mount")
	cfg.Launcher = launcherPath
	cfg.CNSource = cnSource
	cfg.GlobalSource = glSource

	// Simulate Win 10 (DevDrive unsupported!)
	runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
		return "10.0.19045.0|False", 0, nil
	}
	getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS", FreeBytes: 150 << 30}
	}
	mounted := false
	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{
			Ready:       mounted,
			MountPath:   mountPath,
			FileSystem:  "NTFS",
			VolumeLabel: cfg.VolumeLabel,
		}
	}

	// Step 1 MUST pass on Win 10 in auto mode (switches to diff mode) -> RecommendedStep == 2
	st := GetInstallWizardState(cfg)
	if st.StorageMode != config.StorageModeDiff || !st.StepsDone[0] || st.RecommendedStep != 2 {
		t.Fatalf("expected Win10 auto mode to pass Step 1 with diff mode, got mode=%q step=%d done=%v",
			st.StorageMode, st.RecommendedStep, st.StepsDone)
	}

	// Step 2 done: Base VHDX created & mounted -> RecommendedStep == 3
	writeVHDXHeaderFixture(t, cfg.BaseVHDXPath())
	mounted = true
	st = GetInstallWizardState(cfg)
	if !st.VHDXReady || st.DualMigrated || st.RecommendedStep != 3 {
		t.Fatalf("expected RecommendedStep=3 after Base VHDX mounted, got %+v", st)
	}

	// Step 3 done: Base (Read-Only!) + CN + Global + diff-state.json -> RecommendedStep == 4
	_ = os.Chmod(cfg.BaseVHDXPath(), 0o444)
	writeVHDXHeaderFixture(t, cfg.CNVHDXPath())
	writeVHDXHeaderFixture(t, cfg.GlobalVHDXPath())
	if err := writeMigrationRecord(cfg, cfg.DiffStatePath(), true); err != nil {
		t.Fatal(err)
	}
	mountedImagesFn = func(config.Config, winapi.VolumeInfo) (mountedImages, error) {
		return mountedImages{leaf: cfg.GlobalVHDXPath(), parent: cfg.BaseVHDXPath()}, nil
	}
	writeBuildInfo(t, activeDir, "kr", "2.26.0.1.156318")
	st = GetInstallWizardState(cfg)
	if !st.DualMigrated || st.RecommendedStep != 4 {
		t.Fatalf("expected RecommendedStep=4 after diff migration, got %+v", st)
	}

	// Check SeasonDedup in diff mode returns clean non-error diff status
	dedupSt := CheckSeasonDedup(cfg)
	if dedupSt.StorageMode != config.StorageModeDiff || dedupSt.Ready || dedupSt.NeedsDedup {
		t.Fatalf("unexpected CheckSeasonDedup in diff mode: %+v", dedupSt)
	}

	// Step 4 & 5 done -> AllDone == true
	dbDir := filepath.Join(progData, "Battle.net", "Agent")
	_ = os.MkdirAll(dbDir, 0o755)
	_ = os.WriteFile(filepath.Join(dbDir, "product.db"), productRecord("pro", activeDir), 0o600)
	desktop := filepath.Join(userProfile, "Desktop")
	_ = os.WriteFile(filepath.Join(desktop, "守望先锋-国服（差分VHDX）.lnk"), []byte("lnk"), 0o600)
	_ = os.WriteFile(filepath.Join(desktop, "守望先锋-国际服（差分VHDX）.lnk"), []byte("lnk"), 0o600)
	st = GetInstallWizardState(cfg)
	if !st.AllDone || !st.ShortcutsReady {
		t.Fatalf("expected AllDone=true for Win10 diff deployment, got done=%v allDone=%v", st.StepsDone, st.AllDone)
	}

	// Uninstall must dismount and delete ALL 3 VHDXs (including Read-Only Base!) + diff-state.json + shortcuts
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, nil }
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		mounted = false
		return 0, nil
	}

	prev := GetUninstallPreview(cfg)
	if prev.StorageMode != config.StorageModeDiff || len(prev.VHDXFiles) != 3 || len(prev.Shortcuts) != 2 {
		t.Fatalf("unexpected diff UninstallPreview: %+v", prev)
	}

	res, err := RunUninstall(cfg, UninstallOptions{RemoveShortcuts: true, DeleteVHDX: true}, func(string) {})
	if err != nil || !res.Success {
		t.Fatalf("diff RunUninstall failed: res=%+v err=%v", res, err)
	}
	for _, f := range []string{cfg.BaseVHDXPath(), cfg.CNVHDXPath(), cfg.GlobalVHDXPath(), cfg.DiffStatePath()} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("expected %s to be deleted during uninstall", f)
		}
	}
}
