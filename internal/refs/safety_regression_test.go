package refs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"overwatch-dual-gui/internal/battlenet"
	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func isolatedStorageConfig(t *testing.T) config.Config {
	t.Helper()
	base, _, _, _ := isolateWizardEnv(t)
	cfg := config.DefaultConfig()
	cfg.RuntimeDir = filepath.Join(base, "runtime")
	cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
	cfg.SnapshotRoot = filepath.Join(base, "snapshots")
	cfg.Launcher = filepath.Join(base, "Battle.net Launcher.exe")
	cfg.BattleNetConfigPath = filepath.Join(base, "Battle.net.config")
	for _, dir := range []string{cfg.MountDir, cfg.SnapshotRoot} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cfg.Launcher, []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestUninstallSnapshotPlanAndUnknownFiles(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	getVolumeInfoFn = func(string) winapi.VolumeInfo { return winapi.VolumeInfo{} }
	getAutoMountStatusFn = func(string) AutoMountStatus { return AutoMountStatus{} }
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, nil }

	unknown := filepath.Join(cfg.SnapshotRoot, "notes.txt")
	if err := os.WriteFile(unknown, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	prev := GetUninstallPreview(cfg)
	if prev.SnapshotCount != 0 || prev.SnapshotPlan == "" {
		t.Fatalf("zero preview: %+v", prev)
	}
	if _, err := RunUninstall(cfg, UninstallOptions{RemoveSnapshots: true}, func(string) {}); err == nil {
		t.Fatal("missing preview fingerprint must block cleanup")
	}
	if res, err := RunUninstall(cfg, UninstallOptions{RemoveSnapshots: true, SnapshotPlan: prev.SnapshotPlan}, func(string) {}); err != nil || !res.Success {
		t.Fatalf("zero snapshots: %v %+v", err, res)
	}

	dir := battlenet.SnapshotDir(cfg.SnapshotRoot, "test@example.invalid", "CN")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "manifest.json")
	raw := func(stamp string) []byte {
		return []byte(fmt.Sprintf(`{"schemaVersion":2,"account":"test@example.invalid","region":"CN","updatedUtc":%q}`, stamp))
	}
	if err := os.WriteFile(manifest, raw("2026-01-01T00:00:00Z"), 0600); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(dir, "not-managed.txt")
	if err := os.WriteFile(notes, []byte("keep too"), 0600); err != nil {
		t.Fatal(err)
	}
	prev = GetUninstallPreview(cfg)
	if prev.SnapshotCount != 1 {
		t.Fatalf("one snapshot preview: %+v", prev)
	}
	if err := os.WriteFile(manifest, raw("2026-01-02T00:00:00Z"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunUninstall(cfg, UninstallOptions{RemoveSnapshots: true, SnapshotPlan: prev.SnapshotPlan}, func(string) {}); err == nil {
		t.Fatal("changed manifest must invalidate old preview")
	}
	if _, err := os.Stat(manifest); err != nil {
		t.Fatal("manifest was removed despite stale plan")
	}
	prev = GetUninstallPreview(cfg)
	if _, err := RunUninstall(cfg, UninstallOptions{RemoveSnapshots: true, SnapshotPlan: prev.SnapshotPlan}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{unknown, notes} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("unrelated file removed: %s: %v", f, err)
		}
	}
	if _, err := os.Stat(manifest); !os.IsNotExist(err) {
		t.Fatalf("manifest should be gone: %v", err)
	}

	cfg.SnapshotRoot = filepath.Join(cfg.RuntimeDir, "snapshots")
	if prev := GetUninstallPreview(cfg); prev.SnapshotWarning == "" || prev.SnapshotPlan != "" {
		t.Fatalf("overlapping runtime path accepted: %+v", prev)
	}
}

func TestUninstallLockedChildRetainsBaseAndConfig(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{cfg.BaseVHDXPath(), cfg.CNVHDXPath(), cfg.GlobalVHDXPath()} {
		if err := os.WriteFile(p, []byte("placeholder"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(cfg.BaseVHDXPath(), 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfg.BaseVHDXPath(), 0600) })
	if err := writeMigrationRecord(cfg, cfg.DiffStatePath(), true); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(cfg.CNVHDXPath())
	if err != nil {
		t.Fatal(err)
	}
	// Deny delete sharing on a plain temporary file, never open a VHD.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	getVolumeInfoFn = func(string) winapi.VolumeInfo { return winapi.VolumeInfo{} }
	runElevatedPowerShellFn = func(string, []string, bool) (int, error) { return 0, nil }
	res, err := RunUninstall(cfg, UninstallOptions{DeleteVHDX: true, RemoveConfig: true}, func(string) {})
	if err == nil || res.Success {
		t.Fatalf("locked child unexpectedly removed: %+v", res)
	}
	for _, p := range []string{cfg.CNVHDXPath(), cfg.GlobalVHDXPath(), cfg.BaseVHDXPath(), cfg.DiffStatePath(), config.DefaultConfigPath()} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("recovery file lost: %s %v", p, err)
		}
	}
	if st, err := os.Stat(cfg.BaseVHDXPath()); err != nil || st.Mode().Perm()&0200 != 0 {
		t.Fatalf("parent read-only bit lost: %v", err)
	}
}

