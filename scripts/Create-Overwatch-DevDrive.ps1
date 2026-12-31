$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Get-Settings.ps1')
$log = Join-Path $root 'create-vhdx.log'
$dp = Join-Path $root 'create-vhd-diskpart.txt'
Start-Transcript -Path $log -Force

function New-FormattedVHDX([string]$targetVhd, [string]$fs, [bool]$devDrive) {
    @("create vdisk file=`"$targetVhd`" maximum=$($capacity/1MB) type=expandable",'exit') | Set-Content -LiteralPath $dp -Encoding ASCII
    try {
        & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
        if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $targetVhd)) { throw 'VHDX creation failed' }
    } finally {
        if (Test-Path -LiteralPath $dp) { Remove-Item -LiteralPath $dp -Force -ErrorAction SilentlyContinue }
    }
    $img = Mount-DiskImage -ImagePath $targetVhd -StorageType VHDX -NoDriveLetter -PassThru
    $disks = @($img | Get-Disk)
    if ($disks.Count -ne 1) { throw 'Virtual disk association not unique' }
    $disk = $disks[0]
    $disk | Format-List Number,BusType,Size,PartitionStyle,IsBoot,IsSystem
    if ($disk.IsBoot -or $disk.IsSystem -or $disk.PartitionStyle -ne 'RAW' -or $disk.Size -ne $capacity -or $disk.BusType -notin @('File Backed Virtual','Virtual')) {
        throw 'Not the expected new empty virtual disk; stopping'
    }
    Initialize-Disk -InputObject $disk -PartitionStyle GPT -Confirm:$false
    $disk = (Get-DiskImage -ImagePath $targetVhd | Get-Disk)
    if ($disk.IsBoot -or $disk.IsSystem -or $disk.PartitionStyle -ne 'GPT' -or $disk.Size -ne $capacity) {
        throw 'Virtual disk verification failed after initialization'
    }
    $partition = New-Partition -DiskNumber $disk.Number -UseMaximumSize
    if ($devDrive) {
        Format-Volume -Partition $partition -FileSystem ReFS -NewFileSystemLabel $label -AllocationUnitSize 4096 -DevDrive -Confirm:$false | Out-Null
    } else {
        Format-Volume -Partition $partition -FileSystem $fs -NewFileSystemLabel $label -Confirm:$false | Out-Null
    }
    $partition = Get-Partition -DiskNumber $disk.Number -PartitionNumber $partition.PartitionNumber
    if ($partition.DriveLetter) {
        Remove-PartitionAccessPath -InputObject $partition -AccessPath ($partition.DriveLetter + ':\')
        $partition = Get-Partition -DiskNumber $disk.Number -PartitionNumber $partition.PartitionNumber
    }
    Add-PartitionAccessPath -InputObject $partition -AccessPath $mountDir
}

try {
    if ((Get-Item -LiteralPath $root).FullName -ne $root) { throw 'Wrong workspace' }
    foreach ($existing in @($vhd, $baseVhd, $cnVhd, $globalVhd)) {
        if (Test-Path -LiteralPath $existing) { throw "VHD already exists - not modifying it: $existing" }
    }

    $hostRoot = [IO.Path]::GetPathRoot($mountDir)
    $hostDrive = [IO.DriveInfo]::new($hostRoot)
    if ($hostDrive.DriveFormat -ne 'NTFS') { throw "MountDir host volume must be NTFS (got $($hostDrive.DriveFormat))" }
    $vhdxHostDrive = [IO.DriveInfo]::new([IO.Path]::GetPathRoot($root))
    if ($vhdxHostDrive.AvailableFreeSpace -lt 110GB) { throw 'Insufficient disk capacity' }

    if (Test-Path -LiteralPath $mountDir) {
        $mItem = Get-Item -LiteralPath $mountDir -Force
        if (!$mItem.PSIsContainer) { throw "MountDir exists and is not a folder: $mountDir" }
        if ($mItem.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "MountDir is already a reparse point: $mountDir" }
        if (@(Get-ChildItem -LiteralPath $mountDir -Force).Count -gt 0) { throw "MountDir must be empty: $mountDir" }
    } else {
        New-Item -ItemType Directory -Path $mountDir -Force | Out-Null
    }

    $hasDevDrive = (Get-Command Format-Volume).Parameters.ContainsKey('DevDrive')
    if ($storageModePref -eq 'diff') {
        Write-Host 'StorageMode=diff -> creating Differencing Base VHDX (NTFS)...'
        New-FormattedVHDX -targetVhd $baseVhd -fs 'NTFS' -devDrive $false
    } elseif ($storageModePref -eq 'refs') {
        if (!$hasDevDrive) { throw 'Windows lacks DevDrive support (set StorageMode=auto or diff to use Differencing VHDX)' }
        New-FormattedVHDX -targetVhd $vhd -fs 'ReFS' -devDrive $true
    } else {
        # auto: try ReFS Dev Drive first, fall back to Differencing Base VHDX (NTFS) if unsupported or failed
        $fallbackToDiff = $false
        if (!$hasDevDrive) {
            Write-Host 'Windows lacks DevDrive support -> falling back to Differencing Base VHDX (NTFS)...'
            $fallbackToDiff = $true
        } else {
            try {
                New-FormattedVHDX -targetVhd $vhd -fs 'ReFS' -devDrive $true
            } catch {
                Write-Host ('ReFS Dev Drive creation failed, falling back to Differencing Base VHDX (NTFS): ' + $_.Exception.Message)
                $fallbackToDiff = $true
                try {
                    if (Test-Path -LiteralPath $vhd -PathType Leaf) {
                        $img = Get-DiskImage -ImagePath $vhd -ErrorAction SilentlyContinue
                        if ($img -and $img.Attached) {
                            foreach ($d in @($img | Get-Disk -ErrorAction SilentlyContinue)) {
                                foreach ($p in @(Get-Partition -DiskNumber $d.Number -ErrorAction SilentlyContinue)) {
                                    foreach ($ap in @($p.AccessPaths)) {
                                        if ($ap -and $ap.TrimEnd('\').Equals($mountDir, [StringComparison]::OrdinalIgnoreCase)) {
                                            Remove-PartitionAccessPath -InputObject $p -AccessPath $ap -ErrorAction SilentlyContinue
                                        }
                                    }
                                }
                            }
                            Dismount-DiskImage -ImagePath $vhd -ErrorAction SilentlyContinue | Out-Null
                        }
                        Remove-Item -LiteralPath $vhd -Force -ErrorAction SilentlyContinue
                    }
                    if (Test-Path -LiteralPath $mountDir -PathType Container) {
                        $mi = Get-Item -LiteralPath $mountDir -Force -ErrorAction SilentlyContinue
                        if ($mi -and ($mi.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                            & (Join-Path $env:WINDIR 'System32\mountvol.exe') $mountDir /D 2>$null | Out-Null
                        }
                    }
                } catch {}
            }
        }
        if ($fallbackToDiff) {
            New-FormattedVHDX -targetVhd $baseVhd -fs 'NTFS' -devDrive $false
        }
    }

    AssertVolume
    Get-MountedVolume | Format-List Name,FileSystem,Label,Capacity,FreeSpace
    'SUCCESS'
} catch {
    Write-Host ('ERROR: ' + $_.Exception.Message)
    exit 1
} finally { Stop-Transcript }
