package mount

import (
	"fmt"
	"mime"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

const (
	// Fallback quota reported when Google Workspace reports unlimited (Limit == 0),
	// so macOS Finder never blocks copies due to a 0-byte available-space check.
	unlimitedFallbackQuotaBytes int64 = 10 * 1024 * 1024 * 1024 * 1024 // 10 TB
	dataVersionPollInterval           = 200 * time.Millisecond
)

// virtualEntry maps a single WebDAV filename inside a folder to its underlying Drive metadata.
type virtualEntry struct {
	VirtualName      string
	File             *drive.File
	IsExport         bool
	ExportSpec       drive.ExportSpec
	IsSyntheticURL   bool
	SyntheticContent []byte
	IsPending        bool
}

type dirSnapshot struct {
	entries []*virtualEntry
	byName  map[string]*virtualEntry
	byLower map[string]*virtualEntry // NFC + lowercase key
	byID    map[string]*virtualEntry
}

type accountMetaSnapshot struct {
	limit      int64
	usage      int64
	lastSyncAt time.Time
}

// treeCache caches folder listings and account quota snapshots in memory.
// A monotonic generation counter prevents stale in-flight SQLite queries from
// overwriting newer invalidations, and a dedicated SQLite PRAGMA data_version
// observer detects external CLI/MCP writes cleanly.
type treeCache struct {
	store *index.Store

	mu          sync.RWMutex
	gen         uint64
	dirs        map[string]*dirSnapshot // "account\x00parentID" -> snapshot
	acctMeta    map[string]accountMetaSnapshot
	lastLocal   int64
	lastDataVer int64
	lastCheck   time.Time
}

func newTreeCache(store *index.Store) *treeCache {
	local, dv := store.ChangeVersion()
	return &treeCache{
		store:       store,
		dirs:        make(map[string]*dirSnapshot),
		acctMeta:    make(map[string]accountMetaSnapshot),
		lastLocal:   local,
		lastDataVer: dv,
		lastCheck:   time.Now(),
	}
}

func dirCacheKey(account, parentID string) string {
	return account + "\x00" + parentID
}

// maybeRefreshVersion clears cached snapshots if SQLite changed since last check.
func (tc *treeCache) maybeRefreshVersion() {
	now := time.Now()
	tc.mu.RLock()
	tooSoon := now.Sub(tc.lastCheck) < dataVersionPollInterval
	tc.mu.RUnlock()
	if tooSoon {
		return
	}

	local, dv := tc.store.ChangeVersion()
	tc.mu.Lock()
	tc.lastCheck = now
	if local != tc.lastLocal || dv != tc.lastDataVer {
		tc.gen++
		tc.dirs = make(map[string]*dirSnapshot)
		tc.acctMeta = make(map[string]accountMetaSnapshot)
		tc.lastLocal = local
		tc.lastDataVer = dv
	}
	tc.mu.Unlock()
}

func (tc *treeCache) InvalidateAll() {
	local, dv := tc.store.ChangeVersion()
	tc.mu.Lock()
	tc.gen++
	tc.dirs = make(map[string]*dirSnapshot)
	tc.acctMeta = make(map[string]accountMetaSnapshot)
	tc.lastLocal = local
	tc.lastDataVer = dv
	tc.lastCheck = time.Now()
	tc.mu.Unlock()
}

// InvalidateAccount drops cached snapshots for one account without advancing
// lastLocal/lastDataVer, so concurrent external writes to other accounts are never masked.
func (tc *treeCache) InvalidateAccount(account string) {
	prefix := account + "\x00"
	tc.mu.Lock()
	tc.gen++
	for k := range tc.dirs {
		if strings.HasPrefix(k, prefix) {
			delete(tc.dirs, k)
		}
	}
	delete(tc.acctMeta, account)
	tc.mu.Unlock()
}

// InvalidateFolder drops one cached folder snapshot without advancing lastLocal/lastDataVer.
func (tc *treeCache) InvalidateFolder(account, parentID string) {
	key := dirCacheKey(account, parentID)
	tc.mu.Lock()
	tc.gen++
	delete(tc.dirs, key)
	tc.mu.Unlock()
}

func (tc *treeCache) GetDir(account, parentID string) (*dirSnapshot, error) {
	tc.maybeRefreshVersion()

	key := dirCacheKey(account, parentID)
	tc.mu.RLock()
	snap, ok := tc.dirs[key]
	gen := tc.gen
	tc.mu.RUnlock()
	if ok {
		return snap, nil
	}

	children, err := tc.store.ListChildrenAll(account, parentID)
	if err != nil {
		return nil, err
	}
	snap = buildDirSnapshot(children)

	tc.mu.Lock()
	// Only store if no invalidation occurred while ListChildrenAll was in flight.
	if tc.gen == gen {
		tc.dirs[key] = snap
	}
	tc.mu.Unlock()
	return snap, nil
}

func (tc *treeCache) GetAccountMeta(account string) accountMetaSnapshot {
	tc.maybeRefreshVersion()

	tc.mu.RLock()
	m, ok := tc.acctMeta[account]
	gen := tc.gen
	tc.mu.RUnlock()
	if ok {
		return m
	}
	if st, err := tc.store.GetAccountState(account); err == nil && st != nil {
		m = accountMetaSnapshot{
			limit:      st.QuotaLimit,
			usage:      st.QuotaUsage,
			lastSyncAt: st.LastSyncAt.UTC(),
		}
	}
	tc.mu.Lock()
	if tc.gen == gen {
		tc.acctMeta[account] = m
	}
	tc.mu.Unlock()
	return m
}

func buildDirSnapshot(children []*drive.File) *dirSnapshot {
	snap := &dirSnapshot{
		entries: make([]*virtualEntry, 0, len(children)),
		byName:  make(map[string]*virtualEntry, len(children)),
		byLower: make(map[string]*virtualEntry, len(children)),
		byID:    make(map[string]*virtualEntry, len(children)),
	}
	usedLower := make(map[string]bool, len(children))

	for _, ch := range children {
		if ch == nil || ch.Trashed {
			continue
		}
		if isHiddenDriveJunk(ch.Name) {
			continue
		}

		ve := &virtualEntry{File: ch}
		baseName := sanitiseVirtualName(ch.Name)
		if baseName == "" {
			baseName = shortDriveID(ch.ID)
		}

		if spec, ok := ch.DefaultExportSpec(); ok {
			ve.IsExport = true
			ve.ExportSpec = spec
			if !strings.HasSuffix(strings.ToLower(baseName), spec.Extension) {
				baseName += spec.Extension
			}
		} else if !ch.IsFolder() && strings.HasPrefix(ch.MimeType, "application/vnd.google-apps.") {
			ve.IsSyntheticURL = true
			ve.SyntheticContent = buildSyntheticURLContent(ch)
			if !strings.HasSuffix(strings.ToLower(baseName), ".url.txt") {
				baseName += ".url.txt"
			}
		}

		vName := deduplicateVirtualName(baseName, ch.ID, ch.IsFolder(), usedLower)
		ve.VirtualName = vName
		lower := strings.ToLower(normNFCName(vName))
		usedLower[lower] = true

		snap.entries = append(snap.entries, ve)
		snap.byName[vName] = ve
		snap.byID[ch.ID] = ve
		if _, exists := snap.byLower[lower]; !exists {
			snap.byLower[lower] = ve
		}
	}

	sort.Slice(snap.entries, func(i, j int) bool {
		a, b := snap.entries[i], snap.entries[j]
		if a.File.IsFolder() != b.File.IsFolder() {
			return a.File.IsFolder()
		}
		la, lb := strings.ToLower(a.VirtualName), strings.ToLower(b.VirtualName)
		if la != lb {
			return la < lb
		}
		return a.VirtualName < b.VirtualName
	})

	return snap
}

func sanitiseVirtualName(name string) string {
	s := normNFCName(name)
	s = strings.ReplaceAll(s, "/", "\u2236")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.TrimSpace(s)
	if s == "." || s == ".." {
		return ""
	}
	return s
}

func shortDriveID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[len(id)-8:]
}

