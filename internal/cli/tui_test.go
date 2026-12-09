package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

func touchFile(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLocateTUIEntrySymlinkToSiblingBinary(t *testing.T) {
	root := evalTempDir(t)
	realExe := filepath.Join(root, "cellar", "bin", "agentdrive")
	realTUI := filepath.Join(root, "cellar", "bin", "agentdrive-tui")
	touchFile(t, realExe, 0o755)
	touchFile(t, realTUI, 0o755)

	linkDir := filepath.Join(root, "usr-local-bin")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatalf("mkdir linkDir: %v", err)
	}
	linkExe := filepath.Join(linkDir, "agentdrive")
	if err := os.Symlink(realExe, linkExe); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	emptyWD := filepath.Join(root, "empty-wd")
	if err := os.MkdirAll(emptyWD, 0o755); err != nil {
		t.Fatalf("mkdir emptyWD: %v", err)
	}

	noLookPath := func(string) (string, error) { return "", errors.New("not found") }
	tsEntry, nativeBin, err := locateTUIEntryFrom(linkExe, emptyWD, noLookPath)
	if err != nil {
		t.Fatalf("locateTUIEntryFrom returned unexpected error: %v", err)
	}
	if tsEntry != "" {
		t.Fatalf("expected empty tsEntry, got %q", tsEntry)
	}
	if nativeBin != realTUI {
		t.Fatalf("expected nativeBin %q, got %q", realTUI, nativeBin)
	}
}

func TestLocateTUIEntrySymlinkToDevEntrypoint(t *testing.T) {
	root := evalTempDir(t)
	repoExe := filepath.Join(root, "repo", "bin", "agentdrive")
	repoTS := filepath.Join(root, "repo", "tui", "src", "index.ts")
	touchFile(t, repoExe, 0o755)
	touchFile(t, repoTS, 0o644)

	linkDir := filepath.Join(root, "bin-links")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatalf("mkdir linkDir: %v", err)
	}
	linkExe := filepath.Join(linkDir, "agentdrive")
	if err := os.Symlink(repoExe, linkExe); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	emptyWD := filepath.Join(root, "empty-wd")
	if err := os.MkdirAll(emptyWD, 0o755); err != nil {
		t.Fatalf("mkdir emptyWD: %v", err)
	}

	noLookPath := func(string) (string, error) { return "", errors.New("not found") }
	tsEntry, nativeBin, err := locateTUIEntryFrom(linkExe, emptyWD, noLookPath)
	if err != nil {
		t.Fatalf("locateTUIEntryFrom returned unexpected error: %v", err)
	}
	if nativeBin != "" {
		t.Fatalf("expected empty nativeBin, got %q", nativeBin)
	}
	if tsEntry != repoTS {
		t.Fatalf("expected tsEntry %q, got %q", repoTS, tsEntry)
	}
}

func TestLocateTUIEntryLookPathFallback(t *testing.T) {
	root := evalTempDir(t)
	exe := filepath.Join(root, "isolated", "agentdrive")
	pathTUI := filepath.Join(root, "path-bin", "agentdrive-tui")
	wdTS := filepath.Join(root, "wd", "tui", "src", "index.ts")
	touchFile(t, exe, 0o755)
	touchFile(t, pathTUI, 0o755)
	touchFile(t, wdTS, 0o644)

	lookPath := func(name string) (string, error) {
		if name == "agentdrive-tui" {
			return pathTUI, nil
		}
		return "", errors.New("not found")
	}

	tsEntry, nativeBin, err := locateTUIEntryFrom(exe, filepath.Join(root, "wd"), lookPath)
	if err != nil {
		t.Fatalf("locateTUIEntryFrom returned unexpected error: %v", err)
	}
	if tsEntry != "" {
		t.Fatalf("expected empty tsEntry, got %q", tsEntry)
	}
	if nativeBin != pathTUI {
		t.Fatalf("expected nativeBin %q, got %q", pathTUI, nativeBin)
	}
}

func TestLocateTUIEntrySiblingBeatsLookPath(t *testing.T) {
	root := evalTempDir(t)
	exe := filepath.Join(root, "install", "agentdrive")
	siblingTUI := filepath.Join(root, "install", "agentdrive-tui")
	pathTUI := filepath.Join(root, "other", "agentdrive-tui")
	touchFile(t, exe, 0o755)
	touchFile(t, siblingTUI, 0o755)
	touchFile(t, pathTUI, 0o755)

	lookPath := func(string) (string, error) { return pathTUI, nil }
	tsEntry, nativeBin, err := locateTUIEntryFrom(exe, root, lookPath)
	if err != nil {
		t.Fatalf("locateTUIEntryFrom returned unexpected error: %v", err)
	}
	if tsEntry != "" {
		t.Fatalf("expected empty tsEntry, got %q", tsEntry)
	}
	if nativeBin != siblingTUI {
		t.Fatalf("expected sibling nativeBin %q, got %q", siblingTUI, nativeBin)
	}
}

func TestLocateTUIEntryWorkingDirNativeBinary(t *testing.T) {
	root := evalTempDir(t)
	exe := filepath.Join(root, "go-build", "agentdrive")
	wdTUI := filepath.Join(root, "wd", "bin", "agentdrive-tui")
	wdTS := filepath.Join(root, "wd", "tui", "src", "index.ts")
	touchFile(t, exe, 0o755)
	touchFile(t, wdTUI, 0o755)
	touchFile(t, wdTS, 0o644)

	noLookPath := func(string) (string, error) { return "", errors.New("not found") }
	tsEntry, nativeBin, err := locateTUIEntryFrom(exe, filepath.Join(root, "wd"), noLookPath)
	if err != nil {
		t.Fatalf("locateTUIEntryFrom returned unexpected error: %v", err)
	}
	if tsEntry != "" {
		t.Fatalf("expected empty tsEntry, got %q", tsEntry)
	}
	if nativeBin != wdTUI {
		t.Fatalf("expected wd nativeBin %q, got %q", wdTUI, nativeBin)
	}
}

func TestLocateTUIEntryMissingError(t *testing.T) {
	root := evalTempDir(t)
	exe := filepath.Join(root, "empty-exe", "agentdrive")
	touchFile(t, exe, 0o755)

	noLookPath := func(string) (string, error) { return "", errors.New("not found") }
	_, _, err := locateTUIEntryFrom(exe, filepath.Join(root, "empty-wd"), noLookPath)
	if err == nil {
		t.Fatal("expected error when no TUI binary or entrypoint exists")
	}
	msg := err.Error()
	if !strings.Contains(msg, "install.sh") || !strings.Contains(msg, "make build-tui") {
		t.Fatalf("missing actionable guidance in error message: %q", msg)
	}
}

func TestNewTuiCmdFlags(t *testing.T) {
	cmd := newTuiCmd(&rootState{})
	for _, flagName := range []string{"account", "tab", "setup", "plan", "workspace", "agent"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Errorf("expected flag --%s to be registered on tui command", flagName)
		}
	}
	tabFlag := cmd.Flags().Lookup("tab")
	for _, tab := range []string{"overview", "treemap", "hygiene", "setup"} {
		if !strings.Contains(tabFlag.Usage, tab) {
			t.Errorf("expected --tab help %q to mention %q", tabFlag.Usage, tab)
		}
	}
}
