package config

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateConfigEnv(t *testing.T) (localAppData, appData, userProfile string) {
	t.Helper()
	base := t.TempDir()
	localAppData = filepath.Join(base, "LocalAppData")
	appData = filepath.Join(base, "AppData")
	userProfile = filepath.Join(base, "UserProfile")
	t.Setenv("OVERWATCH_DUAL_CONFIG_DIR", "")
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("APPDATA", appData)
	t.Setenv("USERPROFILE", userProfile)
	return localAppData, appData, userProfile
}

func TestDefaultConfigAndPaths(t *testing.T) {
	localAppData, appData, _ := isolateConfigEnv(t)

	cfg := DefaultConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() unexpected error: %v", err)
	}
	wantMount := filepath.Join(cfg.RuntimeDir, "Mount")
	if cfg.MountDir != wantMount || cfg.CapacityGiB != 200 || cfg.CNBranch != "cn" || cfg.GlobalBranch != "kr" {
		t.Fatalf("unexpected default fields: %+v", cfg)
	}
	if cfg.EffectiveMountDir() != wantMount {
		t.Errorf("EffectiveMountDir() = %q, want %q", cfg.EffectiveMountDir(), wantMount)
	}
	if cfg.MountRoot() != wantMount+`\` {
		t.Errorf("MountRoot() = %q, want %q", cfg.MountRoot(), wantMount+`\`)
	}
	if cfg.ActiveDir() != filepath.Join(wantMount, "Overwatch") ||
		cfg.CNDir() != filepath.Join(wantMount, "Overwatch-CN") ||
		cfg.GlobalDir() != filepath.Join(wantMount, "Overwatch-Global") {
		t.Errorf("unexpected ReFS dirs: active=%q cn=%q global=%q", cfg.ActiveDir(), cfg.CNDir(), cfg.GlobalDir())
	}
	if cfg.VHDXPath() != filepath.Join(cfg.RuntimeDir, "Overwatch-ReFS.vhdx") {
		t.Errorf("unexpected VHDXPath: %q", cfg.VHDXPath())
	}
	if cfg.StorageMode != StorageModeAuto || cfg.EffectiveStorageModePref() != StorageModeAuto {
		t.Errorf("unexpected default StorageMode: %q", cfg.StorageMode)
	}
	if cfg.BaseVHDXPath() != filepath.Join(cfg.RuntimeDir, "Overwatch-Base.vhdx") ||
		cfg.CNVHDXPath() != filepath.Join(cfg.RuntimeDir, "Overwatch-CN.vhdx") ||
		cfg.GlobalVHDXPath() != filepath.Join(cfg.RuntimeDir, "Overwatch-Global.vhdx") ||
		cfg.DiffStatePath() != filepath.Join(cfg.RuntimeDir, "diff-state.json") {
		t.Errorf("unexpected diff VHDX paths: base=%q cn=%q gl=%q state=%q",
			cfg.BaseVHDXPath(), cfg.CNVHDXPath(), cfg.GlobalVHDXPath(), cfg.DiffStatePath())
	}
	if mk := cfg.MutexKey(); len(mk) != 12 || strings.ContainsAny(mk, `\/: `) {
		t.Errorf("unexpected MutexKey: %q", mk)
	}

	wantCfgPath := filepath.Join(localAppData, "OverwatchDualRefs", "config.json")
	if got := DefaultConfigPath(); got != wantCfgPath {
		t.Errorf("DefaultConfigPath() = %q, want %q", got, wantCfgPath)
	}
	wantSnap := filepath.Join(localAppData, "OverwatchDualRefs", "Snapshots")
	if got := cfg.EffectiveSnapshotRoot(); got != wantSnap {
		t.Errorf("EffectiveSnapshotRoot() = %q, want %q", got, wantSnap)
	}
	wantBnet := filepath.Join(appData, "Battle.net", "Battle.net.config")
	if got := cfg.EffectiveBattleNetConfigPath(); got != wantBnet {
		t.Errorf("EffectiveBattleNetConfigPath() = %q, want %q", got, wantBnet)
	}

	// Custom config dir override
	customDir := filepath.Join(t.TempDir(), "IsolatedDevCfg")
	t.Setenv("OVERWATCH_DUAL_CONFIG_DIR", customDir)
	if got := DefaultConfigPath(); got != filepath.Join(customDir, "config.json") {
		t.Errorf("override DefaultConfigPath() = %q, want %q", got, filepath.Join(customDir, "config.json"))
	}
	if got := DefaultSnapshotRoot(); got != filepath.Join(customDir, "Snapshots") {
		t.Errorf("override DefaultSnapshotRoot() = %q, want %q", got, filepath.Join(customDir, "Snapshots"))
	}
	t.Setenv("OVERWATCH_DUAL_CONFIG_DIR", "")

	cfg.SnapshotRoot = `D:\CustomSnaps`
	cfg.BattleNetConfigPath = `D:\Custom\Battle.net.config`
	if cfg.EffectiveSnapshotRoot() != `D:\CustomSnaps` {
		t.Errorf("custom SnapshotRoot not respected")
	}
	if cfg.EffectiveBattleNetConfigPath() != `D:\Custom\Battle.net.config` {
		t.Errorf("custom BattleNetConfigPath not respected")
	}
}

func TestConfigValidate(t *testing.T) {
	isolateConfigEnv(t)

	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"mountDir drive root C forbidden", func(c *Config) { c.MountDir = `C:\` }},
		{"mountDir drive root R forbidden", func(c *Config) { c.MountDir = `R:\` }},
		{"mountDir relative forbidden", func(c *Config) { c.MountDir = `Mount\Overwatch` }},
		{"mountDir equals runtimeDir", func(c *Config) { c.MountDir = c.RuntimeDir }},
		{"runtimeDir inside mountDir", func(c *Config) {
			c.MountDir = `D:\OW-Mount`
			c.RuntimeDir = `D:\OW-Mount\Runtime`
		}},
		{"mountDir illegal quote", func(c *Config) { c.MountDir = `D:\OW'Mount` }},
		{"volume label spaces", func(c *Config) { c.VolumeLabel = "Bad Label" }},
		{"invalid storageMode", func(c *Config) { c.StorageMode = "fat32" }},
		{"capacity too small", func(c *Config) { c.CapacityGiB = 50 }},
		{"capacity too large", func(c *Config) { c.CapacityGiB = 4096 }},
		{"same branches", func(c *Config) { c.GlobalBranch = c.CNBranch }},
		{"empty region", func(c *Config) { c.CNRegion = "  " }},
		{"relative runtimeDir", func(c *Config) { c.RuntimeDir = "relative/path" }},
		{"relative launcher", func(c *Config) { c.Launcher = "Battle.net.exe" }},
		{"account with comma", func(c *Config) { c.CNAccount = "a@b.com,c@d.com" }},
		{"account too long", func(c *Config) { c.GlobalAccount = strings.Repeat("a", 129) }},
		{"invalid language", func(c *Config) { c.CNLanguage = "zh CN!" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Errorf("expected Validate() error for case %q", tc.name)
			}
		})
	}

	t.Run("custom independent mountDir is valid", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.RuntimeDir = `D:\OW-Runtime`
		cfg.MountDir = `D:\Games\Overwatch-ReFS`
		if err := cfg.Validate(); err != nil {
			t.Fatalf("expected valid config, got: %v", err)
		}
	})
}

