package refs

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"overwatch-dual-gui/internal/battlenet"
	"overwatch-dual-gui/internal/config"

	"golang.org/x/sys/windows"
)

func uint64Diff(before, after uint64) int64 {
	if before >= after {
		return int64(before - after)
	}
	return -int64(after - before)
}

// PreflightReport summarizes environment readiness for deploying or running Dual Overwatch via VHDX folder mount.
type PreflightReport struct {
	WindowsVersion       string       `json:"windowsVersion"`
	DevDriveSupported    bool         `json:"devDriveSupported"`
	DiffVHDXSupported    bool         `json:"diffVHDXSupported"`
	StorageModePref      string       `json:"storageModePref"`
	DetectedStorageMode  string       `json:"detectedStorageMode"`
	EffectiveStorageMode string       `json:"effectiveStorageMode"`
	VHDXExists           bool         `json:"vhdxExists"`
	VHDXSizeBytes        int64        `json:"vhdxSizeBytes"`
	DiffVHDX             DiffVHDXInfo `json:"diffVHDX"`
	MountDir             string       `json:"mountDir"`
	MountHostFS          string       `json:"mountHostFS"`
	MountHostIsNTFS      bool         `json:"mountHostIsNTFS"`
	MountReady           bool         `json:"mountReady"`
	MountFileSystem      string       `json:"mountFileSystem"`
	MountLabel           string       `json:"mountLabel"`
	MountFreeBytes       uint64       `json:"mountFreeBytes"`
	HostFreeBytes        uint64       `json:"hostFreeBytes"`
	LauncherExists       bool         `json:"launcherExists"`
	ProductDBExists      bool         `json:"productDBExists"`
	ProductDBOk          bool         `json:"productDBOk"`
	CNSourceStatus       FolderStatus `json:"cnSourceStatus"`
	GlobalSourceStatus   FolderStatus `json:"globalSourceStatus"`
}

// RunPreflight inspects Windows Dev Drive support, Differencing VHDX readiness, NTFS folder mount host, sources, launcher, and disk space.
func RunPreflight(cfg config.Config) PreflightReport {
	mountDir := cfg.EffectiveMountDir()
	winVer, devDriveSupported := CheckWindowsDevDrive()
	diffInfo := GetDiffVHDXInfo(cfg)
	detectedMode := DetectedStorageMode(cfg)
	effectiveMode := ResolveStorageMode(cfg, devDriveSupported)

	rep := PreflightReport{
		WindowsVersion:       winVer,
		DevDriveSupported:    devDriveSupported,
		DiffVHDXSupported:    true,
		StorageModePref:      cfg.EffectiveStorageModePref(),
		DetectedStorageMode:  detectedMode,
		EffectiveStorageMode: effectiveMode,
		DiffVHDX:             diffInfo,
		MountDir:             mountDir,
	}

	if detectedMode == config.StorageModeDiff {
		rep.VHDXExists = diffInfo.BaseExists || diffInfo.CNExists || diffInfo.GlobalExists
		rep.VHDXSizeBytes = diffInfo.TotalSizeBytes
	} else if fi, err := os.Stat(cfg.VHDXPath()); err == nil && !fi.IsDir() {
		rep.VHDXExists = true
		rep.VHDXSizeBytes = fi.Size()
	}

	vol := getVolumeInfoFn(cfg.MountRoot())
	rep.MountReady = vol.Ready
	rep.MountFileSystem = vol.FileSystem
	rep.MountLabel = vol.VolumeLabel
	rep.MountFreeBytes = vol.FreeBytes

	if mountDir != "" {
		mountHostVol := getHostVolumeInfoFn(filepath.Dir(mountDir))
		rep.MountHostFS = mountHostVol.FileSystem
		rep.MountHostIsNTFS = mountHostVol.Ready && strings.EqualFold(mountHostVol.FileSystem, "NTFS")
	}

	if strings.TrimSpace(cfg.RuntimeDir) != "" {
		hostVol := getHostVolumeInfoFn(cfg.RuntimeDir)
		rep.HostFreeBytes = hostVol.FreeBytes
	}

	if fi, err := os.Stat(cfg.Launcher); err == nil && !fi.IsDir() {
		rep.LauncherExists = true
	}
	pdb := CheckProductDB(activeDirFn(cfg))
	rep.ProductDBExists = pdb.Exists
	rep.ProductDBOk = pdb.Registered
	rep.CNSourceStatus = ReadBuildInfo(cfg.CNSource)
	rep.GlobalSourceStatus = ReadBuildInfo(cfg.GlobalSource)
	return rep
}

