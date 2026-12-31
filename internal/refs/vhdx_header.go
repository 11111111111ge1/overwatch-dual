package refs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"

	"golang.org/x/sys/windows"

	"overwatch-dual-gui/internal/config"
)

// A successful header check proves only that this file is structurally a
// VHDX at the header level, not that its payload or parent chain is valid.
// See MS-VHDX sections 2.2.1 and 2.2.2. No virtual disk is attached here.
func checkVHDXHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < 1<<20 {
		return fmt.Errorf("VHDX 头部不完整")
	}
	var magic [8]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil {
		return err
	}
	if string(magic[:]) != "vhdxfile" {
		return fmt.Errorf("VHDX 文件签名无效")
	}
	// One header may be invalid after an interrupted write. Only the valid
	// header with highest sequence number defines the current format.
	var best []byte
	var bestSeq uint64
	table := crc32.MakeTable(crc32.Castagnoli)
	for _, offset := range []int64{64 << 10, 128 << 10} {
		h := make([]byte, 4096)
		if _, err := f.ReadAt(h, offset); err != nil {
			continue
		}
		if string(h[:4]) != "head" {
			continue
		}
		expected := binary.LittleEndian.Uint32(h[4:8])
		clear(h[4:8])
		if crc32.Checksum(h, table) != expected {
			continue
		}
		seq := binary.LittleEndian.Uint64(h[8:16])
		if best == nil || seq > bestSeq {
			best, bestSeq = h, seq
		}
	}
	if best == nil || binary.LittleEndian.Uint16(best[66:68]) != 1 {
		return fmt.Errorf("VHDX 文件头校验失败或版本不受支持")
	}
	return nil
}

// Mounted backing files may deny direct reads. In that case only, a verified
// native volume dependency provides independent evidence for the mounted
// leaf and parent. An inaccessible unmounted image is never accepted.
func verifyDiffImageHeader(cfg config.Config, path string) error {
	err := checkVHDXHeader(path)
	if err == nil {
		return nil
	}
	if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	vol := getVolumeInfoFn(cfg.MountRoot())
	if _, identityErr := diffImageMode(cfg, vol); identityErr != nil {
		return err
	}
	img, identityErr := mountedImagesFn(cfg, vol)
	if identityErr == nil && (sameImage(img.leaf, path) || sameImage(img.parent, path)) {
		return nil
	}
	return err
}
