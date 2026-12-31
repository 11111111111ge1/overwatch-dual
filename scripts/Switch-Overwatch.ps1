param([Parameter(Mandatory=$true)][ValidateSet('CN','Global')][string]$Region,[switch]$NoLaunch)
. (Join-Path $PSScriptRoot 'Get-Settings.ps1')
$sessionHelper = Join-Path $PSScriptRoot 'BattleNet-Session.ps1'
if (Test-Path -LiteralPath $sessionHelper -PathType Leaf) { . $sessionHelper }
$mutex=New-Object System.Threading.Mutex($false,('Local\OverwatchDualSwitcher-'+$mutexKey))
$locked=$false
$mode=Resolve-StorageMode
$want=if($Region -eq 'CN'){$cfg.CNBranch}else{$cfg.GlobalBranch}
$oldWant=if($Region -eq 'CN'){$cfg.GlobalBranch}else{$cfg.CNBranch}
$target=if($Region -eq 'CN'){$cnFolder}else{$globalFolder}
$other=if($Region -eq 'CN'){$globalFolder}else{$cnFolder}
$targetRegionCode=if($Region -eq 'CN'){$cfg.CNRegion}else{$cfg.GlobalRegion}
$targetAccount=if($Region -eq 'CN'){$cnAccount}else{$globalAccount}
$targetLang=if($Region -eq 'CN'){$cnLanguage}else{$globalLanguage}
$launchArgs=@("--setregion=$targetRegionCode")
if(![string]::IsNullOrWhiteSpace($targetLang)){$launchArgs+="--setlanguage=$targetLang"}
function Busy(){@(Get-Process -Name 'Battle.net','Battle.net Launcher','Agent','Overwatch','NeacLoader' -ErrorAction SilentlyContinue)}
function RenameFolder($from,$to,$branch){
 AssertVolume
 if($from -notin @($active,$cnFolder,$globalFolder) -or $to -notin @($active,$cnFolder,$globalFolder)){throw 'Unexpected rename path'}
 if((GameBranch $from) -ne $branch -or (Test-Path -LiteralPath $to)){throw 'Wrong branch or destination already exists'}
 Rename-Item -LiteralPath $from -NewName (Split-Path -Leaf $to)
 if((GameBranch $to) -ne $branch){throw 'Rename verification failed'}
}
try{
 $locked=$mutex.WaitOne(0)
 if(!$locked){throw 'Another switch is already running'}
 if(!(Test-Path -LiteralPath $cfg.Launcher -PathType Leaf)){throw 'Battle.net launcher not found'}

 if($mode -eq 'diff'){
   if(!(Test-Path -LiteralPath $baseVhd -PathType Leaf) -or !(Test-Path -LiteralPath $cnVhd -PathType Leaf) -or !(Test-Path -LiteralPath $globalVhd -PathType Leaf)){
     throw 'Differencing VHDX files incomplete; run migration first'
   }
   if((Busy).Count -gt 0){
     if($NoLaunch){throw 'Close all game and Battle.net processes before switching'}
     if($autoCloseBattleNet -and (Get-Command Stop-BattleNetGracefully -ErrorAction SilentlyContinue)){
       Stop-BattleNetGracefully -TimeoutSeconds 45
     }else{
       Write-Host 'Exit game and Battle.net completely. Waiting up to 45 seconds...'
       for($sec=0;$sec -lt 45 -and (Busy).Count -gt 0;$sec++){Start-Sleep -Seconds 1}
       if((Busy).Count -gt 0){throw 'Processes still active, no disks changed'}
     }
   }
   $doAccount = $enableAccountSwitch -and ![string]::IsNullOrWhiteSpace($targetAccount) -and (Get-Command Set-BattleNetConfigTarget -ErrorAction SilentlyContinue)
   $sameAccountTarget = $false
   if($doAccount -and $enableAuthSnapshot){
     try{
       $curState = Get-BattleNetConfigState -ConfigPath $bnetConfigPath
       if($curState.Exists -and ![string]::IsNullOrWhiteSpace($curState.CurrentAccount)){
         $sameAccountTarget = $curState.CurrentAccount.Equals($targetAccount,[StringComparison]::OrdinalIgnoreCase) -and $curState.SelectedRegion.Equals($targetRegionCode,[StringComparison]::OrdinalIgnoreCase)
         if(!$sameAccountTarget){
           $saved = Save-BattleNetAuthSnapshot -SnapshotRoot $snapshotRoot -ConfigPath $bnetConfigPath -Account $curState.CurrentAccount -RegionCode $curState.SelectedRegion
           Write-Host ("Saved outgoing snapshot: {0} [{1}] ({2} UnifiedAuth values)" -f $saved.Account,$saved.Region,$saved.UnifiedAuthValueCount)
         }
       }
     }catch{
       Write-Host ("Warning: could not auto-save outgoing snapshot (continuing): "+$_.Exception.Message) -ForegroundColor Yellow
     }
   }
   $needMount = $true
   if(Test-StorageMounted){
     $cur = GameBranch $active
     if($cur -eq $want){ $needMount = $false }
   }
   if($needMount){
     $mount=Join-Path $root 'Mount-OverwatchDrive.ps1'
     $p=Start-Process -FilePath (Join-Path $env:WINDIR 'System32\WindowsPowerShell\v1.0\powershell.exe') -Verb RunAs -ArgumentList @('-NoProfile','-File',('"'+$mount+'"'),'-Target',$Region) -WindowStyle Hidden -Wait -PassThru
     if($p.ExitCode -ne 0){throw "Could not mount Differencing VHDX ($Region)"}
   }
   AssertVolume
   if((GameBranch $active) -ne $want){throw 'Final branch verification failed on Differencing VHDX'}
   if(!$NoLaunch){
     $db=[Text.Encoding]::UTF8.GetString([IO.File]::ReadAllBytes((Join-Path $env:ProgramData 'Battle.net\Agent\product.db')))
     if(!$db.Contains($active.Replace('\','/')) -and !$db.Contains($active)){throw 'Battle.net not registered to active path; rebind using UI'}
     $db=$null
   }
   Write-Host "Active version (Differencing VHDX): $Region"
 } else {
   if(!(Test-ReFSMounted)){
     if($NoLaunch){throw "ReFS mount folder not mounted: $mountDir"}
     $mount=Join-Path $root 'Mount-OverwatchDrive.ps1'
     $p=Start-Process -FilePath (Join-Path $env:WINDIR 'System32\WindowsPowerShell\v1.0\powershell.exe') -Verb RunAs -ArgumentList @('-NoProfile','-File',('"'+$mount+'"')) -WindowStyle Hidden -Wait -PassThru
     if($p.ExitCode -ne 0){throw 'Could not mount VHDX folder'}
   }
   AssertVolume
   if(!$NoLaunch){
     $db=[Text.Encoding]::UTF8.GetString([IO.File]::ReadAllBytes((Join-Path $env:ProgramData 'Battle.net\Agent\product.db')))
     if(!$db.Contains($active.Replace('\','/')) -and !$db.Contains($active)){throw 'Battle.net not registered to active path; rebind using UI'}
     $db=$null
   }
   if((Busy).Count -gt 0){
     if($NoLaunch){throw 'Close all game and Battle.net processes before switching'}
     if($autoCloseBattleNet -and (Get-Command Stop-BattleNetGracefully -ErrorAction SilentlyContinue)){
       Stop-BattleNetGracefully -TimeoutSeconds 45
     }else{
       Write-Host 'Exit game and Battle.net completely. Waiting up to 45 seconds...'
       for($sec=0;$sec -lt 45 -and (Busy).Count -gt 0;$sec++){Start-Sleep -Seconds 1}
       if((Busy).Count -gt 0){throw 'Processes still active, no folders changed'}
     }
   }
   $doAccount = $enableAccountSwitch -and ![string]::IsNullOrWhiteSpace($targetAccount) -and (Get-Command Set-BattleNetConfigTarget -ErrorAction SilentlyContinue)
   $sameAccountTarget = $false
   if($doAccount -and $enableAuthSnapshot){
     try{
       $curState = Get-BattleNetConfigState -ConfigPath $bnetConfigPath
       if($curState.Exists -and ![string]::IsNullOrWhiteSpace($curState.CurrentAccount)){
         $sameAccountTarget = $curState.CurrentAccount.Equals($targetAccount,[StringComparison]::OrdinalIgnoreCase) -and $curState.SelectedRegion.Equals($targetRegionCode,[StringComparison]::OrdinalIgnoreCase)
         if(!$sameAccountTarget){
           $saved = Save-BattleNetAuthSnapshot -SnapshotRoot $snapshotRoot -ConfigPath $bnetConfigPath -Account $curState.CurrentAccount -RegionCode $curState.SelectedRegion
           Write-Host ("Saved outgoing snapshot: {0} [{1}] ({2} UnifiedAuth values)" -f $saved.Account,$saved.Region,$saved.UnifiedAuthValueCount)
         }
       }
     }catch{
       Write-Host ("Warning: could not auto-save outgoing snapshot (continuing): "+$_.Exception.Message) -ForegroundColor Yellow
     }
   }
   $cur=GameBranch $active
   if($cur -eq $want){
     if((Test-Path -LiteralPath $target) -or (GameBranch $other) -ne $oldWant){throw 'Unexpected folder layout'}
   }elseif($null -eq $cur){
     if((GameBranch $target) -ne $want -or (GameBranch $other) -ne $oldWant){throw 'Both verified inactive versions required'}
     RenameFolder $target $active $want
   }elseif($cur -eq $oldWant){
     if((GameBranch $target) -ne $want -or (Test-Path -LiteralPath $other)){throw 'Unexpected inactive folder layout'}
     RenameFolder $active $other $oldWant
     try{RenameFolder $target $active $want}catch{
       if(!(Test-Path -LiteralPath $active) -and (GameBranch $other) -eq $oldWant){RenameFolder $other $active $oldWant}
       throw
     }
   }else{throw "Unknown active branch: $cur"}
   if((GameBranch $active) -ne $want -or (GameBranch $other) -ne $oldWant){throw 'Final branch verification failed'}
   Write-Host "Active version (ReFS): $Region"
 }

 # Optional: merge-restore target snapshot + update Battle.net.config before launching
 if($doAccount){
   if($enableAuthSnapshot -and !$sameAccountTarget){
     try{
       if(Restore-BattleNetAuthSnapshot -SnapshotRoot $snapshotRoot -Account $targetAccount -RegionCode $targetRegionCode){
         Write-Host ("Restored local snapshot (merge): {0} [{1}]" -f $targetAccount,$targetRegionCode)
       }else{
         Write-Host ("No local snapshot found for {0} [{1}]; proceeding with config switch." -f $targetAccount,$targetRegionCode)
       }
     }catch{
       Write-Host ("Warning: snapshot restore failed (continuing): "+$_.Exception.Message) -ForegroundColor Yellow
     }
   }
   $res = Set-BattleNetConfigTarget -ConfigPath $bnetConfigPath -TargetAccount $targetAccount -RegionCode $targetRegionCode
   Write-Host ("Battle.net target account: {0} [{1}]" -f $res.TargetAccount,$res.RegionCode)
 }
 if(!$NoLaunch){
   if((Busy).Count -gt 0){throw 'Battle.net launched during switch; verify region before updating'}
   Start-Process -FilePath $cfg.Launcher -ArgumentList $launchArgs
 }
}catch{
 Write-Host ("Error: "+$_.Exception.Message) -ForegroundColor Red
 if(!$NoLaunch){Read-Host 'Press Enter to close'|Out-Null}
 exit 1
}finally{
 if($locked){$mutex.ReleaseMutex()}
 $mutex.Dispose()
}
