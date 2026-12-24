$ErrorActionPreference = 'Stop'
$dir = $PSScriptRoot
$vhd = Join-Path $dir 'Overwatch-ReFS.vhdx'
$log = Join-Path $dir 'create-refs.log'
$dp = Join-Path $dir 'create-refs-diskpart.txt'
Start-Transcript -Path $log -Force
try {
    if ((Get-Item -LiteralPath $dir).FullName -ne $dir) { throw 'Wrong workspace' }
    if (Test-Path -LiteralPath $vhd) { throw 'VHD already exists - not modifying it' }
    if (Get-Volume -DriveLetter R -ErrorAction SilentlyContinue) { throw 'R: already exists' }
    if (Test-Path 'R:\') { throw 'R: already exists' }
    if ((Get-PSDrive C).Free -lt 110GB) { throw 'Insufficient disk capacity' }
    @("create vdisk file=`"$vhd`" maximum=204800 type=expandable","exit") | Set-Content -LiteralPath $dp -Encoding ASCII
    & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
    if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $vhd)) { throw 'VHDX creation failed' }
    $img = Mount-DiskImage -ImagePath $vhd -StorageType VHDX -NoDriveLetter -PassThru
    $disks = @($img | Get-Disk)
    if ($disks.Count -ne 1) { throw 'Virtual disk association not unique' }
    $disk = $disks[0]
    $disk | Format-List Number,BusType,Size,PartitionStyle,IsBoot,IsSystem
    if ($disk.IsBoot -or $disk.IsSystem -or $disk.PartitionStyle -ne 'RAW' -or $disk.Size -ne 200GB -or $disk.BusType -notin @('File Backed Virtual','Virtual')) { throw 'Not the expected new empty 200GiB virtual disk; stopping' }
    Initialize-Disk -InputObject $disk -PartitionStyle GPT -Confirm:$false
    $disk = (Get-DiskImage -ImagePath $vhd | Get-Disk)
    if ($disk.IsBoot -or $disk.IsSystem -or $disk.PartitionStyle -ne 'GPT' -or $disk.Size -ne 200GB -or $disk.BusType -notin @('File Backed Virtual','Virtual')) { throw 'Virtual disk verification failed after initialization' }
    $partition = New-Partition -DiskNumber $disk.Number -UseMaximumSize -DriveLetter R
    if ($partition.DiskNumber -ne $disk.Number -or $partition.DriveLetter -ne 'R') { throw 'Partition identity mismatch' }
    Format-Volume -Partition $partition -FileSystem ReFS -NewFileSystemLabel 'Overwatch-ReFS' -AllocationUnitSize 4096 -DevDrive -Confirm:$false
    Get-Volume -DriveLetter R | Format-List DriveLetter,FileSystem,FileSystemLabel,Size,SizeRemaining
    'SUCCESS'
} catch {
    Write-Host ('ERROR: ' + $_.Exception.Message)
    exit 1
} finally { Stop-Transcript }

