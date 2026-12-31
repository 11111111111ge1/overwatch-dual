package refs

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"overwatch-dual-gui/internal/config"
)

var seasonPrefixRe = regexp.MustCompile(`^(\d+)\.(\d+)`)

// SeasonDedupStatus reports whether both CN & Global are on a new synchronized Major.Minor season.
type SeasonDedupStatus struct {
	StorageMode     string `json:"storageMode"`
	Ready           bool   `json:"ready"`
	CNVersion       string `json:"cnVersion"`
	GlobalVersion   string `json:"globalVersion"`
	CNSeason        string `json:"cnSeason"`
	GlobalSeason    string `json:"globalSeason"`
	BothSameSeason  bool   `json:"bothSameSeason"`
	LastDedupSeason string `json:"lastDedupSeason"`
	LastDedupTime   string `json:"lastDedupTime"`
	LastDedupBytes  int64  `json:"lastDedupBytes"`
	NeedsDedup      bool   `json:"needsDedup"`
	Message         string `json:"message"`
}

// DedupResult summarizes one completed ReFS block-clone deduplication pass.
type DedupResult struct {
	Season               string `json:"season"`
	CNVersion            string `json:"cnVersion"`
	GlobalVersion        string `json:"globalVersion"`
	ScannedFiles         int    `json:"scannedFiles"`
	SameSizeCandidates   int    `json:"sameSizeCandidates"`
	IdenticalFiles       int    `json:"identicalFiles"`
	DeduplicatedBytes    int64  `json:"deduplicatedBytes"`
	VolumeFreeDeltaBytes int64  `json:"volumeFreeDeltaBytes"`
	SkippedFiles         int    `json:"skippedFiles"`
}

var probeDedupCopyFn = probeDedupCopy

