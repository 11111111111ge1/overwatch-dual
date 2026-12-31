package winapi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWaitForIdleEnumerationFailure(t *testing.T) {
	queryFailure := errors.New("simulated process enumeration error")
	for _, failAt := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("lookup-%d", failAt), func(t *testing.T) {
			calls := 0
			list := func([]string) ([]ProcessInfo, error) {
				calls++
				if calls == failAt {
					return nil, queryFailure
				}
				if calls == 1 {
					return []ProcessInfo{{PID: 1, Name: "Agent.exe"}}, nil
				}
				return nil, nil
			}
			// autoClose=false ensures no real process/window interactions.
			err := waitForIdle(false, 2*time.Second, nil, list)
			if !errors.Is(err, queryFailure) || calls != failAt {
				t.Fatalf("must fail closed on query %d: calls=%d, error=%v", failAt, calls, err)
			}
		})
	}
}
func TestWritePSScriptBOMUnicode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "中文 [测试] '脚本'.ps1")
	source := "Write-Output '中文路径'"
	if err := WritePSScript(p, source); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != "\uFEFF"+source {
		t.Fatalf("expected UTF-8 BOM + exact payload, err=%v got=%q", err, got)
	}
}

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

func TestCopyFileReFSAndReplaceFileAtomic(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.bin")
	dst := filepath.Join(dir, "dst.bin")
	payload := []byte("hello-overwatch-dual-winapi-test")
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CopyFileReFS(src, dst); err != nil {
		t.Fatalf("CopyFileReFS failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("copied content mismatch: err=%v got=%q", err, string(got))
	}

	// ReplaceFileAtomic overwrites existing file atomically
	replacement := filepath.Join(dir, "new.bin")
	newPayload := []byte("replaced-content-v2")
	if err := os.WriteFile(replacement, newPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFileAtomic(replacement, dst); err != nil {
		t.Fatalf("ReplaceFileAtomic failed: %v", err)
	}
	got2, err := os.ReadFile(dst)
	if err != nil || string(got2) != string(newPayload) {
		t.Fatalf("replaced content mismatch: err=%v got=%q", err, string(got2))
	}
	if _, err := os.Stat(replacement); !os.IsNotExist(err) {
		t.Fatalf("expected source file to be moved away after ReplaceFileAtomic")
	}
}

func TestNamedMutexAndHelpers(t *testing.T) {
	name := fmt.Sprintf(`Local\OverwatchDualUnitTestMutex-%d`, os.Getpid())
	h, err := AcquireNamedMutex(name)
	if err != nil || h == 0 {
		t.Fatalf("AcquireNamedMutex failed: h=%v err=%v", h, err)
	}
	if other, err := AcquireNamedMutex(name); err == nil {
		ReleaseNamedMutex(other)
		t.Fatal("second acquisition while held must fail even on the same OS thread")
	}
	ReleaseNamedMutex(h)
	// Re-acquire after release should succeed
	h2, err := AcquireNamedMutex(name)
	if err != nil || h2 == 0 {
		t.Fatalf("re-acquire mutex failed: h=%v err=%v", h2, err)
	}
	ReleaseNamedMutex(h2)
	ReleaseNamedMutex(0) // nil-safe

	if got := escapePSSingleQuote("a'b''c"); got != "a''b''''c" {
		t.Errorf("escapePSSingleQuote = %q", got)
	}

	if mapDriveType(windows.DRIVE_FIXED) != "fixed" ||
		mapDriveType(windows.DRIVE_REMOVABLE) != "removable" ||
		mapDriveType(windows.DRIVE_REMOTE) != "remote" ||
		mapDriveType(windows.DRIVE_CDROM) != "cdrom" ||
		mapDriveType(windows.DRIVE_RAMDISK) != "ramdisk" ||
		mapDriveType(999) != "unknown" {
		t.Fatalf("mapDriveType mismatch")
	}

	ct, err := GetProcessCreationTime(uint32(os.Getpid()))
	if err != nil || ct.IsZero() {
		t.Fatalf("GetProcessCreationTime(self) failed: ct=%v err=%v", ct, err)
	}

	procs, err := ListMatchingProcesses([]string{"DefinitelyNotARunningProcessXYZ123.exe"})
	if err != nil || len(procs) != 0 {
		t.Fatalf("ListMatchingProcesses non-existent failed: procs=%+v err=%v", procs, err)
	}

	out, code, err := RunHiddenCommand("cmd.exe", "/c", "echo", "winapi-ok")
	if err != nil || code != 0 || !strings.Contains(out, "winapi-ok") {
		t.Fatalf("RunHiddenCommand echo failed: out=%q code=%d err=%v", out, code, err)
	}
	_, badCode, _ := RunHiddenCommand("cmd.exe", "/c", "exit", "7")
	if badCode != 7 {
		t.Fatalf("RunHiddenCommand exit code = %d, want 7", badCode)
	}
}
