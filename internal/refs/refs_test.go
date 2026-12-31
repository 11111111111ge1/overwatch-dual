package refs

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func restoreRefsHooks(t *testing.T) {
	t.Helper()
	origVol := getVolumeInfoFn
	origHostVol := getHostVolumeInfoFn
	origList := listMatchingProcessesFn
	origHidden := runHiddenCommandFn
	origElev := runElevatedPowerShellFn
	origIdle := waitUntilIdleFn
	origLaunch := launchDetachedFn
	origCopy := copyFileReFSFn
	origReplace := replaceFileAtomicFn
	origActive := activeDirFn
	origCN := cnDirFn
	origGlobal := globalDirFn
	origCurExe := currentExePathFn
	origAutoMount := getAutoMountStatusFn
	origImages := mountedImagesFn
	mountedImagesFn = func(cfg config.Config, vol winapi.VolumeInfo) (mountedImages, error) {
		if strings.EqualFold(vol.FileSystem, "ReFS") {
			return mountedImages{leaf: cfg.VHDXPath()}, nil
		}
		if !GetDiffVHDXInfo(cfg).CNExists {
			return mountedImages{leaf: cfg.BaseVHDXPath()}, nil
		}
		return mountedImages{leaf: cfg.CNVHDXPath(), parent: cfg.BaseVHDXPath()}, nil
	}

	t.Cleanup(func() {
		getVolumeInfoFn = origVol
		getHostVolumeInfoFn = origHostVol
		listMatchingProcessesFn = origList
		runHiddenCommandFn = origHidden
		runElevatedPowerShellFn = origElev
		waitUntilIdleFn = origIdle
		launchDetachedFn = origLaunch
		copyFileReFSFn = origCopy
		replaceFileAtomicFn = origReplace
		activeDirFn = origActive
		cnDirFn = origCN
		globalDirFn = origGlobal
		currentExePathFn = origCurExe
		getAutoMountStatusFn = origAutoMount
		mountedImagesFn = origImages
	})
}

func writeBuildInfo(t *testing.T, dir, branch, version string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	header := "Branch!STRING:0|Active!DEC:1|Build Key!HEX:16|CDN Key!HEX:16|Install Key!HEX:16|IM Size!DEC:4|CDN Path!STRING:0|CDN Hosts!STRING:0|CDN Servers!STRING:0|Tags!STRING:0|Armadillo!STRING:0|Last Activated!STRING:0|Version!STRING:0"
	row := branch + "|1|a|b|c|0|path|hosts|servers|tags|||" + version
	content := header + "\r\n" + row + "\r\n"
	if err := os.WriteFile(filepath.Join(dir, ".build.info"), []byte(content), 0o600); err != nil {
		t.Fatalf("write .build.info: %v", err)
	}
}

func TestReadBuildInfo(t *testing.T) {
	base := t.TempDir()

	t.Run("missing directory", func(t *testing.T) {
		st := ReadBuildInfo(filepath.Join(base, "nonexistent"))
		if st.Exists || st.Error != "" {
			t.Fatalf("unexpected status: %+v", st)
		}
	})

	t.Run("missing .build.info", func(t *testing.T) {
		dir := filepath.Join(base, "empty")
		_ = os.MkdirAll(dir, 0o755)
		st := ReadBuildInfo(dir)
		if !st.Exists || st.Error == "" {
			t.Fatalf("expected Exists=true and non-empty Error, got %+v", st)
		}
	})

	t.Run("valid .build.info", func(t *testing.T) {
		dir := filepath.Join(base, "valid-cn")
		writeBuildInfo(t, dir, "cn", "2.26.0.1.156318N")
		st := ReadBuildInfo(dir)
		if !st.Exists || st.Error != "" || st.Branch != "cn" || st.Version != "2.26.0.1.156318N" {
			t.Fatalf("unexpected status: %+v", st)
		}
	})

	t.Run("zero active rows", func(t *testing.T) {
		dir := filepath.Join(base, "zero-active")
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, ".build.info"), []byte("Branch|Active\ncn|0\nkr|0\n"), 0o600)
		st := ReadBuildInfo(dir)
		if !st.Exists || !strings.Contains(st.Error, "0") {
			t.Fatalf("expected error mentioning 0 active rows, got %+v", st)
		}
	})

	t.Run("multiple active rows", func(t *testing.T) {
		dir := filepath.Join(base, "two-active")
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, ".build.info"), []byte("Branch|Active\ncn|1\nkr|1\n"), 0o600)
		st := ReadBuildInfo(dir)
		if !st.Exists || !strings.Contains(st.Error, "2") {
			t.Fatalf("expected error mentioning 2 active rows, got %+v", st)
		}
	})
}

