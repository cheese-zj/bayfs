package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cheese-zj/agentdrive/internal/auth"
	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
	"github.com/cheese-zj/agentdrive/internal/mcp"
	"github.com/cheese-zj/agentdrive/internal/organize"
	"golang.org/x/oauth2"
)

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewRootCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), err
}

func TestAccountManageJSONAndPurgeSQLite(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	dataDir := filepath.Join(tmp, "data")
	paths := config.Paths{ConfigDir: cfgDir, DataDir: dataDir}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	// Seed two accounts in config and index.db.
	cfg := config.NewEmpty()
	cfg.DefaultAccount = "personal"
	cfg.Accounts["personal"] = config.Account{
		Name: "personal", Email: "p@example.com", Mode: config.ModeAgentDisk, Access: config.AccessRW,
		RootFolderID: "root_p", RootFolderName: "AgentDrive", CreatedAt: time.Now().UTC(),
	}
	cfg.Accounts["work"] = config.Account{
		Name: "work", Email: "w@example.com", Mode: config.ModeFull, Access: config.AccessRW,
		RootFolderID: "root_w", RootFolderName: "My Drive", CreatedAt: time.Now().UTC(),
	}
	if err := config.Save(paths, cfg); err != nil {
		t.Fatal(err)
	}
	_ = auth.SaveToken(paths.TokenFile("personal"), &oauth2.Token{
		AccessToken: "tok_p", RefreshToken: "ref_p", Expiry: time.Now().Add(time.Hour),
	})

	store, err := index.Open(paths.IndexDB())
	if err != nil {
		t.Fatal(err)
	}
	fbP := drive.NewFakeBackend("p@example.com", 1024*1024)
	rP, _ := fbP.EnsureFolder(ctx, "root", "AgentDrive")
	_, _ = fbP.UploadNew(ctx, rP.ID, "file1.txt", "text/plain", strings.NewReader("hello"))
	_, _ = store.SyncAccount(ctx, "personal", rP.ID, rP.Name, fbP, true)

	fbW := drive.NewFakeBackend("w@example.com", 1024*1024)
	_, _ = fbW.UploadNew(ctx, fbW.RootID(), "work.txt", "text/plain", strings.NewReader("work"))
	_, _ = store.SyncAccount(ctx, "work", fbW.RootID(), "My Drive", fbW, true)
	_ = store.Close()

	// 1. account set-default --json
	out, err := runCLI(t, "--config-dir", cfgDir, "--data-dir", dataDir, "--json", "account", "set-default", "work")
	if err != nil {
		t.Fatalf("set-default: %v", err)
	}
	var defResp map[string]string
	if err := json.Unmarshal([]byte(out), &defResp); err != nil {
		t.Fatalf("decode set-default JSON (%q): %v", out, err)
	}
	if defResp["account"] != "work" || defResp["default_account"] != "work" {
		t.Errorf("unexpected set-default response: %+v", defResp)
	}

	// 2. account set-access --json
	out, err = runCLI(t, "--config-dir", cfgDir, "--data-dir", dataDir, "--json", "account", "set-access", "work", "ro")
	if err != nil {
		t.Fatalf("set-access: %v", err)
	}
	var accResp map[string]string
	if err := json.Unmarshal([]byte(out), &accResp); err != nil {
		t.Fatalf("decode set-access JSON (%q): %v", out, err)
	}
	if accResp["account"] != "work" || accResp["access"] != "ro" {
		t.Errorf("unexpected set-access response: %+v", accResp)
	}

	// 3. account remove --json MUST purge SQLite rows for removed account only.
	out, err = runCLI(t, "--config-dir", cfgDir, "--data-dir", dataDir, "--json", "account", "remove", "personal")
	if err != nil {
		t.Fatalf("account remove: %v", err)
	}
	var rmResp struct {
		Removed        bool   `json:"removed"`
		Account        string `json:"account"`
		DefaultAccount string `json:"default_account"`
		PurgedFiles    int64  `json:"purged_files"`
	}
	if err := json.Unmarshal([]byte(out), &rmResp); err != nil {
		t.Fatalf("decode account remove JSON (%q): %v", out, err)
	}
	if !rmResp.Removed || rmResp.Account != "personal" || rmResp.PurgedFiles < 2 {
		t.Errorf("unexpected account remove response: %+v", rmResp)
	}
	if _, statErr := os.Stat(paths.TokenFile("personal")); !os.IsNotExist(statErr) {
		t.Errorf("expected personal token file removed, stat err = %v", statErr)
	}

	store2, err := index.Open(paths.IndexDB())
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()
	if cnt, _ := store2.CountFiles("personal"); cnt != 0 {
		t.Errorf("expected 0 remaining indexed files for personal after remove, got %d", cnt)
	}
	if st, _ := store2.GetAccountState("personal"); st != nil {
		t.Errorf("expected nil accounts_state for personal after remove, got %+v", st)
	}
	if cnt, _ := store2.CountFiles("work"); cnt == 0 {
		t.Errorf("expected work indexed files preserved after removing personal")
	}
}

