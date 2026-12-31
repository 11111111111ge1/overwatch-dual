package battlenet

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	UnifiedAuthSubPath = `Software\Blizzard Entertainment\Battle.net\UnifiedAuth`
)

var (
	snapshotMu       sync.Mutex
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
	identity := strings.ToLower(strings.TrimSpace(account)) + "\x00" + strings.ToUpper(strings.TrimSpace(regionCode))
	return filepath.Join(snapshotRoot, fmt.Sprintf("account-%x", sha256.Sum256([]byte(identity))))
}

func legacySnapshotDir(root, account, region string) string {
	return filepath.Join(root, SafeAccountName(account)+"__"+region)
}

func regularPath(path string, dir bool) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil {
		return err
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (dir && !fi.IsDir()) || (!dir && !fi.Mode().IsRegular()) {
		return fmt.Errorf("快照路径无效或为链接：%s", path)
	}
	return nil
}

// Verify the directory and manifest together. A legacy name alone can identify multiple accounts.
func readManifest(root, dir string) (SnapshotManifest, error) {
	var m SnapshotManifest
	if !filepath.IsAbs(root) || !strings.EqualFold(filepath.Clean(root), filepath.Dir(filepath.Clean(dir))) {
		return m, fmt.Errorf("快照目录不属于当前快照根目录")
	}
	for _, p := range []string{root, dir} {
		if err := regularPath(p, true); err != nil {
			return m, err
		}
	}
	path := filepath.Join(dir, "manifest.json")
	if err := regularPath(path, false); err != nil {
		return m, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	reg, err := NormalizeRegion(m.Region)
	if err != nil || !validAccount(m.Account) || m.SchemaVersion != 2 ||
		(!strings.EqualFold(dir, SnapshotDir(root, m.Account, reg)) && !strings.EqualFold(dir, legacySnapshotDir(root, m.Account, reg))) {
		return m, fmt.Errorf("快照清单与目录不匹配")
	}
	if _, err := time.Parse(time.RFC3339Nano, m.UpdatedUtc); err != nil || m.UnifiedAuthValueCount < 0 || m.UnifiedAuthSubKeyCount < 0 {
		return m, fmt.Errorf("快照清单时间或计数无效")
	}
	m.Account = strings.TrimSpace(m.Account)
	m.Region = reg
	return m, nil
}

func findSnapshot(root, account, region string) (string, SnapshotManifest, error) {
	var empty SnapshotManifest
	reg, err := NormalizeRegion(region)
	if err != nil || !validAccount(account) || !filepath.IsAbs(root) {
		return "", empty, fmt.Errorf("快照路径、账号或区服无效")
	}
	var bestDir string
	var best SnapshotManifest
	var bestTime time.Time
	for _, dir := range []string{SnapshotDir(root, account, reg), legacySnapshotDir(root, account, reg)} {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			continue
		}
		m, err := readManifest(root, dir)
		if err != nil {
			return "", empty, fmt.Errorf("无法确认快照归属：%w", err)
		}
		if m.Region != reg || !strings.EqualFold(m.Account, strings.TrimSpace(account)) {
			if bestDir != "" {
				// The hashed match is authoritative; a legacy collision belongs elsewhere.
				continue
			}
			return "", empty, fmt.Errorf("快照清单账号或区服与目标不匹配，已保留原文件")
		}
		updated, _ := time.Parse(time.RFC3339Nano, m.UpdatedUtc)
		if bestDir == "" || updated.After(bestTime) {
			bestDir, best, bestTime = dir, m, updated
		}
	}
	return bestDir, best, nil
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

// SaveSnapshot publishes only a complete snapshot for the active account.
func SaveSnapshot(snapshotRoot, configPath, account, regionCode string) (SnapshotSummary, error) {
	snapshotMu.Lock()
	defer snapshotMu.Unlock()
	account = strings.TrimSpace(account)
	regionCode, err := NormalizeRegion(regionCode)
	if err != nil || !validAccount(account) || !filepath.IsAbs(snapshotRoot) {
		return SnapshotSummary{}, fmt.Errorf("快照路径、账号或区服无效")
	}
	cfgState := ReadConfigState(configPath)
	if !cfgState.RegionExplicit || !strings.EqualFold(cfgState.CurrentAccount, account) || cfgState.SelectedRegion != regionCode {
		return SnapshotSummary{}, fmt.Errorf("当前战网账号或区服与目标不符，请先在战网登录该账号并完全退出")
	}
	if err := os.MkdirAll(snapshotRoot, 0o755); err != nil {
		return SnapshotSummary{}, err
	}

	if err := regularPath(snapshotRoot, true); err != nil {
		return SnapshotSummary{}, err
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, UnifiedAuthSubPath, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return SnapshotSummary{}, fmt.Errorf("无法读取登录态，保留已有快照：%w", err)
	}
	regSnap, err := exportRegKey(k, "UnifiedAuth")
	k.Close()
	if err != nil {
		return SnapshotSummary{}, fmt.Errorf("登录态读取不完整，保留已有快照：%w", err)
	}
	if err := validateSnapshot(regSnap); err != nil {
		return SnapshotSummary{}, err
	}

	finalDir := SnapshotDir(snapshotRoot, account, regionCode)
	tempDir, err := os.MkdirTemp(snapshotRoot, ".ow-snapshot-*")
	if err != nil {
		return SnapshotSummary{}, err
	}
	defer os.RemoveAll(tempDir)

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
	if err := writeSnapshotFile(filepath.Join(tempDir, "registry.json"), regBytes); err != nil {
		return SnapshotSummary{}, err
	}
	if err := writeSnapshotFile(filepath.Join(tempDir, "manifest.json"), mfBytes); err != nil {
		return SnapshotSummary{}, err
	}

	if err := publishSnapshot(snapshotRoot, tempDir, finalDir, manifest); err != nil {
		return SnapshotSummary{}, err
	}

	return SnapshotSummary{
		Account:               account,
		Region:                regionCode,
		UnifiedAuthValueCount: len(regSnap.Values),
		UniqueIds:             uniqueIds,
		UpdatedUtc:            nowUtc,
		DirectoryPath:         finalDir,
	}, nil
}

// Files are staged in a newly created sibling before publication.
func writeSnapshotFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func publishSnapshot(root, temp, target string, m SnapshotManifest) error {
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		return os.Rename(temp, target)
	}
	old, err := readManifest(root, target)
	if err != nil || !strings.EqualFold(old.Account, m.Account) || old.Region != m.Region {
		return fmt.Errorf("已有快照无法确认归属，已保留原文件")
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if (e.Name() != "manifest.json" && e.Name() != "registry.json") || !e.Type().IsRegular() {
			return fmt.Errorf("已有快照目录存在其他文件，已保留原件")
		}
	}
	backup := temp + ".previous"
	if err := os.Rename(target, backup); err != nil {
		return err
	}
	if err := os.Rename(temp, target); err != nil {
		if undo := os.Rename(backup, target); undo != nil {
			return fmt.Errorf("快照替换失败，旧快照保留在 %s：%w", backup, undo)
		}
		return err
	}
	return removeSnapshotFiles(backup)
}

