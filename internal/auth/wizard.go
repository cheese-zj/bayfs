package auth

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
)

const (
	URLCreateProject  = "https://console.cloud.google.com/projectcreate"
	URLEnableDriveAPI = "https://console.cloud.google.com/apis/library/drive.googleapis.com"
	URLAuthOverview   = "https://console.cloud.google.com/auth/overview"
	URLAuthAudience   = "https://console.cloud.google.com/auth/audience"
	URLCreateClient   = "https://console.cloud.google.com/auth/clients/create"
)

// PrintSetupGuide writes a clean, standalone BYO OAuth checklist.
func PrintSetupGuide(out io.Writer) {
	fmt.Fprintln(out, "agentdrive — One-Time Google OAuth Setup (~2 minutes)")
	fmt.Fprintln(out, "=====================================================")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Why do this once?")
	fmt.Fprintln(out, "  - One private Google Cloud OAuth client works for ALL of your Google accounts.")
	fmt.Fprintln(out, "  - No CASA audit, no shared rate limits, and no 7-day token expiry.")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Step 1: Create (or select) a free Google Cloud project")
	fmt.Fprintf(out, "  Open: %s\n", URLCreateProject)
	fmt.Fprintln(out, "  Name it e.g. 'my-agentdrive' and click Create.")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Step 2: Enable the Google Drive API")
	fmt.Fprintf(out, "  Open: %s\n", URLEnableDriveAPI)
	fmt.Fprintln(out, "  Make sure your new project is selected at the top, then click Enable.")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Step 3: Configure Google Auth Platform (Audience & Branding)")
	fmt.Fprintf(out, "  Open: %s\n", URLAuthOverview)
	fmt.Fprintln(out, "  - Click 'Get Started', enter App Name (e.g. 'My AgentDrive', avoid 'Google') and your email.")
	fmt.Fprintln(out, "  - Audience: choose 'External' (allows all your personal Gmail + Gemini accounts).")
	fmt.Fprintf(out, "  - Then open: %s\n", URLAuthAudience)
	fmt.Fprintln(out, "  - Pick one option:")
	fmt.Fprintln(out, "      Option A (fastest, 10 sec): stay in 'Testing', scroll to 'Test users',")
	fmt.Fprintln(out, "        click '+ Add users', and add each Gmail account (tokens expire every 7 days).")
	fmt.Fprintln(out, "      Option B (no expiry): open Branding, add a Home page URL, Privacy policy URL,")
	fmt.Fprintln(out, "        and matching Authorised domain -> Save -> return to Audience -> click 'Publish App'.")
	fmt.Fprintln(out, "        Do NOT click 'Prepare for Verification' or do a CASA audit.")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Step 4: Create a Desktop App OAuth Client and download JSON")
	fmt.Fprintf(out, "  Open: %s\n", URLCreateClient)
	fmt.Fprintln(out, "  - Application type: Desktop app  (do NOT pick Web application)")
	fmt.Fprintln(out, "  - Leave 'Use this client for an AI-powered agent' UNTICKED.")
	fmt.Fprintln(out, "  - Name: agentdrive-cli -> click Create -> click 'Download JSON'.")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "Step 5: Import the downloaded file")
	fmt.Fprintln(out, "  Run: agentdrive auth setup --from ~/Downloads/client_secret_....json")
	fmt.Fprintln(out, "  Then connect each account:")
	fmt.Fprintln(out, "    agentdrive auth login personal")
	fmt.Fprintln(out, "    agentdrive auth login gemini-2tb")
}

// WizardOptions configures the interactive OAuth setup wizard.
type WizardOptions struct {
	ClientName string
	FromPath   string
	NoBrowser  bool
	In         io.Reader
	Out        io.Writer
}

