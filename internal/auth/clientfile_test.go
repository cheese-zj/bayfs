package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
)

const sampleDesktopJSON = `{
  "installed": {
    "client_id": "12345.apps.googleusercontent.com",
    "project_id": "my-agentdrive-proj",
    "auth_uri": "https://accounts.google.com/o/oauth2/auth",
    "token_uri": "https://oauth2.googleapis.com/token",
    "client_secret": "GOCSPX-secret-value",
    "redirect_uris": ["http://localhost"]
  }
}`

const sampleWebJSON = `{
  "web": {
    "client_id": "99999.apps.googleusercontent.com",
    "project_id": "wrong-web-proj",
    "client_secret": "GOCSPX-web"
  }
}`

func TestParseAndImportDesktopClientJSON(t *testing.T) {
	if _, err := ParseDesktopClientJSON([]byte(sampleWebJSON)); err == nil || !strings.Contains(err.Error(), "Desktop app") {
		t.Fatalf("expected helpful Desktop app error for web JSON, got: %v", err)
	}

	tmp := t.TempDir()
	src := filepath.Join(tmp, "client_secret_12345.json")
	if err := os.WriteFile(src, []byte(sampleDesktopJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := config.Paths{
		ConfigDir: filepath.Join(tmp, "cfg"),
		DataDir:   filepath.Join(tmp, "data"),
	}
	entry, err := ImportClientJSON(paths, "default", `"`+src+`"`)
	if err != nil {
		t.Fatalf("ImportClientJSON: %v", err)
	}
	if entry.ProjectID != "my-agentdrive-proj" {
		t.Errorf("ProjectID = %q; want my-agentdrive-proj", entry.ProjectID)
	}
	info, err := os.Stat(entry.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("imported client perm = %o; want 0600", info.Mode().Perm())
	}
}

func TestFindClientSecretsInDir(t *testing.T) {
	tmp := t.TempDir()
	older := filepath.Join(tmp, "client_secret_old.json")
	newer := filepath.Join(tmp, "client_secret_new.json")
	invalid := filepath.Join(tmp, "client_secret_web.json")

	_ = os.WriteFile(older, []byte(sampleDesktopJSON), 0o644)
	_ = os.WriteFile(newer, []byte(sampleDesktopJSON), 0o644)
	_ = os.WriteFile(invalid, []byte(sampleWebJSON), 0o644)

	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(older, oldTime, oldTime)

	found := FindClientSecretsInDir(tmp)
	if len(found) != 2 {
		t.Fatalf("found %d valid desktop clients; want 2", len(found))
	}
	if found[0].Path != newer {
		t.Errorf("newest candidate = %s; want %s", found[0].Path, newer)
	}
}
