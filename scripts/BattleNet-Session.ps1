# Battle.net account config & local DPAPI UnifiedAuth snapshot helper.
# Audited against DefeatMan/BattleNetSwitcher v1.2.2 with improvements:
# - Never touches EncryptionKey, CacheDatabase, Identity, or Agent product.db
# - Counts UnifiedAuth REG_BINARY values accurately (not only subkeys)
# - Defaults to merge-safe UnifiedAuth restore so other accounts' fresh tokens are preserved
# - Never prints raw binary or Base64 token content to logs

$script:UnifiedAuthSubPath = 'Software\Blizzard Entertainment\Battle.net\UnifiedAuth'
$script:ProtectedSubKeys   = @('EncryptionKey', 'CacheDatabase', 'Identity')
$script:Utf8NoBom          = New-Object System.Text.UTF8Encoding($false)

function ConvertTo-SafeAccountName {
    param([Parameter(Mandatory=$true)][string]$Account)
    $s = $Account.Trim().ToLowerInvariant()
    if ([string]::IsNullOrEmpty($s)) { return 'default' }
    $sb = New-Object System.Text.StringBuilder
    foreach ($ch in $s.ToCharArray()) {
        if ($ch -eq '@') {
            [void]$sb.Append('_at_')
        } elseif (($ch -ge 'a' -and $ch -le 'z') -or ($ch -ge '0' -and $ch -le '9') -or $ch -eq '.' -or $ch -eq '-' -or $ch -eq '_') {
            [void]$sb.Append($ch)
        } else {
            [void]$sb.Append('_')
        }
    }
    $res = $sb.ToString().Trim('.', '-', '_')
    if ([string]::IsNullOrEmpty($res)) { $res = 'default' }
    if ($res.Length -gt 100) { $res = $res.Substring(0, 100) }
    return $res
}

function Get-BattleNetSnapshotDir {
    param(
        [Parameter(Mandatory=$true)][string]$SnapshotRoot,
        [Parameter(Mandatory=$true)][string]$Account,
        [Parameter(Mandatory=$true)][string]$RegionCode
    )
    $leaf = (ConvertTo-SafeAccountName -Account $Account) + '__' + $RegionCode.Trim().ToUpperInvariant()
    return Join-Path $SnapshotRoot $leaf
}

function Get-BattleNetConfigState {
    param([Parameter(Mandatory=$true)][string]$ConfigPath)
    if (!(Test-Path -LiteralPath $ConfigPath -PathType Leaf)) {
        return [pscustomobject]@{
            Exists         = $false
            SavedAccounts  = @()
            CurrentAccount = $null
            SelectedRegion = 'CN'
        }
    }
    $raw = [IO.File]::ReadAllText($ConfigPath, [Text.Encoding]::UTF8)
    $json = $raw | ConvertFrom-Json
    $savedStr = ''
    if ($null -ne $json.Client -and $null -ne $json.Client.SavedAccountNames) {
        $savedStr = [string]$json.Client.SavedAccountNames
    }
    $accounts = @()
    if (![string]::IsNullOrWhiteSpace($savedStr)) {
        $accounts = @($savedStr.Split(',') | ForEach-Object { $_.Trim() } | Where-Object { $_.Length -gt 0 })
    }
    $selRegion = 'CN'
    if ($null -ne $json.Client -and $null -ne $json.Client.LoginSettings -and ![string]::IsNullOrWhiteSpace([string]$json.Client.LoginSettings.SelectedRegion)) {
        $selRegion = ([string]$json.Client.LoginSettings.SelectedRegion).Trim().ToUpperInvariant()
    }
    return [pscustomobject]@{
        Exists         = $true
        SavedAccounts  = $accounts
        CurrentAccount = if ($accounts.Count -gt 0) { $accounts[0] } else { $null }
        SelectedRegion = $selRegion
    }
}

