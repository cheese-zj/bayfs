//go:build linux

package cli

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// inspectMountPoint checks Linux /proc/self/mountinfo (falling back to /proc/mounts)
// and only probes directory health when mountPoint is listed in the mount table.
func inspectMountPoint(mountPoint string) (isMounted bool, healthy bool) {
	if !isInLinuxMountTable(mountPoint) {
		return false, true
	}
	return true, probeDirHealth(mountPoint, 1500*time.Millisecond)
}

func isInLinuxMountTable(mountPoint string) bool {
	if f, err := os.Open("/proc/self/mountinfo"); err == nil {
		defer f.Close()
		return parseProcMountinfo(f, mountPoint)
	}
	if f, err := os.Open("/proc/mounts"); err == nil {
		defer f.Close()
		return parseProcMounts(f, mountPoint)
	}
	return false
}

func listActiveWebDAVMounts(ctx context.Context) []WebDAVMountInfo {
	mounts := []WebDAVMountInfo{}
	seen := make(map[string]bool)
	addMount := func(m WebDAVMountInfo) {
		key := m.MountPoint + "|" + m.Source
		if seen[key] {
			return
		}
		seen[key] = true
		mounts = append(mounts, m)
	}

	if f, err := os.Open("/proc/self/mountinfo"); err == nil {
		for _, m := range parseLinuxWebDAVMountinfo(f) {
			addMount(m)
		}
		_ = f.Close()
	} else if f, err := os.Open("/proc/mounts"); err == nil {
		for _, m := range parseLinuxWebDAVMounts(f) {
			addMount(m)
		}
		_ = f.Close()
	}

	// Detect local GVfs WebDAV mount directories (e.g. $XDG_RUNTIME_DIR/gvfs/dav:host=127.0.0.1,port=8787).
	var gvfsRoots []string
	if xdgRuntime := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdgRuntime != "" {
		gvfsRoots = append(gvfsRoots, filepath.Join(xdgRuntime, "gvfs"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		gvfsRoots = append(gvfsRoots, filepath.Join(home, ".gvfs"))
	}
	for _, root := range gvfsRoots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && isLoopbackWebDAVSource(e.Name()) {
				addMount(WebDAVMountInfo{
					MountPoint: filepath.Join(root, e.Name()),
					Source:     e.Name(),
					FSType:     "gvfs-dav",
				})
			}
		}
	}

	// Query `gio mount -l` when a D-Bus session is available.
	if gioPath, err := exec.LookPath("gio"); err == nil && os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		out, err := exec.CommandContext(cctx, gioPath, "mount", "-l").Output()
		cancel()
		if err == nil {
			for _, m := range parseGioMountList(bytes.NewReader(out)) {
				httpSrc := strings.Replace(m.Source, "davs://", "https://", 1)
				httpSrc = strings.Replace(httpSrc, "dav://", "http://", 1)
				if gvfsPath := findGVfsMountPath(httpSrc); gvfsPath != "" {
					// Avoid duplicate if already added from gvfs directory scan.
					already := false
					for _, existing := range mounts {
						if existing.MountPoint == gvfsPath {
							already = true
							break
						}
					}
					if already {
						continue
					}
					m.MountPoint = gvfsPath
				}
				addMount(m)
			}
		}
	}

	return mounts
}

func hasLinuxDesktopSession() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func openLinuxPath(target string) {
	if !hasLinuxDesktopSession() {
		return
	}
	if xdg, err := exec.LookPath("xdg-open"); err == nil {
		_ = exec.Command(xdg, target).Start()
	}
}

func httpToDavURL(rawURL string) string {
	if strings.HasPrefix(rawURL, "https://") {
		return "davs://" + strings.TrimPrefix(rawURL, "https://")
	}
	return "dav://" + strings.TrimPrefix(rawURL, "http://")
}

