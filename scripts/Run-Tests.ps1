<#
.SYNOPSIS
  Unified local test runner for Overwatch Dual Manager:
  1. Go static analysis (go vet)
  2. Go unit + integration + system tests with coverage summary
  3. Frontend syntax, DOM/Wails/Mock contract, dev-mock runtime, and UI preview server tests
  4. Optional production binary build verification (-Build)
#>
[CmdletBinding()]
param(
  [switch]$Short,
  [switch]$Build,
  [switch]$VerboseGo
)

$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot

try {
  Write-Host "`n[1/4] Running go vet ./..." -ForegroundColor Cyan
  go vet ./...
  if ($LASTEXITCODE -ne 0) { throw "go vet failed (exit $LASTEXITCODE)" }

  Write-Host "`n[2/4] Running Go unit, integration & system tests..." -ForegroundColor Cyan
  $covFile = Join-Path $env:TEMP ("ow-dual-coverage-" + [Guid]::NewGuid().ToString("N") + ".out")
  try {
    $goArgs = @('test', '-count=1', "-coverprofile=$covFile")
    if ($VerboseGo) { $goArgs += '-v' }
    if ($Short) { $goArgs += '-short' }
    $goArgs += './...'
    & go @goArgs
    if ($LASTEXITCODE -ne 0) { throw "go test failed (exit $LASTEXITCODE)" }

    Write-Host "`n--- Go Coverage Summary ---" -ForegroundColor DarkGray
    $covLines = & go tool cover "-func=$covFile"
    $covLines | Select-Object -Last 1
  } finally {
    if (Test-Path -LiteralPath $covFile) { Remove-Item -LiteralPath $covFile -Force -ErrorAction SilentlyContinue }
  }

  Write-Host "`n[3/4] Running Frontend contract, dev-mock & preview-server tests..." -ForegroundColor Cyan
  if (Get-Command node -ErrorAction SilentlyContinue) {
    node --test tests/frontend.test.mjs
    if ($LASTEXITCODE -ne 0) { throw "Frontend tests failed (exit $LASTEXITCODE)" }
  } else {
    throw "Node.js not found in PATH; frontend tests are required."
  }

  if ($Build) {
    Write-Host "`n[4/4] Verifying production build..." -ForegroundColor Cyan
    $commit = (git rev-parse --short HEAD 2>$null)
    if (-not $commit) { $commit = 'local' }
    $date = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
    $ldflags = "-H windowsgui -s -w -X overwatch-dual-gui/internal/updater.Version=dev-$commit -X overwatch-dual-gui/internal/updater.Commit=$commit -X overwatch-dual-gui/internal/updater.BuildDate=$date"
    $tempExe = Join-Path $env:TEMP ("ow-dual-build-" + [Guid]::NewGuid().ToString("N") + ".exe")
    try {
      go build -tags production -ldflags $ldflags -o $tempExe .
      if ($LASTEXITCODE -ne 0) { throw "Production build failed (exit $LASTEXITCODE)" }
      Write-Host "Production build OK (temporary binary; no existing build overwritten)." -ForegroundColor Green
    } finally {
      if (Test-Path -LiteralPath $tempExe) { Remove-Item -LiteralPath $tempExe -Force -ErrorAction SilentlyContinue }
    }
  } else {
    Write-Host "`n[4/4] Skipped production build (pass -Build to include)." -ForegroundColor DarkGray
  }

  Write-Host "`nALL TESTS PASSED!" -ForegroundColor Green
} finally {
  Pop-Location
}
