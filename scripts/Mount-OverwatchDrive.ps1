$ErrorActionPreference='Stop'
try {
  $p=Join-Path $PSScriptRoot 'Overwatch-ReFS.vhdx'
  if(!(Test-Path -LiteralPath $p -PathType Leaf)){throw 'Overwatch VHDX not found'}
  $r=Get-Volume -DriveLetter R -ErrorAction SilentlyContinue
  if($r){if($r.FileSystem -eq 'ReFS' -and $r.FileSystemLabel -eq 'Overwatch-ReFS'){exit 0};throw 'R: is occupied by another volume'}
  $img=Get-DiskImage -ImagePath $p
  if(!$img.Attached){$img=Mount-DiskImage -ImagePath $p -StorageType VHDX -PassThru}
  $disks=@($img|Get-Disk)
  if($disks.Count -ne 1){throw 'Wrong disk association'}
  $disk=$disks[0]
  if($disk.IsBoot -or $disk.IsSystem -or $disk.BusType -notin @('File Backed Virtual','Virtual') -or $disk.Size -ne 200GB){throw 'Wrong virtual disk'}
  $parts=@(Get-Partition -DiskNumber $disk.Number|Where-Object{ $vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol.FileSystem -eq 'ReFS' -and $vol.FileSystemLabel -eq 'Overwatch-ReFS'})
  if($parts.Count -ne 1){throw 'Could not locate Overwatch ReFS partition'}
  if($parts[0].DriveLetter -ne 'R'){
    if(Get-Volume -DriveLetter R -ErrorAction SilentlyContinue){throw 'R: in use'}
    Set-Partition -InputObject $parts[0] -NewDriveLetter R
  }
  $r=Get-Volume -DriveLetter R
  if($r.FileSystem -ne 'ReFS' -or $r.FileSystemLabel -ne 'Overwatch-ReFS'){throw 'Mount did not produce expected R:'}
  exit 0
}catch{Write-Host $_.Exception.Message;exit 1}
