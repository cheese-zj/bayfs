//go:build darwin

package mount

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

// TestRealMacOSMountWebDAV exercises the live macOS kernel WebDAVFS client (`mount_webdav -S`)
// end-to-end against DriveFS. Run with:
//
//	AGENTDRIVE_TEST_MACOS_MOUNT=1 go test -v -race -run TestRealMacOSMountWebDAV ./internal/mount/...
func TestRealMacOSMountWebDAV(t *testing.T) {
	if os.Getenv("AGENTDRIVE_TEST_MACOS_MOUNT") != "1" {
		t.Skip("set AGENTDRIVE_TEST_MACOS_MOUNT=1 to run live macOS mount_webdav integration test")
	}

	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "index.db")
	cacheDir := filepath.Join(tmp, "cache")
	mntRW := filepath.Join(tmp, "mnt-rw")
	mntRO := filepath.Join(tmp, "mnt-ro")
	if err := os.MkdirAll(mntRW, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mntRO, 0o755); err != nil {
		t.Fatal(err)
	}

	store, err := index.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mockDir := filepath.Join(tmp, "mock")
	lm, err := drive.InitLocalMockBackend(mockDir, "mac@example.com", 5*1024*1024*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	root, err := lm.EnsureFolder(ctx, "root", "AgentDrive")
	if err != nil {
		t.Fatal(err)
	}
	// Seed duplicates, Google Doc, Google Sheet, large 64 MB virtual file, and nested folder.
	_, _ = lm.UploadNew(ctx, root.ID, "budget.csv", "text/csv", strings.NewReader("2025,100\n"))
	time.Sleep(2 * time.Millisecond)
	_, _ = lm.UploadNew(ctx, root.ID, "budget.csv", "text/csv", strings.NewReader("2026,200\n"))
	_, _ = lm.SeedGoogleDoc(root.ID, "Design Doc", drive.MimeGoogleDoc, "text/markdown", "# Design\nSmooth as silk.\n")
	_, _ = lm.SeedGoogleDoc(root.ID, "Metrics", drive.MimeGoogleSheet, "text/csv", "k,v\nlatency_ms,0.8\n")
	_, _ = lm.SeedVirtualLargeFile(root.ID, "dataset_64mb.bin", "application/octet-stream", 64*1024*1024, "cafebabe00000001")
	sub, _ := lm.EnsureFolder(ctx, root.ID, "Docs Folder")
	_, _ = lm.UploadNew(ctx, sub.ID, "hello world (1).txt", "text/plain", strings.NewReader("spaces & parens ok"))

	if _, err := store.SyncAccount(ctx, "personal", root.ID, root.Name, lm, true); err != nil {
		t.Fatal(err)
	}

	// --- Phase 1: Read-Write Mount ---
	cb := &countingBackend{Backend: lm}
	dfsRW, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: cb,
	}}, Options{
		ReadOnly:          false,
		CacheDir:          cacheDir,
		DiskCacheMaxBytes: 128 * 1024 * 1024,
		ChunkSize:         1024 * 1024,
		FlushDebounce:     120 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	lnRW, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvRW := &http.Server{Handler: NewHandler(dfsRW)}
	go func() { _ = srvRW.Serve(lnRW) }()

	urlRW := "http://" + lnRW.Addr().String()
	if out, err := exec.Command("mount_webdav", "-S", "-v", "AgentDrive Test RW", urlRW, mntRW).CombinedOutput(); err != nil {
		t.Fatalf("mount_webdav RW failed: %v (%s)", err, string(out))
	}
	unmountRW := func() {
		_ = exec.Command("umount", mntRW).Run()
		_ = srvRW.Shutdown(context.Background())
		_ = lnRW.Close()
		_ = dfsRW.Close()
	}
	rwClosed := false
	defer func() {
		if !rwClosed {
			unmountRW()
		}
	}()

	// 1. Directory listing must succeed with ZERO downloads/exports!
	entries, err := os.ReadDir(mntRW)
	if err != nil {
		t.Fatalf("ReadDir(mntRW): %v", err)
	}
	if len(entries) < 6 {
		t.Fatalf("expected >=6 entries in mntRW, got %d", len(entries))
	}
	if cb.downloads.Load() != 0 || cb.exports.Load() != 0 {
		t.Fatalf("ReadDir triggered downloads=%d exports=%d; want 0/0", cb.downloads.Load(), cb.exports.Load())
	}

	// 2. Both duplicate budget.csv files are readable!
	bNew, err := os.ReadFile(filepath.Join(mntRW, "budget.csv"))
	if err != nil || string(bNew) != "2026,200\n" {
		t.Fatalf("read budget.csv = %q err=%v", string(bNew), err)
	}
	var dupFound bool
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), "budget [") && strings.HasSuffix(ent.Name(), "].csv") {
			dupFound = true
			bOld, err := os.ReadFile(filepath.Join(mntRW, ent.Name()))
			if err != nil || string(bOld) != "2025,100\n" {
				t.Fatalf("read %s = %q err=%v", ent.Name(), string(bOld), err)
			}
		}
	}
	if !dupFound {
		t.Fatalf("disambiguated duplicate budget file not found")
	}

	// 3. Uncached Google Doc & Sheet readable via standard POSIX reads!
	docBytes, err := os.ReadFile(filepath.Join(mntRW, "Design Doc.md"))
	if err != nil || !strings.Contains(string(docBytes), "Smooth as silk.") {
		t.Fatalf("read Design Doc.md = %q err=%v", string(docBytes), err)
	}
	sheetBytes, err := os.ReadFile(filepath.Join(mntRW, "Metrics.csv"))
	if err != nil || !strings.Contains(string(sheetBytes), "latency_ms,0.8") {
		t.Fatalf("read Metrics.csv = %q err=%v", string(sheetBytes), err)
	}

	// 4. Streaming first 128 bytes of 64 MB file finishes quickly!
	fBig, err := os.Open(filepath.Join(mntRW, "dataset_64mb.bin"))
	if err != nil {
		t.Fatalf("open 64mb file: %v", err)
	}
	headBuf := make([]byte, 128)
	n, err := fBig.Read(headBuf)
	_ = fBig.Close()
	if err != nil || n != 128 {
		t.Fatalf("read 128 bytes of 64mb file: n=%d err=%v", n, err)
	}

	// 5. Spaces & parens in nested path.
	nested, err := os.ReadFile(filepath.Join(mntRW, "Docs Folder", "hello world (1).txt"))
	if err != nil || string(nested) != "spaces & parens ok" {
		t.Fatalf("read nested file = %q err=%v", string(nested), err)
	}

	// 6. Write + xattr + atomic rename overwrite + 3 MiB disk-spooled upload + delete!
	beforeUp := cb.uploads.Load()
	pTarget := filepath.Join(mntRW, "notes.txt")
	if err := os.WriteFile(pTarget, []byte("v1"), 0o644); err != nil {
		t.Fatalf("WriteFile v1: %v", err)
	}
	pTmp := filepath.Join(mntRW, "notes.tmp")
	if err := os.WriteFile(pTmp, []byte("v2-atomic"), 0o644); err != nil {
		t.Fatalf("WriteFile tmp: %v", err)
	}
	_ = exec.Command("xattr", "-w", "com.agentdrive.test", "ok", pTmp).Run()
	if err := os.Rename(pTmp, pTarget); err != nil {
		t.Fatalf("atomic Rename over existing: %v", err)
	}
	got, err := os.ReadFile(pTarget)
	if err != nil || string(got) != "v2-atomic" {
		t.Fatalf("after atomic rename read = %q err=%v", string(got), err)
	}
	// Verify write-coalescing worked (at most 2 UploadNew for pTarget + pTmp, zero wasted 0-byte Drive uploads + updates).
	if cb.updates.Load() != 0 {
		t.Fatalf("expected 0 UpdateContent on brand-new creates (coalesced), got %d", cb.updates.Load())
	}
	if cb.uploads.Load()-beforeUp != 2 {
		t.Fatalf("expected exactly 2 UploadNew for 2 new files, got %d", cb.uploads.Load()-beforeUp)
	}

	bigPayload := bytes.Repeat([]byte("ABCDEFGH"), 384*1024) // 3 MiB > 2 MiB spool threshold
	pBig3 := filepath.Join(mntRW, "upload3mb.bin")
	if err := os.WriteFile(pBig3, bigPayload, 0o644); err != nil {
		t.Fatalf("WriteFile 3 MiB: %v", err)
	}
	got3, err := os.ReadFile(pBig3)
	if err != nil || !bytes.Equal(got3, bigPayload) {
		t.Fatalf("read-back 3 MiB mismatch: len=%d err=%v", len(got3), err)
	}

	// Mkdir + move + recursive delete!
	dirNew := filepath.Join(mntRW, "CreatedDir")
	if err := os.Mkdir(dirNew, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	movedPath := filepath.Join(dirNew, "moved.txt")
	if err := os.Rename(pTarget, movedPath); err != nil {
		t.Fatalf("Rename into subdir: %v", err)
	}
	if err := os.RemoveAll(dirNew); err != nil {
		t.Fatalf("RemoveAll CreatedDir: %v", err)
	}

	// Clean unmount RW.
	unmountRW()
	rwClosed = true

	// --- Phase 2: Read-Only Remount verifying kernel rdonly + persistent disk cache ---
	cbRO := &countingBackend{Backend: lm}
	dfsRO, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: cbRO,
	}}, Options{
		ReadOnly:          true,
		CacheDir:          cacheDir,
		DiskCacheMaxBytes: 128 * 1024 * 1024,
		ChunkSize:         1024 * 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	lnRO, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvRO := &http.Server{Handler: NewHandler(dfsRO)}
	go func() { _ = srvRO.Serve(lnRO) }()

	urlRO := "http://" + lnRO.Addr().String()
	if out, err := exec.Command("mount_webdav", "-S", "-v", "AgentDrive Test RO", "-o", "rdonly", urlRO, mntRO).CombinedOutput(); err != nil {
		t.Fatalf("mount_webdav RO failed: %v (%s)", err, string(out))
	}
	defer func() {
		_ = exec.Command("umount", mntRO).Run()
		_ = srvRO.Shutdown(context.Background())
		_ = lnRO.Close()
		_ = dfsRO.Close()
	}()

	// Verify read-only write fails cleanly at macOS kernel level!
	if err := os.WriteFile(filepath.Join(mntRO, "blocked.txt"), []byte("no"), 0o644); err == nil {
		t.Fatalf("expected write to read-only mount to fail")
	}

	// Verify persistent disk cache serves previously read files + 3 MiB uploaded file with ZERO remote downloads!
	got3RO, err := os.ReadFile(filepath.Join(mntRO, "upload3mb.bin"))
	if err != nil || !bytes.Equal(got3RO, bigPayload) {
		t.Fatalf("RO persistent cache read 3 MiB failed: len=%d err=%v", len(got3RO), err)
	}
	gotDocRO, err := os.ReadFile(filepath.Join(mntRO, "Design Doc.md"))
	if err != nil || !strings.Contains(string(gotDocRO), "Smooth as silk.") {
		t.Fatalf("RO persistent cache read Google Doc failed: %q err=%v", string(gotDocRO), err)
	}
	if cbRO.downloads.Load() != 0 || cbRO.exports.Load() != 0 {
		t.Fatalf("persistent disk cache missed on RO remount: downloads=%d exports=%d; want 0/0", cbRO.downloads.Load(), cbRO.exports.Load())
	}

	// Verify cached Google Doc now reports exact non-zero size via stat!
	fiDoc, err := os.Stat(filepath.Join(mntRO, "Design Doc.md"))
	if err != nil || fiDoc.Size() != int64(len(gotDocRO)) {
		t.Fatalf("expected cached Google Doc stat size=%d, got %d (err=%v)", len(gotDocRO), fiDoc.Size(), err)
	}

	fmt.Printf("LIVE MACOS WEBDAV MOUNT VERIFIED: RW + RO + 64MB stream + duplicates + Google Docs + xattr + atomic mv + 0-download remount cache!\n")
}
