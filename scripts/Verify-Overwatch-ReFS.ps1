$ErrorActionPreference='Stop'
$log=Join-Path $PSScriptRoot 'verify-refs.log'
function Log($s){Add-Content -LiteralPath $log -Encoding UTF8 -Value ("{0:yyyy-MM-dd HH:mm:ss} {1}" -f (Get-Date),$s)}
function Hash([string]$p){$stream=[IO.File]::OpenRead($p);$sha=[Security.Cryptography.SHA256]::Create();try{[BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-','')}finally{$sha.Dispose();$stream.Dispose()}}
function Verify($src,$dst) {
  $f=@(Get-ChildItem -LiteralPath $src -Recurse -File -Force|Sort-Object Length -Descending)
  $o=@(Get-ChildItem -LiteralPath $dst -Recurse -File -Force)
  if($f.Count -ne $o.Count){throw "File count mismatch $src $($f.Count) vs $($o.Count)"}
  $n=0;$bytes=0L
  foreach($x in $f){
    $rel=$x.FullName.Substring($src.Length+1);$p=Join-Path $dst $rel
    if(!(Test-Path -LiteralPath $p -PathType Leaf)){throw "Missing $p"}
    $h=Hash $x.FullName;$h2=Hash $p
    if($h -ne $h2){throw "Content mismatch $p"}
    $n++;$bytes+=$x.Length
    if(($n%20) -eq 0){Log "$dst verified $n/$($f.Count) files; $([math]::Round($bytes/1GB,2)) GiB"}
  }
  Log "SHA256 verified $n files $dst $([math]::Round($bytes/1GB,2)) GiB"
}
try{
  Log 'BEGIN'
  $d=[IO.DriveInfo]::new('R:\')
  if($d.DriveFormat -ne 'ReFS' -or $d.VolumeLabel -ne 'Overwatch-ReFS'){throw 'Wrong R: volume'}
  Verify 'C:\Program Files (x86)\Overwatch' 'R:\Overwatch-CN'
  Verify (Join-Path $PSScriptRoot 'Overwatch') 'R:\Overwatch-Global'
  Log 'SUCCESS'
}catch{Log ('ERROR: '+$_.Exception.Message);exit 1}
