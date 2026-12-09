package mount

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

func setupFPTestServer(t *testing.T, readOnly bool, token string) (*httptest.Server, *DriveFS, *drive.LocalMockBackend, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	store, err := index.Open(filepath.Join(tmp, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	lm, err := drive.InitLocalMockBackend(filepath.Join(tmp, "mock"), "fp@example.com", 5*1024*1024*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	root, err := lm.EnsureFolder(ctx, "root", "My Drive")
	if err != nil {
		t.Fatal(err)
	}

	_, _ = lm.UploadNew(ctx, root.ID, "budget.csv", "text/csv", strings.NewReader("2025,100\n"))
	time.Sleep(2 * time.Millisecond)
	_, _ = lm.UploadNew(ctx, root.ID, "budget.csv", "text/csv", strings.NewReader("2026,200\n"))
	_, _ = lm.SeedGoogleDoc(root.ID, "Design Doc", drive.MimeGoogleDoc, "text/markdown", "# Design\nHello File Provider!\n")
	sub, _ := lm.EnsureFolder(ctx, root.ID, "Projects")
	_, _ = lm.UploadNew(ctx, sub.ID, "readme.txt", "text/plain", strings.NewReader("inside projects"))

	if _, err := store.SyncAccount(ctx, "personal", root.ID, root.Name, lm, true); err != nil {
		t.Fatal(err)
	}

	dfs, err := NewDriveFS(store, []AccountMount{{
		Account: config.Account{
			Name:           "personal",
			Mode:           config.ModeFull,
			Access:         config.AccessRW,
			RootFolderID:   root.ID,
			RootFolderName: root.Name,
		},
		Backend: lm,
	}}, Options{
		ReadOnly:          readOnly,
		CacheDir:          filepath.Join(tmp, "cache"),
		DiskCacheMaxBytes: 64 * 1024 * 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dfs.Close() })

	srv := httptest.NewServer(NewFileProviderHandler(dfs, token))
	t.Cleanup(srv.Close)
	return srv, dfs, lm, root.ID
}

func fpReq(t *testing.T, method, rawURL, token string, body io.Reader, contentType string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestFileProviderAPIAuthAndReadFlow(t *testing.T) {
	const tok = "secret-test-token-123"
	srv, _, _, _ := setupFPTestServer(t, false, tok)

	// Missing token -> 401.
	resp := fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/health", "", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Wrong token -> 401.
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/health", "wrong", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", resp.StatusCode)
	}

	// Valid token -> health OK.
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/health", tok, nil, "")
	var health fpHealthResponse
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !health.OK || len(health.Accounts) != 1 || health.Accounts[0] != "personal" {
		t.Fatalf("unexpected health response: status=%d body=%+v", resp.StatusCode, health)
	}

	// Root item lookup.
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items/"+FPRootIdentifier, tok, nil, "")
	var rootItem FPItem
	if err := json.NewDecoder(resp.Body).Decode(&rootItem); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !rootItem.IsFolder || rootItem.ID != FPRootIdentifier {
		t.Fatalf("unexpected root item: %+v", rootItem)
	}

	// Paginated root children listing (limit=2).
	var allRoot []FPItem
	cursor := ""
	for {
		u := srv.URL + "/_agentdrive/fp/v1/accounts/personal/items/" + FPRootIdentifier + "/children?limit=2"
		if cursor != "" {
			u += "&cursor=" + url.QueryEscape(cursor)
		}
		resp = fpReq(t, http.MethodGet, u, tok, nil, "")
		var page fpListResponse
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		allRoot = append(allRoot, page.Items...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(allRoot) != 4 {
		t.Fatalf("expected 4 root items (Projects, budget.csv, budget [id].csv, Design Doc.md), got %d: %+v", len(allRoot), allRoot)
	}

	// Verify Google Doc has nil Size before export, then exact Size after content fetch.
	var docItem *FPItem
	for i := range allRoot {
		if allRoot[i].Name == "Design Doc.md" {
			docItem = &allRoot[i]
			break
		}
	}
	if docItem == nil {
		t.Fatalf("Design Doc.md not found in root listing")
	}
	if docItem.Size != nil {
		t.Fatalf("expected uncached Google Doc size to be nil, got %d", *docItem.Size)
	}
	if docItem.Writable || docItem.Renamable || !docItem.Reparentable || !docItem.Deletable {
		t.Fatalf("unexpected Google Doc capabilities: %+v", docItem)
	}

	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items/"+docItem.ID+"/content", tok, nil, "")
	docBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(docBody), "Hello File Provider!") {
		t.Fatalf("unexpected doc export: status=%d body=%q", resp.StatusCode, string(docBody))
	}

	// Now GET item metadata returns cached exact size!
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items/"+docItem.ID, tok, nil, "")
	var docAfter FPItem
	_ = json.NewDecoder(resp.Body).Decode(&docAfter)
	resp.Body.Close()
	if docAfter.Size == nil || *docAfter.Size != int64(len(docBody)) {
		t.Fatalf("expected cached Google Doc size=%d, got %v", len(docBody), docAfter.Size)
	}

	// Working-set BFS enumerates all 5 reachable items (4 in root + readme.txt in Projects).
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/working-set?limit=100", tok, nil, "")
	var ws fpListResponse
	_ = json.NewDecoder(resp.Body).Decode(&ws)
	resp.Body.Close()
	if len(ws.Items) != 5 {
		t.Fatalf("expected 5 items in working-set, got %d", len(ws.Items))
	}
}

func TestFileProviderAPIMutationsAndChanges(t *testing.T) {
	const tok = "mut-tok"
	srv, dfs, lm, rootID := setupFPTestServer(t, false, tok)

	// Capture initial anchor.
	resp := fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/anchor", tok, nil, "")
	var anc fpAnchorResponse
	_ = json.NewDecoder(resp.Body).Decode(&anc)
	resp.Body.Close()
	startAnchor := anc.SyncAnchor

	// 1. Create folder.
	resp = fpReq(t, http.MethodPost, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items?parent_id="+FPRootIdentifier+"&name=Inbox&is_folder=true", tok, nil, "")
	var folder FPItem
	_ = json.NewDecoder(resp.Body).Decode(&folder)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || !folder.IsFolder || folder.Name != "Inbox" {
		t.Fatalf("create folder failed: status=%d item=%+v", resp.StatusCode, folder)
	}

	// 2. Create file inside Inbox.
	resp = fpReq(t, http.MethodPost, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items?parent_id="+folder.ID+"&name=note.txt", tok, strings.NewReader("v1-hello"), "text/plain")
	var file FPItem
	_ = json.NewDecoder(resp.Body).Decode(&file)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || file.Name != "note.txt" || file.ParentID != folder.ID {
		t.Fatalf("create file failed: status=%d item=%+v", resp.StatusCode, file)
	}

	// 3. Collision check returns 409 with colliding item.
	resp = fpReq(t, http.MethodPost, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items?parent_id="+folder.ID+"&name=NOTE.TXT", tok, strings.NewReader("dup"), "text/plain")
	var col fpErrorResponse
	_ = json.NewDecoder(resp.Body).Decode(&col)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict || col.Error != "filename_collision" || col.Item == nil || col.Item.ID != file.ID {
		t.Fatalf("expected 409 filename_collision, got status=%d body=%+v", resp.StatusCode, col)
	}

	// 4. Update content.
	resp = fpReq(t, http.MethodPut, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items/"+file.ID+"/content", tok, strings.NewReader("v2-updated-content"), "text/plain")
	var updated FPItem
	_ = json.NewDecoder(resp.Body).Decode(&updated)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || updated.Size == nil || *updated.Size != int64(len("v2-updated-content")) {
		t.Fatalf("put content failed: status=%d item=%+v", resp.StatusCode, updated)
	}

	// Read-back returns updated bytes.
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items/"+file.ID+"/content", tok, nil, "")
	gotBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(gotBytes) != "v2-updated-content" {
		t.Fatalf("read-back = %q, want v2-updated-content", string(gotBytes))
	}

	// 5. Rename + move file to root.
	patchBody, _ := json.Marshal(map[string]string{
		"name":      "renamed.txt",
		"parent_id": FPRootIdentifier,
	})
	resp = fpReq(t, http.MethodPatch, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items/"+file.ID, tok, bytes.NewReader(patchBody), "application/json")
	var moved FPItem
	_ = json.NewDecoder(resp.Body).Decode(&moved)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || moved.Name != "renamed.txt" || moved.ParentID != FPRootIdentifier {
		t.Fatalf("patch rename+move failed: status=%d item=%+v", resp.StatusCode, moved)
	}

	// 6. Delete (moves to Trash) Inbox folder.
	resp = fpReq(t, http.MethodDelete, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items/"+folder.ID, tok, nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete folder failed: status=%d", resp.StatusCode)
	}
	trashedMeta, err := lm.GetFile(context.Background(), folder.ID)
	if err != nil || !trashedMeta.Trashed {
		t.Fatalf("expected folder to be trashed (reversible), got meta=%+v err=%v", trashedMeta, err)
	}

	// 7. Incremental changes from startAnchor stitches cleanly!
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/changes?anchor="+url.QueryEscape(startAnchor), tok, nil, "")
	var ch fpChangesResponse
	_ = json.NewDecoder(resp.Body).Decode(&ch)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 changes, got %d", resp.StatusCode)
	}
	if len(ch.Updated) != 1 || ch.Updated[0].ID != file.ID || len(ch.Deleted) != 1 || ch.Deleted[0] != folder.ID {
		t.Fatalf("unexpected delta changes: %+v", ch)
	}

	// 8. Same anchor -> empty 200 OK.
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/changes?anchor="+url.QueryEscape(ch.SyncAnchor), tok, nil, "")
	var chEmpty fpChangesResponse
	_ = json.NewDecoder(resp.Body).Decode(&chEmpty)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(chEmpty.Updated) != 0 || len(chEmpty.Deleted) != 0 {
		t.Fatalf("expected empty changes for current anchor, got %+v", chEmpty)
	}

	// 9. Remote Drive change synced via SyncAccount expires anchor cleanly (410 Gone).
	_, _ = lm.UploadNew(context.Background(), rootID, "remote-added.txt", "text/plain", strings.NewReader("from web"))
	if _, err := dfs.SyncAccount(context.Background(), "personal"); err != nil {
		t.Fatal(err)
	}
	resp = fpReq(t, http.MethodGet, srv.URL+"/_agentdrive/fp/v1/accounts/personal/changes?anchor="+url.QueryEscape(ch.SyncAnchor), tok, nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone after remote sync, got %d", resp.StatusCode)
	}
}

func TestFileProviderAPIReadOnlyEnforcement(t *testing.T) {
	const tok = "ro-tok"
	srv, _, _, _ := setupFPTestServer(t, true, tok)

	resp := fpReq(t, http.MethodPost, srv.URL+"/_agentdrive/fp/v1/accounts/personal/items?parent_id="+FPRootIdentifier+"&name=nope.txt", tok, strings.NewReader("no"), "text/plain")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on read-only POST, got %d", resp.StatusCode)
	}
}
