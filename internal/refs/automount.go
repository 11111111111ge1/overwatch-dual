package refs

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"overwatch-dual-gui/internal/config"
)

// AutoMountTaskName is the Windows Task Scheduler name for silent boot-time VHDX mounting.
const AutoMountTaskName = "OverwatchDualAutoMount"

// AutoMountStatus describes the current state of the boot-time SYSTEM Scheduled Task.
type AutoMountStatus struct {
	TaskName       string `json:"taskName"`
	Enabled        bool   `json:"enabled"`
	State          string `json:"state"`
	ExePath        string `json:"exePath"`
	CurrentExePath string `json:"currentExePath"`
	ConfigPath     string `json:"configPath"`
	ExeMatches     bool   `json:"exeMatches"`
	ConfigMatches  bool   `json:"configMatches"`
	NeedsUpdate    bool   `json:"needsUpdate"`
}

var (
	currentExePathFn = func() (string, error) {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return filepath.Abs(exe)
	}
	getAutoMountStatusFn = GetAutoMountStatus
	configArgQuotedRe    = regexp.MustCompile(`(?i)--config(?:\s+|=)"([^"]+)"`)
	configArgBareRe      = regexp.MustCompile(`(?i)--config(?:\s+|=)(\S+)`)
	xmlDeclRe            = regexp.MustCompile(`(?is)<\?xml[^>]*\?>`)
)

type scheduledTaskXML struct {
	Settings struct {
		Enabled *bool `xml:"Enabled"`
	} `xml:"Settings"`
	Actions struct {
		Exec []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Exec"`
	} `xml:"Actions"`
}

