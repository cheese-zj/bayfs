package cli

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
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
		Short: "Mount Google Drive locally on macOS over WebDAV (zero kexts, instant SQLite browsing, streaming + NVMe cache)",
		Long: `Serve one or all connected Google Drive accounts over a high-speed local WebDAV
server (127.0.0.1) backed by an in-memory + SQLite metadata index, 3-tier RAM/disk
caching, aligned byte-range streaming with read-ahead prefetching, and native macOS
Finder / Spotlight / AppleDouble compatibility.

Read-only by default to protect your Drive from accidental deletes or runaway scans.
On macOS, pass --mount-point ~/Drives/agentdrive to mount automatically via mount_webdav,
or connect in Finder with Cmd+K -> http://127.0.0.1:8787.`,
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

			mounted := false
			if mountPoint != "" {
				if runtime.GOOS != "darwin" {
					fmt.Fprintf(cmd.ErrOrStderr(), "Note: automatic --mount-point uses macOS mount_webdav; mount %s manually on %s.\n", url, runtime.GOOS)
				} else {
					if err := prepareMacMountPoint(mountPoint, logf); err != nil {
						return err
					}
					vol := strings.TrimSpace(volumeName)
					if vol == "" {
						if len(accounts) == 1 {
							vol = "AgentDrive (" + accounts[0].Name + ")"
						} else {
							vol = "AgentDrive"
						}
					}
					mountArgs := []string{"-S", "-v", vol}
					if !readWrite {
						mountArgs = append(mountArgs, "-o", "rdonly")
					}
					mountArgs = append(mountArgs, url, mountPoint)

					mountCtx, mountCancel := context.WithTimeout(ctx, 15*time.Second)
					mc := exec.CommandContext(mountCtx, "mount_webdav", mountArgs...)
					out, err := mc.CombinedOutput()
					mountCancel()
					if err != nil {
						return fmt.Errorf("mount_webdav %s -> %s failed: %w (%s)", url, mountPoint, err, strings.TrimSpace(string(out)))
					}
					mounted = true
					fmt.Fprintf(cmd.OutOrStdout(), "Mounted %q at %s (press Ctrl+C to unmount and stop)\n", vol, mountPoint)
					if openFinder {
						_ = exec.Command("open", mountPoint).Start()
					}
				}
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Finder: press Cmd+K and connect to %s (press Ctrl+C to stop)\n", url)
			}

			var serveErr error
			select {
			case err := <-errCh:
				serveErr = err
			case <-ctx.Done():
			}

			// Graceful shutdown order:
			// 1. Unmount BEFORE stopping the HTTP server or closing pending creates so
			//    macOS webdavfs can cleanly flush any final dirty writes and release locks.
			if mounted {
				fmt.Fprintf(cmd.OutOrStdout(), "\nUnmounting %s...\n", mountPoint)
				if err := unmountMacMountPoint(mountPoint); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "Warning: unmount %s: %v\n", mountPoint, err)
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
	cmd.Flags().StringVar(&mountPoint, "mount-point", "", "macOS local directory to mount automatically via mount_webdav")
	cmd.Flags().StringVar(&volumeName, "volume-name", "", "macOS Finder volume name (default \"AgentDrive\" or \"AgentDrive (<account>)\")")
	cmd.Flags().StringVar(&cacheDir, "cache-dir", "", "Persistent local disk cache directory (default ~/Library/Caches/agentdrive/mount)")
	cmd.Flags().Int64Var(&diskCacheBytes, "disk-cache-bytes", 2*1024*1024*1024, "Persistent local disk cache size in bytes (0 to disable)")
	cmd.Flags().Int64Var(&chunkBytes, "chunk-bytes", 4*1024*1024, "Aligned range chunk size for streaming large files")
	cmd.Flags().DurationVar(&refreshInterval, "refresh-interval", 60*time.Second, "Background incremental index refresh interval (0 to disable)")
	cmd.Flags().Int64Var(&maxFileBytes, "max-file-bytes", 0, "Optional maximum size per read file (0 = unlimited streaming)")
	cmd.Flags().Int64Var(&cacheBytes, "cache-bytes", 128*1024*1024, "In-memory LRU blob/chunk cache size")
	cmd.Flags().IntVar(&stormLimit, "storm-limit", 40, "Remote file downloads per 10s window before logging a search-storm warning")
	cmd.Flags().BoolVar(&blockStorms, "block-storms", false, "Reject remote reads with 429 when storm-limit is exceeded")
	cmd.Flags().BoolVar(&openFinder, "open", false, "Open the mounted directory in Finder automatically on macOS")
	for _, sub := range newMountNativeSubcmds(st) {
		cmd.AddCommand(sub)
	}
	return cmd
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

// prepareMacMountPoint creates mountPoint if missing and cleans up any dead/stale
// leftover mount from a previous hard exit.
func prepareMacMountPoint(mountPoint string, logf func(string, ...any)) error {
	mounted, healthy := inspectMountPoint(mountPoint)
	if mounted {
		if !healthy {
			logf("recovering stale mount at %s...", mountPoint)
			if err := unmountMacMountPoint(mountPoint); err != nil {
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

func unmountMacMountPoint(mountPoint string) error {
	attempts := [][]string{
		{"umount", mountPoint},
		{"diskutil", "unmount", mountPoint},
		{"diskutil", "unmount", "force", mountPoint},
		{"umount", "-f", mountPoint},
	}
	var lastErr error
	for _, argv := range attempts {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		out, err := cmd.CombinedOutput()
		cancel()
		if err == nil {
			return nil
		}
		// If already unmounted, treat as success.
		mounted, _ := inspectMountPoint(mountPoint)
		if !mounted {
			return nil
		}
		lastErr = fmt.Errorf("%s: %w (%s)", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
	return lastErr
}
