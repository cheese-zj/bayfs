package index

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheese-zj/agentdrive/internal/drive"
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

type slowChangesBackend struct {
	drive.Backend
	delay time.Duration
}

func (s *slowChangesBackend) ListChanges(ctx context.Context, pageToken string) (*drive.ListChangesResult, error) {
	time.Sleep(s.delay)
	return s.Backend.ListChanges(ctx, pageToken)
}

func TestRecursiveMarkTrashedAndNonBlockingWALSync(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open file db: %v", err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("wal@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	parent, _ := fb.EnsureFolder(ctx, root.ID, "Projects")
	child, _ := fb.EnsureFolder(ctx, parent.ID, "Sub")
	leaf, _ := fb.UploadNew(ctx, child.ID, "deep.txt", "text/plain", strings.NewReader("deep"))
	_, _ = fb.UploadNew(ctx, root.ID, "keep.txt", "text/plain", strings.NewReader("keep"))

	if _, err := store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, true); err != nil {
		t.Fatalf("full sync: %v", err)
	}

	// 1. Recursive MarkTrashed marks nested descendants trashed immediately.
	if err := store.MarkTrashed("personal", parent.ID); err != nil {
		t.Fatalf("MarkTrashed: %v", err)
	}
	if f, err := store.GetFile("personal", leaf.ID); err != nil || !f.Trashed {
		t.Fatalf("expected nested descendant %s to be marked trashed; got f=%+v err=%v", leaf.ID, f, err)
	}
	if f, err := store.ResolvePath("personal", root.ID, "keep.txt"); err != nil || f.Trashed {
		t.Fatalf("expected sibling keep.txt untouched; got f=%+v err=%v", f, err)
	}

	// 2. Concurrent readers MUST NOT block while SyncAccount waits on slow network ListChanges!
	slow := &slowChangesBackend{Backend: fb, delay: 120 * time.Millisecond}
	syncDone := make(chan error, 1)
	go func() {
		_, err := store.SyncAccount(ctx, "personal", root.ID, root.Name, slow, false)
		syncDone <- err
	}()
	time.Sleep(15 * time.Millisecond)

	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.ListChildrenAll("personal", root.ID); err != nil {
				t.Errorf("concurrent ListChildrenAll failed during sync: %v", err)
			}
		}()
	}
	wg.Wait()
	readElapsed := time.Since(start)
	if readElapsed > 80*time.Millisecond {
		t.Fatalf("16 concurrent WAL reads stalled during network sync: took %v (want <80ms)", readElapsed)
	}
	if err := <-syncDone; err != nil {
		t.Fatalf("slow incremental sync failed: %v", err)
	}
}

func TestPurgeAccountAndListSubtreeDuplicateFolders(t *testing.T) {
	ctx := context.Background()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	fb1 := drive.NewFakeBackend("one@example.com", 1024*1024)
	r1, _ := fb1.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fb1.UploadNew(ctx, r1.ID, "a.txt", "text/plain", strings.NewReader("alpha"))
	if _, err := store.SyncAccount(ctx, "acct1", r1.ID, r1.Name, fb1, true); err != nil {
		t.Fatal(err)
	}

	fb2 := drive.NewFakeBackend("two@example.com", 2*1024*1024)
	r2, _ := fb2.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fb2.UploadNew(ctx, r2.ID, "b.txt", "text/plain", strings.NewReader("beta"))
	if _, err := store.SyncAccount(ctx, "acct2", r2.ID, r2.Name, fb2, true); err != nil {
		t.Fatal(err)
	}

	// Add two sibling folders with the exact same name under acct2's root, each containing a distinct file.
	dupFldA := &drive.File{ID: "fld_dup_a", Name: "Projects", MimeType: drive.MimeFolder, Parents: []string{r2.ID}}
	dupFldB := &drive.File{ID: "fld_dup_b", Name: "Projects", MimeType: drive.MimeFolder, Parents: []string{r2.ID}}
	childA := &drive.File{ID: "fil_child_a", Name: "one.md", MimeType: "text/markdown", Size: 10, Parents: []string{dupFldA.ID}}
	childB := &drive.File{ID: "fil_child_b", Name: "two.md", MimeType: "text/markdown", Size: 20, Parents: []string{dupFldB.ID}}
	for _, f := range []*drive.File{dupFldA, dupFldB, childA, childB} {
		if err := store.UpsertFile("acct2", f); err != nil {
			t.Fatal(err)
		}
	}

	// ListSubtree must visit both duplicate-named sibling folders and both nested files without truncation.
	sub, err := store.ListSubtree("acct2", r2.ID)
	if err != nil {
		t.Fatalf("ListSubtree: %v", err)
	}
	seenIDs := make(map[string]bool)
	for _, it := range sub {
		seenIDs[it.File.ID] = true
	}
	for _, wantID := range []string{"fld_dup_a", "fld_dup_b", "fil_child_a", "fil_child_b"} {
		if !seenIDs[wantID] {
			t.Fatalf("ListSubtree missing expected item %s; got %+v", wantID, seenIDs)
		}
	}

	// PurgeAccount must delete files, file_parents, and accounts_state for acct1 only.
	verBefore, _ := store.ChangeVersion()
	deleted, err := store.PurgeAccount("acct1")
	if err != nil {
		t.Fatalf("PurgeAccount: %v", err)
	}
	if deleted < 2 { // My Drive + AgentDrive + a.txt
		t.Fatalf("PurgeAccount deleted = %d; want >= 2", deleted)
	}
	verAfter, _ := store.ChangeVersion()
	if verAfter <= verBefore {
		t.Errorf("expected ChangeVersion localMod to advance after PurgeAccount")
	}

	if cnt, err := store.CountFiles("acct1"); err != nil || cnt != 0 {
		t.Errorf("acct1 remaining files = %d (err=%v); want 0", cnt, err)
	}
	if st, err := store.GetAccountState("acct1"); err != nil || st != nil {
		t.Errorf("acct1 state = %+v (err=%v); want nil", st, err)
	}
	if kids, err := store.ListChildrenAll("acct1", r1.ID); err != nil || len(kids) != 0 {
		t.Errorf("acct1 remaining file_parents children = %d (err=%v); want 0", len(kids), err)
	}

	// acct2 must remain completely untouched.
	if cnt, err := store.CountFiles("acct2"); err != nil || cnt == 0 {
		t.Errorf("acct2 files unexpectedly affected: cnt=%d err=%v", cnt, err)
	}
	if st, err := store.GetAccountState("acct2"); err != nil || st == nil {
		t.Errorf("acct2 state unexpectedly removed: st=%+v err=%v", st, err)
	}
}
