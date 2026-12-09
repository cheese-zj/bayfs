package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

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
		maxItems int
		refresh  bool
	)
	cmd := &cobra.Command{
		Use:   "audit [target]",
		Short: "Analyse a Drive account or folder for duplicates, clutter, loose files, and storage hogs (instant SQLite)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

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

			out := cmd.OutOrStdout()
			s := rep.Summary
			fmt.Fprintf(out, "Drive Audit — %s:%s\n", s.Account, s.ScopePath)
			fmt.Fprintln(out, "=========================================")
			fmt.Fprintf(out, "Files:              %d (%s)\n", s.TotalFiles, formatBytes(s.TotalBytes))
			fmt.Fprintf(out, "Folders:            %d (%d empty)\n", s.TotalFolders, s.EmptyFolderCount)
			fmt.Fprintf(out, "Google Native Docs: %d\n", s.GoogleNativeCount)
			fmt.Fprintf(out, "Exact Duplicates:   %d groups (%s wasted)\n", s.DuplicateGroupCount, formatBytes(s.WastedDuplicateBytes))
			fmt.Fprintf(out, "Name Collisions:    %d\n", s.NameCollisionCount)
			fmt.Fprintf(out, "Root Loose Files:   %d\n", s.RootLooseFileCount)
			fmt.Fprintf(out, "Clutter Patterns:   %d\n", s.ClutterFileCount)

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
					fmt.Fprintf(out, "  MD5 %s (%s each, %s wasted):\n", g.MD5[:8], formatBytes(g.Size), formatBytes(g.WastedBytes))
					for _, f := range g.Files {
						fmt.Fprintf(out, "    - id:%s  %s\n", f.ID, f.Path)
					}
				}
			}

			if len(rep.ClutterFiles) > 0 {
				fmt.Fprintln(out, "\nClutter Matches:")
				for _, f := range rep.ClutterFiles {
					fmt.Fprintf(out, "  - [%s] id:%s  %s (%s)\n", f.Hint, f.ID, f.Path, formatBytes(f.Size))
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&maxItems, "max-items", 50, "Maximum items listed per section")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Sync remote changes before auditing")
	return cmd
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
			var files []string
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