func TestAuthDoctorJSONDiagnostics(t *testing.T) {
	t.Setenv(drive.EnvMockDir, "")
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	dataDir := filepath.Join(tmp, "data")
	paths := config.Paths{ConfigDir: cfgDir, DataDir: dataDir}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	cfg := config.NewEmpty()
	cfg.DefaultAccount = "expired_acct"
	cfg.Accounts["expired_acct"] = config.Account{
		Name: "expired_acct", Email: "exp@example.com", Mode: config.ModeAgentDisk, Access: config.AccessRW,
		RootFolderID: "r1", RootFolderName: "AgentDrive",
	}
	cfg.Accounts["noref_acct"] = config.Account{
		Name: "noref_acct", Email: "noref@example.com", Mode: config.ModeAgentDisk, Access: config.AccessRW,
		RootFolderID: "r2", RootFolderName: "AgentDrive",
	}
	cfg.Accounts["healthy_acct"] = config.Account{
		Name: "healthy_acct", Email: "ok@example.com", Mode: config.ModeAgentDisk, Access: config.AccessRW,
		RootFolderID: "r3", RootFolderName: "AgentDrive",
	}
	if err := config.Save(paths, cfg); err != nil {
		t.Fatal(err)
	}

	// Expired token with refresh_token -> warn with 7-day Testing-mode hint.
	_ = auth.SaveToken(paths.TokenFile("expired_acct"), &oauth2.Token{
		AccessToken: "old", RefreshToken: "ref_old", Expiry: time.Now().UTC().Add(-2 * time.Hour),
	})
	// Missing refresh_token -> warn.
	_ = auth.SaveToken(paths.TokenFile("noref_acct"), &oauth2.Token{
		AccessToken: "short", Expiry: time.Now().UTC().Add(30 * time.Minute),
	})
	// Fresh valid token -> ok.
	_ = auth.SaveToken(paths.TokenFile("healthy_acct"), &oauth2.Token{
		AccessToken: "fresh", RefreshToken: "ref_ok", Expiry: time.Now().UTC().Add(45 * time.Minute),
	})

	out, err := runCLI(t, "--config-dir", cfgDir, "--data-dir", dataDir, "--json", "auth", "doctor")
	if err != nil {
		t.Fatalf("auth doctor: %v", err)
	}
	var rep DoctorReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode auth doctor JSON (%q): %v", out, err)
	}
	if rep.CLIVersion != Version || rep.BinaryPath == "" {
		t.Errorf("unexpected cli_version/binary_path: %+v", rep)
	}
	if rep.ConfigDir != cfgDir || rep.IndexDB != paths.IndexDB() || rep.MockMode {
		t.Errorf("unexpected report paths/mode: %+v", rep)
	}

	byItem := make(map[string]DoctorCheck)
	for _, c := range rep.Checks {
		byItem[c.Item] = c
	}
	if c := byItem["account:expired_acct"]; c.Status != "warn" || !strings.Contains(c.Detail, "7 days") {
		t.Errorf("expected expired_acct warn with 7-day Testing-mode hint, got %+v", c)
	}
	if c := byItem["account:noref_acct"]; c.Status != "warn" || !strings.Contains(c.Detail, "refresh_token") {
		t.Errorf("expected noref_acct warn about refresh_token, got %+v", c)
	}
	if c := byItem["account:healthy_acct"]; c.Status != "ok" {
		t.Errorf("expected healthy_acct ok, got %+v", c)
	}
}