func TestTryImportPSD1(t *testing.T) {
	isolateConfigEnv(t)

	if _, ok := tryImportPSD1(filepath.Join(t.TempDir(), "missing.psd1")); ok {
		t.Fatalf("expected ok=false for missing file")
	}

	dir := t.TempDir()
	psd1Path := filepath.Join(dir, "settings.psd1")
	content := `@{
  # Comment line
  StorageMode = 'diff'
  MountDir = 'D:\Games\OW-Mount\'
  VolumeLabel = 'OW-Custom'
  CapacityGiB = 250
  CNSource = 'D:\Games\OW-CN'
  GlobalSource = 'D:\Games\OW-Global'
  Launcher = 'D:\Battle.net\Battle.net Launcher.exe'
  CNBranch = 'cn'
  GlobalBranch = 'us'
  CNRegion = 'CN'
  GlobalRegion = 'US'
  CNAccount = 'cn@example.com'
  GlobalAccount = 'us@example.com'
  CNLanguage = 'zhCN'
  GlobalLanguage = 'enUS'
  BattleNetConfigPath = 'D:\Custom\Battle.net.config'
  SnapshotRoot = 'D:\Custom\Snaps'
  EnableAccountSwitch = $true
  EnableAuthSnapshot = $true
  AutoCloseBattleNet = $false
}`
	if err := os.WriteFile(psd1Path, []byte(content), 0o600); err != nil {
		t.Fatalf("write psd1: %v", err)
	}

	cfg, ok := tryImportPSD1(psd1Path)
	if !ok {
		t.Fatalf("expected ok=true for valid psd1")
	}
	if cfg.RuntimeDir != dir {
		t.Errorf("RuntimeDir = %q, want %q", cfg.RuntimeDir, dir)
	}
	if cfg.MountDir != `D:\Games\OW-Mount` || cfg.VolumeLabel != "OW-Custom" || cfg.CapacityGiB != 250 || cfg.StorageMode != StorageModeDiff {
		t.Errorf("unexpected mountDir/volume/capacity/storageMode: %+v", cfg)
	}
	if cfg.CNSource != `D:\Games\OW-CN` || cfg.GlobalSource != `D:\Games\OW-Global` {
		t.Errorf("unexpected sources: %+v", cfg)
	}
	if cfg.GlobalBranch != "us" || cfg.GlobalRegion != "US" {
		t.Errorf("unexpected global branch/region: %+v", cfg)
	}
	if cfg.CNAccount != "cn@example.com" || cfg.GlobalAccount != "us@example.com" {
		t.Errorf("unexpected accounts: %+v", cfg)
	}
	if cfg.CNLanguage != "zhCN" || cfg.GlobalLanguage != "enUS" {
		t.Errorf("unexpected languages: %+v", cfg)
	}
	if !cfg.EnableAccountSwitch || !cfg.EnableAuthSnapshot || cfg.AutoCloseBattleNet {
		t.Errorf("unexpected booleans: switch=%v snap=%v autoclose=%v",
			cfg.EnableAccountSwitch, cfg.EnableAuthSnapshot, cfg.AutoCloseBattleNet)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	isolateConfigEnv(t)

	cfg := DefaultConfig()
	cfg.MountDir = `D:\Games\OW-ReFS-Folder\` // Save should clean trailing slash
	cfg.CapacityGiB = 300
	cfg.CNAccount = "cn_test@example.com"
	cfg.GlobalAccount = "gl_test@example.com"
	cfg.EnableAccountSwitch = true
	cfg.StreamerMode = true
	cfg.LastDedupSeason = "2.26"
	cfg.LastDedupBytes = 123456789

	if err := Save(cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	loaded, path, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if path != DefaultConfigPath() {
		t.Errorf("Load() path = %q, want %q", path, DefaultConfigPath())
	}
	if loaded.MountDir != `D:\Games\OW-ReFS-Folder` || loaded.CapacityGiB != 300 || loaded.CNAccount != "cn_test@example.com" || !loaded.StreamerMode {
		t.Errorf("loaded config mismatch: %+v", loaded)
	}
	if loaded.LastDedupSeason != "2.26" || loaded.LastDedupBytes != 123456789 {
		t.Errorf("loaded dedup fields mismatch: %+v", loaded)
	}

	// Legacy config.json (only driveLetter, no mountDir) derives MountDir in memory without mutating file
	legacyJSON := `{"runtimeDir":"D:\\LegacyRuntime","driveLetter":"R","capacityGiB":200,"volumeLabel":"Overwatch-ReFS"}`
	if err := os.WriteFile(DefaultConfigPath(), []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy json: %v", err)
	}
	legacyLoaded, _, err := Load()
	if err != nil {
		t.Fatalf("Load() legacy error: %v", err)
	}
	if legacyLoaded.MountDir != `D:\LegacyRuntime\Mount` {
		t.Errorf("legacy MountDir = %q, want %q", legacyLoaded.MountDir, `D:\LegacyRuntime\Mount`)
	}
	rawAfter, _ := os.ReadFile(DefaultConfigPath())
	if string(rawAfter) != legacyJSON {
		t.Errorf("Load() must not mutate existing legacy config.json on disk")
	}

	// Save rejects invalid config
	bad := cfg
	bad.CapacityGiB = 10
	if err := Save(bad); err == nil {
		t.Fatalf("expected Save() to fail for invalid capacity")
	}

	// Load returns error on malformed JSON
	if err := os.WriteFile(DefaultConfigPath(), []byte("{invalid json"), 0o600); err != nil {
		t.Fatalf("write malformed json: %v", err)
	}
	if _, _, err := Load(); err == nil {
		t.Fatalf("expected Load() error on malformed JSON")
	}
}

func TestLoadAutoImportsPSD1(t *testing.T) {
	_, _, userProfile := isolateConfigEnv(t)

	runtimeDir := filepath.Join(userProfile, "Overwatch-Dual-Test")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	psd1 := filepath.Join(runtimeDir, "settings.psd1")
	if err := os.WriteFile(psd1, []byte("@{\n  MountDir = 'D:\\CustomMount'\n  CapacityGiB = 220\n}\n"), 0o600); err != nil {
		t.Fatalf("write psd1: %v", err)
	}

	cfg, cfgPath, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.MountDir != `D:\CustomMount` || cfg.CapacityGiB != 220 {
		t.Fatalf("expected imported PSD1 values, got %+v", cfg)
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected config.json to be persisted after PSD1 import: %v", err)
	}
}

func TestSavePreservesCorruptExistingConfig(t *testing.T) {
	isolateConfigEnv(t)
	cfg := DefaultConfig()
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"{bad json", "null", "{\"capacityGiB\":1}"} {
		path := DefaultConfigPath()
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if loaded, _, err := Load(); err == nil || loaded.CapacityGiB != DefaultConfig().CapacityGiB {
			t.Fatal("invalid config did not return default with a blocking error")
		}
		if err := Save(cfg); err == nil {
			t.Fatal("Save accepted invalid existing settings")
		}
		if raw, err := os.ReadFile(path); err != nil || string(raw) != bad {
			t.Fatal("damaged config overwritten", err)
		}
	}
}

func TestWriteFileAtomicFailurePreservesOriginal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "中文设置.json")
	if err := os.WriteFile(path, []byte("original fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Sharing READ only prevents Windows from replacing this file while the fixture handle is open.
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	replaceErr := WriteFileAtomic(path, []byte("new fixture"))
	windows.CloseHandle(h)
	if replaceErr == nil {
		t.Fatal("replace unexpectedly succeeded on locked file")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "original fixture" {
		t.Fatal("original lost on failed replacement", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary file leaked: %#v %v", entries, err)
	}
	if err := WriteFileAtomic(path, []byte("new fixture")); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "new fixture" {
		t.Fatal("unlocked replacement failed", err)
	}
}