// RestoreSnapshot restores a verified account/region snapshot, including legacy directories.
// Default replace=false performs merge-safe upsert so other accounts' fresh tokens are preserved.
func RestoreSnapshot(snapshotRoot, account, regionCode string, replace bool) (bool, error) {
	snapshotMu.Lock()
	defer snapshotMu.Unlock()
	finalDir, manifest, err := findSnapshot(snapshotRoot, account, regionCode)
	if err != nil || finalDir == "" {
		return false, err
	}
	snap, err := readSnapshotData(finalDir, manifest)
	if err != nil {
		return false, err
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, UnifiedAuthSubPath, registry.ALL_ACCESS)
	if err != nil {
		return false, fmt.Errorf("打开 UnifiedAuth 注册表键失败: %w", err)
	}
	defer k.Close()

	before, err := exportRegKey(k, "UnifiedAuth")
	if err != nil {
		return false, fmt.Errorf("无法备份当前状态，取消恢复：%w", err)
	}
	if err := validateSnapshotStructure(before, true); err != nil {
		return false, fmt.Errorf("当前状态无法安全恢复，取消操作：%w", err)
	}
	if err := applyWithRollback(before, snap, replace, func(next RegistryKeySnap, overwrite bool) error {
		return restoreRegKey(k, next, overwrite)
	}); err != nil {
		return false, err
	}
	return true, nil
}