// MountVHDX mounts an existing ReFS or Differencing VHDX into the configured NTFS folder mount point (no drive letter) via UAC RunAs.
func MountVHDX(cfg config.Config, logFn func(string)) error {
	unlock, err := lockDeployment(cfg)
	if err != nil {
		return err
	}
	defer unlock()
	return mountVHDXLocked(cfg, logFn)
}

func mountVHDXLocked(cfg config.Config, logFn func(string)) error {
	if DetectedStorageMode(cfg) == config.StorageModeDiff {
		return mountDiffVHDXLocked(cfg, "", logFn)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	vhdx := cfg.VHDXPath()
	if _, err := os.Stat(vhdx); err != nil {
		return fmt.Errorf("未找到虚拟磁盘文件：%s", vhdx)
	}
	if vol := getVolumeInfoFn(cfg.MountRoot()); vol.Ready {
		if _, err := AssertReFSVolume(cfg); err != nil {
			return err
		}
		logFn("目标 ReFS 镜像已挂载，无需重新操作磁盘。")
		return nil
	}
	if err := waitUntilIdleFn(false, 2*time.Second, logFn); err != nil {
		return err
	}
	mountDir := cfg.EffectiveMountDir()
	hostVol := getHostVolumeInfoFn(filepath.Dir(mountDir))
	if !hostVol.Ready || !strings.EqualFold(hostVol.FileSystem, "NTFS") {
		return fmt.Errorf("挂载文件夹 %s 所在的宿主机分区必须为 NTFS（当前：%s）", mountDir, hostVol.FileSystem)
	}

	dpFile := filepath.Join(os.TempDir(), fmt.Sprintf("ow-mount-dp-%d.txt", time.Now().UnixNano()))
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
%s
$vhd='%s'
$mountDir='%s'
$label='%s'
$dpFile='%s'
$capacity=[long]%d * 1GB
$normMount=$mountDir.TrimEnd('\')
if(!(Test-Path -LiteralPath $vhd -PathType Leaf)){throw 'Existing VHDX not found'}
$d=Attach-OverwatchVHDX -VhdPath $vhd -ExpectedFS 'ReFS' -ExpectedLabel $label -ExpectedCapacity $capacity -DiskPartScript $dpFile
$parts=@(Get-Partition -DiskNumber $d.Number|Where-Object{$vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol.FileSystem -eq 'ReFS' -and $vol.FileSystemLabel -eq $label})
if($parts.Count -ne 1){throw 'Expected ReFS partition not found'}
$part=$parts[0]
if($part.DriveLetter){
  Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
  $part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
}
$hasMount=$false
foreach($ap in @($part.AccessPaths)){
  if($ap -and $ap.TrimEnd('\').Equals($normMount,[StringComparison]::OrdinalIgnoreCase)){
    $hasMount=$true
    break
  }
}
if(!$hasMount){
  Clear-DanglingMountPoint -MountDir $normMount
  Add-PartitionAccessPath -InputObject $part -AccessPath $normMount
}
exit 0
`, psMountHelpers, escapePS(vhdx), escapePS(mountDir), escapePS(cfg.VolumeLabel), escapePS(dpFile), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-mount-%d.ps1", time.Now().UnixNano()))
	if err := writePSScript(tmpScript, script); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认挂载 ReFS VHDX 文件夹…")
	code, err := runElevatedPowerShellFn(tmpScript, nil, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("挂载 ReFS VHDX 文件夹失败（退出码 %d）", code)
	}
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	logFn(fmt.Sprintf("已成功挂载 ReFS VHDX 文件夹：%s（%s）", mountDir, cfg.VolumeLabel))
	return nil
}

// CreateVHDX creates a brand-new VHDX and mounts it to an empty NTFS folder (no drive letter).
// In "auto" mode, it uses ReFS Dev Drive VHDX when supported, and automatically falls back to
// Differencing VHDX (NTFS) if the OS lacks Dev Drive support or if ReFS creation fails.
func CreateVHDX(cfg config.Config, logFn func(string)) error {
	unlock, err := lockDeployment(cfg)
	if err != nil {
		return err
	}
	defer unlock()
	if err := validateNewVHDXPrechecks(cfg); err != nil {
		return err
	}

	pref := cfg.EffectiveStorageModePref()
	if pref == config.StorageModeDiff {
		return createDiffBaseVHDX(cfg, logFn)
	}
	if pref == config.StorageModeAuto {
		_, devDriveSupported := CheckWindowsDevDrive()
		if !devDriveSupported {
			logFn("当前 Windows 不支持 ReFS Dev Drive，自动切换为差分 VHDX（NTFS）模式（兼容 Win10/11）…")
			return createDiffBaseVHDX(cfg, logFn)
		}
		if err := createReFSWithAutoFallback(cfg, logFn); err != nil {
			return err
		}
		if DetectedStorageMode(cfg) == config.StorageModeReFS {
			// Only this uninterrupted create-and-probe operation owns the fresh disk.
			_, err := testBlockCloneLocked(cfg, true, logFn)
			return err
		}
		return nil
	}

	// Explicit StorageModeReFS: strictly create ReFS Dev Drive VHDX without silent fallback
	vhdx := cfg.VHDXPath()
	mountDir := cfg.EffectiveMountDir()
	dpFile := filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt")

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$vhd='%s'
$dp='%s'
$mountDir='%s'
$label='%s'
$capacity=[long]%d * 1GB
$normMount=$mountDir.TrimEnd('\')
if(Test-Path -LiteralPath $vhd){throw 'VHD already exists'}
if(!(Get-Command Format-Volume).Parameters.ContainsKey('DevDrive')){throw 'Windows lacks DevDrive support'}
if(!(Test-Path -LiteralPath $normMount -PathType Container)){New-Item -ItemType Directory -Path $normMount -Force | Out-Null}
$mItem=Get-Item -LiteralPath $normMount -Force
if($mItem.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Mount folder is already a reparse point'}
if(@(Get-ChildItem -LiteralPath $normMount -Force).Count -gt 0){throw 'Mount folder must be empty'}
@(("create vdisk file=" + '"' + $vhd + '"' + " maximum=$($capacity/1MB) type=expandable"),'exit') | Set-Content -LiteralPath $dp -Encoding ASCII
try {
  & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
  if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $vhd)){throw 'VHD creation failed'}
} finally {
  if(Test-Path -LiteralPath $dp){Remove-Item -LiteralPath $dp -Force -ErrorAction SilentlyContinue}
}
$img=Mount-DiskImage -ImagePath $vhd -StorageType VHDX -NoDriveLetter -PassThru
$disks=@($img|Get-Disk)
if($disks.Count -ne 1){throw 'Virtual disk association not unique'}
$d=$disks[0]
if($d.IsBoot -or $d.IsSystem -or $d.PartitionStyle -ne 'RAW' -or $d.Size -ne $capacity -or $d.BusType -notin @('File Backed Virtual','Virtual')){throw 'Not expected RAW VHDX'}
Initialize-Disk -InputObject $d -PartitionStyle GPT -Confirm:$false
$d=Get-DiskImage -ImagePath $vhd | Get-Disk
if($d.IsBoot -or $d.IsSystem -or $d.PartitionStyle -ne 'GPT' -or $d.Size -ne $capacity){throw 'Disk mismatch after init'}
$part=New-Partition -DiskNumber $d.Number -UseMaximumSize
Format-Volume -Partition $part -FileSystem ReFS -NewFileSystemLabel $label -AllocationUnitSize 4096 -DevDrive -Confirm:$false | Out-Null
$part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
if($part.DriveLetter){
  Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
  $part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
}
Add-PartitionAccessPath -InputObject $part -AccessPath $normMount
exit 0
`, escapePS(vhdx), escapePS(dpFile), escapePS(mountDir), escapePS(cfg.VolumeLabel), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-create-%d.ps1", time.Now().UnixNano()))
	if err := writePSScript(tmpScript, script); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认新建 ReFS Dev Drive VHDX 并挂载到文件夹…")
	code, err := runElevatedPowerShellFn(tmpScript, nil, false)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("创建 ReFS VHDX 文件夹失败（退出码 %d）", code)
	}
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	logFn(fmt.Sprintf("已新建并挂载 ReFS VHDX 文件夹：%s（%d GiB 动态 VHDX，无盘符）", mountDir, cfg.CapacityGiB))
	return nil
}

// TestBlockClone runs the 64 MiB random-file ReFS CoW block-cloning + write-isolation self-test.
// In Differencing VHDX mode, it verifies NTFS mount writability and diskpart availability instead.
// A stand-alone self-test must never replace or detach an existing volume.
func TestBlockClone(cfg config.Config, logFn func(string)) (string, error) {
	unlock, err := lockDeployment(cfg)
	if err != nil {
		return "", err
	}
	defer unlock()
	return testBlockCloneLocked(cfg, false, logFn)
}

func testBlockCloneLocked(cfg config.Config, fresh bool, logFn func(string)) (string, error) {
	if DetectedStorageMode(cfg) == config.StorageModeDiff {
		if _, err := AssertDiffVolume(cfg); err != nil {
			return "", err
		}
		if err := waitUntilIdleFn(false, 2*time.Second, logFn); err != nil {
			return "", err
		}
		probe := filepath.Join(cfg.EffectiveMountDir(), fmt.Sprintf("diff-probe-%d.tmp", time.Now().UnixNano()))
		if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
			return "", fmt.Errorf("差分 VHDX 挂载目录不可写：%w", err)
		}
		_ = os.Remove(probe)
		summary := "当前为差分 VHDX 模式（NTFS），通过父子虚拟磁盘块共享节省空间（无需 ReFS 块克隆自检）；挂载目录读写正常，可直接执行双服迁移"
		logFn(summary)
		return summary, nil
	}

	if _, err := AssertReFSVolume(cfg); err != nil {
		return "", err
	}
	if err := waitUntilIdleFn(false, 2*time.Second, logFn); err != nil {
		return "", err
	}
	testDir, err := os.MkdirTemp(cfg.EffectiveMountDir(), "block-clone-test-")
	if err != nil {
		return "", err
	}
	defer func() {
		if testDir != "" {
			_ = os.RemoveAll(testDir)
		}
	}()
	dirA := filepath.Join(testDir, "a")
	dirB := filepath.Join(testDir, "b")
	if err := os.Mkdir(dirA, 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(dirB, 0o755); err != nil {
		return "", err
	}

	srcFile := filepath.Join(dirA, "test.bin")
	dstFile := filepath.Join(dirB, "test.bin")

	logFn("正在 ReFS 挂载文件夹内生成 64 MiB 随机测试文件…")
	f, err := os.Create(srcFile)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 1024*1024)
	for i := 0; i < 64; i++ {
		if _, err := rand.Read(buf); err != nil {
			f.Close()
			return "", err
		}
		if _, err := f.Write(buf); err != nil {
			f.Close()
			return "", err
		}
	}
	f.Close()

	oldHash, err := sha256File(srcFile)
	if err != nil {
		return "", err
	}
	beforeFree := getVolumeInfoFn(cfg.MountRoot()).FreeBytes

	logFn("正在执行同卷 robocopy 块克隆复制…")
	_, exitCode, err := runHiddenCommandFn("robocopy.exe", dirA, dirB, "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:0", "/W:0", "/XJ", "/NP")
	if err != nil || exitCode >= 8 {
		return "", fmt.Errorf("robocopy 复制失败（exit=%d err=%v）", exitCode, err)
	}
	afterFree := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	if beforeFree == 0 || afterFree == 0 {
		return "", fmt.Errorf("无法确认卷可用空间，停止自检")
	}
	var delta int64
	if beforeFree >= afterFree {
		delta = int64(beforeFree - afterFree)
	} else {
		delta = -int64(afterFree - beforeFree)
	}

	dstHash, err := sha256File(dstFile)
	if err != nil || dstHash != oldHash {
		return "", fmt.Errorf("克隆副本内容哈希不一致")
	}

	// Flip 1 byte in copy to verify Copy-on-Write isolation
	df, err := os.OpenFile(dstFile, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	b1 := make([]byte, 1)
	if _, err = df.ReadAt(b1, 0); err != nil {
		df.Close()
		return "", err
	}
	b1[0] ^= 1
	if _, err = df.WriteAt(b1, 0); err != nil {
		df.Close()
		return "", err
	}
	if err = df.Close(); err != nil {
		return "", err
	}
	srcHashAfter, err := sha256File(srcFile)
	if err != nil {
		return "", err
	}
	dstHashAfter, err := sha256File(dstFile)
	if err != nil {
		return "", err
	}
	if srcHashAfter != oldHash || dstHashAfter == oldHash {
		return "", fmt.Errorf("写时复制隔离验证失败！修改副本影响了源文件")
	}

	summary := fmt.Sprintf("64 MiB 随机文件同卷克隆物理增量 = %d 字节（%.2f MiB），写时复制隔离通过", delta, float64(delta)/(1024*1024))
	logFn(summary)
	if delta > 4*1024*1024 {
		if fresh && cfg.EffectiveStorageModePref() == config.StorageModeAuto {
			if err := os.RemoveAll(testDir); err != nil {
				return summary, err
			}
			testDir = ""
			if err := fallbackReFSToDiffVHDX(cfg, logFn); err != nil {
				return summary, fmt.Errorf("块克隆未节省空间，已停止自动切换：%w", err)
			}
			return "新建 ReFS 盘未节省空间，已保留原镜像并切换为差分 VHDX（NTFS）", nil
		}
		return summary, fmt.Errorf("未检测到可靠的块克隆空间节省（增量 %d 字节），停止迁移", delta)
	}
	return summary, nil
}

// MigrateDualVersions executes dual-version migration for either ReFS VHDX or Differencing VHDX.
func MigrateDualVersions(cfg config.Config, logFn func(string)) error {
	unlock, err := lockDeployment(cfg)
	if err != nil {
		return err
	}
	defer unlock()
	if DetectedStorageMode(cfg) == config.StorageModeDiff {
		return migrateDualVersionsDiffLocked(cfg, logFn)
	}
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	if err := waitUntilIdleFn(false, 2*time.Second, logFn); err != nil {
		return err
	}
	for _, p := range []string{cfg.ActiveDir(), cfg.CNDir(), cfg.GlobalDir()} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			return fmt.Errorf("检测到已有或未完成的迁移目录 %s，已保留原数据，请核对目录或选择新运行目录继续迁移", p)
		}
	}
	cnSt := ReadBuildInfo(cfg.CNSource)
	glSt := ReadBuildInfo(cfg.GlobalSource)
	cnOk := cnSt.Exists && cnSt.Error == "" && cnSt.Branch == cfg.CNBranch
	glOk := glSt.Exists && glSt.Error == "" && glSt.Branch == cfg.GlobalBranch
	if !cnOk && !glOk {
		return fmt.Errorf("未检测到有效的国服或国际服源目录（至少需提供一份）：国服=%s (%s %s)，国际服=%s (%s %s)",
			cfg.CNSource, cnSt.Branch, cnSt.Error, cfg.GlobalSource, glSt.Branch, glSt.Error)
	}

	if err := writeMigrationRecord(cfg, refsMigrationPath(cfg), false); err != nil {
		return fmt.Errorf("写入 ReFS 迁移进度失败：%w", err)
	}
	finish := func() error {
		if _, err := AssertReFSVolume(cfg); err != nil {
			return err
		}
		return writeMigrationRecord(cfg, refsMigrationPath(cfg), true)
	}
	beforeFree := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	if err := os.MkdirAll(cfg.CNDir(), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.GlobalDir(), 0o755); err != nil {
		return err
	}

	// Single-source seed mode: copy the available version, block-clone the sibling placeholder,
	// and mark the sibling as pending its first Battle.net incremental update.
	if cnOk && !glOk {
		logFn("未检测到国际服源目录，将以国服作为单源基线迁移，并为国际服预先块克隆共享占位…")
		logFn("步骤 1/3：复制国服源目录到 ReFS 文件夹 (Overwatch-CN)…")
		if _, code, err := runHiddenCommandFn("robocopy.exe", cfg.CNSource, cfg.CNDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
			return fmt.Errorf("复制国服失败 (exit=%d): %v", code, err)
		}
		afterCN := getVolumeInfoFn(cfg.MountRoot()).FreeBytes

		logFn("步骤 2/3：在 ReFS 挂载文件夹内块克隆 Overwatch-CN -> Overwatch-Global（共享占位，几乎零额外空间）…")
		if _, code, err := runHiddenCommandFn("robocopy.exe", cfg.CNDir(), cfg.GlobalDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
			return fmt.Errorf("ReFS 块克隆失败 (exit=%d): %v", code, err)
		}
		afterClone := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
		cloneDelta := uint64Diff(afterCN, afterClone)
		logFn(fmt.Sprintf("初始块克隆物理增量：%.3f GiB（%d 字节）", float64(cloneDelta)/(1024*1024*1024), cloneDelta))

		logFn("步骤 3/3：执行国服全文件 SHA256 校验与定点修复…")
		if err := verifyAndRepairTree(cfg.CNSource, cfg.CNDir(), logFn); err != nil {
			return err
		}
		if err := verifyAndRepairTree(cfg.CNDir(), cfg.GlobalDir(), logFn); err != nil {
			return err
		}
		if err := writePendingInitState(cfg, PendingInitState{
			PendingGlobal: true,
			SeedVersion:   "CN",
		}); err != nil {
			return fmt.Errorf("写入待初始化状态失败: %w", err)
		}
		if err := os.Rename(cfg.CNDir(), cfg.ActiveDir()); err != nil {
			return fmt.Errorf("激活国服活动目录失败: %w", err)
		}
		if err := finish(); err != nil {
			return err
		}
		afterAll := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
		totalGiB := float64(uint64Diff(beforeFree, afterAll)) / (1024 * 1024 * 1024)
		logFn(fmt.Sprintf("单源 ReFS 迁移完成！ReFS 总物理占用增量：%.3f GiB（后续首次登录国际服账号时将自动切到共享克隆目录并由战网增量更新）", totalGiB))
		return nil
	}

	if !cnOk && glOk {
		logFn("未检测到国服源目录，将以国际服作为单源基线迁移，并为国服预先块克隆共享占位…")
		logFn("步骤 1/3：复制国际服源目录到 ReFS 文件夹 (Overwatch-Global)…")
		if _, code, err := runHiddenCommandFn("robocopy.exe", cfg.GlobalSource, cfg.GlobalDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
			return fmt.Errorf("复制国际服失败 (exit=%d): %v", code, err)
		}
		afterGL := getVolumeInfoFn(cfg.MountRoot()).FreeBytes

		logFn("步骤 2/3：在 ReFS 挂载文件夹内块克隆 Overwatch-Global -> Overwatch-CN（共享占位，几乎零额外空间）…")
		if _, code, err := runHiddenCommandFn("robocopy.exe", cfg.GlobalDir(), cfg.CNDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
			return fmt.Errorf("ReFS 块克隆失败 (exit=%d): %v", code, err)
		}
		afterClone := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
		cloneDelta := uint64Diff(afterGL, afterClone)
		logFn(fmt.Sprintf("初始块克隆物理增量：%.3f GiB（%d 字节）", float64(cloneDelta)/(1024*1024*1024), cloneDelta))

		logFn("步骤 3/3：执行国际服全文件 SHA256 校验与定点修复…")
		if err := verifyAndRepairTree(cfg.GlobalSource, cfg.GlobalDir(), logFn); err != nil {
			return err
		}
		if err := verifyAndRepairTree(cfg.GlobalDir(), cfg.CNDir(), logFn); err != nil {
			return err
		}
		if err := writePendingInitState(cfg, PendingInitState{
			PendingCN:   true,
			SeedVersion: "Global",
		}); err != nil {
			return fmt.Errorf("写入待初始化状态失败: %w", err)
		}
		if err := os.Rename(cfg.GlobalDir(), cfg.ActiveDir()); err != nil {
			return fmt.Errorf("激活国际服活动目录失败: %w", err)
		}
		if err := finish(); err != nil {
			return err
		}
		afterAll := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
		totalGiB := float64(uint64Diff(beforeFree, afterAll)) / (1024 * 1024 * 1024)
		logFn(fmt.Sprintf("单源 ReFS 迁移完成！ReFS 总物理占用增量：%.3f GiB（后续首次登录国服账号时将自动切到共享克隆目录并由战网增量更新）", totalGiB))
		return nil
	}

	logFn("步骤 1/4：复制国服源目录到 ReFS 文件夹 (Overwatch-CN)…")
	if _, code, err := runHiddenCommandFn("robocopy.exe", cfg.CNSource, cfg.CNDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
		return fmt.Errorf("复制国服失败 (exit=%d): %v", code, err)
	}
	afterCN := getVolumeInfoFn(cfg.MountRoot()).FreeBytes

	logFn("步骤 2/4：在 ReFS 挂载文件夹内块克隆 Overwatch-CN -> Overwatch-Global…")
	if _, code, err := runHiddenCommandFn("robocopy.exe", cfg.CNDir(), cfg.GlobalDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
		return fmt.Errorf("ReFS 块克隆失败 (exit=%d): %v", code, err)
	}
	afterClone := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	cloneDelta := uint64Diff(afterCN, afterClone)
	logFn(fmt.Sprintf("初始块克隆物理增量：%.3f GiB（%d 字节）", float64(cloneDelta)/(1024*1024*1024), cloneDelta))

	logFn("步骤 3/4：仅向新克隆的 Overwatch-Global 覆盖国际服差异文件…")
	if _, code, err := runHiddenCommandFn("robocopy.exe", cfg.GlobalSource, cfg.GlobalDir(), "/MIR", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
		return fmt.Errorf("覆盖国际服差异失败 (exit=%d): %v", code, err)
	}

	logFn("步骤 4/4：执行双边全文件 SHA256 校验与定点修复…")
	if err := verifyAndRepairTree(cfg.CNSource, cfg.CNDir(), logFn); err != nil {
		return err
	}
	if err := verifyAndRepairTree(cfg.GlobalSource, cfg.GlobalDir(), logFn); err != nil {
		return err
	}
	if err := os.Rename(cfg.CNDir(), cfg.ActiveDir()); err != nil {
		return fmt.Errorf("激活国服活动目录失败: %w", err)
	}

	if err := writePendingInitState(cfg, PendingInitState{}); err != nil {
		return err
	}
	if err := finish(); err != nil {
		return err
	}
	afterAll := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	totalGiB := float64(uint64Diff(beforeFree, afterAll)) / (1024 * 1024 * 1024)
	logFn(fmt.Sprintf("双服迁移与 SHA256 全量校验完成！ReFS 总物理占用增量：%.3f GiB", totalGiB))
	_, _ = EnsureExeInRuntimeDir(cfg, logFn)
	return nil
}

