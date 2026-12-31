$ErrorActionPreference='Stop'
$cfgPath=Join-Path $PSScriptRoot 'settings.psd1'
if(!(Test-Path -LiteralPath $cfgPath -PathType Leaf)){throw 'Create settings.psd1 from settings.example.psd1 first.'}
$cfg=Import-PowerShellDataFile -LiteralPath $cfgPath
if($cfg.VolumeLabel -notmatch '^[A-Za-z0-9-]{1,32}$'){throw 'Invalid VolumeLabel'}
if($cfg.CapacityGiB -isnot [int] -or $cfg.CapacityGiB -lt 100 -or $cfg.CapacityGiB -gt 2048){throw 'CapacityGiB must be an integer from 100 to 2048'}
foreach($k in @('CNBranch','GlobalBranch','CNRegion','GlobalRegion')){if($cfg[$k] -notmatch '^[A-Za-z0-9_-]{2,12}$'){throw "Invalid setting: $k"}}
if($cfg.CNBranch -eq $cfg.GlobalBranch){throw 'Branches must differ'}
foreach($k in @('CNSource','GlobalSource','Launcher')){
    $s=[string]$cfg[$k]
    if($s -notmatch '^[A-Za-z]:\\' -or $s -match '[\r\n"]' -or [IO.Path]::GetFullPath($s) -ne $s -or [IO.Path]::GetPathRoot($s) -eq $s){throw "Not a full safe path: $k"}
}
$storageModePref = if($cfg.ContainsKey('StorageMode') -and ![string]::IsNullOrWhiteSpace([string]$cfg.StorageMode)){
    ([string]$cfg.StorageMode).Trim().ToLowerInvariant()
}else{'auto'}
if($storageModePref -notin @('auto','refs','diff')){throw "Invalid StorageMode (expected auto/refs/diff): $storageModePref"}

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
$mountDir = if($cfg.ContainsKey('MountDir') -and ![string]::IsNullOrWhiteSpace([string]$cfg.MountDir)){
    ([string]$cfg.MountDir).Trim().TrimEnd('\')
}else{
    Join-Path $root 'Mount'
}
if($mountDir -notmatch '^[A-Za-z]:\\' -or $mountDir -match '[\r\n"'']' -or [IO.Path]::GetPathRoot($mountDir).TrimEnd('\') -ieq $mountDir){
    throw "Invalid MountDir (must be a non-root folder path): $mountDir"
}
if($mountDir.Equals($root.TrimEnd('\'), [StringComparison]::OrdinalIgnoreCase)){
    throw 'MountDir must not equal runtime folder'
}
$mountRoot = $mountDir + '\'
$label=$cfg.VolumeLabel
$capacity=[long]$cfg.CapacityGiB * 1GB
$vhd=Join-Path $root 'Overwatch-ReFS.vhdx'
$baseVhd=Join-Path $root 'Overwatch-Base.vhdx'
$cnVhd=Join-Path $root 'Overwatch-CN.vhdx'
$globalVhd=Join-Path $root 'Overwatch-Global.vhdx'
$diffStatePath=Join-Path $root 'diff-state.json'
$active=Join-Path $mountDir 'Overwatch'
$cnFolder=Join-Path $mountDir 'Overwatch-CN'
$globalFolder=Join-Path $mountDir 'Overwatch-Global'
$sha = [Security.Cryptography.SHA256]::Create()
try {
    $hashBytes = $sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($mountDir.ToLowerInvariant()))
    $mutexKey = ([BitConverter]::ToString($hashBytes, 0, 6)).Replace('-','').ToLowerInvariant()
} finally { $sha.Dispose() }

function Get-DetectedStorageMode {
    if((Test-Path -LiteralPath $baseVhd -PathType Leaf) -or (Test-Path -LiteralPath $cnVhd -PathType Leaf) -or (Test-Path -LiteralPath $globalVhd -PathType Leaf)){
        return 'diff'
    }
    if(Test-Path -LiteralPath $vhd -PathType Leaf){
        return 'refs'
    }
    return ''
}
function Resolve-StorageMode {
    $detected = Get-DetectedStorageMode
    if($detected){ return $detected }
    if($storageModePref -eq 'refs' -or $storageModePref -eq 'diff'){ return $storageModePref }
    if((Get-Command Format-Volume).Parameters.ContainsKey('DevDrive')){ return 'refs' }
    return 'diff'
}
function Get-MountedVolume {
    Get-CimInstance -ClassName Win32_Volume -ErrorAction SilentlyContinue |
        Where-Object { $_.Name -and $_.Name.Equals($mountRoot, [StringComparison]::OrdinalIgnoreCase) } |
        Select-Object -First 1
}
function Test-StorageMounted {
    $mode = Resolve-StorageMode
    $wantFS = if($mode -eq 'diff'){'NTFS'}else{'ReFS'}
    $v = Get-MountedVolume
    return ($null -ne $v -and $v.FileSystem -eq $wantFS -and $v.Label -eq $label)
}
function Test-ReFSMounted {
    return (Test-StorageMounted)
}
function AssertVolume {
    $mode = Resolve-StorageMode
    $wantFS = if($mode -eq 'diff'){'NTFS'}else{'ReFS'}
    $v = Get-MountedVolume
    if($null -eq $v -or $v.FileSystem -ne $wantFS -or $v.Label -ne $label){
        throw "Wrong or unmounted $wantFS VHDX folder: $mountDir"
    }
}
function AssertIdle {
    if(@(Get-Process -Name 'Battle.net','Battle.net Launcher','Agent','Overwatch','NeacLoader' -ErrorAction SilentlyContinue).Count){throw 'Close Overwatch, Battle.net and Agent first.'}
}
function GameBranch([string]$p){
    if(!(Test-Path -LiteralPath $p -PathType Container)){return $null}
    $i=Get-Item -LiteralPath $p
    if($i.FullName -ne $p -or ($i.Attributes -band [IO.FileAttributes]::ReparsePoint)){throw "Unsafe game directory: $p"}
    $rows=@(Get-Content -LiteralPath (Join-Path $p '.build.info')|Select-Object -Skip 1|Where-Object{($_.Split('|'))[1] -eq '1'})
    if($rows.Count -ne 1){throw "Cannot verify active branch: $p"}
    $rows[0].Split('|')[0]
}
