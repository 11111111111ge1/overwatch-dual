package refs

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

// STORAGE_DEPENDENCY_INFO_TYPE_2 in virtdisk.h. Windows owns the string
// offsets in the result buffer, which stays alive while we copy the paths.
type storageDependency struct {
	flags, providerFlags, deviceID uint32
	vendorID                       windows.GUID
	level                          uint32
	device, host, volume, relative *uint16
}

type mountedImages struct {
	leaf, parent string
}

var (
	getStorageDependencyInformation = windows.NewLazySystemDLL("virtdisk.dll").NewProc("GetStorageDependencyInformation")
	mountedImagesFn                 = func(_ config.Config, vol winapi.VolumeInfo) (mountedImages, error) {
		return queryMountedImages(vol)
	}
)

// Open the volume root as a directory, without raw-device access. Query the
// actual backing files, including the parent of a differencing VHDX.
func queryMountedImages(vol winapi.VolumeInfo) (mountedImages, error) {
	if !vol.Ready || vol.VolumeGUID == "" {
		return mountedImages{}, fmt.Errorf("无法确认挂载卷 GUID")
	}
	root, err := windows.UTF16PtrFromString(vol.VolumeGUID)
	if err != nil {
		return mountedImages{}, err
	}
	h, err := windows.CreateFile(root, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return mountedImages{}, fmt.Errorf("无法打开挂载卷根目录：%w", err)
	}
	defer windows.CloseHandle(h)

	const hostVolumes = 1 // GET_STORAGE_DEPENDENCY_FLAG_HOST_VOLUMES
	for size := uint32(4096); size <= 1<<20; {
		buf := make([]byte, size)
		header := (*[2]uint32)(unsafe.Pointer(&buf[0]))
		header[0] = 2 // STORAGE_DEPENDENCY_INFO_VERSION_2
		var used uint32
		code, _, _ := getStorageDependencyInformation.Call(uintptr(h), hostVolumes, uintptr(size), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&used)))
		if windows.Errno(code) == windows.ERROR_INSUFFICIENT_BUFFER && used > size {
			size = used
			continue
		}
		if code != 0 {
			return mountedImages{}, fmt.Errorf("无法确认虚拟磁盘依赖：%w", windows.Errno(code))
		}
		if header[0] != 2 || header[1] == 0 || header[1] > 2 || 8+uintptr(header[1])*unsafe.Sizeof(storageDependency{}) > uintptr(size) {
			return mountedImages{}, fmt.Errorf("挂载卷的镜像依赖链不唯一或不受支持")
		}
		entries := unsafe.Slice((*storageDependency)(unsafe.Pointer(&buf[8])), int(header[1]))
		images, err := identifyImages(entries)
		runtime.KeepAlive(buf)
		return images, err
	}
	return mountedImages{}, fmt.Errorf("挂载卷依赖信息过长")
}

func identifyImages(entries []storageDependency) (mountedImages, error) {
	const parentFlag = 0x100 // DEPENDENT_DISK_FLAG_PARENT
	var images mountedImages
	for _, entry := range entries {
		host := windows.UTF16PtrToString(entry.host)
		rel := windows.UTF16PtrToString(entry.relative)
		if host == "" || rel == "" || !strings.EqualFold(filepath.Ext(rel), ".vhdx") {
			return mountedImages{}, fmt.Errorf("挂载卷未返回有效 VHDX 文件路径")
		}
		dst := &images.leaf
		if entry.flags&parentFlag != 0 {
			dst = &images.parent
		}
		if *dst != "" {
			return mountedImages{}, fmt.Errorf("挂载卷关联的镜像不唯一")
		}
		*dst = filepath.Join(host, rel)
	}
	if images.leaf == "" {
		return mountedImages{}, fmt.Errorf("挂载卷缺少当前镜像")
	}
	return images, nil
}

// MountedImagePath returns a volume-GUID based file path, not necessarily
// the drive-letter spelling in the configuration.
func MountedImagePath(vol winapi.VolumeInfo) (string, error) {
	images, err := queryMountedImages(vol)
	return images.leaf, err
}

func sameImage(actual, expected string) bool {
	if actual == "" || expected == "" {
		return false
	}
	if strings.EqualFold(filepath.Clean(actual), filepath.Clean(expected)) {
		return true
	}
	a, err := os.Stat(actual)
	if err != nil || !a.Mode().IsRegular() {
		return false
	}
	b, err := os.Stat(expected)
	return err == nil && os.SameFile(a, b)
}

// Identify the mounted child independently of .build.info and LastActiveMode.
// Both children can legitimately contain the same branch until first update.
func diffImageMode(cfg config.Config, vol winapi.VolumeInfo) (string, error) {
	if !vol.Ready || !strings.EqualFold(vol.FileSystem, "NTFS") || vol.VolumeLabel != cfg.VolumeLabel {
		return "", fmt.Errorf("挂载目录 %s 不是预期的 NTFS 差分卷", cfg.EffectiveMountDir())
	}
	img, err := mountedImagesFn(cfg, vol)
	if err != nil {
		return "", err
	}
	if img.parent == "" && sameImage(img.leaf, cfg.BaseVHDXPath()) {
		// Fail closed for inaccessible children as well as visible ones.
		for _, child := range []string{cfg.CNVHDXPath(), cfg.GlobalVHDXPath()} {
			if _, err := os.Lstat(child); !os.IsNotExist(err) {
				return "", fmt.Errorf("已存在或无法确认差分子盘，禁止使用基线盘")
			}
		}
		return "Base", nil
	}
	if !sameImage(img.parent, cfg.BaseVHDXPath()) {
		return "", fmt.Errorf("挂载卷的父盘与配置不匹配")
	}
	cn, gl := sameImage(img.leaf, cfg.CNVHDXPath()), sameImage(img.leaf, cfg.GlobalVHDXPath())
	if cn == gl {
		return "", fmt.Errorf("无法唯一确认挂载的差分子盘")
	}
	if cn {
		return "CN", nil
	}
	return "Global", nil
}

func AssertDiffImage(cfg config.Config, target string) (winapi.VolumeInfo, error) {
	vol := getVolumeInfoFn(cfg.MountRoot())
	mode, err := diffImageMode(cfg, vol)
	if err != nil {
		return vol, err
	}
	if target != "" && !strings.EqualFold(mode, target) {
		return vol, fmt.Errorf("实际挂载的差分盘为 %s，期望 %s", mode, target)
	}
	return vol, nil
}

func checkReFSImage(cfg config.Config, vol winapi.VolumeInfo) error {
	img, err := mountedImagesFn(cfg, vol)
	if err != nil {
		return err
	}
	if img.parent != "" || !sameImage(img.leaf, cfg.VHDXPath()) {
		return fmt.Errorf("挂载的卷与配置的 ReFS 镜像不匹配，请检查挂载目录")
	}
	return nil
}
