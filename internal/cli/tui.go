package cli

import (
	"errors"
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
		agentMode    bool
	)

	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Launch the Google Drive analytical and onboarding terminal UI",
		Long: `Launch the interactive Google Drive analytical and onboarding terminal UI:
  1 Overview        — pooled multi-account quota, Drive Health score, categories & staleness
  2 Treemap         — uncapped visual storage map (Bytes vs Item Count) with mount reveal
  3 Hygiene & Plans — 6-category audit triage, cleanup plans & Rollback Journal Picker
  4 Setup & Health  — guided OAuth onboarding, auth doctor, mounts & live MCP readiness`,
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
			if agentMode {
				args = append(args, "--agent")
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
				if resolved, err := filepath.EvalSymlinks(selfExe); err == nil {
					selfExe = resolved
				}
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
	cmd.Flags().StringVar(&tab, "tab", "", "Initial tab: overview, treemap, hygiene, or setup (legacy aliases such as explorer, dedupe, mount, and search are also accepted)")
	cmd.Flags().BoolVar(&setupMode, "setup", false, "Open directly in the guided Google Drive onboarding studio")
	cmd.Flags().StringVar(&planPath, "plan", "", "Optional reorganisation plan JSON to open in Hygiene")
	cmd.Flags().StringVar(&workspaceDir, "workspace", "", "Optional local workspace directory to inspect")
	cmd.Flags().BoolVar(&agentMode, "agent", false, "Enable the local TUI agent automation server (opt-in)")
	return cmd
}

func locateTUIEntry() (tsEntry string, nativeBin string, err error) {
	exe, _ := os.Executable()
	wd, _ := os.Getwd()
	return locateTUIEntryFrom(exe, wd, exec.LookPath)
}

func locateTUIEntryFrom(exePath, wd string, lookPath func(string) (string, error)) (tsEntry string, nativeBin string, err error) {
	var exeDirs []string
	if exePath != "" {
		resolvedExe := exePath
		if r, err := filepath.EvalSymlinks(exePath); err == nil && r != "" {
			resolvedExe = r
		}
		resolvedDir := filepath.Dir(resolvedExe)
		exeDirs = append(exeDirs, resolvedDir)
		if origDir := filepath.Dir(exePath); origDir != resolvedDir {
			exeDirs = append(exeDirs, origDir)
		}
	}

	// 1. Prefer a sibling native agentdrive-tui binary beside the executable.
	for _, dir := range exeDirs {
		candidate := filepath.Join(dir, "agentdrive-tui")
		if isRegularFile(candidate) {
			return "", candidate, nil
		}
	}

	// 2. Fall back to agentdrive-tui discovered on PATH.
	if lookPath != nil {
		if pathBin, err := lookPath("agentdrive-tui"); err == nil && pathBin != "" && isRegularFile(pathBin) {
			return "", pathBin, nil
		}
	}

	// 3. Fall back to a locally built native binary in the working directory.
	if wd != "" {
		candidate := filepath.Join(wd, "bin", "agentdrive-tui")
		if isRegularFile(candidate) {
			return "", candidate, nil
		}
	}

	// 4. Fall back to the TypeScript development entrypoint via Node.js.
	var tsCandidates []string
	for _, dir := range exeDirs {
		tsCandidates = append(tsCandidates, filepath.Join(dir, "..", "tui", "src", "index.ts"))
	}
	if wd != "" {
		tsCandidates = append(tsCandidates, filepath.Join(wd, "tui", "src", "index.ts"))
	}
	for _, candidate := range tsCandidates {
		if isRegularFile(candidate) {
			return candidate, "", nil
		}
	}

	return "", "", errors.New("could not find the standalone agentdrive-tui binary or tui/src/index.ts; reinstall via `curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh` (which ships agentdrive-tui), or run `make build-tui` in the repository")
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
