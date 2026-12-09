package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cheese-zj/agentdrive/internal/organize"
	"github.com/spf13/cobra"
)

func newMvCmd(st *rootState) *cobra.Command {
	var rename string
	cmd := &cobra.Command{
		Use:   "mv <target> <dest-folder>",
		Short: "Move (and optionally rename) a remote file or folder within the same account",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.Move(runContext(cmd), args[0], args[1], rename)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"account": res.Account.Name,
					"path":    res.Path,
					"id":      res.File.ID,
					"name":    res.File.Name,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Moved to %s:%s (id:%s)\n", res.Account.Name, res.Path, res.File.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&rename, "rename", "", "Optional new filename")
	return cmd
}

func newAuditCmd(st *rootState) *cobra.Command {
	var (
		allAccounts bool
		maxItems    int
		refresh     bool
	)
	cmd := &cobra.Command{
		Use:   "audit [target]",
		Short: "Analyse a Drive account, folder, or all accounts for duplicates, staleness, clutter, and storage hogs (instant SQLite)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			if allAccounts {
				if len(args) > 0 {
					return errors.New("cannot specify both a target path and --all")
				}
				rep, err := a.AuditAll(runContext(cmd), maxItems, refresh)
				if err != nil {
					return err
				}
				if st.jsonOut {
					return st.printJSON(cmd.OutOrStdout(), rep)
				}
				renderPooledAudit(cmd.OutOrStdout(), rep)
				return nil
			}

			target := "/"
			if len(args) == 1 {
				target = args[0]
			}
			rep, err := a.Audit(runContext(cmd), target, maxItems, refresh)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), rep)
			}
			renderSingleAudit(cmd.OutOrStdout(), rep)
			return nil
		},
	}
	cmd.Flags().BoolVar(&allAccounts, "all", false, "Audit all connected accounts as a unified storage pool")
	cmd.Flags().IntVar(&maxItems, "max-items", 50, "Maximum items listed per section")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Sync remote changes before auditing")
	return cmd
}

func shortMD5(md5sum string) string {
	if len(md5sum) <= 8 {
		return md5sum
	}
	return md5sum[:8]
}

