package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		"Get-FileHash",
		"Rolling back",
		"Start-Process -FilePath $TargetExe",
	} {
		if !strings.Contains(script, mustContain) {
			t.Errorf("replace script missing %q", mustContain)
		}
	}
}
