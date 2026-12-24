package battlenet

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

const (
	UnifiedAuthSubPath = `Software\Blizzard Entertainment\Battle.net\UnifiedAuth`
)

var (
	protectedSubKeys = map[string]bool{
		"encryptionkey": true,
		"cachedatabase": true,
		"identity":      true,
	}
	hex8Re = regexp.MustCompile(`^[0-9A-Fa-f]{8}$`)
)

// RegistryValueSnap matches BattleNet-Session.ps1 registry.json schema.
type RegistryValueSnap struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Value any    `json:"value"`
}

// RegistryKeySnap matches BattleNet-Session.ps1 registry.json schema.
type RegistryKeySnap struct {
	Name    string              `json:"name"`
	Values  []RegistryValueSnap `json:"values"`
	SubKeys []RegistryKeySnap   `json:"subKeys"`
}

// SnapshotManifest matches BattleNet-Session.ps1 manifest.json schemaVersion 2.
type SnapshotManifest struct {
	SchemaVersion          int      `json:"schemaVersion"`
	Account                string   `json:"account"`
	SafeAccount            string   `json:"safeAccount"`
	Region                 string   `json:"region"`
	UpdatedUtc             string   `json:"updatedUtc"`
	MachineName            string   `json:"machineName"`
	SourceUser             string   `json:"sourceUser"`
	RegistryRoot           string   `json:"registryRoot"`
	ProtectedRegistryPaths []string `json:"protectedRegistryPaths"`
	UnifiedAuthValueCount  int      `json:"unifiedAuthValueCount"`
	UnifiedAuthSubKeyCount int      `json:"unifiedAuthSubKeyCount"`
	UniqueIds              []string `json:"uniqueIds"`
	SavedAccountNames      []string `json:"savedAccountNames"`
}

// SnapshotSummary is returned to the UI (never exposes raw token bytes).
type SnapshotSummary struct {
	Account               string   `json:"account"`
	Region                string   `json:"region"`
	UnifiedAuthValueCount int      `json:"unifiedAuthValueCount"`
	UniqueIds             []string `json:"uniqueIds"`
	UpdatedUtc            string   `json:"updatedUtc"`
	DirectoryPath         string   `json:"directoryPath"`
}

// SafeAccountName matches SafeName.cs / BattleNet-Session.ps1.
func SafeAccountName(account string) string {
	s := strings.ToLower(strings.TrimSpace(account))
	if s == "" {
		return "default"
	}
	var sb strings.Builder
	for _, ch := range s {
		switch {
		case ch == '@':
			sb.WriteString("_at_")
		case (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '-' || ch == '_':
			sb.WriteRune(ch)
		default:
			sb.WriteByte('_')
		}
	}
	res := strings.Trim(sb.String(), ".-_")
	if res == "" {
		res = "default"
	}
	if len(res) > 100 {
		res = res[:100]
	}
	return res
}

func SnapshotDir(snapshotRoot, account, regionCode string) string {
	leaf := SafeAccountName(account) + "__" + strings.ToUpper(strings.TrimSpace(regionCode))
	return filepath.Join(snapshotRoot, leaf)
}

// CountLiveUnifiedAuthValues returns the number of UnifiedAuth values currently in HKCU (names only).
func CountLiveUnifiedAuthValues() (int, []string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, UnifiedAuthSubPath, registry.QUERY_VALUE)
	if err != nil {
		return 0, []string{}
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return 0, []string{}
	}
	sort.Strings(names)
	return len(names), names
}

