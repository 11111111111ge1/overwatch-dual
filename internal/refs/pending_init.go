package refs

import (
	"encoding/json"
	"os"
	"strings"
	"time"

	"overwatch-dual-gui/internal/config"
)

// PendingInitState tracks which game version was cloned/differenced from a single source
// and is still waiting for Battle.net's first incremental update to turn its branch into the target branch.
type PendingInitState struct {
	PendingCN     bool   `json:"pendingCN"`
	PendingGlobal bool   `json:"pendingGlobal"`
	SeedVersion   string `json:"seedVersion,omitempty"` // "CN" | "Global"
	UpdatedAt     string `json:"updatedAt,omitempty"`
}

func readPendingInitState(cfg config.Config) PendingInitState {
	raw, err := os.ReadFile(cfg.PendingInitStatePath())
	if err != nil {
		return PendingInitState{}
	}
	var st PendingInitState
	if err := json.Unmarshal(raw, &st); err != nil {
		return PendingInitState{}
	}
	return st
}

func writePendingInitState(cfg config.Config, st PendingInitState) error {
	if !st.PendingCN && !st.PendingGlobal {
		if err := os.Remove(cfg.PendingInitStatePath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(cfg.PendingInitStatePath(), b, 0o600)
}

func (st PendingInitState) isPending(gameVersion string) bool {
	if strings.EqualFold(gameVersion, "CN") {
		return st.PendingCN
	}
	if strings.EqualFold(gameVersion, "Global") {
		return st.PendingGlobal
	}
	return false
}

func (st PendingInitState) seedBranch(cfg config.Config) string {
	if strings.EqualFold(st.SeedVersion, "Global") {
		return cfg.GlobalBranch
	}
	return cfg.CNBranch
}

func clearVersionPending(cfg config.Config, gameVersion string) error {
	st := readPendingInitState(cfg)
	changed := false
	if strings.EqualFold(gameVersion, "CN") && st.PendingCN {
		st.PendingCN = false
		changed = true
	}
	if strings.EqualFold(gameVersion, "Global") && st.PendingGlobal {
		st.PendingGlobal = false
		changed = true
	}
	if !changed {
		return nil
	}
	return writePendingInitState(cfg, st)
}
