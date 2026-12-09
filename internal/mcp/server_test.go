package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheese-zj/agentdrive/internal/app"
	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/organize"
	"github.com/cheese-zj/agentdrive/internal/workspace"
)

func TestMCPStdioEndToEnd(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	paths := config.Paths{
		ConfigDir: filepath.Join(tmp, "cfg"),
		DataDir:   filepath.Join(tmp, "data"),
	}

	a, err := app.Open(paths)
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer a.Close()

	fbPersonal := drive.NewFakeBackend("personal@example.com", 2*1024*1024*1024*1024)
	personalRoot, _ := fbPersonal.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fbPersonal.UploadNew(ctx, personalRoot.ID, "alpha.txt", "text/plain", strings.NewReader("hello world from personal account"))

	fbWork := drive.NewFakeBackend("work@example.com", 100*1024*1024*1024)
	fbWork.PutGoogleDoc(fbWork.RootID(), "Quarterly Brief", drive.MimeGoogleDoc, "text/markdown", []byte("# Q4 Brief\nRevenue grew 40%.\n"))

	a.Config.DefaultAccount = "personal"
	a.Config.Accounts["personal"] = config.Account{
		Name:           "personal",
		Email:          "personal@example.com",
		Mode:           config.ModeAgentDisk,
		Access:         config.AccessRW,
		RootFolderID:   personalRoot.ID,
		RootFolderName: personalRoot.Name,
	}
	a.Config.Accounts["work"] = config.Account{
		Name:           "work",
		Email:          "work@example.com",
		Mode:           config.ModeReadOnly,
		Access:         config.AccessRO,
		RootFolderID:   fbWork.RootID(),
		RootFolderName: "My Drive",
	}
	a.BackendFactory = func(_ context.Context, acct config.Account) (drive.Backend, error) {
		switch acct.Name {
		case "personal":
			return fbPersonal, nil
		case "work":
			return fbWork, nil
		default:
			return nil, fmt.Errorf("unknown fake account %s", acct.Name)
		}
	}

	srv := NewServer(a)

	// Feed a full JSON-RPC 2.0 session over stdin/stdout.
	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"drive_sync","arguments":{"all":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"drive_accounts","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"drive_search","arguments":{"query":"Quarterly","all":true}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"drive_read","arguments":{"target":"work:/Quarterly Brief","max_bytes":16}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"drive_trash","arguments":{"target":"work:/Quarterly Brief"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"drive_mkdir","arguments":{"target":"personal:/datasets/2026"}}}`,
	}

	var out bytes.Buffer
	if err := srv.ServeStdio(ctx, strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 8 { // 9 requests minus 1 notification = 8 responses
		t.Fatalf("expected 8 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	// Verify initialize (id=1).
	var resp1 map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &resp1)
	if resp1["error"] != nil {
		t.Fatalf("initialize error: %v", resp1["error"])
	}

	// Verify tools/list (id=2).
	var resp2 struct {
		Result struct {
			Tools []toolDefinition `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[1]), &resp2)
	if len(resp2.Result.Tools) != 18 {
		t.Fatalf("expected 18 MCP tools, got %d", len(resp2.Result.Tools))
	}

	// Verify bounded Google Doc export read (id=6 -> lines[4]).
	var resp6 struct {
		Result toolCallResult `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[5]), &resp6)
	if resp6.Result.IsError {
		t.Fatalf("drive_read failed: %s", resp6.Result.Content[0].Text)
	}
	var readPayload app.ReadResult
	if err := json.Unmarshal([]byte(resp6.Result.Content[0].Text), &readPayload); err != nil {
		t.Fatal(err)
	}
	if !readPayload.Truncated || readPayload.Bytes != 16 || readPayload.MimeType != "text/markdown" {
		t.Errorf("unexpected bounded read result: %+v", readPayload)
	}

	// Verify read-only account refuses drive_trash cleanly (id=7 -> lines[6]).
	var resp7 struct {
		Result toolCallResult `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[6]), &resp7)
	if !resp7.Result.IsError || !strings.Contains(resp7.Result.Content[0].Text, "read-only") {
		t.Fatalf("expected read-only error for work drive_trash, got: %+v", resp7.Result)
	}

	// Verify drive_mkdir succeeded on personal rw account (id=8 -> lines[7]).
	var resp8 struct {
		Result toolCallResult `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[7]), &resp8)
	if resp8.Result.IsError || !strings.Contains(resp8.Result.Content[0].Text, "/datasets/2026") {
		t.Fatalf("unexpected drive_mkdir result: %+v", resp8.Result)
	}
}

func TestMCPExtendedToolsAndVersionPropagation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	a, err := app.Open(config.Paths{
		ConfigDir: filepath.Join(tmp, "cfg"),
		DataDir:   filepath.Join(tmp, "data"),
	})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer a.Close()

	fb := drive.NewFakeBackend("mcp@example.com", 4*1024*1024*1024*1024)
	root, _ := fb.EnsureFolder(ctx, "root", "AgentDrive")
	wsFolder, _ := fb.EnsureFolder(ctx, root.ID, "Project")
	f1, _ := fb.UploadNew(ctx, root.ID, "Scan_001.pdf", "application/pdf", strings.NewReader("identical-bytes-mcp"))
	fDup, _ := fb.UploadNew(ctx, root.ID, "Copy of Scan_001.pdf", "application/pdf", strings.NewReader("identical-bytes-mcp"))
	_, _ = fb.UploadNew(ctx, wsFolder.ID, "readme.md", "text/markdown", strings.NewReader("# Hello\nline2\n"))

	a.Config.DefaultAccount = "personal"
	a.Config.Accounts["personal"] = config.Account{
		Name:           "personal",
		Email:          "mcp@example.com",
		Mode:           config.ModeAgentDisk,
		Access:         config.AccessRW,
		RootFolderID:   root.ID,
		RootFolderName: root.Name,
	}
	a.BackendFactory = func(_ context.Context, _ config.Account) (drive.Backend, error) {
		return fb, nil
	}
	if _, err := a.Sync(ctx, "personal", false, true); err != nil {
		t.Fatal(err)
	}

	// Verify ServerVersion propagation via initialize.
	origVersion := ServerVersion
	ServerVersion = "2.9.0-test"
	defer func() { ServerVersion = origVersion }()

	srv := NewServer(a)
	call := func(name string, args any) toolCallResult {
		t.Helper()
		rawArgs, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		rawParams, err := json.Marshal(map[string]any{
			"name":      name,
			"arguments": json.RawMessage(rawArgs),
		})
		if err != nil {
			t.Fatal(err)
		}
		resp := srv.HandleRequest(ctx, rpcRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`1`),
			Method:  "tools/call",
			Params:  rawParams,
		})
		if resp == nil || resp.Error != nil {
			t.Fatalf("RPC error for %s: %+v", name, resp)
		}
		res, ok := resp.Result.(toolCallResult)
		if !ok {
			t.Fatalf("unexpected result type for %s: %T", name, resp.Result)
		}
		return res
	}

	// 1. initialize reports updated ServerVersion.
	initResp := srv.HandleRequest(ctx, rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`"init"`),
		Method:  "initialize",
		Params:  json.RawMessage(`{"protocolVersion":"2024-11-05"}`),
	})
	initMap := initResp.Result.(map[string]any)
	serverInfo := initMap["serverInfo"].(map[string]any)
	if serverInfo["version"] != "2.9.0-test" {
		t.Fatalf("initialize serverInfo.version = %v; want 2.9.0-test", serverInfo["version"])
	}

	// 2. drive_ls
	lsRes := call("drive_ls", map[string]any{"target": "personal:/"})
	if lsRes.IsError {
		t.Fatalf("drive_ls error: %s", lsRes.Content[0].Text)
	}
	var lsEntries []app.ListEntry
	if err := json.Unmarshal([]byte(lsRes.Content[0].Text), &lsEntries); err != nil {
		t.Fatalf("decode drive_ls: %v", err)
	}
	if len(lsEntries) != 3 {
		t.Fatalf("drive_ls count = %d; want 3", len(lsEntries))
	}

	// 3. drive_tree (verifies parent_id and limit=0 unlimited)
	treeRes := call("drive_tree", map[string]any{"target": "personal:/", "limit": 0})
	if treeRes.IsError {
		t.Fatalf("drive_tree error: %s", treeRes.Content[0].Text)
	}
	var treeEntries []app.TreeEntry
	if err := json.Unmarshal([]byte(treeRes.Content[0].Text), &treeEntries); err != nil {
		t.Fatalf("decode drive_tree: %v", err)
	}
	if len(treeEntries) != 4 {
		t.Fatalf("drive_tree count = %d; want 4", len(treeEntries))
	}
	foundChildParent := false
	for _, te := range treeEntries {
		if te.Name == "readme.md" && te.ParentID == wsFolder.ID {
			foundChildParent = true
		}
	}
	if !foundChildParent {
		t.Fatalf("drive_tree missing expected parent_id on nested readme.md: %+v", treeEntries)
	}

	// 4. drive_stat
	statRes := call("drive_stat", map[string]any{"target": "personal:/Project/readme.md"})
	if statRes.IsError || !strings.Contains(statRes.Content[0].Text, "readme.md") {
		t.Fatalf("unexpected drive_stat result: %+v", statRes)
	}

	// 5. drive_audit (verifies expanded AuditReport fields)
	auditRes := call("drive_audit", map[string]any{"target": "personal:/", "max_items": 20})
	if auditRes.IsError {
		t.Fatalf("drive_audit error: %s", auditRes.Content[0].Text)
	}
	var auditRep organize.AuditReport
	if err := json.Unmarshal([]byte(auditRes.Content[0].Text), &auditRep); err != nil {
		t.Fatalf("decode drive_audit: %v", err)
	}
	if auditRep.Summary.TotalFiles != 3 || auditRep.Summary.DuplicateGroupCount != 1 || auditRep.Summary.HealthGrade == "" || len(auditRep.AgeBuckets) != 6 {
		t.Fatalf("unexpected drive_audit report: %+v", auditRep.Summary)
	}

	// 6. drive_plan_validate, drive_plan_apply, drive_plan_rollback
	plan := organize.Plan{
		Version: 1,
		Account: "personal",
		Summary: "Organise Scan_001 and trash exact duplicate",
		Operations: []organize.Operation{
			{Op: organize.OpMkdir, Path: "/Finance", Reason: "Archive invoices"},
			{Op: organize.OpMove, FileID: f1.ID, ToFolder: "/Finance", Rename: "2026-scan-001.pdf", Reason: "Normalise name"},
			{Op: organize.OpTrashDuplicate, FileID: fDup.ID, KeepID: f1.ID, Reason: "Exact MD5 duplicate"},
		},
	}
	valRes := call("drive_plan_validate", map[string]any{"plan": plan})
	if valRes.IsError {
		t.Fatalf("drive_plan_validate error: %s", valRes.Content[0].Text)
	}
	var valRep organize.ValidationReport
	if err := json.Unmarshal([]byte(valRes.Content[0].Text), &valRep); err != nil || !valRep.Valid {
		t.Fatalf("expected valid plan report, got %+v err=%v", valRep, err)
	}

	applyRes := call("drive_plan_apply", map[string]any{"plan": plan, "dry_run": false})
	if applyRes.IsError {
		t.Fatalf("drive_plan_apply error: %s", applyRes.Content[0].Text)
	}
	var applied organize.ApplyResult
	if err := json.Unmarshal([]byte(applyRes.Content[0].Text), &applied); err != nil || applied.JournalPath == "" {
		t.Fatalf("expected applied result with journal, got %+v err=%v", applied, err)
	}

	rbRes := call("drive_plan_rollback", map[string]any{"journal_path": applied.JournalPath, "dry_run": false})
	if rbRes.IsError {
		t.Fatalf("drive_plan_rollback error: %s", rbRes.Content[0].Text)
	}
	var rb organize.RollbackResult
	if err := json.Unmarshal([]byte(rbRes.Content[0].Text), &rb); err != nil || rb.Reverted == 0 {
		t.Fatalf("expected reverted operations > 0, got %+v err=%v", rb, err)
	}

	// 7. drive_upload
	upFile := filepath.Join(tmp, "note.txt")
	if err := os.WriteFile(upFile, []byte("uploaded via mcp"), 0o644); err != nil {
		t.Fatal(err)
	}
	upRes := call("drive_upload", map[string]any{"local_path": upFile, "target": "personal:/Project/note.txt"})
	if upRes.IsError || !strings.Contains(upRes.Content[0].Text, "/Project/note.txt") {
		t.Fatalf("unexpected drive_upload result: %+v", upRes)
	}

	// 8. drive_workspace_pull, drive_workspace_status, drive_workspace_diff, drive_workspace_push
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WorkspaceBind(ctx, wsDir, "personal:/Project", false); err != nil {
		t.Fatalf("WorkspaceBind: %v", err)
	}

	pullRes := call("drive_workspace_pull", map[string]any{"dir": wsDir})
	if pullRes.IsError {
		t.Fatalf("drive_workspace_pull error: %s", pullRes.Content[0].Text)
	}
	var pulled workspace.PullResult
	if err := json.Unmarshal([]byte(pullRes.Content[0].Text), &pulled); err != nil || len(pulled.Downloaded) < 1 {
		t.Fatalf("unexpected drive_workspace_pull result: %+v err=%v", pulled, err)
	}

	// Modify local readme.md so status and diff have concrete entries.
	if err := os.WriteFile(filepath.Join(wsDir, "readme.md"), []byte("# Hello\nline2-edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stRes := call("drive_workspace_status", map[string]any{"dir": wsDir})
	if stRes.IsError || !strings.Contains(stRes.Content[0].Text, "readme.md") {
		t.Fatalf("unexpected drive_workspace_status: %+v", stRes)
	}

	diffRes := call("drive_workspace_diff", map[string]any{"dir": wsDir})
	if diffRes.IsError || !strings.Contains(diffRes.Content[0].Text, "line2-edited") {
		t.Fatalf("unexpected drive_workspace_diff: %+v", diffRes)
	}

	pushDry := call("drive_workspace_push", map[string]any{"dir": wsDir, "dry_run": true})
	if pushDry.IsError || !strings.Contains(pushDry.Content[0].Text, "readme.md") {
		t.Fatalf("unexpected drive_workspace_push dry_run: %+v", pushDry)
	}

	pushLive := call("drive_workspace_push", map[string]any{"dir": wsDir, "dry_run": false})
	if pushLive.IsError {
		t.Fatalf("drive_workspace_push live error: %s", pushLive.Content[0].Text)
	}
	var pushed workspace.PushResult
	if err := json.Unmarshal([]byte(pushLive.Content[0].Text), &pushed); err != nil || len(pushed.Actions) == 0 {
		t.Fatalf("unexpected drive_workspace_push live result: %+v err=%v", pushed, err)
	}
}