func deduplicateVirtualName(baseName, id string, isFolder bool, usedLower map[string]bool) string {
	if !usedLower[strings.ToLower(normNFCName(baseName))] {
		return baseName
	}
	suffix := " [" + shortDriveID(id) + "]"
	var candidate string
	if isFolder {
		candidate = baseName + suffix
	} else {
		ext := filepath.Ext(baseName)
		stem := strings.TrimSuffix(baseName, ext)
		candidate = stem + suffix + ext
	}
	if !usedLower[strings.ToLower(normNFCName(candidate))] {
		return candidate
	}
	if isFolder {
		return baseName + " [" + id + "]"
	}
	ext := filepath.Ext(baseName)
	stem := strings.TrimSuffix(baseName, ext)
	return stem + " [" + id + "]" + ext
}

func buildSyntheticURLContent(f *drive.File) []byte {
	link := f.WebViewLink
	if link == "" {
		link = "https://drive.google.com/file/d/" + f.ID + "/view"
	}
	return []byte(fmt.Sprintf("Name: %s\nType: %s\nDrive ID: %s\nURL: %s\n", f.Name, f.MimeType, f.ID, link))
}

// resolveVirtualPath walks relPath through the cached folder tree inside one account.
// Handles Unicode NFC/NFD equivalence and case-insensitive matching cleanly for macOS clients.
func (d *DriveFS) resolveVirtualPath(am AccountMount, relPath string) (*virtualEntry, string, error) {
	relPath = strings.Trim(path.Clean("/"+relPath), "/")
	if relPath == "" {
		mod := d.accountModTime(am.Account.Name)
		return &virtualEntry{
			VirtualName: am.Account.Name,
			File: &drive.File{
				ID:           am.Account.RootFolderID,
				Name:         am.Account.Name,
				MimeType:     drive.MimeFolder,
				ModifiedTime: mod,
			},
		}, "", nil
	}

	parts := strings.Split(relPath, "/")
	parentID := am.Account.RootFolderID
	var curr *virtualEntry

	for i, seg := range parts {
		snap, err := d.tree.GetDir(am.Account.Name, parentID)
		if err != nil {
			return nil, "", err
		}
		nfcSeg := normNFCName(seg)
		ent, ok := snap.byName[nfcSeg]
		if !ok {
			ent, ok = snap.byLower[strings.ToLower(nfcSeg)]
		}
		if !ok && i == len(parts)-1 {
			fullPath := d.fullWebDAVPath(am.Account.Name, relPath)
			if pc, found := d.pending.Get(fullPath); found {
				return &virtualEntry{
					VirtualName: pc.name,
					IsPending:   true,
					File: &drive.File{
						ID:           "pending:" + fullPath,
						Name:         pc.name,
						MimeType:     detectContentTypeForName(pc.name, ""),
						Size:         0,
						ModifiedTime: pc.modTime,
						Parents:      []string{pc.parentID},
					},
				}, parentID, nil
			}
		}
		if !ok {
			return nil, "", errNotFound
		}
		if i < len(parts)-1 {
			if !ent.File.IsFolder() {
				return nil, "", errNotFound
			}
			parentID = ent.File.ID
		} else {
			curr = ent
		}
	}
	return curr, parentID, nil
}

