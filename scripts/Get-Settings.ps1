$ErrorActionPreference='Stop'
$cfgPath=Join-Path $PSScriptRoot 'settings.psd1'
if(!(Test-Path -LiteralPath $cfgPath -PathType Leaf)){throw 'Create settings.psd1 from settings.example.psd1 first.'}
$cfg=Import-PowerShellDataFile -LiteralPath $cfgPath
if($cfg.DriveLetter -cnotmatch '^[D-Z]$' -or $cfg.VolumeLabel -notmatch '^[A-Za-z0-9-]{1,32}$'){throw 'Invalid drive or label'}
if($cfg.CapacityGiB -isnot [int] -or $cfg.CapacityGiB -lt 100 -or $cfg.CapacityGiB -gt 2048){throw 'CapacityGiB must be an integer from 100 to 2048'}
foreach($k in @('CNBranch','GlobalBranch','CNRegion','GlobalRegion')){if($cfg[$k] -notmatch '^[A-Za-z0-9_-]{2,12}$'){throw "Invalid setting: $k"}}
if($cfg.CNBranch -eq $cfg.GlobalBranch){throw 'Branches must differ'}
foreach($k in @('CNSource','GlobalSource','Launcher')){
    $s=[string]$cfg[$k]
    if($s -notmatch '^[A-Za-z]:\\' -or $s -match '[\r\n"]' -or [IO.Path]::GetFullPath($s) -ne $s -or [IO.Path]::GetPathRoot($s) -eq $s){throw "Not a full safe path: $k"}
}
# Optional account switch & local snapshot settings (backward-compatible defaults)
$enableAccountSwitch = if($cfg.ContainsKey('EnableAccountSwitch')){[bool]$cfg.EnableAccountSwitch}else{$false}
$enableAuthSnapshot  = if($cfg.ContainsKey('EnableAuthSnapshot')){[bool]$cfg.EnableAuthSnapshot}else{$false}
$autoCloseBattleNet  = if($cfg.ContainsKey('AutoCloseBattleNet')){[bool]$cfg.AutoCloseBattleNet}else{$false}
$cnAccount     = if($cfg.ContainsKey('CNAccount') -and $null -ne $cfg.CNAccount){([string]$cfg.CNAccount).Trim()}else{''}
$globalAccount = if($cfg.ContainsKey('GlobalAccount') -and $null -ne $cfg.GlobalAccount){([string]$cfg.GlobalAccount).Trim()}else{''}
$cnLanguage     = if($cfg.ContainsKey('CNLanguage') -and $null -ne $cfg.CNLanguage){([string]$cfg.CNLanguage).Trim()}else{''}
$globalLanguage = if($cfg.ContainsKey('GlobalLanguage') -and $null -ne $cfg.GlobalLanguage){([string]$cfg.GlobalLanguage).Trim()}else{''}
foreach($a in @($cnAccount,$globalAccount)){
    if($a.Length -gt 0 -and ($a -match '[\r\n",]' -or $a.Length -gt 128)){throw 'Invalid account identifier in settings.psd1'}
}
foreach($lang in @($cnLanguage,$globalLanguage)){
    if($lang.Length -gt 0 -and $lang -notmatch '^[A-Za-z]{2,4}[A-Za-z0-9_-]{0,8}$'){throw "Invalid language code: $lang"}
}
$bnetConfigPath = if($cfg.ContainsKey('BattleNetConfigPath') -and ![string]::IsNullOrWhiteSpace([string]$cfg.BattleNetConfigPath)){
    $p = ([string]$cfg.BattleNetConfigPath).Trim()
    if($p -notmatch '^[A-Za-z]:\\' -or $p -match '[\r\n"]' -or [IO.Path]::GetFullPath($p) -ne $p){throw 'Invalid BattleNetConfigPath'}
    $p
}else{
    Join-Path $env:APPDATA 'Battle.net\Battle.net.config'
}
$snapshotRoot = if($cfg.ContainsKey('SnapshotRoot') -and ![string]::IsNullOrWhiteSpace([string]$cfg.SnapshotRoot)){
    $p = ([string]$cfg.SnapshotRoot).Trim()
    if($p -notmatch '^[A-Za-z]:\\' -or $p -match '[\r\n"]' -or [IO.Path]::GetFullPath($p) -ne $p){throw 'Invalid SnapshotRoot'}
    $p
}else{
    Join-Path $env:LOCALAPPDATA 'OverwatchDualRefs\Snapshots'
}
$root=$PSScriptRoot
if($root -notmatch '^[A-Za-z]:\\' -or $root -match '[\r\n"]'){throw 'Invalid runtime folder'}
$letter=$cfg.DriveLetter
$drive=$letter+':\'
$label=$cfg.VolumeLabel
$capacity=[long]$cfg.CapacityGiB * 1GB
$vhd=Join-Path $root 'Overwatch-ReFS.vhdx'
$active=Join-Path $drive 'Overwatch'
$cnFolder=Join-Path $drive 'Overwatch-CN'
$globalFolder=Join-Path $drive 'Overwatch-Global'
function AssertVolume {
    $d=[IO.DriveInfo]::new($drive)
    if(!$d.IsReady -or $d.DriveFormat -ne 'ReFS' -or $d.VolumeLabel -ne $label){throw 'Wrong ReFS volume'}
}
function AssertIdle {
    if(@(Get-Process -Name 'Battle.net','Battle.net Launcher','Agent','Overwatch' -ErrorAction SilentlyContinue).Count){throw 'Close Overwatch, Battle.net and Agent first.'}
}
function GameBranch([string]$p){
    if(!(Test-Path -LiteralPath $p -PathType Container)){return $null}
    $i=Get-Item -LiteralPath $p
    if($i.FullName -ne $p -or ($i.Attributes -band [IO.FileAttributes]::ReparsePoint)){throw "Unsafe game directory: $p"}
    $rows=@(Get-Content -LiteralPath (Join-Path $p '.build.info')|Select-Object -Skip 1|Where-Object{($_.Split('|'))[1] -eq '1'})
    if($rows.Count -ne 1){throw "Cannot verify active branch: $p"}
    $rows[0].Split('|')[0]
}