func readSnapshotData(finalDir string, manifest SnapshotManifest) (RegistryKeySnap, error) {
	regFile := filepath.Join(finalDir, "registry.json")
	if err := regularPath(regFile, false); err != nil {
		return RegistryKeySnap{}, err
	}
	raw, err := os.ReadFile(regFile)
	if err != nil {
		return RegistryKeySnap{}, err
	}
	var snap RegistryKeySnap
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&snap) != nil {
		return RegistryKeySnap{}, fmt.Errorf("registry.json 格式无效")
	}
	if manifest.UnifiedAuthValueCount != len(snap.Values) || manifest.UnifiedAuthSubKeyCount != len(snap.SubKeys) {
		return RegistryKeySnap{}, fmt.Errorf("快照清单与实际内容不一致")
	}
	if err := validateSnapshot(snap); err != nil {
		return RegistryKeySnap{}, fmt.Errorf("解析 registry.json 失败: %w", err)
	}
	return snap, nil
}

// ListSnapshots returns all valid snapshots stored in snapshotRoot.
func ListSnapshots(snapshotRoot string) []SnapshotSummary {
	snapshotMu.Lock()
	defer snapshotMu.Unlock()
	if regularPath(snapshotRoot, true) != nil {
		return []SnapshotSummary{}
	}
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
		m, err := readManifest(snapshotRoot, dir)
		if err != nil {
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
		a, b := strings.ToLower(out[i].Account), strings.ToLower(out[j].Account)
		if a != b {
			return a < b
		}
		if out[i].Region != out[j].Region {
			return out[i].Region < out[j].Region
		}
		ti, _ := time.Parse(time.RFC3339Nano, out[i].UpdatedUtc)
		tj, _ := time.Parse(time.RFC3339Nano, out[j].UpdatedUtc)
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return out[i].DirectoryPath < out[j].DirectoryPath
	})
	if out == nil {
		return []SnapshotSummary{}
	}
	return out
}

