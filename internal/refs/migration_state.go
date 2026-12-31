package refs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

// Keep the ReFS migration record on the volume so moving/reinstalling the
// manager cannot turn an interrupted copy into an apparently legacy install.
func refsMigrationPath(cfg config.Config) string {
	return filepath.Join(cfg.EffectiveMountDir(), ".overwatch-dual-migration.json")
}

func migrationRecord(cfg config.Config, path string) (complete, missing bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, os.IsNotExist(err)
	}
	var st diffMigrationState
	if json.Unmarshal(raw, &st) != nil || st.CNBranch != cfg.CNBranch || st.GlobalBranch != cfg.GlobalBranch {
		return false, false
	}
	when, err := time.Parse(time.RFC3339, st.MigratedAt)
	return err == nil && !when.IsZero(), false
}

func writeMigrationRecord(cfg config.Config, path string, complete bool) error {
	st := diffMigrationState{CNBranch: cfg.CNBranch, GlobalBranch: cfg.GlobalBranch}
	if complete {
		st.MigratedAt = time.Now().UTC().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeStateFile(path, data)
}

func writeStateFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ow-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return winapi.ReplaceFileAtomic(f.Name(), path)
}

func pendingBranchMatches(cfg config.Config, pending PendingInitState, folder FolderStatus, mode string) bool {
	if !folder.Exists || folder.Error != "" {
		return false
	}
	branch := cfg.CNBranch
	if mode == "Global" {
		branch = cfg.GlobalBranch
	}
	return folder.Branch == branch || pending.isPending(mode) && folder.Branch == pending.seedBranch(cfg)
}

// The missing standby folder identifies the active side even when both
// copies still contain the same seed branch. A valid legacy install has one
// active and exactly one standby directory. A partial new install has an
// explicit unfinished record, which never qualifies as a legacy deployment.
func refsLayout(cfg config.Config) string {
	if complete, missing := migrationRecord(cfg, refsMigrationPath(cfg)); !complete && !missing {
		return "Unknown"
	}
	pending, err := loadPendingInitState(cfg)
	if err != nil {
		return "Unknown"
	}
	active := ReadBuildInfo(activeDirFn(cfg))
	cn := ReadBuildInfo(cnDirFn(cfg))
	global := ReadBuildInfo(globalDirFn(cfg))
	if !cn.Exists && pendingBranchMatches(cfg, pending, active, "CN") && pendingBranchMatches(cfg, pending, global, "Global") {
		return "CN"
	}
	if !global.Exists && pendingBranchMatches(cfg, pending, active, "Global") && pendingBranchMatches(cfg, pending, cn, "CN") {
		return "Global"
	}
	return "Unknown"
}

func IsReFSMigrated(cfg config.Config) bool {
	if _, err := AssertReFSVolume(cfg); err != nil {
		return false
	}
	return refsLayout(cfg) != "Unknown"
}

func ActiveGameMode(cfg config.Config, vol winapi.VolumeInfo) string {
	if !vol.Ready || vol.VolumeLabel != cfg.VolumeLabel {
		return "Unknown"
	}
	if strings.EqualFold(vol.FileSystem, "ReFS") && checkReFSImage(cfg, vol) == nil {
		return refsLayout(cfg)
	}
	if !IsDiffMigrated(cfg) {
		return "Unknown"
	}
	mode, err := diffImageMode(cfg, vol)
	if err != nil || mode == "Base" {
		return "Unknown"
	}
	pending, err := loadPendingInitState(cfg)
	if err != nil || !pendingBranchMatches(cfg, pending, ReadBuildInfo(activeDirFn(cfg)), mode) {
		return "Unknown"
	}
	return mode
}

// Old deployments have no on-volume record. Recovery of two inactive
// directories is safe only with explicit evidence of a finished migration.
func checkSwitchableReFS(cfg config.Config) error {
	complete, missing := migrationRecord(cfg, refsMigrationPath(cfg))
	if !complete && (!missing || refsLayout(cfg) == "Unknown") {
		return fmt.Errorf("无法确认 ReFS 迁移完整，已保留现有数据。请核对双服目录，或选择新运行目录重新迁移")
	}
	return nil
}
