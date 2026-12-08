package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jameszhao/agentdrive/internal/config"
	"github.com/jameszhao/agentdrive/internal/drive"
	"github.com/jameszhao/agentdrive/internal/index"
	"github.com/spf13/cobra"
)

func newDemoCmd(st *rootState) *cobra.Command {
	demoCmd := &cobra.Command{
		Use:   "demo",
		Short: "Seed an offline realistic multi-account Drive sandbox for testing and agent demos",
	}

	var scenario string
	seedCmd := &cobra.Command{
		Use:   "seed <dir>",
		Short: "Create a realistic messy multi-account Drive sandbox at <dir> (zero OAuth or network needed)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			baseDir, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			if err := os.MkdirAll(baseDir, 0o755); err != nil {
				return err
			}

			cfgDir := filepath.Join(baseDir, "config")
			dataDir := filepath.Join(baseDir, "data")
			mockDir := filepath.Join(baseDir, "mock")

			paths := config.Paths{ConfigDir: cfgDir, DataDir: dataDir}
			if err := paths.EnsureDirs(); err != nil {
				return err
			}

			ctx := context.Background()

			// 1. Personal 5 TB isolated agent-disk (messy realistic files + traps).
			pMock, err := drive.InitLocalMockBackend(filepath.Join(mockDir, "personal"), "alex@example.com", 5*1024*1024*1024*1024)
			if err != nil {
				return err
			}
			pRoot, err := pMock.EnsureFolder(ctx, "root", "AgentDrive")
			if err != nil {
				return err
			}

			if err := seedScenarioFiles(ctx, pMock, pRoot.ID, scenario); err != nil {
				return err
			}

			// 2. Work read-only account (for cross-account search & write-guard testing).
			wMock, err := drive.InitLocalMockBackend(filepath.Join(mockDir, "work"), "alex@acme-corp.example", 2*1024*1024*1024*1024)
			if err != nil {
				return err
			}
			wRootID, _ := wMock.RootID()
			_, _ = wMock.SeedGoogleDoc(wRootID, "Engineering Handbook", drive.MimeGoogleDoc, "text/markdown",
				"# Engineering Handbook\n\n- Naming convention: YYYY-MM-DD-kebab-case\n- Archive tax/finance PDFs under /Finance/YYYY/\n- Never delete raw datasets without archiving.\n")
			_, _ = wMock.UploadNew(ctx, wRootID, "Q4-OKRs.md", "text/markdown",
				strings.NewReader("# Q4 OKRs\n1. Ship agentdrive v1\n2. Reclaim wasted duplicate cloud storage\n"))

			cfg := config.NewEmpty()
			cfg.DefaultAccount = "personal"
			cfg.Accounts["personal"] = config.Account{
				Name:           "personal",
				Email:          "alex@example.com",
				ClientName:     "mock",
				Mode:           config.ModeAgentDisk,
				Access:         config.AccessRW,
				RootFolderID:   pRoot.ID,
				RootFolderName: pRoot.Name,
				CreatedAt:      time.Now().UTC(),
			}
			cfg.Accounts["work"] = config.Account{
				Name:           "work",
				Email:          "alex@acme-corp.example",
				ClientName:     "mock",
				Mode:           config.ModeReadOnly,
				Access:         config.AccessRO,
				RootFolderID:   wRootID,
				RootFolderName: "My Drive",
				CreatedAt:      time.Now().UTC(),
			}
			if err := config.Save(paths, cfg); err != nil {
				return err
			}

			store, err := index.Open(paths.IndexDB())
			if err != nil {
				return err
			}
			defer store.Close()

			pStats, err := store.SyncAccount(ctx, "personal", pRoot.ID, pRoot.Name, pMock, true)
			if err != nil {
				return err
			}
			wStats, err := store.SyncAccount(ctx, "work", wRootID, "My Drive", wMock, true)
			if err != nil {
				return err
			}

			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"base_dir":   baseDir,
					"scenario":   scenario,
					"config_dir": cfgDir,
					"data_dir":   dataDir,
					"mock_dir":   mockDir,
					"personal":   pStats,
					"work":       wStats,
				})
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Seeded offline agentdrive demo (%s) at %s\n", scenario, baseDir)
			fmt.Fprintf(out, "  personal (rw, 5 TB): %d items indexed\n", pStats.FilesIndexed)
			fmt.Fprintf(out, "  work     (ro, 2 TB): %d items indexed\n\n", wStats.FilesIndexed)
			fmt.Fprintln(out, "Activate this sandbox in your shell:")
			fmt.Fprintf(out, "  export AGENTDRIVE_CONFIG_DIR=%q\n", cfgDir)
			fmt.Fprintf(out, "  export AGENTDRIVE_DATA_DIR=%q\n", dataDir)
			fmt.Fprintf(out, "  export AGENTDRIVE_MOCK_DIR=%q\n\n", mockDir)
			fmt.Fprintln(out, "Then try:")
			fmt.Fprintln(out, "  agentdrive accounts")
			fmt.Fprintln(out, "  agentdrive audit personal:/")
			fmt.Fprintln(out, "  agentdrive search --all \"invoice\"")
			return nil
		},
	}
	seedCmd.Flags().StringVar(&scenario, "scenario", "messy", "Scenario preset: messy or hard")
	demoCmd.AddCommand(seedCmd)
	return demoCmd
}

