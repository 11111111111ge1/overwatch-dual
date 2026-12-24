package refs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"overwatch-dual-gui/internal/battlenet"
	"overwatch-dual-gui/internal/config"
)

// InstallWizardState aggregates environment checks, auto-detected paths, and step completion for the Install Wizard.
type InstallWizardState struct {
	Preflight            PreflightReport `json:"preflight"`
	DetectedLauncher     string          `json:"detectedLauncher"`
	DetectedCNSource     string          `json:"detectedCNSource"`
	DetectedGlobalSource string          `json:"detectedGlobalSource"`
	ActiveFolder         FolderStatus    `json:"activeFolder"`
	CNFolder             FolderStatus    `json:"cnFolder"`
	GlobalFolder         FolderStatus    `json:"globalFolder"`
	VHDXReady            bool            `json:"vhdxReady"`
	DualMigrated         bool            `json:"dualMigrated"`
	ShortcutsReady       bool            `json:"shortcutsReady"`
	RecommendedStep      int             `json:"recommendedStep"` // 1..5
	StepsDone            []bool          `json:"stepsDone"`       // length 5 for steps 1..5
	AllDone              bool            `json:"allDone"`
}

// UninstallPreview describes all local artifacts managed by this tool so the user can review before uninstalling.
type UninstallPreview struct {
	Shortcuts        []string `json:"shortcuts"`
	VHDXPath         string   `json:"vhdxPath"`
	VHDXExists       bool     `json:"vhdxExists"`
	VHDXSizeBytes    int64    `json:"vhdxSizeBytes"`
	DriveMounted     bool     `json:"driveMounted"`
	DriveRoot        string   `json:"driveRoot"`
	ConfigDir        string   `json:"configDir"`
	ConfigDirExists  bool     `json:"configDirExists"`
	SnapshotRoot     string   `json:"snapshotRoot"`
	SnapshotCount    int      `json:"snapshotCount"`
	RunningProcesses []string `json:"runningProcesses"`
	ExecutablePath   string   `json:"executablePath"`
}

// UninstallOptions controls which components are removed during uninstall.
type UninstallOptions struct {
	RemoveShortcuts bool `json:"removeShortcuts"`
	DismountVHDX    bool `json:"dismountVHDX"`
	DeleteVHDX      bool `json:"deleteVHDX"`
	RemoveSnapshots bool `json:"removeSnapshots"`
	RemoveConfig    bool `json:"removeConfig"`
}

// UninstallResult summarizes what was removed, skipped, or failed.
type UninstallResult struct {
	Success      bool     `json:"success"`
	Message      string   `json:"message"`
	RemovedItems []string `json:"removedItems"`
	SkippedItems []string `json:"skippedItems"`
	Errors       []string `json:"errors"`
}

func desktopDir() string {
	return filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
}

// FindManagedShortcuts locates desktop .lnk files created by OverwatchDualManager.
func FindManagedShortcuts() []string {
	desktop := desktopDir()
	entries, err := os.ReadDir(desktop)
	if err != nil {
		return []string{}
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".lnk") {
			continue
		}
		if name == "守望先锋-国服（ReFS）.lnk" ||
			name == "守望先锋-国际服（ReFS）.lnk" ||
			strings.HasPrefix(name, "守望先锋-CN-") ||
			strings.HasPrefix(name, "守望先锋-TW-") ||
			strings.HasPrefix(name, "守望先锋-KR-") ||
			strings.HasPrefix(name, "守望先锋-US-") ||
			strings.HasPrefix(name, "守望先锋-EU-") {
			out = append(out, filepath.Join(desktop, name))
		}
	}
	return out
}