func productRecord(code, path string) []byte {
	field := func(id byte, value []byte) []byte {
		return append(binary.AppendUvarint([]byte{id<<3 | 2}, uint64(len(value))), value...)
	}
	entry := append(field(2, []byte(code)), field(3, field(1, []byte(path)))...)
	return field(1, entry)
}

func TestCheckProductDB(t *testing.T) {
	progData := t.TempDir()
	t.Setenv("ProgramData", progData)

	// Missing product.db
	activePath := `C:\Overwatch-Dual\Mount\Overwatch`
	st := CheckProductDB(activePath)
	if st.Exists || st.Registered {
		t.Fatalf("expected Exists=false, Registered=false, got %+v", st)
	}

	dbDir := filepath.Join(progData, "Battle.net", "Agent")
	_ = os.MkdirAll(dbDir, 0o755)
	dbPath := filepath.Join(dbDir, "product.db")

	// Unregistered
	_ = os.WriteFile(dbPath, []byte("binary\x00C:/Program Files (x86)/Overwatch\x00"), 0o600)
	st = CheckProductDB(activePath)
	if !st.Exists || st.Registered {
		t.Fatalf("expected Exists=true, Registered=false, got %+v", st)
	}

	// Registered with forward slashes
	_ = os.WriteFile(dbPath, productRecord("pro", "c:/Overwatch-Dual/Mount/overwatch/"), 0o600)
	st = CheckProductDB(activePath)
	if !st.Exists || !st.Registered {
		t.Fatalf("expected Registered=true for forward slash match, got %+v", st)
	}

	// Registered with backslashes
	_ = os.WriteFile(dbPath, productRecord("pro", activePath), 0o600)
	st = CheckProductDB(activePath)
	if !st.Exists || !st.Registered {
		t.Fatalf("expected Registered=true for backslash match, got %+v", st)
	}
	for _, data := range [][]byte{
		productRecord("pro", activePath+"-CN"),
		productRecord("pro", activePath+"-Global"),
		productRecord("other", activePath),
		append(productRecord("pro", activePath), productRecord("pro", activePath+"-CN")...),
		append(productRecord("pro", activePath), 0x0a, 0xff),
		[]byte(activePath),
	} {
		if registeredOverwatchPath(data, activePath) {
			t.Fatalf("ambiguous or unrelated record accepted")
		}
	}
}

func TestAssertReFSVolume(t *testing.T) {
	restoreRefsHooks(t)
	cfg := config.DefaultConfig()

	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: false, MountPath: mountPath}
	}
	if _, err := AssertReFSVolume(cfg); err == nil {
		t.Fatalf("expected error when volume not ready")
	}

	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: mountPath, FileSystem: "NTFS", VolumeLabel: cfg.VolumeLabel}
	}
	if _, err := AssertReFSVolume(cfg); err == nil {
		t.Fatalf("expected error for NTFS volume")
	}

	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: mountPath, FileSystem: "ReFS", VolumeLabel: "WrongLabel"}
	}
	if _, err := AssertReFSVolume(cfg); err == nil {
		t.Fatalf("expected error for mismatched label")
	}

	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: mountPath, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	vol, err := AssertReFSVolume(cfg)
	if err != nil || !vol.Ready {
		t.Fatalf("expected valid ReFS volume, got vol=%+v err=%v", vol, err)
	}
}