func probeDedupCopy(cfg config.Config) error {
	dir, err := os.MkdirTemp(cfg.EffectiveMountDir(), "dedup-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "probe.bin")
	buf := make([]byte, 16<<20)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	if err := os.WriteFile(src, buf, 0600); err != nil {
		return err
	}
	before := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	if err := copyFileReFSFn(src, filepath.Join(dir, "copy.bin")); err != nil {
		return err
	}
	after := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	if before == 0 || after == 0 || uint64Diff(before, after) > 4<<20 {
		return fmt.Errorf("无法确认当前系统的同卷复制能节省空间，未替换游戏文件")
	}
	return nil
}

// ExtractSeasonVersion extracts the leading Major.Minor version prefix, e.g.:
// "2.26.0.1.156318N" -> "2.26"
// "2.26.0.1.156318"  -> "2.26"
func ExtractSeasonVersion(version string) string {
	m := seasonPrefixRe.FindStringSubmatch(strings.TrimSpace(version))
	if len(m) == 3 {
		return m[1] + "." + m[2]
	}
	return ""
}

// locateCNAndGlobalDirs returns the verified CN and Global directory paths on the ReFS volume.
func locateCNAndGlobalDirs(cfg config.Config) (cnDir string, cnSt FolderStatus, glDir string, glSt FolderStatus, err error) {
	if _, err := AssertReFSVolume(cfg); err != nil {
		return "", FolderStatus{}, "", FolderStatus{}, err
	}
	if refsLayout(cfg) == "Unknown" {
		return "", FolderStatus{}, "", FolderStatus{}, fmt.Errorf("未确认完整的 ReFS 双服布局，禁止去重")
	}
	candidates := []string{activeDirFn(cfg), cnDirFn(cfg), globalDirFn(cfg)}
	for _, p := range candidates {
		st := ReadBuildInfo(p)
		if !st.Exists || st.Error != "" {
			continue
		}
		if st.Branch == cfg.CNBranch && cnDir == "" {
			cnDir = p
			cnSt = st
		} else if st.Branch == cfg.GlobalBranch && glDir == "" {
			glDir = p
			glSt = st
		}
	}
	if cnDir == "" || glDir == "" {
		return cnDir, cnSt, glDir, glSt, fmt.Errorf("未同时检测到有效的国服（%s）和国际服（%s）目录", cfg.CNBranch, cfg.GlobalBranch)
	}
	return cnDir, cnSt, glDir, glSt, nil
}

// CheckSeasonDedup compares CN & Global Major.Minor versions against cfg.LastDedupSeason.
func CheckSeasonDedup(cfg config.Config) SeasonDedupStatus {
	mode := DetectedStorageMode(cfg)
	if mode == "" {
		mode = cfg.EffectiveStorageModePref()
	}
	st := SeasonDedupStatus{
		StorageMode:     mode,
		LastDedupSeason: cfg.LastDedupSeason,
		LastDedupTime:   cfg.LastDedupTime,
		LastDedupBytes:  cfg.LastDedupBytes,
	}
	if mode == config.StorageModeDiff {
		st.Message = "当前为差分 VHDX 模式（NTFS 父子盘共享基线块），无需也不适用 ReFS 卷内块克隆去重"
		return st
	}
	_, cnSt, _, glSt, err := locateCNAndGlobalDirs(cfg)
	if err != nil {
		st.Message = err.Error()
		return st
	}
	st.Ready = true
	st.CNVersion = cnSt.Version
	st.GlobalVersion = glSt.Version
	st.CNSeason = ExtractSeasonVersion(cnSt.Version)
	st.GlobalSeason = ExtractSeasonVersion(glSt.Version)

	if st.CNSeason == "" || st.GlobalSeason == "" {
		st.Message = fmt.Sprintf("无法解析版本前两位（国服：%s / 国际服：%s）", st.CNVersion, st.GlobalVersion)
		return st
	}
	st.BothSameSeason = (st.CNSeason == st.GlobalSeason)
	if !st.BothSameSeason {
		st.Message = fmt.Sprintf("国服 (%s) 与国际服 (%s) 赛季版本尚未同步，等待另一服更新后再去重", st.CNSeason, st.GlobalSeason)
		return st
	}
	if cfg.LastDedupSeason != st.CNSeason {
		st.NeedsDedup = true
		if cfg.LastDedupSeason == "" {
			st.Message = fmt.Sprintf("双服已同步到 %s 赛季（尚未记录块克隆去重），可运行去重校验", st.CNSeason)
		} else {
			st.Message = fmt.Sprintf("检测到新赛季更新：%s → %s（双服已同步），建议执行块克隆去重", cfg.LastDedupSeason, st.CNSeason)
		}
	} else {
		st.Message = fmt.Sprintf("当前赛季 %s 已完成双服相同文件块克隆去重", st.CNSeason)
	}
	return st
}

// DeduplicateIdenticalFiles scans CN & Global directories on the ReFS volume,
// hashes all same-size files (>= 4 KiB), and re-clones identical files via Win32 CopyFileW + atomic MoveFileExW
// so both versions share physical ReFS blocks again after season patches.
func DeduplicateIdenticalFiles(cfg config.Config, logFn func(string)) (DedupResult, error) {
	res := DedupResult{}
	if DetectedStorageMode(cfg) == config.StorageModeDiff {
		return res, fmt.Errorf("当前为差分 VHDX 模式（NTFS），不支持 ReFS 块克隆去重")
	}
	if err := cfg.Validate(); err != nil {
		return res, err
	}

	unlock, err := lockDeployment(cfg)
	if err != nil {
		return res, err
	}
	defer unlock()
	if err := waitUntilIdleFn(cfg.AutoCloseBattleNet, 45*time.Second, logFn); err != nil {
		return res, err
	}

	cnDir, cnSt, glDir, glSt, err := locateCNAndGlobalDirs(cfg)
	if err != nil {
		return res, err
	}
	res.CNVersion = cnSt.Version
	res.GlobalVersion = glSt.Version
	cnSeason := ExtractSeasonVersion(cnSt.Version)
	glSeason := ExtractSeasonVersion(glSt.Version)
	if cnSeason != "" && cnSeason == glSeason {
		res.Season = cnSeason
	}

	logFn(fmt.Sprintf("开始双服相同文件 ReFS 块克隆去重：国服 %s (%s) vs 国际服 %s (%s)",
		cnSt.Version, filepath.Base(cnDir), glSt.Version, filepath.Base(glDir)))

	// Use the currently active folder as reference (dirA) and re-clone identical files in the inactive folder (dirB)
	dirA, dirB := cnDir, glDir
	if strings.EqualFold(glDir, activeDirFn(cfg)) {
		dirA, dirB = glDir, cnDir
	}

	// Build file map for dirA
	type fileMeta struct {
		fullPath string
		size     int64
	}
	mapA := make(map[string]fileMeta, 3000)
	err = filepath.WalkDir(dirA, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dirA, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mapA[strings.ToLower(rel)] = fileMeta{fullPath: p, size: info.Size()}
		return nil
	})
	if err != nil {
		return res, fmt.Errorf("扫描 %s 失败: %w", dirA, err)
	}

	// Collect same-size candidates in dirB (>= 4 KiB, skip .build.info / .product.db / .tmp)
	type candidate struct {
		rel   string
		pathA string
		pathB string
		size  int64
		mtime time.Time
	}
	var candidates []candidate
	err = filepath.WalkDir(dirB, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		res.ScannedFiles++
		rel, err := filepath.Rel(dirB, p)
		if err != nil {
			return err
		}
		lowBase := strings.ToLower(filepath.Base(p))
		if lowBase == ".build.info" || lowBase == ".product.db" || strings.HasSuffix(lowBase, ".owdedup.tmp") {
			res.SkippedFiles++
			return nil
		}
		metaA, ok := mapA[strings.ToLower(rel)]
		if !ok {
			return nil
		}
		infoB, err := d.Info()
		if err != nil {
			return err
		}
		if infoB.Size() != metaA.size || infoB.Size() < 4096 {
			return nil
		}
		candidates = append(candidates, candidate{
			rel:   rel,
			pathA: metaA.fullPath,
			pathB: p,
			size:  infoB.Size(),
			mtime: infoB.ModTime(),
		})
		return nil
	})
	if err != nil {
		return res, fmt.Errorf("扫描 %s 失败: %w", dirB, err)
	}

	res.SameSizeCandidates = len(candidates)
	logFn(fmt.Sprintf("扫描完成：共 %d 个文件，其中大小一致（≥4 KiB）的候选文件 %d 个，开始 SHA256 比对与块克隆…",
		res.ScannedFiles, res.SameSizeCandidates))

	// Check the actual CopyFileW path, which may differ from robocopy on
	// the same OS. Never count a successful copy as physical space saved.
	if len(candidates) > 0 {
		if err := probeDedupCopyFn(cfg); err != nil {
			return res, err
		}
	}
	freeBefore := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	nextCheck := time.Now()

	for i, c := range candidates {
		if !time.Now().Before(nextCheck) {
			if err := waitUntilIdleFn(false, 0, logFn); err != nil {
				return res, err
			}
			nextCheck = time.Now().Add(2 * time.Second)
		}
		hA, err := sha256File(c.pathA)
		if err != nil {
			return res, fmt.Errorf("计算哈希失败 (%s): %w", c.rel, err)
		}
		hB, err := sha256File(c.pathB)
		if err != nil {
			return res, fmt.Errorf("计算哈希失败 (%s): %w", c.rel, err)
		}
		if hA == hB {
			tmp, err := os.CreateTemp(filepath.Dir(c.pathB), "*.owdedup.tmp")
			if err != nil {
				return res, err
			}
			tmpPath := tmp.Name()
			if err := tmp.Close(); err != nil {
				_ = os.Remove(tmpPath)
				return res, err
			}
			if err := copyFileReFSFn(c.pathA, tmpPath); err != nil {
				_ = os.Remove(tmpPath)
				return res, fmt.Errorf("ReFS 块克隆失败 (%s): %w", c.rel, err)
			}
			fiTmp, err := os.Stat(tmpPath)
			if err != nil || fiTmp.Size() != c.size {
				_ = os.Remove(tmpPath)
				return res, fmt.Errorf("块克隆后文件大小校验失败 (%s)", c.rel)
			}
			current, statErr := os.Stat(c.pathB)
			hCopy, hashErr := sha256File(tmpPath)
			if statErr != nil || current.Size() != c.size || !current.ModTime().Equal(c.mtime) || hashErr != nil || hCopy != hB {
				_ = os.Remove(tmpPath)
				return res, fmt.Errorf("去重期间文件变化或副本校验失败 (%s)，已停止替换", c.rel)
			}
			_ = os.Chtimes(tmpPath, c.mtime, c.mtime)
			if err := replaceFileAtomicFn(tmpPath, c.pathB); err != nil {
				_ = os.Remove(tmpPath)
				return res, fmt.Errorf("原子替换去重文件失败 (%s): %w", c.rel, err)
			}
			res.IdenticalFiles++
			res.DeduplicatedBytes += c.size
		}
		if (i+1)%100 == 0 || i+1 == len(candidates) {
			logFn(fmt.Sprintf("去重校验进度：%d / %d（完全相同并已块克隆：%d 个，合计 %.2f GiB）",
				i+1, len(candidates), res.IdenticalFiles, float64(res.DeduplicatedBytes)/(1024*1024*1024)))
		}
	}

	freeAfter := getVolumeInfoFn(cfg.MountRoot()).FreeBytes
	if freeAfter >= freeBefore {
		res.VolumeFreeDeltaBytes = int64(freeAfter - freeBefore)
	} else {
		res.VolumeFreeDeltaBytes = -int64(freeBefore - freeAfter)
	}

	logFn(fmt.Sprintf("双服去重完成，已处理 %d 个相同文件，逻辑大小 %.2f GiB，卷可用空间变化 %+.2f GiB（含其他后台读写）",
		res.IdenticalFiles,
		float64(res.DeduplicatedBytes)/(1024*1024*1024),
		float64(res.VolumeFreeDeltaBytes)/(1024*1024*1024)))

	return res, nil
}