// EnsureExeInRuntimeDir returns the persistent copy used by both shortcuts and the boot task.
// Never overwrite a different installed binary from a stale copy in Downloads.
func EnsureExeInRuntimeDir(cfg config.Config, logFn func(string)) (string, error) {
	exePath, err := currentExePathFn()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(cfg.RuntimeDir) || !filepath.IsAbs(exePath) {
		return "", fmt.Errorf("程序和运行目录必须使用绝对路径")
	}
	targetExe := filepath.Join(cfg.RuntimeDir, filepath.Base(exePath))
	if strings.EqualFold(filepath.Clean(exePath), targetExe) {
		return exePath, nil
	}
	if fi, err := os.Lstat(targetExe); err == nil {
		if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("安装目录中的程序不是普通文件：%s", targetExe)
		}
		srcHash, err := sha256File(exePath)
		if err != nil {
			return "", err
		}
		dstHash, err := sha256File(targetExe)
		if err != nil {
			return "", err
		}
		if srcHash != dstHash {
			return "", fmt.Errorf("安装目录已有不同版本的程序，已保留该文件。请从安装目录启动后重试：%s", targetExe)
		}
		return targetExe, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(cfg.RuntimeDir, 0o755); err != nil {
		return "", fmt.Errorf("无法创建运行目录：%w", err)
	}
	tmp, err := os.CreateTemp(cfg.RuntimeDir, ".manager-*.tmp")
	if err != nil {
		return "", err
	}
	tmpExe := tmp.Name()
	defer os.Remove(tmpExe)
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := copyFile(exePath, tmpExe); err != nil {
		return "", fmt.Errorf("未能复制程序到安装目录：%w", err)
	}
	// MoveFile, unlike os.Rename, fails if another instance has just installed a copy.
	src, err := windows.UTF16PtrFromString(tmpExe)
	if err != nil {
		return "", err
	}
	dst, err := windows.UTF16PtrFromString(targetExe)
	if err != nil {
		return "", err
	}
	if err := windows.MoveFile(src, dst); err != nil {
		return "", fmt.Errorf("未能保存安装目录中的程序副本：%w", err)
	}
	if logFn != nil {
		logFn("已将程序复制到安装目录：" + targetExe + "。请从安装目录启动以使用该副本。")
	}
	return targetExe, nil
}

