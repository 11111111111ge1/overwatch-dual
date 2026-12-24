package refs

import (
	"path/filepath"
	"testing"

	"overwatch-dual-gui/internal/config"
	"overwatch-dual-gui/internal/winapi"
)

func TestExtractSeasonVersion(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2.26.0.1.156318N", "2.26"},
		{"2.26.0.1.156318", "2.26"},
		{"2.27.1.0.160123N", "2.27"},
		{"3.0.0.1.200000", "3.0"},
		{"invalid", ""},
		{"", ""},
	}
	for _, tc := range cases {
		got := ExtractSeasonVersion(tc.in)
		if got != tc.want {
			t.Errorf("ExtractSeasonVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCheckSeasonDedup(t *testing.T) {
	restoreRefsHooks(t)

	cfg := config.DefaultConfig()
	mockReFS := func(ready bool) {
		getVolumeInfoFn = func(driveRoot string) winapi.VolumeInfo {
			return winapi.VolumeInfo{
				Ready:       ready,
				DriveRoot:   driveRoot,
				FileSystem:  "ReFS",
				VolumeLabel: cfg.VolumeLabel,
			}
		}
	}

	t.Run("volume not mounted", func(t *testing.T) {
		mockReFS(false)
		st := CheckSeasonDedup(cfg)
		if st.Ready || st.NeedsDedup {
			t.Fatalf("expected Ready=false, NeedsDedup=false, got %+v", st)
		}
	})

	t.Run("missing global folder", func(t *testing.T) {
		base := t.TempDir()
		mockReFS(true)
		activeDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch") }
		cnDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-CN") }
		globalDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-Global") }
		writeBuildInfo(t, filepath.Join(base, "Overwatch"), "cn", "2.26.0.1.156318N")

		st := CheckSeasonDedup(cfg)
		if st.Ready || st.NeedsDedup {
			t.Fatalf("expected Ready=false when Global missing, got %+v", st)
		}
	})

	t.Run("different seasons does not need dedup", func(t *testing.T) {
		base := t.TempDir()
		mockReFS(true)
		activeDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch") }
		cnDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-CN") }
		globalDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-Global") }
		writeBuildInfo(t, filepath.Join(base, "Overwatch"), "cn", "2.26.0.1.156318N")
		writeBuildInfo(t, filepath.Join(base, "Overwatch-Global"), "kr", "2.27.0.1.160000")

		st := CheckSeasonDedup(cfg)
		if !st.Ready || st.BothSameSeason || st.NeedsDedup {
			t.Fatalf("unexpected status for different seasons: %+v", st)
		}
		if st.CNSeason != "2.26" || st.GlobalSeason != "2.27" {
			t.Errorf("unexpected parsed seasons: %+v", st)
		}
	})

	t.Run("same season never deduped needs dedup", func(t *testing.T) {
		base := t.TempDir()
		mockReFS(true)
		activeDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch") }
		cnDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-CN") }
		globalDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-Global") }
		writeBuildInfo(t, filepath.Join(base, "Overwatch"), "cn", "2.26.0.1.156318N")
		writeBuildInfo(t, filepath.Join(base, "Overwatch-Global"), "kr", "2.26.0.1.156318")

		c := cfg
		c.LastDedupSeason = ""
		st := CheckSeasonDedup(c)
		if !st.Ready || !st.BothSameSeason || !st.NeedsDedup {
			t.Fatalf("expected NeedsDedup=true, got %+v", st)
		}

		// Already deduped for 2.26 -> NeedsDedup=false
		c.LastDedupSeason = "2.26"
		st2 := CheckSeasonDedup(c)
		if !st2.Ready || !st2.BothSameSeason || st2.NeedsDedup {
			t.Fatalf("expected NeedsDedup=false when LastDedupSeason matches, got %+v", st2)
		}

		// Old LastDedupSeason 2.25 -> NeedsDedup=true
		c.LastDedupSeason = "2.25"
		st3 := CheckSeasonDedup(c)
		if !st3.NeedsDedup {
			t.Fatalf("expected NeedsDedup=true for new season 2.26 vs last 2.25, got %+v", st3)
		}
	})

	t.Run("unparseable version", func(t *testing.T) {
		base := t.TempDir()
		mockReFS(true)
		activeDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch") }
		cnDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-CN") }
		globalDirFn = func(config.Config) string { return filepath.Join(base, "Overwatch-Global") }
		writeBuildInfo(t, filepath.Join(base, "Overwatch"), "cn", "unknown")
		writeBuildInfo(t, filepath.Join(base, "Overwatch-Global"), "kr", "2.26.0.1.156318")

		st := CheckSeasonDedup(cfg)
		if !st.Ready || st.BothSameSeason || st.NeedsDedup {
			t.Fatalf("expected NeedsDedup=false for unparseable version, got %+v", st)
		}
	})
}
