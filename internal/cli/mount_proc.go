package cli

import (
	"bufio"
	"io"
	"net/url"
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

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func isLoopbackWebDAVSource(source string) bool {
	s := strings.TrimSpace(source)
	if s == "" {
		return false
	}
	u, err := url.Parse(s)
	if err == nil && u.Scheme != "" && u.Host != "" {
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "dav", "davs":
			return isLoopbackHost(u.Hostname())
		}
	}
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "dav:host=127.0.0.1") ||
		strings.HasPrefix(lower, "dav:host=localhost") ||
		strings.HasPrefix(lower, "davs:host=127.0.0.1") ||
		strings.HasPrefix(lower, "davs:host=localhost")
}

func isWebDAVFSType(fsType string) bool {
	lower := strings.ToLower(strings.TrimSpace(fsType))
	return lower == "webdav" || lower == "davfs" || lower == "fuse.davfs" || strings.Contains(lower, "webdav") || strings.Contains(lower, "davfs")
}

func isAgentDriveMountCandidate(mountPoint, source, fsType string) bool {
	if isWebDAVFSType(fsType) {
		return isLoopbackWebDAVSource(source) || strings.Contains(strings.ToLower(mountPoint), "agentdrive")
	}
	if strings.HasPrefix(strings.ToLower(fsType), "fuse") && isLoopbackWebDAVSource(source) {
		return true
	}
	return false
}

// parseDarwinMountOutput extracts active agentdrive WebDAV mounts from macOS `mount` output.
func parseDarwinMountOutput(r io.Reader) []WebDAVMountInfo {
	out := []WebDAVMountInfo{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasSuffix(line, ")") {
			continue
		}
		onIdx := strings.Index(line, " on ")
		if onIdx <= 0 {
			continue
		}
		source := strings.TrimSpace(line[:onIdx])
		rest := line[onIdx+4:]
		parenIdx := strings.LastIndex(rest, " (")
		if parenIdx <= 0 {
			continue
		}
		mountPoint := strings.TrimSpace(rest[:parenIdx])
		optsStr := rest[parenIdx+2 : len(rest)-1]
		fsType := optsStr
		if comma := strings.IndexByte(optsStr, ','); comma >= 0 {
			fsType = optsStr[:comma]
		}
		fsType = strings.TrimSpace(fsType)
		if isAgentDriveMountCandidate(mountPoint, source, fsType) {
			out = append(out, WebDAVMountInfo{
				MountPoint: mountPoint,
				Source:     source,
				FSType:     fsType,
			})
		}
	}
	return out
}

// parseLinuxWebDAVMountinfo extracts active agentdrive WebDAV mounts from Linux /proc/self/mountinfo.
func parseLinuxWebDAVMountinfo(r io.Reader) []WebDAVMountInfo {
	out := []WebDAVMountInfo{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// id parent maj:min root mountpoint opts [optional...] - fstype src superopts
		if len(fields) < 8 {
			continue
		}
		sepIdx := -1
		for i := 6; i < len(fields); i++ {
			if fields[i] == "-" {
				sepIdx = i
				break
			}
		}
		if sepIdx < 0 || sepIdx+2 >= len(fields) {
			continue
		}
		mountPoint := unescapeProcPath(fields[4])
		fsType := fields[sepIdx+1]
		source := unescapeProcPath(fields[sepIdx+2])
		if isAgentDriveMountCandidate(mountPoint, source, fsType) {
			out = append(out, WebDAVMountInfo{
				MountPoint: mountPoint,
				Source:     source,
				FSType:     fsType,
			})
		}
	}
	return out
}

// parseLinuxWebDAVMounts extracts active agentdrive WebDAV mounts from Linux /proc/mounts.
func parseLinuxWebDAVMounts(r io.Reader) []WebDAVMountInfo {
	out := []WebDAVMountInfo{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// device mountpoint fstype opts dump pass
		if len(fields) < 3 {
			continue
		}
		source := unescapeProcPath(fields[0])
		mountPoint := unescapeProcPath(fields[1])
		fsType := fields[2]
		if isAgentDriveMountCandidate(mountPoint, source, fsType) {
			out = append(out, WebDAVMountInfo{
				MountPoint: mountPoint,
				Source:     source,
				FSType:     fsType,
			})
		}
	}
	return out
}

// parseGioMountList extracts loopback WebDAV mounts from `gio mount -l` output.
func parseGioMountList(r io.Reader) []WebDAVMountInfo {
	out := []WebDAVMountInfo{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "Mount(") {
			continue
		}
		arrowIdx := strings.Index(line, " -> ")
		if arrowIdx < 0 {
			continue
		}
		uri := strings.TrimSpace(line[arrowIdx+4:])
		if !isLoopbackWebDAVSource(uri) {
			continue
		}
		out = append(out, WebDAVMountInfo{
			MountPoint: uri,
			Source:     uri,
			FSType:     "gvfs-dav",
		})
	}
	return out
}
