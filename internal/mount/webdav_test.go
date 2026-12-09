package mount

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

// countingBackend wraps a drive.Backend to verify zero-download PROPFIND/HEAD,
// singleflight deduplication, write-coalescing, and disk cache hits.
type countingBackend struct {
	drive.Backend
	downloads atomic.Int64
	exports   atomic.Int64
	uploads   atomic.Int64
	updates   atomic.Int64
	delay     time.Duration
}

func (c *countingBackend) OpenDownload(ctx context.Context, id string, start, end int64) (io.ReadCloser, int64, error) {
	c.downloads.Add(1)
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	return c.Backend.OpenDownload(ctx, id, start, end)
}

func (c *countingBackend) OpenExport(ctx context.Context, id, exportMime string) (io.ReadCloser, error) {
	c.exports.Add(1)
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	return c.Backend.OpenExport(ctx, id, exportMime)
}

func (c *countingBackend) UploadNew(ctx context.Context, parentID, name, mimeType string, r io.Reader) (*drive.File, error) {
	c.uploads.Add(1)
	return c.Backend.UploadNew(ctx, parentID, name, mimeType, r)
}

func (c *countingBackend) UpdateContent(ctx context.Context, id, mimeType string, r io.Reader) (*drive.File, error) {
	c.updates.Add(1)
	return c.Backend.UpdateContent(ctx, id, mimeType, r)
}