// CreateDesktopShortcuts creates two desktop shortcuts pointing to the runtime-dir copy of this GUI EXE with --switch CN / Global.
func CreateDesktopShortcuts(cfg config.Config, logFn func(string)) error {
	exePath, err := EnsureExeInRuntimeDir(cfg, logFn)
	if err != nil {
		return err
	}
	desktop := filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
	iconLoc := cfg.Launcher + ",0"
	if _, err := os.Stat(cfg.Launcher); err != nil {
		iconLoc = exePath + ",0"
	}

	cnLnkName := "守望先锋-国服（ReFS）.lnk"
	glLnkName := "守望先锋-国际服（ReFS）.lnk"
	if DetectedStorageMode(cfg) == config.StorageModeDiff {
		cnLnkName = "守望先锋-国服（差分VHDX）.lnk"
		glLnkName = "守望先锋-国际服（差分VHDX）.lnk"
	}

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$sh = New-Object -ComObject WScript.Shell
$items = @(
  @{ Name='%s'; Args='--switch CN' },
  @{ Name='%s'; Args='--switch Global' }
)
foreach ($it in $items) {
  $lnk = $sh.CreateShortcut((Join-Path '%s' $it.Name))
  $lnk.TargetPath = '%s'
  $lnk.Arguments = $it.Args
  $lnk.WorkingDirectory = '%s'
  $lnk.IconLocation = '%s'
  $lnk.Save()
}
`, escapePS(cnLnkName), escapePS(glLnkName), escapePS(desktop), escapePS(exePath), escapePS(filepath.Dir(exePath)), escapePS(iconLoc))

	out, code, err := runHiddenCommandFn("powershell.exe", "-NoProfile", "-Command", script)
	if err != nil || code != 0 {
		return fmt.Errorf("创建桌面快捷方式失败: %s %v", strings.TrimSpace(out), err)
	}
	logFn(fmt.Sprintf("已更新桌面快捷方式：%s / %s（无黑框 GUI 模式）", cnLnkName, glLnkName))
	return nil
}

// CreateAccountDesktopShortcut creates a one-click desktop shortcut for a specific (account, regionCode) pair.
func CreateAccountDesktopShortcut(cfg config.Config, account, regionCode, note string, logFn func(string)) error {
	acc := strings.TrimSpace(account)
	if acc == "" || strings.ContainsAny(acc, "\r\n\",") || len(acc) > 128 {
		return fmt.Errorf("账号不能为空且不能包含非法字符")
	}
	normRegion, err := battlenet.NormalizeRegion(regionCode)
	if err != nil {
		return err
	}
	exePath, err := EnsureExeInRuntimeDir(cfg, logFn)
	if err != nil {
		return err
	}
	desktop := filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
	iconLoc := cfg.Launcher + ",0"
	if _, err := os.Stat(cfg.Launcher); err != nil {
		iconLoc = exePath + ",0"
	}
	label := strings.TrimSpace(note)
	if label == "" {
		label = acc
	}
	// Sanitize filename chars
	for _, bad := range []string{`\`, `/`, `:`, `*`, `?`, `"`, `<`, `>`, `|`} {
		label = strings.ReplaceAll(label, bad, "_")
	}
	lnkName := fmt.Sprintf("守望先锋-%s-%s.lnk", normRegion, label)
	args := fmt.Sprintf(`--switch-account "%s" --region %s`, acc, normRegion)

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$sh = New-Object -ComObject WScript.Shell
$lnk = $sh.CreateShortcut((Join-Path '%s' '%s'))
$lnk.TargetPath = '%s'
$lnk.Arguments = '%s'
$lnk.WorkingDirectory = '%s'
$lnk.IconLocation = '%s'
$lnk.Save()
`, escapePS(desktop), escapePS(lnkName), escapePS(exePath), escapePS(args), escapePS(filepath.Dir(exePath)), escapePS(iconLoc))

	out, code, err := runHiddenCommandFn("powershell.exe", "-NoProfile", "-Command", script)
	if err != nil || code != 0 {
		return fmt.Errorf("创建账号桌面快捷方式失败: %s %v", strings.TrimSpace(out), err)
	}
	logFn("已创建账号专属桌面快捷方式：" + lnkName)
	return nil
}

func verifyAndRepairTree(srcRoot, dstRoot string, logFn func(string)) error {
	var files []string
	err := filepath.WalkDir(srcRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	corrected := 0
	for i, src := range files {
		rel, err := filepath.Rel(srcRoot, src)
		if err != nil {
			return err
		}
		dst := filepath.Join(dstRoot, rel)
		hSrc, err := sha256File(src)
		if err != nil {
			return err
		}
		hDst, err := sha256File(dst)
		if err != nil || hDst != hSrc {
			if err := copyFile(src, dst); err != nil {
				return fmt.Errorf("修复文件 %s 失败: %w", rel, err)
			}
			hCheck, err := sha256File(dst)
			if err != nil || hCheck != hSrc {
				return fmt.Errorf("修复后哈希复核仍失败: %s", rel)
			}
			corrected++
			logFn("已按 SHA256 定点修复：" + rel)
		}
		if (i+1)%250 == 0 || i+1 == len(files) {
			logFn(fmt.Sprintf("SHA256 校验进度 (%s)：%d / %d（已修复 %d）", filepath.Base(dstRoot), i+1, len(files), corrected))
		}
	}
	return nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func escapePS(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}
