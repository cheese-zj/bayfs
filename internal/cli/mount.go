package cli

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/jameszhao/agentdrive/internal/mount"
	"github.com/spf13/cobra"
)

func newMountCmd(st *rootState) *cobra.Command {
	var (
		allAccounts     bool
		addr            string
		readWrite       bool
		mountPoint      string
		refreshInterval time.Duration
		maxFileBytes    int64
		cacheBytes      int64
		stormLimit      int
		blockStorms     bool
	)

	cmd := &cobra.Command{
		Use:   "mount [account]",
		Short: "Mount Google Drive locally over WebDAV (zero kernel extensions, SQLite browsing, macOS junk filter)",
		Long: `Serve one or all connected Google Drive accounts over a local WebDAV loopback
server (127.0.0.1) backed by SQLite metadata, LRU caching, and Finder junk filtering.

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

			ctx, stop := signal.NotifyContext(runContext(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()

			dfs, accounts, err := a.BuildMountFS(ctx, acctName, allAccounts, mount.Options{
				ReadOnly:      !readWrite,
				MaxFileBytes:  maxFileBytes,
				CacheMaxBytes: cacheBytes,
				StormLimit:    stormLimit,
				BlockStorms:   blockStorms,
				Logf: func(format string, v ...any) {
					fmt.Fprintf(cmd.ErrOrStderr(), "[mount] "+format+"\n", v...)
				},
			})
			if err != nil {
				return err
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
			}

			// Optional background incremental metadata sync so Finder sees remote changes.
			if refreshInterval > 0 {
				go func() {
					ticker := time.NewTicker(refreshInterval)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							for _, acct := range accounts {
								_, _ = a.Sync(ctx, acct.Name, false, false)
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
					if err := os.MkdirAll(mountPoint, 0o755); err != nil {
						return fmt.Errorf("create mount point %s: %w", mountPoint, err)
					}
					mc := exec.CommandContext(ctx, "mount_webdav", "-i", url, mountPoint)
					if out, err := mc.CombinedOutput(); err != nil {
						return fmt.Errorf("mount_webdav %s -> %s failed: %w (%s)", url, mountPoint, err, string(out))
					}
					mounted = true
					fmt.Fprintf(cmd.OutOrStdout(), "Mounted at %s (press Ctrl+C to unmount and stop)\n", mountPoint)
				}
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Finder: press Cmd+K and connect to %s (press Ctrl+C to stop)\n", url)
			}

			select {
			case err := <-errCh:
				return err
			case <-ctx.Done():
			}

			if mounted {
				fmt.Fprintf(cmd.OutOrStdout(), "\nUnmounting %s...\n", mountPoint)
				_ = exec.Command("umount", mountPoint).Run()
			}
			shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return srv.Shutdown(shutCtx)
		},
	}

	cmd.Flags().BoolVar(&allAccounts, "all", false, "Mount all connected accounts as top-level subfolders")
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8787", "Loopback bind address")
	cmd.Flags().BoolVar(&readWrite, "read-write", false, "Allow writes through the mount (default read-only)")
	cmd.Flags().StringVar(&mountPoint, "mount-point", "", "macOS local directory to mount automatically via mount_webdav")
	cmd.Flags().DurationVar(&refreshInterval, "refresh-interval", 60*time.Second, "Background incremental index refresh interval (0 to disable)")
	cmd.Flags().Int64Var(&maxFileBytes, "max-file-bytes", 250*1024*1024, "Maximum size per streamed file")
	cmd.Flags().Int64Var(&cacheBytes, "cache-bytes", 128*1024*1024, "In-memory LRU blob cache size")
	cmd.Flags().IntVar(&stormLimit, "storm-limit", 40, "Remote file reads per 10s window before logging a search-storm warning")
	cmd.Flags().BoolVar(&blockStorms, "block-storms", false, "Reject reads when storm-limit is exceeded")
	return cmd
}
