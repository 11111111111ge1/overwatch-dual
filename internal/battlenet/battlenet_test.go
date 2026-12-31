package battlenet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func isolateBattleNetEnv(t *testing.T) (localAppData, appData string) {
	t.Helper()
	base := t.TempDir()
	localAppData = filepath.Join(base, "LocalAppData")
	appData = filepath.Join(base, "AppData")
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
		if len(book) != 2 || book[0].Account != "a@example.com" || book[1].Account != "z@example.com" || book[0].Region != "TW" {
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
