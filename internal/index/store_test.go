package index

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jameszhao/agentdrive/internal/drive"
)

func TestSyncResolveDuplicateAndIncremental(t *testing.T) {
	ctx := context.Background()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("alice@example.com", 2*1024*1024*1024*1024)
	root, err := fb.EnsureFolder(ctx, "root", "AgentDrive")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := fb.EnsureFolder(ctx, root.ID, "notes")
	if err != nil {
		t.Fatal(err)
	}
	f1, err := fb.UploadNew(ctx, notes.ID, "plan.md", "text/markdown", strings.NewReader("# Plan v1"))
	if err != nil {
		t.Fatal(err)
	}

	// Initial full sync.
	st1, err := store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, false)
	if err != nil {
		t.Fatalf("full sync: %v", err)
	}
	if st1.Mode != "full" {
		t.Errorf("expected full sync, got %s", st1.Mode)
	}

	resolved, err := store.ResolvePath("personal", root.ID, "notes/plan.md")
	if err != nil {
		t.Fatalf("ResolvePath: %v", err)
	}
	if resolved.ID != f1.ID {
		t.Errorf("resolved ID = %s; want %s", resolved.ID, f1.ID)
	}

	// Add a duplicate sibling file with the exact same name remotely, then incremental sync.
	f2, err := fb.UploadNew(ctx, notes.ID, "plan.md", "text/markdown", strings.NewReader("# Plan duplicate"))
	if err != nil {
		t.Fatal(err)
	}
	st2, err := store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, false)
	if err != nil {
		t.Fatalf("incremental sync: %v", err)
	}
	if st2.Mode != "incremental" || st2.ChangesCount != 1 {
		t.Errorf("incremental sync = %+v; want mode=incremental changes=1", st2)
	}

	// Resolving the duplicate path must return AmbiguousPathError.
	_, err = store.ResolvePath("personal", root.ID, "notes/plan.md")
	var ambErr *AmbiguousPathError
	if !errors.As(err, &ambErr) {
		t.Fatalf("expected AmbiguousPathError, got: %v", err)
	}
	if len(ambErr.Matches) != 2 {
		t.Fatalf("expected 2 ambiguous matches, got %d", len(ambErr.Matches))
	}

	// Trash the duplicate and sync again -> path becomes unambiguous again.
	if err := fb.Trash(ctx, f2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, false); err != nil {
		t.Fatal(err)
	}
	resolved, err = store.ResolvePath("personal", root.ID, "notes/plan.md")
	if err != nil {
		t.Fatalf("ResolvePath after trash: %v", err)
	}
	if resolved.ID != f1.ID {
		t.Errorf("resolved ID = %s; want %s", resolved.ID, f1.ID)
	}

	// Local search check.
	hits, err := store.FindLocal([]string{"personal"}, map[string]string{"personal": root.ID}, "PLAN", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Path != "/notes/plan.md" {
		t.Fatalf("FindLocal unexpected hits: %+v", hits)
	}
}
