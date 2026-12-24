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

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

// PreflightReport summarizes environment readiness for deploying or running Dual-ReFS.
type PreflightReport struct {
	WindowsVersion     string       `json:"windowsVersion"`
	DevDriveSupported  bool         `json:"devDriveSupported"`
	VHDXExists         bool         `json:"vhdxExists"`
	VHDXSizeBytes      int64        `json:"vhdxSizeBytes"`
	DriveReady         bool         `json:"driveReady"`
	DriveFileSystem    string       `json:"driveFileSystem"`
	DriveLabel         string       `json:"driveLabel"`
	DriveFreeBytes     uint64       `json:"driveFreeBytes"`
	HostFreeBytes      uint64       `json:"hostFreeBytes"`
	LauncherExists     bool         `json:"launcherExists"`
	ProductDBOk        bool         `json:"productDBOk"`
	CNSourceStatus     FolderStatus `json:"cnSourceStatus"`
	GlobalSourceStatus FolderStatus `json:"globalSourceStatus"`
}

// RunPreflight inspects Windows Dev Drive support, VHDX, sources, launcher, and disk space.
func RunPreflight(cfg config.Config) PreflightReport {
	rep := PreflightReport{}
	out, _, err := winapi.RunHiddenCommand(
		"powershell.exe", "-NoProfile", "-Command",
		`$v=[System.Environment]::OSVersion.Version.ToString(); $dd=(Get-Command Format-Volume).Parameters.ContainsKey('DevDrive'); Write-Output "$v|$dd"`,
	)
	if err == nil {
		parts := strings.Split(strings.TrimSpace(out), "|")
		if len(parts) >= 1 {
			rep.WindowsVersion = strings.TrimSpace(parts[0])
		}
		if len(parts) >= 2 {
			rep.DevDriveSupported = strings.EqualFold(strings.TrimSpace(parts[1]), "true")
		}
	}

	if fi, err := os.Stat(cfg.VHDXPath()); err == nil && !fi.IsDir() {
		rep.VHDXExists = true
		rep.VHDXSizeBytes = fi.Size()
	}

	vol := winapi.GetVolumeInfo(cfg.DriveRoot())
	rep.DriveReady = vol.Ready
	rep.DriveFileSystem = vol.FileSystem
	rep.DriveLabel = vol.VolumeLabel
	rep.DriveFreeBytes = vol.FreeBytes

	if len(cfg.RuntimeDir) >= 3 {
		hostVol := winapi.GetVolumeInfo(cfg.RuntimeDir[:3])
		rep.HostFreeBytes = hostVol.FreeBytes
	}

	if fi, err := os.Stat(cfg.Launcher); err == nil && !fi.IsDir() {
		rep.LauncherExists = true
	}
	rep.ProductDBOk = CheckProductDB(cfg.ActiveDir()).Registered
	rep.CNSourceStatus = ReadBuildInfo(cfg.CNSource)
	rep.GlobalSourceStatus = ReadBuildInfo(cfg.GlobalSource)
	return rep
}

