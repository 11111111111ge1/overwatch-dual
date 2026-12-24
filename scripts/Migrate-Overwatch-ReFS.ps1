$ErrorActionPreference='Stop'
$log=Join-Path $PSScriptRoot 'migration.log'
$cn='C:\Program Files (x86)\Overwatch'
$gl=Join-Path $PSScriptRoot 'Overwatch'
$rc='R:\Overwatch-CN'
$rg='R:\Overwatch-Global'
function Log($s){ Add-Content -LiteralPath $log -Encoding UTF8 -Value ("{0:yyyy-MM-dd HH:mm:ss} {1}" -f (Get-Date),$s) }
function Free(){[IO.DriveInfo]::new('R:\').AvailableFreeSpace}
function AssertVolume {
  $d=[IO.DriveInfo]::new('R:\')
  if($d.DriveFormat -ne 'ReFS' -or $d.VolumeLabel -ne 'Overwatch-ReFS'){throw 'Unexpected R: volume'}
}
function CheckBranch($base,$expected) {
  $f=Get-Content -LiteralPath (Join-Path $base '.build.info')
  if($f[1].Split('|')[0] -ne $expected){throw "Unexpected version branch: $base"}
}
function CopyTree($src,$dst,$mode){
  AssertVolume
  if((Get-Item -LiteralPath $src).FullName -ne $src){throw 'Unexpected source'}
  if((Get-Item -LiteralPath $dst).FullName -ne $dst){throw 'Unexpected destination'}
  if($dst -notin @($rc,$rg)){throw 'Unexpected destination'}
  if((Get-Item -LiteralPath $dst).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Destination is a reparse point'}
  if($mode -eq '/MIR' -and ($dst -ne $rg -or $src -ne $gl)){throw 'Unsafe mirror target'}
  & robocopy.exe $src $dst $mode /COPY:DAT /DCOPY:DAT /R:1 /W:2 /XJ /NP /NFL /NDL /NJH /NJS | Out-Null
  $code=$LASTEXITCODE
  if($code -ge 8){throw "Robocopy error $code"}
  Log "Copy $src -> $dst exit=$code"
}
function Verify($src,$dst){
  $files=@(Get-ChildItem -LiteralPath $src -Recurse -File -Force)
  $out=@(Get-ChildItem -LiteralPath $dst -Recurse -File -Force)
  if($files.Count -ne $out.Count){throw "File count mismatch $src $($files.Count) vs $($out.Count)"}
  $n=0
  foreach($f in $files){
    $rel=$f.FullName.Substring($src.Length+1)
    $g=Join-Path $dst $rel
    if(!(Test-Path -LiteralPath $g -PathType Leaf)){throw "Missing file $rel"}
    $h=(Get-FileHash -LiteralPath $f.FullName -Algorithm SHA256).Hash
    $h2=(Get-FileHash -LiteralPath $g -Algorithm SHA256).Hash
    if($h -ne $h2){
      if((Get-Item -LiteralPath $g).FullName -ne $g -or !$g.StartsWith($dst+'\',[StringComparison]::OrdinalIgnoreCase)){throw 'Unexpected correction path'}
      Copy-Item -LiteralPath $f.FullName -Destination $g -Force
      if((Get-FileHash -LiteralPath $g -Algorithm SHA256).Hash -ne $h){throw "Hash mismatch $rel"}
      Log "Corrected content mismatch $dst : $rel"
    }
    $n++
    if(($n%100) -eq 0){Log "Verified $n/$($files.Count) $dst"}
  }
  Log "SHA256 verified $n files $dst"
}
try{
  AssertVolume
  if(Test-Path -LiteralPath $log){throw 'Migration log already present'}
  Log 'BEGIN'
  if((Test-Path -LiteralPath $rc) -or (Test-Path -LiteralPath $rg)){throw 'Existing game folders, refusing modification'}
  CheckBranch $cn 'cn'
  CheckBranch $gl 'kr'
  if((Get-Process -Name 'Battle.net','Agent','Overwatch' -ErrorAction SilentlyContinue)){throw 'Game or launcher still running'}
  $before=Free
  New-Item -ItemType Directory -Path $rc,$rg|Out-Null
  Log 'Copying China installation'
  CopyTree $cn $rc '/E'
  $afterCN=Free
  Log "CN physical delta GiB=$([math]::Round(($before-$afterCN)/1GB,3))"
  Log 'Cloning China files to Global folder'
  CopyTree $rc $rg '/E'
  $afterClone=Free
  Log "Clone physical delta GiB=$([math]::Round(($afterCN-$afterClone)/1GB,3))"
  Log 'Overlay exact International installation onto fresh clone'
  CopyTree $gl $rg '/MIR'
  CheckBranch $rc 'cn'
  CheckBranch $rg 'kr'
  Log "Global delta GiB=$([math]::Round(($afterCN-(Free))/1GB,3))"
  Log 'Full SHA256 verification China'
  Verify $cn $rc
  Log 'Full SHA256 verification Global'
  Verify $gl $rg
  Log "Final incremental physical GiB=$([math]::Round(($before-(Free))/1GB,3))"
  Log 'SUCCESS'
}catch{Log ('ERROR: '+$_.Exception.Message);exit 1}
