package refs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

// DiffVHDXInfo summarizes the on-disk state of the parent/child VHDX files used in Differencing VHDX mode.
type DiffVHDXInfo struct {
	BaseExists      bool  `json:"baseExists"`
	BaseSizeBytes   int64 `json:"baseSizeBytes"`
	CNExists        bool  `json:"cnExists"`
	CNSizeBytes     int64 `json:"cnSizeBytes"`
	GlobalExists    bool  `json:"globalExists"`
	GlobalSizeBytes int64 `json:"globalSizeBytes"`
	TotalSizeBytes  int64 `json:"totalSizeBytes"`
	StateExists     bool  `json:"stateExists"`
}

type diffMigrationState struct {
	CNBranch     string `json:"cnBranch"`
	GlobalBranch string `json:"globalBranch"`
	MigratedAt   string `json:"migratedAt"`
}

// GetDiffVHDXInfo inspects Base/CN/Global VHDX files and the migration marker in RuntimeDir.
func GetDiffVHDXInfo(cfg config.Config) DiffVHDXInfo {
	var info DiffVHDXInfo
	if fi, err := os.Stat(cfg.BaseVHDXPath()); err == nil && !fi.IsDir() {
		info.BaseExists = true
		info.BaseSizeBytes = fi.Size()
		info.TotalSizeBytes += fi.Size()
	}
	if fi, err := os.Stat(cfg.CNVHDXPath()); err == nil && !fi.IsDir() {
		info.CNExists = true
		info.CNSizeBytes = fi.Size()
		info.TotalSizeBytes += fi.Size()
	}
	if fi, err := os.Stat(cfg.GlobalVHDXPath()); err == nil && !fi.IsDir() {
		info.GlobalExists = true
		info.GlobalSizeBytes = fi.Size()
		info.TotalSizeBytes += fi.Size()
	}
	if fi, err := os.Stat(cfg.DiffStatePath()); err == nil && !fi.IsDir() {
		info.StateExists = true
	}
	return info
}

// DetectedStorageMode inspects RuntimeDir for existing VHDX files to determine an already-deployed mode.
// Returns "diff", "refs", or "" if no VHDX files exist yet.
func DetectedStorageMode(cfg config.Config) string {
	diffInfo := GetDiffVHDXInfo(cfg)
	if diffInfo.BaseExists || diffInfo.CNExists || diffInfo.GlobalExists {
		return config.StorageModeDiff
	}
	if fi, err := os.Stat(cfg.VHDXPath()); err == nil && !fi.IsDir() {
		return config.StorageModeReFS
	}
	return ""
}

// ResolveStorageMode determines the active storage mode ("refs" or "diff") based on:
// 1. Existing deployed VHDX files on disk (single source of truth once created)
// 2. Explicit user preference ("refs" / "diff")
// 3. Automatic selection ("auto"): "refs" if DevDrive is supported, else "diff".
func ResolveStorageMode(cfg config.Config, devDriveSupported bool) string {
	if detected := DetectedStorageMode(cfg); detected != "" {
		return detected
	}
	switch cfg.EffectiveStorageModePref() {
	case config.StorageModeReFS:
		return config.StorageModeReFS
	case config.StorageModeDiff:
		return config.StorageModeDiff
	default:
		if devDriveSupported {
			return config.StorageModeReFS
		}
		return config.StorageModeDiff
	}
}

// CheckWindowsDevDrive queries the Windows OS version and whether Format-Volume supports -DevDrive.
func CheckWindowsDevDrive() (winVersion string, devDriveSupported bool) {
	out, _, err := runHiddenCommandFn(
		"powershell.exe", "-NoProfile", "-Command",
		`$v=[System.Environment]::OSVersion.Version.ToString(); $dd=(Get-Command Format-Volume).Parameters.ContainsKey('DevDrive'); Write-Output "$v|$dd"`,
	)
	if err != nil {
		return "", false
	}
	parts := strings.Split(strings.TrimSpace(out), "|")
	if len(parts) >= 1 {
		winVersion = strings.TrimSpace(parts[0])
	}
	if len(parts) >= 2 {
		devDriveSupported = strings.EqualFold(strings.TrimSpace(parts[1]), "true")
	}
	return winVersion, devDriveSupported
}

// IsDiffMigrated returns true when Base, CN, and Global differencing VHDXs are all present and migration completed.
func IsDiffMigrated(cfg config.Config) bool {
	info := GetDiffVHDXInfo(cfg)
	if !info.BaseExists || !info.CNExists || !info.GlobalExists {
		return false
	}
	// Either the migration completion marker exists, or Global child already has real overlay data (>16 MiB).
	return info.StateExists || info.GlobalSizeBytes > 16*1024*1024
}

// AssertDiffVolume validates that the configured mount folder is an active NTFS volume with the expected label.
func AssertDiffVolume(cfg config.Config) (winapi.VolumeInfo, error) {
	vol := getVolumeInfoFn(cfg.MountRoot())
	if !vol.Ready {
		return vol, fmt.Errorf("差分 VHDX 挂载文件夹 %s 未挂载", cfg.EffectiveMountDir())
	}
	if !strings.EqualFold(vol.FileSystem, "NTFS") || vol.VolumeLabel != cfg.VolumeLabel {
		return vol, fmt.Errorf("挂载文件夹 %s 不是目标差分 VHDX（NTFS）卷（当前：%s / %q，期望：NTFS / %q）",
			cfg.EffectiveMountDir(), vol.FileSystem, vol.VolumeLabel, cfg.VolumeLabel)
	}
	return vol, nil
}

