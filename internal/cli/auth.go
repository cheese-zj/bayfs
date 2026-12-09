package cli

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/auth"
	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/spf13/cobra"
)

func newAuthCmd(st *rootState) *cobra.Command {
	authCmd := &cobra.Command{
		Use:   "auth",
		Short: "Set up BYO Google OAuth credentials and connect Google accounts",
	}

	// auth setup
	var (
		clientName string
		fromPath   string
		guideOnly  bool
		noBrowser  bool
	)
	setupCmd := &cobra.Command{
		Use:   "setup",
		Short: "Guided one-time setup for your private Google Cloud OAuth Desktop client",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if guideOnly {
				auth.PrintSetupGuide(cmd.OutOrStdout())
				return nil
			}
			paths, err := st.resolvePaths()
			if err != nil {
				return err
			}
			cfg, err := config.Load(paths)
			if err != nil {
				return err
			}
			entry, err := auth.RunSetupWizard(paths, cfg, auth.WizardOptions{
				ClientName: clientName,
				FromPath:   fromPath,
				NoBrowser:  noBrowser,
				In:         cmd.InOrStdin(),
				Out:        cmd.OutOrStdout(),
			})
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), entry)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "\nImported OAuth client %q (project: %s)\n", entry.Name, entry.ProjectID)
			fmt.Fprintf(cmd.OutOrStdout(), "Stored securely at: %s\n\n", entry.FilePath)
			fmt.Fprintln(cmd.OutOrStdout(), "Next step — connect your Google account(s):")
			fmt.Fprintln(cmd.OutOrStdout(), "  agentdrive auth login personal")
			fmt.Fprintln(cmd.OutOrStdout(), "  agentdrive auth login gemini-2tb")
			return nil
		},
	}
	setupCmd.Flags().StringVar(&clientName, "name", "default", "Alias for this OAuth client")
	setupCmd.Flags().StringVar(&fromPath, "from", "", "Import an existing client_secret_*.json file non-interactively")
	setupCmd.Flags().BoolVar(&guideOnly, "guide", false, "Print the setup checklist without running the interactive wizard")
	setupCmd.Flags().BoolVar(&noBrowser, "no-browser", false, "Do not open URLs in the browser automatically")

	// auth login
	var (
		modeRaw    string
		accessRaw  string
		useClient  string
		rootFolder string
		loginNoBr  bool
		skipSync   bool
	)
	loginCmd := &cobra.Command{
		Use:   "login <account-name>",
		Short: "Authenticate a Google account and initialise its local index",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			acctName := strings.TrimSpace(args[0])
			if err := config.ValidateName(acctName); err != nil {
				return err
			}
			mode, err := config.ParseScopeMode(modeRaw)
			if err != nil {
				return err
			}
			access := config.DefaultAccessForMode(mode)
			if strings.TrimSpace(accessRaw) != "" {
				switch strings.ToLower(strings.TrimSpace(accessRaw)) {
				case "rw":
					if mode == config.ModeReadOnly {
						return errors.New("cannot combine --mode readonly with --access rw")
					}
					access = config.AccessRW
				case "ro":
					access = config.AccessRO
				default:
					return fmt.Errorf("invalid --access %q: expected rw or ro", accessRaw)
				}
			}

			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			cl, err := a.Config.ResolveClient(useClient)
			if err != nil {
				return err
			}
			scopes, err := config.OAuthScopesForMode(mode)
			if err != nil {
				return err
			}
			oauthCfg, err := auth.LoadOAuthConfig(cl.FilePath, scopes)
			if err != nil {
				return err
			}

			ctx := runContext(cmd)
			tok, err := auth.LoginWithBrowser(ctx, oauthCfg, cmd.OutOrStdout(), loginNoBr)
			if err != nil {
				return err
			}
			if err := a.Paths.EnsureDirs(); err != nil {
				return err
			}
			tokPath := a.Paths.TokenFile(acctName)
			if err := auth.SaveToken(tokPath, tok); err != nil {
				return err
			}

			ts := auth.NewPersistingTokenSource(ctx, oauthCfg, tok, tokPath)
			backend, err := drive.NewGoogleBackend(ctx, ts)
			if err != nil {
				return err
			}

			quota, err := backend.About(ctx)
			if err != nil {
				return fmt.Errorf("verify Drive access: %w", err)
			}

			var rootID, resolvedRootName string
			if mode == config.ModeAgentDisk {
				if strings.TrimSpace(rootFolder) == "" {
					rootFolder = config.DefaultRootFolderName
				}
				fld, err := backend.EnsureFolder(ctx, "root", rootFolder)
				if err != nil {
					return fmt.Errorf("create/find isolated root folder %q: %w", rootFolder, err)
				}
				rootID = fld.ID
				resolvedRootName = fld.Name
			} else {
				rootMeta, err := backend.GetFile(ctx, "root")
				if err != nil {
					return fmt.Errorf("resolve canonical My Drive root ID: %w", err)
				}
				rootID = rootMeta.ID
				resolvedRootName = rootMeta.Name
			}

			acct := config.Account{
				Name:           acctName,
				Email:          quota.Email,
				ClientName:     cl.Name,
				Mode:           mode,
				Access:         access,
				RootFolderID:   rootID,
				RootFolderName: resolvedRootName,
				CreatedAt:      time.Now().UTC(),
			}
			a.Config.Accounts[acctName] = acct
			if a.Config.DefaultAccount == "" {
				a.Config.DefaultAccount = acctName
			}
			if err := config.Save(a.Paths, a.Config); err != nil {
				return err
			}

			var syncedFiles int
			if !skipSync {
				fmt.Fprintln(cmd.OutOrStdout(), "Running initial metadata index sync...")
				stats, err := a.Store.SyncAccount(ctx, acct.Name, acct.RootFolderID, acct.RootFolderName, backend, true)
				if err != nil {
					return fmt.Errorf("account saved, but initial index sync failed: %w", err)
				}
				syncedFiles = stats.FilesIndexed
			}

			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"account":       acct,
					"quota":         quota,
					"indexed_files": syncedFiles,
				})
			}

			fmt.Fprintf(cmd.OutOrStdout(), "\nConnected account %q (%s)\n", acct.Name, acct.Email)
			fmt.Fprintf(cmd.OutOrStdout(), "  Mode:    %s (%s)\n", acct.Mode, acct.Access)
			fmt.Fprintf(cmd.OutOrStdout(), "  Root:    %s (id:%s)\n", acct.RootFolderName, acct.RootFolderID)
			if quota.Limit > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "  Storage: %s free / %s total\n", formatBytes(quota.Free()), formatBytes(quota.Limit))
			}
			if !skipSync {
				fmt.Fprintf(cmd.OutOrStdout(), "  Index:   %d items indexed locally\n", syncedFiles)
			}
			return nil
		},
	}
	loginCmd.Flags().StringVar(&modeRaw, "mode", string(config.ModeAgentDisk), "Scope mode: agent-disk (isolated drive.file), readonly, or full")
	loginCmd.Flags().StringVar(&accessRaw, "access", "", "Local write guard: rw or ro (default: ro for readonly mode, rw otherwise)")
	loginCmd.Flags().StringVar(&useClient, "client", "", "OAuth client alias to use (default: configured default client)")
	loginCmd.Flags().StringVar(&rootFolder, "root-folder", config.DefaultRootFolderName, "Folder name for agent-disk isolation")
	loginCmd.Flags().BoolVar(&loginNoBr, "no-browser", false, "Print login URL instead of opening the browser")
	loginCmd.Flags().BoolVar(&skipSync, "no-sync", false, "Skip initial metadata sync after login")

	// auth clients
	clientsCmd := &cobra.Command{
		Use:   "clients",
		Short: "List imported OAuth Desktop App clients",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := st.resolvePaths()
			if err != nil {
				return err
			}
			cfg, err := config.Load(paths)
			if err != nil {
				return err
			}
			names := make([]string, 0, len(cfg.Clients))
			for k := range cfg.Clients {
				names = append(names, k)
			}
			sort.Strings(names)

			entries := make([]config.ClientEntry, 0, len(names))
			for _, n := range names {
				entries = append(entries, cfg.Clients[n])
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), entries)
			}
			if len(entries) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No OAuth clients configured. Run `agentdrive auth setup`.")
				return nil
			}
			tw := newTabWriter(cmd.OutOrStdout())
			fmt.Fprintln(tw, "NAME\tDEFAULT\tPROJECT\tFILE")
			for _, e := range entries {
				def := ""
				if e.Name == cfg.DefaultClient {
					def = "*"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.Name, def, e.ProjectID, e.FilePath)
			}
			return tw.Flush()
		},
	}

	// auth doctor
	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check OAuth clients, tokens, file permissions, and local index health",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			type checkItem struct {
				Item   string `json:"item"`
				Status string `json:"status"`
				Detail string `json:"detail"`
			}
			var checks []checkItem

			checks = append(checks, checkItem{Item: "config_dir", Status: "ok", Detail: a.Paths.ConfigDir})
			checks = append(checks, checkItem{Item: "index_db", Status: "ok", Detail: a.Paths.IndexDB()})

			if len(a.Config.Clients) == 0 {
				checks = append(checks, checkItem{Item: "oauth_clients", Status: "warn", Detail: "none imported; run `agentdrive auth setup`"})
			}
			for _, cl := range a.Config.Clients {
				raw, err := os.ReadFile(cl.FilePath)
				if err != nil {
					checks = append(checks, checkItem{Item: "client:" + cl.Name, Status: "error", Detail: err.Error()})
					continue
				}
				if _, err := auth.ParseDesktopClientJSON(raw); err != nil {
					checks = append(checks, checkItem{Item: "client:" + cl.Name, Status: "error", Detail: err.Error()})
					continue
				}
				checks = append(checks, checkItem{Item: "client:" + cl.Name, Status: "ok", Detail: "valid Desktop App JSON (" + cl.ProjectID + ")"})
			}

			if len(a.Config.Accounts) == 0 {
				checks = append(checks, checkItem{Item: "accounts", Status: "warn", Detail: "none connected; run `agentdrive auth login <name>`"})
			}
			for _, name := range a.Config.SortedAccountNames() {
				acct := a.Config.Accounts[name]
				tokPath := a.Paths.TokenFile(name)
				tok, err := auth.LoadToken(tokPath)
				if err != nil {
					checks = append(checks, checkItem{Item: "account:" + name, Status: "error", Detail: "missing or unreadable token"})
					continue
				}
				if tok.RefreshToken == "" {
					checks = append(checks, checkItem{Item: "account:" + name, Status: "warn", Detail: "token has no refresh_token; re-run `agentdrive auth login " + name + "`"})
					continue
				}
				stRow, _ := a.Store.GetAccountState(name)
				syncInfo := "not synced yet"
				if stRow != nil && !stRow.LastSyncAt.IsZero() {
					syncInfo = "last sync " + stRow.LastSyncAt.Format(time.RFC3339)
				}
				checks = append(checks, checkItem{
					Item:   "account:" + name,
					Status: "ok",
					Detail: fmt.Sprintf("%s mode=%s access=%s (%s)", acct.Email, acct.Mode, acct.Access, syncInfo),
				})
			}

			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), checks)
			}
			tw := newTabWriter(cmd.OutOrStdout())
			fmt.Fprintln(tw, "CHECK\tSTATUS\tDETAIL")
			for _, c := range checks {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Item, c.Status, c.Detail)
			}
			return tw.Flush()
		},
	}

	// auth scan (used by `agentdrive tui` onboarding radar and scripts)
	var scanDir string
	scanCmd := &cobra.Command{
		Use:   "scan",
		Short: "Inspect configured OAuth clients and scan ~/Downloads for client_secret_*.json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := st.resolvePaths()
			if err != nil {
				return err
			}
			cfg, err := config.Load(paths)
			if err != nil {
				return err
			}

			names := make([]string, 0, len(cfg.Clients))
			for k := range cfg.Clients {
				names = append(names, k)
			}
			sort.Strings(names)
			clients := make([]config.ClientEntry, 0, len(names))
			for _, n := range names {
				clients = append(clients, cfg.Clients[n])
			}

			var found []auth.CandidateClientFile
			if strings.TrimSpace(scanDir) != "" {
				found = auth.FindClientSecretsInDir(scanDir)
			} else {
				found = auth.FindClientSecretsInDownloads()
			}

			type scanCandidate struct {
				Path      string    `json:"path"`
				ProjectID string    `json:"project_id"`
				ClientID  string    `json:"client_id"`
				ModTime   time.Time `json:"mod_time"`
			}
			candidates := make([]scanCandidate, 0, len(found))
			for _, c := range found {
				candidates = append(candidates, scanCandidate{
					Path:      c.Path,
					ProjectID: c.ProjectID,
					ClientID:  c.ClientID,
					ModTime:   c.ModTime,
				})
			}

			resp := map[string]any{
				"config_dir":           paths.ConfigDir,
				"default_client":       cfg.DefaultClient,
				"clients":              clients,
				"accounts_count":       len(cfg.Accounts),
				"downloads_candidates": candidates,
				"urls": map[string]string{
					"create_project":   auth.URLCreateProject,
					"enable_drive_api": auth.URLEnableDriveAPI,
					"auth_overview":    auth.URLAuthOverview,
					"auth_audience":    auth.URLAuthAudience,
					"create_client":    auth.URLCreateClient,
				},
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), resp)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Configured OAuth clients: %d (default: %s)\n", len(clients), cfg.DefaultClient)
			fmt.Fprintf(cmd.OutOrStdout(), "Connected accounts:       %d\n", len(cfg.Accounts))
			fmt.Fprintf(cmd.OutOrStdout(), "Downloads candidates:     %d\n", len(candidates))
			for _, c := range candidates {
				fmt.Fprintf(cmd.OutOrStdout(), "  - %s (project=%s)\n", c.Path, c.ProjectID)
			}
			return nil
		},
	}
	scanCmd.Flags().StringVar(&scanDir, "dir", "", "Directory to scan instead of ~/Downloads")

	authCmd.AddCommand(setupCmd, loginCmd, clientsCmd, doctorCmd, scanCmd)
	return authCmd
}