func findGVfsMountPath(httpURL string) string {
	u, err := url.Parse(httpURL)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	port := u.Port()
	if host == "" {
		return ""
	}
	var names []string
	if port != "" {
		names = append(names, fmt.Sprintf("dav:host=%s,port=%s", host, port))
	}
	names = append(names, fmt.Sprintf("dav:host=%s", host))

	var roots []string
	if xdgRuntime := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdgRuntime != "" {
		roots = append(roots, filepath.Join(xdgRuntime, "gvfs"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, filepath.Join(home, ".gvfs"))
	}
	for _, root := range roots {
		for _, name := range names {
			candidate := filepath.Join(root, name)
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func findMountDavfs() string {
	if p, err := exec.LookPath("mount.davfs"); err == nil {
		return p
	}
	for _, candidate := range []string{"/sbin/mount.davfs", "/usr/sbin/mount.davfs"} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func mountWebDAVBackend(ctx context.Context, spec webdavMountSpec) (bool, string, func() error, error) {
	davURL := httpToDavURL(spec.URL)
	rwMode := "ro"
	if spec.ReadWrite {
		rwMode = "rw"
	}

	if spec.MountPoint == "" {
		fmt.Fprintf(spec.Out, "WebDAV URL: %s  (file manager: %s)\n", spec.URL, davURL)
		fmt.Fprintf(spec.Out, "Mount from desktop (no root):  gio mount %s\n", davURL)
		fmt.Fprintf(spec.Out, "Mount via davfs2 (directory):  sudo mount -t davfs -o %s,uid=$(id -u),gid=$(id -g) %s ~/Drives/agentdrive\n", rwMode, spec.URL)
		fmt.Fprintln(spec.Out, "Press Ctrl+C to stop")
		if spec.OpenManager {
			openLinuxPath(davURL)
		}
		return false, "", nil, nil
	}

	if err := prepareMountPoint(spec.MountPoint, unmountLinuxMountPoint, spec.Logf); err != nil {
		return false, "", nil, err
	}

	// Root or setuid davfs2 mount directly onto --mount-point.
	if os.Geteuid() == 0 {
		if davfs := findMountDavfs(); davfs != "" {
			mountCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			mc := exec.CommandContext(mountCtx, davfs, "-o", rwMode, spec.URL, spec.MountPoint)
			mc.Stdin = strings.NewReader("")
			out, err := mc.CombinedOutput()
			cancel()
			if err == nil {
				fmt.Fprintf(spec.Out, "Mounted %s at %s via mount.davfs (press Ctrl+C to unmount and stop)\n", spec.URL, spec.MountPoint)
				if spec.OpenManager {
					openLinuxPath(spec.MountPoint)
				}
				return true, spec.MountPoint, func() error { return unmountLinuxMountPoint(spec.MountPoint) }, nil
			}
			spec.Logf("mount.davfs warning: %v (%s)", err, strings.TrimSpace(string(out)))
		}
	}

	// User-space GVfs WebDAV mount when a D-Bus desktop session is active (zero root).
	if gioPath, err := exec.LookPath("gio"); err == nil && os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		mountCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		mc := exec.CommandContext(mountCtx, gioPath, "mount", davURL)
		mc.Stdin = strings.NewReader("")
		out, err := mc.CombinedOutput()
		cancel()
		if err == nil {
			gvfsPath := findGVfsMountPath(spec.URL)
			targetLabel := davURL
			if gvfsPath != "" {
				targetLabel = gvfsPath
			}
			fmt.Fprintf(spec.Out, "Mounted via GVfs at %s (press Ctrl+C to unmount and stop)\n", targetLabel)
			if spec.OpenManager {
				openLinuxPath(targetLabel)
			}
			return true, targetLabel, func() error { return unmountGioMount(davURL) }, nil
		}
		spec.Logf("gio mount %s skipped (%s); keeping WebDAV server active", davURL, strings.TrimSpace(string(out)))
	}

	fmt.Fprintf(spec.Out, "WebDAV server listening at %s (%s)\n", spec.URL, davURL)
	fmt.Fprintf(spec.Out, "Automatic mount was not active for %s. Mount manually with:\n", spec.MountPoint)
	fmt.Fprintf(spec.Out, "  GNOME / GVfs (no root):  gio mount %s\n", davURL)
	fmt.Fprintf(spec.Out, "  davfs2 (onto directory): sudo mount -t davfs -o %s,uid=$(id -u),gid=$(id -g) %s %s\n", rwMode, spec.URL, spec.MountPoint)
	fmt.Fprintln(spec.Out, "Press Ctrl+C to stop")
	return false, "", nil, nil
}

func unmountGioMount(davURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gio", "mount", "-u", davURL).CombinedOutput()
	if err != nil {
		return fmt.Errorf("gio mount -u %s: %w (%s)", davURL, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func unmountLinuxMountPoint(mountPoint string) error {
	attempts := [][]string{
		{"fusermount3", "-u", mountPoint},
		{"fusermount", "-u", mountPoint},
		{"umount", mountPoint},
	}
	var lastErr error
	for _, argv := range attempts {
		if _, err := exec.LookPath(argv[0]); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
		cancel()
		if err == nil {
			return nil
		}
		mounted, _ := inspectMountPoint(mountPoint)
		if !mounted {
			return nil
		}
		lastErr = fmt.Errorf("%s: %w (%s)", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
	if lastErr == nil {
		return fmt.Errorf("no Linux unmount helper (fusermount3, fusermount, umount) found for %s", mountPoint)
	}
	return lastErr
}