// RunSetupWizard guides the user step-by-step and imports their Desktop App OAuth JSON.
func RunSetupWizard(paths config.Paths, cfg *config.Config, opts WizardOptions) (config.ClientEntry, error) {
	if opts.ClientName == "" {
		opts.ClientName = "default"
	}
	if err := config.ValidateName(opts.ClientName); err != nil {
		return config.ClientEntry{}, err
	}

	// Non-interactive fast path when --from is supplied.
	if strings.TrimSpace(opts.FromPath) != "" {
		return importAndSaveClient(paths, cfg, opts.ClientName, opts.FromPath)
	}

	reader := bufio.NewReader(opts.In)
	out := opts.Out

	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "agentdrive — Guided Google OAuth Client Setup (~2 minutes)")
	fmt.Fprintln(out, "==========================================================")
	fmt.Fprintln(out, "You only need to do this ONCE. One client unlocks ALL your Google accounts.")
	fmt.Fprintln(out, "")

	// Check if user already downloaded a client_secret_*.json before running the wizard.
	if existing := FindClientSecretsInDownloads(); len(existing) > 0 {
		newest := existing[0]
		fmt.Fprintf(out, "Found an existing Desktop App OAuth file in ~/Downloads:\n  %s (project: %s, modified %s)\n",
			newest.Path, newest.ProjectID, newest.ModTime.Format(time.RFC822))
		fmt.Fprint(out, "Import this file right now? [Y/n]: ")
		ans, _ := reader.ReadString('\n')
		ans = strings.TrimSpace(strings.ToLower(ans))
		if ans == "" || ans == "y" || ans == "yes" {
			return importAndSaveClient(paths, cfg, opts.ClientName, newest.Path)
		}
		fmt.Fprintln(out, "")
	}

	steps := []struct {
		title string
		url   string
		notes []string
	}{
		{
			title: "Step 1/4: Create a free Google Cloud project",
			url:   URLCreateProject,
			notes: []string{
				"Create a project (for example, 'my-agentdrive') or use an existing one.",
			},
		},
		{
			title: "Step 2/4: Enable the Google Drive API",
			url:   URLEnableDriveAPI,
			notes: []string{
				"Verify your new project is selected in the top bar, then click 'Enable'.",
			},
		},
		{
			title: "Step 3/4: Configure Google Auth Platform (Audience & Branding)",
			url:   URLAuthOverview,
			notes: []string{
				"Click 'Get Started', enter App Name (e.g. 'My AgentDrive', avoid 'Google') and your email.",
				"Select Audience = 'External' so any of your Gmail / Gemini accounts can sign in.",
				"Then open Audience (" + URLAuthAudience + ") and choose one option:",
				"  Fastest: stay in 'Testing' -> Test users -> '+ Add users' -> add your Gmail(s) (7-day token expiry).",
				"  No expiry: fill Home page + Privacy policy URL + Authorised domain on Branding -> Save -> click 'Publish App'.",
				"Do NOT click 'Prepare for Verification' or request a CASA audit.",
			},
		},
		{
			title: "Step 4/4: Create a 'Desktop app' OAuth Client and click 'Download JSON'",
			url:   URLCreateClient,
			notes: []string{
				"Application type MUST be 'Desktop app' (not Web application).",
				"Leave 'Use this client for an AI-powered agent' UNTICKED.",
				"Click Create, then click 'Download JSON' (saves client_secret_*.json to ~/Downloads).",
			},
		},
	}

	for _, st := range steps {
		fmt.Fprintln(out, st.title)
		fmt.Fprintf(out, "  URL: %s\n", st.url)
		for _, n := range st.notes {
			fmt.Fprintf(out, "  - %s\n", n)
		}
		if !opts.NoBrowser && CanOpenBrowser() {
			fmt.Fprint(out, "Press Enter to open this page in your browser (or type 's' to skip opening): ")
			ans, _ := reader.ReadString('\n')
			if strings.TrimSpace(strings.ToLower(ans)) != "s" {
				_ = OpenBrowser(st.url)
			}
		} else {
			fmt.Fprint(out, "Press Enter when done: ")
			_, _ = reader.ReadString('\n')
		}
		fmt.Fprintln(out, "")
	}

	// Auto-detect downloaded JSON or let user drop/paste a path.
	for {
		candidates := FindClientSecretsInDownloads()
		if len(candidates) > 0 {
			newest := candidates[0]
			fmt.Fprintf(out, "Detected OAuth client JSON in ~/Downloads:\n  %s (project: %s)\n",
				newest.Path, newest.ProjectID)
			fmt.Fprint(out, "Press Enter to import it, or paste a different file path: ")
			line, err := reader.ReadString('\n')
			if err != nil && len(line) == 0 {
				return config.ClientEntry{}, fmt.Errorf("input cancelled: %w", err)
			}
			chosen := strings.TrimSpace(line)
			if chosen == "" {
				chosen = newest.Path
			}
			entry, err := importAndSaveClient(paths, cfg, opts.ClientName, chosen)
			if err != nil {
				fmt.Fprintf(out, "Error: %v\nPlease try again.\n\n", err)
				continue
			}
			return entry, nil
		}

		fmt.Fprint(out, "Paste or drag-and-drop your client_secret_*.json path (or press Enter to re-scan ~/Downloads): ")
		line, err := reader.ReadString('\n')
		if err != nil && len(line) == 0 {
			return config.ClientEntry{}, fmt.Errorf("input cancelled: %w", err)
		}
		chosen := strings.TrimSpace(line)
		if chosen == "" {
			continue
		}
		entry, err := importAndSaveClient(paths, cfg, opts.ClientName, chosen)
		if err != nil {
			fmt.Fprintf(out, "Error: %v\nPlease try again.\n\n", err)
			continue
		}
		return entry, nil
	}
}

func importAndSaveClient(paths config.Paths, cfg *config.Config, name, sourcePath string) (config.ClientEntry, error) {
	entry, err := ImportClientJSON(paths, name, sourcePath)
	if err != nil {
		return config.ClientEntry{}, err
	}
	cfg.Clients[name] = entry
	if cfg.DefaultClient == "" {
		cfg.DefaultClient = name
	}
	if err := config.Save(paths, cfg); err != nil {
		return config.ClientEntry{}, err
	}
	return entry, nil
}
