package cli

import (
	"bufio"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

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

// unescapeProcPath decodes octal escape sequences (\040, \011, etc.) used in Linux /proc mount tables.
func unescapeProcPath(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if val, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(val))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseProcMountinfo checks whether target matches any mount point in Linux /proc/self/mountinfo.
func parseProcMountinfo(r io.Reader, target string) bool {
	want := cleanMountTarget(target)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// mountinfo lines: id parent maj:min root mountpoint opts ... - fstype src superopts
		if len(fields) < 5 {
			continue
		}
		mnt := strings.TrimRight(unescapeProcPath(fields[4]), "/")
		if mnt == "" {
			mnt = "/"
		}
		if mnt == want || cleanMountTarget(mnt) == want {
			return true
		}
	}
	return false
}

// parseProcMounts checks whether target matches any mount point in Linux /proc/mounts.
func parseProcMounts(r io.Reader, target string) bool {
	want := cleanMountTarget(target)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// /proc/mounts lines: device mountpoint fstype opts dump pass
		if len(fields) < 2 {
			continue
		}
		mnt := strings.TrimRight(unescapeProcPath(fields[1]), "/")
		if mnt == "" {
			mnt = "/"
		}
		if mnt == want || cleanMountTarget(mnt) == want {
			return true
		}
	}
	return false
}
