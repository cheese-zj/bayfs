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

func TestMountStatusParsers(t *testing.T) {
	// 1. macOS `mount` output: loopback WebDAV mounts (including spaces & parens in volume name),
	//    while ignoring non-loopback corporate WebDAV and non-WebDAV filesystems.
	darwinOut := strings.Join([]string{
		"/dev/disk3s1s1 on / (apfs, sealed, local, read-only, journaled)",
		"http://127.0.0.1:8787/ on /Users/alice/Drives/agentdrive (webdav, nodev, noexec, nosuid, mounted by alice)",
		"http://localhost:8788/ on /Volumes/AgentDrive (personal) (webdav, read-only, nodev, nosuid, mounted by alice)",
		"https://webdav.corp.example.com/share on /Volumes/CorpShare (webdav, nodev, nosuid, mounted by alice)",
	}, "\n")
	darwinMounts := parseDarwinMountOutput(strings.NewReader(darwinOut))
	if len(darwinMounts) != 2 {
		t.Fatalf("parseDarwinMountOutput len = %d; want 2 (%+v)", len(darwinMounts), darwinMounts)
	}
	if darwinMounts[0].MountPoint != "/Users/alice/Drives/agentdrive" || darwinMounts[0].Source != "http://127.0.0.1:8787/" || darwinMounts[0].FSType != "webdav" {
		t.Errorf("unexpected darwinMounts[0]: %+v", darwinMounts[0])
	}
	if darwinMounts[1].MountPoint != "/Volumes/AgentDrive (personal)" || darwinMounts[1].Source != "http://localhost:8788/" || darwinMounts[1].FSType != "webdav" {
		t.Errorf("unexpected darwinMounts[1]: %+v", darwinMounts[1])
	}

	// 2. Linux /proc/self/mountinfo WebDAV parsing.
	linuxMountinfo := strings.Join([]string{
		"24 1 0:21 / / rw,relatime shared:1 - ext4 /dev/sda1 rw",
		`812 24 0:59 / /home/alice/My\040Drives/agentdrive rw,nosuid,nodev - fuse.davfs http://127.0.0.1:8787 rw`,
		"813 24 0:60 / /mnt/corp rw,nosuid - fuse.davfs https://webdav.corp.example.com rw",
	}, "\n")
	linuxMounts := parseLinuxWebDAVMountinfo(strings.NewReader(linuxMountinfo))
	if len(linuxMounts) != 1 {
		t.Fatalf("parseLinuxWebDAVMountinfo len = %d; want 1 (%+v)", len(linuxMounts), linuxMounts)
	}
	if linuxMounts[0].MountPoint != "/home/alice/My Drives/agentdrive" || linuxMounts[0].Source != "http://127.0.0.1:8787" || linuxMounts[0].FSType != "fuse.davfs" {
		t.Errorf("unexpected linuxMounts[0]: %+v", linuxMounts[0])
	}

	// 3. Linux /proc/mounts fallback parsing.
	linuxProcMounts := "/dev/sda1 / ext4 rw 0 0\n" +
		`http://localhost:8787 /mnt/agent\040drive fuse rw 0 0` + "\n"
	fallbackMounts := parseLinuxWebDAVMounts(strings.NewReader(linuxProcMounts))
	if len(fallbackMounts) != 1 || fallbackMounts[0].MountPoint != "/mnt/agent drive" {
		t.Errorf("unexpected parseLinuxWebDAVMounts: %+v", fallbackMounts)
	}

	// 4. Linux `gio mount -l` output parsing.
	gioOut := strings.Join([]string{
		"Mount(0): WebDAV on 127.0.0.1:8787 -> dav://127.0.0.1:8787/",
		"  Type: GDaemonMount",
		"Mount(1): Remote NAS -> davs://nas.example.com/",
		"  Type: GDaemonMount",
	}, "\n")
	gioMounts := parseGioMountList(strings.NewReader(gioOut))
	if len(gioMounts) != 1 || gioMounts[0].Source != "dav://127.0.0.1:8787/" || gioMounts[0].FSType != "gvfs-dav" {
		t.Errorf("unexpected parseGioMountList: %+v", gioMounts)
	}
}