// MountVHDX mounts an existing ReFS VHDX via elevated PowerShell (UAC RunAs).
func MountVHDX(cfg config.Config, logFn func(string)) error {
	vhdx := cfg.VHDXPath()
	if _, err := os.Stat(vhdx); err != nil {
		return fmt.Errorf("未找到虚拟磁盘文件：%s", vhdx)
	}
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$vhd='%s'
$letter='%s'
$label='%s'
$capacity=[long]%d * 1GB
if(!(Test-Path -LiteralPath $vhd -PathType Leaf)){throw 'Existing VHDX not found'}
$img=Get-DiskImage -ImagePath $vhd
$occupied=Get-Volume -DriveLetter $letter -ErrorAction SilentlyContinue
if($occupied -and !$img.Attached){throw 'Drive letter occupied by another volume'}
if(!$img.Attached){$img=Mount-DiskImage -ImagePath $vhd -StorageType VHDX -NoDriveLetter -PassThru}
$disks=@($img|Get-Disk)
if($disks.Count -ne 1){throw 'Wrong disk association'}
$d=$disks[0]
if($d.IsBoot -or $d.IsSystem -or $d.Size -ne $capacity -or $d.BusType -notin @('File Backed Virtual','Virtual')){throw 'Unexpected VHD disk'}
$parts=@(Get-Partition -DiskNumber $d.Number|Where-Object{$vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol.FileSystem -eq 'ReFS' -and $vol.FileSystemLabel -eq $label})
if($parts.Count -ne 1){throw 'Expected ReFS partition not found'}
if($parts[0].DriveLetter -ne $letter){
  if(Get-Volume -DriveLetter $letter -ErrorAction SilentlyContinue){throw 'Drive letter occupied'}
  Set-Partition -InputObject $parts[0] -NewDriveLetter $letter
}
exit 0
`, escapePS(vhdx), escapePS(cfg.DriveLetter), escapePS(cfg.VolumeLabel), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-mount-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认挂载 ReFS 虚拟磁盘…")
	code, err := winapi.RunElevatedPowerShell(tmpScript, nil, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("挂载 ReFS 虚拟磁盘失败（退出码 %d）", code)
	}
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	logFn(fmt.Sprintf("已成功挂载 ReFS 虚拟盘：%s（%s）", cfg.DriveRoot(), cfg.VolumeLabel))
	return nil
}

// CreateVHDX creates a brand-new expandable ReFS Dev Drive VHDX via UAC RunAs (never touches physical disks).
func CreateVHDX(cfg config.Config, logFn func(string)) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	vhdx := cfg.VHDXPath()
	for _, r := range vhdx {
		if r < 0x20 || r > 0x7E {
			return fmt.Errorf("DiskPart 要求 VHDX 路径必须为纯 ASCII 字符：%s", vhdx)
		}
	}
	if _, err := os.Stat(vhdx); err == nil {
		return fmt.Errorf("VHDX 已存在，拒绝覆盖：%s", vhdx)
	}
	if winapi.GetVolumeInfo(cfg.DriveRoot()).Ready {
		return fmt.Errorf("盘符 %s 已被占用，请更换空闲盘符", cfg.DriveRoot())
	}
	if err := os.MkdirAll(cfg.RuntimeDir, 0o755); err != nil {
		return err
	}
	dpFile := filepath.Join(cfg.RuntimeDir, "create-vhd-diskpart.txt")
	if _, err := os.Stat(dpFile); err == nil {
		return fmt.Errorf("检测到上次创建的临时文件 %s，请先核实再重试", dpFile)
	}

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$vhd='%s'
$dp='%s'
$letter='%s'
$label='%s'
$capacity=[long]%d * 1GB
if(Test-Path -LiteralPath $vhd){throw 'VHD already exists'}
if(!(Get-Command Format-Volume).Parameters.ContainsKey('DevDrive')){throw 'Windows lacks DevDrive support'}
@(("create vdisk file=" + '"' + $vhd + '"' + " maximum=$($capacity/1MB) type=expandable"),'exit') | Set-Content -LiteralPath $dp -Encoding ASCII
& (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $vhd)){throw 'VHD creation failed'}
$img=Mount-DiskImage -ImagePath $vhd -StorageType VHDX -NoDriveLetter -PassThru
$disks=@($img|Get-Disk)
if($disks.Count -ne 1){throw 'Virtual disk association not unique'}
$d=$disks[0]
if($d.IsBoot -or $d.IsSystem -or $d.PartitionStyle -ne 'RAW' -or $d.Size -ne $capacity -or $d.BusType -notin @('File Backed Virtual','Virtual')){throw 'Not expected RAW VHDX'}
Initialize-Disk -InputObject $d -PartitionStyle GPT -Confirm:$false
$d=Get-DiskImage -ImagePath $vhd | Get-Disk
if($d.IsBoot -or $d.IsSystem -or $d.PartitionStyle -ne 'GPT' -or $d.Size -ne $capacity){throw 'Disk mismatch after init'}
$part=New-Partition -DiskNumber $d.Number -UseMaximumSize -DriveLetter $letter
Format-Volume -Partition $part -FileSystem ReFS -NewFileSystemLabel $label -AllocationUnitSize 4096 -DevDrive -Confirm:$false | Out-Null
exit 0
`, escapePS(vhdx), escapePS(dpFile), escapePS(cfg.DriveLetter), escapePS(cfg.VolumeLabel), cfg.CapacityGiB)

	tmpScript := filepath.Join(os.TempDir(), fmt.Sprintf("ow-create-%d.ps1", time.Now().UnixNano()))
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpScript)

	logFn("等待 Windows UAC 确认新建并格式化 ReFS Dev Drive 虚拟磁盘…")
	code, err := winapi.RunElevatedPowerShell(tmpScript, nil, false)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("创建 ReFS 虚拟磁盘失败（退出码 %d）", code)
	}
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	logFn(fmt.Sprintf("已新建并挂载 ReFS 虚拟盘 %s（%d GiB 动态 VHDX）", cfg.DriveRoot(), cfg.CapacityGiB))
	return nil
}

