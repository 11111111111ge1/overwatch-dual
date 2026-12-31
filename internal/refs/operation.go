package refs

import (
	"path/filepath"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

// LockDeployment protects a standalone app operation against other instances
// mutating this deployment. Do not nest calls around refs operations, which
// acquire the same lock internally.
func LockDeployment(cfg config.Config) (func(), error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return lockDeployment(cfg)
}

// Lock both paths. Two configurations can refer to the same disk files
// through different mount directories, or compete for the same mount point.
func lockDeployment(cfg config.Config) (func(), error) {
	mount, err := winapi.AcquireNamedMutex("Global\\OverwatchDualMount-" + cfg.MutexKey())
	if err != nil {
		return nil, err
	}
	key := config.Config{MountDir: filepath.Clean(cfg.RuntimeDir)}
	disk, err := winapi.AcquireNamedMutex("Global\\OverwatchDualFiles-" + key.MutexKey())
	if err != nil {
		winapi.ReleaseNamedMutex(mount)
		return nil, err
	}
	return func() {
		winapi.ReleaseNamedMutex(disk)
		winapi.ReleaseNamedMutex(mount)
	}, nil
}

func writePSScript(path, script string) error {
	return winapi.WritePSScript(path, script)
}
