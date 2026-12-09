package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheese-zj/agentdrive/internal/app"
	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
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
