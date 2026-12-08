package mount

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jameszhao/agentdrive/internal/config"
	"github.com/jameszhao/agentdrive/internal/drive"
	"github.com/jameszhao/agentdrive/internal/index"
)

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
	handler := NewHandler(dfs)

	doReq := func(method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. GET regular file from personal account.
	rec := doReq("GET", "/personal/hello.txt", "", nil)
	if rec.Code != 200 || rec.Body.String() != "hello from agentdrive mount" {
		t.Fatalf("GET /personal/hello.txt = %d %q", rec.Code, rec.Body.String())
	}

	// 2. GET auto-exported Google Doc as .md!
	rec = doReq("GET", "/personal/Spec.md", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Mount works!") {
		t.Fatalf("GET /personal/Spec.md = %d %q", rec.Code, rec.Body.String())
	}

	// 3. PROPFIND on multi-account root lists both accounts.
	rec = doReq("PROPFIND", "/", "", map[string]string{"Depth": "1"})
	if rec.Code != 207 || !strings.Contains(rec.Body.String(), "personal") || !strings.Contains(rec.Body.String(), "work") {
		t.Fatalf("PROPFIND / failed: %d %s", rec.Code, rec.Body.String())
	}

	// 4. PUT .DS_Store is silently absorbed and NEVER uploaded to Drive!
	rec = doReq("PUT", "/personal/.DS_Store", "finder-junk", nil)
	if rec.Code >= 300 {
		t.Fatalf("PUT .DS_Store expected silent 2xx, got %d", rec.Code)
	}
	if _, err := store.ResolvePath("personal", pRoot.ID, ".DS_Store"); err == nil {
		t.Fatalf(".DS_Store should never be stored in Drive")
	}

	// 5. PUT real file to writable personal succeeds; PUT to read-only work is forbidden!
	rec = doReq("PUT", "/personal/created-via-dav.txt", "dav write ok", nil)
	if rec.Code >= 300 {
		t.Fatalf("PUT real file failed: %d", rec.Code)
	}
	if _, err := store.ResolvePath("personal", pRoot.ID, "created-via-dav.txt"); err != nil {
		t.Fatalf("expected created-via-dav.txt in index: %v", err)
	}

	rec = doReq("PUT", "/work/blocked.txt", "nope", nil)
	if rec.Code == 200 || rec.Code == 201 || rec.Code == 204 {
		t.Fatalf("expected read-only work PUT to be rejected, got %d", rec.Code)
	}

	// 6. DELETE on writable personal moves file to Trash (reversible).
	rec = doReq("DELETE", "/personal/created-via-dav.txt", "", nil)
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
	handler := NewHandler(dfs)

	get := func(p string) int {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		return rec.Code
	}

	// First 2 unique files succeed; re-reading f1.txt hits LRU cache without tripping storm guard!
	if code := get("/f1.txt"); code != 200 {
		t.Fatalf("f1.txt = %d", code)
	}
	if code := get("/f2.txt"); code != 200 {
		t.Fatalf("f2.txt = %d", code)
	}
	if code := get("/f1.txt"); code != 200 {
		t.Fatalf("cached f1.txt = %d", code)
	}
	// 3rd unique file trips storm limit (2) and returns 429 Too Many Requests!
	if code := get("/f3.txt"); code != 429 {
		t.Fatalf("expected storm guard 429 on f3.txt, got %d", code)
	}
	if warnings == 0 {
		t.Fatalf("expected storm warning log")
	}
}
