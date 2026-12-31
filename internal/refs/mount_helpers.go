package refs

// psMountHelpers provides shared PowerShell helper functions embedded into elevated mount/dismount scripts:
//   - Attach-OverwatchVHDX: tries Get-DiskImage/Mount-DiskImage first; if StorageWMI rejects a dirty VHDX
//     after an abnormal shutdown (Kernel-Power 41 -> 0xC0000022 / 0x80070005), automatically falls back to
//     diskpart (select vdisk + attach vdisk) to replay the dirty transaction log in read-write mode.
//   - Clear-DanglingMountPoint: safely removes stale/dangling NTFS volume mount points left behind after an
//     abnormal shutdown via mountvol /D without touching active volumes or user symlinks.
//   - Detach-OverwatchVHDX: removes mount access paths and detaches a VHDX with diskpart fallback.
const psMountHelpers = `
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
      throw 'Unexpected VHD disk'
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

    # Secondary correlation: find unique virtual disk matching expected size, FS, and label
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
        throw "Mount folder is already occupied by an active volume ($normGuid)"
      }
    } else {
      # Broken/unresolvable volume mount point (attempt mountvol /D; does nothing on ordinary symlinks)
      & $mvExe $norm /D 2>$null | Out-Null
    }
    $item = Get-Item -LiteralPath $norm -Force
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
      throw 'Mount folder is already a reparse point or occupied by another volume'
    }
  }
  if (@(Get-ChildItem -LiteralPath $norm -Force).Count -gt 0) {
    throw 'Mount folder must be empty before mounting VHDX'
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
`