func renderSingleAudit(out io.Writer, rep *organize.AuditReport) {
	s := rep.Summary
	fmt.Fprintf(out, "Drive Audit — %s:%s\n", s.Account, s.ScopePath)
	fmt.Fprintln(out, "=========================================")
	fmt.Fprintf(out, "Health Score:       %d/100 (Grade %s)\n", s.HealthScore, s.HealthGrade)
	for _, note := range s.HealthNotes {
		fmt.Fprintf(out, "  - %s\n", note)
	}
	fmt.Fprintf(out, "Files:              %d (%s)\n", s.TotalFiles, formatBytes(s.TotalBytes))
	fmt.Fprintf(out, "Folders:            %d (%d empty)\n", s.TotalFolders, s.EmptyFolderCount)
	if s.QuotaLimit > 0 || s.QuotaUsage > 0 {
		free := int64(0)
		if s.QuotaLimit > s.QuotaUsage {
			free = s.QuotaLimit - s.QuotaUsage
		}
		fmt.Fprintf(out, "Quota:              %s used / %s total (%s free; Drive %s, Trash %s, Other %s)\n",
			formatBytes(s.QuotaUsage), formatBytes(s.QuotaLimit), formatBytes(free),
			formatBytes(s.QuotaDriveUsage), formatBytes(s.QuotaTrashUsage), formatBytes(s.QuotaOtherUsage))
	}
	fmt.Fprintf(out, "Google Native Docs: %d\n", s.GoogleNativeCount)
	fmt.Fprintf(out, "Exact Duplicates:   %d groups (%s wasted)\n", s.DuplicateGroupCount, formatBytes(s.WastedDuplicateBytes))
	fmt.Fprintf(out, "Name Collisions:    %d\n", s.NameCollisionCount)
	fmt.Fprintf(out, "Root Loose Files:   %d\n", s.RootLooseFileCount)
	fmt.Fprintf(out, "Clutter Patterns:   %d\n", s.ClutterFileCount)
	fmt.Fprintf(out, "Stale Files:        >6m %d (%s) | >1y %d (%s) | >2y %d (%s)\n",
		s.Stale6mCount, formatBytes(s.Stale6mBytes),
		s.Stale1yCount, formatBytes(s.Stale1yBytes),
		s.Stale2yCount, formatBytes(s.Stale2yBytes))
	fmt.Fprintf(out, "Sharing/Ownership:  owned %d (%s) | shared %d (%s) | shared-with-me %d (%s)\n",
		s.OwnedByMeCount, formatBytes(s.OwnedByMeBytes),
		s.SharedFileCount, formatBytes(s.SharedFileBytes),
		s.SharedWithMeCount, formatBytes(s.SharedWithMeBytes))
	if s.OrphanFileCount > 0 {
		fmt.Fprintf(out, "Orphan Items:       %d\n", s.OrphanFileCount)
	}

	if len(rep.AgeBuckets) > 0 {
		fmt.Fprintln(out, "\nAge Distribution:")
		tw := newTabWriter(out)
		fmt.Fprintln(tw, "AGE\tFILES\tSIZE")
		for _, b := range rep.AgeBuckets {
			if b.Label == "unknown" && b.Count == 0 {
				continue
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\n", b.Label, b.Count, formatBytes(b.Bytes))
		}
		_ = tw.Flush()
	}

	if len(rep.ByCategory) > 0 {
		fmt.Fprintln(out, "\nBy Category:")
		keys := make([]string, 0, len(rep.ByCategory))
		for k := range rep.ByCategory {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		tw := newTabWriter(out)
		fmt.Fprintln(tw, "CATEGORY\tFILES\tSIZE")
		for _, k := range keys {
			c := rep.ByCategory[k]
			fmt.Fprintf(tw, "%s\t%d\t%s\n", k, c.Count, formatBytes(c.Bytes))
		}
		_ = tw.Flush()
	}

	if len(rep.DuplicateGroups) > 0 {
		fmt.Fprintln(out, "\nTop Exact Duplicates:")
		for _, g := range rep.DuplicateGroups {
			fmt.Fprintf(out, "  MD5 %s (%s each, %s wasted):\n", shortMD5(g.MD5), formatBytes(g.Size), formatBytes(g.WastedBytes))
			for _, f := range g.Files {
				fmt.Fprintf(out, "    - id:%s  %s\n", f.ID, f.Path)
			}
		}
	}

	if len(rep.NameCollisions) > 0 {
		fmt.Fprintln(out, "\nSibling Name Collisions:")
		for _, c := range rep.NameCollisions {
			fmt.Fprintf(out, "  %s (%d items):\n", c.Path, len(c.Files))
			for _, f := range c.Files {
				fmt.Fprintf(out, "    - id:%s  (%s)\n", f.ID, formatBytes(f.Size))
			}
		}
	}

	if len(rep.RootLooseFiles) > 0 {
		fmt.Fprintln(out, "\nRoot Loose Files:")
		for _, f := range rep.RootLooseFiles {
			fmt.Fprintf(out, "  - id:%s  %s (%s)\n", f.ID, f.Path, formatBytes(f.Size))
		}
	}

	if len(rep.ClutterFiles) > 0 {
		fmt.Fprintln(out, "\nClutter Matches:")
		for _, f := range rep.ClutterFiles {
			fmt.Fprintf(out, "  - [%s] id:%s  %s (%s)\n", f.Hint, f.ID, f.Path, formatBytes(f.Size))
		}
	}

	if len(rep.EmptyFolders) > 0 {
		fmt.Fprintln(out, "\nEmpty Folders:")
		for _, f := range rep.EmptyFolders {
			fmt.Fprintf(out, "  - id:%s  %s\n", f.ID, f.Path)
		}
	}

	if len(rep.LargestFiles) > 0 {
		fmt.Fprintln(out, "\nLargest Files:")
		for _, f := range rep.LargestFiles {
			fmt.Fprintf(out, "  - %s  id:%s  %s\n", formatBytes(f.Size), f.ID, f.Path)
		}
	}

	if len(rep.StaleLargest) > 0 {
		fmt.Fprintln(out, "\nLargest Stale Files (>1y):")
		for _, f := range rep.StaleLargest {
			fmt.Fprintf(out, "  - %s  id:%s  %s\n", formatBytes(f.Size), f.ID, f.Path)
		}
	}

	if len(rep.SharedLargest) > 0 {
		fmt.Fprintln(out, "\nLargest Shared Files:")
		for _, f := range rep.SharedLargest {
			fmt.Fprintf(out, "  - %s  id:%s  %s\n", formatBytes(f.Size), f.ID, f.Path)
		}
	}
}

func renderPooledAudit(out io.Writer, rep *organize.PooledAuditReport) {
	fmt.Fprintf(out, "Pooled Drive Audit — %d account(s)\n", rep.TotalAccounts)
	fmt.Fprintln(out, "=========================================")
	fmt.Fprintf(out, "Combined Health:    %d/100 (Grade %s)\n", rep.CombinedHealthScore, rep.CombinedHealthGrade)
	for _, note := range rep.HealthNotes {
		fmt.Fprintf(out, "  - %s\n", note)
	}
	fmt.Fprintf(out, "Files:              %d (%s)\n", rep.TotalFiles, formatBytes(rep.TotalBytes))
	fmt.Fprintf(out, "Folders:            %d\n", rep.TotalFolders)
	if rep.TotalQuotaLimit > 0 || rep.TotalQuotaUsage > 0 {
		fmt.Fprintf(out, "Pooled Quota:       %s used / %s total (%s free; Drive %s, Trash %s, Other %s)\n",
			formatBytes(rep.TotalQuotaUsage), formatBytes(rep.TotalQuotaLimit), formatBytes(rep.TotalQuotaFree),
			formatBytes(rep.TotalQuotaDriveUsage), formatBytes(rep.TotalQuotaTrashUsage), formatBytes(rep.TotalQuotaOtherUsage))
	}
	fmt.Fprintf(out, "Duplicates:         %d within-account, %d cross-account (%s total wasted)\n",
		rep.WithinAccountDuplicateGroups, rep.CrossAccountDuplicateGroups, formatBytes(rep.TotalWastedDuplicateBytes))

	if len(rep.Accounts) > 0 {
		fmt.Fprintln(out, "\nAccounts:")
		tw := newTabWriter(out)
		fmt.Fprintln(tw, "ACCOUNT\tFILES\tSIZE\tQUOTA USED / TOTAL\tDUPS\tHEALTH")
		for _, a := range rep.Accounts {
			quotaStr := "-"
			if a.QuotaLimit > 0 {
				quotaStr = fmt.Sprintf("%s / %s", formatBytes(a.QuotaUsage), formatBytes(a.QuotaLimit))
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%d\t%d (%s)\n",
				a.Account, a.TotalFiles, formatBytes(a.TotalBytes), quotaStr, a.DuplicateGroupCount, a.HealthScore, a.HealthGrade)
		}
		_ = tw.Flush()
	}

	if len(rep.AgeBuckets) > 0 {
		fmt.Fprintln(out, "\nAge Distribution:")
		tw := newTabWriter(out)
		fmt.Fprintln(tw, "AGE\tFILES\tSIZE")
		for _, b := range rep.AgeBuckets {
			if b.Label == "unknown" && b.Count == 0 {
				continue
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\n", b.Label, b.Count, formatBytes(b.Bytes))
		}
		_ = tw.Flush()
	}

	if len(rep.ByCategory) > 0 {
		fmt.Fprintln(out, "\nBy Category:")
		keys := make([]string, 0, len(rep.ByCategory))
		for k := range rep.ByCategory {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		tw := newTabWriter(out)
		fmt.Fprintln(tw, "CATEGORY\tFILES\tSIZE")
		for _, k := range keys {
			c := rep.ByCategory[k]
			fmt.Fprintf(tw, "%s\t%d\t%s\n", k, c.Count, formatBytes(c.Bytes))
		}
		_ = tw.Flush()
	}

	if len(rep.CrossAccountDuplicates) > 0 {
		fmt.Fprintln(out, "\nCross-Account Duplicates:")
		for _, g := range rep.CrossAccountDuplicates {
			fmt.Fprintf(out, "  MD5 %s (%s each, %s wasted across %s):\n",
				shortMD5(g.MD5), formatBytes(g.Size), formatBytes(g.WastedBytes), strings.Join(g.Accounts, ", "))
			for _, f := range g.Files {
				fmt.Fprintf(out, "    - %s:%s (id:%s)\n", f.Account, f.Path, f.ID)
			}
		}
	}

	if len(rep.LargestFiles) > 0 {
		fmt.Fprintln(out, "\nLargest Files Across Pool:")
		for _, f := range rep.LargestFiles {
			fmt.Fprintf(out, "  - %s  %s:%s (id:%s)\n", formatBytes(f.Size), f.Account, f.Path, f.ID)
		}
	}

	if len(rep.StaleLargest) > 0 {
		fmt.Fprintln(out, "\nLargest Stale Files (>1y):")
		for _, f := range rep.StaleLargest {
			fmt.Fprintf(out, "  - %s  %s:%s (id:%s)\n", formatBytes(f.Size), f.Account, f.Path, f.ID)
		}
	}
}

func newPlanCmd(st *rootState) *cobra.Command {
	planCmd := &cobra.Command{
		Use:   "plan",
		Short: "Validate, apply, and roll back declarative Drive reorganisation plans",
		Long: `Validate, apply, and roll back declarative JSON reorganisation plans.

Run 'agentdrive plan schema' to print the exact strict JSON schema and example.
Allowed ops:
  - mkdir              { "op": "mkdir", "path": "/Finance/2026", "reason": "..." }
  - move               { "op": "move", "file_id": "...", "to_folder": "/Finance/2026", "rename": "new.pdf", "reason": "..." }
  - trash_duplicate    { "op": "trash_duplicate", "file_id": "...", "keep_id": "...", "reason": "..." }
  - trash_empty_folder { "op": "trash_empty_folder", "file_id": "...", "reason": "..." }`,
	}

	schemaCmd := &cobra.Command{
		Use:   "schema",
		Short: "Print the strict plan.json JSON Schema and a copy-pasteable example",
		RunE: func(cmd *cobra.Command, _ []string) error {
			payload := map[string]any{
				"schema": organize.PlanSchemaJSON(),
				"example": organize.Plan{
					Version: 1,
					Account: "personal",
					Summary: "Organise loose files, deduplicate exact copies, and clean empty folders",
					Operations: []organize.Operation{
						{Op: organize.OpMkdir, Path: "/Finance/2026", Reason: "Group 2026 invoices"},
						{Op: organize.OpMove, FileID: "fil_0002", ToFolder: "/Finance/2026", Rename: "2026-02-15-invoice.pdf", Reason: "Normalise scan name"},
						{Op: organize.OpTrashDuplicate, FileID: "fil_0003", KeepID: "fil_0002", Reason: "Exact MD5 duplicate"},
						{Op: organize.OpTrashEmptyFolder, FileID: "fld_0014", Reason: "Remove empty folder"},
					},
				},
			}
			return st.printJSON(cmd.OutOrStdout(), payload)
		},
	}

	var valAccount string
	validateCmd := &cobra.Command{
		Use:   "validate <plan.json>",
		Short: "Validate a reorganisation plan offline against local SQLite safety invariants",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := organize.LoadPlan(args[0])
			if err != nil {
				if st.jsonOut {
					_ = st.printJSON(cmd.OutOrStdout(), organize.ValidationReport{
						Valid:  false,
						Errors: []string{err.Error()},
					})
				}
				return err
			}
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			rep, err := a.ValidatePlan(p, valAccount)
			if err != nil {
				return err
			}
			if st.jsonOut {
				_ = st.printJSON(cmd.OutOrStdout(), rep)
			} else {
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "Valid: %v  (account=%s, mkdir=%d, move=%d, rename=%d, trash_dup=%d, reclaim=%s)\n",
					rep.Valid, rep.Account, rep.Mkdirs, rep.Moves, rep.Renames, rep.TrashedDuplicates, formatBytes(rep.BytesReclaimed))
				for _, w := range rep.Warnings {
					fmt.Fprintf(out, "  WARN: %s\n", w)
				}
				for _, e := range rep.Errors {
					fmt.Fprintf(out, "  ERR:  %s\n", e)
				}
			}
			if !rep.Valid {
				noun := "errors"
				if len(rep.Errors) == 1 {
					noun = "error"
				}
				return fmt.Errorf("plan validation failed with %d %s", len(rep.Errors), noun)
			}
			return nil
		},
	}
	validateCmd.Flags().StringVar(&valAccount, "account", "", "Override account name from plan")

	var (
		applyAccount string
		applyDryRun  bool
	)
	applyCmd := &cobra.Command{
		Use:   "apply <plan.json>",
		Short: "Execute (or dry-run) a validated reorganisation plan and save an undo journal",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := organize.LoadPlan(args[0])
			if err != nil {
				if st.jsonOut {
					_ = st.printJSON(cmd.OutOrStdout(), organize.ValidationReport{
						Valid:  false,
						Errors: []string{err.Error()},
					})
				}
				return err
			}
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.ApplyPlan(runContext(cmd), p, applyAccount, applyDryRun)
			if st.jsonOut && res != nil {
				_ = st.printJSON(cmd.OutOrStdout(), res)
				return err
			}
			if res != nil {
				for _, act := range res.Actions {
					fmt.Fprintln(cmd.OutOrStdout(), act)
				}
				if res.JournalPath != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "\nSaved rollback journal: %s\n", res.JournalPath)
					fmt.Fprintf(cmd.OutOrStdout(), "Undo anytime with: agentdrive plan rollback %s\n", res.JournalPath)
				}
			}
			return err
		},
	}
	applyCmd.Flags().StringVar(&applyAccount, "account", "", "Override account name from plan")
	applyCmd.Flags().BoolVar(&applyDryRun, "dry-run", false, "Preview planned actions without touching Google Drive")

	var (
		rbAccount string
		rbDryRun  bool
	)
	rollbackCmd := &cobra.Command{
		Use:   "rollback <journal.json>",
		Short: "Undo an applied reorganisation plan cleanly using its rollback journal",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			j, err := organize.LoadJournal(args[0])
			if err != nil {
				return err
			}
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.RollbackJournal(runContext(cmd), j, rbAccount, rbDryRun)
			if st.jsonOut && res != nil {
				_ = st.printJSON(cmd.OutOrStdout(), res)
				return err
			}
			if res != nil {
				for _, act := range res.Actions {
					fmt.Fprintln(cmd.OutOrStdout(), act)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "\nReverted %d operations.\n", res.Reverted)
			}
			return err
		},
	}
	rollbackCmd.Flags().StringVar(&rbAccount, "account", "", "Override account name from journal")
	rollbackCmd.Flags().BoolVar(&rbDryRun, "dry-run", false, "Preview rollback actions without modifying Drive")

	journalsCmd := &cobra.Command{
		Use:   "journals",
		Short: "List saved rollback journals",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := st.resolvePaths()
			if err != nil {
				return err
			}
			entries, err := os.ReadDir(paths.JournalsDir())
			if err != nil {
				if os.IsNotExist(err) {
					if st.jsonOut {
						return st.printJSON(cmd.OutOrStdout(), []string{})
					}
					fmt.Fprintln(cmd.OutOrStdout(), "No rollback journals yet.")
					return nil
				}
				return err
			}
			files := make([]string, 0)
			for _, e := range entries {
				if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
					files = append(files, filepath.Join(paths.JournalsDir(), e.Name()))
				}
			}
			sort.Sort(sort.Reverse(sort.StringSlice(files)))
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), files)
			}
			for _, f := range files {
				fmt.Fprintln(cmd.OutOrStdout(), f)
			}
			return nil
		},
	}

	planCmd.AddCommand(schemaCmd, validateCmd, applyCmd, rollbackCmd, journalsCmd)
	return planCmd
}
