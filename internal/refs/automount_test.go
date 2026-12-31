package refs

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func encodeUTF16LEWithBOM(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u)*2)
	out[0], out[1] = 0xFF, 0xFE
	for i, v := range u {
		binary.LittleEndian.PutUint16(out[2+i*2:], v)
	}
	return out
}

func TestParseScheduledTaskXMLAndStatus(t *testing.T) {
	restoreRefsHooks(t)

	sampleXML := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Settings>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>D:\Overwatch-Dual\OverwatchDualManager.exe</Command>
      <Arguments>--auto-mount --config "C:\Users\alice\AppData\Local\OverwatchDualRefs\config.json"</Arguments>
    </Exec>
  </Actions>
</Task>`

	t.Run("UTF-8 payload with UTF-16 declaration", func(t *testing.T) {
		doc, ok := parseScheduledTaskXML([]byte(sampleXML))
		if !ok || len(doc.Actions.Exec) != 1 {
			t.Fatalf("failed to parse XML: ok=%v doc=%+v", ok, doc)
		}
		if got := extractConfigArg(doc.Actions.Exec[0].Arguments); got != `C:\Users\alice\AppData\Local\OverwatchDualRefs\config.json` {
			t.Fatalf("extractConfigArg = %q", got)
		}
	})

	t.Run("UTF-16LE with BOM payload", func(t *testing.T) {
		doc, ok := parseScheduledTaskXML(encodeUTF16LEWithBOM(sampleXML))
		if !ok || len(doc.Actions.Exec) != 1 {
			t.Fatalf("failed to parse UTF-16LE XML: ok=%v doc=%+v", ok, doc)
		}
		if doc.Actions.Exec[0].Command != `D:\Overwatch-Dual\OverwatchDualManager.exe` {
			t.Fatalf("unexpected Command: %q", doc.Actions.Exec[0].Command)
		}
	})

	t.Run("matching exe and config sets NeedsUpdate=false", func(t *testing.T) {
		currentExePathFn = func() (string, error) { return `D:\Overwatch-Dual\OverwatchDualManager.exe`, nil }
		runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
			return sampleXML, 0, nil
		}
		st := GetAutoMountStatus(`C:\Users\alice\AppData\Local\OverwatchDualRefs\config.json`)
		if !st.Enabled || !st.ExeMatches || !st.ConfigMatches || st.NeedsUpdate {
			t.Fatalf("unexpected AutoMountStatus: %+v", st)
		}
	})

	t.Run("moved exe sets NeedsUpdate=true", func(t *testing.T) {
		currentExePathFn = func() (string, error) { return `E:\Moved\OverwatchDualManager.exe`, nil }
		runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
			return sampleXML, 0, nil
		}
		st := GetAutoMountStatus(`C:\Users\alice\AppData\Local\OverwatchDualRefs\config.json`)
		if !st.Enabled || st.ExeMatches || !st.NeedsUpdate {
			t.Fatalf("expected NeedsUpdate=true after exe moved, got %+v", st)
		}
	})

	t.Run("missing task returns Enabled=false", func(t *testing.T) {
		runHiddenCommandFn = func(exe string, args ...string) (string, int, error) {
			return "ERROR: The system cannot find the file specified.", 1, nil
		}
		st := GetAutoMountStatus(`C:\Users\alice\AppData\Local\OverwatchDualRefs\config.json`)
		if st.Enabled || st.NeedsUpdate {
			t.Fatalf("expected disabled status when task absent, got %+v", st)
		}
	})
}

func TestEnableAndDisableAutoMountTaskScripts(t *testing.T) {
	restoreRefsHooks(t)
	base := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.RuntimeDir = filepath.Join(base, "runtime")
	cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
	cfgPath := filepath.Join(base, "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	exePath := filepath.Join(base, "OverwatchDualManager.exe")
	_ = os.WriteFile(exePath, []byte("exe"), 0o600)
	currentExePathFn = func() (string, error) { return exePath, nil }
	if target, err := UpdateTargetExe(cfg); err != nil || target != exePath {
		t.Fatalf("portable update target: %q, %v", target, err)
	}

	var capturedEnable string
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		raw, _ := os.ReadFile(scriptPath)
		capturedEnable = string(raw)
		return 0, nil
	}
	if err := EnableAutoMountTask(cfg, cfgPath, func(string) {}); err != nil {
		t.Fatalf("EnableAutoMountTask failed: %v", err)
	}
	installed := filepath.Join(cfg.RuntimeDir, filepath.Base(exePath))
	if b, err := os.ReadFile(installed); err != nil || string(b) != "exe" {
		t.Fatalf("persistent executable missing: %v", err)
	}
	if target, err := UpdateTargetExe(cfg); err != nil || target != installed {
		t.Fatalf("installed update target: %q, %v", target, err)
	}
	for _, want := range []string{
		"$exePath = '" + escapePS(installed) + "'",
		"$workDir = '" + escapePS(cfg.RuntimeDir) + "'",
		"NT AUTHORITY\\SYSTEM",
		"-AtStartup",
		"Register-ScheduledTask",
		"--auto-mount --config",
		AutoMountTaskName,
	} {
		if !strings.Contains(capturedEnable, want) {
			t.Errorf("enable script missing %q:\n%s", want, capturedEnable)
		}
	}
	runHiddenCommandFn = func(string, ...string) (string, int, error) {
		return fmt.Sprintf(`<Task><Actions><Exec><Command>%s</Command><Arguments>--auto-mount --config "%s"</Arguments></Exec></Actions></Task>`, installed, cfgPath), 0, nil
	}
	if st := GetAutoMountStatus(cfgPath); !st.Enabled || st.NeedsUpdate || !st.ExeMatches {
		t.Fatalf("reading status from original download should target the installed copy: %+v", st)
	}
	if err := os.WriteFile(installed, []byte("newer"), 0o600); err != nil {
		t.Fatal(err)
	}
	capturedEnable = ""
	if err := EnableAutoMountTask(cfg, cfgPath, nil); err == nil || capturedEnable != "" {
		t.Fatal("should not overwrite a different binary or register the download path")
	}
	if b, err := os.ReadFile(installed); err != nil || string(b) != "newer" {
		t.Fatal("different installed binary was modified")
	}

	var capturedDisable string
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		raw, _ := os.ReadFile(scriptPath)
		capturedDisable = string(raw)
		return 0, nil
	}
	if err := DisableAutoMountTask(func(string) {}); err != nil {
		t.Fatalf("DisableAutoMountTask failed: %v", err)
	}
	if !strings.Contains(capturedDisable, "Unregister-ScheduledTask") || !strings.Contains(capturedDisable, AutoMountTaskName) {
		t.Errorf("disable script missing unregister command:\n%s", capturedDisable)
	}
}

func TestMountScriptsIncludeDirtyLogFallbackAndDanglingCleanup(t *testing.T) {
	restoreRefsHooks(t)
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }

	t.Run("ReFS MountVHDX uses diskpart fallback and dangling mount cleanup", func(t *testing.T) {
		base := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "refs-rt")
		cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
		_ = os.MkdirAll(cfg.RuntimeDir, 0o755)
		_ = os.WriteFile(cfg.VHDXPath(), []byte("vhdx"), 0o600)

		getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"}
		}
		mounted := false
		getVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: mounted, MountPath: path, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
		}
		var captured string
		runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
			raw, _ := os.ReadFile(scriptPath)
			captured = string(raw)
			mounted = true
			return 0, nil
		}
		if err := MountVHDX(cfg, func(string) {}); err != nil {
			t.Fatalf("MountVHDX failed: %v", err)
		}
		for _, want := range []string{
			"Attach-OverwatchVHDX",
			"attach vdisk",
			"diskpart.exe",
			"Clear-DanglingMountPoint",
			"mountvol.exe",
		} {
			if !strings.Contains(captured, want) {
				t.Errorf("ReFS MountVHDX script missing %q", want)
			}
		}
	})

	t.Run("Diff MountDiffVHDX uses diskpart fallback and dangling mount cleanup", func(t *testing.T) {
		base := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.RuntimeDir = filepath.Join(base, "diff-rt")
		cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
		_ = os.MkdirAll(cfg.RuntimeDir, 0o755)
		writeVHDXHeaderFixture(t, cfg.BaseVHDXPath())
		writeVHDXHeaderFixture(t, cfg.CNVHDXPath())
		writeVHDXHeaderFixture(t, cfg.GlobalVHDXPath())
		_ = os.WriteFile(cfg.DiffStatePath(), []byte(`{}`), 0o600)

		getHostVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: true, FileSystem: "NTFS"}
		}
		mounted := false
		getVolumeInfoFn = func(path string) winapi.VolumeInfo {
			return winapi.VolumeInfo{Ready: mounted, MountPath: path, FileSystem: "NTFS", VolumeLabel: cfg.VolumeLabel}
		}
		var captured string
		runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
			raw, _ := os.ReadFile(scriptPath)
			captured = string(raw)
			mounted = true
			return 0, nil
		}
		if err := MountDiffVHDX(cfg, "CN", func(string) {}); err != nil {
			t.Fatalf("MountDiffVHDX failed: %v", err)
		}
		for _, want := range []string{
			"Detach-OverwatchVHDX",
			"Attach-OverwatchVHDX",
			"attach vdisk",
			"detach vdisk",
			"Clear-DanglingMountPoint",
		} {
			if !strings.Contains(captured, want) {
				t.Errorf("MountDiffVHDX script missing %q", want)
			}
		}
	})
}

func TestRunUninstallMergesAutoMountIntoSingleUAC(t *testing.T) {
	restoreRefsHooks(t)
	base, _, _, _ := isolateWizardEnv(t)

	cfg := config.DefaultConfig()
	cfg.RuntimeDir = filepath.Join(base, "rt")
	cfg.MountDir = filepath.Join(cfg.RuntimeDir, "Mount")
	_ = os.MkdirAll(cfg.MountDir, 0o755)
	_ = os.WriteFile(cfg.VHDXPath(), []byte("vhdx"), 0o600)

	mounted := true
	getVolumeInfoFn = func(mountPath string) winapi.VolumeInfo {
		return winapi.VolumeInfo{Ready: mounted, MountPath: mountPath, FileSystem: "ReFS", VolumeLabel: cfg.VolumeLabel}
	}
	waitUntilIdleFn = func(bool, time.Duration, func(string)) error { return nil }
	getAutoMountStatusFn = func(string) AutoMountStatus { return AutoMountStatus{TaskName: AutoMountTaskName, Enabled: true} }

	uacCalls := 0
	var captured string
	runElevatedPowerShellFn = func(scriptPath string, args []string, hidden bool) (int, error) {
		uacCalls++
		raw, _ := os.ReadFile(scriptPath)
		captured = string(raw)
		mounted = false
		return 0, nil
	}

	res, err := RunUninstall(cfg, UninstallOptions{DismountVHDX: true, RemoveAutoMount: true}, func(string) {})
	if err != nil || !res.Success {
		t.Fatalf("RunUninstall failed: res=%+v err=%v", res, err)
	}
	if uacCalls != 1 {
		t.Fatalf("expected 1 merged UAC call for DismountVHDX+RemoveAutoMount, got %d", uacCalls)
	}
	if !strings.Contains(captured, "Unregister-ScheduledTask") || !strings.Contains(captured, "Detach-OverwatchVHDX") {
		t.Fatalf("expected merged script to both unregister task and detach VHDX:\n%s", captured)
	}
}