func TestMountStatusJSONAndAuditAllAndNonNullEmptyArrays(t *testing.T) {
	// 1. mount status --json emits clean non-null arrays and OS metadata.
	out, err := runCLI(t, "--json", "mount", "status")
	if err != nil {
		t.Fatalf("mount status: %v", err)
	}
	var ms MountStatusReport
	if err := json.Unmarshal([]byte(out), &ms); err != nil {
		t.Fatalf("decode mount status (%q): %v", out, err)
	}
	if ms.OS != runtime.GOOS {
		t.Errorf("mount status OS = %q; want %q", ms.OS, runtime.GOOS)
	}
	if ms.WebDAVMounts == nil || ms.NativeFileProvider.Domains == nil {
		t.Errorf("expected non-nil slices in mount status, got %+v", ms)
	}
	if runtime.GOOS == "darwin" {
		if !ms.NativeFileProvider.Supported || !strings.HasSuffix(ms.NativeFileProvider.CloudStorageDir, filepath.Join("Library", "CloudStorage")) {
			t.Errorf("unexpected darwin native_file_provider status: %+v", ms.NativeFileProvider)
		}
	}

	// 2. Seed offline demo sandbox and verify audit --all --json, search miss [], plan journals [].
	demoDir := filepath.Join(t.TempDir(), "sandbox")
	seedOut, err := runCLI(t, "--json", "demo", "seed", demoDir)
	if err != nil {
		t.Fatalf("demo seed: %v", err)
	}
	var seedInfo struct {
		ConfigDir string `json:"config_dir"`
		DataDir   string `json:"data_dir"`
		MockDir   string `json:"mock_dir"`
	}
	if err := json.Unmarshal([]byte(seedOut), &seedInfo); err != nil {
		t.Fatalf("decode demo seed: %v", err)
	}
	t.Setenv(drive.EnvMockDir, seedInfo.MockDir)

	auditAllOut, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "--json", "audit", "--all")
	if err != nil {
		t.Fatalf("audit --all: %v", err)
	}
	var pooled organize.PooledAuditReport
	if err := json.Unmarshal([]byte(auditAllOut), &pooled); err != nil {
		t.Fatalf("decode audit --all (%q): %v", auditAllOut, err)
	}
	if pooled.TotalAccounts != 2 || pooled.TotalFiles == 0 || pooled.CombinedHealthGrade == "" {
		t.Errorf("unexpected pooled audit report: %+v", pooled)
	}

	// Human-readable audit and audit --all should succeed without panics.
	if humanSingle, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "audit", "personal:/"); err != nil || !strings.Contains(humanSingle, "Health Score:") {
		t.Errorf("human audit failed: err=%v out=%q", err, humanSingle)
	}
	if humanAll, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "audit", "--all"); err != nil || !strings.Contains(humanAll, "Combined Health:") {
		t.Errorf("human audit --all failed: err=%v out=%q", err, humanAll)
	}

	// Empty-result JSON arrays must be `[]`, NEVER `null`!
	missLocal, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "--json", "search", "zz-definitely-not-found", "--all", "--local")
	if err != nil {
		t.Fatalf("search --local miss: %v", err)
	}
	if strings.TrimSpace(missLocal) != "[]" {
		t.Errorf("search --local miss JSON = %q; want []", strings.TrimSpace(missLocal))
	}

	missRemote, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "--json", "search", "zz-definitely-not-found", "--all")
	if err != nil {
		t.Fatalf("search remote miss: %v", err)
	}
	if strings.TrimSpace(missRemote) != "[]" {
		t.Errorf("search remote miss JSON = %q; want []", strings.TrimSpace(missRemote))
	}

	// Create empty journals dir to exercise the non-ErrNotExist empty branch too.
	if err := os.MkdirAll(filepath.Join(seedInfo.DataDir, "journals"), 0o700); err != nil {
		t.Fatal(err)
	}
	jOut, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "--json", "plan", "journals")
	if err != nil {
		t.Fatalf("plan journals: %v", err)
	}
	if strings.TrimSpace(jOut) != "[]" {
		t.Errorf("plan journals empty dir JSON = %q; want []", strings.TrimSpace(jOut))
	}

	// Verify auth doctor --verify in mock mode skips live refresh cleanly.
	docMock, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "--json", "auth", "doctor", "--verify")
	if err != nil {
		t.Fatalf("auth doctor --verify mock: %v", err)
	}
	var docRep DoctorReport
	if err := json.Unmarshal([]byte(docMock), &docRep); err != nil {
		t.Fatalf("decode mock doctor: %v", err)
	}
	if !docRep.MockMode || docRep.Verified {
		t.Errorf("expected mock_mode=true verified=false in mock doctor, got %+v", docRep)
	}

	// Verify cli.Version propagates to mcp.ServerVersion on NewRootCmd().
	origVer := Version
	origMCPVer := mcp.ServerVersion
	Version = "1.4.2-test"
	_ = NewRootCmd()
	gotMCPVer := mcp.ServerVersion
	Version = origVer
	mcp.ServerVersion = origMCPVer
	if gotMCPVer != "1.4.2-test" {
		t.Errorf("mcp.ServerVersion = %q after NewRootCmd(); want 1.4.2-test", gotMCPVer)
	}

	// Verify `tree --limit 0 --json` returns full tree with parent_id.
	treeOut, err := runCLI(t, "--config-dir", seedInfo.ConfigDir, "--data-dir", seedInfo.DataDir, "--json", "tree", "personal:/", "--limit", "0")
	if err != nil {
		t.Fatalf("tree --limit 0: %v", err)
	}
	var treeItems []map[string]any
	if err := json.Unmarshal([]byte(treeOut), &treeItems); err != nil {
		t.Fatalf("decode tree JSON: %v", err)
	}
	if len(treeItems) == 0 {
		t.Fatalf("expected non-empty tree output")
	}
	if pid, _ := treeItems[0]["parent_id"].(string); pid == "" {
		t.Errorf("expected parent_id on tree entry, got %+v", treeItems[0])
	}

	// Verify `mount native-status --json` on macOS when AgentDrive.app is not installed.
	if runtime.GOOS == "darwin" {
		fakeHome := t.TempDir()
		t.Setenv("HOME", fakeHome)
		nsOut, err := runCLI(t, "--json", "mount", "native-status")
		if err != nil {
			t.Fatalf("mount native-status: %v", err)
		}
		var ns NativeFileProviderStatus
		if err := json.Unmarshal([]byte(nsOut), &ns); err != nil {
			t.Fatalf("decode mount native-status (%q): %v", nsOut, err)
		}
		if !ns.Supported || ns.Installed || ns.Domains == nil || len(ns.Domains) != 0 {
			t.Errorf("unexpected uninstalled native-status: %+v", ns)
		}
		wantApp := filepath.Join(fakeHome, "Applications", "AgentDrive.app")
		if ns.AppPath != wantApp {
			t.Errorf("native-status app_path = %q; want %q", ns.AppPath, wantApp)
		}
	}
}