func TestCreateAndMountVHDXPrechecksAndScript(t *testing.T) {
	restoreRefsHooks(t)
	base := t.TempDir()
	runtimeDir := filepath.Join(base, "runtime")
	mountDir := filepath.Join(runtimeDir, "Mount")

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = mountDir

	// Non-NTFS host must be rejected before invoking UAC
	getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "exFAT"}
	}
	getVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: false, MountPath: path}
	}
	if err := CreateVHDX(cfg, func(string) {}); err == nil || !strings.Contains(err.Error(), "NTFS") {
		t.Fatalf("expected NTFS host error in CreateVHDX, got: %v", err)
	}

	// Non-empty mount folder must be rejected
	getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"}
	}
	_ = os.MkdirAll(mountDir, 0o755)
	_ = os.WriteFile(filepath.Join(mountDir, "stray.txt"), []byte("x"), 0o600)
	if err := CreateVHDX(cfg, func(string) {}); err == nil || !strings.Contains(err.Error(), "空文件夹") {
		t.Fatalf("expected empty-folder error in CreateVHDX, got: %v", err)
	}
	_ = os.Remove(filepath.Join(mountDir, "stray.txt"))

	// Valid CreateVHDX generates folder-mount script (no -DriveLetter, uses Add-PartitionAccessPath)
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	cloneCalls := 0
	runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
		if strings.EqualFold(exe, "robocopy.exe") {
			cloneCalls++
			if err := copyFile(filepath.Join(args[0], "test.bin"), filepath.Join(args[1], "test.bin")); err != nil {
				return "", 16, err
			}
			return "", 1, nil
		}
		return "10.0.22631.0|True", 0, nil
	}
	var capturedCreateScript string
	mounted := false
	getVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: mounted, MountPath: path, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel, FreeBytes: 100 << 30}
	}
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		raw, _ := os.ReadFile(scriptPath)
		capturedCreateScript = string(raw)
		_ = os.WriteFile(cfg.VHDXPath(), []byte("mock-vhdx"), 0o600)
		mounted = true
		return 0, nil
	}
	if err := CreateVHDX(cfg, func(string) {}); err != nil {
		t.Fatalf("CreateVHDX failed: %v", err)
	}
	if cloneCalls != 1 {
		t.Fatalf("expected exactly one fresh automatic ReFS clone probe, got %d", cloneCalls)
	}
	if !strings.Contains(capturedCreateScript, "Add-PartitionAccessPath") ||
		!strings.Contains(capturedCreateScript, "-NoDriveLetter") ||
		strings.Contains(capturedCreateScript, "-DriveLetter") {
		t.Fatalf("unexpected CreateVHDX script contents:\n%s", capturedCreateScript)
	}

	// Valid MountVHDX generates folder-mount script and strips any stray drive letter
	mounted = false
	var capturedMountScript string
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		raw, _ := os.ReadFile(scriptPath)
		capturedMountScript = string(raw)
		mounted = true
		return 0, nil
	}
	if err := MountVHDX(cfg, func(string) {}); err != nil {
		t.Fatalf("MountVHDX failed: %v", err)
	}
	if !strings.Contains(capturedMountScript, "Add-PartitionAccessPath") ||
		!strings.Contains(capturedMountScript, "Remove-PartitionAccessPath") ||
		strings.Contains(capturedMountScript, "NewDriveLetter") {
		t.Fatalf("unexpected MountVHDX script contents:\n%s", capturedMountScript)
	}
}

func TestVerifyAndRepairTree(t *testing.T) {
	base := t.TempDir()
	srcRoot := filepath.Join(base, "src")
	dstRoot := filepath.Join(base, "dst")

	// Create source files
	_ = os.MkdirAll(filepath.Join(srcRoot, "data", "casc"), 0o755)
	_ = os.WriteFile(filepath.Join(srcRoot, "ok.bin"), []byte("identical-content"), 0o600)
	_ = os.WriteFile(filepath.Join(srcRoot, "data", "corrupt.bin"), []byte("good-source-payload-12345"), 0o600)
	_ = os.WriteFile(filepath.Join(srcRoot, "data", "casc", "missing.bin"), []byte("missing-in-dst-payload"), 0o600)

	// Create destination with 1 identical, 1 corrupted, 1 missing
	_ = os.MkdirAll(filepath.Join(dstRoot, "data"), 0o755)
	_ = os.WriteFile(filepath.Join(dstRoot, "ok.bin"), []byte("identical-content"), 0o600)
	_ = os.WriteFile(filepath.Join(dstRoot, "data", "corrupt.bin"), []byte("CORRUPTED-payload-99999"), 0o600)

	var logs []string
	if err := verifyAndRepairTree(srcRoot, dstRoot, func(m string) { logs = append(logs, m) }); err != nil {
		t.Fatalf("verifyAndRepairTree error: %v", err)
	}

	// Verify corrupted file was repaired
	gotCorrupt, err := os.ReadFile(filepath.Join(dstRoot, "data", "corrupt.bin"))
	if err != nil || string(gotCorrupt) != "good-source-payload-12345" {
		t.Fatalf("corrupted file not repaired: err=%v got=%q", err, string(gotCorrupt))
	}

	// Verify missing file was created and matches source
	gotMissing, err := os.ReadFile(filepath.Join(dstRoot, "data", "casc", "missing.bin"))
	if err != nil || string(gotMissing) != "missing-in-dst-payload" {
		t.Fatalf("missing file not repaired: err=%v got=%q", err, string(gotMissing))
	}

	// Verify second pass reports 0 repairs
	var logs2 []string
	if err := verifyAndRepairTree(srcRoot, dstRoot, func(m string) { logs2 = append(logs2, m) }); err != nil {
		t.Fatalf("second verifyAndRepairTree error: %v", err)
	}
	for _, l := range logs2 {
		if strings.Contains(l, "定点修复") {
			t.Errorf("expected 0 repairs on clean second pass, got log: %s", l)
		}
	}
}