// AssertActiveVolume validates the mounted volume according to the active storage mode ("refs" or "diff").
func AssertActiveVolume(cfg config.Config, mode string) (winapi.VolumeInfo, error) {
	if mode == config.StorageModeDiff {
		return AssertDiffVolume(cfg)
	}
	return AssertReFSVolume(cfg)
}

func assertASCIIPath(p string) error {
	for _, r := range p {
		if r < 0x20 || r > 0x7E {
			return fmt.Errorf("DiskPart 要求 VHDX 路径必须为纯 ASCII 字符：%s", p)
		}
	}
	return nil
}

func validateNewVHDXPrechecks(cfg config.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	for _, p := range []string{cfg.VHDXPath(), cfg.BaseVHDXPath(), cfg.CNVHDXPath(), cfg.GlobalVHDXPath()} {
		if err := assertASCIIPath(p); err != nil {
			return err
		}
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("VHDX 已存在，拒绝覆盖：%s", p)
		}
	}

	mountDir := cfg.EffectiveMountDir()
	hostVol := getHostVolumeInfoFn(filepath.Dir(mountDir))
	if !hostVol.Ready || !strings.EqualFold(hostVol.FileSystem, "NTFS") {
		return fmt.Errorf("挂载文件夹 %s 所在的宿主机分区必须为 NTFS（当前：%s）", mountDir, hostVol.FileSystem)
	}
	if getVolumeInfoFn(cfg.MountRoot()).Ready {
		return fmt.Errorf("挂载文件夹 %s 已被占用，请更换空白 NTFS 文件夹", mountDir)
	}
	if fi, err := os.Stat(mountDir); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("挂载路径已存在但不是文件夹：%s", mountDir)
		}
		if rp, err := IsReparsePoint(mountDir); err == nil && rp {
			return fmt.Errorf("挂载文件夹 %s 已是重解析点或挂载点，拒绝覆盖", mountDir)
		}
		if entries, err := os.ReadDir(mountDir); err == nil && len(entries) > 0 {
			return fmt.Errorf("挂载文件夹 %s 必须为空文件夹（当前含 %d 项）", mountDir, len(entries))
		}
	}

	if err := os.MkdirAll(cfg.RuntimeDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		return err
	}
	dpFile := filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt")
	if _, err := os.Stat(dpFile); err == nil {
		return fmt.Errorf("检测到上次创建的临时文件 %s，请先核实再重试", dpFile)
	}
	return nil
}

