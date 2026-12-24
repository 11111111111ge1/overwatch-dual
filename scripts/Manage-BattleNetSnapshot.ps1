param(
    [Parameter(Mandatory=$true)][ValidateSet('Save','Restore','List','Remove')][string]$Action,
    [ValidateSet('CN','Global')][string]$Region,
    [string]$Account,
    [string]$RegionCode,
    [switch]$AutoClose,
    [switch]$Replace
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Get-Settings.ps1')
. (Join-Path $PSScriptRoot 'BattleNet-Session.ps1')

function Resolve-Target {
    param([string]$Reg, [string]$Acc, [string]$Code)
    $resolvedAcc = $Acc
    $resolvedCode = $Code
    if ($Reg -eq 'CN') {
        if ([string]::IsNullOrWhiteSpace($resolvedAcc))  { $resolvedAcc  = $cnAccount }
        if ([string]::IsNullOrWhiteSpace($resolvedCode)) { $resolvedCode = $cfg.CNRegion }
    } elseif ($Reg -eq 'Global') {
        if ([string]::IsNullOrWhiteSpace($resolvedAcc))  { $resolvedAcc  = $globalAccount }
        if ([string]::IsNullOrWhiteSpace($resolvedCode)) { $resolvedCode = $cfg.GlobalRegion }
    }
    if ([string]::IsNullOrWhiteSpace($resolvedAcc) -or [string]::IsNullOrWhiteSpace($resolvedCode)) {
        throw 'Specify -Region CN|Global (with CNAccount/GlobalAccount set in settings.psd1) or explicit -Account and -RegionCode.'
    }
    return [pscustomobject]@{ Account = $resolvedAcc.Trim(); RegionCode = $resolvedCode.Trim().ToUpperInvariant() }
}

switch ($Action) {
    'List' {
        $list = Get-BattleNetAuthSnapshots -SnapshotRoot $snapshotRoot
        if ($list.Count -eq 0) {
            Write-Host "No snapshots found in $snapshotRoot"
            exit 0
        }
        foreach ($s in $list) {
            Write-Host ("{0} [{1}]  UnifiedAuth values: {2}  Updated: {3}" -f $s.Account, $s.Region, $s.UnifiedAuthValueCount, $s.UpdatedUtc)
            Write-Host ("  Dir: {0}" -f $s.DirectoryPath)
        }
    }
    'Save' {
        $t = Resolve-Target -Reg $Region -Acc $Account -Code $RegionCode
        if ($AutoClose) {
            Stop-BattleNetGracefully -TimeoutSeconds 45
        } else {
            AssertIdle
        }
        $info = Save-BattleNetAuthSnapshot -SnapshotRoot $snapshotRoot -ConfigPath $bnetConfigPath -Account $t.Account -RegionCode $t.RegionCode
        Write-Host ("Saved snapshot: {0} [{1}] ({2} UnifiedAuth values)" -f $info.Account, $info.Region, $info.UnifiedAuthValueCount)
        Write-Host ("  Dir: {0}" -f $info.DirectoryPath)
    }
    'Restore' {
        $t = Resolve-Target -Reg $Region -Acc $Account -Code $RegionCode
        if ($AutoClose) {
            Stop-BattleNetGracefully -TimeoutSeconds 45
        } else {
            AssertIdle
        }
        $ok = Restore-BattleNetAuthSnapshot -SnapshotRoot $snapshotRoot -Account $t.Account -RegionCode $t.RegionCode -Replace:$Replace
        if (!$ok) { throw "Snapshot not found for $($t.Account) [$($t.RegionCode)]" }
        $mode = if ($Replace) { 'replace' } else { 'merge' }
        Write-Host ("Restored snapshot ({0}): {1} [{2}]" -f $mode, $t.Account, $t.RegionCode)
    }
    'Remove' {
        $t = Resolve-Target -Reg $Region -Acc $Account -Code $RegionCode
        $dir = Get-BattleNetSnapshotDir -SnapshotRoot $snapshotRoot -Account $t.Account -RegionCode $t.RegionCode
        if (!(Test-Path -LiteralPath $dir -PathType Container)) {
            Write-Host ("Snapshot does not exist: {0} [{1}]" -f $t.Account, $t.RegionCode)
            exit 0
        }
        Remove-Item -LiteralPath $dir -Recurse -Force
        Write-Host ("Removed snapshot: {0} [{1}]" -f $t.Account, $t.RegionCode)
    }
}
