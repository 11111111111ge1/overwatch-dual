package refs

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"overwatch-dual-gui/internal/battlenet"
	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"

	"golang.org/x/sys/windows"
)

var (
	getVolumeInfoFn         = winapi.GetVolumeInfo
	getHostVolumeInfoFn     = winapi.GetHostVolumeInfo
	listMatchingProcessesFn = winapi.ListMatchingProcesses
	runHiddenCommandFn      = winapi.RunHiddenCommand
	runElevatedPowerShellFn = winapi.RunElevatedPowerShell
	waitUntilIdleFn         = winapi.WaitUntilIdle
	activeDirFn             = func(cfg config.Config) string { return cfg.ActiveDir() }
	cnDirFn                 = func(cfg config.Config) string { return cfg.CNDir() }
	globalDirFn             = func(cfg config.Config) string { return cfg.GlobalDir() }
)

// FolderStatus represents the state of one Overwatch directory on the ReFS drive.
type FolderStatus struct {
	Path    string `json:"path"`
	Exists  bool   `json:"exists"`
	Branch  string `json:"branch"`
	Version string `json:"version"`
	Error   string `json:"error"`
}

// ProductDBStatus describes whether Battle.net Agent product.db references the fixed active path.
type ProductDBStatus struct {
	Exists     bool `json:"exists"`
	Registered bool `json:"registered"`
}

// IsReparsePoint checks whether path has FILE_ATTRIBUTE_REPARSE_POINT.
func IsReparsePoint(path string) (bool, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil {
		return false, err
	}
	return (attrs & windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0, nil
}

// ReadBuildInfo parses .build.info and returns the unique active row's branch & version.
func ReadBuildInfo(dir string) FolderStatus {
	st := FolderStatus{Path: dir}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return st
	}
	st.Exists = true
	rp, err := IsReparsePoint(dir)
	if err != nil || rp {
		st.Error = "检测到重解析点/符号链接，拒绝操作"
		return st
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".build.info"))
	if err != nil {
		st.Error = "无法读取 .build.info"
		return st
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	var matches [][]string
	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		cols := strings.Split(line, "|")
		if len(cols) >= 2 && cols[1] == "1" {
			matches = append(matches, cols)
		}
	}
	if len(matches) != 1 {
		st.Error = fmt.Sprintf("活动分支行异常（找到 %d 行）", len(matches))
		return st
	}
	st.Branch = matches[0][0]
	if len(matches[0]) > 12 {
		st.Version = matches[0][12]
	}
	return st
}

