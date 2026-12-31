<#
.SYNOPSIS
    Starts the standalone local UI Preview Server with mock backend data (no ReFS/VHDX/Battle.net touched).

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File scripts\Start-UIPreview.ps1
    powershell -ExecutionPolicy Bypass -File scripts\Start-UIPreview.ps1 -Port 4174 -Scenario fresh_install
    powershell -ExecutionPolicy Bypass -File scripts\Start-UIPreview.ps1 -NoBrowser
#>
[CmdletBinding()]
param(
    [int]$Port = 4173,
    [ValidateSet("ready_cn", "ready_global", "win10_diff_ready", "win10_diff_fresh", "fresh_install", "vhdx_unmounted", "season_dedup", "neac_stalled", "ow_running", "quick_switch")]
    [string]$Scenario = "ready_cn",
    [switch]$NoBrowser
)

$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $PSScriptRoot
$serverScript = Join-Path $repoRoot "frontend\preview-server.mjs"
if (-not (Test-Path $serverScript)) {
    throw "未找到预览服务脚本：$serverScript"
}

$node = Get-Command node -ErrorAction SilentlyContinue
if (-not $node) {
    throw "未检测到 Node.js，请先安装 Node.js 18+ 后重试。"
}

$url = "http://127.0.0.1:$Port/?scenario=$Scenario"

# If port is already listening, just open browser instead of failing
$alreadyListening = $false
try {
    $tcp = New-Object System.Net.Sockets.TcpClient
    $iar = $tcp.BeginConnect("127.0.0.1", $Port, $null, $null)
    if ($iar.AsyncWaitHandle.WaitOne(250, $false) -and $tcp.Connected) {
        $alreadyListening = $true
    }
    $tcp.Close()
} catch {}

if ($alreadyListening) {
    Write-Host "[UI Preview] 端口 $Port 已在运行：$url" -ForegroundColor Cyan
    if (-not $NoBrowser) {
        Start-Process $url
    }
    exit 0
}

Write-Host "[UI Preview] 启动独立 UI 预览沙箱（不触碰真实磁盘/战网/注册表）..." -ForegroundColor Green
Write-Host "[UI Preview] 访问地址：$url" -ForegroundColor Cyan
Write-Host "[UI Preview] 按 Ctrl+C 停止服务。" -ForegroundColor DarkGray

if (-not $NoBrowser) {
    Start-Job -ScriptBlock {
        param($targetUrl)
        Start-Sleep -Milliseconds 600
        Start-Process $targetUrl
    } -ArgumentList $url | Out-Null
}

& $node.Source $serverScript "--port=$Port"
