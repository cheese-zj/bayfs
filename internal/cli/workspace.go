package cli

import (
	"fmt"

	"github.com/jameszhao/agentdrive/internal/workspace"
	"github.com/spf13/cobra"
)

func newWorkspaceCmd(st *rootState) *cobra.Command {
	wsCmd := &cobra.Command{
		Use:     "workspace",
		Aliases: []string{"ws"},
		Short:   "Git-like local workspace sync (bind, pull, status, diff, push)",
	}

	// workspace bind
	var (
		bindDir   string
		bindForce bool
	)
	bindCmd := &cobra.Command{
		Use:   "bind <remote-folder>",
		Short: "Bind a local directory to a remote Drive folder",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			ws, err := a.WorkspaceBind(runContext(cmd), bindDir, args[0], bindForce)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"workspace_root": ws.RootDir,
					"manifest":       ws.Manifest,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Bound %s -> %s:%s (id:%s)\n",
				ws.RootDir, ws.Manifest.Account, ws.Manifest.RemotePath, ws.Manifest.RemoteRootID)
			return nil
		},
	}
	bindCmd.Flags().StringVar(&bindDir, "dir", ".", "Local directory to bind")
	bindCmd.Flags().BoolVar(&bindForce, "force", false, "Rebind an already-bound directory")

	// workspace pull
	var (
		pullDir       string
		pullMaxBytes  int64
		pullForce     bool
		pullNoRefresh bool
	)
	pullCmd := &cobra.Command{
		Use:   "pull [filters...]",
		Short: "Pull files from the bound remote Drive folder into this workspace",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.WorkspacePull(runContext(cmd), pullDir, workspace.PullOptions{
				FilterPaths:  args,
				MaxFileBytes: pullMaxBytes,
				Force:        pullForce,
				RefreshIndex: !pullNoRefresh,
			})
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), res)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Pulled: %d downloaded, %d exported, %d skipped\n",
				len(res.Downloaded), len(res.Exported), len(res.Skipped))
			for _, p := range res.Downloaded {
				fmt.Fprintf(out, "  + %s\n", p)
			}
			for _, p := range res.Exported {
				fmt.Fprintf(out, "  + %s (exported read-only)\n", p)
			}
			for _, w := range res.Warnings {
				fmt.Fprintf(out, "  ! %s\n", w)
			}
			return nil
		},
	}
	pullCmd.Flags().StringVar(&pullDir, "dir", ".", "Workspace directory")
	pullCmd.Flags().Int64Var(&pullMaxBytes, "max-size", workspace.DefaultMaxPullBytes, "Max bytes per file to pull")
	pullCmd.Flags().BoolVar(&pullForce, "force", false, "Overwrite locally modified files")
	pullCmd.Flags().BoolVar(&pullNoRefresh, "no-refresh", false, "Skip incremental remote sync before pulling")

	// workspace status
	var (
		statusDir     string
		statusRefresh bool
	)
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show local and remote changes in this workspace",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			ws, entries, err := a.WorkspaceStatus(runContext(cmd), statusDir, statusRefresh)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"workspace_root": ws.RootDir,
					"account":        ws.Manifest.Account,
					"remote_path":    ws.Manifest.RemotePath,
					"entries":        entries,
				})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Workspace: %s -> %s:%s\n", ws.RootDir, ws.Manifest.Account, ws.Manifest.RemotePath)
			if len(entries) == 0 {
				fmt.Fprintln(out, "Clean (no local or remote differences).")
				return nil
			}
			tw := newTabWriter(out)
			fmt.Fprintln(tw, "STATE\tPATH\tDETAIL")
			for _, e := range entries {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Kind, e.Path, e.Detail)
			}
			return tw.Flush()
		},
	}
	statusCmd.Flags().StringVar(&statusDir, "dir", ".", "Workspace directory")
	statusCmd.Flags().BoolVar(&statusRefresh, "refresh", false, "Sync remote changes before checking status")

	// workspace diff
	var diffDir string
	diffCmd := &cobra.Command{
		Use:   "diff [filters...]",
		Short: "Show unified diffs of local edits against the last pulled baseline",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			diffs, err := a.WorkspaceDiff(runContext(cmd), diffDir, args)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), diffs)
			}
			if len(diffs) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No local diffs.")
				return nil
			}
			for _, d := range diffs {
				if d.Unified != "" {
					fmt.Fprint(cmd.OutOrStdout(), d.Unified)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "[%s] %s: %s\n", d.Kind, d.Path, d.Summary)
				}
			}
			return nil
		},
	}
	diffCmd.Flags().StringVar(&diffDir, "dir", ".", "Workspace directory")

	// workspace push
	var (
		pushDir         string
		pushDryRun      bool
		pushAllowDelete bool
		pushForce       bool
	)
	pushCmd := &cobra.Command{
		Use:   "push [filters...]",
		Short: "Push local workspace changes back to Google Drive safely",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.WorkspacePush(runContext(cmd), pushDir, workspace.PushOptions{
				FilterPaths: args,
				DryRun:      pushDryRun,
				AllowDelete: pushAllowDelete,
				Force:       pushForce,
			})
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), res)
			}
			out := cmd.OutOrStdout()
			if len(res.Actions) == 0 {
				fmt.Fprintln(out, "Nothing to push.")
				return nil
			}
			prefix := ""
			if res.DryRun {
				prefix = "[dry-run] "
			}
			for _, act := range res.Actions {
				if act.Detail != "" {
					fmt.Fprintf(out, "%s%-7s %s (%s)\n", prefix, act.Op, act.Path, act.Detail)
				} else if act.RemoteID != "" {
					fmt.Fprintf(out, "%s%-7s %s (id:%s)\n", prefix, act.Op, act.Path, act.RemoteID)
				} else {
					fmt.Fprintf(out, "%s%-7s %s\n", prefix, act.Op, act.Path)
				}
			}
			return nil
		},
	}
	pushCmd.Flags().StringVar(&pushDir, "dir", ".", "Workspace directory")
	pushCmd.Flags().BoolVar(&pushDryRun, "dry-run", false, "Preview planned actions without changing Google Drive")
	pushCmd.Flags().BoolVar(&pushAllowDelete, "allow-delete", false, "Move locally deleted files to Google Drive Trash")
	pushCmd.Flags().BoolVar(&pushForce, "force", false, "Override conflict checks")

	wsCmd.AddCommand(bindCmd, pullCmd, statusCmd, diffCmd, pushCmd)
	return wsCmd
}
