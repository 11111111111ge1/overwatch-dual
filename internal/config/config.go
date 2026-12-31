package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"overwatch-dual-gui/internal/winapi"
)

// Storage mode constants.
const (
	StorageModeAuto = "auto"
	StorageModeReFS = "refs"
	StorageModeDiff = "diff"
)

// Config holds all persistent settings for Overwatch Dual Manager (ReFS VHDX or Differencing VHDX).
type Config struct {
	RuntimeDir              string `json:"runtimeDir"`
	MountDir                string `json:"mountDir"`
	StorageMode             string `json:"storageMode"`
	VolumeLabel             string `json:"volumeLabel"`
	CapacityGiB             int    `json:"capacityGiB"`
	CNSource                string `json:"cnSource"`
	GlobalSource            string `json:"globalSource"`
	Launcher                string `json:"launcher"`
	CNBranch                string `json:"cnBranch"`
	GlobalBranch            string `json:"globalBranch"`
	CNRegion                string `json:"cnRegion"`
	GlobalRegion            string `json:"globalRegion"`
	EnableAccountSwitch     bool   `json:"enableAccountSwitch"`
	EnableAuthSnapshot      bool   `json:"enableAuthSnapshot"`
	AutoCloseBattleNet      bool   `json:"autoCloseBattleNet"`
	CNAccount               string `json:"cnAccount"`
	GlobalAccount           string `json:"globalAccount"`
	CNLanguage              string `json:"cnLanguage"`
	GlobalLanguage          string `json:"globalLanguage"`
	BattleNetConfigPath     string `json:"battleNetConfigPath"`
	SnapshotRoot            string `json:"snapshotRoot"`
	DebugMode               bool   `json:"debugMode"`
	StreamerMode            bool   `json:"streamerMode"`
	AutoDedupOnSeasonUpdate bool   `json:"autoDedupOnSeasonUpdate"`
	AutoCheckUpdate         bool   `json:"autoCheckUpdate"`
	UpdateRepo              string `json:"updateRepo,omitempty"`
	UpdateMirror            string `json:"updateMirror,omitempty"`
	LastDedupSeason         string `json:"lastDedupSeason"`
	LastDedupTime           string `json:"lastDedupTime"`
	LastDedupBytes          int64  `json:"lastDedupBytes"`
	LastActiveMode          string `json:"lastActiveMode,omitempty"`
}

var driveAbsRe = regexp.MustCompile(`^[A-Za-z]:\\`)

func defaultDataDir() string {
	if override := strings.TrimSpace(os.Getenv("OVERWATCH_DUAL_CONFIG_DIR")); override != "" {
		return filepath.Clean(override)
	}
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, "OverwatchDualRefs")
}

func DefaultConfigPath() string {
	return filepath.Join(defaultDataDir(), "config.json")
}

func DefaultSnapshotRoot() string {
	return filepath.Join(defaultDataDir(), "Snapshots")
}

func DefaultBattleNetConfigPath() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		home, _ := os.UserHomeDir()
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(appData, "Battle.net", "Battle.net.config")
}

func DefaultConfig() Config {
	home, _ := os.UserHomeDir()
	runtimeDir := filepath.Join(home, "Overwatch-Dual-Test")
	return Config{
		RuntimeDir:              runtimeDir,
		MountDir:                filepath.Join(runtimeDir, "Mount"),
		StorageMode:             StorageModeAuto,
		VolumeLabel:             "Overwatch-ReFS",
		CapacityGiB:             200,
		CNSource:                `C:\Program Files (x86)\Overwatch`,
		GlobalSource:            filepath.Join(runtimeDir, "Overwatch"),
		Launcher:                `C:\Program Files (x86)\Battle.net\Battle.net Launcher.exe`,
		CNBranch:                "cn",
		GlobalBranch:            "kr",
		CNRegion:                "CN",
		GlobalRegion:            "TW",
		EnableAccountSwitch:     true,
		EnableAuthSnapshot:      false,
		AutoCloseBattleNet:      true,
		DebugMode:               false,
		StreamerMode:            false,
		AutoDedupOnSeasonUpdate: true,
		AutoCheckUpdate:         true,
	}
}

func (c Config) EffectiveBattleNetConfigPath() string {
	if strings.TrimSpace(c.BattleNetConfigPath) != "" {
		return strings.TrimSpace(c.BattleNetConfigPath)
	}
	return DefaultBattleNetConfigPath()
}

