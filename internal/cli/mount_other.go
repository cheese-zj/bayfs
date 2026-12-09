//go:build !darwin

package cli

func inspectMountPoint(_ string) (isMounted bool, healthy bool) {
	return false, true
}
