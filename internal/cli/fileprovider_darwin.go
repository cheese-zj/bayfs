//go:build darwin

package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/mount"
	"github.com/cheese-zj/agentdrive/macos/fileprovider"
	"github.com/spf13/cobra"
)

const (
	defaultNativeFPAddr = "127.0.0.1:8789"
	fpExtBundleID       = "dev.agentdrive.app.fileprovider"
	lsRegisterPath      = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
)

type nativeDomainInfo struct {
	ID             string `json:"id"`
	DisplayName    string `json:"display_name"`
	UserEnabled    bool   `json:"user_enabled"`
	IsDisconnected bool   `json:"is_disconnected"`
	URL            string `json:"url"`
}

type nativeHostResult struct {
	OK      bool               `json:"ok"`
	Error   string             `json:"error"`
	Domain  *nativeDomainInfo  `json:"domain"`
	Domains []nativeDomainInfo `json:"domains"`
}

type nativeMountOptions struct {
	Addr            string
	ReadWrite       bool
	VolumeName      string
	RefreshInterval time.Duration
	OpenFinder      bool
	ReinstallApp    bool
	RemoveOnExit    bool
}

func nativeAppBundlePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, "Applications", "AgentDrive.app"), nil
}

func nativeHostExecutable(appPath string) string {
	return filepath.Join(appPath, "Contents", "MacOS", "AgentDrive")
}

func nativeExtBundlePath(appPath string) string {
	return filepath.Join(appPath, "Contents", "PlugIns", "AgentDriveFileProvider.appex")
}

func ensureFPBridgeToken(paths config.Paths) (string, error) {
	if err := paths.EnsureDirs(); err != nil {
		return "", err
	}
	tokPath := paths.FileProviderTokenFile()
	if raw, err := os.ReadFile(tokPath); err == nil {
		if tok := strings.TrimSpace(string(raw)); len(tok) >= 32 {
			return tok, nil
		}
	}
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate bridge token: %w", err)
	}
	tok := hex.EncodeToString(buf[:])
	if err := os.WriteFile(tokPath, []byte(tok+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("write bridge token %s: %w", tokPath, err)
	}
	return tok, nil
}

