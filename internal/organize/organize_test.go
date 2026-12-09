package organize

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

func TestAuditPlanApplyAndRollback(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("dev@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	acct := config.Account{
		Name:           "personal",
		Email:          "dev@example.com",
		Mode:           config.ModeAgentDisk,
		Access:         config.AccessRW,
		RootFolderID:   root.ID,
		RootFolderName: root.Name,
	}

	// Seed a messy Drive: loose root files, exact MD5 duplicates, clutter names, empty folder.
	inv1, _ := fb.UploadNew(ctx, root.ID, "Scan_001.pdf", "application/pdf", strings.NewReader("invoice-pdf-bytes-identical"))
	invDup, _ := fb.UploadNew(ctx, root.ID, "Copy of Scan_001.pdf", "application/pdf", strings.NewReader("invoice-pdf-bytes-identical"))
	note, _ := fb.UploadNew(ctx, root.ID, "Untitled notes.md", "text/markdown", strings.NewReader("# Brainstorm\nBuild agentdrive"))
	_, _ = fb.EnsureFolder(ctx, root.ID, "EmptyOld")

	if _, err := store.SyncAccount(ctx, acct.Name, root.ID, root.Name, fb, true); err != nil {
		t.Fatal(err)
	}

	// 1. Audit should flag exact duplicates, root loose files, clutter names, and empty folder.
	rep, err := AuditSubtree(store, acct.Name, root.ID, "/", 50)
	if err != nil {
		t.Fatalf("AuditSubtree: %v", err)
	}
	if rep.Summary.TotalFiles != 3 || rep.Summary.DuplicateGroupCount != 1 {
		t.Fatalf("unexpected audit summary: %+v", rep.Summary)
	}
	if rep.Summary.EmptyFolderCount != 1 || rep.Summary.RootLooseFileCount != 3 || rep.Summary.ClutterFileCount != 3 {
		t.Fatalf("expected 1 empty folder, 3 root loose, 3 clutter; got %+v", rep.Summary)
	}

	// 2. Bad plan (trashing a non-duplicate or deleting both copies) must fail validation.
	badPlan := &Plan{
		Version: 1,
		Account: acct.Name,
		Operations: []Operation{
			{Op: OpTrashDuplicate, FileID: note.ID, KeepID: inv1.ID}, // different MD5!
		},
	}
	badVal := ValidatePlan(badPlan, acct, store)
	if badVal.Valid {
		t.Fatalf("expected MD5 mismatch duplicate plan to fail validation")
	}

	// 2b. Strict JSON parser must reject misspelled keys like "dest" or "new_name"!
	if _, err := ParsePlanBytes([]byte(`{"version":1,"account":"personal","operations":[{"op":"move","file_id":"fil_1","dest":"/Docs"}]}`)); err == nil {
		t.Fatalf("expected ParsePlanBytes to reject unknown key 'dest'")
	}

	// 2c. Move with neither to_folder nor rename must fail validation!
	noopMove := &Plan{Version: 1, Account: acct.Name, Operations: []Operation{{Op: OpMove, FileID: note.ID}}}
	if ValidatePlan(noopMove, acct, store).Valid {
		t.Fatalf("expected move without to_folder or rename to fail validation")
	}

	emptyFld, err := store.ResolvePath(acct.Name, root.ID, "EmptyOld")
	if err != nil {
		t.Fatal(err)
	}

	// 3. Valid reorganisation plan: mkdir, move+rename, trash verified duplicate, trash empty folder.
	goodPlan := &Plan{
		Version: 1,
		Account: acct.Name,
		Summary: "Organise loose files, deduplicate Scan_001, and remove empty folder",
		Operations: []Operation{
			{Op: OpMkdir, Path: "/Docs/Finance", Reason: "Invoices"},
			{Op: OpMkdir, Path: "/Notes", Reason: "Markdown notes"},
			{Op: OpMove, FileID: inv1.ID, ToFolder: "/Docs/Finance", Rename: "2026-invoice-001.pdf", Reason: "Normalise scan name"},
			{Op: OpMove, FileID: note.ID, ToFolder: "/Notes", Rename: "agentdrive-brainstorm.md", Reason: "Clear title"},
			{Op: OpTrashDuplicate, FileID: invDup.ID, KeepID: inv1.ID, Reason: "Exact MD5 duplicate"},
			{Op: OpTrashEmptyFolder, FileID: emptyFld.ID, Reason: "Clean unused empty folder"},
		},
	}

	journalsDir := filepath.Join(t.TempDir(), "journals")

	// Dry-run first.
	dryRes, err := ApplyPlan(ctx, goodPlan, acct, store, fb, journalsDir, true)
	if err != nil {
		t.Fatalf("ApplyPlan dry-run: %v", err)
	}
	if len(dryRes.Actions) != 6 {
		t.Fatalf("expected 6 dry-run actions, got %d", len(dryRes.Actions))
	}

	// Live apply.
	applyRes, err := ApplyPlan(ctx, goodPlan, acct, store, fb, journalsDir, false)
	if err != nil {
		t.Fatalf("ApplyPlan live: %v", err)
	}
	if applyRes.JournalPath == "" {
		t.Fatalf("expected rollback journal path")
	}

	// Verify final organised state in SQLite (including empty folder trashed!).
	movedInv, err := store.ResolvePath(acct.Name, root.ID, "Docs/Finance/2026-invoice-001.pdf")
	if err != nil || movedInv.ID != inv1.ID {
		t.Fatalf("expected moved invoice at /Docs/Finance/2026-invoice-001.pdf: %v", err)
	}
	trashedMeta, _ := fb.GetFile(ctx, invDup.ID)
	if !trashedMeta.Trashed {
		t.Fatalf("expected duplicate to be trashed")
	}
	trashedEmpty, _ := fb.GetFile(ctx, emptyFld.ID)
	if !trashedEmpty.Trashed {
		t.Fatalf("expected EmptyOld to be trashed")
	}

	// 4. Rollback dry-run must accurately predict trashing created empty folders (not falsely 'keep non-empty')!
	journal, err := LoadJournal(applyRes.JournalPath)
	if err != nil {
		t.Fatalf("LoadJournal: %v", err)
	}
	rbDry, err := RollbackJournal(ctx, journal, acct, store, fb, true)
	if err != nil {
		t.Fatalf("RollbackJournal dry-run: %v", err)
	}
	for _, a := range rbDry.Actions {
		if strings.Contains(a, "keep non-empty") {
			t.Fatalf("rollback dry-run falsely predicted keeping created empty folder: %s", a)
		}
	}

	// 5. Real rollback restores everything cleanly!
	rbRes, err := RollbackJournal(ctx, journal, acct, store, fb, false)
	if err != nil {
		t.Fatalf("RollbackJournal: %v", err)
	}
	if rbRes.Reverted == 0 {
		t.Fatalf("expected reverted operations > 0")
	}

	// Confirm original files and empty folder are restored!
	origInv, err := store.ResolvePath(acct.Name, root.ID, "Scan_001.pdf")
	if err != nil || origInv.ID != inv1.ID {
		t.Fatalf("expected Scan_001.pdf restored at root: %v", err)
	}
	restoredDup, _ := fb.GetFile(ctx, invDup.ID)
	if restoredDup.Trashed {
		t.Fatalf("expected duplicate untrashed after rollback")
	}
	restoredEmpty, _ := fb.GetFile(ctx, emptyFld.ID)
	if restoredEmpty.Trashed {
		t.Fatalf("expected EmptyOld untrashed after rollback")
	}
}