// createDiffBaseVHDX creates a brand-new expandable NTFS Base VHDX and mounts it to an empty NTFS folder.
func createDiffBaseVHDX(cfg config.Config, logFn func(string)) error {
	baseVhd := cfg.BaseVHDXPath()
	mountDir := cfg.EffectiveMountDir()
	dpFile := filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt")

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$vhd='%s'
$dp='%s'
$mountDir='%s'
$label='%s'
$capacity=[long]%d * 1GB
$normMount=$mountDir.TrimEnd('\')
if(Test-Path -LiteralPath $vhd){throw 'Base VHDX already exists'}
if(!(Test-Path -LiteralPath $normMount -PathType Container)){New-Item -ItemType Directory -Path $normMount -Force | Out-Null}
$mItem=Get-Item -LiteralPath $normMount -Force
if($mItem.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Mount folder is already a reparse point'}
if(@(Get-ChildItem -LiteralPath $normMount -Force).Count -gt 0){throw 'Mount folder must be empty'}
@(("create vdisk file=" + '"' + $vhd + '"' + " maximum=$($capacity/1MB) type=expandable"),'exit') | Set-Content -LiteralPath $dp -Encoding ASCII
try {
  & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
  if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $vhd)){throw 'Base VHDX creation failed'}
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
Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel $label -Confirm:$false | Out-Null
$part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
if($part.DriveLetter){
  Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
  $part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
}
Add-PartitionAccessPath -InputObject $part -AccessPath $normMount
exit 0
`, escapePS(baseVhd), escapePS(dpFile), escapePS(mountDir), escapePS(cfg.VolumeLabel), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-create-diff-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认新建差分基线 VHDX（NTFS）并挂载到文件夹…")
	code, err := runElevatedPowerShellFn(tmpScript, nil, false)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("创建差分基线 VHDX 文件夹失败（退出码 %d）", code)
	}
	if _, err := AssertDiffVolume(cfg); err != nil {
		return err
	}
	logFn(fmt.Sprintf("已新建并挂载差分基线 VHDX（NTFS）：%s（%d GiB 动态 VHDX，无盘符，兼容 Win10/11）", mountDir, cfg.CapacityGiB))
	return nil
}

// createReFSWithAutoFallback tries creating a ReFS Dev Drive VHDX first; if ReFS creation/formatting fails
// inside the elevated script, it cleans up and automatically creates an NTFS Differencing Base VHDX in the same UAC call.
func createReFSWithAutoFallback(cfg config.Config, logFn func(string)) error {
	refsVhd := cfg.VHDXPath()
	baseVhd := cfg.BaseVHDXPath()
	mountDir := cfg.EffectiveMountDir()
	dpFile := filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt")
	fallbackNotePath := filepath.Join(os.TempDir(), fmt.Sprintf("ow-fallback-note-%d.txt", time.Now().UnixNano()))
	defer os.Remove(fallbackNotePath)

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$refsVhd='%s'
$baseVhd='%s'
$dp='%s'
$mountDir='%s'
$label='%s'
$notePath='%s'
$capacity=[long]%d * 1GB
$normMount=$mountDir.TrimEnd('\')
if((Test-Path -LiteralPath $refsVhd) -or (Test-Path -LiteralPath $baseVhd)){throw 'VHD already exists'}
if(!(Test-Path -LiteralPath $normMount -PathType Container)){New-Item -ItemType Directory -Path $normMount -Force | Out-Null}
$mItem=Get-Item -LiteralPath $normMount -Force
if($mItem.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Mount folder is already a reparse point'}
if(@(Get-ChildItem -LiteralPath $normMount -Force).Count -gt 0){throw 'Mount folder must be empty'}

function New-OverwatchVHDX([string]$targetVhd, [string]$fs, [bool]$devDrive){
  @(("create vdisk file=" + '"' + $targetVhd + '"' + " maximum=$($capacity/1MB) type=expandable"),'exit') | Set-Content -LiteralPath $dp -Encoding ASCII
  try {
    & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
    if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $targetVhd)){throw 'VHD creation failed'}
  } finally {
    if(Test-Path -LiteralPath $dp){Remove-Item -LiteralPath $dp -Force -ErrorAction SilentlyContinue}
  }
  $img=Mount-DiskImage -ImagePath $targetVhd -StorageType VHDX -NoDriveLetter -PassThru
  $disks=@($img|Get-Disk)
  if($disks.Count -ne 1){throw 'Virtual disk association not unique'}
  $d=$disks[0]
  if($d.IsBoot -or $d.IsSystem -or $d.PartitionStyle -ne 'RAW' -or $d.Size -ne $capacity -or $d.BusType -notin @('File Backed Virtual','Virtual')){throw 'Not expected RAW VHDX'}
  Initialize-Disk -InputObject $d -PartitionStyle GPT -Confirm:$false
  $d=Get-DiskImage -ImagePath $targetVhd | Get-Disk
  if($d.IsBoot -or $d.IsSystem -or $d.PartitionStyle -ne 'GPT' -or $d.Size -ne $capacity){throw 'Disk mismatch after init'}
  $part=New-Partition -DiskNumber $d.Number -UseMaximumSize
  if($devDrive){
    Format-Volume -Partition $part -FileSystem ReFS -NewFileSystemLabel $label -AllocationUnitSize 4096 -DevDrive -Confirm:$false | Out-Null
  } else {
    Format-Volume -Partition $part -FileSystem $fs -NewFileSystemLabel $label -Confirm:$false | Out-Null
  }
  $part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
  if($part.DriveLetter){
    Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
    $part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
  }
  Add-PartitionAccessPath -InputObject $part -AccessPath $normMount
}

$refsFailed=$false
$refsErr=''
if(!(Get-Command Format-Volume).Parameters.ContainsKey('DevDrive')){
  $refsFailed=$true
  $refsErr='Windows lacks DevDrive support'
} else {
  try {
    New-OverwatchVHDX -targetVhd $refsVhd -fs 'ReFS' -devDrive $true
  } catch {
    $refsFailed=$true
    $refsErr=$_.Exception.Message
    try {
      if(Test-Path -LiteralPath $refsVhd -PathType Leaf){
        $img=Get-DiskImage -ImagePath $refsVhd -ErrorAction SilentlyContinue
        if($img -and $img.Attached){
          foreach($d in @($img|Get-Disk -ErrorAction SilentlyContinue)){
            foreach($p in @(Get-Partition -DiskNumber $d.Number -ErrorAction SilentlyContinue)){
              foreach($ap in @($p.AccessPaths)){
                if($ap -and $ap.TrimEnd('\').Equals($normMount,[StringComparison]::OrdinalIgnoreCase)){
                  Remove-PartitionAccessPath -InputObject $p -AccessPath $ap -ErrorAction SilentlyContinue
                }
              }
            }
          }
          Dismount-DiskImage -ImagePath $refsVhd -ErrorAction SilentlyContinue | Out-Null
        }
        Remove-Item -LiteralPath $refsVhd -Force -ErrorAction SilentlyContinue
      }
      if(Test-Path -LiteralPath $normMount -PathType Container){
        $mi=Get-Item -LiteralPath $normMount -Force -ErrorAction SilentlyContinue
        if($mi -and ($mi.Attributes -band [IO.FileAttributes]::ReparsePoint)){
          & (Join-Path $env:WINDIR 'System32\mountvol.exe') $normMount /D 2>$null | Out-Null
        }
      }
    } catch {}
  }
}

if($refsFailed){
  Set-Content -LiteralPath $notePath -Value $refsErr -Encoding UTF8
  New-OverwatchVHDX -targetVhd $baseVhd -fs 'NTFS' -devDrive $false
}
exit 0
`, escapePS(refsVhd), escapePS(baseVhd), escapePS(dpFile), escapePS(mountDir), escapePS(cfg.VolumeLabel), escapePS(fallbackNotePath), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-create-auto-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认新建 ReFS Dev Drive VHDX（若失败将自动降级为差分 VHDX）…")
	code, err := runElevatedPowerShellFn(tmpScript, nil, false)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("创建 VHDX 文件夹失败（退出码 %d）", code)
	}

	if _, err := os.Stat(refsVhd); err == nil {
		if _, err := AssertReFSVolume(cfg); err != nil {
			return err
		}
		logFn(fmt.Sprintf("已新建并挂载 ReFS VHDX 文件夹：%s（%d GiB 动态 VHDX，无盘符）", mountDir, cfg.CapacityGiB))
		return nil
	}
	if _, err := os.Stat(baseVhd); err == nil {
		if _, err := AssertDiffVolume(cfg); err != nil {
			return err
		}
		reason := ""
		if raw, rErr := os.ReadFile(fallbackNotePath); rErr == nil {
			reason = strings.TrimSpace(string(raw))
		}
		if reason != "" {
			logFn(fmt.Sprintf("ReFS Dev Drive 创建失败（%s），已自动降级并挂载差分基线 VHDX（NTFS）：%s", reason, mountDir))
		} else {
			logFn(fmt.Sprintf("已自动降级并挂载差分基线 VHDX（NTFS）：%s", mountDir))
		}
		return nil
	}
	return fmt.Errorf("未检测到新创建的 VHDX 文件（ReFS 或差分基线盘均不存在）")
}