func ensureNativeAppInstalled(endpoint, token string, forceRebuild bool, logf func(string, ...any)) (string, error) {
	appPath, err := nativeAppBundlePath()
	if err != nil {
		return "", err
	}
	bridgeBytes, err := json.MarshalIndent(map[string]string{
		"endpoint": endpoint,
		"token":    token,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	bridgeBytes = append(bridgeBytes, '\n')

	h := sha256.New()
	h.Write([]byte(fileprovider.HostAppSwift))
	h.Write([]byte(fileprovider.ExtensionSwift))
	h.Write([]byte(fileprovider.AppInfoPlist))
	h.Write([]byte(fileprovider.ExtInfoPlist))
	h.Write([]byte(fileprovider.EntitlementsPlist))
	h.Write(bridgeBytes)
	wantHash := hex.EncodeToString(h.Sum(nil))

	stampPath := filepath.Join(appPath, "Contents", "Resources", "build.sha256")
	hostBin := nativeHostExecutable(appPath)
	extPath := nativeExtBundlePath(appPath)

	if !forceRebuild {
		if raw, err := os.ReadFile(stampPath); err == nil && strings.TrimSpace(string(raw)) == wantHash {
			if _, err := os.Stat(hostBin); err == nil {
				if _, err := os.Stat(extPath); err == nil {
					_ = registerNativePlugin(appPath)
					return appPath, nil
				}
			}
		}
	}

	if _, err := exec.LookPath("swiftc"); err != nil {
		return "", errors.New("swiftc not found; install Xcode Command Line Tools (`xcode-select --install`) to build the native macOS File Provider")
	}

	logf("building native macOS File Provider app at %s...", appPath)

	appsDir := filepath.Dir(appPath)
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", appsDir, err)
	}

	srcDir, err := os.MkdirTemp("", "agentdrive-fp-src-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(srcDir)

	hostSrc := filepath.Join(srcDir, "HostApp.swift")
	extSrc := filepath.Join(srcDir, "Extension.swift")
	entFile := filepath.Join(srcDir, "Entitlements.plist")
	if err := os.WriteFile(hostSrc, []byte(fileprovider.HostAppSwift), 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(extSrc, []byte(fileprovider.ExtensionSwift), 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(entFile, []byte(fileprovider.EntitlementsPlist), 0o600); err != nil {
		return "", err
	}

	stageApp := filepath.Join(appsDir, fmt.Sprintf(".AgentDrive.app.tmp-%d", os.Getpid()))
	_ = os.RemoveAll(stageApp)
	defer os.RemoveAll(stageApp)

	stageAppMacOS := filepath.Join(stageApp, "Contents", "MacOS")
	stageAppRes := filepath.Join(stageApp, "Contents", "Resources")
	stageExt := nativeExtBundlePath(stageApp)
	stageExtMacOS := filepath.Join(stageExt, "Contents", "MacOS")
	stageExtRes := filepath.Join(stageExt, "Contents", "Resources")

	for _, dir := range []string{stageAppMacOS, stageAppRes, stageExtMacOS, stageExtRes} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}

	if err := os.WriteFile(filepath.Join(stageApp, "Contents", "Info.plist"), []byte(fileprovider.AppInfoPlist), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stageExt, "Contents", "Info.plist"), []byte(fileprovider.ExtInfoPlist), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stageExtRes, "bridge.json"), bridgeBytes, 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stageAppRes, "build.sha256"), []byte(wantHash+"\n"), 0o644); err != nil {
		return "", err
	}

	// Compile host app binary.
	if out, err := exec.Command("swiftc", "-O", hostSrc, "-o", filepath.Join(stageAppMacOS, "AgentDrive")).CombinedOutput(); err != nil {
		return "", fmt.Errorf("compile AgentDrive host app: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	// Compile File Provider appex binary.
	extArgs := []string{
		"-O",
		"-module-name", "AgentDriveFileProvider",
		"-application-extension",
		"-Xlinker", "-e", "-Xlinker", "_NSExtensionMain",
		"-framework", "FileProvider",
		"-framework", "UniformTypeIdentifiers",
		"-framework", "Foundation",
		extSrc,
		"-o", filepath.Join(stageExtMacOS, "AgentDriveFileProvider"),
	}
	if out, err := exec.Command("swiftc", extArgs...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("compile AgentDriveFileProvider extension: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	// Ad-hoc sign inside-out with App Sandbox + localhost network client entitlements.
	if out, err := exec.Command("codesign", "--force", "--sign", "-", "--entitlements", entFile, stageExt).CombinedOutput(); err != nil {
		return "", fmt.Errorf("codesign extension: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("codesign", "--force", "--sign", "-", "--entitlements", entFile, stageApp).CombinedOutput(); err != nil {
		return "", fmt.Errorf("codesign app: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	// Replace existing bundle cleanly.
	backupApp := appPath + ".prev"
	_ = os.RemoveAll(backupApp)
	hadOld := false
	if _, err := os.Stat(appPath); err == nil {
		if err := os.Rename(appPath, backupApp); err != nil {
			return "", fmt.Errorf("replace existing %s: %w", appPath, err)
		}
		hadOld = true
	}
	if err := os.Rename(stageApp, appPath); err != nil {
		if hadOld {
			_ = os.Rename(backupApp, appPath)
		}
		return "", fmt.Errorf("install %s: %w", appPath, err)
	}
	if hadOld {
		_ = os.RemoveAll(backupApp)
	}

	if err := registerNativePlugin(appPath); err != nil {
		return "", err
	}
	return appPath, nil
}

func registerNativePlugin(appPath string) error {
	if _, err := os.Stat(lsRegisterPath); err == nil {
		if out, err := exec.Command(lsRegisterPath, "-f", appPath).CombinedOutput(); err != nil {
			return fmt.Errorf("lsregister %s: %w (%s)", appPath, err, strings.TrimSpace(string(out)))
		}
	}
	extPath := nativeExtBundlePath(appPath)
	// LaunchServices/pkd indexes newly installed bundles asynchronously; retry briefly
	// until pluginkit confirms the extension is visible before returning.
	var lastErr error
	for attempt := 0; attempt < 15; attempt++ {
		if attempt > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		if out, err := exec.Command("pluginkit", "-a", extPath).CombinedOutput(); err != nil {
			lastErr = fmt.Errorf("pluginkit add %s: %w (%s)", extPath, err, strings.TrimSpace(string(out)))
			continue
		}
		checkOut, _ := exec.Command("pluginkit", "-m", "-i", fpExtBundleID).CombinedOutput()
		if strings.Contains(string(checkOut), fpExtBundleID) {
			_, _ = exec.Command("pluginkit", "-e", "use", "-i", fpExtBundleID).CombinedOutput()
			return nil
		}
		if _, err := os.Stat(lsRegisterPath); err == nil {
			_, _ = exec.Command(lsRegisterPath, "-f", appPath).CombinedOutput()
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("pluginkit did not recognise %s after registration", fpExtBundleID)
}

func runNativeHost(ctx context.Context, appPath string, args ...string) (*nativeHostResult, error) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, nativeHostExecutable(appPath), args...)
	out, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(out))

	var res nativeHostResult
	if trimmed != "" {
		// Parse the last JSON line in case macOS logged a notice before stdout.
		lines := strings.Split(trimmed, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			if err := json.Unmarshal([]byte(strings.TrimSpace(lines[i])), &res); err == nil {
				break
			}
		}
	}
	if err != nil {
		if res.Error != "" {
			return &res, fmt.Errorf("%s", res.Error)
		}
		return nil, fmt.Errorf("AgentDrive %s failed: %w (%s)", strings.Join(args, " "), err, trimmed)
	}
	if !res.OK && res.Error != "" {
		return &res, fmt.Errorf("%s", res.Error)
	}
	return &res, nil
}

func runNativeFileProviderMount(
	ctx context.Context,
	cmd *cobra.Command,
	paths config.Paths,
	dfs *mount.DriveFS,
	accounts []config.Account,
	opts nativeMountOptions,
	logf func(string, ...any),
) error {
	addr := strings.TrimSpace(opts.Addr)
	if addr == "" || addr == "127.0.0.1:8787" && !cmd.Flags().Changed("addr") {
		addr = defaultNativeFPAddr
	}

	token, err := ensureFPBridgeToken(paths)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	defer listener.Close()

	endpoint := "http://" + listener.Addr().String()
	appPath, err := ensureNativeAppInstalled(endpoint, token, opts.ReinstallApp, logf)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Handler:           mount.NewFileProviderHandler(dfs, token),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	modeLabel := "read-only"
	if opts.ReadWrite {
		modeLabel = "read-write"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "agentdrive native File Provider serving %d account(s) (%s) via %s\n", len(accounts), modeLabel, endpoint)

	var registeredDomains []nativeDomainInfo
	var needsEnable []nativeDomainInfo
	for _, acct := range accounts {
		display := acct.Name
		if len(accounts) == 1 && strings.TrimSpace(opts.VolumeName) != "" {
			display = strings.TrimSpace(opts.VolumeName)
		}
		res, err := runNativeHost(ctx, appPath, "--add", acct.Name, display)
		if err != nil {
			return fmt.Errorf("register File Provider domain %q: %w", acct.Name, err)
		}
		if res.Domain != nil {
			registeredDomains = append(registeredDomains, *res.Domain)
			if !res.Domain.UserEnabled {
				needsEnable = append(needsEnable, *res.Domain)
			}
			state := "active"
			if !res.Domain.UserEnabled {
				state = "awaiting one-time macOS enable"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "  Domain %q -> %s (%s)\n", res.Domain.DisplayName, res.Domain.URL, state)
		}
	}

	// Signal Finder so already-enabled domains reconcile immediately on startup.
	_, _ = runNativeHost(ctx, appPath, "--signal", "--all")

	if len(needsEnable) > 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "\nOne-time macOS step: open System Settings -> General -> Login Items & Extensions -> File Providers and toggle AgentDrive ON.")
	} else if opts.OpenFinder && len(registeredDomains) > 0 && registeredDomains[0].URL != "" {
		_ = exec.Command("open", registeredDomains[0].URL).Start()
	}

	// Background incremental Drive sync + Finder working-set signal.
	if opts.RefreshInterval > 0 {
		go func() {
			syncOnce := func() bool {
				syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
				defer cancel()
				changed, err := dfs.SyncAll(syncCtx)
				if err != nil {
					if ctx.Err() == nil {
						logf("background sync warning: %v", err)
					}
					return false
				}
				if changed > 0 {
					logf("synced %d remote change(s); signalling Finder", changed)
					_, _ = runNativeHost(syncCtx, appPath, "--signal", "--all")
				}
				return true
			}

			initTimer := time.NewTimer(1 * time.Second)
			select {
			case <-ctx.Done():
				initTimer.Stop()
				return
			case <-initTimer.C:
				syncOnce()
			}

			wait := opts.RefreshInterval
			maxBackoff := 5 * time.Minute
			if maxBackoff < opts.RefreshInterval {
				maxBackoff = opts.RefreshInterval
			}
			for {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
					if syncOnce() {
						wait = opts.RefreshInterval
					} else {
						wait *= 2
						if wait > maxBackoff {
							wait = maxBackoff
						}
					}
				}
			}
		}()
	}

	fmt.Fprintln(cmd.OutOrStdout(), "Press Ctrl+C to stop the File Provider bridge.")

	var serveErr error
	select {
	case err := <-errCh:
		serveErr = err
	case <-ctx.Done():
	}

	if opts.RemoveOnExit {
		fmt.Fprintln(cmd.OutOrStdout(), "\nRemoving registered File Provider domain(s)...")
		for _, acct := range accounts {
			if _, err := runNativeHost(context.Background(), appPath, "--remove", acct.Name); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: remove domain %q: %v\n", acct.Name, err)
			}
		}
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	shutErr := srv.Shutdown(shutCtx)
	cancel()
	_ = dfs.Close()

	if serveErr != nil {
		return serveErr
	}
	return shutErr
}

func nativeCloudStorageDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "CloudStorage")
}

func isNativeFileProviderInstalled() bool {
	appPath, err := nativeAppBundlePath()
	if err != nil {
		return false
	}
	_, err = os.Stat(nativeHostExecutable(appPath))
	return err == nil
}

func queryNativeFileProviderStatus(ctx context.Context) (NativeFileProviderStatus, error) {
	status := NativeFileProviderStatus{
		Supported:       true,
		Installed:       false,
		CloudStorageDir: nativeCloudStorageDir(),
		Domains:         []NativeDomainStatus{},
	}
	appPath, err := nativeAppBundlePath()
	if err != nil {
		return status, err
	}
	status.AppPath = appPath
	if _, err := os.Stat(nativeHostExecutable(appPath)); err != nil {
		return status, nil
	}
	status.Installed = true

	res, err := runNativeHost(ctx, appPath, "--list")
	if err != nil {
		return status, err
	}
	for _, d := range res.Domains {
		status.Domains = append(status.Domains, NativeDomainStatus{
			ID:             d.ID,
			DisplayName:    d.DisplayName,
			UserEnabled:    d.UserEnabled,
			IsDisconnected: d.IsDisconnected,
			URL:            d.URL,
		})
	}
	return status, nil
}

func newMountNativeSubcmds(st *rootState) []*cobra.Command {
	statusCmd := &cobra.Command{
		Use:   "native-status",
		Short: "List registered macOS File Provider domains and their CloudStorage paths",
		RunE: func(cmd *cobra.Command, _ []string) error {
			status, err := queryNativeFileProviderStatus(runContext(cmd))
			if err != nil {
				return err
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), status)
			}
			if !status.Installed {
				fmt.Fprintln(cmd.OutOrStdout(), "AgentDrive.app is not installed yet. Run `agentdrive mount --native` first.")
				return nil
			}
			if len(status.Domains) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No File Provider domains registered.")
				return nil
			}
			tw := newTabWriter(cmd.OutOrStdout())
			fmt.Fprintln(tw, "DOMAIN\tDISPLAY\tENABLED\tPATH")
			for _, d := range status.Domains {
				fmt.Fprintf(tw, "%s\t%s\t%v\t%s\n", d.ID, d.DisplayName, d.UserEnabled, d.URL)
			}
			return tw.Flush()
		},
	}

	var removeAll bool
	removeCmd := &cobra.Command{
		Use:   "native-remove [account]",
		Short: "Unregister one or all macOS File Provider domains from Finder",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			appPath, err := nativeAppBundlePath()
			if err != nil {
				return err
			}
			if _, err := os.Stat(nativeHostExecutable(appPath)); err != nil {
				return fmt.Errorf("AgentDrive.app not installed at %s", appPath)
			}
			var targets []string
			if removeAll {
				res, err := runNativeHost(runContext(cmd), appPath, "--list")
				if err != nil {
					return err
				}
				for _, d := range res.Domains {
					targets = append(targets, d.ID)
				}
			} else if len(args) == 1 {
				targets = []string{args[0]}
			} else {
				return errors.New("specify an account name or pass --all")
			}
			removed := make([]string, 0, len(targets))
			for _, id := range targets {
				if _, err := runNativeHost(runContext(cmd), appPath, "--remove", id); err != nil {
					return fmt.Errorf("remove domain %q: %w", id, err)
				}
				removed = append(removed, id)
				if !st.jsonOut {
					fmt.Fprintf(cmd.OutOrStdout(), "Removed File Provider domain %q\n", id)
				}
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), map[string]any{
					"removed":  removed,
					"app_path": appPath,
				})
			}
			return nil
		},
	}
	removeCmd.Flags().BoolVar(&removeAll, "all", false, "Remove all registered AgentDrive File Provider domains")

	return []*cobra.Command{statusCmd, removeCmd}
}
