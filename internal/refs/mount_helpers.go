package refs

// psMountHelpers provides shared PowerShell helper functions embedded into elevated mount/dismount scripts:
//   - Attach-OverwatchVHDX: tries Get-DiskImage/Mount-DiskImage first; if StorageWMI rejects a dirty VHDX
//     after an abnormal shutdown (Kernel-Power 41 -> 0xC0000022 / 0x80070005), automatically falls back to
//     diskpart (select vdisk + attach vdisk) to replay the dirty transaction log in read-write mode.
//   - Clear-DanglingMountPoint: refuses occupied or unresolved mount points.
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

  if ($dpExit -ne 0) { throw "DiskPart attach failed ($dpExit): $wmiErr" }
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

    # Never substitute another disk with a similar label or capacity.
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
    # /L is diagnostic only. An unavailable GUID is not proof of ownership.
    throw "Mount folder is a reparse point ($targetGuid). Verify the existing mount before retrying."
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
  try {
    $img = Get-DiskImage -ImagePath $VhdPath -ErrorAction Stop
  } catch {
    # A dirty image may be inaccessible to StorageWMI. DiskPart still targets
    # the exact file; success must be independently confirmed before deletion.
    try {
      @(('select vdisk file="' + $VhdPath + '"'),'detach vdisk','exit') |
        Set-Content -LiteralPath $DiskPartScript -Encoding ASCII
      & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $DiskPartScript | Out-Null
      if ($LASTEXITCODE -ne 0) { throw "DiskPart could not detach $VhdPath" }
    } finally {
      Remove-Item -LiteralPath $DiskPartScript -Force -ErrorAction SilentlyContinue
    }
    $img = Get-DiskImage -ImagePath $VhdPath -ErrorAction Stop
  }
  if ($null -eq $img) { throw 'Unable to verify disk image' }
  if (-not $img.Attached) { return }
  $disks = @($img | Get-Disk -ErrorAction Stop)
  if ($disks.Count -ne 1 -or $disks[0].IsBoot -or $disks[0].IsSystem -or
      $disks[0].BusType -notin @('File Backed Virtual','Virtual')) { throw 'Unexpected virtual disk' }
  foreach ($p in @(Get-Partition -DiskNumber $disks[0].Number -ErrorAction Stop)) {
    foreach ($ap in @($p.AccessPaths)) {
      if ($ap -and $ap.TrimEnd('\').Equals($normMount,[StringComparison]::OrdinalIgnoreCase)) {
        $vol = $p | Get-Volume -ErrorAction Stop
        if (!$vol -or $vol.FileSystemLabel -ne $ExpectedLabel) {throw 'Mounted volume label mismatch'}
        Remove-PartitionAccessPath -InputObject $p -AccessPath $ap -ErrorAction Stop
      }
    }
  }
  Dismount-DiskImage -ImagePath $VhdPath -ErrorAction Stop | Out-Null
  $check = Get-DiskImage -ImagePath $VhdPath -ErrorAction Stop
  if (!$check -or $check.Attached) { throw "Unable to verify detach of $VhdPath" }
}
`
