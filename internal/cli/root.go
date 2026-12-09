package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/cheese-zj/agentdrive/internal/app"
	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/mcp"
	"github.com/spf13/cobra"
)

var Version = "0.2.0"

type rootState struct {
	jsonOut   bool
	configDir string
	dataDir   string
}

// NewRootCmd constructs the full agentdrive CLI command tree.
func NewRootCmd() *cobra.Command {
	st := &rootState{}

	root := &cobra.Command{
		Use:   "agentdrive",
		Short: "Agent-native Google Drive CLI, local SQLite index, workspace sync, and MCP server",
		Long: `agentdrive lets AI agents and developers safely use Google Drive storage across
multiple accounts without POSIX search storms or risking personal files.

Start here:
  1. agentdrive auth setup          (one-time ~2 min BYO OAuth guide)
  2. agentdrive auth login personal (isolated AgentDrive/ disk by default)
  3. agentdrive ls personal:/`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.PersistentFlags().BoolVar(&st.jsonOut, "json", false, "Output structured JSON")
	root.PersistentFlags().StringVar(&st.configDir, "config-dir", "", "Override config directory (default ~/.config/agentdrive)")
	root.PersistentFlags().StringVar(&st.dataDir, "data-dir", "", "Override data directory (default ~/.local/share/agentdrive)")

	root.AddCommand(
		newAuthCmd(st),
		newAccountsCmd(st),
		newAccountManageCmd(st),
		newSyncCmd(st),
		newLsCmd(st),
		newTreeCmd(st),
		newStatCmd(st),
		newSearchCmd(st),
		newReadCmd(st),
		newDownloadCmd(st),
		newMkdirCmd(st),
		newUploadCmd(st),
		newMvCmd(st),
		newRmCmd(st),
		newAuditCmd(st),
		newPlanCmd(st),
		newMountCmd(st),
		newTuiCmd(st),
		newWorkspaceCmd(st),
		newDemoCmd(st),
		newMCPCmd(st),
		newVersionCmd(st),
	)

	return root
}

func (st *rootState) resolvePaths() (config.Paths, error) {
	paths, err := config.DefaultPaths()
	if err != nil {
		return config.Paths{}, err
	}
	if st.configDir != "" {
		paths.ConfigDir = st.configDir
	}
	if st.dataDir != "" {
		paths.DataDir = st.dataDir
	}
	return paths, nil
}

func (st *rootState) openApp() (*app.App, error) {
	paths, err := st.resolvePaths()
	if err != nil {
		return nil, err
	}
	return app.Open(paths)
}

func (st *rootState) printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newMCPCmd(st *rootState) *cobra.Command {
	mcp.ServerVersion = Version
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run the agentdrive MCP server over stdio (JSON-RPC 2.0)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mcp.ServerVersion = Version
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()
			srv := mcp.NewServer(a)
			return srv.ServeStdio(cmd.Context(), os.Stdin, os.Stdout)
		},
	}
}

func newVersionCmd(st *rootState) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print agentdrive version",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]string{"version": Version})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "agentdrive %s\n", Version)
			return nil
		},
	}
}

func newTabWriter(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
}

func formatBytes(n int64) string {
	if n < 0 {
		return "-"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB", "PB"}
	return fmt.Sprintf("%.2f %s", float64(n)/float64(div), suffixes[exp])
}

func runContext(cmd *cobra.Command) context.Context {
	if cmd.Context() != nil {
		return cmd.Context()
	}
	return context.Background()
}
