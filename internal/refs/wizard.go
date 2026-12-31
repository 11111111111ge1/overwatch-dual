package refs

import (
	"crypto/sha256"
	"encoding/json"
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
	StorageMode          string          `json:"storageMode"` // "refs" | "diff"
	DetectedLauncher     string          `json:"detectedLauncher"`
	DetectedCNSource     string          `json:"detectedCNSource"`
	DetectedGlobalSource string          `json:"detectedGlobalSource"`
	ActiveFolder         FolderStatus    `json:"activeFolder"`
	CNFolder             FolderStatus    `json:"cnFolder"`
	GlobalFolder         FolderStatus    `json:"globalFolder"`
	VHDXReady            bool            `json:"vhdxReady"`
	DualMigrated         bool            `json:"dualMigrated"`
	PendingCN            bool            `json:"pendingCN"`
	PendingGlobal        bool            `json:"pendingGlobal"`
	ShortcutsReady       bool            `json:"shortcutsReady"`
	RecommendedStep      int             `json:"recommendedStep"` // 1..5
	StepsDone            []bool          `json:"stepsDone"`       // length 5 for steps 1..5
	AllDone              bool            `json:"allDone"`
}

// UninstallPreview describes all local artifacts managed by this tool so the user can review before uninstalling.
type UninstallPreview struct {
	StorageMode      string   `json:"storageMode"`
	Shortcuts        []string `json:"shortcuts"`
	VHDXPath         string   `json:"vhdxPath"`
	VHDXFiles        []string `json:"vhdxFiles"`
	VHDXExists       bool     `json:"vhdxExists"`
	VHDXSizeBytes    int64    `json:"vhdxSizeBytes"`
	Mounted          bool     `json:"mounted"`
	MountDir         string   `json:"mountDir"`
	AutoMountEnabled bool     `json:"autoMountEnabled"`
	ConfigDir        string   `json:"configDir"`
	ConfigDirExists  bool     `json:"configDirExists"`
	SnapshotRoot     string   `json:"snapshotRoot"`
	SnapshotCount    int      `json:"snapshotCount"`
	SnapshotPlan     string   `json:"snapshotPlan"`
	SnapshotWarning  string   `json:"snapshotWarning"`
	RunningProcesses []string `json:"runningProcesses"`
	ExecutablePath   string   `json:"executablePath"`
}

