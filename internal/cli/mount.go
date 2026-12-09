package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/cheese-zj/agentdrive/internal/mount"
	"github.com/spf13/cobra"
)

func newMountCmd(st *rootState) *cobra.Command {
	var (
		allAccounts     bool
		nativeFP        bool
		reinstallApp    bool
		removeOnExit    bool
		addr            string
		readWrite       bool
		mountPoint      string
		volumeName      string
		cacheDir        string
		diskCacheBytes  int64
		chunkBytes      int64
		refreshInterval time.Duration
		maxFileBytes    int64
		cacheBytes      int64
		stormLimit      int
		blockStorms     bool
		openFinder      bool
	)

	cmd := &cobra.Command{
		Use:   "mount [account]",
		Short: "Mount Google Drive locally over WebDAV (macOS & Linux, zero kexts, instant SQLite browsing)",
		Long: `Serve one or all connected Google Drive accounts over a high-speed local WebDAV
server (127.0.0.1) backed by an in-memory + SQLite metadata index, 3-tier RAM/disk
caching, and aligned byte-range streaming with read-ahead prefetching.

Read-only by default to protect your Drive from accidental deletes or runaway scans.
On macOS, pass --native for Finder File Provider or --mount-point for mount_webdav.
On Linux, pass --mount-point or mount directly via GVfs (gio mount dav://127.0.0.1:8787) or davfs2.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := st.openApp()
			if err != nil {
				return err
			}
			defer a.Close()

			acctName := ""
			if len(args) == 1 {
				acctName = args[0]
			}

			if mountPoint != "" {
				mountPoint = expandTilde(mountPoint)
				if abs, err := filepath.Abs(mountPoint); err == nil {
					mountPoint = abs
				}
			}
			if cacheDir != "" {
				cacheDir = expandTilde(cacheDir)
			}

			diskCap := diskCacheBytes
			if diskCap <= 0 {
				diskCap = -1 // explicitly disabled
				cacheDir = ""
			}

			ctx, stop := signal.NotifyContext(runContext(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()

			logf := func(format string, v ...any) {
				fmt.Fprintf(cmd.ErrOrStderr(), "[mount] "+format+"\n", v...)
			}

			dfs, accounts, err := a.BuildMountFS(ctx, acctName, allAccounts, mount.Options{
				ReadOnly:          !readWrite,
				MaxFileBytes:      maxFileBytes,
				CacheMaxBytes:     cacheBytes,
				CacheDir:          cacheDir,
				DiskCacheMaxBytes: diskCap,
				ChunkSize:         chunkBytes,
				StormLimit:        stormLimit,
				BlockStorms:       blockStorms,
				Logf:              logf,
			})
			if err != nil {
				return err
			}
			defer dfs.Close()

			if nativeFP {
				return runNativeFileProviderMount(ctx, cmd, a.Paths, dfs, accounts, nativeMountOptions{
					Addr:            addr,
					ReadWrite:       readWrite,
					VolumeName:      volumeName,
					RefreshInterval: refreshInterval,
					OpenFinder:      openFinder,
					ReinstallApp:    reinstallApp,
					RemoveOnExit:    removeOnExit,
				}, logf)
			}

			listener, err := net.Listen("tcp", addr)
			if err != nil {
				return fmt.Errorf("listen %s: %w", addr, err)
			}
			defer listener.Close()

			url := "http://" + listener.Addr().String()
			srv := &http.Server{
				Handler:           mount.NewHandler(dfs),
				ReadHeaderTimeout: 15 * time.Second,
				IdleTimeout:       120 * time.Second,
				MaxHeaderBytes:    1 << 20,
			}

			// Background incremental metadata sync reusing the mount's pooled Drive backends.
			// Fires an immediate non-blocking refresh on startup so existing indexes pick up
			// remote changes without slowing down mount startup, then polls on refreshInterval.
			if refreshInterval > 0 {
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
							logf("synced %d remote change(s)", changed)
						}
						return true
					}

					// Brief delay so initial mount_webdav handshake has uncontended priority.
					initTimer := time.NewTimer(500 * time.Millisecond)
					select {
					case <-ctx.Done():
						initTimer.Stop()
						return
					case <-initTimer.C:
						syncOnce()
					}

					wait := refreshInterval
					maxBackoff := 5 * time.Minute
					if maxBackoff < refreshInterval {
						maxBackoff = refreshInterval
					}
					for {
						timer := time.NewTimer(wait)
						select {
						case <-ctx.Done():
							timer.Stop()
							return
						case <-timer.C:
							if syncOnce() {
								wait = refreshInterval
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

			errCh := make(chan error, 1)
			go func() {
				if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
					errCh <- err
				}
				close(errCh)
			}()

			modeLabel := "read-only"
			if readWrite {
				modeLabel = "read-write"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "agentdrive mount serving %d account(s) (%s) at %s\n", len(accounts), modeLabel, url)

			accountLabel := ""
			if len(accounts) == 1 {
				accountLabel = accounts[0].Name
			}
			mounted, mountedLabel, unmountFn, err := mountWebDAVBackend(ctx, webdavMountSpec{
				URL:          url,
				MountPoint:   mountPoint,
				VolumeName:   volumeName,
				AccountLabel: accountLabel,
				ReadWrite:    readWrite,
				OpenManager:  openFinder,
				Out:          cmd.OutOrStdout(),
				ErrOut:       cmd.ErrOrStderr(),
				Logf:         logf,
			})
			if err != nil {
				return err
			}

			var serveErr error
			select {
			case err := <-errCh:
				serveErr = err
			case <-ctx.Done():
			}

			// Graceful shutdown order:
			// 1. Unmount BEFORE stopping the HTTP server or closing pending creates so
			//    the OS WebDAV client can flush any dirty writes and release locks.
			if mounted && unmountFn != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "\nUnmounting %s...\n", mountedLabel)
				if err := unmountFn(); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "Warning: unmount %s: %v\n", mountedLabel, err)
				}
			}

			// 2. Shut down HTTP server cleanly so no new WebDAV requests can enter.
			shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			shutErr := srv.Shutdown(shutCtx)
			cancel()

			// 3. Close DriveFS (flushes any remaining 0-byte pending creates, stops prefetches,
			//    and closes disk-cache workers cleanly while OAuth token source remains valid).
			_ = dfs.Close()

			if serveErr != nil {
				return serveErr
			}
			return shutErr
		},
	}

	cmd.Flags().BoolVar(&allAccounts, "all", false, "Mount all connected accounts as top-level subfolders (or domains with --native)")
	cmd.Flags().BoolVar(&nativeFP, "native", false, "Mount via macOS File Provider directly in Finder Locations (~/Library/CloudStorage, no 127.0.0.1 wrapper)")
	cmd.Flags().BoolVar(&reinstallApp, "reinstall-app", false, "Force rebuilding and re-registering ~/Applications/AgentDrive.app (with --native)")
	cmd.Flags().BoolVar(&removeOnExit, "remove-on-exit", false, "Unregister File Provider domain(s) on exit (with --native; default false preserves macOS enable state)")
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8787", "Loopback bind address (default 127.0.0.1:8789 with --native)")
	cmd.Flags().BoolVar(&readWrite, "read-write", false, "Allow writes through the mount (default read-only)")
	cmd.Flags().StringVar(&mountPoint, "mount-point", "", "Local directory to mount automatically (macOS mount_webdav; Linux davfs2/GVfs)")
	cmd.Flags().StringVar(&volumeName, "volume-name", "", "macOS Finder volume name (default \"AgentDrive\" or \"AgentDrive (<account>)\")")
	cmd.Flags().StringVar(&cacheDir, "cache-dir", "", "Persistent local disk cache directory (default ~/.cache/agentdrive/mount on Linux, ~/Library/Caches/agentdrive/mount on macOS)")
	cmd.Flags().Int64Var(&diskCacheBytes, "disk-cache-bytes", 2*1024*1024*1024, "Persistent local disk cache size in bytes (0 to disable)")
	cmd.Flags().Int64Var(&chunkBytes, "chunk-bytes", 4*1024*1024, "Aligned range chunk size for streaming large files")
	cmd.Flags().DurationVar(&refreshInterval, "refresh-interval", 60*time.Second, "Background incremental index refresh interval (0 to disable)")
	cmd.Flags().Int64Var(&maxFileBytes, "max-file-bytes", 0, "Optional maximum size per read file (0 = unlimited streaming)")
	cmd.Flags().Int64Var(&cacheBytes, "cache-bytes", 128*1024*1024, "In-memory LRU blob/chunk cache size")
	cmd.Flags().IntVar(&stormLimit, "storm-limit", 40, "Remote file downloads per 10s window before logging a search-storm warning")
	cmd.Flags().BoolVar(&blockStorms, "block-storms", false, "Reject remote reads with 429 when storm-limit is exceeded")
	cmd.Flags().BoolVar(&openFinder, "open", false, "Open the mounted directory or URL in Finder (macOS) or file manager (Linux)")
	cmd.AddCommand(newMountStatusCmd(st))
	for _, sub := range newMountNativeSubcmds(st) {
		cmd.AddCommand(sub)
	}
	return cmd
}

// WebDAVMountInfo describes one detected active WebDAV mount.
type WebDAVMountInfo struct {
	MountPoint string `json:"mount_point"`
	Source     string `json:"source"`
	FSType     string `json:"fs_type"`
}

// NativeDomainStatus describes one registered macOS File Provider domain.
type NativeDomainStatus struct {
	ID             string `json:"id"`
	DisplayName    string `json:"display_name"`
	UserEnabled    bool   `json:"user_enabled"`
	IsDisconnected bool   `json:"is_disconnected"`
	URL            string `json:"url"`
}

// NativeFileProviderStatus summarises macOS File Provider support, installation, and domains.
type NativeFileProviderStatus struct {
	Supported       bool                 `json:"supported"`
	Installed       bool                 `json:"installed"`
	AppPath         string               `json:"app_path,omitempty"`
	CloudStorageDir string               `json:"cloud_storage_dir,omitempty"`
	Domains         []NativeDomainStatus `json:"domains"`
	Error           string               `json:"error,omitempty"`
}

// MountStatusReport summarises active WebDAV mounts and native File Provider state.
type MountStatusReport struct {
	OS                 string                   `json:"os"`
	WebDAVMounts       []WebDAVMountInfo        `json:"webdav_mounts"`
	NativeFileProvider NativeFileProviderStatus `json:"native_file_provider"`
}

func newMountStatusCmd(st *rootState) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Inspect active agentdrive WebDAV mounts and macOS File Provider status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := runContext(cmd)
			mounts := listActiveWebDAVMounts(ctx)
			if mounts == nil {
				mounts = []WebDAVMountInfo{}
			}
			nativeStatus, nativeErr := queryNativeFileProviderStatus(ctx)
			if nativeStatus.Domains == nil {
				nativeStatus.Domains = []NativeDomainStatus{}
			}
			if nativeErr != nil && nativeStatus.Error == "" {
				nativeStatus.Error = nativeErr.Error()
			}

			rep := MountStatusReport{
				OS:                 runtime.GOOS,
				WebDAVMounts:       mounts,
				NativeFileProvider: nativeStatus,
			}
			if st.jsonOut {
				return st.printJSON(cmd.OutOrStdout(), rep)
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Mount Status (%s)\n", rep.OS)
			fmt.Fprintln(out, "==============================")
			if len(rep.WebDAVMounts) == 0 {
				fmt.Fprintln(out, "WebDAV Mounts: none active")
			} else {
				fmt.Fprintf(out, "WebDAV Mounts (%d active):\n", len(rep.WebDAVMounts))
				tw := newTabWriter(out)
				fmt.Fprintln(tw, "MOUNT POINT\tSOURCE\tTYPE")
				for _, m := range rep.WebDAVMounts {
					fmt.Fprintf(tw, "%s\t%s\t%s\n", m.MountPoint, m.Source, m.FSType)
				}
				_ = tw.Flush()
			}

			fmt.Fprintln(out, "")
			if !rep.NativeFileProvider.Supported {
				fmt.Fprintln(out, "Native File Provider: not supported on this OS")
				return nil
			}
			fmt.Fprintln(out, "macOS File Provider:")
			installedLabel := "no"
			if rep.NativeFileProvider.Installed {
				installedLabel = "yes"
			}
			fmt.Fprintf(out, "  Installed:     %s (%s)\n", installedLabel, rep.NativeFileProvider.AppPath)
			if rep.NativeFileProvider.CloudStorageDir != "" {
				fmt.Fprintf(out, "  CloudStorage:  %s\n", rep.NativeFileProvider.CloudStorageDir)
			}
			if rep.NativeFileProvider.Error != "" {
				fmt.Fprintf(out, "  Warning:       %s\n", rep.NativeFileProvider.Error)
			}
			if len(rep.NativeFileProvider.Domains) == 0 {
				fmt.Fprintln(out, "  Domains:       0 registered")
				return nil
			}
			fmt.Fprintf(out, "  Domains (%d registered):\n", len(rep.NativeFileProvider.Domains))
			tw := newTabWriter(out)
			fmt.Fprintln(tw, "  DOMAIN\tDISPLAY\tENABLED\tPATH")
			for _, d := range rep.NativeFileProvider.Domains {
				fmt.Fprintf(tw, "  %s\t%s\t%v\t%s\n", d.ID, d.DisplayName, d.UserEnabled, d.URL)
			}
			return tw.Flush()
		},
	}
}

func expandTilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

type webdavMountSpec struct {
	URL          string
	MountPoint   string
	VolumeName   string
	AccountLabel string
	ReadWrite    bool
	OpenManager  bool
	Out          io.Writer
	ErrOut       io.Writer
	Logf         func(string, ...any)
}

func probeDirHealth(dir string, timeout time.Duration) bool {
	ch := make(chan error, 1)
	go func() {
		_, err := os.ReadDir(dir)
		ch <- err
	}()
	select {
	case err := <-ch:
		return err == nil
	case <-time.After(timeout):
		return false
	}
}

// prepareMountPoint creates mountPoint if missing and cleans up any dead/stale
// leftover mount from a previous hard exit.
func prepareMountPoint(mountPoint string, unmountFn func(string) error, logf func(string, ...any)) error {
	mounted, healthy := inspectMountPoint(mountPoint)
	if mounted {
		if !healthy {
			logf("recovering stale mount at %s...", mountPoint)
			if err := unmountFn(mountPoint); err != nil {
				return fmt.Errorf("stale mount exists at %s and could not be unmounted: %w", mountPoint, err)
			}
		} else {
			return fmt.Errorf("directory %s is already mounted; unmount it first (`umount %q`) or choose another --mount-point", mountPoint, mountPoint)
		}
	}
	if err := os.MkdirAll(mountPoint, 0o755); err != nil {
		return fmt.Errorf("create mount point %s: %w", mountPoint, err)
	}
	return nil
}