func detectLauncherPath(current string) string {
	if fi, err := os.Stat(current); err == nil && !fi.IsDir() {
		return current
	}
	candidates := []string{
		`C:\Program Files (x86)\Battle.net\Battle.net Launcher.exe`,
		`C:\Program Files\Battle.net\Battle.net Launcher.exe`,
		`D:\Program Files (x86)\Battle.net\Battle.net Launcher.exe`,
		`D:\Battle.net\Battle.net Launcher.exe`,
		`E:\Program Files (x86)\Battle.net\Battle.net Launcher.exe`,
		`E:\Battle.net\Battle.net Launcher.exe`,
	}
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

func detectOverwatchSources(cfg config.Config) (string, string) {
	cnFound := ""
	glFound := ""
	if st := ReadBuildInfo(cfg.CNSource); st.Exists && st.Error == "" && st.Branch == cfg.CNBranch {
		cnFound = cfg.CNSource
	}
	if st := ReadBuildInfo(cfg.GlobalSource); st.Exists && st.Error == "" && st.Branch == cfg.GlobalBranch {
		glFound = cfg.GlobalSource
	}
	if cnFound != "" && glFound != "" {
		return cnFound, glFound
	}

	home, _ := os.UserHomeDir()
	candidates := []string{
		`C:\Program Files (x86)\Overwatch`,
		`C:\Program Files\Overwatch`,
		`C:\Games\Overwatch`,
		`D:\Overwatch`,
		`D:\Games\Overwatch`,
		`D:\Program Files (x86)\Overwatch`,
		`E:\Overwatch`,
		`E:\Games\Overwatch`,
		`F:\Overwatch`,
		`F:\Games\Overwatch`,
		filepath.Join(home, "Overwatch"),
		filepath.Join(home, "Overwatch-Dual-Test", "Overwatch"),
	}
	for _, dir := range candidates {
		st := ReadBuildInfo(dir)
		if !st.Exists || st.Error != "" {
			continue
		}
		if cnFound == "" && st.Branch == cfg.CNBranch {
			cnFound = dir
		}
		if glFound == "" && st.Branch == cfg.GlobalBranch {
			glFound = dir
		}
	}
	return cnFound, glFound
}

// GetInstallWizardState inspects current deployment progress and computes the recommended wizard step.
func GetInstallWizardState(cfg config.Config) InstallWizardState {
	pre := RunPreflight(cfg)
	st := InstallWizardState{
		Preflight:            pre,
		DetectedLauncher:     detectLauncherPath(cfg.Launcher),
		StepsDone:            make([]bool, 5),
		RecommendedStep:      1,
	}
	st.DetectedCNSource, st.DetectedGlobalSource = detectOverwatchSources(cfg)

	st.VHDXReady = pre.VHDXExists &&
		pre.DriveReady &&
		strings.EqualFold(pre.DriveFileSystem, "ReFS") &&
		pre.DriveLabel == cfg.VolumeLabel

	if st.VHDXReady {
		st.ActiveFolder = ReadBuildInfo(activeDirFn(cfg))
		st.CNFolder = ReadBuildInfo(cnDirFn(cfg))
		st.GlobalFolder = ReadBuildInfo(globalDirFn(cfg))
		count := 0
		if st.ActiveFolder.Exists && st.ActiveFolder.Error == "" {
			count++
		}
		if st.CNFolder.Exists && st.CNFolder.Error == "" {
			count++
		}
		if st.GlobalFolder.Exists && st.GlobalFolder.Error == "" {
			count++
		}
		st.DualMigrated = count >= 2
	}

	desktop := desktopDir()
	_, errCN := os.Stat(filepath.Join(desktop, "守望先锋-国服（ReFS）.lnk"))
	_, errGL := os.Stat(filepath.Join(desktop, "守望先锋-国际服（ReFS）.lnk"))
	st.ShortcutsReady = errCN == nil && errGL == nil

	// Step 1: Environment & config ready (if already migrated, source dirs are no longer required)
	sourcesReady := (pre.CNSourceStatus.Exists && pre.CNSourceStatus.Error == "" && pre.CNSourceStatus.Branch == cfg.CNBranch) &&
		(pre.GlobalSourceStatus.Exists && pre.GlobalSourceStatus.Error == "" && pre.GlobalSourceStatus.Branch == cfg.GlobalBranch)
	step1 := pre.DevDriveSupported && pre.LauncherExists && (st.DualMigrated || sourcesReady)
	step2 := st.VHDXReady
	step3 := st.DualMigrated
	step4 := pre.ProductDBOk
	step5 := st.ShortcutsReady

	st.StepsDone = []bool{step1, step2, step3, step4, step5}
	st.AllDone = step1 && step2 && step3 && step4 && step5

	switch {
	case !step1:
		st.RecommendedStep = 1
	case !step2:
		st.RecommendedStep = 2
	case !step3:
		st.RecommendedStep = 3
	case !step4:
		st.RecommendedStep = 4
	default:
		st.RecommendedStep = 5
	}
	return st
}

// DismountVHDX safely dismounts Overwatch-ReFS.vhdx via elevated PowerShell (UAC RunAs).
func DismountVHDX(cfg config.Config, logFn func(string)) error {
	vhdx := cfg.VHDXPath()
	if _, err := os.Stat(vhdx); err != nil {
		return fmt.Errorf("未找到虚拟磁盘文件：%s", vhdx)
	}
	if err := waitUntilIdleFn(cfg.AutoCloseBattleNet, 45*time.Second, logFn); err != nil {
		return err
	}

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$vhd='%s'
if(!(Test-Path -LiteralPath $vhd -PathType Leaf)){exit 0}
$img=Get-DiskImage -ImagePath $vhd
if($img.Attached){
  Dismount-DiskImage -ImagePath $vhd | Out-Null
}
exit 0
`, escapePS(vhdx))

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-dismount-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认安全卸载 ReFS 虚拟磁盘…")
	code, err := runElevatedPowerShellFn(tmpScript, nil, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("卸载 ReFS 虚拟磁盘失败（退出码 %d），请确认没有程序占用 %s", code, cfg.DriveRoot())
	}
	vol := getVolumeInfoFn(cfg.DriveRoot())
	if vol.Ready && strings.EqualFold(vol.FileSystem, "ReFS") && vol.VolumeLabel == cfg.VolumeLabel {
		return fmt.Errorf("虚拟磁盘似乎仍处于挂载状态（%s），请关闭占用窗口后重试", cfg.DriveRoot())
	}
	logFn("已安全卸载 ReFS 虚拟磁盘：" + vhdx)
	return nil
}

// GetUninstallPreview collects all removable items managed by this tool for user review.
func GetUninstallPreview(cfg config.Config) UninstallPreview {
	p := UninstallPreview{
		Shortcuts:    FindManagedShortcuts(),
		VHDXPath:     cfg.VHDXPath(),
		DriveRoot:    cfg.DriveRoot(),
		ConfigDir:    filepath.Dir(config.DefaultConfigPath()),
		SnapshotRoot: cfg.EffectiveSnapshotRoot(),
	}
	if fi, err := os.Stat(p.VHDXPath); err == nil && !fi.IsDir() {
		p.VHDXExists = true
		p.VHDXSizeBytes = fi.Size()
	}
	vol := getVolumeInfoFn(cfg.DriveRoot())
	if vol.Ready && strings.EqualFold(vol.FileSystem, "ReFS") && vol.VolumeLabel == cfg.VolumeLabel {
		p.DriveMounted = true
	}
	if fi, err := os.Stat(p.ConfigDir); err == nil && fi.IsDir() {
		p.ConfigDirExists = true
	}
	snaps := battlenet.ListSnapshots(p.SnapshotRoot)
	p.SnapshotCount = len(snaps)

	procs, _ := listMatchingProcessesFn([]string{"Overwatch.exe", "Battle.net.exe", "Battle.net Launcher.exe", "Agent.exe"})
	seen := map[string]bool{}
	for _, pr := range procs {
		if !seen[pr.Name] {
			seen[pr.Name] = true
			p.RunningProcesses = append(p.RunningProcesses, pr.Name)
		}
	}
	if p.RunningProcesses == nil {
		p.RunningProcesses = []string{}
	}
	if exe, err := os.Executable(); err == nil {
		p.ExecutablePath, _ = filepath.Abs(exe)
	}
	return p
}

// RunUninstall removes only the user-selected managed artifacts and never touches original game sources or Battle.net config.
func RunUninstall(cfg config.Config, opts UninstallOptions, logFn func(string)) (UninstallResult, error) {
	res := UninstallResult{
		RemovedItems: []string{},
		SkippedItems: []string{},
		Errors:       []string{},
	}
	if !opts.RemoveShortcuts && !opts.DismountVHDX && !opts.DeleteVHDX && !opts.RemoveSnapshots && !opts.RemoveConfig {
		res.Message = "未选择任何卸载项"
		return res, fmt.Errorf("请至少勾选一项要清理或卸载的内容")
	}

	// 1. Desktop shortcuts
	if opts.RemoveShortcuts {
		shortcuts := FindManagedShortcuts()
		if len(shortcuts) == 0 {
			res.SkippedItems = append(res.SkippedItems, "桌面快捷方式（未找到）")
		}
		for _, lnk := range shortcuts {
			if err := os.Remove(lnk); err != nil {
				msg := fmt.Sprintf("删除快捷方式失败 (%s): %v", filepath.Base(lnk), err)
				res.Errors = append(res.Errors, msg)
				logFn(msg)
			} else {
				res.RemovedItems = append(res.RemovedItems, "桌面快捷方式："+filepath.Base(lnk))
				logFn("已删除桌面快捷方式：" + filepath.Base(lnk))
			}
		}
	}

	// 2. Dismount VHDX (required whenever DeleteVHDX is also selected)
	needDismount := opts.DismountVHDX || opts.DeleteVHDX
	vhdxPath := cfg.VHDXPath()
	_, vhdxErr := os.Stat(vhdxPath)
	vhdxExists := vhdxErr == nil

	dismountOk := true
	if needDismount {
		if !vhdxExists {
			res.SkippedItems = append(res.SkippedItems, "ReFS 虚拟磁盘（文件不存在）")
		} else {
			if err := DismountVHDX(cfg, logFn); err != nil {
				dismountOk = false
				msg := "卸载 ReFS 虚拟磁盘失败：" + err.Error()
				res.Errors = append(res.Errors, msg)
				logFn(msg)
			} else {
				res.RemovedItems = append(res.RemovedItems, "已卸载 ReFS 虚拟磁盘："+cfg.DriveRoot())
			}
		}
	}

	// 3. Delete VHDX (only if dismount succeeded)
	if opts.DeleteVHDX {
		if !vhdxExists {
			res.SkippedItems = append(res.SkippedItems, "删除 VHDX（文件不存在）")
		} else if !dismountOk {
			msg := "由于虚拟磁盘卸载未成功，已跳过删除 VHDX 文件以防数据损坏"
			res.Errors = append(res.Errors, msg)
			logFn(msg)
		} else {
			if err := os.Remove(vhdxPath); err != nil {
				msg := fmt.Sprintf("删除 VHDX 文件失败 (%s): %v", vhdxPath, err)
				res.Errors = append(res.Errors, msg)
				logFn(msg)
			} else {
				res.RemovedItems = append(res.RemovedItems, "已删除 VHDX："+vhdxPath)
				logFn("已删除 ReFS 虚拟磁盘文件：" + vhdxPath)
				dpFile := filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt")
				if _, err := os.Stat(dpFile); err == nil {
					_ = os.Remove(dpFile)
				}
			}
		}
	}

	// 4. Remove local UnifiedAuth snapshots
	if opts.RemoveSnapshots {
		snapRoot := cfg.EffectiveSnapshotRoot()
		if _, err := os.Stat(snapRoot); err != nil {
			res.SkippedItems = append(res.SkippedItems, "本地快照目录（不存在）")
		} else {
			if err := os.RemoveAll(snapRoot); err != nil {
				msg := fmt.Sprintf("删除本地快照目录失败 (%s): %v", snapRoot, err)
				res.Errors = append(res.Errors, msg)
				logFn(msg)
			} else {
				res.RemovedItems = append(res.RemovedItems, "已删除本地快照目录："+snapRoot)
				logFn("已清理本地 UnifiedAuth 快照目录：" + snapRoot)
			}
		}
	}

	// 5. Remove local config & account book
	if opts.RemoveConfig {
		cfgDir := filepath.Dir(config.DefaultConfigPath())
		targets := []string{
			config.DefaultConfigPath(),
			battlenet.DefaultAccountBookPath(),
			filepath.Join(cfgDir, "app.log"),
		}
		removedAny := false
		for _, f := range targets {
			if _, err := os.Stat(f); err != nil {
				continue
			}
			if err := os.Remove(f); err != nil {
				msg := fmt.Sprintf("删除配置文件失败 (%s): %v", filepath.Base(f), err)
				res.Errors = append(res.Errors, msg)
				logFn(msg)
			} else {
				removedAny = true
				res.RemovedItems = append(res.RemovedItems, "已删除配置："+filepath.Base(f))
			}
		}
		if !removedAny {
			res.SkippedItems = append(res.SkippedItems, "本地配置与账号本（不存在）")
		} else {
			// Remove parent directory only if completely empty
			if entries, err := os.ReadDir(cfgDir); err == nil && len(entries) == 0 {
				_ = os.Remove(cfgDir)
			}
			logFn("已清理本地配置与账号本：" + cfgDir)
		}
	}

	if len(res.Errors) == 0 {
		res.Success = true
		res.Message = fmt.Sprintf("卸载/清理完成，共处理 %d 项。", len(res.RemovedItems))
		return res, nil
	}
	res.Success = false
	res.Message = fmt.Sprintf("卸载部分完成：成功 %d 项，失败 %d 项。", len(res.RemovedItems), len(res.Errors))
	return res, fmt.Errorf("%s", res.Message)
}
