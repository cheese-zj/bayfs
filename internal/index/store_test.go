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
