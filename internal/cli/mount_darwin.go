//go:build darwin

package cli

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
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
	return true, probeDirHealth(mountPoint, 1500*time.Millisecond)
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

func listActiveWebDAVMounts(ctx context.Context) []WebDAVMountInfo {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(cctx, "mount").Output(); err == nil {
		return parseDarwinMountOutput(bytes.NewReader(out))
	}

	// Fallback to non-blocking kernel mount table query.
	mounts := []WebDAVMountInfo{}
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return mounts
	}
	buf := make([]unix.Statfs_t, n+8)
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return mounts
	}
	for i := 0; i < n; i++ {
		fsType := unix.ByteSliceToString(buf[i].Fstypename[:])
		source := unix.ByteSliceToString(buf[i].Mntfromname[:])
		mntOn := unix.ByteSliceToString(buf[i].Mntonname[:])
		if isAgentDriveMountCandidate(mntOn, source, fsType) {
			mounts = append(mounts, WebDAVMountInfo{
				MountPoint: mntOn,
				Source:     source,
				FSType:     fsType,
			})
		}
	}
	return mounts
}

func mountWebDAVBackend(ctx context.Context, spec webdavMountSpec) (bool, string, func() error, error) {
	if spec.MountPoint == "" {
		fmt.Fprintf(spec.Out, "Finder: press Cmd+K and connect to %s (press Ctrl+C to stop)\n", spec.URL)
		return false, "", nil, nil
	}

	if err := prepareMountPoint(spec.MountPoint, unmountMacMountPoint, spec.Logf); err != nil {
		return false, "", nil, err
	}

	vol := strings.TrimSpace(spec.VolumeName)
	if vol == "" {
		if spec.AccountLabel != "" {
			vol = "AgentDrive (" + spec.AccountLabel + ")"
		} else {
			vol = "AgentDrive"
		}
	}

	mountArgs := []string{"-S", "-v", vol}
	if !spec.ReadWrite {
		mountArgs = append(mountArgs, "-o", "rdonly")
	}
	mountArgs = append(mountArgs, spec.URL, spec.MountPoint)

	mountCtx, mountCancel := context.WithTimeout(ctx, 15*time.Second)
	mc := exec.CommandContext(mountCtx, "mount_webdav", mountArgs...)
	out, err := mc.CombinedOutput()
	mountCancel()
	if err != nil {
		return false, "", nil, fmt.Errorf("mount_webdav %s -> %s failed: %w (%s)", spec.URL, spec.MountPoint, err, strings.TrimSpace(string(out)))
	}

	fmt.Fprintf(spec.Out, "Mounted %q at %s (press Ctrl+C to unmount and stop)\n", vol, spec.MountPoint)
	if spec.OpenManager {
		_ = exec.Command("open", spec.MountPoint).Start()
	}
	return true, spec.MountPoint, func() error { return unmountMacMountPoint(spec.MountPoint) }, nil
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
		mounted, _ := inspectMountPoint(mountPoint)
		if !mounted {
			return nil
		}
		lastErr = fmt.Errorf("%s: %w (%s)", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
	return lastErr
}