func newAccountsCmd(st *rootState) *cobra.Command {
	return &cobra.Command{
		Use:   "accounts",
		Short: "List connected Google Drive accounts and free storage quotas",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			summaries, err := a.ListAccounts()
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), summaries)
			}
			if len(summaries) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No accounts connected. Run `agentdrive auth setup` then `agentdrive auth login <name>`.")
				return nil
			}
			tw := newTabWriter(cmd.OutOrStdout())
			fmt.Fprintln(tw, "ACCOUNT\tDEF\tEMAIL\tMODE\tACCESS\tFILES\tFREE / TOTAL")
			for _, s := range summaries {
				def := ""
				if s.Default {
					def = "*"
				}
				quotaStr := "-"
				if s.QuotaLimit > 0 {
					quotaStr = fmt.Sprintf("%s / %s", formatBytes(s.QuotaFree), formatBytes(s.QuotaLimit))
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
					s.Name, def, s.Email, s.Mode, s.Access, s.IndexedFiles, quotaStr)
			}
			return tw.Flush()
		},
	}
}

func newAccountManageCmd(st *rootState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "account",
		Short: "Manage account defaults, read-only guards, or remove an account",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "set-default <account>",
		Short: "Set the default account used when no account prefix is given",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := st.resolvePaths()
			if err != nil {
				return err
			}
			cfg, err := config.Load(paths)
			if err != nil {
				return err
			}
			acct, err := cfg.ResolveAccount(args[0])
			if err != nil {
				return err
			}
			cfg.DefaultAccount = acct.Name
			if err := config.Save(paths, cfg); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Default account set to %q\n", acct.Name)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "set-access <account> <rw|ro>",
		Short: "Toggle local write guard (rw or ro) for an account",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := st.resolvePaths()
			if err != nil {
				return err
			}
			cfg, err := config.Load(paths)
			if err != nil {
				return err
			}
			acct, err := cfg.ResolveAccount(args[0])
			if err != nil {
				return err
			}
			switch strings.ToLower(args[1]) {
			case "ro":
				acct.Access = config.AccessRO
			case "rw":
				if acct.Mode == config.ModeReadOnly {
					return errors.New("cannot set rw on an account authenticated with --mode readonly")
				}
				acct.Access = config.AccessRW
			default:
				return fmt.Errorf("invalid access %q: expected rw or ro", args[1])
			}
			cfg.Accounts[acct.Name] = acct
			if err := config.Save(paths, cfg); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Account %q access set to %s\n", acct.Name, acct.Access)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "remove <account>",
		Short: "Remove a connected account and delete its local OAuth token",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := st.resolvePaths()
			if err != nil {
				return err
			}
			cfg, err := config.Load(paths)
			if err != nil {
				return err
			}
			name := args[0]
			if _, ok := cfg.Accounts[name]; !ok {
				return fmt.Errorf("account %q not found", name)
			}
			delete(cfg.Accounts, name)
			if cfg.DefaultAccount == name {
				cfg.DefaultAccount = ""
				if names := cfg.SortedAccountNames(); len(names) > 0 {
					cfg.DefaultAccount = names[0]
				}
			}
			_ = os.Remove(paths.TokenFile(name))
			if err := config.Save(paths, cfg); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed account %q\n", name)
			return nil
		},
	})

	return cmd
}