func doDAV(h http.Handler, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, bodyReader)
	if body == "" && method == http.MethodPut {
		req.ContentLength = 0
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWebDAVMountMultiAccountJunkFilterAndGuards(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	fbPersonal := drive.NewFakeBackend("personal@example.com", 5*1024*1024*1024*1024)
	pRoot, _ := fbPersonal.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fbPersonal.UploadNew(ctx, pRoot.ID, "hello.txt", "text/plain", strings.NewReader("hello from agentdrive mount"))
	fbPersonal.PutGoogleDoc(pRoot.ID, "Spec", drive.MimeGoogleDoc, "text/markdown", []byte("# Spec\nMount works!\n"))
	_, _ = store.SyncAccount(ctx, "personal", pRoot.ID, pRoot.Name, fbPersonal, true)

	fbWork := drive.NewFakeBackend("work@example.com", 1024*1024*1024)
	_, _ = fbWork.UploadNew(ctx, fbWork.RootID(), "policy.txt", "text/plain", strings.NewReader("read only work doc"))
	_, _ = store.SyncAccount(ctx, "work", fbWork.RootID(), "My Drive", fbWork, true)

	mounts := []AccountMount{
		{
			Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: pRoot.ID},
			Backend: fbPersonal,
		},
		{
			Account: config.Account{Name: "work", Mode: config.ModeReadOnly, Access: config.AccessRO, RootFolderID: fbWork.RootID()},
			Backend: fbWork,
		},
	}

	dfs, err := NewDriveFS(store, mounts, Options{ReadOnly: false, StormLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer dfs.Close()
	handler := NewHandler(dfs)

	// 1. GET regular file from personal account.
	rec := doDAV(handler, "GET", "/personal/hello.txt", "", nil)
	if rec.Code != 200 || rec.Body.String() != "hello from agentdrive mount" {
		t.Fatalf("GET /personal/hello.txt = %d %q", rec.Code, rec.Body.String())
	}

	// 2. GET auto-exported Google Doc as .md!
	rec = doDAV(handler, "GET", "/personal/Spec.md", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Mount works!") {
		t.Fatalf("GET /personal/Spec.md = %d %q", rec.Code, rec.Body.String())
	}

	// 3. PROPFIND on multi-account root lists both accounts and quota.
	rec = doDAV(handler, "PROPFIND", "/", "", map[string]string{"Depth": "1"})
	if rec.Code != 207 || !strings.Contains(rec.Body.String(), "personal") || !strings.Contains(rec.Body.String(), "work") {
		t.Fatalf("PROPFIND / failed: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "quota-available-bytes") {
		t.Fatalf("expected RFC 4331 quota-available-bytes in PROPFIND /: %s", rec.Body.String())
	}

	// 4. PUT .DS_Store is handled ephemerally and NEVER uploaded to Drive!
	rec = doDAV(handler, "PUT", "/personal/.DS_Store", "finder-junk", nil)
	if rec.Code >= 300 {
		t.Fatalf("PUT .DS_Store expected 2xx, got %d", rec.Code)
	}
	if _, err := store.ResolvePath("personal", pRoot.ID, ".DS_Store"); err == nil {
		t.Fatalf(".DS_Store should never be stored in Drive")
	}

	// 5. PUT real file to writable personal succeeds; PUT to read-only work is forbidden (403)!
	rec = doDAV(handler, "PUT", "/personal/created-via-dav.txt", "dav write ok", nil)
	if rec.Code >= 300 {
		t.Fatalf("PUT real file failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.ResolvePath("personal", pRoot.ID, "created-via-dav.txt"); err != nil {
		t.Fatalf("expected created-via-dav.txt in index: %v", err)
	}

	rec = doDAV(handler, "PUT", "/work/blocked.txt", "nope", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected read-only work PUT to return 403, got %d", rec.Code)
	}

	// 6. DELETE on writable personal moves file to Trash (reversible).
	rec = doDAV(handler, "DELETE", "/personal/created-via-dav.txt", "", nil)
	if rec.Code >= 300 {
		t.Fatalf("DELETE failed: %d", rec.Code)
	}
	if _, err := store.ResolvePath("personal", pRoot.ID, "created-via-dav.txt"); err == nil {
		t.Fatalf("expected deleted file to be marked trashed in index")
	}
}

func TestWebDAVStormGuardAndCache(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("dev@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	for i := 1; i <= 4; i++ {
		_, _ = fb.UploadNew(ctx, root.ID, fmt.Sprintf("f%d.txt", i), "text/plain", strings.NewReader(fmt.Sprintf("payload-%d", i)))
	}
	_, _ = store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, true)

	warnings := 0
	dfs, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: fb,
	}}, Options{
		ReadOnly:    true,
		StormLimit:  2,
		BlockStorms: true,
		Logf: func(s string, _ ...any) {
			if strings.Contains(s, "storm") {
				warnings++
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dfs.Close()
	handler := NewHandler(dfs)

	// Verify read-only OPTIONS advertises Class 1 (macOS auto-rdonly) and blocks writes with 405.
	opt := doDAV(handler, "OPTIONS", "/", "", nil)
	if opt.Code != 200 || opt.Header().Get("DAV") != "1" {
		t.Fatalf("read-only OPTIONS DAV=%q code=%d; want DAV=1 code=200", opt.Header().Get("DAV"), opt.Code)
	}
	for _, m := range []string{"PUT", "DELETE", "MKCOL", "MOVE", "LOCK", "UNLOCK", "PROPPATCH"} {
		if r := doDAV(handler, m, "/f1.txt", "", nil); r.Code != http.StatusMethodNotAllowed {
			t.Fatalf("read-only %s = %d; want 405", m, r.Code)
		}
	}

	// First 2 unique files succeed; re-reading f1.txt hits LRU cache without tripping storm guard!
	if code := doDAV(handler, "GET", "/f1.txt", "", nil).Code; code != 200 {
		t.Fatalf("f1.txt = %d", code)
	}
	if code := doDAV(handler, "GET", "/f2.txt", "", nil).Code; code != 200 {
		t.Fatalf("f2.txt = %d", code)
	}
	if code := doDAV(handler, "GET", "/f1.txt", "", nil).Code; code != 200 {
		t.Fatalf("cached f1.txt = %d", code)
	}
	// 3rd unique file trips storm limit (2) and returns 429 Too Many Requests!
	if code := doDAV(handler, "GET", "/f3.txt", "", nil).Code; code != 429 {
		t.Fatalf("expected storm guard 429 on f3.txt, got %d", code)
	}
	if warnings == 0 {
		t.Fatalf("expected storm warning log")
	}
}

func TestZeroDownloadPropfindHeadAndDuplicates(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("dev@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fb.UploadNew(ctx, root.ID, "budget.csv", "text/csv", strings.NewReader("old-2025"))
	time.Sleep(2 * time.Millisecond)
	_, _ = fb.UploadNew(ctx, root.ID, "budget.csv", "text/csv", strings.NewReader("new-2026"))
	_, _ = fb.UploadNew(ctx, root.ID, "README.md", "text/markdown", strings.NewReader("upper"))
	time.Sleep(2 * time.Millisecond)
	_, _ = fb.UploadNew(ctx, root.ID, "readme.md", "text/markdown", strings.NewReader("lower"))
	_, _ = fb.UploadNew(ctx, root.ID, "Q1/Q2 Report.txt", "text/plain", strings.NewReader("slash-safe"))
	fb.PutGoogleDoc(root.ID, "Roadmap", drive.MimeGoogleDoc, "text/markdown", []byte("# Roadmap\n"))
	fb.PutGoogleDoc(root.ID, "Survey", "application/vnd.google-apps.form", "", nil)
	_, _ = store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, true)

	cb := &countingBackend{Backend: fb}
	dfs, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: cb,
	}}, Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer dfs.Close()
	handler := NewHandler(dfs)

	// PROPFIND Depth: 1 and infinity MUST make ZERO remote downloads/exports!
	rec := doDAV(handler, "PROPFIND", "/", "", map[string]string{"Depth": "1"})
	if rec.Code != 207 {
		t.Fatalf("PROPFIND / = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "Internal Server Error") {
		t.Fatalf("PROPFIND corrupted XML: %s", body)
	}
	if cb.downloads.Load() != 0 || cb.exports.Load() != 0 {
		t.Fatalf("PROPFIND triggered downloads=%d exports=%d; want 0/0", cb.downloads.Load(), cb.exports.Load())
	}

	// HEAD on regular file MUST also make ZERO remote downloads!
	hrec := doDAV(handler, "HEAD", "/budget.csv", "", nil)
	if hrec.Code != 200 || hrec.Header().Get("Content-Length") != "8" {
		t.Fatalf("HEAD /budget.csv = %d cl=%q", hrec.Code, hrec.Header().Get("Content-Length"))
	}
	if cb.downloads.Load() != 0 {
		t.Fatalf("HEAD triggered download! count=%d", cb.downloads.Load())
	}

	// Most recent duplicate keeps clean name; older duplicate gets deterministic [id] suffix.
	if g := doDAV(handler, "GET", "/budget.csv", "", nil); g.Code != 200 || g.Body.String() != "new-2026" {
		t.Fatalf("GET /budget.csv = %d %q; want new-2026", g.Code, g.Body.String())
	}
	if !strings.Contains(body, "budget%20%5B") {
		t.Fatalf("expected disambiguated duplicate budget in PROPFIND: %s", body)
	}

	// Unsupported Google Form exposed as readable .url.txt.
	if g := doDAV(handler, "GET", "/Survey.url.txt", "", nil); g.Code != 200 || !strings.Contains(g.Body.String(), "https://docs.google.com/") {
		t.Fatalf("GET /Survey.url.txt = %d %q", g.Code, g.Body.String())
	}

	// Sanitised slash name is readable.
	if g := doDAV(handler, "GET", escapeWebDAVHref("/Q1\u2236Q2 Report.txt"), "", nil); g.Code != 200 || g.Body.String() != "slash-safe" {
		t.Fatalf("GET slash-sanitised file = %d %q", g.Code, g.Body.String())
	}
}

func TestMacOSWriteCoalescingSidecarsLocksMoveAndProppatchSafety(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("dev@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fb.UploadNew(ctx, root.ID, "precious.txt", "text/plain", strings.NewReader("never-wipe-me"))
	_, _ = store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, true)

	cb := &countingBackend{Backend: fb}
	dfs, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: cb,
	}}, Options{
		ReadOnly:      false,
		FlushDebounce: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dfs.Close()
	handler := NewHandler(dfs)

	// 1. PROPPATCH MUST NEVER wipe an existing file to 0 bytes!
	ppBody := `<?xml version="1.0"?><D:propertyupdate xmlns:D="DAV:"><D:set><D:prop><Z:custom xmlns:Z="http://example.com/">val</Z:custom></D:prop></D:set></D:propertyupdate>`
	if r := doDAV(handler, "PROPPATCH", "/precious.txt", ppBody, nil); r.Code != 207 {
		t.Fatalf("PROPPATCH = %d %s", r.Code, r.Body.String())
	}
	if g := doDAV(handler, "GET", "/precious.txt", "", nil); g.Code != 200 || g.Body.String() != "never-wipe-me" {
		t.Fatalf("PROPPATCH corrupted file content: %d %q", g.Code, g.Body.String())
	}
	if cb.updates.Load() != 0 {
		t.Fatalf("PROPPATCH must not call UpdateContent; got %d", cb.updates.Load())
	}

	// 2. macOS create pattern: PUT (0) -> LOCK -> PUT (real) -> UNLOCK = EXACTLY ONE UploadNew!
	if r := doDAV(handler, "PUT", "/new.txt", "", nil); r.Code != 201 {
		t.Fatalf("PUT 0 = %d", r.Code)
	}
	lockXML := `<?xml version="1.0"?><D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner><D:href>apple</D:href></D:owner></D:lockinfo>`
	lrec := doDAV(handler, "LOCK", "/new.txt", lockXML, map[string]string{"Timeout": "Second-600"})
	if lrec.Code != 200 {
		t.Fatalf("LOCK /new.txt = %d %s", lrec.Code, lrec.Body.String())
	}
	tok := lrec.Header().Get("Lock-Token")
	if !strings.HasPrefix(tok, "<opaquelocktoken:") {
		t.Fatalf("expected RFC 4918 opaquelocktoken, got %q", tok)
	}
	// PUT without token must fail with 423 Locked!
	if r := doDAV(handler, "PUT", "/new.txt", "unauthorized", nil); r.Code != http.StatusLocked {
		t.Fatalf("unlocked PUT on locked file = %d; want 423", r.Code)
	}
	// PUT with token succeeds!
	if r := doDAV(handler, "PUT", "/new.txt", "coalesced-payload", map[string]string{"If": "(" + tok + ")"}); r.Code != 201 {
		t.Fatalf("locked PUT = %d %s", r.Code, r.Body.String())
	}
	if cb.uploads.Load() != 1 || cb.updates.Load() != 0 {
		t.Fatalf("write coalescing failed: uploads=%d updates=%d; want 1/0", cb.uploads.Load(), cb.updates.Load())
	}

	// 3. MOVE of LOCKED source onto UNLOCKED existing destination with NO Overwrite header!
	// (Exercises BOTH RFC 4918 default Overwrite=T AND Go issue #43556 fix!)
	mrec := doDAV(handler, "MOVE", "/new.txt", "", map[string]string{
		"Destination": "http://example.com/precious.txt",
		"If":          "(" + tok + ")",
	})
	if mrec.Code != 204 {
		t.Fatalf("MOVE locked->existing = %d %s; want 204", mrec.Code, mrec.Body.String())
	}
	if g := doDAV(handler, "GET", "/precious.txt", "", nil); g.Code != 200 || g.Body.String() != "coalesced-payload" {
		t.Fatalf("after atomic MOVE overwrite: %d %q", g.Code, g.Body.String())
	}
	// Unlock moved token cleanly.
	if u := doDAV(handler, "UNLOCK", "/precious.txt", "", map[string]string{"Lock-Token": tok}); u.Code != 204 {
		t.Fatalf("UNLOCK = %d", u.Code)
	}

	// 4. AppleDouble ._* full lifecycle (PUT -> LOCK -> PUT -> PROPFIND -> GET -> MOVE -> DELETE) with ZERO Drive uploads!
	beforeUploads := cb.uploads.Load()
	if r := doDAV(handler, "PUT", "/._precious.txt", "", nil); r.Code != 201 {
		t.Fatalf("PUT ._ = %d", r.Code)
	}
	sl := doDAV(handler, "LOCK", "/._precious.txt", lockXML, nil)
	if sl.Code != 200 {
		t.Fatalf("LOCK ._ = %d", sl.Code)
	}
	stok := sl.Header().Get("Lock-Token")
	if r := doDAV(handler, "PUT", "/._precious.txt", "appledouble-xattr-bytes", map[string]string{"If": "(" + stok + ")"}); r.Code != 201 {
		t.Fatalf("PUT ._ data = %d", r.Code)
	}
	if r := doDAV(handler, "PROPFIND", "/._precious.txt", "", map[string]string{"Depth": "0"}); r.Code != 207 {
		t.Fatalf("PROPFIND ._ = %d", r.Code)
	}
	if r := doDAV(handler, "GET", "/._precious.txt", "", nil); r.Code != 200 || r.Body.String() != "appledouble-xattr-bytes" {
		t.Fatalf("GET ._ = %d %q", r.Code, r.Body.String())
	}
	if r := doDAV(handler, "UNLOCK", "/._precious.txt", "", map[string]string{"Lock-Token": stok}); r.Code != 204 {
		t.Fatalf("UNLOCK ._ = %d", r.Code)
	}
	if r := doDAV(handler, "MOVE", "/._precious.txt", "", map[string]string{"Destination": "http://example.com/._renamed.txt"}); r.Code != 201 {
		t.Fatalf("MOVE ._ = %d", r.Code)
	}
	if r := doDAV(handler, "DELETE", "/._renamed.txt", "", nil); r.Code != 204 {
		t.Fatalf("DELETE ._ = %d", r.Code)
	}
	if cb.uploads.Load() != beforeUploads {
		t.Fatalf("AppleDouble sidecar leaked to Google Drive! uploads jumped %d -> %d", beforeUploads, cb.uploads.Load())
	}

	// 5. Spotlight virtual markers and /.Trashes MKCOL rejection.
	if r := doDAV(handler, "PROPFIND", "/.metadata_never_index", "", map[string]string{"Depth": "0"}); r.Code != 207 {
		t.Fatalf("PROPFIND /.metadata_never_index = %d; want 207", r.Code)
	}
	if r := doDAV(handler, "MKCOL", "/.Trashes", "", nil); r.Code != http.StatusForbidden {
		t.Fatalf("MKCOL /.Trashes = %d; want 403", r.Code)
	}

	// 6. Genuine empty file (touch: PUT 0 -> debounce flush) persists to Drive cleanly!
	if r := doDAV(handler, "PUT", "/touched-empty.txt", "", nil); r.Code != 201 {
		t.Fatalf("PUT empty = %d", r.Code)
	}
	time.Sleep(160 * time.Millisecond)
	if _, err := store.ResolvePath("personal", root.ID, "touched-empty.txt"); err != nil {
		t.Fatalf("expected debounced empty file to flush to SQLite/Drive: %v", err)
	}
}

func TestSingleflightChunkedRangeAndPersistentDiskCache(t *testing.T) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Build a 160 KiB file with distinct bytes per position to verify exact range assembly.
	payload := make([]byte, 160*1024)
	for i := range payload {
		payload[i] = byte((i*31 + 7) % 251)
	}
	fb := drive.NewFakeBackend("dev@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fb.UploadNew(ctx, root.ID, "small.bin", "application/octet-stream", bytes.NewReader([]byte("small-payload-12345")))
	_, _ = fb.UploadNew(ctx, root.ID, "large.bin", "application/octet-stream", bytes.NewReader(payload))
	_, _ = store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, true)

	cacheDir := filepath.Join(t.TempDir(), "mount-cache")
	cb := &countingBackend{Backend: fb, delay: 15 * time.Millisecond}

	dfs, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: cb,
	}}, Options{
		ReadOnly:          true,
		CacheDir:          cacheDir,
		DiskCacheMaxBytes: 10 * 1024 * 1024,
		ChunkSize:         32 * 1024, // 5 chunks for 160 KiB
		PrefetchChunks:    2,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(dfs)

	// 1. Singleflight: 16 concurrent GETs for small.bin must trigger EXACTLY ONE remote download!
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := doDAV(handler, "GET", "/small.bin", "", nil)
			if r.Code != 200 || r.Body.String() != "small-payload-12345" {
				t.Errorf("concurrent GET small.bin = %d %q", r.Code, r.Body.String())
			}
		}()
	}
	wg.Wait()
	if cb.downloads.Load() != 1 {
		t.Fatalf("singleflight failed: 16 concurrent GETs triggered %d downloads; want 1", cb.downloads.Load())
	}

	// 2. Range GET inside large.bin (chunk 3) returns exact 206 Partial Content slice.
	r := doDAV(handler, "GET", "/large.bin", "", map[string]string{"Range": "bytes=100000-100999"})
	if r.Code != http.StatusPartialContent {
		t.Fatalf("Range GET = %d; want 206", r.Code)
	}
	if r.Header().Get("Content-Range") != fmt.Sprintf("bytes 100000-100999/%d", len(payload)) {
		t.Fatalf("unexpected Content-Range: %q", r.Header().Get("Content-Range"))
	}
	if !bytes.Equal(r.Body.Bytes(), payload[100000:101000]) {
		t.Fatalf("Range GET payload mismatch")
	}

	// 3. Full GET of large.bin reassembles all 5 chunks cleanly and populates persistent disk cache!
	full := doDAV(handler, "GET", "/large.bin", "", nil)
	if full.Code != 200 || !bytes.Equal(full.Body.Bytes(), payload) {
		t.Fatalf("full chunked GET mismatch: code=%d len=%d", full.Code, full.Body.Len())
	}

	// Conditional ETag -> 304 Not Modified!
	etag := full.Header().Get("ETag")
	if r304 := doDAV(handler, "GET", "/large.bin", "", map[string]string{"If-None-Match": etag}); r304.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match = %d; want 304", r304.Code)
	}
	// Unsatisfiable range -> 416!
	if r416 := doDAV(handler, "GET", "/large.bin", "", map[string]string{"Range": "bytes=999999-1000000"}); r416.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("out-of-bounds Range = %d; want 416", r416.Code)
	}

	dfs.Close()

	// 4. Persistent disk cache survives restart: brand-new DriveFS serves BOTH files with ZERO downloads!
	cb2 := &countingBackend{Backend: fb}
	dfs2, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: cb2,
	}}, Options{
		ReadOnly:          true,
		CacheDir:          cacheDir,
		DiskCacheMaxBytes: 10 * 1024 * 1024,
		ChunkSize:         32 * 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dfs2.Close()
	handler2 := NewHandler(dfs2)

	if g := doDAV(handler2, "GET", "/small.bin", "", nil); g.Code != 200 || g.Body.String() != "small-payload-12345" {
		t.Fatalf("post-restart small.bin = %d %q", g.Code, g.Body.String())
	}
	if g := doDAV(handler2, "GET", "/large.bin", "", nil); g.Code != 200 || !bytes.Equal(g.Body.Bytes(), payload) {
		t.Fatalf("post-restart large.bin = %d len=%d", g.Code, g.Body.Len())
	}
	if cb2.downloads.Load() != 0 {
		t.Fatalf("persistent disk cache missed after restart: downloads=%d; want 0", cb2.downloads.Load())
	}

	// 5. Remounting with a DIFFERENT ChunkSize must NEVER read stale wrong-sized disk chunks!
	cb3 := &countingBackend{Backend: fb}
	dfs3, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: cb3,
	}}, Options{
		ReadOnly:          true,
		CacheDir:          cacheDir,
		DiskCacheMaxBytes: 10 * 1024 * 1024,
		ChunkSize:         64 * 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dfs3.Close()
	if g := doDAV(NewHandler(dfs3), "GET", "/large.bin", "", nil); g.Code != 200 || !bytes.Equal(g.Body.Bytes(), payload) {
		t.Fatalf("different ChunkSize remount mismatch: code=%d len=%d", g.Code, g.Body.Len())
	}
}

