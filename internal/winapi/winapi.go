package winapi

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32               = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows         = modUser32.NewProc("EnumWindows")
	procGetWindowThreadPID  = modUser32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible     = modUser32.NewProc("IsWindowVisible")
	procPostMessageW        = modUser32.NewProc("PostMessageW")
	modShell32              = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW     = modShell32.NewProc("ShellExecuteExW")
	modKernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procCopyFileW           = modKernel32.NewProc("CopyFileW")
)

const (
	wmClose            = 0x0010
	seeMaskNoCloseProc = 0x00000040
	swHide             = 0
	swShowNormal       = 1
)

// CopyFileReFS calls Win32 CopyFileW, which automatically uses ReFS block cloning on same-volume copies.
func CopyFileReFS(src, dst string) error {
	srcPtr, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	dstPtr, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	r, _, callErr := procCopyFileW.Call(
		uintptr(unsafe.Pointer(srcPtr)),
		uintptr(unsafe.Pointer(dstPtr)),
		0, // bFailIfExists = FALSE
	)
	if r == 0 {
		return fmt.Errorf("CopyFileW 失败: %v", callErr)
	}
	return nil
}

// ReplaceFileAtomic atomically replaces dst with src using Win32 MoveFileExW(MOVEFILE_REPLACE_EXISTING).
func ReplaceFileAtomic(src, dst string) error {
	srcPtr, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	dstPtr, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(srcPtr, dstPtr, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

// ProcessInfo represents a running Windows process of interest.
type ProcessInfo struct {
	PID  uint32 `json:"pid"`
	Name string `json:"name"`
}

// VolumeInfo describes a Windows drive volume.
type VolumeInfo struct {
	Ready       bool   `json:"ready"`
	DriveRoot   string `json:"driveRoot"`
	FileSystem  string `json:"fileSystem"`
	VolumeLabel string `json:"volumeLabel"`
	TotalBytes  uint64 `json:"totalBytes"`
	FreeBytes   uint64 `json:"freeBytes"`
}

// ListMatchingProcesses enumerates processes matching any of the case-insensitive exe names (e.g., "Battle.net.exe").
func ListMatchingProcesses(names []string) ([]ProcessInfo, error) {
	want := make(map[string]struct{}, len(names))
	for _, n := range names {
		want[strings.ToLower(n)] = struct{}{}
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, err
	}
	var out []ProcessInfo
	for {
		exe := windows.UTF16ToString(entry.ExeFile[:])
		if _, ok := want[strings.ToLower(exe)]; ok {
			out = append(out, ProcessInfo{PID: entry.ProcessID, Name: exe})
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return out, nil
}

// CloseProcessMainWindows sends WM_CLOSE to visible top-level windows belonging to the given PIDs.
func CloseProcessMainWindows(pids []uint32) int {
	pidSet := make(map[uint32]struct{}, len(pids))
	for _, pid := range pids {
		pidSet[pid] = struct{}{}
	}
	closed := 0
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		var pid uint32
		procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if _, ok := pidSet[pid]; !ok {
			return 1
		}
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis != 0 {
			procPostMessageW.Call(hwnd, wmClose, 0, 0)
			closed++
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return closed
}

// GetVolumeInfo queries Windows volume label, filesystem, and free/total space without spawning shells.
func GetVolumeInfo(driveRoot string) VolumeInfo {
	if !strings.HasSuffix(driveRoot, `\`) {
		driveRoot += `\`
	}
	info := VolumeInfo{DriveRoot: driveRoot}
	rootPtr, err := windows.UTF16PtrFromString(driveRoot)
	if err != nil {
		return info
	}
	volName := make([]uint16, 256)
	fsName := make([]uint16, 256)
	var serial, maxComp, flags uint32
	err = windows.GetVolumeInformation(
		rootPtr,
		&volName[0], uint32(len(volName)),
		&serial, &maxComp, &flags,
		&fsName[0], uint32(len(fsName)),
	)
	if err != nil {
		return info
	}
	info.Ready = true
	info.VolumeLabel = windows.UTF16ToString(volName)
	info.FileSystem = windows.UTF16ToString(fsName)

	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(rootPtr, &freeAvail, &totalBytes, &totalFree); err == nil {
		info.FreeBytes = freeAvail
		info.TotalBytes = totalBytes
	}
	return info
}

// AcquireNamedMutex acquires a Windows named mutex immediately (non-blocking).
func AcquireNamedMutex(name string) (windows.Handle, error) {
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateMutex(nil, false, namePtr)
	if err != nil && err != windows.ERROR_ALREADY_EXISTS {
		return 0, err
	}
	waitRes, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		windows.CloseHandle(h)
		return 0, err
	}
	if waitRes != windows.WAIT_OBJECT_0 && waitRes != uint32(windows.WAIT_ABANDONED) {
		windows.CloseHandle(h)
		return 0, fmt.Errorf("另一个切换任务正在运行中，请稍候")
	}
	return h, nil
}

// ReleaseNamedMutex releases and closes a Windows named mutex.
func ReleaseNamedMutex(h windows.Handle) {
	if h != 0 {
		_ = windows.ReleaseMutex(h)
		_ = windows.CloseHandle(h)
	}
}

// RunElevatedPowerShell runs a PowerShell script file with UAC RunAs and waits for exit code.
func RunElevatedPowerShell(scriptPath string, args []string, hidden bool) (int, error) {
	sysDir, err := windows.GetSystemDirectory()
	psExe := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	if err == nil && sysDir != "" {
		cand := filepath.Join(sysDir, `WindowsPowerShell\v1.0\powershell.exe`)
		if _, err := exec.LookPath(cand); err == nil {
			psExe = cand
		}
	}
	var parts []string
	parts = append(parts, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", `"`+scriptPath+`"`)
	for _, a := range args {
		parts = append(parts, a)
	}
	params := strings.Join(parts, " ")

	verbPtr, _ := windows.UTF16PtrFromString("runas")
	filePtr, _ := windows.UTF16PtrFromString(psExe)
	paramPtr, _ := windows.UTF16PtrFromString(params)
	dirPtr, _ := windows.UTF16PtrFromString(filepath.Dir(scriptPath))

	show := int32(swShowNormal)
	if hidden {
		show = swHide
	}
	sei := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        seeMaskNoCloseProc,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramPtr,
		lpDirectory:  dirPtr,
		nShow:        show,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		return -1, fmt.Errorf("UAC 提权请求被取消或启动失败: %v", callErr)
	}
	defer windows.CloseHandle(sei.hProcess)
	_, _ = windows.WaitForSingleObject(sei.hProcess, windows.INFINITE)
	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return -1, err
	}
	return int(exitCode), nil
}

// LaunchDetached starts an executable cleanly without showing a console window.
func LaunchDetached(exePath string, args ...string) error {
	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	return cmd.Start()
}

// RunHiddenCommand executes a CLI tool (e.g. robocopy, powershell) without popping up a console window.
func RunHiddenCommand(exe string, args ...string) (string, int, error) {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			return string(out), -1, err
		}
	}
	return string(out), exitCode, nil
}

// RunElevatedCommand runs an arbitrary executable with UAC RunAs and waits for exit code.
func RunElevatedCommand(exePath string, args []string, hidden bool) (int, error) {
	params := strings.Join(args, " ")

	verbPtr, _ := windows.UTF16PtrFromString("runas")
	filePtr, _ := windows.UTF16PtrFromString(exePath)
	paramPtr, _ := windows.UTF16PtrFromString(params)
	dirPtr, _ := windows.UTF16PtrFromString(filepath.Dir(exePath))

	show := int32(swShowNormal)
	if hidden {
		show = swHide
	}
	sei := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        seeMaskNoCloseProc,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramPtr,
		lpDirectory:  dirPtr,
		nShow:        show,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		return -1, fmt.Errorf("UAC 提权请求被取消或启动失败: %v", callErr)
	}
	defer windows.CloseHandle(sei.hProcess)
	_, _ = windows.WaitForSingleObject(sei.hProcess, windows.INFINITE)
	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return -1, err
	}
	return int(exitCode), nil
}

// GetProcessCreationTime returns the creation timestamp of a running process by PID.
func GetProcessCreationTime(pid uint32) (time.Time, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return time.Time{}, err
	}
	defer windows.CloseHandle(h)

	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, err
	}
	return time.Unix(0, creation.Nanoseconds()), nil
}

// ForceKillProcesses forcefully terminates all processes matching the given executable names.
// It tries standard Win32 TerminateProcess first; if any process remains alive (e.g. running elevated),
// it falls back to elevated taskkill /F /T via UAC.
func ForceKillProcesses(names []string, logFn func(string)) (killed []string, stillAlive []string, err error) {
	initial, err := ListMatchingProcesses(names)
	if err != nil {
		return nil, nil, fmt.Errorf("枚举进程失败: %w", err)
	}
	if len(initial) == 0 {
		return nil, nil, nil
	}

	initialNames := map[string]bool{}
	for _, p := range initial {
		initialNames[p.Name] = true
		h, openErr := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, p.PID)
		if openErr != nil {
			continue
		}
		termErr := windows.TerminateProcess(h, 1)
		if termErr == nil {
			_, _ = windows.WaitForSingleObject(h, 2000)
		}
		_ = windows.CloseHandle(h)
	}

	time.Sleep(250 * time.Millisecond)
	remaining, _ := ListMatchingProcesses(names)
	if len(remaining) > 0 {
		seenRem := map[string]bool{}
		var taskkillArgs []string
		taskkillArgs = append(taskkillArgs, "/F", "/T")
		for _, p := range remaining {
			low := strings.ToLower(p.Name)
			if !seenRem[low] {
				seenRem[low] = true
				taskkillArgs = append(taskkillArgs, "/IM", p.Name)
			}
		}
		if logFn != nil {
			logFn("部分目标进程需要管理员权限才能结束，正在请求 UAC 提权执行强制关闭…")
		}
		sysDir, sysErr := windows.GetSystemDirectory()
		taskkillExe := `C:\Windows\System32\taskkill.exe`
		if sysErr == nil && sysDir != "" {
			taskkillExe = filepath.Join(sysDir, "taskkill.exe")
		}
		_, elevErr := RunElevatedCommand(taskkillExe, taskkillArgs, true)
		time.Sleep(350 * time.Millisecond)
		remaining, _ = ListMatchingProcesses(names)
		if len(remaining) > 0 && elevErr != nil {
			err = elevErr
		}
	}

	aliveSet := map[string]bool{}
	for _, p := range remaining {
		if !aliveSet[p.Name] {
			aliveSet[p.Name] = true
			stillAlive = append(stillAlive, p.Name)
		}
	}
	for name := range initialNames {
		if !aliveSet[name] {
			killed = append(killed, name)
		}
	}
	return killed, stillAlive, err
}

// WaitUntilIdle gracefully closes Battle.net (if autoClose) and waits for Battle.net/Launcher/Agent to exit.
// Never force-kills Overwatch.exe.
func WaitUntilIdle(autoClose bool, timeout time.Duration, logFn func(string)) error {
	ow, _ := ListMatchingProcesses([]string{"Overwatch.exe", "NeacLoader.exe"})
	if len(ow) > 0 {
		hasOW := false
		for _, p := range ow {
			if strings.EqualFold(p.Name, "Overwatch.exe") {
				hasOW = true
				break
			}
		}
		if hasOW {
			return fmt.Errorf("检测到《守望先锋》正在运行，请先退出游戏后再切换")
		}
		return fmt.Errorf("检测到 NeacLoader.exe 仍在后台运行（可能因授权失败卡在“正在游戏中”），请先点击侧边栏「强制关闭游戏」后再切换")
	}

	targetNames := []string{"Battle.net.exe", "Battle.net Launcher.exe", "Agent.exe", "Overwatch.exe"}
	alive, _ := ListMatchingProcesses(targetNames)
	if len(alive) == 0 {
		return nil
	}

	if autoClose {
		bnet, _ := ListMatchingProcesses([]string{"Battle.net.exe"})
		if len(bnet) > 0 {
			var pids []uint32
			for _, p := range bnet {
				pids = append(pids, p.PID)
			}
			closed := CloseProcessMainWindows(pids)
			if closed > 0 {
				logFn("已向战网主窗口发送优雅退出信号，等待战网与 Agent 写盘收尾…")
			} else {
				logFn("未检测到战网可见主窗口（可能最小化在系统托盘），请从托盘手动退出战网…")
			}
		}
	} else {
		logFn("请先从战网菜单完全退出战网客户端（非最小化），等待退出中…")
	}

	deadline := time.Now().Add(timeout)
	reportedAgentOnly := false
	for time.Now().Before(deadline) {
		alive, _ = ListMatchingProcesses(targetNames)
		if len(alive) == 0 {
			time.Sleep(350 * time.Millisecond)
			return nil
		}
		if !reportedAgentOnly {
			onlyAgent := true
			for _, p := range alive {
				if !strings.EqualFold(p.Name, "Agent.exe") {
					onlyAgent = false
					break
				}
			}
			if onlyAgent {
				logFn("战网主程序已退出，正在等待 Blizzard Agent 后台收尾（通常约 10~18 秒）…")
				reportedAgentOnly = true
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	seen := map[string]bool{}
	var still []string
	for _, p := range alive {
		if !seen[p.Name] {
			seen[p.Name] = true
			still = append(still, p.Name)
		}
	}
	return fmt.Errorf("等待 %d 秒后仍有进程未退出（%s），未修改任何目录或配置", int(timeout.Seconds()), strings.Join(still, ", "))
}