// TestBlockClone runs the 64 MiB random-file ReFS CoW block-cloning + write-isolation self-test.
func TestBlockClone(cfg config.Config, logFn func(string)) (string, error) {
	if _, err := AssertReFSVolume(cfg); err != nil {
		return "", err
	}
	if err := winapi.WaitUntilIdle(false, 2*time.Second, logFn); err != nil {
		return "", err
	}
	testDir := filepath.Join(cfg.DriveRoot(), fmt.Sprintf("block-clone-test-%d", time.Now().UnixNano()))
	dirA := filepath.Join(testDir, "a")
	dirB := filepath.Join(testDir, "b")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		_ = os.RemoveAll(testDir)
		return "", err
	}
	defer func() {
		_ = os.RemoveAll(testDir)
	}()

	srcFile := filepath.Join(dirA, "test.bin")
	dstFile := filepath.Join(dirB, "test.bin")

	logFn("正在 ReFS 卷上生成 64 MiB 随机测试文件…")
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
	beforeFree := winapi.GetVolumeInfo(cfg.DriveRoot()).FreeBytes

	logFn("正在执行同卷 robocopy 块克隆复制…")
	_, exitCode, err := winapi.RunHiddenCommand("robocopy.exe", dirA, dirB, "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:0", "/W:0", "/XJ", "/NP")
	if err != nil || exitCode >= 8 {
		return "", fmt.Errorf("robocopy 复制失败（exit=%d err=%v）", exitCode, err)
	}
	afterFree := winapi.GetVolumeInfo(cfg.DriveRoot()).FreeBytes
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
	_, _ = df.ReadAt(b1, 0)
	b1[0] ^= 1
	_, _ = df.WriteAt(b1, 0)
	df.Close()

	srcHashAfter, _ := sha256File(srcFile)
	dstHashAfter, _ := sha256File(dstFile)
	if srcHashAfter != oldHash || dstHashAfter == oldHash {
		return "", fmt.Errorf("写时复制隔离验证失败！修改副本影响了源文件")
	}

	summary := fmt.Sprintf("64 MiB 随机文件同卷克隆物理增量 = %d 字节（%.2f MiB），写时复制隔离通过", delta, float64(delta)/(1024*1024))
	logFn(summary)
	if delta < 0 || delta > 4*1024*1024 {
		return summary, fmt.Errorf("未检测到可靠的块克隆空间节省（增量 %d 字节），停止迁移", delta)
	}
	return summary, nil
}

// MigrateDualVersions executes full CN copy -> ReFS clone -> Global overlay -> SHA256 verify & repair.
func MigrateDualVersions(cfg config.Config, logFn func(string)) error {
	if _, err := AssertReFSVolume(cfg); err != nil {
		return err
	}
	if err := winapi.WaitUntilIdle(false, 2*time.Second, logFn); err != nil {
		return err
	}
	for _, p := range []string{cfg.ActiveDir(), cfg.CNDir(), cfg.GlobalDir()} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("目标 ReFS 卷已存在游戏目录 %s，拒绝覆盖已有部署", p)
		}
	}
	cnSt := ReadBuildInfo(cfg.CNSource)
	glSt := ReadBuildInfo(cfg.GlobalSource)
	if !cnSt.Exists || cnSt.Error != "" || cnSt.Branch != cfg.CNBranch {
		return fmt.Errorf("国服源目录校验失败：%s（期望分支 %s，实际 %s %s）", cfg.CNSource, cfg.CNBranch, cnSt.Branch, cnSt.Error)
	}
	if !glSt.Exists || glSt.Error != "" || glSt.Branch != cfg.GlobalBranch {
		return fmt.Errorf("国际服源目录校验失败：%s（期望分支 %s，实际 %s %s）", cfg.GlobalSource, cfg.GlobalBranch, glSt.Branch, glSt.Error)
	}

	beforeFree := winapi.GetVolumeInfo(cfg.DriveRoot()).FreeBytes
	if err := os.MkdirAll(cfg.CNDir(), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.GlobalDir(), 0o755); err != nil {
		return err
	}

	logFn("步骤 1/4：复制国服源目录到 ReFS (Overwatch-CN)…")
	if _, code, err := winapi.RunHiddenCommand("robocopy.exe", cfg.CNSource, cfg.CNDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
		return fmt.Errorf("复制国服失败 (exit=%d): %v", code, err)
	}
	afterCN := winapi.GetVolumeInfo(cfg.DriveRoot()).FreeBytes

	logFn("步骤 2/4：在 ReFS 卷内块克隆 Overwatch-CN -> Overwatch-Global…")
	if _, code, err := winapi.RunHiddenCommand("robocopy.exe", cfg.CNDir(), cfg.GlobalDir(), "/E", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
		return fmt.Errorf("ReFS 块克隆失败 (exit=%d): %v", code, err)
	}
	afterClone := winapi.GetVolumeInfo(cfg.DriveRoot()).FreeBytes
	cloneDelta := int64(afterCN - afterClone)
	logFn(fmt.Sprintf("初始块克隆物理增量：%.3f GiB（%d 字节）", float64(cloneDelta)/(1024*1024*1024), cloneDelta))

	logFn("步骤 3/4：仅向新克隆的 Overwatch-Global 覆盖国际服差异文件…")
	if _, code, err := winapi.RunHiddenCommand("robocopy.exe", cfg.GlobalSource, cfg.GlobalDir(), "/MIR", "/COPY:DAT", "/DCOPY:DAT", "/R:1", "/W:2", "/XJ", "/NP", "/NFL", "/NDL", "/NJH", "/NJS"); err != nil || code >= 8 {
		return fmt.Errorf("覆盖国际服差异失败 (exit=%d): %v", code, err)
	}

	logFn("步骤 4/4：执行双边全文件 SHA256 校验与定点修复…")
	if err := verifyAndRepairTree(cfg.CNSource, cfg.CNDir(), logFn); err != nil {
		return err
	}
	if err := verifyAndRepairTree(cfg.GlobalSource, cfg.GlobalDir(), logFn); err != nil {
		return err
	}

	afterAll := winapi.GetVolumeInfo(cfg.DriveRoot()).FreeBytes
	totalGiB := float64(beforeFree-afterAll) / (1024 * 1024 * 1024)
	logFn(fmt.Sprintf("双服迁移与 SHA256 全量校验完成！ReFS 总物理占用增量：%.3f GiB", totalGiB))
	return nil
}