function Stop-BattleNetGracefully {
    param([int]$TimeoutSeconds = 45)
    if (@(Get-Process -Name 'Overwatch' -ErrorAction SilentlyContinue).Count -gt 0) {
        throw 'Overwatch is still running. Exit the game first before switching.'
    }
    $bnet = @(Get-Process -Name 'Battle.net' -ErrorAction SilentlyContinue)
    if ($bnet.Count -gt 0) {
        $sent = $false
        foreach ($p in $bnet) {
            try {
                if (!$p.HasExited -and $p.MainWindowHandle -ne [IntPtr]::Zero) {
                    if ($p.CloseMainWindow()) { $sent = $true }
                }
            } catch {}
        }
        if ($sent) {
            Write-Host 'Requested Battle.net to exit gracefully; waiting for Battle.net and Agent to finish writing state...'
        } else {
            Write-Host 'Battle.net main window not found (may be minimized to tray); waiting for exit...'
        }
    }
    $sw = [Diagnostics.Stopwatch]::StartNew()
    $reportedAgentOnly = $false
    while ($sw.Elapsed.TotalSeconds -lt $TimeoutSeconds) {
        $alive = @(Get-Process -Name 'Battle.net','Battle.net Launcher','Agent','Overwatch' -ErrorAction SilentlyContinue)
        if ($alive.Count -eq 0) {
            Start-Sleep -Milliseconds 300
            return
        }
        if (!$reportedAgentOnly) {
            $names = @($alive | Select-Object -ExpandProperty Name -Unique)
            if ($names.Count -eq 1 -and $names[0] -eq 'Agent') {
                Write-Host 'Battle.net exited; waiting for Blizzard Agent to finish shutting down...'
                $reportedAgentOnly = $true
            }
        }
        Start-Sleep -Milliseconds 500
    }
    $still = @(Get-Process -Name 'Battle.net','Battle.net Launcher','Agent','Overwatch' -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Name -Unique)
    throw ("Processes still active after ${TimeoutSeconds}s ($($still -join ', ')); exit Battle.net from its tray/menu and retry.")
}

function ConvertTo-RegistryKindString {
    param([Microsoft.Win32.RegistryValueKind]$Kind)
    switch ($Kind) {
        'String'       { 'REG_SZ' }
        'ExpandString' { 'REG_EXPAND_SZ' }
        'DWord'        { 'REG_DWORD' }
        'QWord'        { 'REG_QWORD' }
        'MultiString'  { 'REG_MULTI_SZ' }
        'Binary'       { 'REG_BINARY' }
        'None'         { 'REG_NONE' }
        default        { 'REG_SZ' }
    }
}

function ConvertFrom-RegistryKindString {
    param([string]$Kind)
    switch ($Kind) {
        'REG_SZ'        { [Microsoft.Win32.RegistryValueKind]::String }
        'REG_EXPAND_SZ' { [Microsoft.Win32.RegistryValueKind]::ExpandString }
        'REG_DWORD'     { [Microsoft.Win32.RegistryValueKind]::DWord }
        'REG_QWORD'     { [Microsoft.Win32.RegistryValueKind]::QWord }
        'REG_MULTI_SZ'  { [Microsoft.Win32.RegistryValueKind]::MultiString }
        'REG_BINARY'    { [Microsoft.Win32.RegistryValueKind]::Binary }
        'REG_NONE'      { [Microsoft.Win32.RegistryValueKind]::None }
        default         { [Microsoft.Win32.RegistryValueKind]::String }
    }
}