// CheckProductDB checks whether C:\ProgramData\Battle.net\Agent\product.db references activeDir (read-only, never logs content).
func CheckProductDB(activeDir string) ProductDBStatus {
	progData := os.Getenv("ProgramData")
	if progData == "" {
		progData = `C:\ProgramData`
	}
	dbPath := filepath.Join(progData, `Battle.net\Agent\product.db`)
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		return ProductDBStatus{Exists: false, Registered: false}
	}
	fwd := strings.ReplaceAll(activeDir, `\`, `/`)
	ok := bytes.Contains(raw, []byte(fwd)) || bytes.Contains(raw, []byte(activeDir))
	return ProductDBStatus{Exists: true, Registered: ok}
}

// AssertReFSVolume validates that the configured mount folder is an active ReFS volume with the expected label.
func AssertReFSVolume(cfg config.Config) (winapi.VolumeInfo, error) {
	vol := getVolumeInfoFn(cfg.MountRoot())
	if !vol.Ready {
		return vol, fmt.Errorf("ReFS 挂载文件夹 %s 未挂载", cfg.EffectiveMountDir())
	}
	if !strings.EqualFold(vol.FileSystem, "ReFS") || vol.VolumeLabel != cfg.VolumeLabel {
		return vol, fmt.Errorf("挂载文件夹 %s 不是目标 ReFS 卷（当前：%s / %q，期望：ReFS / %q）",
			cfg.EffectiveMountDir(), vol.FileSystem, vol.VolumeLabel, cfg.VolumeLabel)
	}
	return vol, nil
}

func renameVerified(cfg config.Config, from, to, expectedBranch string) error {
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	allowed := map[string]bool{
		strings.ToLower(cfg.ActiveDir()): true,
		strings.ToLower(cfg.CNDir()):     true,
		strings.ToLower(cfg.GlobalDir()): true,
	}
	if !allowed[strings.ToLower(from)] || !allowed[strings.ToLower(to)] {
		return fmt.Errorf("非法的目录重命名路径")
	}
	st := ReadBuildInfo(from)
	if !st.Exists || st.Error != "" || st.Branch != expectedBranch {
		return fmt.Errorf("源目录分支校验失败：%s（期望 %s，实际 %s %s）", from, expectedBranch, st.Branch, st.Error)
	}
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("目标目录已存在：%s", to)
	}
	if err := os.Rename(from, to); err != nil {
		return fmt.Errorf("重命名目录失败：%w", err)
	}
	stAfter := ReadBuildInfo(to)
	if !stAfter.Exists || stAfter.Error != "" || stAfter.Branch != expectedBranch {
		return fmt.Errorf("重命名后分支复核失败：%s", to)
	}
	return nil
}

// SwitchRegion switches to CN or Global using the configured default account (if enabled).
func SwitchRegion(cfg config.Config, region string, noLaunch bool, logFn func(string)) error {
	if region != "CN" && region != "Global" {
		return fmt.Errorf("区服必须为 CN 或 Global")
	}
	targetRegionCode := cfg.CNRegion
	targetAccount := strings.TrimSpace(cfg.CNAccount)
	if region == "Global" {
		targetRegionCode = cfg.GlobalRegion
		targetAccount = strings.TrimSpace(cfg.GlobalAccount)
	}
	if !cfg.EnableAccountSwitch {
		targetAccount = ""
	}
	return SwitchAccount(cfg, targetAccount, targetRegionCode, noLaunch, logFn)
}

// SwitchAccount switches to ANY (account, regionCode) across all 5 Battle.net regions (CN/TW/KR/US/EU),
// automatically coordinating the matching ReFS game version (CN vs Global), graceful close, snapshot save/restore, and launch.
// If targetAccount is empty, only switches ReFS game directory + region launch parameter.
func SwitchAccount(cfg config.Config, targetAccount string, regionCode string, noLaunch bool, logFn func(string)) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	normRegion, err := battlenet.NormalizeRegion(regionCode)
	if err != nil {
		return err
	}
	targetAccount = strings.TrimSpace(targetAccount)
	gameVersion := battlenet.GameVersionForRegion(normRegion)

	mutexName := "Local\\OverwatchDualSwitcher-" + cfg.MutexKey()
	hMutex, err := winapi.AcquireNamedMutex(mutexName)
	if err != nil {
		return err
	}
	defer winapi.ReleaseNamedMutex(hMutex)

	want := cfg.CNBranch
	oldWant := cfg.GlobalBranch
	targetFolder := cfg.CNDir()
	otherFolder := cfg.GlobalDir()
	targetLang := strings.TrimSpace(cfg.CNLanguage)
	if gameVersion == "Global" {
		want = cfg.GlobalBranch
		oldWant = cfg.CNBranch
		targetFolder = cfg.GlobalDir()
		otherFolder = cfg.CNDir()
		targetLang = strings.TrimSpace(cfg.GlobalLanguage)
	}

	doAccount := targetAccount != ""
	sameAccountTarget := false
	bnetCfgPath := cfg.EffectiveBattleNetConfigPath()
	snapRoot := cfg.EffectiveSnapshotRoot()
	pendingState := readPendingInitState(cfg)
	targetPending := pendingState.isPending(gameVersion)
	otherVersion := "Global"
	if gameVersion == "Global" {
		otherVersion = "CN"
	}
	otherPending := pendingState.isPending(otherVersion)
	seedBranch := pendingState.seedBranch(cfg)

	// Differencing VHDX mode: wait for Battle.net/Agent idle FIRST, then swap mounted child VHDX only if needed.
	if DetectedStorageMode(cfg) == config.StorageModeDiff {
		if _, err := os.Stat(cfg.Launcher); err != nil {
			return fmt.Errorf("未找到战网启动器：%s", cfg.Launcher)
		}
		if !IsDiffMigrated(cfg) {
			return fmt.Errorf("差分 VHDX 尚未完成双服迁移，请先在安装引导中完成迁移")
		}
		if err := waitUntilIdleFn(cfg.AutoCloseBattleNet, 45*time.Second, logFn); err != nil {
			return err
		}

		// Auto-save outgoing snapshot while Battle.net & Agent are closed
		if doAccount && cfg.EnableAuthSnapshot {
			curState := battlenet.ReadConfigState(bnetCfgPath)
			if curState.Exists && curState.CurrentAccount != "" {
				sameAccountTarget = strings.EqualFold(curState.CurrentAccount, targetAccount) &&
					strings.EqualFold(curState.SelectedRegion, normRegion)
				if !sameAccountTarget {
					saved, err := battlenet.SaveSnapshot(snapRoot, bnetCfgPath, curState.CurrentAccount, curState.SelectedRegion)
					if err != nil {
						logFn("警告：自动保存切出账号快照失败（继续切换）：" + err.Error())
					} else {
						logFn(fmt.Sprintf("已自动刷新切出账号快照：%s [%s]（%d 个 UnifiedAuth 凭证）",
							saved.Account, saved.Region, saved.UnifiedAuthValueCount))
					}
				}
			}
		}

		needMount := true
		if vol, vErr := AssertDiffVolume(cfg); vErr == nil && vol.Ready {
			cur := ReadBuildInfo(activeDirFn(cfg))
			if cur.Exists && cur.Error == "" && cur.Branch == want && !targetPending {
				needMount = false
				logFn(fmt.Sprintf("差分 VHDX 活动目录已是 %s（分支 %s），无需重新挂载。", gameVersion, want))
			} else if targetPending && cur.Exists && cur.Error == "" && cur.Branch == want {
				needMount = false
				_ = clearVersionPending(cfg, gameVersion)
				targetPending = false
				logFn(fmt.Sprintf("检测到 %s 差分盘已完成首次更新（分支 %s），已自动转正。", gameVersion, want))
			} else if targetPending && strings.EqualFold(cfg.LastActiveMode, gameVersion) && cur.Exists && cur.Error == "" && cur.Branch == seedBranch {
				needMount = false
				logFn(fmt.Sprintf("差分 VHDX 当前已挂载待更新的 %s 差分盘（种子分支 %s）。", gameVersion, seedBranch))
			}
		}
		if needMount {
			if err := MountDiffVHDX(cfg, gameVersion, logFn); err != nil {
				return err
			}
		}
		finalActive := ReadBuildInfo(activeDirFn(cfg))
		if !finalActive.Exists || finalActive.Error != "" {
			return fmt.Errorf("差分 VHDX 切换后分支复核失败（期望 %s，实际 %s %s）", want, finalActive.Branch, finalActive.Error)
		}
		if finalActive.Branch == want {
			if targetPending {
				_ = clearVersionPending(cfg, gameVersion)
				logFn(fmt.Sprintf("检测到 %s 差分盘已完成首次更新（分支 %s），已自动转正。", gameVersion, want))
			}
		} else if targetPending && finalActive.Branch == seedBranch {
			logFn(fmt.Sprintf("已挂载共享差分盘用于 %s 首次初始化（当前分支 %s），请在战网启动后等待差异文件增量更新完成。", gameVersion, seedBranch))
		} else {
			return fmt.Errorf("差分 VHDX 切换后分支复核失败（期望 %s，实际 %s %s）", want, finalActive.Branch, finalActive.Error)
		}
		if !noLaunch {
			pdb := CheckProductDB(activeDirFn(cfg))
			if !pdb.Registered {
				return fmt.Errorf("战网未注册到活动目录 %s，请先在战网 UI 中定位该目录", activeDirFn(cfg))
			}
		}

		if doAccount {
			if cfg.EnableAuthSnapshot && !sameAccountTarget {
				restored, err := battlenet.RestoreSnapshot(snapRoot, targetAccount, normRegion, false)
				if err != nil {
					logFn("警告：恢复本地快照失败（继续配置切换）：" + err.Error())
				} else if restored {
					logFn(fmt.Sprintf("已合并恢复目标账号快照：%s [%s]", targetAccount, normRegion))
				} else {
					logFn(fmt.Sprintf("未找到 %s [%s] 的本地快照，将走常规配置切换。", targetAccount, normRegion))
				}
			}
			alreadyFirst, _, err := battlenet.SetConfigTarget(bnetCfgPath, targetAccount, normRegion)
			if err != nil {
				return err
			}
			if alreadyFirst {
				logFn(fmt.Sprintf("战网目标账号已在首位：%s [%s]", targetAccount, normRegion))
			} else {
				logFn(fmt.Sprintf("已置顶战网账号并设置区服：%s [%s]（原配置已备份 .backup）", targetAccount, normRegion))
			}
		}

		if !noLaunch {
			busy, _ := listMatchingProcessesFn([]string{"Battle.net.exe", "Battle.net Launcher.exe", "Agent.exe", "Overwatch.exe"})
			if len(busy) > 0 {
				return fmt.Errorf("切换期间检测到战网被意外启动，请核对区服后再操作")
			}
			launchArgs := []string{"--setregion=" + normRegion}
			if targetLang != "" {
				launchArgs = append(launchArgs, "--setlanguage="+targetLang)
			}
			if err := winapi.LaunchDetached(cfg.Launcher, launchArgs...); err != nil {
				return fmt.Errorf("启动战网失败: %w", err)
			}
			logFn(fmt.Sprintf("已启动战网：%s %s", filepath.Base(cfg.Launcher), strings.Join(launchArgs, " ")))
		}
		return nil
	}

	// ReFS VHDX mode:
	// 1. Ensure ReFS volume is mounted to the NTFS mount folder
	vol := getVolumeInfoFn(cfg.MountRoot())
	if !vol.Ready {
		if noLaunch {
			return fmt.Errorf("ReFS 挂载文件夹 %s 未挂载（不启动模式不自动提权挂载）", cfg.EffectiveMountDir())
		}
		logFn(fmt.Sprintf("检测到 %s 未挂载，正在请求 UAC 挂载 VHDX 到文件夹…", cfg.EffectiveMountDir()))
		if err := MountVHDX(cfg, logFn); err != nil {
			return err
		}
	}
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	if _, err := os.Stat(cfg.Launcher); err != nil {
		return fmt.Errorf("未找到战网启动器：%s", cfg.Launcher)
	}
	if !noLaunch {
		pdb := CheckProductDB(cfg.ActiveDir())
		if !pdb.Registered {
			return fmt.Errorf("战网未注册到活动目录 %s，请先在战网 UI 中定位该目录", cfg.ActiveDir())
		}
	}

	// 2. Gracefully close Battle.net & wait for Agent.exe (never kills Overwatch.exe)
	if err := waitUntilIdleFn(cfg.AutoCloseBattleNet, 45*time.Second, logFn); err != nil {
		return err
	}

	// 3. Auto-save outgoing (currentAccount, currentRegion) snapshot while Battle.net & Agent are closed

	if doAccount && cfg.EnableAuthSnapshot {
		curState := battlenet.ReadConfigState(bnetCfgPath)
		if curState.Exists && curState.CurrentAccount != "" {
			sameAccountTarget = strings.EqualFold(curState.CurrentAccount, targetAccount) &&
				strings.EqualFold(curState.SelectedRegion, normRegion)
			if !sameAccountTarget {
				saved, err := battlenet.SaveSnapshot(snapRoot, bnetCfgPath, curState.CurrentAccount, curState.SelectedRegion)
				if err != nil {
					logFn("警告：自动保存切出账号快照失败（继续切换）：" + err.Error())
				} else {
					logFn(fmt.Sprintf("已自动刷新切出账号快照：%s [%s]（%d 个 UnifiedAuth 凭证）",
						saved.Account, saved.Region, saved.UnifiedAuthValueCount))
				}
			}
		}
	}

	// 4. Atomic folder rename on ReFS volume
	activeDir := cfg.ActiveDir()
	branchAllowed := func(actual, expected string, pending bool) bool {
		if actual == expected {
			return true
		}
		return pending && actual == seedBranch
	}
	cur := ReadBuildInfo(activeDir)
	switch {
	case cur.Exists && cur.Error == "" && cur.Branch == want && !otherPending:
		if _, err := os.Stat(targetFolder); err == nil {
			return fmt.Errorf("目录布局异常：目标备份目录 %s 不应同时存在", targetFolder)
		}
		otherSt := ReadBuildInfo(otherFolder)
		if !otherSt.Exists || !branchAllowed(otherSt.Branch, oldWant, otherPending) {
			return fmt.Errorf("目录布局异常：另一版本目录 %s 缺失或分支不符", otherFolder)
		}
		if targetPending {
			_ = clearVersionPending(cfg, gameVersion)
			targetPending = false
			logFn(fmt.Sprintf("检测到 %s 目录已完成首次更新（分支 %s），已自动转正。", gameVersion, want))
		}
		logFn(fmt.Sprintf("ReFS 活动目录已是 %s（分支 %s），无需重命名。", gameVersion, want))
	case cur.Exists && cur.Error == "" && cur.Branch == want && otherPending:
		// One folder is currently active with the seed branch; if the target folder is not present,
		// the active folder already belongs to the seed version.
		if _, err := os.Stat(targetFolder); os.IsNotExist(err) {
			otherSt := ReadBuildInfo(otherFolder)
			if !otherSt.Exists || !branchAllowed(otherSt.Branch, oldWant, otherPending) {
				return fmt.Errorf("目录布局异常：另一版本目录 %s 缺失或分支不符", otherFolder)
			}
			logFn(fmt.Sprintf("ReFS 活动目录已是 %s（分支 %s），无需重命名。", gameVersion, want))
		} else {
			// Active directory is actually the pending sibling (still on seed branch), while targetFolder is the real target.
			tSt := ReadBuildInfo(targetFolder)
			if !tSt.Exists || !branchAllowed(tSt.Branch, want, targetPending) {
				return fmt.Errorf("目标非活动目录 %s 分支不符（期望 %s，实际 %s）", targetFolder, want, tSt.Branch)
			}
			if _, err := os.Stat(otherFolder); err == nil {
				return fmt.Errorf("非活动暂存目录 %s 已存在，拒绝覆盖", otherFolder)
			}
			if err := renameVerified(cfg, activeDir, otherFolder, cur.Branch); err != nil {
				return err
			}
			if err := renameVerified(cfg, targetFolder, activeDir, tSt.Branch); err != nil {
				if _, statErr := os.Stat(activeDir); os.IsNotExist(statErr) {
					_ = renameVerified(cfg, otherFolder, activeDir, cur.Branch)
				}
				return err
			}
			logFn(fmt.Sprintf("已完成 ReFS 目录原子切换：%s（活动分支 %s）", gameVersion, tSt.Branch))
		}
	case !cur.Exists:
		tSt := ReadBuildInfo(targetFolder)
		oSt := ReadBuildInfo(otherFolder)
		if !tSt.Exists || !branchAllowed(tSt.Branch, want, targetPending) || !oSt.Exists || !branchAllowed(oSt.Branch, oldWant, otherPending) {
			return fmt.Errorf("活动目录缺失且两个非活动目录校验未通过，拒绝恢复")
		}
		if err := renameVerified(cfg, targetFolder, activeDir, tSt.Branch); err != nil {
			return err
		}
		logFn(fmt.Sprintf("已激活目录：%s -> %s（分支 %s）", filepath.Base(targetFolder), filepath.Base(activeDir), tSt.Branch))
	case cur.Exists && cur.Error == "" && branchAllowed(cur.Branch, oldWant, otherPending):
		tSt := ReadBuildInfo(targetFolder)
		if !tSt.Exists || !branchAllowed(tSt.Branch, want, targetPending) {
			return fmt.Errorf("目标非活动目录 %s 分支不符（期望 %s，实际 %s）", targetFolder, want, tSt.Branch)
		}
		if _, err := os.Stat(otherFolder); err == nil {
			return fmt.Errorf("非活动暂存目录 %s 已存在，拒绝覆盖", otherFolder)
		}
		if err := renameVerified(cfg, activeDir, otherFolder, cur.Branch); err != nil {
			return err
		}
		if err := renameVerified(cfg, targetFolder, activeDir, tSt.Branch); err != nil {
			if _, statErr := os.Stat(activeDir); os.IsNotExist(statErr) {
				_ = renameVerified(cfg, otherFolder, activeDir, cur.Branch)
			}
			return err
		}
		logFn(fmt.Sprintf("已完成 ReFS 目录原子切换：%s（活动分支 %s）", gameVersion, tSt.Branch))
	default:
		return fmt.Errorf("活动目录 %s 分支状态未知：%s %s", activeDir, cur.Branch, cur.Error)
	}

	// Final branch verification
	finalActive := ReadBuildInfo(activeDir)
	finalOther := ReadBuildInfo(otherFolder)
	if !finalActive.Exists || !finalOther.Exists || !branchAllowed(finalOther.Branch, oldWant, otherPending) {
		return fmt.Errorf("最终目录分支复核失败")
	}
	if finalActive.Branch == want {
		if targetPending {
			_ = clearVersionPending(cfg, gameVersion)
			logFn(fmt.Sprintf("检测到 %s 目录已完成首次更新（分支 %s），已自动转正。", gameVersion, want))
		}
	} else if targetPending && finalActive.Branch == seedBranch {
		logFn(fmt.Sprintf("已切换到共享克隆目录用于 %s 首次初始化（当前分支 %s），请在战网启动后等待差异文件增量更新完成。", gameVersion, seedBranch))
	} else {
		return fmt.Errorf("最终目录分支复核失败")
	}

	// 5. Merge-restore target snapshot + update Battle.net.config
	if doAccount {
		if cfg.EnableAuthSnapshot && !sameAccountTarget {
			restored, err := battlenet.RestoreSnapshot(snapRoot, targetAccount, normRegion, false)
			if err != nil {
				logFn("警告：恢复本地快照失败（继续配置切换）：" + err.Error())
			} else if restored {
				logFn(fmt.Sprintf("已合并恢复目标账号快照：%s [%s]", targetAccount, normRegion))
			} else {
				logFn(fmt.Sprintf("未找到 %s [%s] 的本地快照，将走常规配置切换。", targetAccount, normRegion))
			}
		}
		alreadyFirst, _, err := battlenet.SetConfigTarget(bnetCfgPath, targetAccount, normRegion)
		if err != nil {
			return err
		}
		if alreadyFirst {
			logFn(fmt.Sprintf("战网目标账号已在首位：%s [%s]", targetAccount, normRegion))
		} else {
			logFn(fmt.Sprintf("已置顶战网账号并设置区服：%s [%s]（原配置已备份 .backup）", targetAccount, normRegion))
		}
	}

	// 6. Launch Battle.net
	if !noLaunch {
		busy, _ := winapi.ListMatchingProcesses([]string{"Battle.net.exe", "Battle.net Launcher.exe", "Agent.exe", "Overwatch.exe"})
		if len(busy) > 0 {
			return fmt.Errorf("切换期间检测到战网被意外启动，请核对区服后再操作")
		}
		launchArgs := []string{"--setregion=" + normRegion}
		if targetLang != "" {
			launchArgs = append(launchArgs, "--setlanguage="+targetLang)
		}
		if err := winapi.LaunchDetached(cfg.Launcher, launchArgs...); err != nil {
			return fmt.Errorf("启动战网失败: %w", err)
		}
		logFn(fmt.Sprintf("已启动战网：%s %s", filepath.Base(cfg.Launcher), strings.Join(launchArgs, " ")))
	}
	return nil
}

// LaunchForNewLogin switches ReFS directory to match regionCode and launches Battle.net without overriding SavedAccountNames,
// so the user can log in to a brand-new account (with "Remember me") and auto-add it.
func LaunchForNewLogin(cfg config.Config, regionCode string, logFn func(string)) error {
	return SwitchAccount(cfg, "", regionCode, false, logFn)
}