// resolveParentDir resolves the parent folder Drive ID and NFC-normalised leaf name.
func (d *DriveFS) resolveParentDir(am AccountMount, relPath string) (parentID, leafName string, err error) {
	relPath = strings.Trim(path.Clean("/"+relPath), "/")
	if relPath == "" {
		return "", "", errForbidden
	}
	dir := path.Dir(relPath)
	leafName = normNFCName(path.Base(relPath))
	if dir == "." || dir == "/" || dir == "" {
		return am.Account.RootFolderID, leafName, nil
	}
	parentEnt, _, err := d.resolveVirtualPath(am, dir)
	if err != nil {
		return "", "", err
	}
	if !parentEnt.File.IsFolder() {
		return "", "", errConflict
	}
	return parentEnt.File.ID, leafName, nil
}

func (d *DriveFS) accountModTime(account string) time.Time {
	if meta := d.tree.GetAccountMeta(account); !meta.lastSyncAt.IsZero() {
		return meta.lastSyncAt
	}
	return d.startTime
}

func (d *DriveFS) stableModTime(t time.Time) time.Time {
	if t.IsZero() {
		return d.startTime
	}
	return t.UTC()
}

func (d *DriveFS) computeQuota(account string) (avail, used int64) {
	if account != "" {
		q := d.tree.GetAccountMeta(account)
		if q.limit <= 0 {
			return unlimitedFallbackQuotaBytes, q.usage
		}
		if q.limit > q.usage {
			return q.limit - q.usage, q.usage
		}
		return 0, q.usage
	}
	var totalLimit, totalUsage int64
	hasUnlimited := false
	for name := range d.accounts {
		q := d.tree.GetAccountMeta(name)
		if q.limit <= 0 {
			hasUnlimited = true
		} else {
			totalLimit += q.limit
		}
		totalUsage += q.usage
	}
	if hasUnlimited {
		return unlimitedFallbackQuotaBytes, totalUsage
	}
	if totalLimit > totalUsage {
		return totalLimit - totalUsage, totalUsage
	}
	return 0, totalUsage
}

