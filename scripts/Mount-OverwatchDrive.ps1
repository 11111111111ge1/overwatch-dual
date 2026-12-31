param([ValidateSet('','CN','Global','Base')][string]$Target = '')
$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'Get-Settings.ps1')

function Attach-OverwatchVHDX {
  param(
    [string]$VhdPath,
    [string]$ExpectedFS,
    [string]$ExpectedLabel,
    [long]$ExpectedCapacity,
    [string]$DiskPartScript
  )
  $wmiErr = ''
  try {
    $img = Get-DiskImage -ImagePath $VhdPath
    if (-not $img.Attached) {
      $img = Mount-DiskImage -ImagePath $VhdPath -StorageType VHDX -NoDriveLetter -PassThru
    }
    $disks = @($img | Get-Disk)
    if ($disks.Count -eq 1) {
      $d = $disks[0]
      if (-not $d.IsBoot -and -not $d.IsSystem -and $d.Size -eq $ExpectedCapacity -and $d.BusType -in @('File Backed Virtual','Virtual')) {
        return $d
      }
      throw 'Wrong virtual disk'
    }
  } catch {
    $wmiErr = $_.Exception.Message
  }

  # Fallback to diskpart to bypass StorageWMI read-only probe and replay dirty VHDX log (e.g. after Kernel-Power 41 / 0x80070005)
  $dpExit = -1
  try {
    @(
      ('select vdisk file="' + $VhdPath + '"'),
      'attach vdisk',
      'exit'
    ) | Set-Content -LiteralPath $DiskPartScript -Encoding ASCII
    & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $DiskPartScript | Out-Null
    $dpExit = $LASTEXITCODE
  } finally {
    if (Test-Path -LiteralPath $DiskPartScript) {
      Remove-Item -LiteralPath $DiskPartScript -Force -ErrorAction SilentlyContinue
    }
  }

  for ($attempt = 0; $attempt -lt 6; $attempt++) {
    if ($attempt -gt 0) { Start-Sleep -Milliseconds 450 }
    try {
      $img2 = Get-DiskImage -ImagePath $VhdPath -ErrorAction Stop
      if ($img2 -and $img2.Attached) {
        $d2 = @($img2 | Get-Disk -ErrorAction Stop)
        if ($d2.Count -eq 1) {
          $cand = $d2[0]
          if (-not $cand.IsBoot -and -not $cand.IsSystem -and $cand.Size -eq $ExpectedCapacity -and $cand.BusType -in @('File Backed Virtual','Virtual')) {
            return $cand
          }
        }
      }
    } catch {}

    $matched = @()
    foreach ($vd in @(Get-Disk -ErrorAction SilentlyContinue | Where-Object {
      (-not $_.IsBoot) -and (-not $_.IsSystem) -and $_.Size -eq $ExpectedCapacity -and $_.BusType -in @('File Backed Virtual','Virtual')
    })) {
      $vp = @(Get-Partition -DiskNumber $vd.Number -ErrorAction SilentlyContinue | Where-Object {
        $v = $_ | Get-Volume -ErrorAction SilentlyContinue
        $v -and $v.FileSystem -eq $ExpectedFS -and $v.FileSystemLabel -eq $ExpectedLabel
      })
      if ($vp.Count -eq 1) { $matched += $vd }
    }
    if ($matched.Count -eq 1) {
      return $matched[0]
    }
  }

  throw ("Failed to attach VHDX (StorageWMI: $wmiErr; diskpart exit=$dpExit)")
}

