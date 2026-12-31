$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'Get-Settings.ps1')
$log=Join-Path $root 'migration.log'
$cn=$cfg.CNSource
$gl=$cfg.GlobalSource
$rc=$cnFolder
$rg=$globalFolder
$mode=Resolve-StorageMode
function Log($s){ Add-Content -LiteralPath $log -Encoding UTF8 -Value ("{0:yyyy-MM-dd HH:mm:ss} {1}" -f (Get-Date),$s) }
function Free(){ (Get-MountedVolume).FreeSpace }
function CheckBranch($base,$expected) {
  $b = GameBranch $base
  if($b -ne $expected){throw "Unexpected version branch: $base (got $b, expected $expected)"}
}
function CopyTree($src,$dst,$copyMode){
  AssertVolume
  if((Get-Item -LiteralPath $src).FullName -ne $src){throw 'Unexpected source'}
  if((Get-Item -LiteralPath $dst).FullName -ne $dst){throw 'Unexpected destination'}
  if($dst -notin @($active,$rc,$rg)){throw 'Unexpected destination'}
  if((Get-Item -LiteralPath $dst).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Destination is a reparse point'}
  if($copyMode -eq '/MIR' -and ($dst -ne $rg -or $src -ne $gl)){throw 'Unsafe mirror target'}
  & robocopy.exe $src $dst $copyMode /COPY:DAT /DCOPY:DAT /R:1 /W:2 /XJ /NP /NFL /NDL /NJH /NJS | Out-Null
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
function OverlayDiff($src,$dst){
  $files=@(Get-ChildItem -LiteralPath $src -Recurse -File -Force)
  $srcSet=[System.Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
  $copied=0;$skipped=0;$deleted=0;$n=0
  foreach($f in $files){
    $rel=$f.FullName.Substring($src.Length+1)
    [void]$srcSet.Add($rel)
    $g=Join-Path $dst $rel
    $needCopy=$true
    if(Test-Path -LiteralPath $g -PathType Leaf){
      $gi=Get-Item -LiteralPath $g -Force
      if($gi.Length -eq $f.Length){
        $h1=(Get-FileHash -LiteralPath $f.FullName -Algorithm SHA256).Hash
        $h2=(Get-FileHash -LiteralPath $g -Algorithm SHA256).Hash
        if($h1 -eq $h2){ $needCopy=$false; $skipped++ }
      }
    }
    if($needCopy){
      $parentDir=Split-Path -Parent $g
      if(!(Test-Path -LiteralPath $parentDir -PathType Container)){New-Item -ItemType Directory -Path $parentDir -Force | Out-Null}
      if(Test-Path -LiteralPath $g -PathType Leaf){(Get-Item -LiteralPath $g -Force).IsReadOnly=$false}
      Copy-Item -LiteralPath $f.FullName -Destination $g -Force
      $h1=(Get-FileHash -LiteralPath $f.FullName -Algorithm SHA256).Hash
      $h2=(Get-FileHash -LiteralPath $g -Algorithm SHA256).Hash
      if($h1 -ne $h2){throw "Diff overlay hash mismatch: $rel"}
      $copied++
    }
    $n++
    if(($n%100) -eq 0){Log "Diff overlay $n/$($files.Count) (skipped=$skipped copied=$copied)"}
  }
  foreach($g in @(Get-ChildItem -LiteralPath $dst -Recurse -File -Force)){
    $rel=$g.FullName.Substring($dst.Length+1)
    if(!$srcSet.Contains($rel)){
      $g.IsReadOnly=$false
      Remove-Item -LiteralPath $g.FullName -Force
      $deleted++
    }
  }
  Log "Diff overlay complete: copied=$copied skipped=$skipped deleted=$deleted"
}

try{
  AssertVolume
  if(Test-Path -LiteralPath $log){throw 'Migration log already present'}
  Log "BEGIN (mode=$mode)"
  if((Test-Path -LiteralPath $active) -or (Test-Path -LiteralPath $rc) -or (Test-Path -LiteralPath $rg)){throw 'Existing game folders, refusing modification'}
  CheckBranch $cn $cfg.CNBranch
  CheckBranch $gl $cfg.GlobalBranch
  AssertIdle

  if($mode -eq 'diff'){
    if((Test-Path -LiteralPath $cnVhd) -or (Test-Path -LiteralPath $globalVhd)){throw 'Differencing child VHDX already exists'}
    New-Item -ItemType Directory -Path $active | Out-Null
    Log 'Copying China installation into Base VHDX'
    CopyTree $cn $active '/E'
    Verify $cn $active
    CheckBranch $active $cfg.CNBranch

    Log 'Sealing Base VHDX read-only and creating CN/Global differencing VHDXs (requires admin)'
    $bImg=Get-DiskImage -ImagePath $baseVhd
    if($bImg.Attached){
      foreach($d in @($bImg|Get-Disk)){
        foreach($p in @(Get-Partition -DiskNumber $d.Number)){
          foreach($ap in @($p.AccessPaths)){
            if($ap -and $ap.TrimEnd('\').Equals($mountDir,[StringComparison]::OrdinalIgnoreCase)){
              Remove-PartitionAccessPath -InputObject $p -AccessPath $ap
            }
          }
        }
      }
      Dismount-DiskImage -ImagePath $baseVhd | Out-Null
    }
    (Get-Item -LiteralPath $baseVhd -Force).IsReadOnly=$true
    $dp=Join-Path $root 'create-diff-diskpart.txt'
    @(
      "create vdisk file=`"$cnVhd`" parent=`"$baseVhd`"",
      "create vdisk file=`"$globalVhd`" parent=`"$baseVhd`"",
      'exit'
    ) | Set-Content -LiteralPath $dp -Encoding ASCII
    try {
      & (Join-Path $env:WINDIR 'System32\diskpart.exe') /s $dp
      if($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $cnVhd) -or !(Test-Path -LiteralPath $globalVhd)){throw 'Differencing VHDX creation failed'}
    } finally {
      if(Test-Path -LiteralPath $dp){Remove-Item -LiteralPath $dp -Force -ErrorAction SilentlyContinue}
    }

    & (Join-Path $PSScriptRoot 'Mount-OverwatchDrive.ps1') -Target Global
    AssertVolume
    Log 'Smart content-aware Global overlay onto Global differencing VHDX'
    OverlayDiff $gl $active
    CheckBranch $active $cfg.GlobalBranch
    @{ cnBranch=$cfg.CNBranch; globalBranch=$cfg.GlobalBranch; migratedAt=(Get-Date).ToUniversalTime().ToString('o') } |
      ConvertTo-Json | Set-Content -LiteralPath $diffStatePath -Encoding UTF8
    Log 'SUCCESS (Differencing VHDX)'
  } else {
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
    CheckBranch $rc $cfg.CNBranch
    CheckBranch $rg $cfg.GlobalBranch
    Log "Global delta GiB=$([math]::Round(($afterCN-(Free))/1GB,3))"
    Log 'Full SHA256 verification China'
    Verify $cn $rc
    Log 'Full SHA256 verification Global'
    Verify $gl $rg
    Log "Final incremental physical GiB=$([math]::Round(($before-(Free))/1GB,3))"
    Log 'SUCCESS (ReFS)'
  }
}catch{Log ('ERROR: '+$_.Exception.Message);exit 1}
