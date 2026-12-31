package battlenet

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func isolateBattleNetEnv(t *testing.T) (localAppData, appData string) {
	t.Helper()
	base := t.TempDir()
	localAppData = filepath.Join(base, "LocalAppData")
	appData = filepath.Join(base, "AppData")
	t.Setenv("OVERWATCH_DUAL_CONFIG_DIR", "")
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("APPDATA", appData)
	return localAppData, appData
}

func TestNormalizeRegion(t *testing.T) {
	valid := map[string]string{
		"cn":   "CN",
		" CN ": "CN",
		"tw":   "TW",
		"Kr":   "KR",
		"US":   "US",
		"eu":   "EU",
	}
	for in, want := range valid {
		got, err := NormalizeRegion(in)
		if err != nil || got != want {
			t.Errorf("NormalizeRegion(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}

	for _, bad := range []string{"", "JP", "Global", "ASIA"} {
		if _, err := NormalizeRegion(bad); err == nil {
			t.Errorf("NormalizeRegion(%q) expected error, got nil", bad)
		}
	}
}

func TestGameVersionForRegion(t *testing.T) {
	cases := map[string]string{
		"CN":   "CN",
		"cn":   "CN",
		" cn ": "CN",
		"TW":   "Global",
		"KR":   "Global",
		"US":   "Global",
		"EU":   "Global",
	}
	for in, want := range cases {
		if got := GameVersionForRegion(in); got != want {
			t.Errorf("GameVersionForRegion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadConfigState(t *testing.T) {
	dir := t.TempDir()

	// Missing file
	missing := ReadConfigState(filepath.Join(dir, "missing.config"))
	if missing.Exists || missing.SelectedRegion != "CN" || len(missing.SavedAccounts) != 0 {
		t.Fatalf("unexpected state for missing file: %+v", missing)
	}

	// Malformed JSON
	badPath := filepath.Join(dir, "bad.config")
	_ = os.WriteFile(badPath, []byte("{bad"), 0o600)
	badSt := ReadConfigState(badPath)
	if !badSt.Exists || badSt.CurrentAccount != "" {
		t.Fatalf("unexpected state for malformed json: %+v", badSt)
	}

	// Valid Battle.net.config
	cfgPath := filepath.Join(dir, "Battle.net.config")
	raw := `{
  "Client": {
    "SavedAccountNames": " alpha@example.com , beta@example.com , ",
    "LoginSettings": {
      "SelectedRegion": "tw"
    }
  },
  "a1b2c3d4": {
    "Client": {
      "Language": "zhTW"
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	st := ReadConfigState(cfgPath)
	if !st.Exists {
		t.Fatalf("expected Exists=true")
	}
	if st.CurrentAccount != "alpha@example.com" {
		t.Errorf("CurrentAccount = %q, want alpha@example.com", st.CurrentAccount)
	}
	if len(st.SavedAccounts) != 2 || st.SavedAccounts[1] != "beta@example.com" {
		t.Errorf("unexpected SavedAccounts: %+v", st.SavedAccounts)
	}
	if st.SelectedRegion != "TW" {
		t.Errorf("SelectedRegion = %q, want TW", st.SelectedRegion)
	}
	if st.Language != "zhTW" {
		t.Errorf("Language = %q, want zhTW", st.Language)
	}
}

func TestSetConfigTarget(t *testing.T) {
	dir := t.TempDir()

	// Missing file
	if _, _, err := SetConfigTarget(filepath.Join(dir, "none.config"), "a@b.com", "CN"); err == nil {
		t.Fatalf("expected error for missing file")
	}

	// Missing Client node
	noClient := filepath.Join(dir, "noclient.config")
	_ = os.WriteFile(noClient, []byte(`{"Games": {}}`), 0o600)
	if _, _, err := SetConfigTarget(noClient, "a@b.com", "CN"); err == nil {
		t.Fatalf("expected error for missing Client node")
	}

	// Normal reorder & backup
	cfgPath := filepath.Join(dir, "Battle.net.config")
	initial := `{"Client":{"SavedAccountNames":"first@example.com,second@example.com"}}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial config: %v", err)
	}

	alreadyFirst, backupPath, err := SetConfigTarget(cfgPath, "second@example.com", "kr")
	if err != nil {
		t.Fatalf("SetConfigTarget error: %v", err)
	}
	if alreadyFirst {
		t.Errorf("expected alreadyFirst=false when moving second to first")
	}
	if backupPath != cfgPath+".backup" {
		t.Errorf("unexpected backupPath: %q", backupPath)
	}
	if rawBackup, err := os.ReadFile(backupPath); err != nil || string(rawBackup) != initial {
		t.Errorf("backup file mismatch: err=%v content=%q", err, string(rawBackup))
	}

	st := ReadConfigState(cfgPath)
	if st.CurrentAccount != "second@example.com" || st.SelectedRegion != "KR" {
		t.Errorf("unexpected state after SetConfigTarget: %+v", st)
	}
	if len(st.SavedAccounts) != 2 || st.SavedAccounts[0] != "second@example.com" || st.SavedAccounts[1] != "first@example.com" {
		t.Errorf("unexpected account order: %+v", st.SavedAccounts)
	}

	// Verify AllowedRegions & AllowedLocales were written
	rawUpdated, _ := os.ReadFile(cfgPath)
	var root map[string]any
	_ = json.Unmarshal(rawUpdated, &root)
	ls := root["Client"].(map[string]any)["LoginSettings"].(map[string]any)
	if ls["AllowedRegions"] != "CN;US;EU;KR;TW" {
		t.Errorf("unexpected AllowedRegions: %v", ls["AllowedRegions"])
	}

	// Calling again with same account reports alreadyFirst=true
	alreadyFirst, _, err = SetConfigTarget(cfgPath, "SECOND@example.com", "TW")
	if err != nil {
		t.Fatalf("second SetConfigTarget error: %v", err)
	}
	if !alreadyFirst {
		t.Errorf("expected alreadyFirst=true for case-insensitive match")
	}
	if st2 := ReadConfigState(cfgPath); st2.SelectedRegion != "TW" {
		t.Errorf("expected region updated to TW, got %q", st2.SelectedRegion)
	}
}

func TestAccountBookCRUDDedupeAndSort(t *testing.T) {
	isolateBattleNetEnv(t)
	dir := t.TempDir()
	bnetCfg := filepath.Join(dir, "Battle.net.config")

	// Seed from defaults when accounts.json does not exist
	book := LoadAccountBook(bnetCfg, "cn@example.com", "gl@example.com", "US")
	if len(book) != 2 {
		t.Fatalf("expected 2 seeded accounts, got %+v", book)
	}
	if book[0].Region != "CN" || book[1].Region != "US" {
		t.Fatalf("unexpected seeded order: %+v", book)
	}

	// Add EU, TW, KR, and duplicate CN (with updated note)
	var added bool
	var err error
	book, added, err = AddAccountEntry(book, "eu@example.com", "eu", "欧服小号")
	if err != nil || !added {
		t.Fatalf("add eu failed: added=%v err=%v", added, err)
	}
	book, added, err = AddAccountEntry(book, "tw@example.com", "TW", "")
	if err != nil || !added {
		t.Fatalf("add tw failed: added=%v err=%v", added, err)
	}
	book, added, err = AddAccountEntry(book, "kr@example.com", "kr", "")
	if err != nil || !added {
		t.Fatalf("add kr failed: added=%v err=%v", added, err)
	}

	// Duplicate with empty note -> added=false
	book, added, err = AddAccountEntry(book, "TW@example.com", "tw", "")
	if err != nil || added {
		t.Fatalf("expected duplicate add with same/empty note to return added=false, got added=%v err=%v", added, err)
	}

	// Duplicate with new note -> updates note
	book, added, err = AddAccountEntry(book, "tw@example.com", "tw", "亚服主力")
	if err != nil || !added {
		t.Fatalf("expected note update to return added=true, got added=%v err=%v", added, err)
	}

	// Reject invalid inputs
	if _, _, err := AddAccountEntry(book, "", "CN", ""); err == nil {
		t.Errorf("expected error for empty account")
	}
	if _, _, err := AddAccountEntry(book, "bad,acc@example.com", "CN", ""); err == nil {
		t.Errorf("expected error for comma in account")
	}
	if _, _, err := AddAccountEntry(book, "ok@example.com", "JP", ""); err == nil {
		t.Errorf("expected error for invalid region")
	}

	// Verify sort order: CN < TW < KR < US < EU
	wantRegions := []string{"CN", "TW", "KR", "US", "EU"}
	if len(book) != len(wantRegions) {
		t.Fatalf("expected %d accounts, got %d: %+v", len(wantRegions), len(book), book)
	}
	for i, wantReg := range wantRegions {
		if book[i].Region != wantReg {
			t.Errorf("book[%d].Region = %q, want %q", i, book[i].Region, wantReg)
		}
	}
	if book[1].Note != "亚服主力" {
		t.Errorf("expected updated note on TW account, got %q", book[1].Note)
	}

	// Remove existing & non-existing
	var removed bool
	book, removed, err = RemoveAccountEntry(book, "KR@example.com", "kr")
	if err != nil || !removed || len(book) != 4 {
		t.Fatalf("remove KR failed: removed=%v err=%v len=%d", removed, err, len(book))
	}
	book, removed, err = RemoveAccountEntry(book, "nonexistent@example.com", "CN")
	if err != nil || removed {
		t.Fatalf("expected removed=false for nonexistent account")
	}

	// Reload from disk matches
	reloaded := LoadAccountBook(bnetCfg, "", "", "")
	if len(reloaded) != 4 {
		t.Fatalf("expected 4 reloaded accounts, got %+v", reloaded)
	}

	// Update note & clear note
	book, updated, err := UpdateAccountNote(reloaded, "tw@example.com", "TW", "新备注")
	if err != nil || !updated {
		t.Fatalf("UpdateAccountNote failed: updated=%v err=%v", updated, err)
	}
	if book[1].Note != "新备注" {
		t.Errorf("expected updated note '新备注', got %q", book[1].Note)
	}
	book, updated, err = UpdateAccountNote(book, "TW@example.com", "tw", "  ")
	if err != nil || !updated {
		t.Fatalf("UpdateAccountNote clear failed: updated=%v err=%v", updated, err)
	}
	if book[1].Note != "" {
		t.Errorf("expected cleared note '', got %q", book[1].Note)
	}
	if _, _, err := UpdateAccountNote(book, "missing@example.com", "CN", "x"); err == nil {
		t.Errorf("expected error for missing account note update")
	}
}

func TestAccountBookLegacyAndFallbackSeeding(t *testing.T) {
	t.Run("imports BattleNetSwitcher legacy accounts", func(t *testing.T) {
		_, appData := isolateBattleNetEnv(t)
		legacyDir := filepath.Join(appData, "BattleNetSwitcher")
		_ = os.MkdirAll(legacyDir, 0o755)
		legacyJSON := `[{"email":"b@example.com","region":"EU"},{"email":"a@example.com","region":"cn"},{"email":"bad@example.com","region":"INVALID"}]`
		_ = os.WriteFile(filepath.Join(legacyDir, "accounts.json"), []byte(legacyJSON), 0o600)

		book := LoadAccountBook(filepath.Join(t.TempDir(), "none"), "", "", "")
		if len(book) != 2 || book[0].Account != "a@example.com" || book[0].Region != "CN" || book[1].Region != "EU" {
			t.Fatalf("unexpected legacy imported book: %+v", book)
		}
	})

	t.Run("fallback to Battle.net.config", func(t *testing.T) {
		isolateBattleNetEnv(t)
		bnetCfg := filepath.Join(t.TempDir(), "Battle.net.config")
		_ = os.WriteFile(bnetCfg, []byte(`{"Client":{"SavedAccountNames":"z@example.com,a@example.com","LoginSettings":{"SelectedRegion":"TW"}}}`), 0o600)

		book := LoadAccountBook(bnetCfg, "", "", "")
		if len(book) != 1 || book[0].Account != "z@example.com" || book[0].Region != "TW" {
			t.Fatalf("unexpected fallback book: %+v", book)
		}
	})
}

func TestSnapshotHelpers(t *testing.T) {
	if got := SafeAccountName(" User.Name@Example.COM "); got != "user.name_at_example.com" {
		t.Errorf("SafeAccountName = %q", got)
	}
	if got := SafeAccountName("   "); got != "default" {
		t.Errorf("SafeAccountName blank = %q", got)
	}

	root := t.TempDir()
	// Valid snapshot
	dir1 := SnapshotDir(root, "alpha@example.com", "CN")
	_ = os.MkdirAll(dir1, 0o755)
	mf1 := SnapshotManifest{
		SchemaVersion:         2,
		Account:               "alpha@example.com",
		Region:                "CN",
		UnifiedAuthValueCount: 3,
		UniqueIds:             []string{"1234abcd"},
		UpdatedUtc:            "2026-01-01T00:00:00Z",
	}
	b1, _ := json.Marshal(mf1)
	_ = os.WriteFile(filepath.Join(dir1, "manifest.json"), b1, 0o600)

	// .tmp dir should be ignored
	tmpDir := SnapshotDir(root, "ignored@example.com", "TW") + ".tmp"
	_ = os.MkdirAll(tmpDir, 0o755)
	_ = os.WriteFile(filepath.Join(tmpDir, "manifest.json"), b1, 0o600)

	list := ListSnapshots(root)
	if len(list) != 1 || list[0].Account != "alpha@example.com" || list[0].UnifiedAuthValueCount != 3 {
		t.Fatalf("unexpected snapshots list: %+v", list)
	}

	if err := RemoveSnapshot(root, "alpha@example.com", "CN"); err != nil {
		t.Fatalf("RemoveSnapshot error: %v", err)
	}
	if len(ListSnapshots(root)) != 0 {
		t.Fatalf("expected 0 snapshots after removal")
	}
	// Removing non-existent snapshot is a no-op
	if err := RemoveSnapshot(root, "missing@example.com", "US"); err != nil {
		t.Fatalf("RemoveSnapshot missing error: %v", err)
	}
}

func TestDefaultAccountBookPathOverrideAndRegionLabels(t *testing.T) {
	overrideDir := t.TempDir()
	t.Setenv("OVERWATCH_DUAL_CONFIG_DIR", overrideDir)
	want := filepath.Join(overrideDir, "accounts.json")
	if got := DefaultAccountBookPath(); got != want {
		t.Fatalf("DefaultAccountBookPath() = %q, want %q", got, want)
	}

	labels := map[string]string{
		"CN":      "国服",
		"tw":      "亚服",
		"KR":      "韩服",
		"us":      "美服",
		"EU":      "欧服",
		"UNKNOWN": "UNKNOWN",
	}
	for code, wantLabel := range labels {
		if got := RegionLabel(code); got != wantLabel {
			t.Errorf("RegionLabel(%q) = %q, want %q", code, got, wantLabel)
		}
	}

	longName := SafeAccountName(strings.Repeat("a", 150))
	if len(longName) != 100 {
		t.Errorf("SafeAccountName truncation len = %d, want 100", len(longName))
	}
	if got := SafeAccountName("!!!@@@###"); got != "at__at__at" {
		t.Errorf("SafeAccountName special chars = %q", got)
	}
}

func TestSaveAndRestoreSnapshotValidation(t *testing.T) {
	root := t.TempDir()
	if _, err := SaveSnapshot(root, filepath.Join(root, "missing.config"), "", "CN"); err == nil {
		t.Fatalf("expected error for empty account")
	}
	if _, err := SaveSnapshot(root, filepath.Join(root, "missing.config"), "a@b.com", "CN"); err == nil {
		t.Fatalf("expected error for missing Battle.net.config")
	}

	// Missing snapshot returns (false, nil)
	ok, err := RestoreSnapshot(root, "none@example.com", "CN", false)
	if err != nil || ok {
		t.Fatalf("expected (false, nil) for missing snapshot, got (%v, %v)", ok, err)
	}

	// Corrupt registry.json returns error
	badDir := SnapshotDir(root, "bad@example.com", "TW")
	_ = os.MkdirAll(badDir, 0o755)
	_ = os.WriteFile(filepath.Join(badDir, "registry.json"), []byte("{not-json"), 0o600)
	if _, err := RestoreSnapshot(root, "bad@example.com", "TW", false); err == nil {
		t.Fatalf("expected parse error for corrupt registry.json")
	}

	// toUint64 edge cases
	if toUint64(float64(-5)) != 0 || toUint64(float64(42)) != 42 || toUint64(int64(99)) != 99 || toUint64(int(-1)) != 0 || toUint64("str") != 0 {
		t.Fatalf("toUint64 edge case mismatch")
	}
}

func TestAccountBookReadOnlyAndPersistenceFailure(t *testing.T) {
	isolateBattleNetEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "Battle.net.config")
	raw := []byte("{\"Client\":{\"SavedAccountNames\":\"a@example.com\",\"LoginSettings\":{\"SelectedRegion\":\"CN\"}}}")
	if err := os.WriteFile(cfgPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	book := LoadAccountBook(cfgPath, "", "", "")
	if len(book) != 1 {
		t.Fatalf("seeded book = %#v", book)
	}
	if _, err := os.Stat(DefaultAccountBookPath()); !os.IsNotExist(err) {
		t.Fatal("read-only import wrote an account book", err)
	}
	next, added, err := AddAccountEntry(book, "a@example.com", "TW", "")
	if err != nil || !added || len(next) != 2 {
		t.Fatalf("cross-region add failed: %#v %v", next, err)
	}
	if next[0].Region == next[1].Region {
		t.Fatal("same account in two regions collapsed")
	}
	corrupt := []byte("{broken account book")
	if err := os.WriteFile(DefaultAccountBookPath(), corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	before := append([]AccountEntry(nil), next...)
	returned, changed, err := UpdateAccountNote(next, "a@example.com", "TW", "new note")
	if err == nil || changed || !reflect.DeepEqual(before, next) || !reflect.DeepEqual(before, returned) {
		t.Fatal("failed write reported success or mutated input")
	}
	returned, changed, err = AddAccountEntry(next, "a@example.com", "TW", "new note")
	if err == nil || changed || !reflect.DeepEqual(before, next) || !reflect.DeepEqual(before, returned) {
		t.Fatal("failed add/update mutated input")
	}
	returned, changed, err = RemoveAccountEntry(next, "a@example.com", "TW")
	if err == nil || changed || !reflect.DeepEqual(before, next) || !reflect.DeepEqual(before, returned) {
		t.Fatal("failed deletion mutated input")
	}
	got, err := os.ReadFile(DefaultAccountBookPath())
	if err != nil || !bytes.Equal(got, corrupt) {
		t.Fatal("corrupt account book was overwritten")
	}
}

func TestConfigTargetPreflightAndBackupPreservation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Battle.net.config")
	original := []byte("{\"Client\":{\"SavedAccountNames\":\"a@example.com\",\"LoginSettings\":{\"SelectedRegion\":\"TW\"}},\"ExactInteger\":18446744073709551615}")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateConfigTarget(path, "a@example.com", "KR"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".backup"); !os.IsNotExist(err) {
		t.Fatal("preflight wrote backup")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, original) {
		t.Fatal("preflight mutated source")
	}
	if _, _, err := SetConfigTarget(path, "a@example.com", "KR"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Contains(got, []byte("18446744073709551615")) {
		t.Fatal("large integer lost precision")
	}
	current, _ := os.ReadFile(path)
	first, backup, err := SetConfigTarget(path, "A@example.com", "KR")
	if err != nil || !first || backup != "" {
		t.Fatalf("idempotent target rewrote config: %v %q %v", first, backup, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, current) {
		t.Fatal("idempotent target changed bytes")
	}
	for _, bad := range []string{"{badjson", "null", "{\"Client\":{\"SavedAccountNames\":[]}}", "{\"Client\":{\"SavedAccountNames\":\"a@example.com\",\"LoginSettings\":false}}", "{\"Client\":{\"LoginSettings\":{\"SelectedRegion\":12}}}"} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if err := ValidateConfigTarget(path, "a@example.com", "TW"); err == nil {
			t.Fatalf("invalid preflight accepted: %s", bad)
		}
		if _, _, err := SetConfigTarget(path, "a@example.com", "TW"); err == nil {
			t.Fatal("invalid target accepted")
		}
		got, _ := os.ReadFile(path + ".backup")
		if !bytes.Equal(got, original) {
			t.Fatal("last valid backup was overwritten")
		}
		got, _ = os.ReadFile(path)
		if string(got) != bad {
			t.Fatal("malformed source was overwritten")
		}
	}
	unknown := []byte("{\"Client\":{\"SavedAccountNames\":\"a@example.com\",\"LoginSettings\":{\"SelectedRegion\":\"XX\"}}}")
	if err := os.WriteFile(path, unknown, 0600); err != nil {
		t.Fatal(err)
	}
	if st := ReadConfigState(path); st.RegionExplicit {
		t.Fatal("unrecognized region treated as explicit")
	}
}

func fixtureSnapshot(t *testing.T, dir, account, region, ts string, values int, reg string) SnapshotManifest {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	mf := SnapshotManifest{SchemaVersion: 2, Account: account, Region: region, UpdatedUtc: ts, UnifiedAuthValueCount: values}
	raw, err := json.Marshal(mf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if reg != "" {
		if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(reg), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return mf
}

func TestSnapshotIdentityAndLegacyCollision(t *testing.T) {
	root := t.TempDir()
	a, b := "a+b@example.com", "a_b@example.com"
	if SnapshotDir(root, a, "CN") == SnapshotDir(root, b, "CN") || SnapshotDir(root, a, "CN") == SnapshotDir(root, a, "TW") {
		t.Fatal("snapshot identity collision")
	}
	if SnapshotDir(root, " A+B@example.com ", " cn ") != SnapshotDir(root, a, "CN") {
		t.Fatal("snapshot normalization differs")
	}
	legacy := legacySnapshotDir(root, a, "CN")
	if legacy != legacySnapshotDir(root, b, "CN") {
		t.Fatal("fixture is not a legacy collision")
	}
	fixtureSnapshot(t, legacy, a, "CN", "2026-01-01T00:00:00Z", 0, "")
	if got, _, err := findSnapshot(root, a, "CN"); err != nil || got != legacy {
		t.Fatal(got, err)
	}
	if _, _, err := findSnapshot(root, b, "CN"); err == nil {
		t.Fatal("legacy collision accepted")
	}
	if err := RemoveSnapshot(root, b, "CN"); err == nil {
		t.Fatal("wrong account's snapshot accepted for deletion")
	}
	if _, err := os.Stat(filepath.Join(legacy, "manifest.json")); err != nil {
		t.Fatal("legacy original deleted", err)
	}
	fresh := SnapshotDir(root, b, "CN")
	fixtureSnapshot(t, fresh, b, "CN", "2026-01-02T00:00:00Z", 0, "")
	if got, _, err := findSnapshot(root, b, "CN"); err != nil || got != fresh {
		t.Fatal(got, err)
	}
}

func TestSnapshotMalformedPayloadPreflight(t *testing.T) {
	for _, tc := range []struct {
		reg   string
		count int
	}{
		{"{bad", 0},
		{"{\"name\":\"UnifiedAuth\",\"values\":[{\"name\":\"test\",\"kind\":\"REG_BINARY\",\"value\":\"not valid base64\"}]}", 1},
		{"{\"name\":\"wrong\",\"values\":[{\"name\":\"test\",\"kind\":\"REG_SZ\",\"value\":\"fixture\"}]}", 1},
		{"{\"name\":\"UnifiedAuth\",\"values\":[{\"name\":\"test\",\"kind\":\"REG_DWORD\",\"value\":4294967296}]}", 1},
		{"{\"name\":\"UnifiedAuth\",\"values\":[{\"name\":\"test\",\"kind\":\"REG_SZ\",\"value\":\"fixture\"}]}", 2},
		{"{\"name\":\"UnifiedAuth\",\"values\":[]}", 0},
		{"{\"name\":\"UnifiedAuth\",\"values\":[{\"name\":\"test\",\"kind\":\"REG_NONE\",\"value\":\"\"}]}", 1},
	} {
		root := t.TempDir()
		dir := SnapshotDir(root, "fixture@example.com", "CN")
		m := fixtureSnapshot(t, dir, "fixture@example.com", "CN", "2026-01-01T00:00:00Z", tc.count, tc.reg)
		if _, err := readSnapshotData(dir, m); err == nil {
			t.Fatalf("invalid snapshot passed preflight: %q", tc.reg)
		}
	}
}

func TestSnapshotReplacementAndPreviewPreserveOldData(t *testing.T) {
	root := t.TempDir()
	account := "fixture@example.com"
	target := SnapshotDir(root, account, "CN")
	const oldPayload = "old isolated fixture"
	m := fixtureSnapshot(t, target, account, "CN", "2026-01-01T00:00:00Z", 1, oldPayload)
	if err := publishSnapshot(root, filepath.Join(root, "missing"), target, m); err == nil {
		t.Fatal("expected publication failure")
	}
	if got, err := os.ReadFile(filepath.Join(target, "registry.json")); err != nil || string(got) != oldPayload {
		t.Fatal("old snapshot lost", err)
	}
	preview := ListSnapshots(root)
	if len(preview) != 1 {
		t.Fatalf("expected one preview: %#v", preview)
	}
	fixtureSnapshot(t, target, account, "CN", "2026-01-02T00:00:00Z", 1, oldPayload)
	if err := RemoveSnapshotAt(root, preview[0]); err == nil {
		t.Fatal("stale preview accepted")
	}
	if err := os.WriteFile(filepath.Join(target, "notes.txt"), []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, "stage")
	fixtureSnapshot(t, stage, account, "CN", "2026-01-03T00:00:00Z", 1, "new isolated fixture")
	if err := publishSnapshot(root, stage, target, m); err == nil {
		t.Fatal("mixed directory overwritten")
	}
	if err := RemoveSnapshot(root, account, "CN"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "notes.txt")); err != nil || string(got) != "unrelated" {
		t.Fatal("unrelated file deleted", err)
	}
}

func TestApplySnapshotRollback(t *testing.T) {
	before := RegistryKeySnap{Name: "UnifiedAuth", Values: []RegistryValueSnap{{Name: "old", Kind: "REG_SZ", Value: "fixture"}}}
	next := RegistryKeySnap{Name: "UnifiedAuth", Values: []RegistryValueSnap{{Name: "new", Kind: "REG_SZ", Value: "fixture"}}}
	simulated := before
	calls := 0
	err := applyWithRollback(before, next, false, func(s RegistryKeySnap, replace bool) error {
		calls++
		simulated = s
		if calls == 1 {
			return errors.New("injected partial write failure")
		}
		if !replace {
			t.Error("rollback did not use full replacement")
		}
		return nil
	})
	if err == nil || calls != 2 || !reflect.DeepEqual(simulated, before) {
		t.Fatal("rollback failed to preserve previous state")
	}
}

func TestSnapshotNewestAndBothCopiesRemoved(t *testing.T) {
	root := t.TempDir()
	account := "fixture@example.com"
	hashed := SnapshotDir(root, account, "TW")
	legacy := legacySnapshotDir(root, account, "TW")
	fixtureSnapshot(t, hashed, account, "TW", "2026-01-01T00:00:00Z", 1, "hashed fixture")
	fixtureSnapshot(t, legacy, account, "TW", "2026-01-02T00:00:00Z", 1, "legacy fixture")
	if got, _, err := findSnapshot(root, account, "TW"); err != nil || got != legacy {
		t.Fatal("newest legacy not selected", got, err)
	}
	fixtureSnapshot(t, legacy, account, "TW", "2026-01-01T00:00:00Z", 1, "legacy fixture")
	if got, _, err := findSnapshot(root, account, "TW"); err != nil || got != hashed {
		t.Fatal("hashed not preferred on tie", got, err)
	}
	if len(ListSnapshots(root)) != 2 {
		t.Fatal("physical cleanup plan must contain both snapshots")
	}
	if err := RemoveSnapshot(root, account, "TW"); err != nil {
		t.Fatal(err)
	}
	if len(ListSnapshots(root)) != 0 {
		t.Fatal("stale legacy snapshot reappeared")
	}
}