function Clear-DanglingMountPoint {
  param([string]$MountDir)
  $norm = $MountDir.TrimEnd('\')
  if (-not (Test-Path -LiteralPath $norm -PathType Container)) {
    New-Item -ItemType Directory -Path $norm -Force | Out-Null
    return
  }
  $item = Get-Item -LiteralPath $norm -Force
  if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
    $mvExe = Join-Path $env:WINDIR 'System32\mountvol.exe'
    $targetGuid = ((& $mvExe $norm /L 2>$null) | Out-String).Trim()
    if ($targetGuid -match '^\\\\\?\\Volume\{[0-9a-fA-F-]+\}\\?$') {
      $normGuid = $targetGuid.TrimEnd('\') + '\'
      $activeVol = @(Get-Volume -ErrorAction SilentlyContinue | Where-Object {
        $_.UniqueId -and ($_.UniqueId.TrimEnd('\') + '\').Equals($normGuid, [StringComparison]::OrdinalIgnoreCase)
      })
      if ($activeVol.Count -eq 0) {
        & $mvExe $norm /D 2>$null | Out-Null
      } else {
        throw "MountDir is already occupied by an active volume ($normGuid)"
      }
    } else {
      & $mvExe $norm /D 2>$null | Out-Null
    }
    $item = Get-Item -LiteralPath $norm -Force
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
      throw "MountDir is already a reparse point or occupied: $norm"
    }
  }
  if (@(Get-ChildItem -LiteralPath $norm -Force).Count -gt 0) {
    throw "MountDir must be empty: $norm"
  }
}

function Detach-OverwatchVHDX {
  param(
    [string]$VhdPath,
    [string]$MountDir,
    [string]$ExpectedLabel,
    [string]$DiskPartScript
  )
  if (-not (Test-Path -LiteralPath $VhdPath -PathType Leaf)) { return }
  $normMount = $MountDir.TrimEnd('\')
  $detached = $false
  try {
    $img = Get-DiskImage -ImagePath $VhdPath -ErrorAction Stop
    if (-not $img.Attached) { return }
    foreach ($d in @($img | Get-Disk -ErrorAction SilentlyContinue)) {
      foreach ($p in @(Get-Partition -DiskNumber $d.Number -ErrorAction SilentlyContinue)) {
        $vol = $p | Get-Volume -ErrorAction SilentlyContinue
        if ($vol -and $vol.FileSystemLabel -eq $ExpectedLabel) {
          foreach ($ap in @($p.AccessPaths)) {
            if ($ap -and $ap.TrimEnd('\').Equals($normMount, [StringComparison]::OrdinalIgnoreCase)) {
              Remove-PartitionAccessPath -InputObject $p -AccessPath $ap -ErrorAction SilentlyContinue
            }
          }
        }
      }
    }
    Dismount-DiskImage -ImagePath $VhdPath -ErrorAction Stop | Out-Null
    $detached = $true
  } catch {}

  if (-not $detached) {
    try {
      @(
        ('select vdisk file="' + $VhdPath + '"'),
        'detach vdisk',
        'exit'
      ) | Set-Content -LiteralPath $DiskPartScript -Encoding ASCII
      & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $DiskPartScript | Out-Null
    } finally {
      if (Test-Path -LiteralPath $DiskPartScript) {
        Remove-Item -LiteralPath $DiskPartScript -Force -ErrorAction SilentlyContinue
      }
    }
  }
}

try {
  $mode = Resolve-StorageMode
  $hostDrive=[IO.DriveInfo]::new([IO.Path]::GetPathRoot($mountDir))
  if($hostDrive.DriveFormat -ne 'NTFS'){throw "MountDir host volume must be NTFS (got $($hostDrive.DriveFormat))"}
  $dpFile = Join-Path $env:TEMP ("ow-mount-dp-" + [Guid]::NewGuid().ToString('N') + ".txt")

  if($mode -eq 'diff'){
    if(!(Test-Path -LiteralPath $baseVhd -PathType Leaf)){throw 'Overwatch Base VHDX not found'}
    $resolvedTarget = $Target
    if([string]::IsNullOrWhiteSpace($resolvedTarget)){
      if((Test-Path -LiteralPath $cnVhd -PathType Leaf) -and (Test-Path -LiteralPath $globalVhd -PathType Leaf)){
        $resolvedTarget = 'CN'
      }else{
        $resolvedTarget = 'Base'
      }
    }
    $targetVhd = switch($resolvedTarget){
      'CN'     { $cnVhd }
      'Global' { $globalVhd }
      'Base'   { $baseVhd }
    }
    if(!(Test-Path -LiteralPath $targetVhd -PathType Leaf)){throw "Target VHDX not found: $targetVhd"}
    $isChild = ($resolvedTarget -in @('CN','Global'))
    if(!$isChild -and ((Test-Path -LiteralPath $cnVhd -PathType Leaf) -or (Test-Path -LiteralPath $globalVhd -PathType Leaf))){
      throw 'Refusing to mount read-only parent Base VHDX while differencing children exist'
    }

    foreach($other in @($cnVhd,$globalVhd,$baseVhd)){
      if($other.Equals($targetVhd,[StringComparison]::OrdinalIgnoreCase)){continue}
      Detach-OverwatchVHDX -VhdPath $other -MountDir $mountDir -ExpectedLabel $label -DiskPartScript $dpFile
    }
    if($isChild){
      $bItem=Get-Item -LiteralPath $baseVhd -Force
      if(!$bItem.IsReadOnly){$bItem.IsReadOnly=$true}
    }
    $disk = Attach-OverwatchVHDX -VhdPath $targetVhd -ExpectedFS 'NTFS' -ExpectedLabel $label -ExpectedCapacity $capacity -DiskPartScript $dpFile
    $parts=@(Get-Partition -DiskNumber $disk.Number|Where-Object{ $vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol.FileSystem -eq 'NTFS' -and $vol.FileSystemLabel -eq $label})
    if($parts.Count -ne 1){throw 'Could not locate Overwatch NTFS partition'}
    $part=$parts[0]
    if($part.DriveLetter){
      Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
      $part=Get-Partition -DiskNumber $disk.Number -PartitionNumber $part.PartitionNumber
    }
    $hasMount=$false
    foreach($ap in @($part.AccessPaths)){
      if($ap -and $ap.TrimEnd('\').Equals($mountDir,[StringComparison]::OrdinalIgnoreCase)){$hasMount=$true;break}
    }
    if(!$hasMount){
      Clear-DanglingMountPoint -MountDir $mountDir
      Add-PartitionAccessPath -InputObject $part -AccessPath $mountDir
    }
    AssertVolume
    exit 0
  }

  # ReFS mode
  if(!(Test-Path -LiteralPath $vhd -PathType Leaf)){throw 'Overwatch VHDX not found'}
  if(Test-ReFSMounted){exit 0}

  $disk = Attach-OverwatchVHDX -VhdPath $vhd -ExpectedFS 'ReFS' -ExpectedLabel $label -ExpectedCapacity $capacity -DiskPartScript $dpFile
  $parts=@(Get-Partition -DiskNumber $disk.Number|Where-Object{ $vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol.FileSystem -eq 'ReFS' -and $vol.FileSystemLabel -eq $label})
  if($parts.Count -ne 1){throw 'Could not locate Overwatch ReFS partition'}
  $part=$parts[0]
  if($part.DriveLetter){
    Remove-PartitionAccessPath -InputObject $part -AccessPath ($part.DriveLetter + ':\')
    $part=Get-Partition -DiskNumber $disk.Number -PartitionNumber $part.PartitionNumber
  }
  $hasMount=$false
  foreach($ap in @($part.AccessPaths)){
    if($ap -and $ap.TrimEnd('\').Equals($mountDir,[StringComparison]::OrdinalIgnoreCase)){
      $hasMount=$true
      break
    }
  }
  if(!$hasMount){
    Clear-DanglingMountPoint -MountDir $mountDir
    Add-PartitionAccessPath -InputObject $part -AccessPath $mountDir
  }
  AssertVolume
  exit 0
}catch{Write-Host $_.Exception.Message;exit 1}
