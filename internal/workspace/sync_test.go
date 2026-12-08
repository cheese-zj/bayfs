package workspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jameszhao/agentdrive/internal/config"
	"github.com/jameszhao/agentdrive/internal/drive"
	"github.com/jameszhao/agentdrive/internal/index"
)

func setupTestEnv(t *testing.T) (context.Context, config.Account, *index.Store, *drive.FakeBackend, *drive.File) {
	t.Helper()
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	fb := drive.NewFakeBackend("dev@example.com", 2*1024*1024*1024*1024)
	root, err := fb.EnsureFolder(ctx, "root", "AgentDrive")
	if err != nil {
		t.Fatal(err)
	}
	acct := config.Account{
		Name:           "personal",
		Email:          "dev@example.com",
		Mode:           config.ModeAgentDisk,
		Access:         config.AccessRW,
		RootFolderID:   root.ID,
		RootFolderName: root.Name,
	}
	return ctx, acct, store, fb, root
}

func TestWorkspaceFullLifecycleAndSafety(t *testing.T) {
	ctx, acct, store, fb, root := setupTestEnv(t)

	projFld, _ := fb.EnsureFolder(ctx, root.ID, "project")
	readme, _ := fb.UploadNew(ctx, projFld.ID, "README.md", "text/markdown", strings.NewReader("line1\nline2\n"))
	fb.PutGoogleDoc(projFld.ID, "Meeting Notes", drive.MimeGoogleDoc, "text/markdown", []byte("# Notes\nAction items\n"))
	// Oversized file to test --max-size guard.
	_, _ = fb.UploadNew(ctx, projFld.ID, "huge.bin", "application/octet-stream", bytes.NewReader(make([]byte, 2048)))

	wsDir := t.TempDir()
	ws, err := Bind(wsDir, acct.Name, projFld.ID, "/project", false)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}

	// 1. Pull with MaxFileBytes=1024 (should skip huge.bin, download README.md, export Meeting Notes.md).
	pullRes, err := Pull(ctx, ws, acct, store, fb, PullOptions{
		MaxFileBytes: 1024,
		RefreshIndex: true,
	})
	if err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if len(pullRes.Downloaded) != 1 || pullRes.Downloaded[0] != "README.md" {
		t.Fatalf("unexpected downloaded: %+v", pullRes.Downloaded)
	}
	if len(pullRes.Exported) != 1 || pullRes.Exported[0] != "Meeting Notes.md" {
		t.Fatalf("unexpected exported: %+v", pullRes.Exported)
	}
	if len(pullRes.Warnings) != 1 {
		t.Fatalf("expected 1 max-size warning, got: %+v", pullRes.Warnings)
	}

	// 2. Edit README.md, add nested local file, add ignored .DS_Store.
	_ = os.WriteFile(filepath.Join(wsDir, "README.md"), []byte("line1\nline2-edited\nline3\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(wsDir, "data"), 0o755)
	_ = os.WriteFile(filepath.Join(wsDir, "data", "out.csv"), []byte("k,v\na,1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, ".DS_Store"), []byte("junk"), 0o644)

	entries, err := Status(ctx, ws, acct, store, fb, false)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	kinds := map[string]StatusKind{}
	for _, e := range entries {
		kinds[e.Path] = e.Kind
	}
	if kinds["README.md"] != StatusModified {
		t.Errorf("README.md status = %q; want modified", kinds["README.md"])
	}
	if kinds["data/out.csv"] != StatusAdded {
		t.Errorf("data/out.csv status = %q; want added", kinds["data/out.csv"])
	}
	if _, hasDS := kinds[".DS_Store"]; hasDS {
		t.Errorf(".DS_Store should have been ignored")
	}

	// 3. Unified diff works offline.
	diffs, err := Diff(ws, entries, nil)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	foundUnified := false
	for _, d := range diffs {
		if d.Path == "README.md" && strings.Contains(d.Unified, "-line2") && strings.Contains(d.Unified, "+line2-edited") {
			foundUnified = true
		}
	}
	if !foundUnified {
		t.Fatalf("expected unified diff for README.md, got: %+v", diffs)
	}

	// 4. Dry-run push does not modify remote.
	dryRes, err := Push(ctx, ws, acct, store, fb, PushOptions{DryRun: true})
	if err != nil {
		t.Fatalf("Push dry-run: %v", err)
	}
	if len(dryRes.Actions) != 2 {
		t.Fatalf("expected 2 dry-run actions, got %+v", dryRes.Actions)
	}
	var buf bytes.Buffer
	_, _, _ = fb.Download(ctx, readme.ID, &buf, 1024)
	if buf.String() != "line1\nline2\n" {
		t.Fatalf("dry-run mutated remote content: %q", buf.String())
	}

	// 5. Real push uploads changes cleanly.
	pushRes, err := Push(ctx, ws, acct, store, fb, PushOptions{})
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if len(pushRes.Actions) != 2 {
		t.Fatalf("expected 2 push actions, got %+v", pushRes.Actions)
	}
	buf.Reset()
	_, _, _ = fb.Download(ctx, readme.ID, &buf, 1024)
	if buf.String() != "line1\nline2-edited\nline3\n" {
		t.Fatalf("remote README.md not updated: %q", buf.String())
	}

	// 6. Conflict check: modify remote AND local concurrently -> Push must refuse without --force.
	_, _ = fb.UpdateContent(ctx, readme.ID, "text/markdown", strings.NewReader("remote concurrent edit\n"))
	_ = os.WriteFile(filepath.Join(wsDir, "README.md"), []byte("local concurrent edit\n"), 0o644)
	if _, err := Push(ctx, ws, acct, store, fb, PushOptions{}); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("expected conflict block on push, got: %v", err)
	}

	// Resolve conflict by forcing push of README.md.
	if _, err := Push(ctx, ws, acct, store, fb, PushOptions{FilterPaths: []string{"README.md"}, Force: true}); err != nil {
		t.Fatalf("Force push failed: %v", err)
	}

	// 7. Exported read-only Google Doc edit must be blocked on push.
	_ = os.WriteFile(filepath.Join(wsDir, "Meeting Notes.md"), []byte("# Edited locally"), 0o644)
	if _, err := Push(ctx, ws, acct, store, fb, PushOptions{}); err == nil || !strings.Contains(err.Error(), "exported Google Doc") {
		t.Fatalf("expected exported Google Doc push protection error, got: %v", err)
	}
	// Restore exported file so subsequent delete test runs cleanly.
	_ = os.WriteFile(filepath.Join(wsDir, "Meeting Notes.md"), []byte("# Notes\nAction items\n"), 0o644)

	// 8. Delete safety: deleting README.md locally skips without --allow-delete, trashes with --allow-delete.
	_ = os.Remove(filepath.Join(wsDir, "README.md"))
	skipRes, err := Push(ctx, ws, acct, store, fb, PushOptions{AllowDelete: false})
	if err != nil {
		t.Fatalf("Push with local deletion (no allow-delete): %v", err)
	}
	if len(skipRes.Actions) != 1 || skipRes.Actions[0].Op != "skip" {
		t.Fatalf("expected skip action for deletion without --allow-delete, got: %+v", skipRes.Actions)
	}
	delRes, err := Push(ctx, ws, acct, store, fb, PushOptions{AllowDelete: true})
	if err != nil {
		t.Fatalf("Push with --allow-delete: %v", err)
	}
	if len(delRes.Actions) != 1 || delRes.Actions[0].Op != "trash" {
		t.Fatalf("expected trash action, got: %+v", delRes.Actions)
	}
	afterTrash, _ := fb.GetFile(ctx, readme.ID)
	if !afterTrash.Trashed {
		t.Errorf("expected remote file to be moved to Trash, got trashed=false")
	}

	// 9. Read-only account guard rejects all pushes.
	roAcct := acct
	roAcct.Access = config.AccessRO
	if _, err := Push(ctx, ws, roAcct, store, fb, PushOptions{DryRun: true}); err == nil {
		t.Fatalf("expected read-only account to block push")
	}
}
