//go:build !darwin && !linux

package cli

import (
	"context"
	"fmt"
	"runtime"
)

func inspectMountPoint(_ string) (isMounted bool, healthy bool) {
	return false, true
}

func listActiveWebDAVMounts(_ context.Context) []WebDAVMountInfo {
	return []WebDAVMountInfo{}
}

func mountWebDAVBackend(_ context.Context, spec webdavMountSpec) (bool, string, func() error, error) {
	if spec.MountPoint != "" {
		fmt.Fprintf(spec.ErrOut, "Note: automatic --mount-point is supported on macOS and Linux; mount %s manually on %s.\n", spec.URL, runtime.GOOS)
	} else {
		fmt.Fprintf(spec.Out, "Connect your WebDAV client to %s (press Ctrl+C to stop)\n", spec.URL)
	}
	return false, "", nil, nil
}