func TestSwitchRegionAndAccountReFSFlow(t *testing.T) {
	restoreRefsHooks(t)
	base, _, _, progData := isolateWizardEnv(t)

	runtimeDir := filepath.Join(base, "runtime")
	mountDir := filepath.Join(runtimeDir, "Mount")
	launcherPath := filepath.Join(base, "Battle.net Launcher.exe")
	bnetCfgPath := filepath.Join(base, "Battle.net.config")
	_ = os.MkdirAll(mountDir, 0o755)
	_ = os.WriteFile(launcherPath, []byte("exe"), 0o600)
	_ = os.WriteFile(bnetCfgPath, []byte(`{"Client":{"SavedAccountNames":"cn@example.com,tw@example.com","LoginSettings":{"SelectedRegion":"CN"}}}`), 0o600)

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = mountDir
	cfg.Launcher = launcherPath
	cfg.BattleNetConfigPath = bnetCfgPath
	cfg.EnableAccountSwitch = true
	cfg.EnableAuthSnapshot = false
	cfg.CNAccount = "cn@example.com"
	cfg.GlobalAccount = "tw@example.com"
	cfg.GlobalRegion = "TW"
	cfg.GlobalLanguage = "zhTW"

	// Create ReFS VHDX marker + CN active + Global standby
	_ = os.WriteFile(cfg.VHDXPath(), []byte("refs"), 0o600)
	writeBuildInfo(t, cfg.ActiveDir(), "cn", "2.26.0.1.156318N")
	writeBuildInfo(t, cfg.GlobalDir(), "kr", "2.26.0.1.156318")

	// Register activeDir in product.db
	dbDir := filepath.Join(progData, "Battle.net", "Agent")
	_ = os.MkdirAll(dbDir, 0o755)
	_ = os.WriteFile(filepath.Join(dbDir, "product.db"), productRecord("pro", cfg.ActiveDir()), 0o600)

	getVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: path, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, nil }

	var launchedExe string
	var launchedArgs []string
	launchDetachedFn = func(exe string, args ...string) error {
		launchedExe = exe
		launchedArgs = append([]string{}, args...)
		return nil
	}

	// 1. SwitchRegion("Global", false) swaps CN -> Global and launches with --setregion=TW --setlanguage=zhTW
	if err := SwitchRegion(cfg, "Global", false, func(string) {}); err != nil {
		t.Fatalf("SwitchRegion Global failed: %v", err)
	}
	if st := ReadBuildInfo(cfg.ActiveDir()); !st.Exists || st.Branch != "kr" {
		t.Fatalf("expected ActiveDir to be kr after swap, got %+v", st)
	}
	if st := ReadBuildInfo(cfg.CNDir()); !st.Exists || st.Branch != "cn" {
		t.Fatalf("expected CNDir to hold cn after swap, got %+v", st)
	}
	if launchedExe != launcherPath || strings.Join(launchedArgs, " ") != "--setregion=TW --setlanguage=zhTW" {
		t.Fatalf("unexpected launch: exe=%q args=%v", launchedExe, launchedArgs)
	}

	// 2. SwitchRegion invalid region fails
	if err := SwitchRegion(cfg, "EU", true, func(string) {}); err == nil {
		t.Fatalf("expected error for invalid SwitchRegion arg")
	}

	// 3. Switch back to CN with noLaunch=true
	launchedExe = ""
	if err := SwitchRegion(cfg, "CN", true, func(string) {}); err != nil {
		t.Fatalf("SwitchRegion CN (noLaunch) failed: %v", err)
	}
	if launchedExe != "" {
		t.Fatalf("noLaunch=true must not launch Battle.net")
	}
	if st := ReadBuildInfo(cfg.ActiveDir()); !st.Exists || st.Branch != "cn" {
		t.Fatalf("expected ActiveDir back to cn, got %+v", st)
	}

	// 4. Unexpected running Battle.net before launch blocks launch
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) {
		return []winapi.ProcessInfo{{PID: 999, Name: "Battle.net.exe"}}, nil
	}
	if err := SwitchRegion(cfg, "CN", false, func(string) {}); err == nil || !strings.Contains(err.Error(), "意外启动") {
		t.Fatalf("expected unexpected-launch guard error, got: %v", err)
	}
	listMatchingProcessesFn = func([]string) ([]winapi.ProcessInfo, error) { return nil, os.ErrPermission }
	if err := SwitchRegion(cfg, "CN", false, func(string) {}); err == nil || launchedExe != "" {
		t.Fatalf("failed process check must prevent launch, err=%v exe=%s", err, launchedExe)
	}
}