// fallbackReFSToDiffVHDX replaces an unmigrated ReFS VHDX (e.g. when block-clone self-test fails)
// with a brand-new NTFS Differencing Base VHDX in one elevated UAC call.
func fallbackReFSToDiffVHDX(cfg config.Config, logFn func(string)) error {
	refsVhd := cfg.VHDXPath()
	baseVhd := cfg.BaseVHDXPath()
	mountDir := cfg.EffectiveMountDir()
	dpFile := filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt")

	for _, p := range []string{cfg.ActiveDir(), cfg.CNDir(), cfg.GlobalDir()} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("ReFS 卷内已存在游戏目录 %s，为防数据丢失拒绝自动降级", p)
		}
	}

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$refsVhd='%s'
$baseVhd='%s'
$dp='%s'
$mountDir='%s'
$label='%s'
$capacity=[long]%d * 1GB
$normMount=$mountDir.TrimEnd('\')
if(Test-Path -LiteralPath $baseVhd){throw 'Base VHDX already exists'}
if(Test-Path -LiteralPath $refsVhd -PathType Leaf){
  $img=Get-DiskImage -ImagePath $refsVhd
  if($img.Attached){
    foreach($d in @($img|Get-Disk)){
      foreach($p in @(Get-Partition -DiskNumber $d.Number)){
        foreach($ap in @($p.AccessPaths)){
          if($ap -and $ap.TrimEnd('\').Equals($normMount,[StringComparison]::OrdinalIgnoreCase)){
            Remove-PartitionAccessPath -InputObject $p -AccessPath $ap
          }
        }
      }
    }
    Dismount-DiskImage -ImagePath $refsVhd | Out-Null
  }
  Remove-Item -LiteralPath $refsVhd -Force
}
if(Test-Path -LiteralPath $normMount -PathType Container){
  $mi=Get-Item -LiteralPath $normMount -Force
  if($mi.Attributes -band [IO.FileAttributes]::ReparsePoint){
    & (Join-Path $env:WINDIR 'System32\mountvol.exe') $normMount /D 2>$null | Out-Null
  }
} else {
  New-Item -ItemType Directory -Path $normMount -Force | Out-Null
}
@(("create vdisk file=" + '"' + $baseVhd + '"' + " maximum=$($capacity/1MB) type=expandable"),'exit') | Set-Content -LiteralPath $dp -Encoding ASCII
try {
  & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
  if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $baseVhd)){throw 'Base VHDX creation failed'}
} finally {
  if(Test-Path -LiteralPath $dp){Remove-Item -LiteralPath $dp -Force -ErrorAction SilentlyContinue}
}
$img=Mount-DiskImage -ImagePath $baseVhd -StorageType VHDX -NoDriveLetter -PassThru
$disks=@($img|Get-Disk)
if($disks.Count -ne 1){throw 'Virtual disk association not unique'}
$d=$disks[0]
if($d.IsBoot -or $d.IsSystem -or $d.PartitionStyle -ne 'RAW' -or $d.Size -ne $capacity -or $d.BusType -notin @('File Backed Virtual','Virtual')){throw 'Not expected RAW VHDX'}
Initialize-Disk -InputObject $d -PartitionStyle GPT -Confirm:$false
$d=Get-DiskImage -ImagePath $baseVhd | Get-Disk
$part=New-Partition -DiskNumber $d.Number -UseMaximumSize
Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel $label -Confirm:$false | Out-Null
$part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
if($part.DriveLetter){
  Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
  $part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
}
Add-PartitionAccessPath -InputObject $part -AccessPath $normMount
exit 0
`, escapePS(refsVhd), escapePS(baseVhd), escapePS(dpFile), escapePS(mountDir), escapePS(cfg.VolumeLabel), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-fallback-diff-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认将空的 ReFS VHDX 替换为差分基线 VHDX（NTFS）…")
	code, err := runElevatedPowerShellFn(tmpScript, nil, false)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("降级替换为差分基线 VHDX 失败（退出码 %d）", code)
	}
	if _, err := AssertDiffVolume(cfg); err != nil {
		return err
	}
	logFn(fmt.Sprintf("已自动切换为差分 VHDX 模式并挂载基线盘（NTFS）：%s", mountDir))
	return nil
}

// MountDiffVHDX mounts the chosen Differencing VHDX ("CN", "Global", "Base", or "" for auto)
// onto the configured NTFS folder mount point, safely dismounting any other sibling VHDX first.
func MountDiffVHDX(cfg config.Config, targetVersion string, logFn func(string)) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	mountDir := cfg.EffectiveMountDir()
	hostVol := getHostVolumeInfoFn(filepath.Dir(mountDir))
	if !hostVol.Ready || !strings.EqualFold(hostVol.FileSystem, "NTFS") {
		return fmt.Errorf("挂载文件夹 %s 所在的宿主机分区必须为 NTFS（当前：%s）", mountDir, hostVol.FileSystem)
	}

	baseVhd := cfg.BaseVHDXPath()
	cnVhd := cfg.CNVHDXPath()
	glVhd := cfg.GlobalVHDXPath()
	if _, err := os.Stat(baseVhd); err != nil {
		return fmt.Errorf("未找到差分基线虚拟磁盘：%s", baseVhd)
	}

	target := strings.TrimSpace(targetVersion)
	if target == "" {
		if IsDiffMigrated(cfg) {
			if strings.EqualFold(cfg.LastActiveMode, "Global") {
				target = "Global"
			} else {
				target = "CN"
			}
		} else {
			target = "Base"
		}
	}

	var targetVhd string
	var isChild bool
	switch {
	case strings.EqualFold(target, "CN"):
		targetVhd = cnVhd
		isChild = true
	case strings.EqualFold(target, "Global"):
		targetVhd = glVhd
		isChild = true
	case strings.EqualFold(target, "Base"):
		targetVhd = baseVhd
		isChild = false
	default:
		return fmt.Errorf("未知的差分 VHDX 目标：%q", targetVersion)
	}
	if _, err := os.Stat(targetVhd); err != nil {
		return fmt.Errorf("未找到目标差分虚拟磁盘：%s", targetVhd)
	}
	if !isChild {
		// Never mount Base read-write if child differencing disks already exist!
		if _, err := os.Stat(cnVhd); err == nil {
			return fmt.Errorf("检测到已存在差分镜像 %s，禁止直接挂载只读基线盘 %s", filepath.Base(cnVhd), filepath.Base(baseVhd))
		}
		if _, err := os.Stat(glVhd); err == nil {
			return fmt.Errorf("检测到已存在差分镜像 %s，禁止直接挂载只读基线盘 %s", filepath.Base(glVhd), filepath.Base(baseVhd))
		}
	}

	enforceBaseRO := "false"
	if isChild {
		enforceBaseRO = "true"
	}

	dpFile := filepath.Join(os.TempDir(), fmt.Sprintf("ow-mount-diff-dp-%d.txt", time.Now().UnixNano()))
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
%s
$baseVhd='%s'
$cnVhd='%s'
$glVhd='%s'
$targetVhd='%s'
$enforceBaseRO=$%s
$mountDir='%s'
$label='%s'
$dpFile='%s'
$capacity=[long]%d * 1GB
$normMount=$mountDir.TrimEnd('\')

if(!(Test-Path -LiteralPath $targetVhd -PathType Leaf)){throw 'Target VHDX not found'}
if($enforceBaseRO){
  if(!(Test-Path -LiteralPath $baseVhd -PathType Leaf)){throw 'Parent Base VHDX not found'}
}

# Dismount any OTHER managed VHDX first (with diskpart fallback for dirty logs)
foreach($other in @($cnVhd,$glVhd,$baseVhd)){
  if($other.Equals($targetVhd,[StringComparison]::OrdinalIgnoreCase)){continue}
  Detach-OverwatchVHDX -VhdPath $other -MountDir $normMount -ExpectedLabel $label -DiskPartScript $dpFile
}

if($enforceBaseRO){
  $bItem=Get-Item -LiteralPath $baseVhd -Force
  if(!$bItem.IsReadOnly){$bItem.IsReadOnly=$true}
}

$d=Attach-OverwatchVHDX -VhdPath $targetVhd -ExpectedFS 'NTFS' -ExpectedLabel $label -ExpectedCapacity $capacity -DiskPartScript $dpFile
$parts=@(Get-Partition -DiskNumber $d.Number|Where-Object{$vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol.FileSystem -eq 'NTFS' -and $vol.FileSystemLabel -eq $label})
if($parts.Count -ne 1){throw 'Expected NTFS partition not found'}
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
`, psMountHelpers, escapePS(baseVhd), escapePS(cnVhd), escapePS(glVhd), escapePS(targetVhd), enforceBaseRO, escapePS(mountDir), escapePS(cfg.VolumeLabel), escapePS(dpFile), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-mount-diff-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn(fmt.Sprintf("等待 Windows UAC 确认挂载差分 VHDX（%s）到文件夹…", target))
	code, err := runElevatedPowerShellFn(tmpScript, nil, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("挂载差分 VHDX（%s）失败（退出码 %d）", target, code)
	}
	if _, err := AssertDiffVolume(cfg); err != nil {
		return err
	}
	logFn(fmt.Sprintf("已成功挂载差分 VHDX（%s）：%s（NTFS / %s）", target, mountDir, cfg.VolumeLabel))
	return nil
}

