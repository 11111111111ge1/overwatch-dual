package refs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"overwatch-dual-gui/internal/battlenet"
	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func isolateWizardEnv(t *testing.T) (base, userProfile, localAppData, progData string) {
	t.Helper()
	base = t.TempDir()
	userProfile = filepath.Join(base, "UserProfile")
	localAppData = filepath.Join(base, "LocalAppData")
	progData = filepath.Join(base, "ProgramData")
	_ = os.MkdirAll(filepath.Join(userProfile, "Desktop"), 0o755)
	_ = os.MkdirAll(localAppData, 0o755)
	_ = os.MkdirAll(progData, 0o755)

	t.Setenv("USERPROFILE", userProfile)
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("APPDATA", filepath.Join(base, "AppData"))
	t.Setenv("ProgramData", progData)
	return base, userProfile, localAppData, progData
}

func TestInstallWizardStepProgression(t *testing.T) {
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

	refsRoot := filepath.Join(base, "refs-drive")
	activeDir := filepath.Join(refsRoot, "Overwatch")
	cnDir := filepath.Join(refsRoot, "Overwatch-CN")
	glDir := filepath.Join(refsRoot, "Overwatch-Global")

	activeDirFn = func(config.Config) string { return activeDir }
	cnDirFn = func(config.Config) string { return cnDir }
	globalDirFn = func(config.Config) string { return glDir }

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = filepath.Join(runtimeDir, "Mount")
	cfg.Launcher = launcherPath
	cfg.CNSource = cnSource
	cfg.GlobalSource = glSource

	devDriveSupported := false
	mountHostNTFS := false
	mountReady := false
	runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
		if devDriveSupported {
			return "10.0.22631.0|True", 0, nil
		}
		return "10.0.19045.0|False", 0, nil
	}
	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		if mountPath == cfg.MountRoot() {
			return winapi.VolumeInfo{
				Ready:       mountReady,
				MountPath:   mountPath,
				FileSystem:  "ReFS",
				VolumeLabel: cfg.VolumeLabel,
			}
		}
		return winapi.VolumeInfo{Ready: true, MountPath: mountPath, FileSystem: "NTFS", FreeBytes: 100 << 30}
	}
	getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
		fs := "exFAT"
		if mountHostNTFS {
			fs = "NTFS"
		}
		return winapi.VolumeInfo{Ready: true, MountPath: `C:\`, FileSystem: fs, FreeBytes: 100 << 30}
	}

	// Step 1 incomplete (DevDrive not supported)
	st := GetInstallWizardState(cfg)
	if st.RecommendedStep != 1 || st.StepsDone[0] || st.AllDone {
		t.Fatalf("expected RecommendedStep=1 when DevDrive unsupported, got step=%d done=%v", st.RecommendedStep, st.StepsDone)
	}

	// Step 1 still incomplete when mount host volume is not NTFS
	devDriveSupported = true
	st = GetInstallWizardState(cfg)
	if st.RecommendedStep != 1 || st.StepsDone[0] || st.Preflight.MountHostIsNTFS {
		t.Fatalf("expected RecommendedStep=1 when mount host is not NTFS, got step=%d done=%v", st.RecommendedStep, st.StepsDone)
	}

	// Step 1 done -> Step 2 recommended (VHDX missing / unmounted)
	mountHostNTFS = true
	st = GetInstallWizardState(cfg)
	if st.RecommendedStep != 2 || !st.StepsDone[0] || st.StepsDone[1] {
		t.Fatalf("expected RecommendedStep=2, got step=%d done=%v", st.RecommendedStep, st.StepsDone)
	}

	// Step 2 done -> Step 3 recommended (VHDX exists & mounted, not yet migrated)
	_ = os.WriteFile(cfg.VHDXPath(), []byte("vhdx"), 0o600)
	mountReady = true
	st = GetInstallWizardState(cfg)
	if st.RecommendedStep != 3 || !st.StepsDone[1] || st.StepsDone[2] {
		t.Fatalf("expected RecommendedStep=3, got step=%d done=%v", st.RecommendedStep, st.StepsDone)
	}

	// Step 3 done -> Step 4 recommended (2 valid folders on ReFS, ProductDB not yet registered)
	writeBuildInfo(t, activeDir, "cn", "2.26.0.1.156318N")
	writeBuildInfo(t, glDir, "kr", "2.26.0.1.156318")
	st = GetInstallWizardState(cfg)
	if st.RecommendedStep != 4 || !st.StepsDone[2] || st.StepsDone[3] {
		t.Fatalf("expected RecommendedStep=4, got step=%d done=%v", st.RecommendedStep, st.StepsDone)
	}

	// Step 4 done -> Step 5 recommended (ProductDB registered, shortcuts missing)
	dbDir := filepath.Join(progData, "Battle.net", "Agent")
	_ = os.MkdirAll(dbDir, 0o755)
	_ = os.WriteFile(filepath.Join(dbDir, "product.db"), productRecord("pro", activeDir), 0o600)
	st = GetInstallWizardState(cfg)
	if st.RecommendedStep != 5 || !st.StepsDone[3] || st.StepsDone[4] || st.AllDone {
		t.Fatalf("expected RecommendedStep=5 (not allDone), got step=%d done=%v allDone=%v", st.RecommendedStep, st.StepsDone, st.AllDone)
	}

	// Step 5 done -> AllDone=true (even if original sources are later deleted)
	desktop := filepath.Join(userProfile, "Desktop")
	_ = os.WriteFile(filepath.Join(desktop, "守望先锋-国服（ReFS）.lnk"), []byte("lnk"), 0o600)
	_ = os.WriteFile(filepath.Join(desktop, "守望先锋-国际服（ReFS）.lnk"), []byte("lnk"), 0o600)
	_ = os.RemoveAll(cnSource)
	_ = os.RemoveAll(glSource)

	st = GetInstallWizardState(cfg)
	if st.RecommendedStep != 5 || !st.AllDone {
		t.Fatalf("expected AllDone=true after migration+shortcuts even without sources, got step=%d done=%v allDone=%v",
			st.RecommendedStep, st.StepsDone, st.AllDone)
	}
}

func TestUninstallPreviewAndRunUninstall(t *testing.T) {
	restoreRefsHooks(t)
	base, userProfile, _, _ := isolateWizardEnv(t)

	runtimeDir := filepath.Join(base, "runtime")
	_ = os.MkdirAll(runtimeDir, 0o755)
	snapRoot := filepath.Join(base, "snapshots")
	cnSource := filepath.Join(base, "orig-cn-source")
	glSource := filepath.Join(base, "orig-gl-source")
	writeBuildInfo(t, cnSource, "cn", "2.26.0.1.156318N")
	writeBuildInfo(t, glSource, "kr", "2.26.0.1.156318")

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = filepath.Join(runtimeDir, "Mount")
	cfg.SnapshotRoot = snapRoot
	cfg.CNSource = cnSource
	cfg.GlobalSource = glSource
	_ = os.MkdirAll(cfg.MountDir, 0o755)

	// Create managed and unmanaged desktop shortcuts
	desktop := filepath.Join(userProfile, "Desktop")
	managed1 := filepath.Join(desktop, "守望先锋-国服（ReFS）.lnk")
	managed2 := filepath.Join(desktop, "守望先锋-TW-亚服小号.lnk")
	unmanaged := filepath.Join(desktop, "MyOtherApp.lnk")
	_ = os.WriteFile(managed1, []byte("lnk"), 0o600)
	_ = os.WriteFile(managed2, []byte("lnk"), 0o600)
	_ = os.WriteFile(unmanaged, []byte("lnk"), 0o600)

	// Create VHDX + diskpart temp file
	_ = os.WriteFile(cfg.VHDXPath(), []byte("fake-vhdx-data"), 0o600)
	dpFile := filepath.Join(runtimeDir, "create-vhd-diskpart.txt")
	_ = os.WriteFile(dpFile, []byte("diskpart"), 0o600)

	// Create a snapshot manifest
	snapDir := battlenet.SnapshotDir(snapRoot, "user@example.com", "CN")
	_ = os.MkdirAll(snapDir, 0o755)
	_ = os.WriteFile(filepath.Join(snapDir, "manifest.json"), []byte(`{"schemaVersion":2,"account":"user@example.com","region":"CN","updatedUtc":"2026-01-01T00:00:00Z"}`), 0o600)

	// Create local config & account book & log
	if err := config.Save(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := battlenet.SaveAccountBook([]battlenet.AccountEntry{{Account: "user@example.com", Region: "CN"}}); err != nil {
		t.Fatalf("save account book: %v", err)
	}
	appLog := filepath.Join(filepath.Dir(config.DefaultConfigPath()), "app.log")
	_ = os.WriteFile(appLog, []byte("log"), 0o600)

	mounted := true
	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{
			Ready:       mounted,
			MountPath:   mountPath,
			FileSystem:  "ReFS",
			VolumeLabel: cfg.VolumeLabel,
		}
	}
	listMatchingProcessesFn = func(names []string) ([]winapi.ProcessInfo, error) {
		return []winapi.ProcessInfo{
			{PID: 1, Name: "Battle.net.exe"},
			{PID: 2, Name: "Battle.net.exe"},
			{PID: 3, Name: "Agent.exe"},
		}, nil
	}
	waitUntilIdleFn = func(autoClose bool, timeout time.Duration, logFn func(string)) error {
		return nil
	}

	// 1. Verify UninstallPreview
	prev := GetUninstallPreview(cfg)
	if len(prev.Shortcuts) != 2 {
		t.Fatalf("expected 2 managed shortcuts, got %+v", prev.Shortcuts)
	}
	if !prev.VHDXExists || prev.VHDXSizeBytes != int64(len("fake-vhdx-data")) || !prev.Mounted || prev.MountDir != cfg.MountDir {
		t.Fatalf("unexpected VHDX preview: %+v", prev)
	}
	if !prev.ConfigDirExists || prev.SnapshotCount != 1 {
		t.Fatalf("unexpected config/snapshot preview: %+v", prev)
	}
	if len(prev.RunningProcesses) != 2 {
		t.Fatalf("expected 2 deduplicated running processes, got %+v", prev.RunningProcesses)
	}

	// 2. Empty options -> error
	if _, err := RunUninstall(cfg, UninstallOptions{}, func(string) {}); err == nil {
		t.Fatalf("expected error when no options selected")
	}

	// 3. DeleteVHDX refused when dismount fails (volume remains mounted or PS fails)
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		return 1, nil // simulate dismount failure
	}
	res, err := RunUninstall(cfg, UninstallOptions{DeleteVHDX: true}, func(string) {})
	if err == nil || res.Success {
		t.Fatalf("expected failure when VHDX dismount fails, got res=%+v err=%v", res, err)
	}
	if _, statErr := os.Stat(cfg.VHDXPath()); statErr != nil {
		t.Fatalf("VHDX must NOT be deleted when dismount fails: %v", statErr)
	}
	foundSkipMsg := false
	for _, e := range res.Errors {
		if strings.Contains(e, "跳过删除 VHDX") {
			foundSkipMsg = true
		}
	}
	if !foundSkipMsg {
		t.Errorf("expected error explaining VHDX deletion was skipped, got %+v", res.Errors)
	}

	// 4. Selective uninstall: remove only shortcuts & snapshots; VHDX, config, unmanaged shortcut & sources remain intact
	res, err = RunUninstall(cfg, UninstallOptions{RemoveShortcuts: true, RemoveSnapshots: true, SnapshotPlan: prev.SnapshotPlan}, func(string) {})
	if err != nil || !res.Success {
		t.Fatalf("selective uninstall failed: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(managed1); !os.IsNotExist(err) {
		t.Errorf("managed shortcut 1 should be removed")
	}
	if _, err := os.Stat(managed2); !os.IsNotExist(err) {
		t.Errorf("managed shortcut 2 should be removed")
	}
	if _, err := os.Stat(unmanaged); err != nil {
		t.Errorf("unmanaged shortcut must NOT be removed")
	}
	if _, err := os.Stat(snapRoot); !os.IsNotExist(err) {
		t.Errorf("snapshot root should be removed")
	}
	if _, err := os.Stat(cfg.VHDXPath()); err != nil {
		t.Errorf("VHDX should NOT be removed when unchecked")
	}
	if _, err := os.Stat(config.DefaultConfigPath()); err != nil {
		t.Errorf("config.json should NOT be removed when unchecked")
	}

	// 5. Successful dismount + delete VHDX + remove config; original sources still untouched!
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		mounted = false
		return 0, nil
	}
	res, err = RunUninstall(cfg, UninstallOptions{DeleteVHDX: true, RemoveConfig: true}, func(string) {})
	if err != nil || !res.Success {
		t.Fatalf("full cleanup failed: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(cfg.VHDXPath()); !os.IsNotExist(err) {
		t.Errorf("VHDX should be deleted after successful dismount")
	}
	if _, err := os.Stat(cfg.MountDir); !os.IsNotExist(err) {
		t.Errorf("empty mount folder should be removed after VHDX deletion")
	}
	if _, err := os.Stat(dpFile); !os.IsNotExist(err) {
		t.Errorf("diskpart temp file should be deleted with VHDX")
	}
	if _, err := os.Stat(config.DefaultConfigPath()); !os.IsNotExist(err) {
		t.Errorf("config.json should be deleted")
	}
	if _, err := os.Stat(battlenet.DefaultAccountBookPath()); !os.IsNotExist(err) {
		t.Errorf("accounts.json should be deleted")
	}
	if _, err := os.Stat(appLog); !os.IsNotExist(err) {
		t.Errorf("app.log should be deleted")
	}
	// Original game source directories MUST remain untouched
	if st := ReadBuildInfo(cnSource); !st.Exists || st.Branch != "cn" {
		t.Errorf("CNSource was unexpectedly modified: %+v", st)
	}
	if st := ReadBuildInfo(glSource); !st.Exists || st.Branch != "kr" {
		t.Errorf("GlobalSource was unexpectedly modified: %+v", st)
	}
}