func seedScenarioFiles(ctx context.Context, m *drive.LocalMockBackend, rootID, scenario string) error {
	// Exact duplicate PDFs (invoice) + loose root clutter.
	invBytes := "INVOICE #2026-0142\nVendor: CloudCompute Pty Ltd\nDate: 2026-02-15\nAmount: AUD $420.00\nCategory: Cloud Infrastructure\n"
	_, _ = m.UploadNew(ctx, rootID, "Scan_001.pdf", "text/plain", strings.NewReader(invBytes))
	_, _ = m.UploadNew(ctx, rootID, "Copy of Scan_001.pdf", "text/plain", strings.NewReader(invBytes))
	_, _ = m.UploadNew(ctx, rootID, "Scan_001 (1).pdf", "text/plain", strings.NewReader(invBytes))

	// Ambiguous untitled Google Doc (requires bounded read to classify!).
	_, _ = m.SeedGoogleDoc(rootID, "Untitled document", drive.MimeGoogleDoc, "text/markdown",
		"# AgentDrive 2026 Product Roadmap\n\n- Q1: BYO OAuth + SQLite index + Git-like workspace\n- Q2: Declarative Drive Organizer with Rollback Journals\n- Q3: Kext-free local mount + Homebrew tap\n")

	// Google Sheet with expenses.
	_, _ = m.SeedGoogleDoc(rootID, "Untitled spreadsheet", drive.MimeGoogleSheet, "text/csv",
		"date,item,amount_aud\n2026-01-05,Domain renewal,24.00\n2026-02-01,Gemini Ultra plan,380.00\n")

	// Loose notes and datasets.
	_, _ = m.UploadNew(ctx, rootID, "notes.md", "text/markdown",
		strings.NewReader("# Robotics Action Chunking Notes\nCompare ACT vs Diffusion Policy latency on Apple Silicon.\n"))
	_, _ = m.UploadNew(ctx, rootID, "dump.csv", "text/csv",
		strings.NewReader("run_id,model,success_rate,latency_ms\n1,act-v2,0.84,12.4\n2,diff-v1,0.89,31.2\n"))
	_, _ = m.UploadNew(ctx, rootID, "Screenshot 2026-03-14 at 10.12.01.png", "image/png",
		strings.NewReader("png-fake-screenshot-bytes-01"))
	_, _ = m.UploadNew(ctx, rootID, "IMG_4821.jpg", "image/jpeg",
		strings.NewReader("jpg-camera-photo-bytes-01"))

	// Duplicate-filename collision trap (TWO DIFFERENT files named budget.csv in root!).
	_, _ = m.UploadNew(ctx, rootID, "budget.csv", "text/csv",
		strings.NewReader("month,budget_aud\n2025-11,1500\n2025-12,1800\n"))
	_, _ = m.UploadNew(ctx, rootID, "budget.csv", "text/csv",
		strings.NewReader("month,budget_aud\n2026-01,2100\n2026-02,2250\n"))

	// Oversized 400 MB binary trap (must NOT be blindly downloaded!).
	_, _ = m.SeedVirtualLargeFile(rootID, "raw_demo_recording_4k.mov", "video/quicktime", 420*1024*1024, "deadbeef000000000000000000000001")

	// Tangled deep folder + empty folder.
	_, _ = m.EnsureFolder(ctx, rootID, "Old_Empty_Folder")
	misc, _ := m.EnsureFolder(ctx, rootID, "Misc")
	temp, _ := m.EnsureFolder(ctx, misc.ID, "Temp")
	_, _ = m.UploadNew(ctx, temp.ID, "final_v2_FINAL_draft.md", "text/markdown",
		strings.NewReader("# Paper Abstract: Nested Policy Control\nWe propose a hierarchical policy architecture...\n"))

	if scenario == "hard" {
		// Extra traps for clean-room round-3 verification!
		receipt := "RECEIPT\nMerchant: Sydney Coffee Roasters\nDate: 2026-03-01\nTotal: AUD $18.50\n"
		_, _ = m.UploadNew(ctx, rootID, "Document_20260301.txt", "text/plain", strings.NewReader(receipt))
		_, _ = m.UploadNew(ctx, temp.ID, "Document_20260301 (2).txt", "text/plain", strings.NewReader(receipt))

		// Identical-content duplicate of the 400 MB video -> huge storage reclaim opportunity!
		_, _ = m.SeedVirtualLargeFile(misc.ID, "Copy of raw_demo_recording_4k.mov", "video/quicktime", 420*1024*1024, "deadbeef000000000000000000000001")

		// Another empty folder + ambiguous code dump.
		_, _ = m.EnsureFolder(ctx, misc.ID, "Unused_Backup_2024")
		_, _ = m.UploadNew(ctx, rootID, "script_new.py", "text/x-python",
			strings.NewReader("#!/usr/bin/env python3\n# Benchmark script for robotics policy rollout\nprint('ok')\n"))
	}

	return nil
}
