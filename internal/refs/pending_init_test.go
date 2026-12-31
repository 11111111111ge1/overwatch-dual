package refs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func TestInstallWizardAcceptsSingleSource(t *testing.T) {
	restoreRefsHooks(t)
	base, _, _, _ := isolateWizardEnv(t)

	runtimeDir := filepath.Join(base, "runtime")
	_ = os.MkdirAll(runtimeDir, 0o755)
	launcherPath := filepath.Join(base, "Battle.net Launcher.exe")
	_ = os.WriteFile(launcherPath, []byte("exe"), 0o600)

	cnSource := filepath.Join(base, "src-cn")
	writeBuildInfo(t, cnSource, "cn", "2.26.0.1.156318N")

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = filepath.Join(runtimeDir, "Mount")
	cfg.Launcher = launcherPath
	cfg.CNSource = cnSource
	cfg.GlobalSource = filepath.Join(base, "missing-global")

	runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
		return "10.0.22631.0|True", 0, nil
	}
	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: false, MountPath: mountPath}
	}
	getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: `C:\`, FileSystem: "NTFS", FreeBytes: 100 << 30}
	}

	st := GetInstallWizardState(cfg)
	if !st.StepsDone[0] {
		t.Fatalf("expected step 1 done with single CN source, got done=%v", st.StepsDone)
	}
	if st.RecommendedStep != 2 {
		t.Fatalf("expected RecommendedStep=2, got %d", st.RecommendedStep)
	}
}

func TestSwitchAccountReFSPendingInitAndPromote(t *testing.T) {
	restoreRefsHooks(t)
	base, _, _, _ := isolateWizardEnv(t)

	runtimeDir := filepath.Join(base, "runtime")
	mountDir := filepath.Join(runtimeDir, "Mount")
	_ = os.MkdirAll(mountDir, 0o755)
	launcherPath := filepath.Join(base, "Battle.net Launcher.exe")
	_ = os.WriteFile(launcherPath, []byte("exe"), 0o600)

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = mountDir
	cfg.Launcher = launcherPath
	cfg.CNBranch = "cn"
	cfg.GlobalBranch = "kr"

	// Simulate single-source CN migration on ReFS:
	// activeDir (Overwatch) = cn, globalDir (Overwatch-Global) = cn (cloned placeholder), pendingGlobal = true
	writeBuildInfo(t, cfg.ActiveDir(), "cn", "2.26.0.1.156318N")
	writeBuildInfo(t, cfg.GlobalDir(), "cn", "2.26.0.1.156318N")
	if err := writePendingInitState(cfg, PendingInitState{PendingGlobal: true, SeedVersion: "CN"}); err != nil {
		t.Fatalf("writePendingInitState: %v", err)
	}

	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{
			Ready:       true,
			MountPath:   mountPath,
			FileSystem:  "ReFS",
			VolumeLabel: cfg.VolumeLabel,
		}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }

	// 1. First switch to Global should succeed even though Global's .build.info is still "cn"
	if err := SwitchAccount(cfg, "", "TW", true, func(string) {}); err != nil {
		t.Fatalf("expected pending Global switch to succeed, got: %v", err)
	}
	// Still pending because Battle.net hasn't updated it to "kr" yet
	if !readPendingInitState(cfg).PendingGlobal {
		t.Fatalf("expected PendingGlobal to remain true before branch updates to kr")
	}
	if err := SwitchAccount(cfg, "", "TW", true, func(string) {}); err != nil {
		t.Fatalf("repeat pending switch must not look for missing standby folder: %v", err)
	}
	if mode := ActiveGameMode(cfg, getVolumeInfoFn(cfg.MountRoot())); mode != "Global" {
		t.Fatalf("pending global activity was mislabeled %q", mode)
	}

	// 2. Simulate Battle.net finishing the incremental update on activeDir -> branch becomes "kr"
	writeBuildInfo(t, cfg.ActiveDir(), "kr", "2.26.0.1.156318")
	if err := SwitchAccount(cfg, "", "TW", true, func(string) {}); err != nil {
		t.Fatalf("expected promoted Global switch to succeed, got: %v", err)
	}
	if readPendingInitState(cfg).PendingGlobal {
		t.Fatalf("expected PendingGlobal to be cleared after active branch became kr")
	}
	if _, err := os.Stat(cfg.PendingInitStatePath()); !os.IsNotExist(err) {
		t.Fatalf("expected pending-init.json to be removed once all flags are false")
	}
}
