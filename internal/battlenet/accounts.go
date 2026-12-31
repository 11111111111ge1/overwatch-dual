package battlenet

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SupportedRegions lists all 5 Battle.net regions in display order.
var SupportedRegions = []string{"CN", "TW", "KR", "US", "EU"}

// AccountEntry represents one (Account, Region) mapping in the local account book.
type AccountEntry struct {
	Account string `json:"account"`
	Region  string `json:"region"`
	Note    string `json:"note,omitempty"`
}

func DefaultAccountBookPath() string {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, "OverwatchDualRefs", "accounts.json")
}

// NormalizeRegion validates and upper-cases a Battle.net region code.
func NormalizeRegion(code string) (string, error) {
	c := strings.ToUpper(strings.TrimSpace(code))
	for _, r := range SupportedRegions {
		if r == c {
			return c, nil
		}
	}
	return "", fmt.Errorf("未知战网区服 %q（支持：CN, TW, KR, US, EU）", code)
}

// RegionLabel returns the Chinese display name for a Battle.net region code.
func RegionLabel(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "CN":
		return "国服"
	case "TW":
		return "亚服"
	case "KR":
		return "韩服"
	case "US":
		return "美服"
	case "EU":
		return "欧服"
	default:
		return strings.TrimSpace(code)
	}
}

// GameVersionForRegion maps a Battle.net region code to the ReFS game version ("CN" or "Global").
func GameVersionForRegion(regionCode string) string {
	if strings.EqualFold(strings.TrimSpace(regionCode), "CN") {
		return "CN"
	}
	return "Global"
}

// LoadAccountBook loads accounts.json; if absent, imports from BattleNetSwitcher/accounts.json, config defaults, or Battle.net.config.
func LoadAccountBook(bnetConfigPath, defaultCN, defaultGlobal, defaultGlobalRegion string) []AccountEntry {
	p := DefaultAccountBookPath()
	if raw, err := os.ReadFile(p); err == nil {
		var list []AccountEntry
		if err := json.Unmarshal(raw, &list); err == nil {
			return dedupeAndSortAccounts(list)
		}
	}

	var seeded []AccountEntry
	// 1. Try importing from BattleNetSwitcher accounts.json if present
	if appData := os.Getenv("APPDATA"); appData != "" {
		bnsPath := filepath.Join(appData, "BattleNetSwitcher", "accounts.json")
		if raw, err := os.ReadFile(bnsPath); err == nil {
			var legacy []struct {
				Email  string `json:"email"`
				Region string `json:"region"`
			}
			if err := json.Unmarshal(raw, &legacy); err == nil {
				for _, e := range legacy {
					if reg, err := NormalizeRegion(e.Region); err == nil && strings.TrimSpace(e.Email) != "" {
						seeded = append(seeded, AccountEntry{Account: strings.TrimSpace(e.Email), Region: reg})
					}
				}
			}
		}
	}
	// 2. Seed from configured CN / Global defaults
	if strings.TrimSpace(defaultCN) != "" {
		seeded = append(seeded, AccountEntry{Account: strings.TrimSpace(defaultCN), Region: "CN", Note: "国服默认"})
	}
	if strings.TrimSpace(defaultGlobal) != "" {
		reg := "TW"
		if r, err := NormalizeRegion(defaultGlobalRegion); err == nil {
			reg = r
		}
		seeded = append(seeded, AccountEntry{Account: strings.TrimSpace(defaultGlobal), Region: reg, Note: "国际服默认"})
	}
	// 3. Fallback to Battle.net.config if still empty
	if len(seeded) == 0 {
		st := ReadConfigState(bnetConfigPath)
		reg := "CN"
		if r, err := NormalizeRegion(st.SelectedRegion); err == nil {
			reg = r
		}
		for _, acc := range st.SavedAccounts {
			seeded = append(seeded, AccountEntry{Account: acc, Region: reg})
		}
	}

	seeded = dedupeAndSortAccounts(seeded)
	if len(seeded) > 0 {
		_ = SaveAccountBook(seeded)
	}
	return seeded
}