// MigrateDualVersionsDiff deploys CN into Base VHDX, seals Base as read-only, creates CN & Global
// differencing children, and smart-overlays Global (skipping SHA256-identical files to minimize diff size).
func MigrateDualVersionsDiff(cfg config.Config, logFn func(string)) error {
	if _, err := AssertDiffVolume(cfg); err != nil {
		return err
	}
	if err := waitUntilIdleFn(false, 2*time.Second, logFn); err != nil {
		return err
	}
	for _, p := range []string{cfg.CNVHDXPath(), cfg.GlobalVHDXPath()} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("目标差分虚拟磁盘已存在 %s，拒绝覆盖已有部署", p)
		}
	}
	for _, p := range []string{activeDirFn(cfg), cnDirFn(cfg), globalDirFn(cfg)} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("基线 VHDX 挂载文件夹内已存在游戏目录 %s，拒绝覆盖已有部署", p)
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

	singleSourceSeed := ""
	seedSrc := cfg.CNSource
	seedBranch := cfg.CNBranch
	seedLabel := "国服"
	mountAfterBranch := "Global"
	if cnOk && !glOk {
		singleSourceSeed = "CN"
		seedSrc = cfg.CNSource
		seedBranch = cfg.CNBranch
		seedLabel = "国服"
		mountAfterBranch = "CN"
		logFn("未检测到国际服源目录，将以国服作为单源基线盘迁移，并预先创建国际服差分盘（后续首次登录国际服时自动挂载并增量更新）…")
	} else if !cnOk && glOk {
		singleSourceSeed = "Global"
		seedSrc = cfg.GlobalSource
		seedBranch = cfg.GlobalBranch
		seedLabel = "国际服"
		mountAfterBranch = "Global"
		logFn("未检测到国服源目录，将以国际服作为单源基线盘迁移，并预先创建国服差分盘（后续首次登录国服时自动挂载并增量更新）…")
	}

	activeDir := activeDirFn(cfg)
	if err := os.MkdirAll(activeDir, 0o755); err != nil {
		return err
	}

	logFn(fmt.Sprintf("步骤 1/4：复制%s源目录到差分基线盘（Overwatch-Base.vhdx）并执行 SHA256 校验…", seedLabel))
	if _, code, err := runHiddenCommandFn("robocopy.exe", seedSrc, activeDir, "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
		return fmt.Errorf("复制%s到基线盘失败 (exit=%d): %v", seedLabel, code, err)
	}
	if err := verifyAndRepairTree(seedSrc, activeDir, logFn); err != nil {
		return err
	}
	baseVerify := ReadBuildInfo(activeDir)
	if !baseVerify.Exists || baseVerify.Error != "" || baseVerify.Branch != seedBranch {
		return fmt.Errorf("基线盘%s分支复核失败：%s %s", seedLabel, baseVerify.Branch, baseVerify.Error)
	}

	logFn("步骤 2/4：等待 UAC 锁定基线盘为只读，并创建国服/国际服双差分 VHDX…")
	baseVhd := cfg.BaseVHDXPath()
	cnVhd := cfg.CNVHDXPath()
	glVhd := cfg.GlobalVHDXPath()
	mountTargetVhd := glVhd
	if mountAfterBranch == "CN" {
		mountTargetVhd = cnVhd
	}
	mountDir := cfg.EffectiveMountDir()
	dpFile := filepath.Join(cfg.RuntimeDir, "create-diff-diskpart.txt")

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$baseVhd='%s'
$cnVhd='%s'
$glVhd='%s'
$mountTargetVhd='%s'
$dp='%s'
$mountDir='%s'
$label='%s'
$capacity=[long]%d * 1GB
$normMount=$mountDir.TrimEnd('\')

if(!(Test-Path -LiteralPath $baseVhd -PathType Leaf)){throw 'Base VHDX not found'}
if((Test-Path -LiteralPath $cnVhd) -or (Test-Path -LiteralPath $glVhd)){throw 'Child differencing VHDX already exists'}

# 1. Flush and dismount Base VHDX cleanly
$bImg=Get-DiskImage -ImagePath $baseVhd
if($bImg.Attached){
  foreach($d in @($bImg|Get-Disk)){
    foreach($p in @(Get-Partition -DiskNumber $d.Number)){
      foreach($ap in @($p.AccessPaths)){
        if($ap -and $ap.TrimEnd('\').Equals($normMount,[StringComparison]::OrdinalIgnoreCase)){
          Remove-PartitionAccessPath -InputObject $p -AccessPath $ap
        }
      }
    }
  }
  Dismount-DiskImage -ImagePath $baseVhd | Out-Null
}
if(Test-Path -LiteralPath $normMount -PathType Container){
  $mi=Get-Item -LiteralPath $normMount -Force
  if($mi.Attributes -band [IO.FileAttributes]::ReparsePoint){
    & (Join-Path $env:WINDIR 'System32\mountvol.exe') $normMount /D 2>$null | Out-Null
  }
}

# 2. Seal Base VHDX as Read-Only so parent blocks can never be mutated
$bFile=Get-Item -LiteralPath $baseVhd -Force
$bFile.IsReadOnly=$true

# 3. Create CN and Global differencing children via diskpart
@(
  ("create vdisk file=" + '"' + $cnVhd + '"' + " parent=" + '"' + $baseVhd + '"'),
  ("create vdisk file=" + '"' + $glVhd + '"' + " parent=" + '"' + $baseVhd + '"'),
  'exit'
) | Set-Content -LiteralPath $dp -Encoding ASCII
try {
  & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
  if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $cnVhd) -or !(Test-Path -LiteralPath $glVhd)){throw 'Differencing VHDX creation failed'}
} finally {
  if(Test-Path -LiteralPath $dp){Remove-Item -LiteralPath $dp -Force -ErrorAction SilentlyContinue}
}