func TestDeploymentLocksBothPaths(t *testing.T) {
	cfg := isolatedStorageConfig(t)
	release, err := LockDeployment(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	sameMount := cfg
	sameMount.RuntimeDir = filepath.Join(filepath.Dir(cfg.RuntimeDir), "another-runtime")
	sameDisk := cfg
	sameDisk.MountDir = filepath.Join(cfg.RuntimeDir, "AnotherMount")
	for _, conflict := range []config.Config{cfg, sameMount, sameDisk} {
		if unlock, err := LockDeployment(conflict); err == nil {
			unlock()
			t.Fatal("accepted conflicting lock")
		}
	}
	independent := sameMount
	independent.MountDir = filepath.Join(independent.RuntimeDir, "Mount")
	if unlock, err := LockDeployment(independent); err != nil {
		t.Fatalf("unrelated deployment blocked: %v", err)
	} else {
		unlock()
	}
}

func TestMigrationCompletionIsFailClosed(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	getVolumeInfoFn = func(string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	writeBuildInfo(t, cfg.CNDir(), cfg.CNBranch, "2.26")
	writeBuildInfo(t, cfg.GlobalDir(), cfg.CNBranch, "2.26")
	if IsReFSMigrated(cfg) {
		t.Fatal("standby folders alone must not certify migration")
	}
	if err := os.Rename(cfg.CNDir(), cfg.ActiveDir()); err != nil {
		t.Fatal(err)
	}
	writeBuildInfo(t, cfg.GlobalDir(), cfg.GlobalBranch, "2.26")
	if !IsReFSMigrated(cfg) {
		t.Fatal("valid legacy layout rejected")
	}
	if err := writeMigrationRecord(cfg, refsMigrationPath(cfg), false); err != nil {
		t.Fatal(err)
	}
	if IsReFSMigrated(cfg) || refsLayout(cfg) != "Unknown" {
		t.Fatal("incomplete record accepted")
	}
	if err := writeMigrationRecord(cfg, refsMigrationPath(cfg), true); err != nil {
		t.Fatal(err)
	}
	if !IsReFSMigrated(cfg) {
		t.Fatal("complete record + layout rejected")
	}
	if err := os.WriteFile(cfg.PendingInitStatePath(), []byte(`{"pendingCN":true,"pendingGlobal":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if IsReFSMigrated(cfg) {
		t.Fatal("corrupt pending state accepted")
	}
	if err := os.Remove(cfg.PendingInitStatePath()); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{cfg.BaseVHDXPath(), cfg.CNVHDXPath(), cfg.GlobalVHDXPath()} {
		if err := os.WriteFile(p, []byte("fake"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Truncate(cfg.GlobalVHDXPath(), 17<<20); err != nil {
		t.Fatal(err)
	}
	if IsDiffMigrated(cfg) {
		t.Fatal("17MiB fake child without marker accepted")
	}
	if err := writeMigrationRecord(cfg, cfg.DiffStatePath(), true); err != nil {
		t.Fatal(err)
	}
	if IsDiffMigrated(cfg) {
		t.Fatal("plausible complete marker with fake image accepted")
	}
	for _, raw := range []string{`{}`, `{"cnBranch":"cn","globalBranch":"kr","migratedAt":"not a date"}`} {
		if err := os.WriteFile(cfg.DiffStatePath(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if IsDiffMigrated(cfg) {
			t.Fatal("invalid diff marker accepted")
		}
	}
}

func TestPendingDiffChildIdentityBothDirections(t *testing.T) {
	for _, seed := range []string{"CN", "Global"} {
		t.Run(seed, func(t *testing.T) {
			restoreRefsHooks(t)
			cfg := isolatedStorageConfig(t)
			for _, p := range []string{cfg.BaseVHDXPath(), cfg.CNVHDXPath(), cfg.GlobalVHDXPath()} {
				writeVHDXHeaderFixture(t, p)
			}
			if err := writeMigrationRecord(cfg, cfg.DiffStatePath(), true); err != nil {
				t.Fatal(err)
			}
			if err := writePendingInitState(cfg, PendingInitState{PendingCN: seed == "Global", PendingGlobal: seed == "CN", SeedVersion: seed}); err != nil {
				t.Fatal(err)
			}
			active, other, seedBranch, seedRegion, otherRegion := seed, "Global", cfg.CNBranch, "CN", "TW"
			if seed == "Global" {
				other, seedBranch, seedRegion, otherRegion = "CN", cfg.GlobalBranch, "TW", "CN"
			}
			writeBuildInfo(t, cfg.ActiveDir(), seedBranch, "2.26")
			getVolumeInfoFn = func(string) winapi.VolumeInfo {
				return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS", VolumeLabel: cfg.VolumeLabel}
			}
			getHostVolumeInfoFn = func(string) winapi.VolumeInfo { return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"} }
			waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
			mountedImagesFn = func(config.Config, winapi.VolumeInfo) (mountedImages, error) {
				path := cfg.CNVHDXPath()
				if active == "Global" {
					path = cfg.GlobalVHDXPath()
				}
				return mountedImages{leaf: path, parent: cfg.BaseVHDXPath()}, nil
			}
			calls := 0
			runElevatedPowerShellFn = func(path string, _ []string, _ bool) (int, error) {
				script, err := os.ReadFile(path)
				if err != nil {
					return 1, err
				}
				switch {
				case strings.Contains(string(script), "$targetVhd='"+escapePS(cfg.CNVHDXPath())+"'"):
					active = "CN"
				case strings.Contains(string(script), "$targetVhd='"+escapePS(cfg.GlobalVHDXPath())+"'"):
					active = "Global"
				default:
					return 1, fmt.Errorf("unexpected target script")
				}
				calls++
				return 0, nil
			}
			for i, region := range []string{otherRegion, otherRegion, seedRegion, seedRegion, otherRegion} {
				expected := other
				if region == seedRegion {
					expected = seed
				}
				if err := SwitchAccount(cfg, "", region, true, func(string) {}); err != nil {
					t.Fatalf("switch %d: %v", i, err)
				}
				if got := ActiveGameMode(cfg, getVolumeInfoFn(cfg.MountRoot())); got != expected {
					t.Fatalf("switch %d: active %s want %s", i, got, expected)
				}
			}
			if calls != 3 {
				t.Fatalf("expected three actual remounts, got %d", calls)
			}
			if !readPendingInitState(cfg).isPending(other) {
				t.Fatal("pending branch cleared too early")
			}
		})
	}
}

func TestDedupCopyProbeFailureDoesNotReplace(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	writeBuildInfo(t, cfg.ActiveDir(), cfg.CNBranch, "2.26")
	writeBuildInfo(t, cfg.GlobalDir(), cfg.GlobalBranch, "2.26")
	for _, dir := range []string{cfg.ActiveDir(), cfg.GlobalDir()} {
		if err := os.WriteFile(filepath.Join(dir, "shared.bin"), make([]byte, 8192), 0600); err != nil {
			t.Fatal(err)
		}
	}
	getVolumeInfoFn = func(string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel, FreeBytes: 100 << 30}
	}
	oldProbe := probeDedupCopyFn
	t.Cleanup(func() { probeDedupCopyFn = oldProbe })
	probeDedupCopyFn = func(config.Config) error { return fmt.Errorf("probe failure") }
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	replaceFileAtomicFn = func(string, string) error { t.Fatal("replaced gameplay file after failed probe"); return nil }
	if _, err := DeduplicateIdenticalFiles(cfg, func(string) {}); err == nil {
		t.Fatal("copy probe failure ignored")
	}
	probeDedupCopyFn = func(config.Config) error { t.Fatal("busy should fail before probe"); return nil }
	cfg.AutoCloseBattleNet = false
	waitUntilIdleFn = func(close bool, _ time.Duration, _ func(string)) error {
		if close {
			t.Fatal("auto dedup attempted to close Battle.net")
		}
		return fmt.Errorf("busy")
	}
	if _, err := DeduplicateIdenticalFiles(cfg, func(string) {}); err == nil {
		t.Fatal("busy ignored")
	}
}

func TestSwitchRejectsMalformedConfigBeforeLayoutMutation(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	writeBuildInfo(t, cfg.ActiveDir(), cfg.CNBranch, "2.26")
	writeBuildInfo(t, cfg.GlobalDir(), cfg.GlobalBranch, "2.26")
	getVolumeInfoFn = func(string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error {
		t.Fatal("invalid target reached process handling")
		return nil
	}
	if err := os.WriteFile(cfg.BattleNetConfigPath, []byte("{ broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SwitchAccount(cfg, "x@example.invalid", "TW", true, func(string) {}); err == nil {
		t.Fatal("malformed config accepted")
	}
	if mode := refsLayout(cfg); mode != "CN" {
		t.Fatalf("layout changed: %s", mode)
	}
}

func TestPendingReFSGlobalSeedRoundTrip(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	writeBuildInfo(t, cfg.ActiveDir(), cfg.GlobalBranch, "2.26")
	writeBuildInfo(t, cfg.CNDir(), cfg.GlobalBranch, "2.26")
	if err := writePendingInitState(cfg, PendingInitState{PendingCN: true, SeedVersion: "Global"}); err != nil {
		t.Fatal(err)
	}
	getVolumeInfoFn = func(string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	for _, region := range []string{"CN", "CN", "TW", "TW", "CN"} {
		if err := SwitchAccount(cfg, "", region, true, func(string) {}); err != nil {
			t.Fatal(err)
		}
		mode := battlenet.GameVersionForRegion(region)
		if got := ActiveGameMode(cfg, getVolumeInfoFn(cfg.MountRoot())); got != mode {
			t.Fatalf("active %s, want %s", got, mode)
		}
		if !readPendingInitState(cfg).PendingCN {
			t.Fatal("pending cleared without target branch")
		}
	}
	writeBuildInfo(t, cfg.ActiveDir(), cfg.CNBranch, "2.26")
	if err := SwitchAccount(cfg, "", "CN", true, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if readPendingInitState(cfg).PendingCN {
		t.Fatal("pending not cleared after actual update")
	}
}

func TestMountAndUnmountRejectUnknownVolume(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	if err := os.WriteFile(cfg.VHDXPath(), []byte("not a disk"), 0600); err != nil {
		t.Fatal(err)
	}
	getVolumeInfoFn = func(string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	mountedImagesFn = func(config.Config, winapi.VolumeInfo) (mountedImages, error) {
		return mountedImages{leaf: filepath.Join(cfg.RuntimeDir, "unknown.vhdx")}, nil
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	runElevatedPowerShellFn = func(string, []string, bool) (int, error) {
		t.Fatal("unknown volume reached elevated operation")
		return 1, nil
	}
	if err := MountVHDX(cfg, func(string) {}); err == nil {
		t.Fatal("unknown mount accepted")
	}
	if err := DismountVHDX(cfg, func(string) {}); err == nil {
		t.Fatal("unknown dismount accepted")
	}
}

func TestMountScriptUnicodeBOM(t *testing.T) {
	restoreRefsHooks(t)
	cfg := isolatedStorageConfig(t)
	cfg.MountDir = filepath.Join(cfg.RuntimeDir, "非英文目录")
	if err := os.WriteFile(cfg.VHDXPath(), []byte("mock vhd"), 0600); err != nil {
		t.Fatal(err)
	}
	mounted := false
	getVolumeInfoFn = func(string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: mounted, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	getHostVolumeInfoFn = func(string) winapi.VolumeInfo { return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"} }
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	runElevatedPowerShellFn = func(path string, _ []string, _ bool) (int, error) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return 1, err
		}
		if !strings.HasPrefix(string(raw), "\uFEFF") || !strings.Contains(string(raw), "非英文目录") {
			t.Fatalf("missing BOM or Unicode path in captured script")
		}
		mounted = true
		return 0, nil
	}
	if err := MountVHDX(cfg, func(string) {}); err != nil {
		t.Fatal(err)
	}
}
