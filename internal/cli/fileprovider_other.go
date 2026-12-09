//go:build !darwin

package cli

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/mount"
	"github.com/spf13/cobra"
)

type nativeMountOptions struct {
	Addr            string
	ReadWrite       bool
	VolumeName      string
	RefreshInterval time.Duration
	OpenFinder      bool
	ReinstallApp    bool
	RemoveOnExit    bool
}

func runNativeFileProviderMount(
	_ context.Context,
	_ *cobra.Command,
	_ config.Paths,
	_ *mount.DriveFS,
	_ []config.Account,
	_ nativeMountOptions,
	_ func(string, ...any),
) error {
	return fmt.Errorf("--native File Provider mount is only supported on macOS; on %s, use loopback WebDAV instead (`agentdrive mount --all`)", runtime.GOOS)
}

func isNativeFileProviderInstalled() bool {
	return false
}

func queryNativeFileProviderStatus(_ context.Context) (NativeFileProviderStatus, error) {
	return NativeFileProviderStatus{
		Supported: false,
		Installed: false,
		Domains:   []NativeDomainStatus{},
	}, nil
}

func newMountNativeSubcmds(_ *rootState) []*cobra.Command {
	return nil
}