// CreateDesktopShortcuts creates two desktop shortcuts pointing directly to this GUI EXE with --switch CN / Global.
func CreateDesktopShortcuts(cfg config.Config, logFn func(string)) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exePath, _ = filepath.Abs(exePath)
	desktop := filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
	iconLoc := cfg.Launcher + ",0"
	if _, err := os.Stat(cfg.Launcher); err != nil {
		iconLoc = exePath + ",0"
	}

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$sh = New-Object -ComObject WScript.Shell
$items = @(
  @{ Name='守望先锋-国服（ReFS）.lnk'; Args='--switch CN' },
  @{ Name='守望先锋-国际服（ReFS）.lnk'; Args='--switch Global' }
)
foreach ($it in $items) {
  $lnk = $sh.CreateShortcut((Join-Path '%s' $it.Name))
  $lnk.TargetPath = '%s'
  $lnk.Arguments = $it.Args
  $lnk.WorkingDirectory = '%s'
  $lnk.IconLocation = '%s'
  $lnk.Save()
}
`, escapePS(desktop), escapePS(exePath), escapePS(filepath.Dir(exePath)), escapePS(iconLoc))

	out, code, err := winapi.RunHiddenCommand("powershell.exe", "-NoProfile", "-Command", script)
	if err != nil || code != 0 {
		return fmt.Errorf("创建桌面快捷方式失败: %s %v", strings.TrimSpace(out), err)
	}
	logFn("已更新桌面快捷方式：守望先锋-国服（ReFS）.lnk / 守望先锋-国际服（ReFS）.lnk（无黑框 GUI 模式）")
	return nil
}

// CreateAccountDesktopShortcut creates a one-click desktop shortcut for a specific (account, regionCode) pair.
func CreateAccountDesktopShortcut(cfg config.Config, account, regionCode, note string, logFn func(string)) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exePath, _ = filepath.Abs(exePath)
	desktop := filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
	iconLoc := cfg.Launcher + ",0"
	if _, err := os.Stat(cfg.Launcher); err != nil {
		iconLoc = exePath + ",0"
	}
	label := strings.TrimSpace(note)
	if label == "" {
		label = account
	}
	// Sanitize filename chars
	for _, bad := range []string{`\`, `/`, `:`, `*`, `?`, `"`, `<`, `>`, `|`} {
		label = strings.ReplaceAll(label, bad, "_")
	}
	lnkName := fmt.Sprintf("守望先锋-%s-%s.lnk", strings.ToUpper(strings.TrimSpace(regionCode)), label)
	args := fmt.Sprintf(`--switch-account "%s" --region %s`, account, strings.ToUpper(strings.TrimSpace(regionCode)))

	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$sh = New-Object -ComObject WScript.Shell
$lnk = $sh.CreateShortcut((Join-Path '%s' '%s'))
$lnk.TargetPath = '%s'
$lnk.Arguments = '%s'
$lnk.WorkingDirectory = '%s'
$lnk.IconLocation = '%s'
$lnk.Save()
`, escapePS(desktop), escapePS(lnkName), escapePS(exePath), escapePS(args), escapePS(filepath.Dir(exePath)), escapePS(iconLoc))

	out, code, err := winapi.RunHiddenCommand("powershell.exe", "-NoProfile", "-Command", script)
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