func SaveAccountBook(entries []AccountEntry) error {
	cleaned := dedupeAndSortAccounts(entries)
	p := DefaultAccountBookPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cleaned, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

func AddAccountEntry(entries []AccountEntry, account, regionCode, note string) ([]AccountEntry, bool, error) {
	acc := strings.TrimSpace(account)
	if acc == "" || strings.ContainsAny(acc, "\r\n\",") || len(acc) > 128 {
		return entries, false, fmt.Errorf("账号不能为空且不能包含逗号或换行")
	}
	reg, err := NormalizeRegion(regionCode)
	if err != nil {
		return entries, false, err
	}
	note = strings.TrimSpace(note)
	for i := range entries {
		if strings.EqualFold(entries[i].Account, acc) && strings.EqualFold(entries[i].Region, reg) {
			if note != "" && entries[i].Note != note {
				entries[i].Note = note
				return dedupeAndSortAccounts(entries), true, SaveAccountBook(entries)
			}
			return entries, false, nil
		}
	}
	entries = append(entries, AccountEntry{Account: acc, Region: reg, Note: note})
	entries = dedupeAndSortAccounts(entries)
	return entries, true, SaveAccountBook(entries)
}

func RemoveAccountEntry(entries []AccountEntry, account, regionCode string) ([]AccountEntry, bool, error) {
	acc := strings.TrimSpace(account)
	reg := strings.ToUpper(strings.TrimSpace(regionCode))
	var out []AccountEntry
	removed := false
	for _, e := range entries {
		if strings.EqualFold(e.Account, acc) && strings.EqualFold(e.Region, reg) {
			removed = true
			continue
		}
		out = append(out, e)
	}
	if !removed {
		return entries, false, nil
	}
	return dedupeAndSortAccounts(out), true, SaveAccountBook(out)
}

func UpdateAccountNote(entries []AccountEntry, account, regionCode, note string) ([]AccountEntry, bool, error) {
	acc := strings.TrimSpace(account)
	reg, err := NormalizeRegion(regionCode)
	if err != nil {
		return entries, false, err
	}
	note = strings.TrimSpace(note)
	found := false
	for i := range entries {
		if strings.EqualFold(entries[i].Account, acc) && strings.EqualFold(entries[i].Region, reg) {
			entries[i].Note = note
			found = true
			break
		}
	}
	if !found {
		return entries, false, fmt.Errorf("未找到账号：%s [%s]", acc, RegionLabel(reg))
	}
	cleaned := dedupeAndSortAccounts(entries)
	return cleaned, true, SaveAccountBook(cleaned)
}

func dedupeAndSortAccounts(list []AccountEntry) []AccountEntry {
	seen := map[string]int{}
	var out []AccountEntry
	for _, e := range list {
		acc := strings.TrimSpace(e.Account)
		reg, err := NormalizeRegion(e.Region)
		if acc == "" || err != nil {
			continue
		}
		key := strings.ToLower(acc) + "::" + reg
		if idx, exists := seen[key]; exists {
			if out[idx].Note == "" && strings.TrimSpace(e.Note) != "" {
				out[idx].Note = strings.TrimSpace(e.Note)
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, AccountEntry{Account: acc, Region: reg, Note: strings.TrimSpace(e.Note)})
	}
	regionOrder := map[string]int{"CN": 0, "TW": 1, "KR": 2, "US": 3, "EU": 4}
	sort.Slice(out, func(i, j int) bool {
		ri, ok1 := regionOrder[out[i].Region]
		if !ok1 {
			ri = 99
		}
		rj, ok2 := regionOrder[out[j].Region]
		if !ok2 {
			rj = 99
		}
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i].Account) < strings.ToLower(out[j].Account)
	})
	if out == nil {
		return []AccountEntry{}
	}
	return out
}