func (c Config) EffectiveSnapshotRoot() string {
	if strings.TrimSpace(c.SnapshotRoot) != "" {
		return strings.TrimSpace(c.SnapshotRoot)
	}
	return DefaultSnapshotRoot()
}

// EffectiveMountDir returns the cleaned NTFS folder mount point path without trailing backslash.
func (c Config) EffectiveMountDir() string {
	if m := strings.TrimSpace(c.MountDir); m != "" {
		return filepath.Clean(m)
	}
	if r := strings.TrimSpace(c.RuntimeDir); r != "" {
		return filepath.Join(filepath.Clean(r), "Mount")
	}
	return ""
}

// MountRoot returns the NTFS folder mount point path with a trailing backslash (required by Win32 volume APIs).
func (c Config) MountRoot() string {
	m := c.EffectiveMountDir()
	if m == "" {
		return ""
	}
	if !strings.HasSuffix(m, `\`) {
		m += `\`
	}
	return m
}

// MutexKey returns a safe, stable identifier derived from EffectiveMountDir for Windows named mutexes.
func (c Config) MutexKey() string {
	sum := sha256.Sum256([]byte(strings.ToLower(c.EffectiveMountDir())))
	return hex.EncodeToString(sum[:6])
}

func (c Config) VHDXPath() string {
	return filepath.Join(c.RuntimeDir, "Overwatch-ReFS.vhdx")
}

// BaseVHDXPath returns the parent read-only NTFS VHDX path used by Differencing VHDX mode.
func (c Config) BaseVHDXPath() string {
	return filepath.Join(c.RuntimeDir, "Overwatch-Base.vhdx")
}

// PendingInitStatePath returns the path to pending-init.json tracking single-source clones awaiting first update.
func (c Config) PendingInitStatePath() string {
	return filepath.Join(c.RuntimeDir, "pending-init.json")
}

// CNVHDXPath returns the CN differencing child VHDX path.
func (c Config) CNVHDXPath() string {
	return filepath.Join(c.RuntimeDir, "Overwatch-CN.vhdx")
}

// GlobalVHDXPath returns the Global differencing child VHDX path.
func (c Config) GlobalVHDXPath() string {
	return filepath.Join(c.RuntimeDir, "Overwatch-Global.vhdx")
}

// DiffStatePath returns the metadata marker path written after Differencing VHDX migration finishes.
func (c Config) DiffStatePath() string {
	return filepath.Join(c.RuntimeDir, "diff-state.json")
}

// EffectiveStorageModePref normalizes the configured storage mode preference ("auto", "refs", or "diff").
func (c Config) EffectiveStorageModePref() string {
	switch strings.ToLower(strings.TrimSpace(c.StorageMode)) {
	case StorageModeReFS:
		return StorageModeReFS
	case StorageModeDiff:
		return StorageModeDiff
	default:
		return StorageModeAuto
	}
}

func (c Config) ActiveDir() string {
	return filepath.Join(c.EffectiveMountDir(), "Overwatch")
}

func (c Config) CNDir() string {
	return filepath.Join(c.EffectiveMountDir(), "Overwatch-CN")
}

func (c Config) GlobalDir() string {
	return filepath.Join(c.EffectiveMountDir(), "Overwatch-Global")
}

func isDriveRoot(p string) bool {
	cleaned := filepath.Clean(p)
	vol := filepath.VolumeName(cleaned)
	if vol == "" {
		return false
	}
	return strings.EqualFold(cleaned, vol+`\`) || strings.EqualFold(cleaned, vol)
}

func isSubPath(child, parent string) bool {
	c := strings.ToLower(filepath.Clean(child))
	p := strings.ToLower(filepath.Clean(parent))
	if !strings.HasSuffix(p, `\`) {
		p += `\`
	}
	return strings.HasPrefix(c, p)
}

func (c Config) Validate() error {
	rawRuntime := strings.TrimSpace(c.RuntimeDir)
	if rawRuntime == "" || !filepath.IsAbs(rawRuntime) {
		return fmt.Errorf("运行目录（存放 VHDX）必须是绝对路径")
	}
	if strings.ContainsAny(rawRuntime, "\r\n\"'") {
		return fmt.Errorf("运行目录包含非法字符")
	}
	runtimeDir := filepath.Clean(rawRuntime)

	mountDir := c.EffectiveMountDir()
	if mountDir == "" || !filepath.IsAbs(mountDir) || !driveAbsRe.MatchString(mountDir) {
		return fmt.Errorf("VHDX 挂载文件夹必须是带盘符的绝对路径（如 C:\\Overwatch-Dual\\Mount）")
	}
	if strings.ContainsAny(mountDir, "\r\n\"'") {
		return fmt.Errorf("VHDX 挂载文件夹路径包含非法字符")
	}
	if isDriveRoot(mountDir) {
		return fmt.Errorf("VHDX 挂载文件夹不能是磁盘根目录（%s），请指定一个空文件夹路径", mountDir)
	}
	if strings.EqualFold(mountDir, runtimeDir) {
		return fmt.Errorf("VHDX 挂载文件夹不能与运行目录相同，请使用子文件夹（如 %s）或其它空文件夹", filepath.Join(runtimeDir, "Mount"))
	}
	if isSubPath(runtimeDir, mountDir) {
		return fmt.Errorf("运行目录（存放 VHDX）不能位于挂载文件夹内部")
	}

	if !regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`).MatchString(c.VolumeLabel) {
		return fmt.Errorf("卷标格式非法：%q", c.VolumeLabel)
	}
	if sm := strings.ToLower(strings.TrimSpace(c.StorageMode)); sm != "" && sm != StorageModeAuto && sm != StorageModeReFS && sm != StorageModeDiff {
		return fmt.Errorf("存储模式非法：%q（仅支持 auto / refs / diff）", c.StorageMode)
	}
	if c.CapacityGiB < 100 || c.CapacityGiB > 2048 {
		return fmt.Errorf("虚拟磁盘容量需在 100~2048 GiB 之间，当前为 %d", c.CapacityGiB)
	}
	if strings.TrimSpace(c.CNBranch) == "" || strings.TrimSpace(c.GlobalBranch) == "" || c.CNBranch == c.GlobalBranch {
		return fmt.Errorf("国服与国际服分支名不能为空且必须不同")
	}
	for _, region := range []string{c.CNRegion, c.GlobalRegion} {
		switch strings.ToUpper(strings.TrimSpace(region)) {
		case "CN", "TW", "KR", "US", "EU":
		default:
			return fmt.Errorf("区服代码无效（支持 CN / TW / KR / US / EU）")
		}
	}
	if strings.TrimSpace(c.Launcher) == "" || !filepath.IsAbs(c.Launcher) {
		return fmt.Errorf("战网启动器路径必须是绝对路径")
	}
	for _, acc := range []string{c.CNAccount, c.GlobalAccount} {
		if strings.ContainsAny(acc, "\r\n\",\x00") || len(acc) > 128 {
			return fmt.Errorf("账号标识符包含非法字符或过长")
		}
	}
	for _, lang := range []string{c.CNLanguage, c.GlobalLanguage} {
		if lang != "" && !regexp.MustCompile(`^[A-Za-z]{2,4}[A-Za-z0-9_-]{0,8}$`).MatchString(lang) {
			return fmt.Errorf("语言代码非法：%q", lang)
		}
	}
	return nil
}

