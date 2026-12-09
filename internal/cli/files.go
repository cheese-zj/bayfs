package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/workspace"
	"github.com/spf13/cobra"
)

func newSyncCmd(st *rootState) *cobra.Command {
	var (
		allAccounts bool
		fullReset   bool
	)
	cmd := &cobra.Command{
		Use:   "sync [account]",
		Short: "Sync Google Drive metadata into the local SQLite index",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			acct := ""
			if len(args) == 1 {
				acct = args[0]
			}
			stats, err := a.Sync(runContext(cmd), acct, allAccounts, fullReset)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), stats)
			}
			tw := newTabWriter(cmd.OutOrStdout())
			fmt.Fprintln(tw, "ACCOUNT\tMODE\tCHANGES\tINDEXED")
			for _, s := range stats {
				fmt.Fprintf(tw, "%s\t%s\t%d\t%d\n", s.Account, s.Mode, s.ChangesCount, s.FilesIndexed)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&allAccounts, "all", false, "Sync all connected accounts")
	cmd.Flags().BoolVar(&fullReset, "full", false, "Rebuild the account index from scratch")
	return cmd
}

func newLsCmd(st *rootState) *cobra.Command {
	var (
		limit   int
		refresh bool
	)
	cmd := &cobra.Command{
		Use:   "ls [target]",
		Short: "List files in a remote folder from the local SQLite index",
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
			entries, err := a.List(runContext(cmd), target, limit, refresh)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), entries)
			}
			if len(entries) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "(empty)")
				return nil
			}
			tw := newTabWriter(cmd.OutOrStdout())
			fmt.Fprintln(tw, "TYPE\tSIZE\tMODIFIED\tID\tNAME")
			for _, e := range entries {
				kind := "file"
				sz := formatBytes(e.Size)
				if e.IsFolder {
					kind = "dir"
					sz = "-"
				}
				mod := "-"
				if !e.ModifiedTime.IsZero() {
					mod = e.ModifiedTime.Local().Format("2006-01-02 15:04")
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", kind, sz, mod, e.ID, e.Name)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 200, "Max items to return")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Run incremental metadata sync before listing")
	return cmd
}

func newTreeCmd(st *rootState) *cobra.Command {
	var (
		maxDepth int
		limit    int
	)
	cmd := &cobra.Command{
		Use:   "tree [target]",
		Short: "Print a recursive folder tree from the local SQLite index (instant, zero API calls)",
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
			items, err := a.Tree(runContext(cmd), target, maxDepth, limit)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), items)
			}
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "(empty)")
				return nil
			}
			out := cmd.OutOrStdout()
			for _, it := range items {
				indent := strings.Repeat("  ", max(0, it.Depth-1))
				if it.IsFolder {
					fmt.Fprintf(out, "%s%s/  (id:%s)\n", indent, it.Name, it.ID)
				} else {
					fmt.Fprintf(out, "%s%s  (%s, id:%s)\n", indent, it.Name, formatBytes(it.Size), it.ID)
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&maxDepth, "depth", 0, "Maximum recursion depth (0 = unlimited)")
	cmd.Flags().IntVar(&limit, "limit", 500, "Maximum entries to return (0 = unlimited)")
	return cmd
}

func newStatCmd(st *rootState) *cobra.Command {
	return &cobra.Command{
		Use:   "stat <target>",
		Short: "Inspect metadata for a remote file or folder",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.ResolveTarget(runContext(cmd), args[0], true)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"account": res.Account.Name,
					"path":    res.Path,
					"file":    res.File,
				})
			}
			f := res.File
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Account:  %s\n", res.Account.Name)
			fmt.Fprintf(out, "Path:     %s\n", res.Path)
			fmt.Fprintf(out, "ID:       %s\n", f.ID)
			fmt.Fprintf(out, "Name:     %s\n", f.Name)
			fmt.Fprintf(out, "MIME:     %s\n", f.MimeType)
			fmt.Fprintf(out, "Size:     %s (%d bytes)\n", formatBytes(f.Size), f.Size)
			if f.MD5 != "" {
				fmt.Fprintf(out, "MD5:      %s\n", f.MD5)
			}
			if !f.ModifiedTime.IsZero() {
				fmt.Fprintf(out, "Modified: %s\n", f.ModifiedTime.Format(time.RFC3339))
			}
			if f.WebViewLink != "" {
				fmt.Fprintf(out, "Link:     %s\n", f.WebViewLink)
			}
			return nil
		},
	}
}

