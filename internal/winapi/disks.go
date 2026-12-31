package winapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DiskInfo describes a logical Windows drive for the install wizard target picker.
type DiskInfo struct {
	Letter        string `json:"letter"`
	Root          string `json:"root"`
	Label         string `json:"label"`
	FileSystem    string `json:"fileSystem"`
	DriveType     string `json:"driveType"`
	MediaType     string `json:"mediaType"`
	TotalBytes    uint64 `json:"totalBytes"`
	FreeBytes     uint64 `json:"freeBytes"`
	IsSystem      bool   `json:"isSystem"`
	Selectable    bool   `json:"selectable"`
	Recommended   bool   `json:"recommended"`
	Badge         string `json:"badge"`
	DisableReason string `json:"disableReason"`
}

const minInstallFreeBytes uint64 = 200 * 1024 * 1024 * 1024 // 200 GiB

// ListDisks enumerates logical drives with filesystem, free space, and SSD/HDD media type.
func ListDisks() []DiskInfo {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}

	sysDrive := strings.ToUpper(strings.TrimSpace(os.Getenv("SystemDrive")))
	if sysDrive == "" {
		sysDrive = "C:"
	}

	mediaMap := queryDriveMediaTypes()

	disks := make([]DiskInfo, 0, 8)
	for i := 0; i < 26; i++ {
		if (mask & (1 << uint(i))) == 0 {
			continue
		}
		letter := fmt.Sprintf("%c:", 'A'+i)
		root := letter + `\`
		rootPtr, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}

		dt := windows.GetDriveType(rootPtr)
		driveType := mapDriveType(dt)

		var labelBuf [windows.MAX_PATH + 1]uint16
		var fsBuf [windows.MAX_PATH + 1]uint16
		var serial, maxComp, flags uint32
		_ = windows.GetVolumeInformation(rootPtr, &labelBuf[0], uint32(len(labelBuf)), &serial, &maxComp, &flags, &fsBuf[0], uint32(len(fsBuf)))
		label := windows.UTF16ToString(labelBuf[:])
		fs := windows.UTF16ToString(fsBuf[:])

		var freeBytesAvail, totalBytes, totalFree uint64
		if dt != windows.DRIVE_CDROM {
			_ = windows.GetDiskFreeSpaceEx(rootPtr, &freeBytesAvail, &totalBytes, &totalFree)
		}

		mediaType := mediaMap[letter]
		switch driveType {
		case "remote":
			mediaType = "REMOTE"
		case "removable":
			mediaType = "REMOVABLE"
		case "cdrom":
			mediaType = "CDROM"
		case "ramdisk":
			mediaType = "RAMDISK"
		default:
			if mediaType == "" {
				mediaType = "UNKNOWN"
			}
		}

		isSystem := strings.EqualFold(letter, sysDrive)
		info := DiskInfo{
			Letter:     letter,
			Root:       root,
			Label:      label,
			FileSystem: fs,
			DriveType:  driveType,
			MediaType:  mediaType,
			TotalBytes: totalBytes,
			FreeBytes:  freeBytesAvail,
			IsSystem:   isSystem,
			Selectable: true,
		}

		// Evaluate eligibility and badge
		if driveType == "remote" {
			info.Selectable = false
			info.Badge = "不推荐"
			info.DisableReason = "不支持远程/网络盘"
		} else if driveType == "cdrom" {
			info.Selectable = false
			info.Badge = "不推荐"
			info.DisableReason = "不支持光驱"
		} else if driveType == "removable" {
			info.Selectable = false
			info.Badge = "不推荐"
			info.DisableReason = "不支持移动磁盘"
		} else if driveType == "ramdisk" {
			info.Selectable = false
			info.Badge = "不推荐"
			info.DisableReason = "不支持内存盘"
		} else if !strings.EqualFold(fs, "NTFS") {
			info.Selectable = false
			info.Badge = "不支持"
			if fs == "" {
				info.DisableReason = "无法读取文件系统"
			} else {
				info.DisableReason = fmt.Sprintf("仅支持 NTFS（当前为 %s）", fs)
			}
		} else if freeBytesAvail < minInstallFreeBytes {
			info.Selectable = false
			info.Badge = "不可用"
			info.DisableReason = "可用空间不足 200 GiB"
		} else if mediaType == "SSD" && !isSystem {
			info.Recommended = true
			info.Badge = "推荐"
		} else if mediaType == "HDD" {
			info.Badge = "不推荐"
		}

		disks = append(disks, info)
	}
	return disks
}

func mapDriveType(dt uint32) string {
	switch dt {
	case windows.DRIVE_FIXED:
		return "fixed"
	case windows.DRIVE_REMOVABLE:
		return "removable"
	case windows.DRIVE_REMOTE:
		return "remote"
	case windows.DRIVE_CDROM:
		return "cdrom"
	case windows.DRIVE_RAMDISK:
		return "ramdisk"
	default:
		return "unknown"
	}
}

type psDiskMediaRow struct {
	Letter    string `json:"Letter"`
	MediaType string `json:"MediaType"`
}

// queryDriveMediaTypes queries Windows Storage module for SSD/HDD classification.
// Returns a map of "C:" -> "SSD"|"HDD"|"UNKNOWN". Safe to fail silently.
func queryDriveMediaTypes() map[string]string {
	out := map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	script := `
$ErrorActionPreference = 'SilentlyContinue'
$diskMap = @{}
Get-PhysicalDisk | ForEach-Object {
  $mt = [string]$_.MediaType
  if ($_.SpindleSpeed -eq 0 -and ($mt -eq 'Unspecified' -or [string]::IsNullOrEmpty($mt))) { $mt = 'SSD' }
  $diskMap[[string]$_.DeviceId] = $mt
}
$rows = @()
Get-Partition | Where-Object { $_.DriveLetter } | ForEach-Object {
  $mt = $diskMap[[string]$_.DiskNumber]
  if (-not $mt) { $mt = 'Unspecified' }
  $rows += [PSCustomObject]@{ Letter = ($_.DriveLetter + ':'); MediaType = $mt }
}
$rows | ConvertTo-Json -Compress
`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	raw, err := cmd.Output()
	if err != nil {
		return out
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return out
	}

	var rows []psDiskMediaRow
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
			return out
		}
	} else if strings.HasPrefix(trimmed, "{") {
		var single psDiskMediaRow
		if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
			return out
		}
		rows = append(rows, single)
	}

	for _, r := range rows {
		letter := strings.ToUpper(strings.TrimSpace(r.Letter))
		if letter == "" {
			continue
		}
		mt := strings.ToUpper(strings.TrimSpace(r.MediaType))
		switch mt {
		case "SSD":
			out[letter] = "SSD"
		case "HDD":
			out[letter] = "HDD"
		default:
			out[letter] = "UNKNOWN"
		}
	}
	return out
}

// Unused import guard for unsafe in case of future win32 struct calls
var _ = unsafe.Sizeof(0)
