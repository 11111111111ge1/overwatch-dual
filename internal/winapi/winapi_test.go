package winapi

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestGetVolumeInfoOrdinaryDirNotMounted(t *testing.T) {
	dir := t.TempDir()
	vol := GetVolumeInfo(dir)
	if vol.Ready {
		t.Fatalf("ordinary temp directory %q must NOT be reported as mounted volume: %+v", dir, vol)
	}
	if vol.MountPath != filepath.Clean(dir) {
		t.Errorf("MountPath = %q, want %q", vol.MountPath, filepath.Clean(dir))
	}
}

func TestGetHostVolumeInfoResolvesHostDrive(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nonexistent", "nested", "Mount")
	vol := GetHostVolumeInfo(dir)
	if !vol.Ready {
		t.Fatalf("expected host volume for %q to be Ready, got %+v", dir, vol)
	}
	if vol.FileSystem == "" || vol.TotalBytes == 0 {
		t.Fatalf("expected non-empty FileSystem and TotalBytes, got %+v", vol)
	}
}

func TestClassifyShellExecuteErr(t *testing.T) {
	if err := classifyShellExecuteErr(windows.ERROR_CANCELLED); !errors.Is(err, ErrUACCancelled) {
		t.Fatalf("expected ErrUACCancelled for ERROR_CANCELLED, got %v", err)
	}
	other := classifyShellExecuteErr(windows.ERROR_ACCESS_DENIED)
	if errors.Is(other, ErrUACCancelled) || other == nil {
		t.Fatalf("expected non-cancelled error for ACCESS_DENIED, got %v", other)
	}
}

func TestReadElevatedErrorLog(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "err.log")
	if got := readElevatedErrorLog(p); got != "" {
		t.Fatalf("expected empty string for missing log, got %q", got)
	}
	if err := os.WriteFile(p, []byte("\xef\xbb\xbf  Access denied 0x80070005  \r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readElevatedErrorLog(p); got != "Access denied 0x80070005" {
		t.Fatalf("unexpected decoded log: %q", got)
	}
	longText := strings.Repeat("a", 1500)
	if err := os.WriteFile(p, []byte(longText), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readElevatedErrorLog(p); len(got) > 1210 || !strings.HasSuffix(got, "…") {
		t.Fatalf("expected truncated error log, len=%d", len(got))
	}
}

func TestIsElevatedSmoke(t *testing.T) {
	_ = IsElevated()
}