func newSearchCmd(st *rootState) *cobra.Command {
	var (
		account     string
		allAccounts bool
		localOnly   bool
		limit       int
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search Google Drive remotely (full-text) or locally (SQLite index)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			hits, err := a.Search(runContext(cmd), args[0], account, allAccounts, !localOnly, limit)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), hits)
			}
			if len(hits) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No matching files.")
				return nil
			}
			tw := newTabWriter(cmd.OutOrStdout())
			fmt.Fprintln(tw, "ACCOUNT\tSIZE\tMODIFIED\tID\tPATH")
			for _, h := range hits {
				sz := formatBytes(h.Size)
				if h.IsFolder {
					sz = "<dir>"
				}
				mod := "-"
				if !h.ModifiedTime.IsZero() {
					mod = h.ModifiedTime.Local().Format("2006-01-02")
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", h.Account, sz, mod, h.ID, h.Path)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&account, "account", "", "Account to search (default: configured default)")
	cmd.Flags().BoolVar(&allAccounts, "all", false, "Search across all connected accounts")
	cmd.Flags().BoolVar(&localOnly, "local", false, "Search local SQLite filename index only (instant, offline)")
	cmd.Flags().IntVar(&limit, "limit", 30, "Max results to return")
	return cmd
}

func newReadCmd(st *rootState) *cobra.Command {
	var maxBytes int64
	cmd := &cobra.Command{
		Use:   "read <target>",
		Short: "Read a remote text file or auto-exported Google Doc/Sheet with a byte cap",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.Read(runContext(cmd), args[0], maxBytes)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), res)
			}
			fmt.Fprint(cmd.OutOrStdout(), res.Content)
			if res.Truncated {
				fmt.Fprintf(cmd.ErrOrStderr(), "\n[truncated at %d bytes; raise --max-bytes or pull locally]\n", res.Bytes)
			}
			return nil
		},
	}
	cmd.Flags().Int64Var(&maxBytes, "max-bytes", 64*1024, "Maximum bytes to read")
	return cmd
}

func newDownloadCmd(st *rootState) *cobra.Command {
	var maxBytes int64
	cmd := &cobra.Command{
		Use:   "download <remote-target> [local-path]",
		Short: "Download a remote file (or export a Google Doc/Sheet) to a local file or directory",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			dest := ""
			if len(args) == 2 {
				dest = args[1]
			}
			res, err := a.Download(runContext(cmd), args[0], dest, maxBytes)
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), res)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Downloaded %s (%s) -> %s\n", res.Name, formatBytes(res.Bytes), res.LocalPath)
			return nil
		},
	}
	cmd.Flags().Int64Var(&maxBytes, "max-size", workspace.DefaultMaxPullBytes, "Maximum bytes allowed per download")
	return cmd
}

func newMkdirCmd(st *rootState) *cobra.Command {
	return &cobra.Command{
		Use:   "mkdir <target>",
		Short: "Create a remote folder path",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.Mkdir(runContext(cmd), args[0])
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"account": res.Account.Name,
					"path":    res.Path,
					"id":      res.File.ID,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s:%s (id:%s)\n", res.Account.Name, res.Path, res.File.ID)
			return nil
		},
	}
}

func newUploadCmd(st *rootState) *cobra.Command {
	return &cobra.Command{
		Use:   "upload <local-file> <remote-target>",
		Short: "Upload a single local file to Google Drive",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.Upload(runContext(cmd), args[0], args[1])
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"account": res.Account.Name,
					"path":    res.Path,
					"id":      res.File.ID,
					"size":    res.File.Size,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Uploaded %s:%s (%s, id:%s)\n",
				res.Account.Name, res.Path, formatBytes(res.File.Size), res.File.ID)
			return nil
		},
	}
}

func newRmCmd(st *rootState) *cobra.Command {
	return &cobra.Command{
		Use:   "rm <target>",
		Short: "Move a remote file or folder to Google Drive Trash (reversible)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			res, err := a.Trash(runContext(cmd), args[0])
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"trashed": true,
					"account": res.Account.Name,
					"path":    res.Path,
					"id":      res.File.ID,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Moved %s:%s (id:%s) to Google Drive Trash\n",
				res.Account.Name, res.Path, res.File.ID)
			return nil
		},
	}
}