// LoadFromPath loads and normalizes a config.json from an explicit file path (used e.g. by SYSTEM --auto-mount).
func LoadFromPath(cfgPath string) (Config, error) {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return DefaultConfig(), fmt.Errorf("读取配置文件失败 (%s): %w", cfgPath, err)
	}
	cfg := DefaultConfig()
	// Clear MountDir before unmarshaling so legacy configs without "mountDir" derive from their own runtimeDir.
	cfg.MountDir = ""
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), fmt.Errorf("解析配置文件失败: %w", err)
	}
	if strings.TrimSpace(string(data)) == "null" {
		return DefaultConfig(), fmt.Errorf("配置内容为空")
	}
	if strings.TrimSpace(cfg.RuntimeDir) != "" {
		cfg.RuntimeDir = filepath.Clean(strings.TrimSpace(cfg.RuntimeDir))
	}
	cfg.MountDir = cfg.EffectiveMountDir()
	if err := cfg.Validate(); err != nil {
		return DefaultConfig(), fmt.Errorf("配置校验失败: %w", err)
	}
	cfg.StorageMode = cfg.EffectiveStorageModePref()
	return cfg, nil
}

// Load loads config.json; if absent, tries importing an existing settings.psd1.
// Loading an older config.json without mountDir derives mountDir in memory without mutating the file on disk.
func Load() (Config, string, error) {
	cfgPath := DefaultConfigPath()
	if _, err := os.Stat(cfgPath); err == nil {
		cfg, loadErr := LoadFromPath(cfgPath)
		return cfg, cfgPath, loadErr
	} else if !os.IsNotExist(err) {
		return DefaultConfig(), cfgPath, fmt.Errorf("检查配置文件失败: %w", err)
	}

	cfg := DefaultConfig()
	// Try importing settings.psd1 from executable directory or default runtime dir
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "settings.psd1"))
	}
	candidates = append(candidates, filepath.Join(cfg.RuntimeDir, "settings.psd1"))
	for _, p := range candidates {
		if imported, ok := tryImportPSD1(p); ok {
			return imported, cfgPath, Save(imported)
		}
	}
	return cfg, cfgPath, nil
}

