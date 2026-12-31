package battlenet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"overwatch-dual-gui/internal/config"
)

// ConfigState represents the parsed Battle.net.config account & region state.
type ConfigState struct {
	Exists         bool     `json:"exists"`
	Path           string   `json:"path"`
	SavedAccounts  []string `json:"savedAccounts"`
	CurrentAccount string   `json:"currentAccount"`
	SelectedRegion string   `json:"selectedRegion"`
	RegionExplicit bool     `json:"-"`
	Language       string   `json:"language"`
}

// ReadConfigState reads Battle.net.config without modifying it.
func ReadConfigState(configPath string) ConfigState {
	st := ConfigState{Path: configPath, SelectedRegion: "CN", SavedAccounts: []string{}}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return st
	}
	st.Exists = true
	root, _, existing, ls, err := parseConfig(raw)
	if err != nil {
		return st
	}
	st.SavedAccounts = existing
	if len(st.SavedAccounts) > 0 {
		st.CurrentAccount = st.SavedAccounts[0]
	}
	if sel, ok := ls["SelectedRegion"].(string); ok && strings.TrimSpace(sel) != "" {
		st.SelectedRegion = strings.ToUpper(strings.TrimSpace(sel))
		if reg, err := NormalizeRegion(sel); err == nil {
			st.SelectedRegion = reg
			st.RegionExplicit = true
		}
	}

	// Find installed client language from any install-hash node if present.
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

// parseConfig is deliberately shared by both reads and writes. A malformed
// account list or login settings node must not masquerade as a new login.
func parseConfig(raw []byte) (root, client map[string]any, existing []string, ls map[string]any, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&root) != nil {
		err = fmt.Errorf("Battle.net.config 不是有效的 JSON")
		return
	}
	client, _ = root["Client"].(map[string]any)
	if client == nil {
		err = fmt.Errorf("Battle.net.config 缺少 Client 节点")
		return
	}
	existing = []string{}
	if savedStr, ok := client["SavedAccountNames"].(string); ok {
		for _, part := range strings.Split(savedStr, ",") {
			t := strings.TrimSpace(part)
			if t != "" {
				if !validAccount(t) {
					err = fmt.Errorf("Battle.net.config 账号列表格式无效")
					return
				}
				existing = append(existing, t)
			}
		}
	} else if client["SavedAccountNames"] != nil {
		err = fmt.Errorf("Battle.net.config 账号列表格式无效")
		return
	}
	ls, _ = client["LoginSettings"].(map[string]any)
	if ls == nil && client["LoginSettings"] != nil {
		err = fmt.Errorf("Battle.net.config 登录设置格式无效")
		return
	}
	if ls != nil && ls["SelectedRegion"] != nil {
		if _, ok := ls["SelectedRegion"].(string); !ok {
			err = fmt.Errorf("Battle.net.config 区服字段格式无效")
			return
		}
	}
	return
}

func prepareConfigTarget(configPath, targetAccount, regionCode string) (raw, updated []byte, alreadyFirst bool, err error) {
	raw, err = os.ReadFile(configPath)
	if err != nil {
		err = fmt.Errorf("未找到 Battle.net.config: %w", err)
		return
	}
	targetAccount = strings.TrimSpace(targetAccount)
	if !validAccount(targetAccount) {
		err = fmt.Errorf("账号格式无效")
		return
	}
	regionCode, err = NormalizeRegion(regionCode)
	if err != nil {
		return
	}
	root, client, existing, ls, err := parseConfig(raw)
	if err != nil {
		return
	}
	alreadyFirst = len(existing) > 0 && strings.EqualFold(existing[0], targetAccount)
	const allowedRegions = "CN;US;EU;KR;TW"
	const allowedLocales = "zhCN;deDE;enGB;enUS;esMX;esES;frFR;itIT;plPL;ptBR;ruRU;koKR;zhTW"
	if alreadyFirst && ls["SelectedRegion"] == regionCode && ls["AllowedRegions"] == allowedRegions && ls["AllowedLocales"] == allowedLocales {
		// When nothing needs changing, leave the file and earlier backup untouched.
		return
	}
	if !alreadyFirst {
		ordered := []string{targetAccount}
		for _, acc := range existing {
			if !strings.EqualFold(acc, targetAccount) {
				ordered = append(ordered, acc)
			}
		}
		client["SavedAccountNames"] = strings.Join(ordered, ",")
	}
	if ls == nil {
		ls = map[string]any{}
		client["LoginSettings"] = ls
	}
	ls["AllowedRegions"] = allowedRegions
	ls["AllowedLocales"] = allowedLocales
	ls["SelectedRegion"] = regionCode

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err = enc.Encode(root); err != nil {
		return
	}
	updated = buf.Bytes()
	return
}

// ValidateConfigTarget checks the target and current Battle.net.config without writing.
// It allows the caller to stop before making storage changes if the config is invalid.
func ValidateConfigTarget(configPath, targetAccount, regionCode string) error {
	_, _, _, err := prepareConfigTarget(configPath, targetAccount, regionCode)
	return err
}

// SetConfigTarget backs up valid Battle.net.config before atomically changing its target.
func SetConfigTarget(configPath, targetAccount, regionCode string) (alreadyFirst bool, backupPath string, err error) {
	raw, updated, alreadyFirst, err := prepareConfigTarget(configPath, targetAccount, regionCode)
	if err != nil {
		return false, "", err
	}
	unchanged := func() error {
		now, err := os.ReadFile(configPath)
		if err != nil {
			return err
		}
		if !bytes.Equal(raw, now) {
			return fmt.Errorf("Battle.net.config 在操作期间发生变化，已停止写入")
		}
		return nil
	}
	if err := unchanged(); err != nil {
		return false, "", err
	}
	if updated == nil {
		return alreadyFirst, "", nil
	}
	backupPath = configPath + ".backup"
	if err := config.WriteFileAtomic(backupPath, raw); err != nil {
		return false, "", fmt.Errorf("备份 Battle.net.config 失败: %w", err)
	}
	if err := unchanged(); err != nil {
		return false, backupPath, err
	}
	if err := config.WriteFileAtomic(configPath, updated); err != nil {
		return alreadyFirst, backupPath, fmt.Errorf("写入 Battle.net.config 失败: %w", err)
	}
	return alreadyFirst, backupPath, nil
}
