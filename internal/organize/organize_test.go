package organize

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestExpandedAuditMetricsAndHealthScore(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// 1. Clean account should score 100 / Grade A with zero orphans and exact age buckets.
	fbClean := drive.NewFakeBackend("clean@example.com", 100*1024*1024)
	cleanRoot, _ := fbClean.EnsureFolder(ctx, "root", "AgentDrive")
	cleanDocs, _ := fbClean.EnsureFolder(ctx, cleanRoot.ID, "Docs")
	cleanFile, _ := fbClean.UploadNew(ctx, cleanDocs.ID, "architecture.md", "text/markdown", strings.NewReader("# Clean Doc"))
	if _, err := store.SyncAccount(ctx, "clean", cleanRoot.ID, cleanRoot.Name, fbClean, true); err != nil {
		t.Fatal(err)
	}
	// Update modified time explicitly so it's deterministic relative to now.
	cleanFile.ModifiedTime = now.AddDate(0, 0, -5)
	if err := store.UpsertFile("clean", cleanFile); err != nil {
		t.Fatal(err)
	}

	cleanRep, _, err := auditSubtreeAt(store, "clean", cleanRoot.ID, "/", 50, now)
	if err != nil {
		t.Fatalf("auditSubtreeAt clean: %v", err)
	}
	if cleanRep.Summary.HealthScore != 100 || cleanRep.Summary.HealthGrade != "A" {
		t.Fatalf("expected clean Drive health 100/A, got %d/%s (notes=%v)",
			cleanRep.Summary.HealthScore, cleanRep.Summary.HealthGrade, cleanRep.Summary.HealthNotes)
	}
	if cleanRep.Summary.OrphanFileCount != 0 {
		t.Fatalf("expected 0 orphans on clean agent-disk Drive (My Drive ancestor must be excluded), got %d", cleanRep.Summary.OrphanFileCount)
	}

	// 2. Rich account with staleness brackets, sharing, ownership, quota breakdown, orphans, and issues.
	fb := drive.NewFakeBackend("rich@example.com", 10*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	archive, _ := fb.EnsureFolder(ctx, root.ID, "Archive")
	team, _ := fb.EnsureFolder(ctx, root.ID, "Team")
	if _, err := store.SyncAccount(ctx, "rich", root.ID, root.Name, fb, true); err != nil {
		t.Fatal(err)
	}

	// Manually seed files across all 6 age buckets, sharing/ownership combos, and an orphan.
	seedFiles := []*drive.File{
		{
			ID: "f_fresh", Name: "recent.pdf", MimeType: "application/pdf", Size: 1000, MD5: "md5_fresh",
			ModifiedTime: now.AddDate(0, 0, -10), Parents: []string{archive.ID}, OwnedByMe: true, Shared: false,
		},
		{
			ID: "f_3m", Name: "quarter.csv", MimeType: "text/csv", Size: 2000, MD5: "md5_3m",
			ModifiedTime: now.AddDate(0, -3, 0), Parents: []string{archive.ID}, OwnedByMe: true, Shared: true,
		},
		{
			ID: "f_9m", Name: "old_9m.zip", MimeType: "application/zip", Size: 4000, MD5: "md5_9m",
			ModifiedTime: now.AddDate(0, -9, 0), Parents: []string{archive.ID}, OwnedByMe: true, Shared: false,
		},
		{
			ID: "f_18m", Name: "legacy_18m.mov", MimeType: "video/quicktime", Size: 8000, MD5: "md5_18m",
			ModifiedTime: now.AddDate(-1, -6, 0), Parents: []string{team.ID}, OwnedByMe: false, Shared: true,
		},
		{
			ID: "f_3y", Name: "ancient_3y.tar.gz", MimeType: "application/gzip", Size: 16000, MD5: "md5_3y",
			ModifiedTime: now.AddDate(-3, 0, 0), Parents: []string{team.ID}, OwnedByMe: true, Shared: true,
		},
		{
			ID: "f_unknown", Name: "nodate.txt", MimeType: "text/plain", Size: 500, MD5: "md5_nodate",
			Parents: []string{archive.ID}, OwnedByMe: true, Shared: false,
		},
		// Sibling name collision + duplicate MD5 in root
		{
			ID: "f_dup1", Name: "Copy of report.pdf", MimeType: "application/pdf", Size: 5000, MD5: "md5_dup",
			ModifiedTime: now.AddDate(0, 0, -2), Parents: []string{root.ID}, OwnedByMe: true, Shared: false,
		},
		{
			ID: "f_dup2", Name: "Copy of report.pdf", MimeType: "application/pdf", Size: 5000, MD5: "md5_dup",
			ModifiedTime: now.AddDate(0, 0, -1), Parents: []string{root.ID}, OwnedByMe: true, Shared: false,
		},
		// Orphan files (empty parents and missing parent ID)
		{
			ID: "f_orphan_empty", Name: "floating.bin", MimeType: "application/octet-stream", Size: 123,
			ModifiedTime: now.AddDate(0, 0, -1), Parents: nil, OwnedByMe: false, Shared: true,
		},
		{
			ID: "f_orphan_missing", Name: "detached.bin", MimeType: "application/octet-stream", Size: 456,
			ModifiedTime: now.AddDate(0, 0, -1), Parents: []string{"nonexistent_parent"}, OwnedByMe: true,
		},
	}
	for _, f := range seedFiles {
		if err := store.UpsertFile("rich", f); err != nil {
			t.Fatalf("UpsertFile %s: %v", f.ID, err)
		}
	}

	rep, _, err := auditSubtreeAt(store, "rich", root.ID, "/", 50, now)
	if err != nil {
		t.Fatalf("auditSubtreeAt rich: %v", err)
	}
	s := rep.Summary
	if s.TotalFiles != 8 {
		t.Fatalf("TotalFiles = %d; want 8", s.TotalFiles)
	}
	if s.Stale6mCount != 3 || s.Stale6mBytes != 4000+8000+16000 {
		t.Errorf("Stale6m = (%d, %d); want (3, 28000)", s.Stale6mCount, s.Stale6mBytes)
	}
	if s.Stale1yCount != 2 || s.Stale1yBytes != 8000+16000 {
		t.Errorf("Stale1y = (%d, %d); want (2, 24000)", s.Stale1yCount, s.Stale1yBytes)
	}
	if s.Stale2yCount != 1 || s.Stale2yBytes != 16000 {
		t.Errorf("Stale2y = (%d, %d); want (1, 16000)", s.Stale2yCount, s.Stale2yBytes)
	}
	if s.SharedFileCount != 3 || s.SharedFileBytes != 2000+8000+16000 {
		t.Errorf("Shared = (%d, %d); want (3, 26000)", s.SharedFileCount, s.SharedFileBytes)
	}
	if s.OwnedByMeCount != 7 || s.OwnedByMeBytes != 1000+2000+4000+16000+500+5000+5000 {
		t.Errorf("OwnedByMe = (%d, %d); want (7, 33500)", s.OwnedByMeCount, s.OwnedByMeBytes)
	}
	if s.SharedWithMeCount != 1 || s.SharedWithMeBytes != 8000 {
		t.Errorf("SharedWithMe = (%d, %d); want (1, 8000)", s.SharedWithMeCount, s.SharedWithMeBytes)
	}
	if s.OrphanFileCount != 2 {
		t.Errorf("OrphanFileCount = %d; want 2", s.OrphanFileCount)
	}
	if s.QuotaLimit != 10*1024*1024*1024 {
		t.Errorf("QuotaLimit = %d; want 10 GiB", s.QuotaLimit)
	}
	if s.LastSyncAt.IsZero() {
		t.Errorf("expected non-zero LastSyncAt")
	}

	// Verify ordered AgeBuckets.
	wantLabels := []string{"<30d", "30d-6m", "6m-1y", "1y-2y", ">2y", "unknown"}
	wantCounts := []int{3, 1, 1, 1, 1, 1}
	if len(rep.AgeBuckets) != len(wantLabels) {
		t.Fatalf("len(AgeBuckets) = %d; want %d", len(rep.AgeBuckets), len(wantLabels))
	}
	for i, lbl := range wantLabels {
		if rep.AgeBuckets[i].Label != lbl || rep.AgeBuckets[i].Count != wantCounts[i] {
			t.Errorf("AgeBuckets[%d] = %+v; want label=%s count=%d", i, rep.AgeBuckets[i], lbl, wantCounts[i])
		}
	}

	// Verify StaleLargest and SharedLargest ordering + FileRef enrichment.
	if len(rep.StaleLargest) != 2 || rep.StaleLargest[0].ID != "f_3y" || rep.StaleLargest[1].ID != "f_18m" {
		t.Errorf("unexpected StaleLargest: %+v", rep.StaleLargest)
	}
	if len(rep.SharedLargest) != 3 || rep.SharedLargest[0].ID != "f_3y" || !rep.SharedLargest[0].Shared || !rep.SharedLargest[0].OwnedByMe {
		t.Errorf("unexpected SharedLargest[0]: %+v", rep.SharedLargest)
	}
	if rep.SharedLargest[1].ID != "f_18m" || !rep.SharedLargest[1].Shared || rep.SharedLargest[1].OwnedByMe {
		t.Errorf("unexpected SharedLargest[1]: %+v", rep.SharedLargest)
	}

	// Verify HealthScore dropped meaningfully and explains reasons.
	if s.HealthScore >= 90 || s.HealthScore < 0 || len(s.HealthNotes) == 0 {
		t.Errorf("expected degraded HealthScore with notes; got score=%d grade=%s notes=%v",
			s.HealthScore, s.HealthGrade, s.HealthNotes)
	}

	// Subfolder audit must NOT flag sibling folders as orphans.
	subRep, _, err := auditSubtreeAt(store, "rich", archive.ID, "/Archive", 50, now)
	if err != nil {
		t.Fatalf("auditSubtreeAt subfolder: %v", err)
	}
	if subRep.Summary.OrphanFileCount != 0 {
		t.Errorf("subfolder audit OrphanFileCount = %d; want 0", subRep.Summary.OrphanFileCount)
	}

	// Verify computeHealth covers trash bloat, sync staleness, and QuotaOtherUsage logic.
	score, grade, notes := computeHealth(healthInput{
		TotalFiles:      10,
		TotalBytes:      1000,
		QuotaUsage:      1000,
		QuotaTrashUsage: 300, // 30% trash bloat
		OldestSyncAt:    now.AddDate(0, 0, -10),
		Now:             now,
	})
	if score != 81 || grade != "B" {
		t.Errorf("trash+stale health = %d/%s (notes=%v); want 81/B", score, grade, notes)
	}
}

func TestAuditAllPooledAndCrossAccountDuplicates(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// Account 1: personal (2 TB quota)
	fb1 := drive.NewFakeBackend("alice@personal.test", 2*1024*1024*1024*1024)
	r1, _ := fb1.EnsureFolder(ctx, "root", "AgentDrive")
	pDocs, _ := fb1.EnsureFolder(ctx, r1.ID, "Docs")
	// Two identical copies of "shared_deck" inside personal (within-account dup), plus one unique huge stale file.
	d1a, _ := fb1.UploadNew(ctx, pDocs.ID, "deck-v1.pdf", "application/pdf", strings.NewReader(strings.Repeat("A", 1000)))
	d1b, _ := fb1.UploadNew(ctx, pDocs.ID, "deck-copy.pdf", "application/pdf", strings.NewReader(strings.Repeat("A", 1000)))
	u1, _ := fb1.UploadNew(ctx, pDocs.ID, "dataset.parquet", "application/octet-stream", strings.NewReader(strings.Repeat("X", 5000)))
	if _, err := store.SyncAccount(ctx, "personal", r1.ID, r1.Name, fb1, true); err != nil {
		t.Fatal(err)
	}
	u1.ModifiedTime = now.AddDate(-2, -1, 0)
	_ = store.UpsertFile("personal", u1)
	d1a.ModifiedTime = now.AddDate(0, 0, -5)
	_ = store.UpsertFile("personal", d1a)
	d1b.ModifiedTime = now.AddDate(0, 0, -4)
	_ = store.UpsertFile("personal", d1b)

	// Account 2: work (1 TB quota)
	fb2 := drive.NewFakeBackend("alice@work.test", 1*1024*1024*1024*1024)
	r2 := fb2.RootID()
	wDocs, _ := fb2.EnsureFolder(ctx, r2, "Reports")
	// Same content as personal's deck-v1.pdf (creates a 3-copy cross-account group with 2000 wasted bytes total!).
	d2, _ := fb2.UploadNew(ctx, wDocs.ID, "deck-work.pdf", "application/pdf", strings.NewReader(strings.Repeat("A", 1000)))
	// Pure cross-account duplicate (1 copy in personal? Let's put unique-in-work file + pure cross-account file).
	c2, _ := fb2.UploadNew(ctx, wDocs.ID, "handbook.md", "text/markdown", strings.NewReader(strings.Repeat("B", 2000)))
	if _, err := store.SyncAccount(ctx, "work", r2, "My Drive", fb2, true); err != nil {
		t.Fatal(err)
	}
	d2.ModifiedTime = now.AddDate(0, -2, 0)
	_ = store.UpsertFile("work", d2)
	c2.ModifiedTime = now.AddDate(-1, -3, 0)
	_ = store.UpsertFile("work", c2)

	// Also add matching "B"*2000 file to personal so it's a pure cross-account duplicate (not within-account).
	c1 := &drive.File{
		ID: "fil_cross_only", Name: "handbook-backup.md", MimeType: "text/markdown",
		Size: c2.Size, MD5: c2.MD5, ModifiedTime: now.AddDate(0, 0, -1),
		Parents: []string{pDocs.ID}, OwnedByMe: true,
	}
	if err := store.UpsertFile("personal", c1); err != nil {
		t.Fatal(err)
	}

	pooled, err := auditAllAt(store, []AccountScope{
		{Account: "personal", RootFolderID: r1.ID, ScopePath: "/"},
		{Account: "work", RootFolderID: r2, ScopePath: "/"},
	}, 50, now)
	if err != nil {
		t.Fatalf("auditAllAt: %v", err)
	}

	if pooled.TotalAccounts != 2 {
		t.Fatalf("TotalAccounts = %d; want 2", pooled.TotalAccounts)
	}
	if pooled.TotalFiles != 6 {
		t.Errorf("TotalFiles = %d; want 6", pooled.TotalFiles)
	}
	wantTotalBytes := int64(1000 + 1000 + 5000 + 2000 + 1000 + 2000)
	if pooled.TotalBytes != wantTotalBytes {
		t.Errorf("TotalBytes = %d; want %d", pooled.TotalBytes, wantTotalBytes)
	}
	wantQuotaLimit := int64(3 * 1024 * 1024 * 1024 * 1024)
	if pooled.TotalQuotaLimit != wantQuotaLimit {
		t.Errorf("TotalQuotaLimit = %d; want %d", pooled.TotalQuotaLimit, wantQuotaLimit)
	}
	if pooled.TotalQuotaFree != pooled.TotalQuotaLimit-pooled.TotalQuotaUsage {
		t.Errorf("TotalQuotaFree = %d; want %d", pooled.TotalQuotaFree, pooled.TotalQuotaLimit-pooled.TotalQuotaUsage)
	}

	// Verify exact duplicate counts and ZERO double-counting:
	// - MD5("A"*1000): 3 copies total (2 in personal, 1 in work) -> 2000 bytes wasted across pool (1 within-account + 1 cross-account)
	// - MD5("B"*2000): 2 copies total (1 in personal, 1 in work) -> 2000 bytes wasted across pool (0 within-account + 1 cross-account)
	// Total wasted across pool MUST be 4000 (NOT 5000!).
	if pooled.WithinAccountDuplicateGroups != 1 {
		t.Errorf("WithinAccountDuplicateGroups = %d; want 1", pooled.WithinAccountDuplicateGroups)
	}
	if pooled.CrossAccountDuplicateGroups != 2 {
		t.Errorf("CrossAccountDuplicateGroups = %d; want 2", pooled.CrossAccountDuplicateGroups)
	}
	if pooled.TotalWastedDuplicateBytes != 4000 {
		t.Errorf("TotalWastedDuplicateBytes = %d; want 4000 (must not double-count within+cross)", pooled.TotalWastedDuplicateBytes)
	}
	if len(pooled.CrossAccountDuplicates) != 2 {
		t.Fatalf("len(CrossAccountDuplicates) = %d; want 2", len(pooled.CrossAccountDuplicates))
	}
	for _, grp := range pooled.CrossAccountDuplicates {
		if len(grp.Accounts) != 2 || grp.Accounts[0] != "personal" || grp.Accounts[1] != "work" {
			t.Errorf("unexpected cross-account group accounts: %+v", grp)
		}
	}

	// LargestFiles across pool should lead with personal's 5000-byte dataset.parquet.
	if len(pooled.LargestFiles) == 0 || pooled.LargestFiles[0].Account != "personal" || pooled.LargestFiles[0].Name != "dataset.parquet" {
		t.Errorf("unexpected pooled LargestFiles[0]: %+v", pooled.LargestFiles)
	}
	// StaleLargest should have personal's 5000-byte >2y dataset and work's 2000-byte >1y handbook.
	if len(pooled.StaleLargest) != 2 || pooled.StaleLargest[0].Name != "dataset.parquet" || pooled.StaleLargest[1].Account != "work" {
		t.Errorf("unexpected pooled StaleLargest: %+v", pooled.StaleLargest)
	}

	if pooled.CombinedHealthScore >= 90 || pooled.CombinedHealthGrade == "" || len(pooled.HealthNotes) == 0 {
		t.Errorf("unexpected combined health: score=%d grade=%s notes=%v",
			pooled.CombinedHealthScore, pooled.CombinedHealthGrade, pooled.HealthNotes)
	}

	// Verify flat JSON marshalling of CrossAccountFileRef ("account" + FileRef fields at top level) and non-null slices.
	raw, err := json.Marshal(pooled)
	if err != nil {
		t.Fatalf("json.Marshal pooled: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal pooled: %v", err)
	}
	largestArr, ok := decoded["largest_files"].([]any)
	if !ok || len(largestArr) == 0 {
		t.Fatalf("expected non-empty largest_files array in JSON")
	}
	firstRef := largestArr[0].(map[string]any)
	if firstRef["account"] != "personal" || firstRef["name"] != "dataset.parquet" {
		t.Fatalf("expected flattened CrossAccountFileRef JSON, got %+v", firstRef)
	}
}