function Export-RegistryKeyNode {
    param(
        [Microsoft.Win32.RegistryKey]$Key,
        [string]$Name
    )
    $values = New-Object System.Collections.ArrayList
    foreach ($vn in $Key.GetValueNames()) {
        try {
            $kind = $Key.GetValueKind($vn)
            $val  = $Key.GetValue($vn, $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $serVal = switch ($kind) {
                'Binary'      { [Convert]::ToBase64String([byte[]]$val) }
                'None'        { [Convert]::ToBase64String([byte[]]$val) }
                'MultiString' { @([string[]]$val) }
                'DWord'       { [int]$val }
                'QWord'       { [long]$val }
                default       { [string]$val }
            }
            [void]$values.Add([ordered]@{
                name  = $vn
                kind  = (ConvertTo-RegistryKindString $kind)
                value = $serVal
            })
        } catch {}
    }
    $subKeys = New-Object System.Collections.ArrayList
    foreach ($subName in $Key.GetSubKeyNames()) {
        if ($script:ProtectedSubKeys -contains $subName) { continue }
        $sub = $null
        try {
            $sub = $Key.OpenSubKey($subName, $false)
            if ($null -ne $sub) {
                [void]$subKeys.Add((Export-RegistryKeyNode -Key $sub -Name $subName))
            }
        } catch {} finally {
            if ($null -ne $sub) { $sub.Close() }
        }
    }
    return [ordered]@{
        name    = $Name
        values  = @($values)
        subKeys = @($subKeys)
    }
}

function Restore-RegistryKeyNode {
    param(
        [Microsoft.Win32.RegistryKey]$TargetKey,
        $Node,
        [switch]$Replace
    )
    if ($Replace) {
        foreach ($subName in @($TargetKey.GetSubKeyNames())) {
            if ($script:ProtectedSubKeys -contains $subName) { continue }
            try { $TargetKey.DeleteSubKeyTree($subName, $false) } catch {}
        }
        foreach ($vn in @($TargetKey.GetValueNames())) {
            try { $TargetKey.DeleteValue($vn, $false) } catch {}
        }
    }
    foreach ($v in @($Node.values)) {
        if ($null -eq $v) { continue }
        $kindStr = [string]$v.kind
        $kind = ConvertFrom-RegistryKindString $kindStr
        $vName = [string]$v.name
        if ($kindStr -eq 'REG_BINARY' -or $kindStr -eq 'REG_NONE') {
            [byte[]]$bytes = [Convert]::FromBase64String([string]$v.value)
            $TargetKey.SetValue($vName, $bytes, $kind)
        } elseif ($kindStr -eq 'REG_MULTI_SZ') {
            [string[]]$arr = @($v.value | ForEach-Object { [string]$_ })
            $TargetKey.SetValue($vName, $arr, $kind)
        } elseif ($kindStr -eq 'REG_DWORD') {
            $TargetKey.SetValue($vName, [int]$v.value, $kind)
        } elseif ($kindStr -eq 'REG_QWORD') {
            $TargetKey.SetValue($vName, [long]$v.value, $kind)
        } else {
            $TargetKey.SetValue($vName, [string]$v.value, $kind)
        }
    }
    foreach ($sub in @($Node.subKeys)) {
        if ($null -eq $sub) { continue }
        $subName = [string]$sub.name
        if ($script:ProtectedSubKeys -contains $subName) { continue }
        $child = $null
        try {
            $child = $TargetKey.CreateSubKey($subName, $true)
            if ($null -ne $child) {
                Restore-RegistryKeyNode -TargetKey $child -Node $sub -Replace:$Replace
            }
        } finally {
            if ($null -ne $child) { $child.Close() }
        }
    }
}

function Save-BattleNetAuthSnapshot {
    param(
        [Parameter(Mandatory=$true)][string]$SnapshotRoot,
        [Parameter(Mandatory=$true)][string]$ConfigPath,
        [Parameter(Mandatory=$true)][string]$Account,
        [Parameter(Mandatory=$true)][string]$RegionCode
    )
    $Account = $Account.Trim()
    $RegionCode = $RegionCode.Trim().ToUpperInvariant()
    if ([string]::IsNullOrWhiteSpace($Account)) { throw 'Account cannot be empty.' }
    if (!(Test-Path -LiteralPath $ConfigPath -PathType Leaf)) {
        throw "Battle.net.config not found at $ConfigPath"
    }

    [IO.Directory]::CreateDirectory($SnapshotRoot) | Out-Null
    $finalDir = Get-BattleNetSnapshotDir -SnapshotRoot $SnapshotRoot -Account $Account -RegionCode $RegionCode
    $tempDir  = $finalDir + '.tmp'
    if (Test-Path -LiteralPath $tempDir) { Remove-Item -LiteralPath $tempDir -Recurse -Force }

    try {
        [IO.Directory]::CreateDirectory($tempDir) | Out-Null
        $regKey = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($script:UnifiedAuthSubPath, $false)
        try {
            if ($null -eq $regKey) {
                $regSnap = [ordered]@{ name = 'UnifiedAuth'; values = @(); subKeys = @() }
            } else {
                $regSnap = Export-RegistryKeyNode -Key $regKey -Name 'UnifiedAuth'
            }
        } finally {
            if ($null -ne $regKey) { $regKey.Close() }
        }

        $valueIds = @($regSnap.values | Where-Object { $_.name -match '^[0-9A-Fa-f]{8}$' } | ForEach-Object { [string]$_.name })
        $subIds   = @($regSnap.subKeys | Where-Object { $_.name -match '^[0-9A-Fa-f]{8}$' } | ForEach-Object { [string]$_.name })
        $allIds   = @($valueIds + $subIds | Select-Object -Unique)

        $cfgState = Get-BattleNetConfigState -ConfigPath $ConfigPath
        $nowUtc   = [DateTime]::UtcNow.ToString('o')
        $manifest = [ordered]@{
            schemaVersion          = 2
            account                = $Account
            safeAccount            = (ConvertTo-SafeAccountName -Account $Account)
            region                 = $RegionCode
            updatedUtc             = $nowUtc
            machineName            = $env:COMPUTERNAME
            sourceUser             = "$env:USERDOMAIN\$env:USERNAME"
            registryRoot           = "HKEY_CURRENT_USER\$($script:UnifiedAuthSubPath)"
            protectedRegistryPaths = @(
                'HKEY_CURRENT_USER\Software\Blizzard Entertainment\Battle.net\EncryptionKey',
                'HKEY_CURRENT_USER\Software\Blizzard Entertainment\Battle.net\CacheDatabase',
                'HKEY_CURRENT_USER\Software\Blizzard Entertainment\Battle.net\Identity'
            )
            unifiedAuthValueCount  = @($regSnap.values).Count
            unifiedAuthSubKeyCount = @($regSnap.subKeys).Count
            uniqueIds              = $allIds
            savedAccountNames      = @($cfgState.SavedAccounts)
        }

        [IO.File]::WriteAllText((Join-Path $tempDir 'registry.json'), ($regSnap | ConvertTo-Json -Depth 16), $script:Utf8NoBom)
        [IO.File]::WriteAllText((Join-Path $tempDir 'manifest.json'), ($manifest | ConvertTo-Json -Depth 10), $script:Utf8NoBom)

        if (Test-Path -LiteralPath $finalDir) { Remove-Item -LiteralPath $finalDir -Recurse -Force }
        [IO.Directory]::Move($tempDir, $finalDir)

        return [pscustomobject]@{
            Account               = $Account
            Region                = $RegionCode
            DirectoryPath         = $finalDir
            UnifiedAuthValueCount = @($regSnap.values).Count
            UniqueIds             = $allIds
            UpdatedUtc            = $nowUtc
        }
    } catch {
        if (Test-Path -LiteralPath $tempDir) { Remove-Item -LiteralPath $tempDir -Recurse -Force -ErrorAction SilentlyContinue }
        throw
    }
}

function Restore-BattleNetAuthSnapshot {
    param(
        [Parameter(Mandatory=$true)][string]$SnapshotRoot,
        [Parameter(Mandatory=$true)][string]$Account,
        [Parameter(Mandatory=$true)][string]$RegionCode,
        [switch]$Replace
    )
    $finalDir = Get-BattleNetSnapshotDir -SnapshotRoot $SnapshotRoot -Account $Account -RegionCode $RegionCode
    $regFile  = Join-Path $finalDir 'registry.json'
    if (!(Test-Path -LiteralPath $regFile -PathType Leaf)) {
        return $false
    }
    $regSnap = [IO.File]::ReadAllText($regFile, [Text.Encoding]::UTF8) | ConvertFrom-Json
    $targetKey = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($script:UnifiedAuthSubPath, $true)
    if ($null -eq $targetKey) { throw "Cannot open HKCU\$($script:UnifiedAuthSubPath)" }
    try {
        Restore-RegistryKeyNode -TargetKey $targetKey -Node $regSnap -Replace:$Replace
    } finally {
        $targetKey.Close()
    }
    return $true
}

function Get-BattleNetAuthSnapshots {
    param([Parameter(Mandatory=$true)][string]$SnapshotRoot)
    if (!(Test-Path -LiteralPath $SnapshotRoot -PathType Container)) { return @() }
    $items = New-Object System.Collections.ArrayList
    foreach ($dir in Get-ChildItem -LiteralPath $SnapshotRoot -Directory -ErrorAction SilentlyContinue) {
        if ($dir.Name.EndsWith('.tmp', [StringComparison]::OrdinalIgnoreCase)) { continue }
        $mf = Join-Path $dir.FullName 'manifest.json'
        if (!(Test-Path -LiteralPath $mf -PathType Leaf)) { continue }
        try {
            $m = [IO.File]::ReadAllText($mf, [Text.Encoding]::UTF8) | ConvertFrom-Json
            [void]$items.Add([pscustomobject]@{
                Account               = [string]$m.account
                Region                = [string]$m.region
                UnifiedAuthValueCount = [int]$m.unifiedAuthValueCount
                UniqueIds             = @($m.uniqueIds)
                UpdatedUtc            = [string]$m.updatedUtc
                DirectoryPath         = $dir.FullName
            })
        } catch {}
    }
    return @($items | Sort-Object Account, Region)
}

function Set-BattleNetConfigTarget {
    param(
        [Parameter(Mandatory=$true)][string]$ConfigPath,
        [Parameter(Mandatory=$true)][string]$TargetAccount,
        [Parameter(Mandatory=$true)][string]$RegionCode
    )
    if (!(Test-Path -LiteralPath $ConfigPath -PathType Leaf)) {
        throw "Battle.net.config not found at $ConfigPath"
    }
    $TargetAccount = $TargetAccount.Trim()
    $RegionCode    = $RegionCode.Trim().ToUpperInvariant()

    $backupPath = $ConfigPath + '.backup'
    Copy-Item -LiteralPath $ConfigPath -Destination $backupPath -Force

    $raw  = [IO.File]::ReadAllText($ConfigPath, [Text.Encoding]::UTF8)
    $json = $raw | ConvertFrom-Json
    if ($null -eq $json.Client) { throw 'Invalid Battle.net.config: missing Client node.' }

    $existing = @()
    if ($null -ne $json.Client.SavedAccountNames -and ![string]::IsNullOrWhiteSpace([string]$json.Client.SavedAccountNames)) {
        $existing = @(([string]$json.Client.SavedAccountNames).Split(',') | ForEach-Object { $_.Trim() } | Where-Object { $_.Length -gt 0 })
    }

    $alreadyFirst = ($existing.Count -gt 0 -and $existing[0].Equals($TargetAccount, [StringComparison]::OrdinalIgnoreCase))
    if (!$alreadyFirst) {
        $ordered = New-Object System.Collections.ArrayList
        [void]$ordered.Add($TargetAccount)
        foreach ($acc in $existing) {
            if (!$acc.Equals($TargetAccount, [StringComparison]::OrdinalIgnoreCase)) {
                [void]$ordered.Add($acc)
            }
        }
        $joined = ($ordered.ToArray() -join ',')
        if ($null -eq $json.Client.PSObject.Properties['SavedAccountNames']) {
            $json.Client | Add-Member -NotePropertyName 'SavedAccountNames' -NotePropertyValue $joined
        } else {
            $json.Client.SavedAccountNames = $joined
        }
    }

    if ($null -eq $json.Client.PSObject.Properties['LoginSettings'] -or $null -eq $json.Client.LoginSettings) {
        $ls = [pscustomobject]@{
            AllowedRegions = 'CN;US;EU;KR;TW'
            AllowedLocales = 'zhCN;deDE;enGB;enUS;esMX;esES;frFR;itIT;plPL;ptBR;ruRU;koKR;zhTW'
            SelectedRegion = $RegionCode
        }
        if ($null -eq $json.Client.PSObject.Properties['LoginSettings']) {
            $json.Client | Add-Member -NotePropertyName 'LoginSettings' -NotePropertyValue $ls
        } else {
            $json.Client.LoginSettings = $ls
        }
    } else {
        foreach ($pair in @(
            @('AllowedRegions', 'CN;US;EU;KR;TW'),
            @('AllowedLocales', 'zhCN;deDE;enGB;enUS;esMX;esES;frFR;itIT;plPL;ptBR;ruRU;koKR;zhTW'),
            @('SelectedRegion', $RegionCode)
        )) {
            $k = $pair[0]; $v = $pair[1]
            if ($null -eq $json.Client.LoginSettings.PSObject.Properties[$k]) {
                $json.Client.LoginSettings | Add-Member -NotePropertyName $k -NotePropertyValue $v
            } else {
                $json.Client.LoginSettings.$k = $v
            }
        }
    }

    [IO.File]::WriteAllText($ConfigPath, ($json | ConvertTo-Json -Depth 16), $script:Utf8NoBom)
    return [pscustomobject]@{
        BackupPath    = $backupPath
        AlreadyFirst  = $alreadyFirst
        TargetAccount = $TargetAccount
        RegionCode    = $RegionCode
    }
}
