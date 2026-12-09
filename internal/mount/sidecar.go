package mount

import (
	"container/list"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
)

type macPathKind int

const (
	macKindNormal macPathKind = iota
	// Virtual read-only 0-byte marker files at mount root that stop Spotlight / QuickLook scans.
	macKindVirtualMarker
	// macOS OS-level volume dirs (.Spotlight-V100, .Trashes, .fseventsd, etc.) rejected in RAM.
	macKindSystemJunk
	// AppleDouble (._*), .DS_Store, Icon\r, .localized handled by an ephemeral RAM sidecar store.
	macKindSidecar
)

// normLookupPath canonicalises WebDAV paths consistently across treeCache, locks, pending creates,
// and sidecar storage using Unicode NFC + lowercase (matching macOS case-insensitive / NFD clients).
func normLookupPath(raw string) string {
	return strings.ToLower(norm.NFC.String(path.Clean("/" + raw)))
}

// normNFCName normalises a filename segment to Unicode NFC for Google Drive storage consistency.
func normNFCName(name string) string {
	return norm.NFC.String(name)
}

// classifyMacPath inspects all path segments to classify macOS filesystem metadata requests
// in microseconds without touching SQLite or Google Drive.
func classifyMacPath(raw string) macPathKind {
	clean := path.Clean("/" + raw)
	switch strings.ToLower(clean) {
	case "/.metadata_never_index",
		"/.metadata_never_index_unless_rootfs",
		"/.ql_disablethumbnails",
		"/.ql_disablecache":
		return macKindVirtualMarker
	}

	trimmed := strings.Trim(clean, "/")
	if trimmed == "" {
		return macKindNormal
	}
	parts := strings.Split(trimmed, "/")
	for _, seg := range parts {
		if isMacSystemSegment(seg) {
			return macKindSystemJunk
		}
	}
	base := parts[len(parts)-1]
	if isMacSidecarName(base) {
		return macKindSidecar
	}
	return macKindNormal
}

func isMacSystemSegment(seg string) bool {
	switch seg {
	case ".Spotlight-V100",
		".fseventsd",
		".Trashes",
		".TemporaryItems",
		".DocumentRevisions-V100",
		".PKInstallSandboxManager",
		".PKInstallSandboxManager-SystemSoftware":
		return true
	}
	return strings.HasPrefix(seg, ".PKInstallSandboxManager")
}

func isMacSidecarName(base string) bool {
	if base == ".DS_Store" || base == "._.DS_Store" || base == "Icon\r" || base == ".localized" {
		return true
	}
	return strings.HasPrefix(base, "._")
}

// isHiddenDriveJunk returns true if a Google Drive entry should be filtered from WebDAV listings.
func isHiddenDriveJunk(name string) bool {
	return isMacSystemSegment(name) || isMacSidecarName(name)
}

type sidecarEntry struct {
	key     string
	data    []byte
	modTime time.Time
	etag    string
}

// ephemeralSidecarStore provides a bounded in-memory WebDAV overlay for macOS ._*, .DS_Store,
// Icon\r, and .localized writes so Finder drag-and-drop, cp -p, xattr, and mv never fail
// with Error -36/-43 and never pollute Google Drive.
type ephemeralSidecarStore struct {
	mu         sync.Mutex
	maxBytes   int64
	maxEntries int
	curBytes   int64
	seq        uint64
	ll         *list.List
	items      map[string]*list.Element
}

func newEphemeralSidecarStore(maxBytes int64, maxEntries int) *ephemeralSidecarStore {
	if maxBytes <= 0 {
		maxBytes = 16 * 1024 * 1024
	}
	if maxEntries <= 0 {
		maxEntries = 2000
	}
	return &ephemeralSidecarStore{
		maxBytes:   maxBytes,
		maxEntries: maxEntries,
		ll:         list.New(),
		items:      make(map[string]*list.Element),
	}
}

func (s *ephemeralSidecarStore) Stat(p string) (size int64, modTime time.Time, etag string, ok bool) {
	key := normLookupPath(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, exists := s.items[key]; exists {
		s.ll.MoveToFront(el)
		ent := el.Value.(*sidecarEntry)
		return int64(len(ent.data)), ent.modTime, ent.etag, true
	}
	return 0, time.Time{}, "", false
}

func (s *ephemeralSidecarStore) Get(p string) (data []byte, modTime time.Time, etag string, ok bool) {
	key := normLookupPath(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, exists := s.items[key]; exists {
		s.ll.MoveToFront(el)
		ent := el.Value.(*sidecarEntry)
		return ent.data, ent.modTime, ent.etag, true
	}
	return nil, time.Time{}, "", false
}

func (s *ephemeralSidecarStore) Put(p string, data []byte) (etag string, modTime time.Time) {
	key := normLookupPath(p)
	owned := append([]byte(nil), data...)
	now := time.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()

	s.seq++
	etag = `"` + "sc-" + itoaUint64(s.seq) + `"`

	if int64(len(owned)) > s.maxBytes {
		owned = nil
	}

	if el, exists := s.items[key]; exists {
		ent := el.Value.(*sidecarEntry)
		s.curBytes -= int64(len(ent.data))
		ent.data = owned
		ent.modTime = now
		ent.etag = etag
		s.curBytes += int64(len(owned))
		s.ll.MoveToFront(el)
	} else {
		ent := &sidecarEntry{
			key:     key,
			data:    owned,
			modTime: now,
			etag:    etag,
		}
		el := s.ll.PushFront(ent)
		s.items[key] = el
		s.curBytes += int64(len(owned))
	}

	for (s.curBytes > s.maxBytes || s.ll.Len() > s.maxEntries) && s.ll.Len() > 0 {
		back := s.ll.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*sidecarEntry)
		s.ll.Remove(back)
		delete(s.items, ent.key)
		s.curBytes -= int64(len(ent.data))
	}
	return etag, now
}

func (s *ephemeralSidecarStore) Move(oldPath, newPath string) bool {
	src := normLookupPath(oldPath)
	dst := normLookupPath(newPath)

	s.mu.Lock()
	defer s.mu.Unlock()

	el, ok := s.items[src]
	if !ok {
		return false
	}
	if src == dst {
		return true
	}
	if oldDst, exists := s.items[dst]; exists {
		ent := oldDst.Value.(*sidecarEntry)
		s.curBytes -= int64(len(ent.data))
		s.ll.Remove(oldDst)
		delete(s.items, dst)
	}
	ent := el.Value.(*sidecarEntry)
	delete(s.items, src)
	ent.key = dst
	ent.modTime = time.Now().UTC()
	s.items[dst] = el
	s.ll.MoveToFront(el)
	return true
}

func (s *ephemeralSidecarStore) Delete(p string) bool {
	key := normLookupPath(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, exists := s.items[key]; exists {
		ent := el.Value.(*sidecarEntry)
		s.curBytes -= int64(len(ent.data))
		s.ll.Remove(el)
		delete(s.items, key)
		return true
	}
	return false
}

func itoaUint64(v uint64) string {
	const digits = "0123456789abcdef"
	var buf [16]byte
	i := len(buf)
	for {
		i--
		buf[i] = digits[v&0xf]
		v >>= 4
		if v == 0 {
			break
		}
	}
	return string(buf[i:])
}