func TestAdversarialHardeningSuite(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "index.db")

	store, err := index.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("hard@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fb.EnsureFolder(ctx, root.ID, "FolderA")
	_, _ = fb.UploadNew(ctx, root.ID, "Caf\u00e9.txt", "text/plain", strings.NewReader("nfc-v1"))
	_, _ = fb.UploadNew(ctx, root.ID, "readme.md", "text/markdown", strings.NewReader("case-test"))
	_, _ = fb.UploadNew(ctx, root.ID, "temp.md", "text/markdown", strings.NewReader("overwrite-attempt"))
	fb.PutGoogleDoc(root.ID, "Spec", drive.MimeGoogleDoc, "text/markdown", []byte("# Protected Doc\n"))
	_, _ = store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, true)

	dfs, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: fb,
	}}, Options{ReadOnly: false, FlushDebounce: 60 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer dfs.Close()
	handler := NewHandler(dfs)

	// 1. Unicode NFD path (macOS Finder) resolves & updates NFC Drive file without duplicating!
	nfdPath := escapeWebDAVHref("/Cafe\u0301.txt")
	if g := doDAV(handler, "GET", nfdPath, "", nil); g.Code != 200 || g.Body.String() != "nfc-v1" {
		t.Fatalf("GET NFD Café.txt = %d %q; want 200 nfc-v1", g.Code, g.Body.String())
	}
	if p := doDAV(handler, "PUT", nfdPath, "nfc-v2", nil); p.Code != 204 {
		t.Fatalf("PUT NFD Café.txt update = %d; want 204 (update existing, not duplicate)", p.Code)
	}
	if g := doDAV(handler, "GET", escapeWebDAVHref("/Caf\u00e9.txt"), "", nil); g.Code != 200 || g.Body.String() != "nfc-v2" {
		t.Fatalf("GET NFC Café.txt after NFD PUT = %d %q", g.Code, g.Body.String())
	}

	// 2. Case-only rename with Overwrite: F succeeds!
	if m := doDAV(handler, "MOVE", "/readme.md", "", map[string]string{
		"Destination": "http://example.com/README.md",
		"Overwrite":   "F",
	}); m.Code >= 300 {
		t.Fatalf("case-only MOVE with Overwrite: F failed: %d %s", m.Code, m.Body.String())
	}

	// 3. MOVE onto native Google Doc is rejected (403) and cycle MOVE into self is rejected (403)!
	if m := doDAV(handler, "MOVE", "/temp.md", "", map[string]string{
		"Destination": "http://example.com/Spec.md",
		"Overwrite":   "T",
	}); m.Code != http.StatusForbidden {
		t.Fatalf("MOVE overwriting Google Doc = %d; want 403", m.Code)
	}
	if m := doDAV(handler, "MOVE", "/FolderA", "", map[string]string{
		"Destination": "http://example.com/FolderA/Sub",
	}); m.Code != http.StatusForbidden {
		t.Fatalf("cycle MOVE folder into itself = %d; want 403", m.Code)
	}

	// 4. LOCK with non-D: namespace prefix emits strictly valid XML, appears in lockdiscovery,
	//    blocks If: (Not <token>) bypass with 412, and rejects bogus/expired tokens on unlocked files with 412!
	lockA := `<?xml version="1.0"?><A:lockinfo xmlns:A="DAV:"><A:lockscope><A:exclusive/></A:lockscope><A:locktype><A:write/></A:locktype><A:owner><A:href>http://www.apple.com/webdav_fs/</A:href></A:owner></A:lockinfo>`
	lrec := doDAV(handler, "LOCK", "/README.md", lockA, nil)
	if lrec.Code != 200 {
		t.Fatalf("LOCK with A: prefix = %d %s", lrec.Code, lrec.Body.String())
	}
	var parsed any
	if err := xml.Unmarshal(lrec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("LOCK response is invalid XML: %v\n%s", err, lrec.Body.String())
	}
	tok := lrec.Header().Get("Lock-Token")

	pfLock := doDAV(handler, "PROPFIND", "/README.md", `<?xml version="1.0"?><D:propfind xmlns:D="DAV:"><D:prop><D:lockdiscovery/></D:prop></D:propfind>`, map[string]string{"Depth": "0"})
	if pfLock.Code != 207 || !strings.Contains(pfLock.Body.String(), strings.Trim(tok, "<>")) {
		t.Fatalf("PROPFIND lockdiscovery missing active token: %d %s", pfLock.Code, pfLock.Body.String())
	}
	if bypass := doDAV(handler, "PUT", "/README.md", "hack", map[string]string{"If": "(Not " + tok + ")"}); bypass.Code != http.StatusPreconditionFailed {
		t.Fatalf("If (Not <token>) bypass = %d; want 412", bypass.Code)
	}
	if u := doDAV(handler, "UNLOCK", "/README.md", "", map[string]string{"Lock-Token": tok}); u.Code != 204 {
		t.Fatalf("UNLOCK = %d", u.Code)
	}
	if stale := doDAV(handler, "PUT", "/README.md", "stale", map[string]string{"If": "(" + tok + ")"}); stale.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale/expired lock token on unlocked file = %d; want 412", stale.Code)
	}

	// 5. FlushPending does NOT close the pending store!
	if err := dfs.FlushPending(ctx); err != nil {
		t.Fatalf("FlushPending: %v", err)
	}
	if r := doDAV(handler, "PUT", "/after-flush.txt", "", nil); r.Code != 201 {
		t.Fatalf("PUT 0 after FlushPending = %d; want 201", r.Code)
	}

	// 6. PROPPATCH with nested child elements only echoes top-level property name!
	ppNested := `<?xml version="1.0"?><D:propertyupdate xmlns:D="DAV:"><D:set><D:prop><Z:meta xmlns:Z="http://example.com/"><Z:author>alice</Z:author></Z:meta></D:prop></D:set></D:propertyupdate>`
	ppRec := doDAV(handler, "PROPPATCH", "/README.md", ppNested, nil)
	if ppRec.Code != 207 || strings.Contains(ppRec.Body.String(), "author") || !strings.Contains(ppRec.Body.String(), "meta") {
		t.Fatalf("PROPPATCH nested prop parsing wrong: %d %s", ppRec.Code, ppRec.Body.String())
	}

	// 7. External CLI process modifying index.db is detected reliably via dedicated verDB PRAGMA data_version!
	_ = doDAV(handler, "PROPFIND", "/", "", map[string]string{"Depth": "1"}) // warm treeCache
	extStore, err := index.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer extStore.Close()
	extFile, _ := fb.UploadNew(ctx, root.ID, "from-external-cli.txt", "text/plain", strings.NewReader("external"))
	if err := extStore.UpsertFile("personal", extFile); err != nil {
		t.Fatal(err)
	}
	time.Sleep(dataVersionPollInterval + 30*time.Millisecond)
	pfExt := doDAV(handler, "PROPFIND", "/", "", map[string]string{"Depth": "1"})
	if pfExt.Code != 207 || !strings.Contains(pfExt.Body.String(), "from-external-cli.txt") {
		t.Fatalf("external SQLite write not detected by treeCache: %d %s", pfExt.Code, pfExt.Body.String())
	}
}

func BenchmarkPropfind1000Files(b *testing.B) {
	ctx := context.Background()
	store, err := index.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()

	fb := drive.NewFakeBackend("bench@example.com", 5*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	for i := 0; i < 1000; i++ {
		_, _ = fb.UploadNew(ctx, root.ID, fmt.Sprintf("file-%04d.txt", i), "text/plain", strings.NewReader("x"))
	}
	_, _ = store.SyncAccount(ctx, "personal", root.ID, root.Name, fb, true)

	dfs, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{Name: "personal", Mode: config.ModeAgentDisk, Access: config.AccessRW, RootFolderID: root.ID},
		Backend: fb,
	}}, Options{ReadOnly: true})
	if err != nil {
		b.Fatal(err)
	}
	defer dfs.Close()
	handler := NewHandler(dfs)

	// Warm directory snapshot cache once.
	_ = doDAV(handler, "PROPFIND", "/", "", map[string]string{"Depth": "1"})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doDAV(handler, "PROPFIND", "/", "", map[string]string{"Depth": "1"})
		if rec.Code != 207 {
			b.Fatalf("PROPFIND failed: %d", rec.Code)
		}
	}
}