func TestDeduplicateIdenticalFilesFlow(t *testing.T) {
	restoreRefsHooks(t)
	originalProbe := probeDedupCopyFn
	probeDedupCopyFn = func(config.Config) error { return nil }
	t.Cleanup(func() { probeDedupCopyFn = originalProbe })
	base := t.TempDir()
	runtimeDir := filepath.Join(base, "runtime")
	mountDir := filepath.Join(runtimeDir, "Mount")
	_ = os.MkdirAll(mountDir, 0o755)

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = mountDir
	_ = os.WriteFile(cfg.VHDXPath(), []byte("refs"), 0o600)

	writeBuildInfo(t, cfg.ActiveDir(), "cn", "2.27.0.1.160000N")
	writeBuildInfo(t, cfg.GlobalDir(), "kr", "2.27.0.1.160000")

	// Identical >= 4KiB file -> should be re-cloned
	samePayload := bytes.Repeat([]byte("ABCD"), 2048) // 8 KiB
	_ = os.WriteFile(filepath.Join(cfg.ActiveDir(), "shared.casc"), samePayload, 0o600)
	_ = os.WriteFile(filepath.Join(cfg.GlobalDir(), "shared.casc"), samePayload, 0o600)

	// Different >= 4KiB file (same size) -> must NOT be re-cloned
	_ = os.WriteFile(filepath.Join(cfg.ActiveDir(), "diff.casc"), bytes.Repeat([]byte("1111"), 2048), 0o600)
	_ = os.WriteFile(filepath.Join(cfg.GlobalDir(), "diff.casc"), bytes.Repeat([]byte("2222"), 2048), 0o600)

	// Small < 4KiB identical file -> skipped
	_ = os.WriteFile(filepath.Join(cfg.ActiveDir(), "tiny.txt"), []byte("tiny"), 0o600)
	_ = os.WriteFile(filepath.Join(cfg.GlobalDir(), "tiny.txt"), []byte("tiny"), 0o600)

	getVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: path, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel, FreeBytes: 50 << 30}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	copyCalls := 0
	copyFileReFSFn = func(src, dst string) error {
		copyCalls++
		return copyFile(src, dst)
	}
	replaceFileAtomicFn = func(src, dst string) error {
		_ = os.Remove(dst)
		return os.Rename(src, dst)
	}

	res, err := DeduplicateIdenticalFiles(cfg, func(string) {})
	if err != nil {
		t.Fatalf("DeduplicateIdenticalFiles failed: %v", err)
	}
	if res.Season != "2.27" || res.IdenticalFiles != 1 || res.DeduplicatedBytes != int64(len(samePayload)) || copyCalls != 1 {
		t.Fatalf("unexpected dedup result: %+v copyCalls=%d", res, copyCalls)
	}

	// Diff mode must reject ReFS deduplication
	_ = os.Remove(cfg.VHDXPath())
	_ = os.WriteFile(cfg.BaseVHDXPath(), []byte("base"), 0o600)
	if _, err := DeduplicateIdenticalFiles(cfg, func(string) {}); err == nil {
		t.Fatalf("expected error in diff mode")
	}
}

