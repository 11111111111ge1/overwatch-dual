package battlenet

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"overwatch-dual-gui/internal/config"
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
	if override := strings.TrimSpace(os.Getenv("OVERWATCH_DUAL_CONFIG_DIR")); override != "" {
		return filepath.Join(filepath.Clean(override), "accounts.json")
	}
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

// ReadAccountBook never imports accounts or creates files.
func ReadAccountBook() ([]AccountEntry, error) {
	raw, err := os.ReadFile(DefaultAccountBookPath())
	if err != nil {
		return nil, err
	}
	var list []AccountEntry
	if err := json.Unmarshal(raw, &list); err != nil || list == nil {
		return nil, fmt.Errorf("账号本格式错误，已保留原文件")
	}
	for _, entry := range list {
		if _, err := NormalizeRegion(entry.Region); err != nil || !validAccount(entry.Account) {
			return nil, fmt.Errorf("账号本含无效条目，已保留原文件")
		}
	}
	return dedupeAndSortAccounts(list), nil
}

// LoadAccountBook returns a read-only view, including suggested imports on first use.
func LoadAccountBook(bnetConfigPath, defaultCN, defaultGlobal, defaultGlobalRegion string) []AccountEntry {
	if list, err := ReadAccountBook(); !os.IsNotExist(err) {
		return list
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
					if reg, err := NormalizeRegion(e.Region); err == nil && validAccount(e.Email) {
						seeded = append(seeded, AccountEntry{Account: strings.TrimSpace(e.Email), Region: reg})
					}
				}
			}
		}
	}
	// 2. Seed from configured CN / Global defaults
	if validAccount(defaultCN) {
		seeded = append(seeded, AccountEntry{Account: strings.TrimSpace(defaultCN), Region: "CN", Note: "国服默认"})
	}
	if validAccount(defaultGlobal) {
		reg := "TW"
		if r, err := NormalizeRegion(defaultGlobalRegion); err == nil {
			reg = r
		}
		seeded = append(seeded, AccountEntry{Account: strings.TrimSpace(defaultGlobal), Region: reg, Note: "国际服默认"})
	}
	// 3. Fallback to Battle.net.config if still empty
	if len(seeded) == 0 {
		st := ReadConfigState(bnetConfigPath)
		// The saved list does not carry a per-account region. Only suggest
		// the first selected account in the explicit region; do not assign
		// the region of one account to every remembered account.
		if st.RegionExplicit && st.CurrentAccount != "" {
			seeded = append(seeded, AccountEntry{Account: st.CurrentAccount, Region: st.SelectedRegion})
		}
	}

	return dedupeAndSortAccounts(seeded)
}

func validAccount(account string) bool {
	acc := strings.TrimSpace(account)
	return acc != "" && len(acc) <= 128 && !strings.ContainsAny(acc, "\r\n\",\x00")
}

func SaveAccountBook(entries []AccountEntry) error {
	for _, entry := range entries {
		if _, err := NormalizeRegion(entry.Region); err != nil || !validAccount(entry.Account) {
			return fmt.Errorf("账号本含无效条目，已保留原文件")
		}
	}
	cleaned := dedupeAndSortAccounts(entries)
	p := DefaultAccountBookPath()
	if _, err := ReadAccountBook(); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cleaned, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(p, data)
}

func AddAccountEntry(entries []AccountEntry, account, regionCode, note string) ([]AccountEntry, bool, error) {
	acc := strings.TrimSpace(account)
	if !validAccount(acc) {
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
				next := append([]AccountEntry(nil), entries...)
				next[i].Note = note
				return persistAccountChanges(entries, next)
			}
			if _, err := os.Stat(DefaultAccountBookPath()); os.IsNotExist(err) {
				// A suggested import becomes persistent only on an explicit action.
				return persistAccountChanges(entries, entries)
			}
			return entries, false, nil
		}
	}
	next := append(append([]AccountEntry(nil), entries...), AccountEntry{Account: acc, Region: reg, Note: note})
	return persistAccountChanges(entries, next)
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
	return persistAccountChanges(entries, out)
}

func UpdateAccountNote(entries []AccountEntry, account, regionCode, note string) ([]AccountEntry, bool, error) {
	acc := strings.TrimSpace(account)
	reg, err := NormalizeRegion(regionCode)
	if err != nil {
		return entries, false, err
	}
	note = strings.TrimSpace(note)
	for i := range entries {
		if strings.EqualFold(entries[i].Account, acc) && strings.EqualFold(entries[i].Region, reg) {
			next := append([]AccountEntry(nil), entries...)
			next[i].Note = note
			return persistAccountChanges(entries, next)
		}
	}
	return entries, false, fmt.Errorf("未找到对应账号 [%s]", RegionLabel(reg))
}

func persistAccountChanges(previous, next []AccountEntry) ([]AccountEntry, bool, error) {
	if err := SaveAccountBook(next); err != nil {
		return previous, false, err
	}
	return dedupeAndSortAccounts(next), true, nil
}

func dedupeAndSortAccounts(list []AccountEntry) []AccountEntry {
	seen := map[string]int{}
	var out []AccountEntry
	for _, e := range list {
		acc := strings.TrimSpace(e.Account)
		reg, err := NormalizeRegion(e.Region)
		if !validAccount(acc) || err != nil {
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