func (d *DriveFS) entryContentLength(am AccountMount, ve *virtualEntry) int64 {
	if ve == nil || ve.File == nil || ve.File.IsFolder() {
		return 0
	}
	if ve.IsPending {
		return 0
	}
	if ve.IsSyntheticURL {
		return int64(len(ve.SyntheticContent))
	}
	if ve.IsExport {
		key := exportCacheKey(am.Account.Name, ve.File)
		if n, ok := d.memCache.Len(key); ok {
			return n
		}
		if n, ok := d.diskCache.BlobSize(key); ok {
			return n
		}
		return 0
	}
	return ve.File.Size
}

func (d *DriveFS) entryContentType(ve *virtualEntry) string {
	if ve == nil || ve.File == nil {
		return "application/octet-stream"
	}
	if ve.IsSyntheticURL {
		return "text/plain; charset=utf-8"
	}
	if ve.IsExport {
		return ve.ExportSpec.MimeType
	}
	return detectContentTypeForName(ve.VirtualName, ve.File.MimeType)
}

func (d *DriveFS) entryETag(am AccountMount, ve *virtualEntry) string {
	if ve == nil || ve.File == nil {
		return ""
	}
	if ve.IsPending {
		return fmt.Sprintf(`"pending-%d"`, ve.File.ModifiedTime.UnixNano())
	}
	if ve.File.MD5 != "" {
		return fmt.Sprintf(`"%s-%d"`, ve.File.MD5, ve.File.Size)
	}
	mod := d.stableModTime(ve.File.ModifiedTime).UnixNano()
	sz := d.entryContentLength(am, ve)
	return fmt.Sprintf(`"%s-%x-%x"`, ve.File.ID, mod, sz)
}

func detectContentTypeForName(name, fallbackMime string) string {
	if fallbackMime != "" && !strings.HasPrefix(fallbackMime, "application/vnd.google-apps.") {
		return fallbackMime
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".md", ".markdown":
		return "text/markdown; charset=utf-8"
	case ".csv":
		return "text/csv; charset=utf-8"
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "text/yaml; charset=utf-8"
	case ".txt", ".log":
		return "text/plain; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	return "application/octet-stream"
}
