package updater

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.0.0", "v1.0.1", -1},
		{"1.2.0", "v1.2.0", 0},
		{"v2.0.0", "v1.9.9", 1},
		{"v1.2.0-beta.1", "v1.2.0", -1},
		{"v1.2.0", "v1.2.0-beta.1", 1},
		{"v1.2", "v1.2.0", 0},
		{"dev", "v1.0.0", -1},
	}
	for _, tc := range cases {
		got := CompareSemver(tc.a, tc.b)
		if got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseSHA256Sums(t *testing.T) {
	validHash := strings.Repeat("a", 64)
	otherHash := strings.Repeat("b", 64)
	body := otherHash + "  other.zip\n" + validHash + "  *OverwatchDualManager.exe\n"
	got, err := ParseSHA256Sums(body, "OverwatchDualManager.exe")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != validHash {
		t.Fatalf("got %q, want %q", got, validHash)
	}

	// Single bare hash fallback
	got2, err := ParseSHA256Sums(validHash+"\n", "anything.exe")
	if err != nil || got2 != validHash {
		t.Fatalf("single hash fallback failed: got=%q err=%v", got2, err)
	}

	// Missing asset in multi-line checksum file
	if _, err := ParseSHA256Sums(body, "missing.exe"); err == nil {
		t.Fatalf("expected error for missing asset")
	}
}

func TestBuildCandidateURLs(t *testing.T) {
	raw := "https://github.com/owner/repo/releases/download/v1.0.0/app.exe"
	direct := BuildCandidateURLs(raw, "")
	if len(direct) != 1 || direct[0] != raw {
		t.Fatalf("direct urls mismatch: %v", direct)
	}
	withMirror := BuildCandidateURLs(raw, "https://gh-proxy.com")
	if len(withMirror) != 2 || withMirror[0] != "https://gh-proxy.com/"+raw || withMirror[1] != raw {
		t.Fatalf("mirror urls mismatch: %v", withMirror)
	}
}

func TestCheckForUpdateAndDownloadVerify(t *testing.T) {
	origVer := Version
	Version = "v1.0.0"
	defer func() { Version = origVer }()

	payload := append([]byte("MZ"), []byte("fake-pe-binary-content-for-update-test")...)
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/test/repo/releases/latest":
			rel := githubRelease{
				TagName:     "v1.1.0",
				Name:        "v1.1.0",
				Body:        "## 更新内容\n- 新增自动更新",
				HTMLURL:     "https://github.com/test/repo/releases/tag/v1.1.0",
				PublishedAt: "2027-01-01T00:00:00Z",
				Assets: []githubAsset{
					{
						Name:               "OverwatchDualManager.exe",
						Size:               int64(len(payload)),
						BrowserDownloadURL: srv.URL + "/download/OverwatchDualManager.exe",
					},
					{
						Name:               "SHA256SUMS.txt",
						Size:               100,
						BrowserDownloadURL: srv.URL + "/download/SHA256SUMS.txt",
					},
				},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/download/OverwatchDualManager.exe":
			_, _ = w.Write(payload)
		case "/download/SHA256SUMS.txt":
			_, _ = w.Write([]byte(hexSum + "  OverwatchDualManager.exe\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	opts := Options{
		Repo:       "test/repo",
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
	}
	res := CheckForUpdate(context.Background(), opts)
	if !res.Success || !res.HasUpdate || res.LatestVersion != "v1.1.0" {
		t.Fatalf("unexpected CheckForUpdate result: %+v", res)
	}

	dest := filepath.Join(t.TempDir(), "OverwatchDualManager.new.exe")
	var progressSeen bool
	gotHash, err := DownloadAndVerify(context.Background(), res, dest, opts, func(ev ProgressEvent) {
		if ev.Stage == "downloading" || ev.Stage == "verifying" {
			progressSeen = true
		}
	})
	if err != nil {
		t.Fatalf("DownloadAndVerify failed: %v", err)
	}
	if gotHash != hexSum {
		t.Fatalf("hash mismatch: got %q want %q", gotHash, hexSum)
	}
	if !progressSeen {
		t.Fatalf("expected progress events")
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("expected downloaded file to exist: %v", err)
	}

	// Tampered SHA256 should fail and remove staged file
	badRes := res
	badRes.ExpectedSHA256 = strings.Repeat("0", 64)
	badDest := filepath.Join(t.TempDir(), "bad.exe")
	if _, err := DownloadAndVerify(context.Background(), badRes, badDest, opts, nil); err == nil {
		t.Fatalf("expected SHA-256 mismatch error")
	}
	if _, err := os.Stat(badDest); !os.IsNotExist(err) {
		t.Fatalf("expected tampered file to be deleted")
	}
}

func TestBuildReplaceScript(t *testing.T) {
	script := BuildReplaceScript(1234, `C:\App\OverwatchDualManager.exe`, `C:\Temp\new.exe`, strings.Repeat("f", 64), `C:\Temp\update.log`)
	for _, mustContain := range []string{
		"$OldPid = 1234",
		"$BackupExe = \"$TargetExe.bak\"",
		"Get-UpdateSHA256",
		"Rolling back",
		"Start-Process -FilePath $TargetExe",
		"if ($child.HasExited)",
		"if ([DateTime]::UtcNow -ge $deadline)",
		"if ($backupReady)",
		"if ($canLaunch)",
		"Restored file verification failed",
		"Global\\OverwatchDual-Replace-",
		"Another updater is already replacing this target",
		"Local\\OverwatchDual-UpdateReady-$updateID",
	} {
		if !strings.Contains(script, mustContain) {
			t.Errorf("replace script missing %q", mustContain)
		}
	}
	ready := strings.Index(script, "$ready.WaitOne(")
	stable := strings.Index(script, "$child.WaitForExit(2000)")
	remove := strings.Index(script, "Remove-Item -LiteralPath $BackupExe")
	if ready < 0 || stable <= ready || remove <= stable || strings.Count(script, "Remove-Item -LiteralPath $BackupExe") != 1 {
		t.Fatal("backup must survive until the app has confirmed initialization and remained running")
	}
}

func TestConfirmUpdateReady(t *testing.T) {
	const key = "OW_DUAL_UPDATE_ID"
	t.Setenv(key, "")
	if err := ConfirmUpdateReady(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(key, "not-an-id")
	if err := ConfirmUpdateReady(); err == nil {
		t.Fatal("malformed event ID accepted")
	}
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(buf[:])
	t.Setenv(key, id)
	if err := ConfirmUpdateReady(); err == nil {
		t.Fatal("nonexistent startup event accepted")
	}
	name, err := windows.UTF16PtrFromString(`Local\OverwatchDual-UpdateReady-` + id)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateEvent(nil, 1, 0, name)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := ConfirmUpdateReady(); err != nil {
		t.Fatal(err)
	}
	if res, err := windows.WaitForSingleObject(h, 0); err != nil || res != windows.WAIT_OBJECT_0 {
		t.Fatalf("missing startup acknowledgement: %v, %v", res, err)
	}
	if os.Getenv(key) != "" {
		t.Fatal("startup event left in child environment")
	}
}

// Exercise the generated control flow with two inert text files. Substitute all
// process interactions so no executable is launched, stopped, or updated.
func TestReplaceScriptWithSimulatedApp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PowerShell updater simulation")
	}
	const simulated = `
Import-Module (Join-Path $PSHOME 'Modules\Microsoft.PowerShell.Utility\Microsoft.PowerShell.Utility.psd1') -ErrorAction Stop
function Get-SimulatedProcess { return $null }
function Start-SimulatedApp {
  param([string]$FilePath, [string]$WorkingDirectory, [switch]$PassThru)
  if (!$PassThru) { Write-Output "RELAUNCHED_OLD"; return }
  $p = [PSCustomObject]@{ HasExited = ($env:OW_TEST_PHASE -eq 'crashed') }
  $p | Add-Member ScriptMethod Dispose {}
  $p | Add-Member ScriptMethod CloseMainWindow { $this.HasExited = $true }
  $p | Add-Member ScriptMethod WaitForExit { return $this.HasExited }
  if ($env:OW_TEST_PHASE -in @('ready', 'ready-existing-backup', 'crashed-after-ready')) {
    $ev = [Threading.EventWaitHandle]::OpenExisting("Local\OverwatchDual-UpdateReady-$env:OW_DUAL_UPDATE_ID")
    [void]$ev.Set()
    $ev.Dispose()
    if ($env:OW_TEST_PHASE -eq 'crashed-after-ready') { $p.HasExited = $true }
  }
  return $p
}
`
	for _, phase := range []string{"ready", "ready-existing-backup", "crashed", "crashed-after-ready", "timeout", "bad-hash", "busy-update"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "模拟 [1] 'old'.txt")
			staged := filepath.Join(dir, "new.txt")
			log := filepath.Join(dir, "update.log")
			if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(staged, []byte("new"), 0o600); err != nil {
				t.Fatal(err)
			}
			if phase == "ready-existing-backup" {
				if err := os.WriteFile(target+".bak", []byte("older"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "busy-update" {
				name, err := windows.UTF16PtrFromString(updateMutexName(target))
				if err != nil {
					t.Fatal(err)
				}
				h, err := windows.CreateMutex(nil, false, name)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(h)
			}
			sum := sha256.Sum256([]byte("new"))
			expected := hex.EncodeToString(sum[:])
			if phase == "bad-hash" {
				expected = strings.Repeat("0", 64)
			}
			script := BuildReplaceScript(0, target, staged, expected, log)
			script = strings.NewReplacer(
				"Get-Process ", "Get-SimulatedProcess ",
				"Start-Process ", "Start-SimulatedApp ",
				"AddSeconds(60)", "AddSeconds(0)",
				"Remove-Item -LiteralPath $MyInvocation.MyCommand.Path", "# skip script cleanup",
			).Replace(script)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", simulated+script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "OW_TEST_PHASE="+phase)
			out, err := cmd.CombinedOutput()
			logData, _ := os.ReadFile(log)
			got, readErr := os.ReadFile(target)
			backup, backupErr := os.ReadFile(target + ".bak")
			if err != nil || readErr != nil {
				t.Fatalf("simulation failed: %v, %v, %s, %s", err, readErr, out, logData)
			}
			_, stagedErr := os.Stat(staged)
			switch phase {
			case "ready", "ready-existing-backup":
				if string(got) != "new" || !os.IsNotExist(stagedErr) || !strings.Contains(string(logData), "confirmed successful") {
					t.Fatalf("expected committed update: %s, %s", out, logData)
				}
				if phase == "ready-existing-backup" {
					if backupErr != nil || string(backup) != "older" {
						t.Fatal("preexisting backup was changed")
					}
				} else if !os.IsNotExist(backupErr) {
					t.Fatal("temporary backup was not removed")
				}
			case "busy-update":
				if string(got) != "old" || !os.IsNotExist(backupErr) || stagedErr != nil || strings.Contains(string(out), "RELAUNCHED_OLD") || !strings.Contains(string(logData), "Another updater is already replacing this target") {
					t.Fatalf("expected conflicting updater to abort without touching files: %s, %s", out, logData)
				}
			case "bad-hash":
				if string(got) != "old" || !os.IsNotExist(backupErr) || stagedErr != nil || !strings.Contains(string(out), "RELAUNCHED_OLD") || !strings.Contains(string(logData), "Staged binary SHA-256 mismatch") {
					t.Fatalf("expected pre-replacement rejection: %s, %s", out, logData)
				}
			default:
				why := map[string]string{"crashed": "exited before initialization", "crashed-after-ready": "exited immediately after initialization", "timeout": "Timed out waiting"}[phase]
				if string(got) != "old" || string(backup) != "old" || stagedErr != nil || !strings.Contains(string(out), "RELAUNCHED_OLD") || !strings.Contains(string(logData), why) || !strings.Contains(string(logData), "Rollback succeeded") {
					t.Fatalf("expected verified rollback and retained backup: %s, %s", out, logData)
				}
			}
		})
	}
}

func TestUpdaterEdgeCasesAndFallbacks(t *testing.T) {
	// GetBuildInfo default & override
	biDefault := GetBuildInfo("")
	if biDefault.Repo != DefaultRepo {
		t.Errorf("default repo = %q, want %q", biDefault.Repo, DefaultRepo)
	}
	biCustom := GetBuildInfo("custom/repo")
	if biCustom.Repo != "custom/repo" {
		t.Errorf("custom repo = %q, want custom/repo", biCustom.Repo)
	}

	// BuildCandidateURLs rejects non-http mirror
	raw := "https://github.com/a/b/releases/download/v1/app.exe"
	if got := BuildCandidateURLs(raw, "ftp://bad-mirror/"); len(got) != 1 || got[0] != raw {
		t.Errorf("expected invalid mirror to be ignored, got %v", got)
	}
	if got := BuildCandidateURLs("", "https://mirror/"); got != nil {
		t.Errorf("expected nil for empty url, got %v", got)
	}

	// CheckForUpdate error status codes & up-to-date & dev build & API digest
	origVer := Version
	defer func() { Version = origVer }()

	statusToServe := http.StatusNotFound
	bodyToServe := `{}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(statusToServe)
		_, _ = w.Write([]byte(bodyToServe))
	}))
	defer srv.Close()

	opts := Options{Repo: "test/repo", APIBaseURL: srv.URL, HTTPClient: srv.Client()}

	for _, code := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusTooManyRequests, http.StatusInternalServerError} {
		statusToServe = code
		res := CheckForUpdate(context.Background(), opts)
		if res.Success {
			t.Errorf("expected failure for HTTP %d, got %+v", code, res)
		}
	}

	// Already up-to-date + API sha256 digest
	Version = "v2.0.0"
	statusToServe = http.StatusOK
	digest := strings.Repeat("c", 64)
	bodyToServe = `{"tag_name":"v2.0.0","name":"Release 2.0","assets":[{"name":"OverwatchDualManager.exe","size":123,"browser_download_url":"https://example.com/app.exe","digest":"sha256:` + digest + `"}]}`
	res := CheckForUpdate(context.Background(), opts)
	if !res.Success || res.HasUpdate || res.ExpectedSHA256 != digest {
		t.Fatalf("unexpected up-to-date result: %+v", res)
	}

	// Dev build always flags HasUpdate=true
	Version = "dev"
	resDev := CheckForUpdate(context.Background(), opts)
	if !resDev.Success || !resDev.IsDevBuild || !resDev.HasUpdate {
		t.Fatalf("unexpected dev build result: %+v", resDev)
	}

	// FetchExpectedSHA256 rejects missing checksum URL when no digest
	if _, err := FetchExpectedSHA256(context.Background(), CheckResult{AssetName: "app.exe"}, opts); err == nil {
		t.Fatalf("expected error when neither ExpectedSHA256 nor ChecksumURL provided")
	}

	// DownloadAndVerify rejects missing DownloadURL
	if _, err := DownloadAndVerify(context.Background(), CheckResult{}, filepath.Join(t.TempDir(), "x.exe"), opts, nil); err == nil {
		t.Fatalf("expected error for empty DownloadURL")
	}

	// LaunchReplaceScript rejects non-PE file without launching PowerShell
	nonPE := filepath.Join(t.TempDir(), "not-pe.exe")
	_ = os.WriteFile(nonPE, []byte("PK\x03\x04zip-not-exe"), 0o600)
	if err := LaunchReplaceScript(filepath.Join(t.TempDir(), "target.exe"), nonPE, digest); err == nil || !strings.Contains(err.Error(), "MZ") {
		t.Fatalf("expected MZ header rejection, got: %v", err)
	}
	if err := LaunchReplaceScript(filepath.Join(t.TempDir(), "target.exe"), filepath.Join(t.TempDir(), "missing.exe"), digest); err == nil {
		t.Fatalf("expected missing staged file error")
	}
}