# 4. Mount target differencing child to MountDir
$gImg=Mount-DiskImage -ImagePath $mountTargetVhd -StorageType VHDX -NoDriveLetter -PassThru
$disks=@($gImg|Get-Disk)
if($disks.Count -ne 1){throw 'Target diff disk association not unique'}
$d=$disks[0]
if($d.IsBoot -or $d.IsSystem -or $d.Size -ne $capacity -or $d.BusType -notin @('File Backed Virtual','Virtual')){throw 'Unexpected target diff disk'}
$parts=@(Get-Partition -DiskNumber $d.Number|Where-Object{$vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol.FileSystem -eq 'NTFS' -and $vol.FileSystemLabel -eq $label})
if($parts.Count -ne 1){throw 'Expected NTFS partition not found on target diff VHDX'}
$part=$parts[0]
if($part.DriveLetter){
  Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
  $part=Get-Partition -DiskNumber $d.Number -PartitionNumber $part.PartitionNumber
}
if(!(Test-Path -LiteralPath $normMount -PathType Container)){New-Item -ItemType Directory -Path $normMount -Force | Out-Null}
Add-PartitionAccessPath -InputObject $part -AccessPath $normMount
exit 0
`, escapePS(baseVhd), escapePS(cnVhd), escapePS(glVhd), escapePS(mountTargetVhd), escapePS(dpFile), escapePS(mountDir), escapePS(cfg.VolumeLabel), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-branch-diff-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	code, err := runElevatedPowerShellFn(tmpScript, nil, false)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("创建双差分 VHDX 失败（退出码 %d）", code)
	}
	if _, err := AssertDiffVolume(cfg); err != nil {
		return err
	}

	if singleSourceSeed != "" {
		pending := PendingInitState{
			PendingCN:     singleSourceSeed == "Global",
			PendingGlobal: singleSourceSeed == "CN",
			SeedVersion:   singleSourceSeed,
		}
		if err := writePendingInitState(cfg, pending); err != nil {
			return fmt.Errorf("写入待初始化状态失败: %w", err)
		}
		stateBytes, _ := json.MarshalIndent(diffMigrationState{
			CNBranch:     cfg.CNBranch,
			GlobalBranch: cfg.GlobalBranch,
			MigratedAt:   time.Now().UTC().Format(time.RFC3339),
		}, "", "  ")
		if err := os.WriteFile(cfg.DiffStatePath(), stateBytes, 0o600); err != nil {
			return fmt.Errorf("写入差分迁移标记失败: %w", err)
		}
		diffInfo := GetDiffVHDXInfo(cfg)
		otherLabel := "国际服"
		if singleSourceSeed == "Global" {
			otherLabel = "国服"
		}
		logFn(fmt.Sprintf(
			"单源差分 VHDX 迁移完成！当前已挂载%s差分盘，%s差分盘已就绪（将在首次登录%s账号时自动挂载并由战网增量更新）；物理占用：基线 %.2f GiB + 国服差分 %.2f GiB + 国际差分 %.2f GiB = 合计 %.2f GiB",
			seedLabel, otherLabel, otherLabel,
			float64(diffInfo.BaseSizeBytes)/(1024*1024*1024),
			float64(diffInfo.CNSizeBytes)/(1024*1024*1024),
			float64(diffInfo.GlobalSizeBytes)/(1024*1024*1024),
			float64(diffInfo.TotalSizeBytes)/(1024*1024*1024),
		))
		return nil
	}

	logFn("步骤 3/4 & 4/4：在国际服差分盘执行智能差量覆盖与全量 SHA256 校验（相同文件零写入）…")
	copied, skipped, deleted, err := overlayDiffTree(cfg.GlobalSource, activeDir, logFn)
	if err != nil {
		return err
	}
	glVerify := ReadBuildInfo(activeDir)
	if !glVerify.Exists || glVerify.Error != "" || glVerify.Branch != cfg.GlobalBranch {
		return fmt.Errorf("国际服差分盘分支复核失败：%s %s", glVerify.Branch, glVerify.Error)
	}

	stateBytes, _ := json.MarshalIndent(diffMigrationState{
		CNBranch:     cfg.CNBranch,
		GlobalBranch: cfg.GlobalBranch,
		MigratedAt:   time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err := os.WriteFile(cfg.DiffStatePath(), stateBytes, 0o600); err != nil {
		return fmt.Errorf("写入差分迁移标记失败: %w", err)
	}

	diffInfo := GetDiffVHDXInfo(cfg)
	logFn(fmt.Sprintf(
		"差分 VHDX 双服迁移与校验全部完成！国际服写入 %d 个差异文件、跳过 %d 个完全相同文件、清理 %d 个多余文件；物理占用：基线 %.2f GiB + 国服差分 %.2f GiB + 国际差分 %.2f GiB = 合计 %.2f GiB",
		copied, skipped, deleted,
		float64(diffInfo.BaseSizeBytes)/(1024*1024*1024),
		float64(diffInfo.CNSizeBytes)/(1024*1024*1024),
		float64(diffInfo.GlobalSizeBytes)/(1024*1024*1024),
		float64(diffInfo.TotalSizeBytes)/(1024*1024*1024),
	))
	return nil
}

// overlayDiffTree transforms dstRoot (a differencing VHDX copy of CN) into an exact SHA256-verified
// mirror of srcRoot (Global) while NEVER overwriting files whose bytes are already identical,
// keeping the differencing VHDX physical size as small as possible.
func overlayDiffTree(srcRoot, dstRoot string, logFn func(string)) (copied int, skippedIdentical int, deleted int, err error) {
	type srcEntry struct {
		fullPath string
		rel      string
		size     int64
	}
	var srcFiles []srcEntry
	srcRelSet := make(map[string]bool, 4096)

	err = filepath.WalkDir(srcRoot, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(srcRoot, p)
		if rErr != nil {
			return rErr
		}
		info, iErr := d.Info()
		if iErr != nil {
			return iErr
		}
		srcRelSet[strings.ToLower(rel)] = true
		srcFiles = append(srcFiles, srcEntry{fullPath: p, rel: rel, size: info.Size()})
		return nil
	})
	if err != nil {
		return 0, 0, 0, fmt.Errorf("扫描国际服源目录失败: %w", err)
	}

	for i, sf := range srcFiles {
		dstPath := filepath.Join(dstRoot, sf.rel)
		needCopy := true

		if dstInfo, statErr := os.Stat(dstPath); statErr == nil && !dstInfo.IsDir() && dstInfo.Size() == sf.size {
			hSrc, hErr1 := sha256File(sf.fullPath)
			if hErr1 != nil {
				return copied, skippedIdentical, deleted, fmt.Errorf("读取源文件哈希失败 (%s): %w", sf.rel, hErr1)
			}
			hDst, hErr2 := sha256File(dstPath)
			if hErr2 == nil && hSrc == hDst {
				needCopy = false
				skippedIdentical++
			}
		}

		if needCopy {
			_ = os.Chmod(dstPath, 0o666)
			if cErr := copyFile(sf.fullPath, dstPath); cErr != nil {
				return copied, skippedIdentical, deleted, fmt.Errorf("写入差异文件失败 (%s): %w", sf.rel, cErr)
			}
			hSrc, hErr1 := sha256File(sf.fullPath)
			hDst, hErr2 := sha256File(dstPath)
			if hErr1 != nil || hErr2 != nil || hSrc != hDst {
				return copied, skippedIdentical, deleted, fmt.Errorf("差异文件 SHA256 复核失败 (%s)", sf.rel)
			}
			copied++
		}

		if logFn != nil && ((i+1)%250 == 0 || i+1 == len(srcFiles)) {
			logFn(fmt.Sprintf("差分覆盖与 SHA256 进度：%d / %d（已跳过相同 %d，已写入差异 %d）",
				i+1, len(srcFiles), skippedIdentical, copied))
		}
	}

	// Remove files in dstRoot that do not exist in srcRoot
	var extraDirs []string
	err = filepath.WalkDir(dstRoot, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == dstRoot {
			return nil
		}
		rel, rErr := filepath.Rel(dstRoot, p)
		if rErr != nil {
			return rErr
		}
		if d.IsDir() {
			extraDirs = append(extraDirs, p)
			return nil
		}
		if !srcRelSet[strings.ToLower(rel)] {
			_ = os.Chmod(p, 0o666)
			if rmErr := os.Remove(p); rmErr != nil {
				return fmt.Errorf("删除多余文件失败 (%s): %w", rel, rmErr)
			}
			deleted++
		}
		return nil
	})
	if err != nil {
		return copied, skippedIdentical, deleted, err
	}

	// Prune now-empty directories bottom-up
	for i := len(extraDirs) - 1; i >= 0; i-- {
		if entries, rdErr := os.ReadDir(extraDirs[i]); rdErr == nil && len(entries) == 0 {
			_ = os.Remove(extraDirs[i])
		}
	}

	return copied, skippedIdentical, deleted, nil
}