func TestMigrateDualVersionsReFSAndShortcuts(t *testing.T) {
	restoreRefsHooks(t)
	base, _, _, _ := isolateWizardEnv(t)

	// Test uint64Diff underflow safety
	if uint64Diff(100, 40) != 60 || uint64Diff(40, 100) != -60 || uint64Diff(50, 50) != 0 {
		t.Fatalf("uint64Diff mismatch")
	}

	runtimeDir := filepath.Join(base, "runtime")
	mountDir := filepath.Join(runtimeDir, "Mount")
	cnSrc := filepath.Join(base, "src-cn")
	glSrc := filepath.Join(base, "src-gl")
	_ = os.MkdirAll(mountDir, 0o755)
	writeBuildInfo(t, cnSrc, "cn", "2.27.0.1.160000N")
	writeBuildInfo(t, glSrc, "kr", "2.27.0.1.160000")
	_ = os.WriteFile(filepath.Join(cnSrc, "game.dat"), []byte("cn-data"), 0o600)
	_ = os.WriteFile(filepath.Join(glSrc, "game.dat"), []byte("gl-data"), 0o600)

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	cfg.MountDir = mountDir
	cfg.CNSource = cnSrc
	cfg.GlobalSource = glSrc
	_ = os.WriteFile(cfg.VHDXPath(), []byte("refs"), 0o600)

	getVolumeInfoFn = func(path string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, MountPath: path, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel, FreeBytes: 80 << 30}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	// Mock robocopy by copying directory trees directly
	runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
		if strings.EqualFold(exe, "robocopy.exe") && len(args) >= 2 {
			src, dst := args[0], args[1]
			err := filepath.WalkDir(src, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil || d.IsDir() {
					return walkErr
				}
				rel, _ := filepath.Rel(src, p)
				return copyFile(p, filepath.Join(dst, rel))
			})
			if err != nil {
				return "", 16, err
			}
			return "", 1, nil
		}
		return "", 0, nil
	}

	if err := MigrateDualVersions(cfg, func(string) {}); err != nil {
		t.Fatalf("MigrateDualVersions dual-source failed: %v", err)
	}
	if st := ReadBuildInfo(cfg.ActiveDir()); !st.Exists || st.Branch != "cn" {
		t.Fatalf("expected ActiveDir=cn after migration, got %+v", st)
	}
	if st := ReadBuildInfo(cfg.GlobalDir()); !st.Exists || st.Branch != "kr" {
		t.Fatalf("expected GlobalDir=kr after migration, got %+v", st)
	}

	// Desktop shortcuts creation (mocked powershell)
	var psCaptured string
	runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
		if len(args) > 0 {
			psCaptured = args[len(args)-1]
		}
		return "", 0, nil
	}
	if err := CreateDesktopShortcuts(cfg, func(string) {}); err != nil {
		t.Fatalf("CreateDesktopShortcuts failed: %v", err)
	}
	if !strings.Contains(psCaptured, "守望先锋-国服（ReFS）.lnk") || !strings.Contains(psCaptured, "--switch Global") {
		t.Fatalf("unexpected desktop shortcut script: %s", psCaptured)
	}

	if err := CreateAccountDesktopShortcut(cfg, "hero@example.com", "tw", "亚服/主号", func(string) {}); err != nil {
		t.Fatalf("CreateAccountDesktopShortcut failed: %v", err)
	}
	if !strings.Contains(psCaptured, "守望先锋-TW-亚服_主号.lnk") || !strings.Contains(psCaptured, `--switch-account "hero@example.com" --region TW`) {
		t.Fatalf("unexpected account shortcut script: %s", psCaptured)
	}
	if err := CreateAccountDesktopShortcut(cfg, "", "CN", "", func(string) {}); err == nil {
		t.Fatalf("expected error for empty account in CreateAccountDesktopShortcut")
	}
	if err := CreateAccountDesktopShortcut(cfg, "hero@example.com", "BAD", "", func(string) {}); err == nil {
		t.Fatalf("expected error for invalid region in CreateAccountDesktopShortcut")
	}
}
