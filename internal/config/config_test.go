package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseTarget(t *testing.T) {
	tests := []struct {
		raw        string
		defAcct    string
		wantAcct   string
		wantID     string
		wantPath   string
		shouldFail bool
	}{
		{"personal:/datasets/q1.csv", "work", "personal", "", "datasets/q1.csv", false},
		{"personal:/", "work", "personal", "", "", false},
		{"personal:", "work", "personal", "", "", false},
		{"personal:id:abc123", "work", "personal", "abc123", "", false},
		{"id:xyz999", "work", "work", "xyz999", "", false},
		{"/notes/todo.md", "work", "work", "", "notes/todo.md", false},
		{"notes/todo.md", "work", "work", "", "notes/todo.md", false},
		{"", "work", "work", "", "", false},
		{"id:", "work", "", "", "", true},
		{"personal:id:", "work", "", "", "", true},
	}
	for _, tc := range tests {
		got, err := ParseTarget(tc.raw, tc.defAcct)
		if tc.shouldFail {
			if err == nil {
				t.Errorf("ParseTarget(%q): expected error, got %+v", tc.raw, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseTarget(%q): unexpected error: %v", tc.raw, err)
			continue
		}
		if got.Account != tc.wantAcct || got.FileID != tc.wantID || got.Path != tc.wantPath {
			t.Errorf("ParseTarget(%q) = %+v; want acct=%q id=%q path=%q",
				tc.raw, got, tc.wantAcct, tc.wantID, tc.wantPath)
		}
	}
}

func TestConfigSaveLoadAndWriteGuard(t *testing.T) {
	tmp := t.TempDir()
	paths := Paths{
		ConfigDir: filepath.Join(tmp, "cfg"),
		DataDir:   filepath.Join(tmp, "data"),
	}
	cfg := NewEmpty()
	cfg.DefaultAccount = "personal"
	cfg.Accounts["personal"] = Account{
		Name:   "personal",
		Mode:   ModeAgentDisk,
		Access: AccessRW,
	}
	cfg.Accounts["work"] = Account{
		Name:   "work",
		Mode:   ModeReadOnly,
		Access: AccessRO,
	}
	if err := Save(paths, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	info, err := os.Stat(paths.ConfigFile())
	if err != nil {
		t.Fatalf("Stat config: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config permissions = %o; want 0600", perm)
	}

	loaded, err := Load(paths)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Accounts) != 2 {
		t.Fatalf("loaded accounts = %d; want 2", len(loaded.Accounts))
	}
	if err := loaded.Accounts["personal"].RequireWrite(); err != nil {
		t.Errorf("expected personal to be writable: %v", err)
	}
	if err := loaded.Accounts["work"].RequireWrite(); err == nil {
		t.Errorf("expected work (readonly) to reject writes")
	}
}
