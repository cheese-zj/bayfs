package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnescapeProcPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/mnt/drive", "/mnt/drive"},
		{`/home/user/My\040Drives/agent\040drive`, "/home/user/My Drives/agent drive"},
		{`/tmp/tab\011name\134slash`, "/tmp/tab\tname\\slash"},
	}
	for _, tc := range cases {
		if got := unescapeProcPath(tc.in); got != tc.want {
			t.Fatalf("unescapeProcPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseProcMountinfoAndMounts(t *testing.T) {
	tmp := t.TempDir()
	mnt := filepath.Join(tmp, "My Drives", "agentdrive")
	if err := os.MkdirAll(mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	// Resolve parent symlink (e.g. /var -> /private/var on macOS) so cleanMountTarget matches.
	resolved := cleanMountTarget(mnt)
	escaped := strings.ReplaceAll(resolved, " ", `\040`)

	mountinfo := "24 1 0:21 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n" +
		"812 24 0:59 / " + escaped + " rw,nosuid,nodev - fuse.davfs http://127.0.0.1:8787 rw\n"

	if !parseProcMountinfo(strings.NewReader(mountinfo), mnt) {
		t.Fatalf("expected parseProcMountinfo to detect %q", mnt)
	}
	if parseProcMountinfo(strings.NewReader(mountinfo), filepath.Join(tmp, "other")) {
		t.Fatalf("unexpected match for unmounted path")
	}

	mounts := "/dev/sda1 / ext4 rw,relatime 0 0\n" +
		"http://127.0.0.1:8787 " + escaped + " fuse rw,nosuid,nodev 0 0\n"
	if !parseProcMounts(strings.NewReader(mounts), mnt) {
		t.Fatalf("expected parseProcMounts to detect %q", mnt)
	}
	if parseProcMounts(strings.NewReader(mounts), filepath.Join(tmp, "other")) {
		t.Fatalf("unexpected /proc/mounts match for unmounted path")
	}
}