func Save(cfg Config) error {
	if strings.TrimSpace(cfg.RuntimeDir) != "" {
		cfg.RuntimeDir = filepath.Clean(strings.TrimSpace(cfg.RuntimeDir))
	}
	cfg.MountDir = cfg.EffectiveMountDir()
	if strings.TrimSpace(cfg.StorageMode) == "" {
		cfg.StorageMode = StorageModeAuto
	} else {
		cfg.StorageMode = strings.ToLower(strings.TrimSpace(cfg.StorageMode))
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	cfgPath := DefaultConfigPath()
	if info, err := os.Lstat(cfgPath); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("配置文件路径不是普通文件，已保留原件")
		}
		if _, err := LoadFromPath(cfgPath); err != nil {
			return fmt.Errorf("当前设置文件无效，已保留原件：%w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(cfgPath, data)
}

// WriteFileAtomic flushes a sibling temporary file before replacing the original.
func WriteFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ow-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return winapi.ReplaceFileAtomic(f.Name(), path)
}

func tryImportPSD1(path string) (Config, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, false
	}
	cfg := DefaultConfig()
	cfg.RuntimeDir = filepath.Dir(path)
	cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")

	reStr := regexp.MustCompile(`^\s*([A-Za-z0-9_]+)\s*=\s*'([^']*)'`)
	reNum := regexp.MustCompile(`^\s*([A-Za-z0-9_]+)\s*=\s*(\d+)`)
	reBool := regexp.MustCompile(`^\s*([A-Za-z0-9_]+)\s*=\s*\$(true|false)`)

	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := reStr.FindStringSubmatch(line); len(m) == 3 {
			k, v := m[1], m[2]
			switch k {
			case "MountDir":
				if strings.TrimSpace(v) != "" {
					cfg.MountDir = filepath.Clean(strings.TrimSpace(v))
				}
			case "StorageMode":
				if strings.TrimSpace(v) != "" {
					cfg.StorageMode = strings.ToLower(strings.TrimSpace(v))
				}
			case "VolumeLabel":
				cfg.VolumeLabel = v
			case "CNSource":
				cfg.CNSource = v
			case "GlobalSource":
				cfg.GlobalSource = v
			case "Launcher":
				cfg.Launcher = v
			case "CNBranch":
				cfg.CNBranch = v
			case "GlobalBranch":
				cfg.GlobalBranch = v
			case "CNRegion":
				cfg.CNRegion = v
			case "GlobalRegion":
				cfg.GlobalRegion = v
			case "CNAccount":
				cfg.CNAccount = v
			case "GlobalAccount":
				cfg.GlobalAccount = v
			case "CNLanguage":
				cfg.CNLanguage = v
			case "GlobalLanguage":
				cfg.GlobalLanguage = v
			case "BattleNetConfigPath":
				cfg.BattleNetConfigPath = v
			case "SnapshotRoot":
				cfg.SnapshotRoot = v
			}
		} else if m := reNum.FindStringSubmatch(line); len(m) == 3 {
			if m[1] == "CapacityGiB" {
				if n, err := strconv.Atoi(m[2]); err == nil {
					cfg.CapacityGiB = n
				}
			}
		} else if m := reBool.FindStringSubmatch(line); len(m) == 3 {
			val := strings.EqualFold(m[2], "true")
			switch m[1] {
			case "EnableAccountSwitch":
				cfg.EnableAccountSwitch = val
			case "EnableAuthSnapshot":
				cfg.EnableAuthSnapshot = val
			case "AutoCloseBattleNet":
				cfg.AutoCloseBattleNet = val
			}
		}
	}
	return cfg, true
}
