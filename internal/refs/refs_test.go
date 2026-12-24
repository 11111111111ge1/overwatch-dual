package refs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func restoreRefsHooks(t *testing.T) {
	t.Helper()
	origVol := getVolumeInfoFn
	origList := listMatchingProcessesFn
	origHidden := runHiddenCommandFn
	origElev := runElevatedPowerShellFn
	origIdle := waitUntilIdleFn
	origActive := activeDirFn
	origCN := cnDirFn
	origGlobal := globalDirFn

	t.Cleanup(func() {
		getVolumeInfoFn = origVol
		listMatchingProcessesFn = origList
		runHiddenCommandFn = origHidden
		runElevatedPowerShellFn = origElev
		waitUntilIdleFn = origIdle
		activeDirFn = origActive
		cnDirFn = origCN
		globalDirFn = origGlobal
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

func TestCheckProductDB(t *testing.T) {
	progData := t.TempDir()
	t.Setenv("ProgramData", progData)

	// Missing product.db
	st := CheckProductDB(`R:\Overwatch`)
	if st.Exists || st.Registered {
		t.Fatalf("expected Exists=false, Registered=false, got %+v", st)
	}

	dbDir := filepath.Join(progData, "Battle.net", "Agent")
	_ = os.MkdirAll(dbDir, 0o755)
	dbPath := filepath.Join(dbDir, "product.db")

	// Unregistered
	_ = os.WriteFile(dbPath, []byte("binary\x00C:/Program Files (x86)/Overwatch\x00"), 0o600)
	st = CheckProductDB(`R:\Overwatch`)
	if !st.Exists || st.Registered {
		t.Fatalf("expected Exists=true, Registered=false, got %+v", st)
	}

	// Registered with forward slashes
	_ = os.WriteFile(dbPath, []byte("binary\x00R:/Overwatch\x00"), 0o600)
	st = CheckProductDB(`R:\Overwatch`)
	if !st.Exists || !st.Registered {
		t.Fatalf("expected Registered=true for forward slash match, got %+v", st)
	}

	// Registered with backslashes
	_ = os.WriteFile(dbPath, []byte(`binary\x00R:\Overwatch\x00`), 0o600)
	st = CheckProductDB(`R:\Overwatch`)
	if !st.Exists || !st.Registered {
		t.Fatalf("expected Registered=true for backslash match, got %+v", st)
	}
}

func TestAssertReFSVolume(t *testing.T) {
	restoreRefsHooks(t)
	cfg := config.DefaultConfig()

	getVolumeInfoFn = func(driveRoot string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: false, DriveRoot: driveRoot}
	}
	if _, err := AssertReFSVolume(cfg); err == nil {
		t.Fatalf("expected error when volume not ready")
	}

	getVolumeInfoFn = func(driveRoot string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, DriveRoot: driveRoot, FileSystem: "NTFS", VolumeLabel: cfg.VolumeLabel}
	}
	if _, err := AssertReFSVolume(cfg); err == nil {
		t.Fatalf("expected error for NTFS volume")
	}

	getVolumeInfoFn = func(driveRoot string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, DriveRoot: driveRoot, FileSystem: "ReFS", VolumeLabel: "WrongLabel"}
	}
	if _, err := AssertReFSVolume(cfg); err == nil {
		t.Fatalf("expected error for mismatched label")
	}

	getVolumeInfoFn = func(driveRoot string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: true, DriveRoot: driveRoot, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	vol, err := AssertReFSVolume(cfg)
	if err != nil || !vol.Ready {
		t.Fatalf("expected valid ReFS volume, got vol=%+v err=%v", vol, err)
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
