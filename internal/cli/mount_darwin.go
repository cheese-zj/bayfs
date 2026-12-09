//go:build darwin

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// inspectMountPoint checks macOS's live kernel mount table non-blockingly via Getfsstat(MNT_NOWAIT),
// and only probes directory health (with a short timeout) when mountPoint is actually mounted.
func inspectMountPoint(mountPoint string) (isMounted bool, healthy bool) {
	if !isInDarwinMountTable(mountPoint) {
		return false, true
	}
	ch := make(chan error, 1)
	go func() {
		_, err := os.ReadDir(mountPoint)
		ch <- err
	}()
	select {
	case err := <-ch:
		return true, err == nil
	case <-time.After(1500 * time.Millisecond):
		return true, false
	}
}

func isInDarwinMountTable(mountPoint string) bool {
	want := cleanMountTarget(mountPoint)
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return false
	}
	buf := make([]unix.Statfs_t, n+8)
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return false
	}
	for i := 0; i < n; i++ {
		mntOn := strings.TrimRight(unix.ByteSliceToString(buf[i].Mntonname[:]), "/")
		if mntOn == want || cleanMountTarget(mntOn) == want {
			return true
		}
	}
	return false
}

func cleanMountTarget(p string) string {
	p = filepath.Clean(p)
	// Resolve symlinks on the parent directory (e.g. /tmp -> /private/tmp on macOS)
	// without calling Stat/EvalSymlinks on mountPoint itself (which could block if stale).
	dir, base := filepath.Split(p)
	if dir != "" {
		if resolvedDir, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
			return filepath.Join(resolvedDir, base)
		}
	}
	return p
}