// SaveSnapshot atomically exports HKCU\...\UnifiedAuth to snapshotRoot/<safeAccount>__<REGION>.
func SaveSnapshot(snapshotRoot, configPath, account, regionCode string) (SnapshotSummary, error) {
	account = strings.TrimSpace(account)
	regionCode = strings.ToUpper(strings.TrimSpace(regionCode))
	if account == "" || regionCode == "" {
		return SnapshotSummary{}, fmt.Errorf("账号和区服代码不能为空")
	}
	if _, err := os.Stat(configPath); err != nil {
		return SnapshotSummary{}, fmt.Errorf("未找到 Battle.net.config: %w", err)
	}
	if err := os.MkdirAll(snapshotRoot, 0o755); err != nil {
		return SnapshotSummary{}, err
	}

	finalDir := SnapshotDir(snapshotRoot, account, regionCode)
	tempDir := finalDir + ".tmp"
	_ = os.RemoveAll(tempDir)
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return SnapshotSummary{}, err
	}
	cleanupTemp := true
	defer func() {
		if cleanupTemp {
			_ = os.RemoveAll(tempDir)
		}
	}()

	var regSnap RegistryKeySnap
	k, err := registry.OpenKey(registry.CURRENT_USER, UnifiedAuthSubPath, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		regSnap = RegistryKeySnap{Name: "UnifiedAuth", Values: []RegistryValueSnap{}, SubKeys: []RegistryKeySnap{}}
	} else {
		regSnap = exportRegKey(k, "UnifiedAuth")
		k.Close()
	}

	seenID := map[string]bool{}
	var uniqueIds []string
	for _, v := range regSnap.Values {
		if hex8Re.MatchString(v.Name) && !seenID[v.Name] {
			seenID[v.Name] = true
			uniqueIds = append(uniqueIds, v.Name)
		}
	}
	for _, s := range regSnap.SubKeys {
		if hex8Re.MatchString(s.Name) && !seenID[s.Name] {
			seenID[s.Name] = true
			uniqueIds = append(uniqueIds, s.Name)
		}
	}
	if uniqueIds == nil {
		uniqueIds = []string{}
	}

	cfgState := ReadConfigState(configPath)
	host, _ := os.Hostname()
	user := os.Getenv("USERDOMAIN") + `\` + os.Getenv("USERNAME")
	nowUtc := time.Now().UTC().Format(time.RFC3339Nano)

	manifest := SnapshotManifest{
		SchemaVersion: 2,
		Account:       account,
		SafeAccount:   SafeAccountName(account),
		Region:        regionCode,
		UpdatedUtc:    nowUtc,
		MachineName:   host,
		SourceUser:    user,
		RegistryRoot:  `HKEY_CURRENT_USER\` + UnifiedAuthSubPath,
		ProtectedRegistryPaths: []string{
			`HKEY_CURRENT_USER\Software\Blizzard Entertainment\Battle.net\EncryptionKey`,
			`HKEY_CURRENT_USER\Software\Blizzard Entertainment\Battle.net\CacheDatabase`,
			`HKEY_CURRENT_USER\Software\Blizzard Entertainment\Battle.net\Identity`,
		},
		UnifiedAuthValueCount:  len(regSnap.Values),
		UnifiedAuthSubKeyCount: len(regSnap.SubKeys),
		UniqueIds:              uniqueIds,
		SavedAccountNames:      cfgState.SavedAccounts,
	}

	regBytes, err := json.MarshalIndent(regSnap, "", "  ")
	if err != nil {
		return SnapshotSummary{}, err
	}
	mfBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return SnapshotSummary{}, err
	}
	if err := os.WriteFile(filepath.Join(tempDir, "registry.json"), regBytes, 0o600); err != nil {
		return SnapshotSummary{}, err
	}
	if err := os.WriteFile(filepath.Join(tempDir, "manifest.json"), mfBytes, 0o600); err != nil {
		return SnapshotSummary{}, err
	}

	if _, err := os.Stat(finalDir); err == nil {
		if err := os.RemoveAll(finalDir); err != nil {
			return SnapshotSummary{}, fmt.Errorf("清理旧快照目录失败: %w", err)
		}
	}
	if err := os.Rename(tempDir, finalDir); err != nil {
		return SnapshotSummary{}, fmt.Errorf("原子替换快照目录失败: %w", err)
	}
	cleanupTemp = false

	return SnapshotSummary{
		Account:               account,
		Region:                regionCode,
		UnifiedAuthValueCount: len(regSnap.Values),
		UniqueIds:             uniqueIds,
		UpdatedUtc:            nowUtc,
		DirectoryPath:         finalDir,
	}, nil
}

// RestoreSnapshot restores UnifiedAuth from snapshotRoot/<safeAccount>__<REGION>.
// Default replace=false performs merge-safe upsert so other accounts' fresh tokens are preserved.
func RestoreSnapshot(snapshotRoot, account, regionCode string, replace bool) (bool, error) {
	finalDir := SnapshotDir(snapshotRoot, account, regionCode)
	regFile := filepath.Join(finalDir, "registry.json")
	raw, err := os.ReadFile(regFile)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	var snap RegistryKeySnap
	if err := json.Unmarshal(raw, &snap); err != nil {
		return false, fmt.Errorf("解析 registry.json 失败: %w", err)
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, UnifiedAuthSubPath, registry.ALL_ACCESS)
	if err != nil {
		return false, fmt.Errorf("打开 UnifiedAuth 注册表键失败: %w", err)
	}
	defer k.Close()

	if err := restoreRegKey(k, snap, replace); err != nil {
		return false, err
	}
	return true, nil
}

// ListSnapshots returns all valid snapshots stored in snapshotRoot.
func ListSnapshots(snapshotRoot string) []SnapshotSummary {
	entries, err := os.ReadDir(snapshotRoot)
	if err != nil {
		return []SnapshotSummary{}
	}
	var out []SnapshotSummary
	for _, e := range entries {
		if !e.IsDir() || strings.HasSuffix(strings.ToLower(e.Name()), ".tmp") {
			continue
		}
		dir := filepath.Join(snapshotRoot, e.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			continue
		}
		var m SnapshotManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		ids := m.UniqueIds
		if ids == nil {
			ids = []string{}
		}
		out = append(out, SnapshotSummary{
			Account:               m.Account,
			Region:                m.Region,
			UnifiedAuthValueCount: m.UnifiedAuthValueCount,
			UniqueIds:             ids,
			UpdatedUtc:            m.UpdatedUtc,
			DirectoryPath:         dir,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Account == out[j].Account {
			return out[i].Region < out[j].Region
		}
		return out[i].Account < out[j].Account
	})
	if out == nil {
		return []SnapshotSummary{}
	}
	return out
}

// RemoveSnapshot deletes a single (account, region) snapshot directory.
func RemoveSnapshot(snapshotRoot, account, regionCode string) error {
	dir := SnapshotDir(snapshotRoot, account, regionCode)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	return os.RemoveAll(dir)
}

func exportRegKey(k registry.Key, name string) RegistryKeySnap {
	snap := RegistryKeySnap{
		Name:    name,
		Values:  []RegistryValueSnap{},
		SubKeys: []RegistryKeySnap{},
	}
	if valNames, err := k.ReadValueNames(-1); err == nil {
		for _, vn := range valNames {
			_, valType, err := k.GetValue(vn, nil)
			if err != nil {
				continue
			}
			switch valType {
			case registry.BINARY, registry.NONE:
				if b, _, err := k.GetBinaryValue(vn); err == nil {
					kindStr := "REG_BINARY"
					if valType == registry.NONE {
						kindStr = "REG_NONE"
					}
					snap.Values = append(snap.Values, RegistryValueSnap{
						Name:  vn,
						Kind:  kindStr,
						Value: base64.StdEncoding.EncodeToString(b),
					})
				}
			case registry.SZ, registry.EXPAND_SZ:
				if s, _, err := k.GetStringValue(vn); err == nil {
					kindStr := "REG_SZ"
					if valType == registry.EXPAND_SZ {
						kindStr = "REG_EXPAND_SZ"
					}
					snap.Values = append(snap.Values, RegistryValueSnap{
						Name:  vn,
						Kind:  kindStr,
						Value: s,
					})
				}
			case registry.DWORD:
				if v, _, err := k.GetIntegerValue(vn); err == nil {
					snap.Values = append(snap.Values, RegistryValueSnap{
						Name:  vn,
						Kind:  "REG_DWORD",
						Value: int64(v),
					})
				}
			case registry.QWORD:
				if v, _, err := k.GetIntegerValue(vn); err == nil {
					snap.Values = append(snap.Values, RegistryValueSnap{
						Name:  vn,
						Kind:  "REG_QWORD",
						Value: int64(v),
					})
				}
			case registry.MULTI_SZ:
				if arr, _, err := k.GetStringsValue(vn); err == nil {
					snap.Values = append(snap.Values, RegistryValueSnap{
						Name:  vn,
						Kind:  "REG_MULTI_SZ",
						Value: arr,
					})
				}
			}
		}
	}
	if subNames, err := k.ReadSubKeyNames(-1); err == nil {
		for _, subName := range subNames {
			if protectedSubKeys[strings.ToLower(subName)] {
				continue
			}
			if sub, err := registry.OpenKey(k, subName, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS); err == nil {
				snap.SubKeys = append(snap.SubKeys, exportRegKey(sub, subName))
				sub.Close()
			}
		}
	}
	return snap
}

func deleteSubKeyTree(parent registry.Key, subName string) {
	if sub, err := registry.OpenKey(parent, subName, registry.ALL_ACCESS); err == nil {
		if children, err := sub.ReadSubKeyNames(-1); err == nil {
			for _, c := range children {
				if !protectedSubKeys[strings.ToLower(c)] {
					deleteSubKeyTree(sub, c)
				}
			}
		}
		sub.Close()
	}
	_ = registry.DeleteKey(parent, subName)
}

func restoreRegKey(target registry.Key, snap RegistryKeySnap, replace bool) error {
	if replace {
		if subNames, err := target.ReadSubKeyNames(-1); err == nil {
			for _, subName := range subNames {
				if !protectedSubKeys[strings.ToLower(subName)] {
					deleteSubKeyTree(target, subName)
				}
			}
		}
		if valNames, err := target.ReadValueNames(-1); err == nil {
			for _, vn := range valNames {
				_ = target.DeleteValue(vn)
			}
		}
	}
	for _, v := range snap.Values {
		switch v.Kind {
		case "REG_BINARY", "REG_NONE":
			s, _ := v.Value.(string)
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return fmt.Errorf("解码注册表二进制值 %s 失败: %w", v.Name, err)
			}
			if err := target.SetBinaryValue(v.Name, b); err != nil {
				return err
			}
		case "REG_EXPAND_SZ":
			s, _ := v.Value.(string)
			if err := target.SetExpandStringValue(v.Name, s); err != nil {
				return err
			}
		case "REG_DWORD":
			n := toUint64(v.Value)
			if err := target.SetDWordValue(v.Name, uint32(n)); err != nil {
				return err
			}
		case "REG_QWORD":
			n := toUint64(v.Value)
			if err := target.SetQWordValue(v.Name, n); err != nil {
				return err
			}
		case "REG_MULTI_SZ":
			var arr []string
			if list, ok := v.Value.([]any); ok {
				for _, item := range list {
					if s, ok := item.(string); ok {
						arr = append(arr, s)
					}
				}
			}
			if err := target.SetStringsValue(v.Name, arr); err != nil {
				return err
			}
		default:
			s, _ := v.Value.(string)
			if err := target.SetStringValue(v.Name, s); err != nil {
				return err
			}
		}
	}
	for _, sub := range snap.SubKeys {
		if protectedSubKeys[strings.ToLower(sub.Name)] {
			continue
		}
		child, _, err := registry.CreateKey(target, sub.Name, registry.ALL_ACCESS)
		if err != nil {
			return err
		}
		err = restoreRegKey(child, sub, replace)
		child.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func toUint64(v any) uint64 {
	switch t := v.(type) {
	case float64:
		if t < 0 {
			return 0
		}
		return uint64(t)
	case int64:
		if t < 0 {
			return 0
		}
		return uint64(t)
	case int:
		if t < 0 {
			return 0
		}
		return uint64(t)
	default:
		return 0
	}
}
