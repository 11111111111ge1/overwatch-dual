package battlenet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// ConfigState represents the parsed Battle.net.config account & region state.
type ConfigState struct {
	Exists         bool     `json:"exists"`
	Path           string   `json:"path"`
	SavedAccounts  []string `json:"savedAccounts"`
	CurrentAccount string   `json:"currentAccount"`
	SelectedRegion string   `json:"selectedRegion"`
	Language       string   `json:"language"`
}

// ReadConfigState reads Battle.net.config without modifying it.
func ReadConfigState(configPath string) ConfigState {
	st := ConfigState{
		Path:           configPath,
		SelectedRegion: "CN",
		SavedAccounts:  []string{},
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return st
	}
	st.Exists = true

	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return st
	}

	if client, ok := root["Client"].(map[string]any); ok {
		if savedStr, ok := client["SavedAccountNames"].(string); ok {
			for _, part := range strings.Split(savedStr, ",") {
				t := strings.TrimSpace(part)
				if t != "" {
					st.SavedAccounts = append(st.SavedAccounts, t)
				}
			}
		}
		if len(st.SavedAccounts) > 0 {
			st.CurrentAccount = st.SavedAccounts[0]
		}
		if ls, ok := client["LoginSettings"].(map[string]any); ok {
			if sel, ok := ls["SelectedRegion"].(string); ok && strings.TrimSpace(sel) != "" {
				st.SelectedRegion = strings.ToUpper(strings.TrimSpace(sel))
			}
		}
	}

	// Find installed client language from any install-hash node if present
	for k, v := range root {
		if k == "Client" || k == "Games" {
			continue
		}
		if node, ok := v.(map[string]any); ok {
			if c, ok := node["Client"].(map[string]any); ok {
				if lang, ok := c["Language"].(string); ok && lang != "" {
					st.Language = lang
				}
			}
		}
	}
	return st
}

// SetConfigTarget backs up Battle.net.config to .backup and puts targetAccount first in SavedAccountNames + sets SelectedRegion.
func SetConfigTarget(configPath, targetAccount, regionCode string) (alreadyFirst bool, backupPath string, err error) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return false, "", fmt.Errorf("未找到 Battle.net.config: %w", err)
	}
	targetAccount = strings.TrimSpace(targetAccount)
	regionCode = strings.ToUpper(strings.TrimSpace(regionCode))

	backupPath = configPath + ".backup"
	if err := os.WriteFile(backupPath, raw, 0o600); err != nil {
		return false, "", fmt.Errorf("备份 Battle.net.config 失败: %w", err)
	}

	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return false, backupPath, fmt.Errorf("解析 Battle.net.config 失败: %w", err)
	}
	client, ok := root["Client"].(map[string]any)
	if !ok || client == nil {
		return false, backupPath, fmt.Errorf("Battle.net.config 缺少 Client 节点")
	}

	var existing []string
	if savedStr, ok := client["SavedAccountNames"].(string); ok {
		for _, part := range strings.Split(savedStr, ",") {
			t := strings.TrimSpace(part)
			if t != "" {
				existing = append(existing, t)
			}
		}
	}

	alreadyFirst = len(existing) > 0 && strings.EqualFold(existing[0], targetAccount)
	if !alreadyFirst {
		ordered := []string{targetAccount}
		for _, acc := range existing {
			if !strings.EqualFold(acc, targetAccount) {
				ordered = append(ordered, acc)
			}
		}
		client["SavedAccountNames"] = strings.Join(ordered, ",")
	}

	ls, ok := client["LoginSettings"].(map[string]any)
	if !ok || ls == nil {
		ls = map[string]any{}
		client["LoginSettings"] = ls
	}
	ls["AllowedRegions"] = "CN;US;EU;KR;TW"
	ls["AllowedLocales"] = "zhCN;deDE;enGB;enUS;esMX;esES;frFR;itIT;plPL;ptBR;ruRU;koKR;zhTW"
	ls["SelectedRegion"] = regionCode

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(root); err != nil {
		return alreadyFirst, backupPath, err
	}
	if err := os.WriteFile(configPath, buf.Bytes(), 0o600); err != nil {
		return alreadyFirst, backupPath, fmt.Errorf("写入 Battle.net.config 失败: %w", err)
	}
	return alreadyFirst, backupPath, nil
}
