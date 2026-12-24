package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Config holds all persistent settings for Overwatch Dual-ReFS Manager.
type Config struct {
	RuntimeDir          string `json:"runtimeDir"`
	DriveLetter         string `json:"driveLetter"`
	VolumeLabel         string `json:"volumeLabel"`
	CapacityGiB         int    `json:"capacityGiB"`
	CNSource            string `json:"cnSource"`
	GlobalSource        string `json:"globalSource"`
	Launcher            string `json:"launcher"`
	CNBranch            string `json:"cnBranch"`
	GlobalBranch        string `json:"globalBranch"`
	CNRegion            string `json:"cnRegion"`
	GlobalRegion        string `json:"globalRegion"`
	EnableAccountSwitch bool   `json:"enableAccountSwitch"`
	EnableAuthSnapshot  bool   `json:"enableAuthSnapshot"`
	AutoCloseBattleNet  bool   `json:"autoCloseBattleNet"`
	CNAccount           string `json:"cnAccount"`
	GlobalAccount       string `json:"globalAccount"`
	CNLanguage              string `json:"cnLanguage"`
	GlobalLanguage          string `json:"globalLanguage"`
	BattleNetConfigPath     string `json:"battleNetConfigPath"`
	SnapshotRoot            string `json:"snapshotRoot"`
	DebugMode               bool   `json:"debugMode"`
	AutoDedupOnSeasonUpdate bool   `json:"autoDedupOnSeasonUpdate"`
	LastDedupSeason         string `json:"lastDedupSeason"`
	LastDedupTime           string `json:"lastDedupTime"`
	LastDedupBytes          int64  `json:"lastDedupBytes"`
}

func DefaultConfigPath() string {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, "OverwatchDualRefs", "config.json")
}

func DefaultSnapshotRoot() string {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, "OverwatchDualRefs", "Snapshots")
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
	return Config{
		RuntimeDir:          filepath.Join(home, "Overwatch-Dual-Test"),
		DriveLetter:         "R",
		VolumeLabel:         "Overwatch-ReFS",
		CapacityGiB:         200,
		CNSource:            `C:\Program Files (x86)\Overwatch`,
		GlobalSource:        filepath.Join(home, "Overwatch-Dual-Test", "Overwatch"),
		Launcher:            `C:\Program Files (x86)\Battle.net\Battle.net Launcher.exe`,
		CNBranch:            "cn",
		GlobalBranch:        "kr",
		CNRegion:            "CN",
		GlobalRegion:        "TW",
		EnableAccountSwitch:     false,
		EnableAuthSnapshot:      false,
		AutoCloseBattleNet:      true,
		DebugMode:               false,
		AutoDedupOnSeasonUpdate: true,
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

func (c Config) DriveRoot() string {
	return strings.ToUpper(strings.TrimSpace(c.DriveLetter)) + `:\`
}

func (c Config) VHDXPath() string {
	return filepath.Join(c.RuntimeDir, "Overwatch-ReFS.vhdx")
}

func (c Config) ActiveDir() string {
	return filepath.Join(c.DriveRoot(), "Overwatch")
}

func (c Config) CNDir() string {
	return filepath.Join(c.DriveRoot(), "Overwatch-CN")
}

func (c Config) GlobalDir() string {
	return filepath.Join(c.DriveRoot(), "Overwatch-Global")
}

func (c Config) Validate() error {
	if !regexp.MustCompile(`^[D-Z]$`).MatchString(c.DriveLetter) {
		return fmt.Errorf("盘符必须为 D-Z 单个大写字母，当前为 %q", c.DriveLetter)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`).MatchString(c.VolumeLabel) {
		return fmt.Errorf("卷标格式非法：%q", c.VolumeLabel)
	}
	if c.CapacityGiB < 100 || c.CapacityGiB > 2048 {
		return fmt.Errorf("虚拟磁盘容量需在 100~2048 GiB 之间，当前为 %d", c.CapacityGiB)
	}
	if strings.TrimSpace(c.CNBranch) == "" || strings.TrimSpace(c.GlobalBranch) == "" || c.CNBranch == c.GlobalBranch {
		return fmt.Errorf("国服与国际服分支名不能为空且必须不同")
	}
	if strings.TrimSpace(c.CNRegion) == "" || strings.TrimSpace(c.GlobalRegion) == "" {
		return fmt.Errorf("区服代码不能为空")
	}
	if strings.TrimSpace(c.RuntimeDir) == "" || !filepath.IsAbs(c.RuntimeDir) {
		return fmt.Errorf("运行目录（存放 VHDX）必须是绝对路径")
	}
	if strings.TrimSpace(c.Launcher) == "" || !filepath.IsAbs(c.Launcher) {
		return fmt.Errorf("战网启动器路径必须是绝对路径")
	}
	for _, acc := range []string{c.CNAccount, c.GlobalAccount} {
		if strings.ContainsAny(acc, "\r\n\",") || len(acc) > 128 {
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

// Load loads config.json; if absent, tries importing an existing settings.psd1.
func Load() (Config, string, error) {
	cfgPath := DefaultConfigPath()
	if data, err := os.ReadFile(cfgPath); err == nil {
		cfg := DefaultConfig()
		if err := json.Unmarshal(data, &cfg); err != nil {
			return cfg, cfgPath, fmt.Errorf("解析配置文件失败: %w", err)
		}
		cfg.DriveLetter = strings.ToUpper(strings.TrimSpace(cfg.DriveLetter))
		return cfg, cfgPath, nil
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
			_ = Save(imported)
			return imported, cfgPath, nil
		}
	}
	return cfg, cfgPath, nil
}

func Save(cfg Config) error {
	cfg.DriveLetter = strings.ToUpper(strings.TrimSpace(cfg.DriveLetter))
	if err := cfg.Validate(); err != nil {
		return err
	}
	cfgPath := DefaultConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(cfgPath, data, 0o600)
}

func tryImportPSD1(path string) (Config, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, false
	}
	cfg := DefaultConfig()
	cfg.RuntimeDir = filepath.Dir(path)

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
			case "DriveLetter":
				cfg.DriveLetter = strings.ToUpper(v)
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