// RemoveSnapshot deletes only the managed files that belong to this account.
func RemoveSnapshot(snapshotRoot, account, regionCode string) error {
	snapshotMu.Lock()
	defer snapshotMu.Unlock()
	dir, _, err := findSnapshot(snapshotRoot, account, regionCode)
	if err != nil || dir == "" {
		return err
	}
	paths := []string{dir}
	reg, _ := NormalizeRegion(regionCode)
	for _, other := range []string{SnapshotDir(snapshotRoot, account, reg), legacySnapshotDir(snapshotRoot, account, reg)} {
		if strings.EqualFold(dir, other) {
			continue
		}
		// An older same-account snapshot may coexist with the hashed directory.
		// Delete both exact matches, but never a collision belonging to another account.
		if _, statErr := os.Lstat(other); statErr == nil {
			m, err := readManifest(snapshotRoot, other)
			if err != nil {
				return fmt.Errorf("旧快照归属无法确认，已保留原件：%w", err)
			}
			if strings.EqualFold(m.Account, strings.TrimSpace(account)) && m.Region == reg {
				paths = append(paths, other)
			}
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
	}
	for _, path := range paths {
		if err := removeSnapshotFiles(path); err != nil {
			return err
		}
	}
	return nil
}

// RemoveSnapshotAt rechecks an exact preview item, including its path and timestamp.
func RemoveSnapshotAt(root string, snap SnapshotSummary) error {
	snapshotMu.Lock()
	defer snapshotMu.Unlock()
	m, err := readManifest(root, snap.DirectoryPath)
	if err != nil {
		return err
	}
	if m.Account != snap.Account || m.Region != snap.Region || m.UpdatedUtc != snap.UpdatedUtc {
		return fmt.Errorf("快照已变化，请重新预览")
	}
	return removeSnapshotFiles(snap.DirectoryPath)
}

func removeSnapshotFiles(dir string) error {
	if err := regularPath(dir, true); err != nil {
		return err
	}
	// Preflight both files before removing either. Refuse link/reparse targets.
	for _, name := range []string{"registry.json", "manifest.json"} {
		if err := regularPath(filepath.Join(dir, name), false); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range []string{"registry.json", "manifest.json"} {
		path := filepath.Join(dir, name)
		if err := regularPath(path, false); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		return err
	}
	return os.Remove(dir)
}

func validateSnapshot(snap RegistryKeySnap) error {
	return validateSnapshotStructure(snap, false)
}

func validateSnapshotStructure(snap RegistryKeySnap, allowEmpty bool) error {
	if snap.Name != "UnifiedAuth" {
		return fmt.Errorf("登录态快照根节点无效")
	}
	total := 0
	var walk func(RegistryKeySnap) error
	walk = func(node RegistryKeySnap) error {
		seen := map[string]bool{}
		for _, v := range node.Values {
			id := strings.ToLower(v.Name)
			if seen[id] || strings.ContainsRune(id, 0) {
				return fmt.Errorf("登录态快照值名称无效")
			}
			seen[id] = true
			total++
			bad := fmt.Errorf("登录态快照值类型或内容无效")
			switch v.Kind {
			case "REG_BINARY":
				s, ok := v.Value.(string)
				if !ok {
					return bad
				}
				if _, err := base64.StdEncoding.DecodeString(s); err != nil {
					return bad
				}
			case "REG_SZ", "REG_EXPAND_SZ":
				if s, ok := v.Value.(string); !ok || strings.ContainsRune(s, 0) {
					return bad
				}
			case "REG_MULTI_SZ":
				switch list := v.Value.(type) {
				case []string:
					for _, item := range list {
						if strings.ContainsRune(item, 0) {
							return bad
						}
					}
				case []any:
					for _, item := range list {
						if s, ok := item.(string); !ok || strings.ContainsRune(s, 0) {
							return bad
						}
					}
				default:
					return bad
				}
			case "REG_DWORD", "REG_QWORD":
				bits := 64
				if v.Kind == "REG_DWORD" {
					bits = 32
				}
				switch v.Value.(type) {
				case json.Number, uint64:
					if _, err := strconv.ParseUint(fmt.Sprint(v.Value), 10, bits); err != nil {
						return bad
					}
				default:
					return bad
				}
			default:
				return bad
			}
		}
		seen = map[string]bool{}
		for _, sub := range node.SubKeys {
			id := strings.ToLower(sub.Name)
			if id == "" || strings.ContainsAny(id, "\\/\x00") || seen[id] || protectedSubKeys[id] {
				return fmt.Errorf("登录态快照子项无效")
			}
			seen[id] = true
			if err := walk(sub); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(snap); err != nil {
		return err
	}
	if total == 0 && !allowEmpty {
		return fmt.Errorf("未找到登录态，已保留原有数据")
	}
	return nil
}

func applyWithRollback(before, next RegistryKeySnap, replace bool, apply func(RegistryKeySnap, bool) error) error {
	if err := apply(next, replace); err != nil {
		if rollbackErr := apply(before, true); rollbackErr != nil {
			return fmt.Errorf("恢复失败（%v），回滚也失败：%w", err, rollbackErr)
		}
		return fmt.Errorf("恢复失败，已回滚：%w", err)
	}
	return nil
}

func exportRegKey(k registry.Key, name string) (RegistryKeySnap, error) {
	snap := RegistryKeySnap{Name: name, Values: []RegistryValueSnap{}, SubKeys: []RegistryKeySnap{}}
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return snap, err
	}
	for _, vn := range names {
		_, typ, err := k.GetValue(vn, nil)
		if err != nil {
			return snap, err
		}
		v := RegistryValueSnap{Name: vn}
		switch typ {
		case registry.BINARY:
			v.Kind = "REG_BINARY"
			b, _, e := k.GetBinaryValue(vn)
			if e != nil {
				return snap, e
			}
			v.Value = base64.StdEncoding.EncodeToString(b)
		case registry.SZ, registry.EXPAND_SZ:
			v.Kind = "REG_SZ"
			if typ == registry.EXPAND_SZ {
				v.Kind = "REG_EXPAND_SZ"
			}
			v.Value, _, err = k.GetStringValue(vn)
		case registry.DWORD, registry.QWORD:
			v.Kind = "REG_DWORD"
			if typ == registry.QWORD {
				v.Kind = "REG_QWORD"
			}
			v.Value, _, err = k.GetIntegerValue(vn)
		case registry.MULTI_SZ:
			v.Kind = "REG_MULTI_SZ"
			arr, _, e := k.GetStringsValue(vn)
			if e != nil {
				return snap, e
			}
			if arr == nil {
				arr = []string{}
			}
			v.Value = arr
		default:
			return snap, fmt.Errorf("不支持的登录态数据类型 %d", typ)
		}
		if err != nil {
			return snap, err
		}
		snap.Values = append(snap.Values, v)
	}
	subs, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return snap, err
	}
	for _, subName := range subs {
		if protectedSubKeys[strings.ToLower(subName)] {
			continue
		}
		sub, err := registry.OpenKey(k, subName, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			return snap, err
		}
		child, err := exportRegKey(sub, subName)
		sub.Close()
		if err != nil {
			return snap, err
		}
		snap.SubKeys = append(snap.SubKeys, child)
	}
	return snap, nil
}

func clearRegKey(target registry.Key) error {
	subNames, err := target.ReadSubKeyNames(-1)
	if err != nil {
		return err
	}
	for _, name := range subNames {
		if protectedSubKeys[strings.ToLower(name)] {
			continue
		}
		sub, err := registry.OpenKey(target, name, registry.ALL_ACCESS)
		if err != nil {
			return err
		}
		err = clearRegKey(sub)
		var children []string
		if err == nil {
			children, err = sub.ReadSubKeyNames(-1)
		}
		sub.Close()
		if err != nil {
			return err
		}
		// A descendant may contain a protected key; keep its containing key.
		if len(children) == 0 {
			if err := registry.DeleteKey(target, name); err != nil {
				return err
			}
		}
	}
	values, err := target.ReadValueNames(-1)
	if err != nil {
		return err
	}
	for _, vn := range values {
		if err := target.DeleteValue(vn); err != nil {
			return err
		}
	}
	return nil
}

func restoreRegKey(target registry.Key, snap RegistryKeySnap, replace bool) error {
	if replace {
		if err := clearRegKey(target); err != nil {
			return err
		}
	}
	for _, v := range snap.Values {
		switch v.Kind {
		case "REG_BINARY":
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
			arr, _ := v.Value.([]string)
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
		case "REG_SZ":
			s, _ := v.Value.(string)
			if err := target.SetStringValue(v.Name, s); err != nil {
				return err
			}
		default:
			return fmt.Errorf("不支持的登录态数据类型")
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
	case json.Number:
		n, _ := strconv.ParseUint(t.String(), 10, 64)
		return n
	case uint64:
		return t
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
