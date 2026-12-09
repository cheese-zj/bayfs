package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
)

func TestAppTreeParentIDDuplicateFoldersAndUnlimited(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	a, err := Open(config.Paths{
		ConfigDir: filepath.Join(tmp, "cfg"),
		DataDir:   filepath.Join(tmp, "data"),
	})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer a.Close()

	fb := drive.NewFakeBackend("tree@example.com", 2*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	a.Config.DefaultAccount = "personal"
	a.Config.Accounts["personal"] = config.Account{
		Name:           "personal",
		Email:          "tree@example.com",
		Mode:           config.ModeAgentDisk,
		Access:         config.AccessRW,
		RootFolderID:   root.ID,
		RootFolderName: root.Name,
	}
	a.BackendFactory = func(_ context.Context, _ config.Account) (drive.Backend, error) {
		return fb, nil
	}

	if _, err := a.Sync(ctx, "personal", false, true); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	// Seed duplicate sibling folders both named "Projects" plus >500 files to prove limit=0 is uncapped.
	fldA := &drive.File{ID: "fld_proj_a", Name: "Projects", MimeType: drive.MimeFolder, Parents: []string{root.ID}}
	fldB := &drive.File{ID: "fld_proj_b", Name: "Projects", MimeType: drive.MimeFolder, Parents: []string{root.ID}}
	childA := &drive.File{ID: "fil_a", Name: "alpha.md", MimeType: "text/markdown", Size: 111, Parents: []string{fldA.ID}}
	childB := &drive.File{ID: "fil_b", Name: "beta.md", MimeType: "text/markdown", Size: 222, Parents: []string{fldB.ID}}
	for _, f := range []*drive.File{fldA, fldB, childA, childB} {
		if err := a.Store.UpsertFile("personal", f); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 520; i++ {
		f := &drive.File{
			ID:       fmt.Sprintf("fil_bulk_%04d", i),
			Name:     fmt.Sprintf("item-%04d.txt", i),
			MimeType: "text/plain",
			Size:     10,
			Parents:  []string{root.ID},
		}
		if err := a.Store.UpsertFile("personal", f); err != nil {
			t.Fatal(err)
		}
	}

	// 1. limit <= 0 must return ALL 524 entries (no 500 cap!).
	allEntries, err := a.Tree(ctx, "personal:/", 0, 0)
	if err != nil {
		t.Fatalf("Tree unlimited: %v", err)
	}
	if len(allEntries) != 524 {
		t.Fatalf("Tree unlimited returned %d entries; want 524", len(allEntries))
	}

	// Verify parent_id distinguishes children of duplicate-named sibling folders.
	byID := make(map[string]TreeEntry, len(allEntries))
	for _, e := range allEntries {
		byID[e.ID] = e
	}
	if byID["fld_proj_a"].ParentID != root.ID || byID["fld_proj_b"].ParentID != root.ID {
		t.Errorf("expected root children parent_id=%s; got a=%q b=%q",
			root.ID, byID["fld_proj_a"].ParentID, byID["fld_proj_b"].ParentID)
	}
	if byID["fil_a"].ParentID != "fld_proj_a" || byID["fil_b"].ParentID != "fld_proj_b" {
		t.Errorf("expected distinct parent_id for duplicate folder children; got a=%q b=%q",
			byID["fil_a"].ParentID, byID["fil_b"].ParentID)
	}

	// 2. Positive limit caps the output cleanly.
	capped, err := a.Tree(ctx, "personal:/", 0, 15)
	if err != nil {
		t.Fatalf("Tree capped: %v", err)
	}
	if len(capped) != 15 {
		t.Fatalf("Tree(limit=15) returned %d; want 15", len(capped))
	}

	// 3. Search miss must return non-nil empty JSON array `[]`, never `null`.
	localHits, err := a.Search(ctx, "definitely-no-such-file", "personal", false, false, 10)
	if err != nil {
		t.Fatalf("local Search: %v", err)
	}
	rawLocal, _ := json.Marshal(localHits)
	if string(rawLocal) != "[]" {
		t.Errorf("local Search miss marshalled as %s; want []", rawLocal)
	}

	remoteHits, err := a.Search(ctx, "definitely-no-such-file", "personal", false, true, 10)
	if err != nil {
		t.Fatalf("remote Search: %v", err)
	}
	rawRemote, _ := json.Marshal(remoteHits)
	if string(rawRemote) != "[]" {
		t.Errorf("remote Search miss marshalled as %s; want []", rawRemote)
	}
}

func TestAppAuditAll(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	a, err := Open(config.Paths{
		ConfigDir: filepath.Join(tmp, "cfg"),
		DataDir:   filepath.Join(tmp, "data"),
	})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer a.Close()

	fb1 := drive.NewFakeBackend("a1@example.com", 1024*1024*1024)
	r1, _ := fb1.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fb1.UploadNew(ctx, r1.ID, "shared.pdf", "application/pdf", strings.NewReader("same-bytes-across-accounts"))

	fb2 := drive.NewFakeBackend("a2@example.com", 2*1024*1024*1024)
	r2 := fb2.RootID()
	_, _ = fb2.UploadNew(ctx, r2, "shared-copy.pdf", "application/pdf", strings.NewReader("same-bytes-across-accounts"))

	a.Config.DefaultAccount = "p1"
	a.Config.Accounts["p1"] = config.Account{
		Name: "p1", Email: "a1@example.com", Mode: config.ModeAgentDisk, Access: config.AccessRW,
		RootFolderID: r1.ID, RootFolderName: r1.Name,
	}
	a.Config.Accounts["p2"] = config.Account{
		Name: "p2", Email: "a2@example.com", Mode: config.ModeReadOnly, Access: config.AccessRO,
		RootFolderID: r2, RootFolderName: "My Drive",
	}
	a.BackendFactory = func(_ context.Context, acct config.Account) (drive.Backend, error) {
		if acct.Name == "p1" {
			return fb1, nil
		}
		return fb2, nil
	}

	pooled, err := a.AuditAll(ctx, 50, false)
	if err != nil {
		t.Fatalf("AuditAll: %v", err)
	}
	if pooled.TotalAccounts != 2 || pooled.TotalFiles != 2 || pooled.CrossAccountDuplicateGroups != 1 {
		t.Fatalf("unexpected AuditAll result: %+v", pooled)
	}
}