func extractConfigArg(arguments string) string {
	if m := configArgQuotedRe.FindStringSubmatch(arguments); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	if m := configArgBareRe.FindStringSubmatch(arguments); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func decodeSchtasksXML(raw []byte) []byte {
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		u16 := make([]uint16, (len(raw)-2)/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(raw[2+i*2:])
		}
		raw = []byte(string(utf16.Decode(u16)))
	} else if bytes.IndexByte(raw, 0) >= 0 && len(raw)%2 == 0 {
		u16 := make([]uint16, len(raw)/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(raw[i*2:])
		}
		raw = []byte(string(utf16.Decode(u16)))
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	raw = xmlDeclRe.ReplaceAll(raw, nil)
	return bytes.TrimSpace(raw)
}

func parseScheduledTaskXML(raw []byte) (scheduledTaskXML, bool) {
	cleaned := decodeSchtasksXML(raw)
	if !bytes.Contains(cleaned, []byte("<Task")) {
		return scheduledTaskXML{}, false
	}
	var doc scheduledTaskXML
	if err := xml.Unmarshal(cleaned, &doc); err != nil {
		return scheduledTaskXML{}, false
	}
	return doc, true
}

// UpdateTargetExe leaves a standalone (pre-install) build in place. After installation
// the updater must service the same copy used by shortcuts and the scheduled task.
func UpdateTargetExe(cfg config.Config) (string, error) {
	cur, err := currentExePathFn()
	if err != nil {
		return "", err
	}
	if DetectedStorageMode(cfg) == "" {
		if _, err := os.Lstat(filepath.Join(cfg.RuntimeDir, filepath.Base(cur))); os.IsNotExist(err) {
			return cur, nil
		}
	}
	return EnsureExeInRuntimeDir(cfg, nil)
}

// GetAutoMountStatus inspects the Windows Scheduled Task via native schtasks.exe without requiring admin privileges.
func GetAutoMountStatus(configPath string) AutoMountStatus {
	curExe, _ := currentExePathFn()
	cleanCfg := strings.TrimSpace(configPath)
	if cleanCfg == "" {
		cleanCfg = config.DefaultConfigPath()
	}
	cleanCfg = filepath.Clean(cleanCfg)
	// Checking task status must never create or modify an installation.
	missingExe := false
	if cfg, err := config.LoadFromPath(cleanCfg); err == nil && curExe != "" {
		curExe = filepath.Join(cfg.RuntimeDir, filepath.Base(curExe))
		fi, err := os.Lstat(curExe)
		missingExe = err != nil || !fi.Mode().IsRegular()
	}

	st := AutoMountStatus{
		TaskName:       AutoMountTaskName,
		CurrentExePath: curExe,
	}

	out, code, err := runHiddenCommandFn("schtasks.exe", "/Query", "/TN", AutoMountTaskName, "/XML")
	if err != nil || code != 0 {
		return st
	}
	doc, ok := parseScheduledTaskXML([]byte(out))
	if !ok {
		return st
	}

	enabled := true
	if doc.Settings.Enabled != nil {
		enabled = *doc.Settings.Enabled
	}
	st.Enabled = enabled
	if enabled {
		st.State = "Ready"
	} else {
		st.State = "Disabled"
	}
	if len(doc.Actions.Exec) > 0 {
		st.ExePath = strings.Trim(strings.TrimSpace(doc.Actions.Exec[0].Command), `"`)
		st.ConfigPath = extractConfigArg(doc.Actions.Exec[0].Arguments)
	}

	if !missingExe && curExe != "" && st.ExePath != "" {
		st.ExeMatches = strings.EqualFold(filepath.Clean(curExe), filepath.Clean(st.ExePath))
	}
	if cleanCfg != "" && st.ConfigPath != "" {
		st.ConfigMatches = strings.EqualFold(cleanCfg, filepath.Clean(st.ConfigPath))
	}
	st.NeedsUpdate = st.Enabled && (!st.ExeMatches || !st.ConfigMatches)
	return st
}

// EnableAutoMountTask registers or updates the SYSTEM AtStartup Scheduled Task to silently mount the VHDX on boot.
func EnableAutoMountTask(cfg config.Config, configPath string, logFn func(string)) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	exePath, err := EnsureExeInRuntimeDir(cfg, logFn)
	if err != nil {
		return fmt.Errorf("无法准备开机挂载程序：%w", err)
	}
	cleanCfg := strings.TrimSpace(configPath)
	if cleanCfg == "" {
		cleanCfg = config.DefaultConfigPath()
	}
	cleanCfg, err = filepath.Abs(cleanCfg)
	if err != nil {
		return err
	}
	// Ensure config.json exists on disk so SYSTEM boot task can read it
	if _, statErr := os.Stat(cleanCfg); statErr != nil {
		if saveErr := config.Save(cfg); saveErr != nil {
			return fmt.Errorf("写入配置文件失败: %w", saveErr)
		}
	}

	taskArgs := fmt.Sprintf(`--auto-mount --config "%s"`, cleanCfg)
	workDir := filepath.Dir(exePath)

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$taskName = '%s'
$exePath = '%s'
$taskArgs = '%s'
$workDir = '%s'
if (!(Test-Path -LiteralPath $exePath -PathType Leaf)) { throw "Executable not found: $exePath" }
$action = New-ScheduledTaskAction -Execute $exePath -Argument $taskArgs -WorkingDirectory $workDir
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId 'NT AUTHORITY\SYSTEM' -LogonType ServiceAccount -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 5) -RestartCount 2 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Description 'Overwatch Dual Manager: silently mount managed VHDX folder at Windows startup' -Force | Out-Null
exit 0
`, escapePS(AutoMountTaskName), escapePS(exePath), escapePS(taskArgs), escapePS(workDir))

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-automount-enable-%d.ps1", time.Now().UnixNano()))
	if err := writePSScript(tmpScript, script); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	if logFn != nil {
		logFn("等待 Windows UAC 确认注册开机自动挂载计划任务（SYSTEM）…")
	}
	code, err := runElevatedPowerShellFn(tmpScript, nil, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("注册开机自动挂载计划任务失败（退出码 %d）", code)
	}
	if logFn != nil {
		logFn("已开启开机自动挂载计划任务（" + AutoMountTaskName + "），重启电脑后将自动静默挂载 VHDX。")
	}
	return nil
}

// DisableAutoMountTask removes the SYSTEM boot-time Scheduled Task via UAC.
func DisableAutoMountTask(logFn func(string)) error {
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$taskName = '%s'
$existing = Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
if ($existing) {
  Unregister-ScheduledTask -TaskName $taskName -Confirm:$false
}
exit 0
`, escapePS(AutoMountTaskName))

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-automount-disable-%d.ps1", time.Now().UnixNano()))
	if err := writePSScript(tmpScript, script); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	if logFn != nil {
		logFn("等待 Windows UAC 确认移除开机自动挂载计划任务…")
	}
	code, err := runElevatedPowerShellFn(tmpScript, nil, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("移除开机自动挂载计划任务失败（退出码 %d）", code)
	}
	if logFn != nil {
		logFn("已关闭并移除开机自动挂载计划任务（" + AutoMountTaskName + "）。")
	}
	return nil
}
