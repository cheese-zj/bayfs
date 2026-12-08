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
		account  string
		tab      string
		planPath string
	)

	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Launch the interactive terminal UI (powered by Vercel Labs tui)",
		Long: `Launch the interactive terminal dashboard for browsing multiple Google Drive
accounts, previewing Markdown/Google Docs, auditing duplicates, reviewing AI
reorganisation plans with 1-click rollback, and searching across accounts.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			entry, binPath, err := locateTUIEntry()
			if err != nil {
				return err
			}

			var args []string
			if account != "" {
				args = append(args, "--account", account)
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
	cmd.Flags().StringVar(&tab, "tab", "explorer", "Initial tab: explorer, audit, plan, or search")
	cmd.Flags().StringVar(&planPath, "plan", "", "Optional reorganisation plan JSON to open in the Plan tab")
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
