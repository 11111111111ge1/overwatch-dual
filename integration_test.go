package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/refs"
	"overwatch-dual-gui/internal/updater"
)

// TestIntegrationAppLifecycle exercises the full App -> Config -> BattleNet Account Book ->
// InstallWizard -> UninstallPreview -> RunUninstall flow end-to-end in an isolated sandbox.
func TestIntegrationAppLifecycle(t *testing.T) {
	app, base := newIsolatedApp(t)
	cfgDir := filepath.Join(base, "cfg")
	t.Setenv("USERPROFILE", filepath.Join(base, "userprofile"))
	t.Setenv("ProgramData", filepath.Join(base, "progdata"))

	// 1. Save initial config
	cfg := app.GetConfig()
	if res := app.SaveConfig(cfg); !res.Success {
		t.Fatalf("SaveConfig failed: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(cfgDir, "config.json")); err != nil {
		t.Fatalf("expected config.json on disk: %v", err)
	}

	// 2. Add CN & TW accounts, update note, record last-switched accounts
	if res := app.AddAccount("cn_main@example.com", "CN", "国服主号"); !res.Success {
		t.Fatalf("AddAccount CN failed: %+v", res)
	}
	if res := app.AddAccount("tw_alt@example.com", "TW", "亚服小号"); !res.Success {
		t.Fatalf("AddAccount TW failed: %+v", res)
	}
	if res := app.UpdateAccountNote("tw_alt@example.com", "TW", "亚服排位号"); !res.Success {
		t.Fatalf("UpdateAccountNote failed: %+v", res)
	}
	app.recordLastSwitchedAccount("cn_main@example.com", "CN")
	app.recordLastSwitchedAccount("tw_alt@example.com", "TW")

	// 3. Query GetStatus & GetInstallWizardState & GetUninstallPreview
	st := app.GetStatus()
	if len(st.Accounts) != 2 {
		t.Fatalf("expected 2 accounts in SystemStatus, got %+v", st.Accounts)
	}
	ws := app.GetInstallWizardState()
	if ws.RecommendedStep != 1 || ws.AllDone {
		t.Fatalf("expected unconfigured env to recommend step 1, got step=%d allDone=%v", ws.RecommendedStep, ws.AllDone)
	}

	// Write a fake auto-mount.log to verify RunUninstall(RemoveConfig) cleans it too
	autoMountLog := filepath.Join(cfgDir, "auto-mount.log")
	if err := os.WriteFile(autoMountLog, []byte("mock log\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	preview := app.GetUninstallPreview()
	if !preview.ConfigDirExists {
		t.Fatalf("expected ConfigDirExists=true in UninstallPreview")
	}

	// 4. RunUninstall removing config & account book & logs
	uninstRes := app.RunUninstall(refs.UninstallOptions{RemoveConfig: true})
	if !uninstRes.Success {
		t.Fatalf("RunUninstall(RemoveConfig) failed: %+v", uninstRes)
	}
	for _, shouldBeGone := range []string{
		filepath.Join(cfgDir, "config.json"),
		filepath.Join(cfgDir, "accounts.json"),
		filepath.Join(cfgDir, "app.log"),
		autoMountLog,
	} {
		if _, err := os.Stat(shouldBeGone); !os.IsNotExist(err) {
			t.Errorf("expected %s to be deleted by RunUninstall(RemoveConfig)", shouldBeGone)
		}
	}
	// App in-memory config should have been reset to defaults
	if app.GetConfig().CNAccount != "" || app.GetConfig().GlobalAccount != "" {
		t.Errorf("expected App config reset to defaults after RemoveConfig, got %+v", app.GetConfig())
	}
}

// TestIntegrationUpdaterMirrorFallback verifies CheckForUpdate + DownloadAndVerify
// end-to-end when the configured mirror fails and transparently falls back to direct download.
func TestIntegrationUpdaterMirrorFallback(t *testing.T) {
	origVer := updater.Version
	updater.Version = "v1.0.0"
	defer func() { updater.Version = origVer }()

	payload := append([]byte("MZ"), []byte("integration-test-pe-payload-data-0123456789")...)
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var directSrv *httptest.Server
	directSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/org/proj/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v1.2.0",
				"name":         "v1.2.0",
				"body":         "integration release",
				"html_url":     "https://github.com/org/proj/releases/tag/v1.2.0",
				"published_at": "2027-01-01T00:00:00Z",
				"assets": []map[string]any{
					{
						"name":                 "OverwatchDualManager.exe",
						"size":                 len(payload),
						"browser_download_url": directSrv.URL + "/dl/OverwatchDualManager.exe",
					},
					{
						"name":                 "SHA256SUMS.txt",
						"size":                 80,
						"browser_download_url": directSrv.URL + "/dl/SHA256SUMS.txt",
					},
				},
			})
		case "/dl/OverwatchDualManager.exe":
			_, _ = w.Write(payload)
		case "/dl/SHA256SUMS.txt":
			_, _ = w.Write([]byte(hexSum + "  OverwatchDualManager.exe\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer directSrv.Close()

	// Failing mirror server that always returns 502 Bad Gateway
	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer mirrorSrv.Close()

	opts := updater.Options{
		Repo:       "org/proj",
		Mirror:     mirrorSrv.URL + "/",
		APIBaseURL: directSrv.URL,
		HTTPClient: directSrv.Client(),
	}

	check := updater.CheckForUpdate(context.Background(), opts)
	if !check.Success || !check.HasUpdate || check.LatestVersion != "v1.2.0" {
		t.Fatalf("CheckForUpdate failed: %+v", check)
	}

	dest := filepath.Join(t.TempDir(), "OverwatchDualManager.exe")
	var sawFallbackMsg bool
	gotHash, err := updater.DownloadAndVerify(context.Background(), check, dest, opts, func(ev updater.ProgressEvent) {
		if strings.Contains(ev.Message, "回退直连") {
			sawFallbackMsg = true
		}
	})
	if err != nil {
		t.Fatalf("DownloadAndVerify mirror fallback failed: %v", err)
	}
	if gotHash != hexSum {
		t.Fatalf("hash mismatch: got %q want %q", gotHash, hexSum)
	}
	if !sawFallbackMsg {
		t.Fatalf("expected mirror fallback progress event")
	}
}

// TestSystemBinaryAutoMountE2E compiles the real executable and tests its CLI --auto-mount
// mode end-to-end as an actual OS process.
func TestSystemBinaryAutoMountE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real binary E2E build in -short mode")
	}

	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "OverwatchDualManager-e2e.exe")

	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	// Case 1: Missing config -> exit code 1 + auto-mount.log
	missingCfg := filepath.Join(tmpDir, "missing", "config.json")
	cmd1 := exec.Command(binPath, "--auto-mount", "--config", missingCfg)
	err1 := cmd1.Run()
	if err1 == nil {
		t.Fatalf("expected non-zero exit code for missing config")
	}
	log1, rErr := os.ReadFile(filepath.Join(tmpDir, "missing", "auto-mount.log"))
	if rErr != nil || !strings.Contains(string(log1), "加载配置失败") {
		t.Fatalf("expected auto-mount.log error entry, err=%v content=%q", rErr, string(log1))
	}

	// Case 2: Valid config with no VHDX deployed -> exit code 0 + clean skip log
	cfgDir := filepath.Join(tmpDir, "cfg-ok")
	t.Setenv("OVERWATCH_DUAL_CONFIG_DIR", cfgDir)
	cfg := config.DefaultConfig()
	cfg.RuntimeDir = filepath.Join(tmpDir, "runtime-empty")
	cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
	if err := config.Save(cfg); err != nil {
		t.Fatalf("Save config failed: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")

	cmd2 := exec.Command(binPath, "--auto-mount", "--config", cfgPath)
	if out, err := cmd2.CombinedOutput(); err != nil {
		t.Fatalf("expected exit 0 for valid config without VHDX, got err=%v out=%s", err, string(out))
	}
	log2, rErr := os.ReadFile(filepath.Join(cfgDir, "auto-mount.log"))
	if rErr != nil || !strings.Contains(string(log2), "未检测到已部署的 VHDX") {
		t.Fatalf("expected skip log in auto-mount.log, err=%v content=%q", rErr, string(log2))
	}
}

// TestSystemPowerShellScriptsSyntax validates all PowerShell scripts in scripts/
// and Go-generated update scripts with PowerShell's official AST parser.
func TestSystemPowerShellScriptsSyntax(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PowerShell AST check in -short mode")
	}

	// Write a generated updater script to temp so we verify its PS syntax too
	genDir := t.TempDir()
	genScript := filepath.Join(genDir, "generated-replace.ps1")
	scriptBody := updater.BuildReplaceScript(99999, `C:\App\OverwatchDualManager.exe`, `C:\Temp\new.exe`, strings.Repeat("a", 64), `C:\Temp\update.log`)
	if err := os.WriteFile(genScript, append([]byte{0xEF, 0xBB, 0xBF}, []byte(scriptBody)...), 0o600); err != nil {
		t.Fatal(err)
	}

	var psFiles []string
	psFiles = append(psFiles, genScript)
	entries, err := os.ReadDir("scripts")
	if err != nil {
		t.Fatalf("read scripts dir: %v", err)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".ps1") {
			abs, _ := filepath.Abs(filepath.Join("scripts", e.Name()))
			psFiles = append(psFiles, abs)
		}
	}

	out, err := parsePowerShellFiles(t, psFiles)
	if err != nil || strings.TrimSpace(out) != fmt.Sprintf("PS_AST_OK:%d", len(psFiles)) {
		t.Fatalf("PowerShell AST syntax validation failed: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(out))
}

// Pass file names strictly as data. Everything following powershell.exe -Command
// is command text, including any arguments appended after the script body.
func parsePowerShellFiles(t *testing.T, files []string) (string, error) {
	t.Helper()
	data, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	const psCheck = `
$ErrorActionPreference = 'Stop'
$paths = ConvertFrom-Json -InputObject $env:OW_DUAL_TEST_PS_FILES
$failed = @()
$parsed = 0
foreach ($p in $paths) {
  if (!(Test-Path -LiteralPath $p -PathType Leaf)) { throw "Missing script: $p" }
  $tokens = $null
  $errors = $null
  [void][System.Management.Automation.Language.Parser]::ParseFile($p, [ref]$tokens, [ref]$errors)
  $parsed++
  if ($errors -and $errors.Count -gt 0) {
    foreach ($e in $errors) {
      $failed += "$p (line $($e.Extent.StartLineNumber)): $($e.Message)"
    }
  }
}
if ($failed.Count -gt 0) {
  $failed -join [Environment]::NewLine | Write-Error
  exit 1
}
Write-Output ("PS_AST_OK:" + $parsed)
`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psCheck)
	cmd.Env = append(os.Environ(), "OW_DUAL_TEST_PS_FILES="+string(data))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestSystemPowerShellParserDoesNotRunFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PowerShell AST check in -short mode")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "测试 [1] & don't execute.ps1")
	if err := os.WriteFile(path, []byte(`[IO.File]::WriteAllText((Join-Path $PSScriptRoot 'executed'), 'unexpected')`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := parsePowerShellFiles(t, []string{path}); err != nil || strings.TrimSpace(out) != "PS_AST_OK:1" {
		t.Fatalf("valid fixture should parse once: %v, %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "executed")); !os.IsNotExist(err) {
		t.Fatalf("fixture executed or sentinel unreadable: %v", err)
	}
	if err := os.WriteFile(path, []byte("if ($true) {"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := parsePowerShellFiles(t, []string{path}); err == nil || !strings.Contains(out, "(line ") {
		t.Fatalf("invalid fixture should report a parse error: %v, %s", err, out)
	}
}