// UninstallOptions controls which components are removed during uninstall.
type UninstallOptions struct {
	RemoveShortcuts bool   `json:"removeShortcuts"`
	RemoveAutoMount bool   `json:"removeAutoMount"`
	DismountVHDX    bool   `json:"dismountVHDX"`
	DeleteVHDX      bool   `json:"deleteVHDX"`
	RemoveSnapshots bool   `json:"removeSnapshots"`
	SnapshotPlan    string `json:"snapshotPlan"`
	RemoveConfig    bool   `json:"removeConfig"`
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
			name == "守望先锋-国服（差分VHDX）.lnk" ||
			name == "守望先锋-国际服（差分VHDX）.lnk" ||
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
	mode := pre.EffectiveStorageMode
	st := InstallWizardState{
		Preflight:        pre,
		StorageMode:      mode,
		DetectedLauncher: detectLauncherPath(cfg.Launcher),
		StepsDone:        make([]bool, 5),
		RecommendedStep:  1,
	}
	st.DetectedCNSource, st.DetectedGlobalSource = detectOverwatchSources(cfg)
	pending := readPendingInitState(cfg)
	st.PendingCN = pending.PendingCN
	st.PendingGlobal = pending.PendingGlobal

	if mode == config.StorageModeDiff {
		vol, err := AssertDiffVolume(cfg)
		st.VHDXReady = pre.DiffVHDX.BaseExists && err == nil
		if st.VHDXReady {
			st.ActiveFolder = ReadBuildInfo(activeDirFn(cfg))
			st.DualMigrated = ActiveGameMode(cfg, vol) != "Unknown"
		}
	} else {
		_, err := AssertReFSVolume(cfg)
		st.VHDXReady = pre.VHDXExists && err == nil
		if st.VHDXReady {
			st.ActiveFolder = ReadBuildInfo(activeDirFn(cfg))
			st.CNFolder = ReadBuildInfo(cnDirFn(cfg))
			st.GlobalFolder = ReadBuildInfo(globalDirFn(cfg))
			st.DualMigrated = refsLayout(cfg) != "Unknown"
		}
	}

	desktop := desktopDir()
	_, errCNReFS := os.Stat(filepath.Join(desktop, "守望先锋-国服（ReFS）.lnk"))
	_, errGLReFS := os.Stat(filepath.Join(desktop, "守望先锋-国际服（ReFS）.lnk"))
	_, errCNDiff := os.Stat(filepath.Join(desktop, "守望先锋-国服（差分VHDX）.lnk"))
	_, errGLDiff := os.Stat(filepath.Join(desktop, "守望先锋-国际服（差分VHDX）.lnk"))
	if mode == config.StorageModeDiff {
		st.ShortcutsReady = (errCNDiff == nil && errGLDiff == nil) || (errCNReFS == nil && errGLReFS == nil)
	} else {
		st.ShortcutsReady = errCNReFS == nil && errGLReFS == nil
	}

	// Step 1: Environment & config ready (if already migrated, source dirs are no longer required).
	// DevDrive is only required when the user explicitly forced StorageMode="refs"; in "auto" or "diff"
	// mode, Win10 / earlier Win11 automatically uses Differencing VHDX!
	cnReady := pre.CNSourceStatus.Exists && pre.CNSourceStatus.Error == "" && pre.CNSourceStatus.Branch == cfg.CNBranch
	glReady := pre.GlobalSourceStatus.Exists && pre.GlobalSourceStatus.Error == "" && pre.GlobalSourceStatus.Branch == cfg.GlobalBranch
	sourcesReady := cnReady || glReady
	storageEnvOk := pre.DevDriveSupported || cfg.EffectiveStorageModePref() != config.StorageModeReFS
	step1 := storageEnvOk && pre.MountHostIsNTFS && pre.LauncherExists && (st.DualMigrated || sourcesReady)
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

func existingManagedVHDXPaths(cfg config.Config) []string {
	// Order children before parent so dismount/delete works cleanly
	candidates := []string{
		cfg.CNVHDXPath(),
		cfg.GlobalVHDXPath(),
		cfg.BaseVHDXPath(),
		cfg.VHDXPath(),
	}
	var out []string
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// DismountVHDX safely removes the NTFS folder access path and dismounts all managed VHDX files (ReFS or Differencing) via UAC RunAs.
func DismountVHDX(cfg config.Config, logFn func(string)) error {
	unlock, err := lockDeployment(cfg)
	if err != nil {
		return err
	}
	defer unlock()
	return dismountVHDXInternal(cfg, false, logFn)
}

func dismountVHDXInternal(cfg config.Config, alsoRemoveAutoMount bool, logFn func(string)) error {
	vhdxFiles := existingManagedVHDXPaths(cfg)
	if len(vhdxFiles) == 0 {
		return fmt.Errorf("未找到任何受管虚拟磁盘文件：%s", cfg.RuntimeDir)
	}
	if err := waitUntilIdleFn(cfg.AutoCloseBattleNet, 45*time.Second, logFn); err != nil {
		return err
	}
	mountDir := cfg.EffectiveMountDir()
	// Do not act on a different currently mounted volume, even if its label
	// happens to match. A mounted base during interrupted migration may
	// still need detaching, so inspect exact image ownership here.
	if vol := getVolumeInfoFn(cfg.MountRoot()); vol.Ready {
		img, err := mountedImagesFn(cfg, vol)
		own := false
		if err == nil {
			for _, path := range vhdxFiles {
				if sameImage(img.leaf, path) {
					own = true
					break
				}
			}
		}
		if !own || vol.VolumeLabel != cfg.VolumeLabel {
			return fmt.Errorf("挂载点上的卷不属于当前受管磁盘，已停止卸载")
		}
	}

	var quotedPaths []string
	for _, p := range vhdxFiles {
		quotedPaths = append(quotedPaths, "'"+escapePS(p)+"'")
	}

	removeTaskBlock := ""
	if alsoRemoveAutoMount {
		removeTaskBlock = fmt.Sprintf(`$amTask = Get-ScheduledTask -TaskName '%s' -ErrorAction SilentlyContinue
if ($amTask) {
  Unregister-ScheduledTask -TaskName '%s' -Confirm:$false
}
`, escapePS(AutoMountTaskName), escapePS(AutoMountTaskName))
	}

	dpFile := filepath.Join(os.TempDir(), fmt.Sprintf("ow-dismount-dp-%d.txt", time.Now().UnixNano()))
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
%s
$vhds=@(%s)
$mountDir='%s'
$label='%s'
$dpFile='%s'
$normMount=$mountDir.TrimEnd('\')
%sforeach($vhd in $vhds){
  Detach-OverwatchVHDX -VhdPath $vhd -MountDir $normMount -ExpectedLabel $label -DiskPartScript $dpFile
}
exit 0
`, psMountHelpers, strings.Join(quotedPaths, ","), escapePS(mountDir), escapePS(cfg.VolumeLabel), escapePS(dpFile), removeTaskBlock)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-dismount-%d.ps1", time.Now().UnixNano()))
	if err := writePSScript(tmpScript, script); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	if alsoRemoveAutoMount {
		logFn("等待 Windows UAC 确认移除开机自动挂载任务并安全卸载 VHDX 文件夹…")
	} else {
		logFn("等待 Windows UAC 确认安全卸载 VHDX 文件夹…")
	}
	code, err := runElevatedPowerShellFn(tmpScript, nil, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("卸载 VHDX 文件夹失败（退出码 %d），请确认没有程序占用 %s", code, mountDir)
	}
	vol := getVolumeInfoFn(cfg.MountRoot())
	if vol.Ready && (strings.EqualFold(vol.FileSystem, "ReFS") || strings.EqualFold(vol.FileSystem, "NTFS")) && vol.VolumeLabel == cfg.VolumeLabel {
		return fmt.Errorf("VHDX 文件夹似乎仍处于挂载状态（%s），请关闭占用窗口后重试", mountDir)
	}
	logFn("已安全卸载 VHDX 文件夹：" + mountDir)
	return nil
}

// Keep preview and execution on the same allow-list, including legacy snapshots.
func planSnapshotRemoval(cfg config.Config) ([]battlenet.SnapshotSummary, string, error) {
	root := filepath.Clean(cfg.EffectiveSnapshotRoot())
	if !filepath.IsAbs(root) || filepath.Dir(root) == root {
		return nil, "", fmt.Errorf("快照目录必须为独立的绝对路径，不能是磁盘根目录")
	}
	for _, other := range []string{cfg.CNSource, cfg.GlobalSource, cfg.RuntimeDir, cfg.EffectiveMountDir()} {
		if strings.TrimSpace(other) == "" {
			continue
		}
		p := filepath.Clean(other)
		if strings.EqualFold(root, p) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(root)+"\\") ||
			strings.HasPrefix(strings.ToLower(root), strings.ToLower(p)+"\\") {
			return nil, "", fmt.Errorf("快照目录与运行目录、挂载点或游戏目录冲突，已停止清理")
		}
	}
	// Reject reparse-point ancestors as well: a seemingly independent
	// custom root can otherwise alias an unrelated game directory.
	for p := root; filepath.Dir(p) != p; p = filepath.Dir(p) {
		if rp, err := IsReparsePoint(p); rp || (err != nil && !os.IsNotExist(err)) {
			return nil, "", fmt.Errorf("快照目录无法核实或包含重解析点，已停止清理")
		}
	}
	if _, err := os.ReadDir(root); err != nil && !os.IsNotExist(err) {
		return nil, "", err
	}
	snaps := battlenet.ListSnapshots(root)
	raw, err := json.Marshal(snaps)
	if err != nil {
		return nil, "", err
	}
	return snaps, fmt.Sprintf("%x", sha256.Sum256(append([]byte(root+"\x00"), raw...))), nil
}

// Children must be gone before removing the base, even if directory enumeration
// skipped an inaccessible child. Restore read-only attributes after a failed delete.
func removeDiskFile(cfg config.Config, path string) error {
	if strings.EqualFold(path, cfg.BaseVHDXPath()) {
		for _, child := range []string{cfg.CNVHDXPath(), cfg.GlobalVHDXPath()} {
			if _, err := os.Lstat(child); !os.IsNotExist(err) {
				return fmt.Errorf("子盘仍存在或无法确认已移除，保留只读父盘")
			}
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if rp, e := IsReparsePoint(path); e != nil || rp || !info.Mode().IsRegular() {
		return fmt.Errorf("无法确认受管磁盘文件")
	}
	readonly := info.Mode().Perm()&0200 == 0
	if readonly {
		if err := os.Chmod(path, 0666); err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil {
		if readonly {
			if restoreErr := os.Chmod(path, info.Mode().Perm()); restoreErr != nil {
				return fmt.Errorf("%w，且无法恢复只读属性：%v", err, restoreErr)
			}
		}
		return err
	}
	return nil
}

// GetUninstallPreview collects all removable items managed by this tool for user review.
func GetUninstallPreview(cfg config.Config) UninstallPreview {
	mode := DetectedStorageMode(cfg)
	if mode == "" {
		mode = cfg.EffectiveStorageModePref()
	}
	vhdxFiles := existingManagedVHDXPaths(cfg)
	var totalSize int64
	for _, f := range vhdxFiles {
		if fi, err := os.Stat(f); err == nil && !fi.IsDir() {
			totalSize += fi.Size()
		}
	}
	primaryPath := cfg.VHDXPath()
	if mode == config.StorageModeDiff {
		primaryPath = cfg.BaseVHDXPath()
	}

	p := UninstallPreview{
		StorageMode:      mode,
		Shortcuts:        FindManagedShortcuts(),
		VHDXPath:         primaryPath,
		VHDXFiles:        vhdxFiles,
		VHDXExists:       len(vhdxFiles) > 0,
		VHDXSizeBytes:    totalSize,
		MountDir:         cfg.EffectiveMountDir(),
		AutoMountEnabled: getAutoMountStatusFn(config.DefaultConfigPath()).Enabled,
		ConfigDir:        filepath.Dir(config.DefaultConfigPath()),
		SnapshotRoot:     cfg.EffectiveSnapshotRoot(),
	}
	if p.VHDXFiles == nil {
		p.VHDXFiles = []string{}
	}
	vol := getVolumeInfoFn(cfg.MountRoot())
	if vol.Ready && (strings.EqualFold(vol.FileSystem, "ReFS") || strings.EqualFold(vol.FileSystem, "NTFS")) && vol.VolumeLabel == cfg.VolumeLabel {
		p.Mounted = true
	}
	if fi, err := os.Stat(p.ConfigDir); err == nil && fi.IsDir() {
		p.ConfigDirExists = true
	}
	snaps, plan, err := planSnapshotRemoval(cfg)
	if err != nil {
		p.SnapshotWarning = err.Error()
	} else {
		p.SnapshotCount = len(snaps)
		p.SnapshotPlan = plan
	}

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
	if !opts.RemoveShortcuts && !opts.RemoveAutoMount && !opts.DismountVHDX && !opts.DeleteVHDX && !opts.RemoveSnapshots && !opts.RemoveConfig {
		res.Message = "未选择任何卸载项"
		return res, fmt.Errorf("请至少勾选一项要清理或卸载的内容")
	}

	unlock, err := lockDeployment(cfg)
	if err != nil {
		res.Message = err.Error()
		res.Errors = append(res.Errors, res.Message)
		return res, err
	}
	defer unlock()
	var snaps []battlenet.SnapshotSummary
	if opts.RemoveSnapshots {
		var plan string
		snaps, plan, err = planSnapshotRemoval(cfg)
		if err == nil && (opts.SnapshotPlan == "" || opts.SnapshotPlan != plan) {
			err = fmt.Errorf("快照清单已更改，请刷新预览并重新确认")
		}
		if err != nil {
			res.Message = err.Error()
			res.Errors = append(res.Errors, res.Message)
			return res, err
		}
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

	// 2. Dismount VHDX (required whenever DeleteVHDX is also selected) + optionally remove AutoMount task in the SAME UAC call
	needDismount := opts.DismountVHDX || opts.DeleteVHDX
	vhdxFiles := existingManagedVHDXPaths(cfg)
	vhdxExists := len(vhdxFiles) > 0
	autoMountHandledInDismount := false

	dismountOk := true
	if needDismount {
		if !vhdxExists {
			res.SkippedItems = append(res.SkippedItems, "虚拟磁盘 VHDX（文件不存在）")
		} else {
			combineTask := opts.RemoveAutoMount
			if err := dismountVHDXInternal(cfg, combineTask, logFn); err != nil {
				dismountOk = false
				msg := "卸载 VHDX 文件夹失败：" + err.Error()
				res.Errors = append(res.Errors, msg)
				logFn(msg)
			} else {
				res.RemovedItems = append(res.RemovedItems, "已卸载 VHDX 文件夹："+cfg.EffectiveMountDir())
				if combineTask {
					autoMountHandledInDismount = true
					res.RemovedItems = append(res.RemovedItems, "已移除开机自动挂载计划任务："+AutoMountTaskName)
				}
			}
		}
	}

	// 2b. Standalone AutoMount task removal when not already merged into DismountVHDX
	if opts.RemoveAutoMount && !autoMountHandledInDismount {
		if !getAutoMountStatusFn(config.DefaultConfigPath()).Enabled {
			res.SkippedItems = append(res.SkippedItems, "开机自动挂载计划任务（未开启）")
		} else if err := DisableAutoMountTask(logFn); err != nil {
			msg := "移除开机自动挂载计划任务失败：" + err.Error()
			res.Errors = append(res.Errors, msg)
			logFn(msg)
		} else {
			res.RemovedItems = append(res.RemovedItems, "已移除开机自动挂载计划任务："+AutoMountTaskName)
		}
	}

	// 3. Delete VHDX (only if dismount succeeded)
	if opts.DeleteVHDX {
		if !vhdxExists {
			res.SkippedItems = append(res.SkippedItems, "删除 VHDX（文件不存在）")
		} else if !dismountOk {
			msg := "由于 VHDX 文件夹卸载未成功，已跳过删除 VHDX 文件以防数据损坏"
			res.Errors = append(res.Errors, msg)
			logFn(msg)
		} else {
			allRemoved := true
			for _, vhdxPath := range vhdxFiles {
				if err := removeDiskFile(cfg, vhdxPath); err != nil {
					allRemoved = false
					msg := fmt.Sprintf("删除 VHDX 文件失败 (%s): %v。已停止删除后续磁盘并保留配置。", vhdxPath, err)
					res.Errors = append(res.Errors, msg)
					logFn(msg)
					break
				}
				res.RemovedItems = append(res.RemovedItems, "已删除 VHDX："+vhdxPath)
				logFn("已删除 VHDX 文件：" + vhdxPath)
			}
			if allRemoved {
				for _, aux := range []string{
					filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt"),
					filepath.Join(cfg.RuntimeDir, "create-diff-diskpart.txt"),
					cfg.DiffStatePath(),
					cfg.PendingInitStatePath(),
				} {
					if _, err := os.Stat(aux); err == nil {
						_ = os.Remove(aux)
					}
				}
				// Remove mount directory only if it is no longer a reparse point and is completely empty
				mountDir := cfg.EffectiveMountDir()
				if fi, err := os.Stat(mountDir); err == nil && fi.IsDir() {
					if rp, rpErr := IsReparsePoint(mountDir); rpErr == nil && !rp {
						if entries, rdErr := os.ReadDir(mountDir); rdErr == nil && len(entries) == 0 {
							_ = os.Remove(mountDir)
						}
					}
				}
			}
		}
	}

	// Never discard recovery information after a partial disk operation.
	if needDismount && len(res.Errors) > 0 {
		res.Message = "卸载未完成，已保留快照、配置与账号本，请排查失败项后重试。"
		return res, fmt.Errorf("%s", res.Message)
	}

	if opts.RemoveSnapshots {
		root := cfg.EffectiveSnapshotRoot()
		if len(snaps) == 0 {
			res.SkippedItems = append(res.SkippedItems, "未找到可安全清理的快照，已保留目录")
		}
		for _, snap := range snaps {
			if err := battlenet.RemoveSnapshotAt(root, snap); err != nil {
				res.Message = "清理快照失败，已保留配置：" + err.Error()
				res.Errors = append(res.Errors, res.Message)
				return res, err
			}
			res.RemovedItems = append(res.RemovedItems, "已删除登录态快照（"+snap.Region+"）")
		}
		// Remove only an empty directory. Never remove unknown children.
		if len(snaps) > 0 {
			if entries, e := os.ReadDir(root); e == nil && len(entries) == 0 {
				_ = os.Remove(root)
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
			filepath.Join(cfgDir, "auto-mount.log"),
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
