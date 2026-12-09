package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"
)

func newTuiCmd(st *rootState) *cobra.Command {
	var (
		account      string
		tab          string
		setupMode    bool
		planPath     string
		workspaceDir string
	)

	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Launch the interactive terminal UI (Setup Wizard, Explorer, Treemap, Dedupe, Mount & Search)",
		Long: `Launch the interactive Vercel Labs terminal UI for Google Drive:
  1 Explorer      — async previews, mkdir, upload, download, rename, move, trash, open
  2 Treemap       — DaisyDisk-style visual storage map over instant SQLite metadata
  3 Dedupe & Plan — select duplicates/empty folders, compile cleanup plans, apply & undo
  4 Mount & Sync  — start/stop native macOS File Provider or WebDAV mount + workspace diff/push
  5 Search        — multi-account instant SQLite + remote full-text search with jump
  6 Setup         — interactive Google Drive OAuth onboarding, live Downloads radar & MCP setup`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			entry, binPath, err := locateTUIEntry()
			if err != nil {
				return err
			}

			var args []string
			if account != "" {
				args = append(args, "--account", account)
			}
			if setupMode {
				tab = "setup"
			}
			if tab != "" {
				args = append(args, "--tab", tab)
			}
			if planPath != "" {
				absPlan, err := filepath.Abs(planPath)
				if err == nil {
					planPath = absPlan
				}
				args = append(args, "--plan", planPath)
			}
			if workspaceDir != "" {
				absWS, err := filepath.Abs(workspaceDir)
				if err == nil {
					workspaceDir = absWS
				}
				args = append(args, "--workspace", workspaceDir)
			}

			var c *exec.Cmd
			if binPath != "" {
				c = exec.CommandContext(runContext(cmd), binPath, args...)
			} else {
				nodeArgs := append([]string{entry}, args...)
				c = exec.CommandContext(runContext(cmd), "node", nodeArgs...)
			}

			c.Stdin = os.Stdin
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			c.Env = append([]string(nil), os.Environ()...)
			if selfExe, err := os.Executable(); err == nil {
				c.Env = append(c.Env, "AGENTDRIVE_BIN="+selfExe)
			}
			if st.configDir != "" {
				c.Env = append(c.Env, "AGENTDRIVE_CONFIG_DIR="+st.configDir)
			}
			if st.dataDir != "" {
				c.Env = append(c.Env, "AGENTDRIVE_DATA_DIR="+st.dataDir)
			}
			return c.Run()
		},
	}

	cmd.Flags().StringVar(&account, "account", "", "Initial account to select")
	cmd.Flags().StringVar(&tab, "tab", "", "Initial tab: explorer, treemap, dedupe, mount, search, or setup")
	cmd.Flags().BoolVar(&setupMode, "setup", false, "Open directly in the guided Google Drive onboarding studio")
	cmd.Flags().StringVar(&planPath, "plan", "", "Optional reorganisation plan JSON to open in Dedupe & Plan")
	cmd.Flags().StringVar(&workspaceDir, "workspace", "", "Optional local workspace directory to inspect in Mount & Sync")
	return cmd
}

func locateTUIEntry() (tsEntry string, nativeBin string, err error) {
	candidates := []string{}
	if exe, e := os.Executable(); e == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "agentdrive-tui"),
			filepath.Join(exeDir, "..", "tui", "src", "index.ts"),
		)
	}
	if wd, e := os.Getwd(); e == nil {
		candidates = append(candidates,
			filepath.Join(wd, "bin", "agentdrive-tui"),
			filepath.Join(wd, "tui", "src", "index.ts"),
		)
	}
	for _, c := range candidates {
		if info, statErr := os.Stat(c); statErr == nil && !info.IsDir() {
			if filepath.Ext(c) == ".ts" {
				return c, "", nil
			}
			return "", c, nil
		}
	}
	return "", "", errors.New("could not find tui/src/index.ts or bin/agentdrive-tui; run from the agentdrive repo or install tui dependencies (`npm --prefix tui install`)")
}

// Keep fmt imported if needed for future diagnostics.
var _ = fmt.Sprintf
