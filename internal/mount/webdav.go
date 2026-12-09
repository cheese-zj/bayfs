package mount

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

const (
	defaultMemCacheBytes  int64 = 128 * 1024 * 1024      // 128 MiB in-memory LRU
	defaultDiskCacheBytes int64 = 2 * 1024 * 1024 * 1024 // 2 GiB persistent disk cache
	defaultMaxUploadBytes int64 = 5 * 1024 * 1024 * 1024 // 5 GiB per upload
	uploadSpoolThreshold  int64 = 2 * 1024 * 1024        // spill uploads > 2 MiB to temp file
	maxSidecarUploadBytes int64 = 4 * 1024 * 1024        // cap single AppleDouble/.DS_Store sidecar
	maxPropfindResponses        = 10000                  // safety cap for Depth: infinity
)

var (
	errNotFound     = errors.New("not found")
	errForbidden    = errors.New("forbidden")
	errConflict     = errors.New("conflict")
	errStormBlocked = errors.New("download storm blocked")
)

// Options configures the local macOS-native WebDAV mount server.
type Options struct {
	ReadOnly          bool
	MaxFileBytes      int64         // optional per-file read cap (0 = unlimited streaming via chunked range cache)
	MaxUploadBytes    int64         // per-file upload cap (default 5 GiB)
	CacheMaxBytes     int64         // in-memory LRU blob/chunk cache cap (default 128 MiB)
	CacheDir          string        // persistent disk cache directory (empty disables disk cache)
	DiskCacheMaxBytes int64         // persistent disk cache cap (default 2 GiB when CacheDir is set; <0 disables)
	ChunkSize         int64         // aligned chunk size for large-file streaming (default 4 MiB)
	PrefetchChunks    int           // read-ahead chunks for sequential reads (default 2; <0 disables)
	FlushDebounce     time.Duration // debounce for coalescing 0-byte macOS creates (default 250ms)
	StormLimit        int           // max distinct remote file downloads per 10s window (default 40)
	BlockStorms       bool          // if true, returns 429 Too Many Requests when storm limit trips
	Logf              func(string, ...any)
}

// AccountMount binds one Google Drive account + pooled backend into the WebDAV tree.
type AccountMount struct {
	Account config.Account
	Backend drive.Backend
}

// DriveFS serves one or more Google Drive accounts over RFC 4918 / RFC 4331 WebDAV
// with zero-download PROPFIND/HEAD, 3-tier RAM+Disk+Range caching, singleflight
// deduplication, read-ahead prefetching, and macOS WebDAVFS/Finder compatibility.
type DriveFS struct {
	store     *index.Store
	accounts  map[string]AccountMount
	acctOrder []string
	single    string // non-empty when mounting a single account directly at "/"
	opts      Options
	startTime time.Time

	tree      *treeCache
	memCache  *memLRU
	diskCache *diskCache
	sidecars  *ephemeralSidecarStore
	locks     *lockManager
	pending   *pendingCreateStore

	blobSF  *singleflight[[]byte]
	chunkSF *singleflight[[]byte]

	chunkSize      int64
	prefetchChunks int
	prefetchSem    chan struct{}

	bgMu       sync.Mutex
	closed     bool
	prefetchWG sync.WaitGroup
	bgCtx      context.Context
	bgCancel   context.CancelFunc

	stormMu  sync.Mutex
	dlStamps []time.Time
}

// NewDriveFS constructs a DriveFS for one account (single-root) or multiple accounts.
func NewDriveFS(store *index.Store, mounts []AccountMount, opts Options) (*DriveFS, error) {
	if len(mounts) == 0 {
		return nil, errors.New("at least one account is required to mount")
	}
	if opts.CacheMaxBytes <= 0 {
		opts.CacheMaxBytes = defaultMemCacheBytes
	}
	if opts.MaxUploadBytes <= 0 {
		opts.MaxUploadBytes = defaultMaxUploadBytes
	}
	if opts.StormLimit <= 0 {
		opts.StormLimit = 40
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}

	chunkSize := opts.ChunkSize
	if chunkSize <= 0 {
		chunkSize = defaultChunkSizeBytes
	}
	prefetchChunks := opts.PrefetchChunks
	if prefetchChunks == 0 {
		prefetchChunks = defaultPrefetchChunks
	} else if prefetchChunks < 0 {
		prefetchChunks = 0
	}

	diskCap := opts.DiskCacheMaxBytes
	if opts.CacheDir != "" && diskCap == 0 {
		diskCap = defaultDiskCacheBytes
	}
	var dc *diskCache
	if opts.CacheDir != "" && diskCap > 0 {
		var err error
		dc, err = newDiskCache(opts.CacheDir, diskCap)
		if err != nil {
			return nil, err
		}
	}

	m := make(map[string]AccountMount, len(mounts))
	order := make([]string, 0, len(mounts))
	for _, am := range mounts {
		m[am.Account.Name] = am
		order = append(order, am.Account.Name)
	}
	sort.Strings(order)

	single := ""
	if len(mounts) == 1 {
		single = mounts[0].Account.Name
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())

	dfs := &DriveFS{
		store:          store,
		accounts:       m,
		acctOrder:      order,
		single:         single,
		opts:           opts,
		startTime:      time.Now().UTC().Truncate(time.Second),
		tree:           newTreeCache(store),
		memCache:       newMemLRU(opts.CacheMaxBytes),
		diskCache:      dc,
		sidecars:       newEphemeralSidecarStore(16*1024*1024, 2000),
		blobSF:         newSingleflight[[]byte](),
		chunkSF:        newSingleflight[[]byte](),
		chunkSize:      chunkSize,
		prefetchChunks: prefetchChunks,
		prefetchSem:    make(chan struct{}, maxPrefetchConcurrency),
		bgCtx:          bgCtx,
		bgCancel:       bgCancel,
	}
	dfs.pending = newPendingCreateStore(opts.FlushDebounce, dfs.flushPendingCreateToDrive)
	dfs.locks = newLockManager(func(expiredPath string) {
		dfs.pending.ResumeTimer(expiredPath)
	})
	return dfs, nil
}

// FlushPending synchronously commits any buffered 0-byte macOS file creates to Drive
// without closing the pending store (safe to call while the server is still serving).
func (d *DriveFS) FlushPending(ctx context.Context) error {
	if d == nil || d.pending == nil {
		return nil
	}
	return d.pending.FlushAll(ctx)
}

// Close flushes remaining pending writes, cancels and waits for background prefetches
// and disk-cache eviction workers, and releases idle backend connections.
func (d *DriveFS) Close() error {
	if d == nil {
		return nil
	}
	d.bgMu.Lock()
	if d.closed {
		d.bgMu.Unlock()
		return nil
	}
	d.closed = true
	d.bgMu.Unlock()

	flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := d.pending.Close(flushCtx)
	cancel()

	d.bgCancel()
	d.prefetchWG.Wait()
	d.diskCache.Close()

	for _, am := range d.accounts {
		if closer, ok := am.Backend.(interface{ CloseIdleConnections() }); ok {
			closer.CloseIdleConnections()
		}
	}
	return err
}

// InvalidateAccount drops cached folder listings and quota for accountName.
func (d *DriveFS) InvalidateAccount(accountName string) {
	if d != nil && d.tree != nil {
		d.tree.InvalidateAccount(accountName)
	}
}

// SyncAccount runs an incremental metadata sync reusing the mount's pooled Backend.
func (d *DriveFS) SyncAccount(ctx context.Context, accountName string) (*index.SyncStats, error) {
	am, ok := d.accounts[accountName]
	if !ok {
		return nil, fmt.Errorf("account %q is not mounted", accountName)
	}
	st, err := d.store.SyncAccount(ctx, am.Account.Name, am.Account.RootFolderID, am.Account.RootFolderName, am.Backend, false)
	if err != nil {
		return nil, err
	}
	if st.ChangesCount > 0 || st.Mode == "full" {
		d.tree.InvalidateAccount(am.Account.Name)
	}
	return st, nil
}

// SyncAll incrementally refreshes metadata for all mounted accounts.
func (d *DriveFS) SyncAll(ctx context.Context) (changed int, firstErr error) {
	for _, name := range d.acctOrder {
		if ctx.Err() != nil {
			return changed, ctx.Err()
		}
		st, err := d.SyncAccount(ctx, name)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("sync %s: %w", name, err)
			}
			continue
		}
		changed += st.ChangesCount
	}
	return changed, firstErr
}

// Accounts returns the mounted account configs in deterministic order.
func (d *DriveFS) Accounts() []config.Account {
	out := make([]config.Account, 0, len(d.acctOrder))
	for _, name := range d.acctOrder {
		out = append(out, d.accounts[name].Account)
	}
	return out
}

// NewHandler returns an RFC 4918 + RFC 4331 HTTP handler tuned for macOS WebDAVFS and Finder.
func NewHandler(dfs *DriveFS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dfs.serveHTTP(w, r)
	})
}

func (d *DriveFS) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if d.opts.ReadOnly {
		switch r.Method {
		case http.MethodOptions, http.MethodGet, http.MethodHead, "PROPFIND":
		default:
			w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND")
			http.Error(w, "Method Not Allowed (read-only mount)", http.StatusMethodNotAllowed)
			return
		}
	}

	switch r.Method {
	case http.MethodOptions:
		d.handleOptions(w, r)
	case "PROPFIND":
		d.handlePropfind(w, r)
	case http.MethodGet:
		d.handleGetOrHead(w, r, false)
	case http.MethodHead:
		d.handleGetOrHead(w, r, true)
	case http.MethodPut:
		d.handlePut(w, r)
	case "MKCOL":
		d.handleMkcol(w, r)
	case http.MethodDelete:
		d.handleDelete(w, r)
	case "MOVE":
		d.handleMove(w, r)
	case "COPY":
		d.handleCopy(w, r)
	case "LOCK":
		d.handleLock(w, r)
	case "UNLOCK":
		d.handleUnlock(w, r)
	case "PROPPATCH":
		d.handleProppatch(w, r)
	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

func writeLockCheckErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errPreconditionFailed) {
		http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
		return
	}
	http.Error(w, "Locked", http.StatusLocked)
}

func (d *DriveFS) fullWebDAVPath(account, relPath string) string {
	relPath = strings.Trim(path.Clean("/"+relPath), "/")
	if d.single != "" {
		if relPath == "" {
			return "/"
		}
		return "/" + relPath
	}
	if relPath == "" {
		return "/" + account
	}
	return "/" + account + "/" + relPath
}

// splitAccountPath maps a WebDAV path to (accountName, relPathInsideAccount, isMultiRoot).
func (d *DriveFS) splitAccountPath(raw string) (string, string, bool, error) {
	clean := strings.Trim(path.Clean("/"+raw), "/")
	if d.single != "" {
		return d.single, clean, false, nil
	}
	if clean == "" {
		return "", "", true, nil
	}
	parts := strings.SplitN(clean, "/", 2)
	acctName := parts[0]
	if _, ok := d.accounts[acctName]; !ok {
		return "", "", false, errNotFound
	}
	rel := ""
	if len(parts) == 2 {
		rel = parts[1]
	}
	return acctName, rel, false, nil
}

func (d *DriveFS) recordDownloadAndCheckStorm(pathHint string) error {
	d.stormMu.Lock()
	defer d.stormMu.Unlock()
	now := time.Now()
	cutoff := now.Add(-10 * time.Second)
	kept := d.dlStamps[:0]
	for _, ts := range d.dlStamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	d.dlStamps = kept

	if len(d.dlStamps) > d.opts.StormLimit {
		d.opts.Logf("WARNING: download storm detected (%d remote reads in 10s, latest %s). Prefer `agentdrive search` instead of scanning the mount.", len(d.dlStamps), pathHint)
		if d.opts.BlockStorms {
			return errStormBlocked
		}
	}
	return nil
}

// --- OPTIONS ---

func (d *DriveFS) handleOptions(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("MS-Author-Via", "DAV")
	if d.opts.ReadOnly {
		w.Header().Set("DAV", "1")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND")
	} else {
		w.Header().Set("DAV", "1, 2")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND, PROPPATCH, PUT, DELETE, MKCOL, MOVE, COPY, LOCK, UNLOCK")
	}
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusOK)
}

// --- PROPFIND (Zero-Download, Buffered Valid XML, RFC 4331 Quota, LockDiscovery) ---

type propfindReq struct {
	allProp  bool
	propName bool
	props    map[string]bool
}

func parsePropfindBody(r *http.Request) propfindReq {
	req := propfindReq{props: make(map[string]bool)}
	if r.Body == nil || r.ContentLength == 0 {
		req.allProp = true
		return req
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		req.allProp = true
		return req
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	propDepth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch el := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(el.Name.Local)
			if propDepth > 0 {
				if propDepth == 1 {
					req.props[local] = true
				}
				propDepth++
				continue
			}
			switch local {
			case "allprop":
				req.allProp = true
			case "propname":
				req.propName = true
			case "prop":
				propDepth = 1
			}
		case xml.EndElement:
			if propDepth > 0 {
				propDepth--
			}
		}
	}
	if !req.allProp && !req.propName && len(req.props) == 0 {
		req.allProp = true
	}
	return req
}

func (p propfindReq) wants(name string) bool {
	if p.allProp || p.propName {
		return true
	}
	return p.props[name]
}

type davResourceProps struct {
	href       string
	name       string
	isDir      bool
	size       int64
	modTime    time.Time
	etag       string
	mimeType   string
	hasQuota   bool
	quotaAvail int64
	quotaUsed  int64
}

func (d *DriveFS) handlePropfind(w http.ResponseWriter, r *http.Request) {
	depthStr := strings.ToLower(strings.TrimSpace(r.Header.Get("Depth")))
	depth := 1
	switch depthStr {
	case "0":
		depth = 0
	case "1":
		depth = 1
	case "", "infinity":
		depth = 2
	default:
		http.Error(w, "Invalid Depth header", http.StatusBadRequest)
		return
	}

	pf := parsePropfindBody(r)
	rawPath := r.URL.Path
	kind := classifyMacPath(rawPath)

	switch kind {
	case macKindVirtualMarker:
		res := davResourceProps{
			href:     path.Clean("/" + rawPath),
			name:     path.Base(rawPath),
			isDir:    false,
			size:     0,
			modTime:  d.startTime,
			etag:     `"marker-0"`,
			mimeType: "application/octet-stream",
		}
		d.writeMultistatus(w, []davResourceProps{res}, pf)
		return
	case macKindSystemJunk:
		http.NotFound(w, r)
		return
	case macKindSidecar:
		if d.opts.ReadOnly {
			http.NotFound(w, r)
			return
		}
		sz, mt, etag, ok := d.sidecars.Stat(rawPath)
		if !ok {
			http.NotFound(w, r)
			return
		}
		res := davResourceProps{
			href:     path.Clean("/" + rawPath),
			name:     path.Base(rawPath),
			isDir:    false,
			size:     sz,
			modTime:  mt,
			etag:     etag,
			mimeType: "application/octet-stream",
		}
		d.writeMultistatus(w, []davResourceProps{res}, pf)
		return
	}

	acctName, rel, isMultiRoot, err := d.splitAccountPath(rawPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	var results []davResourceProps
	if isMultiRoot {
		avail, used := d.computeQuota("")
		results = append(results, davResourceProps{
			href:       "/",
			name:       "",
			isDir:      true,
			modTime:    d.startTime,
			hasQuota:   true,
			quotaAvail: avail,
			quotaUsed:  used,
		})
		if depth >= 1 {
			for _, name := range d.acctOrder {
				am := d.accounts[name]
				aAvail, aUsed := d.computeQuota(name)
				results = append(results, davResourceProps{
					href:       "/" + name + "/",
					name:       name,
					isDir:      true,
					modTime:    d.accountModTime(name),
					hasQuota:   true,
					quotaAvail: aAvail,
					quotaUsed:  aUsed,
				})
				if depth >= 2 && len(results) < maxPropfindResponses {
					d.collectFolderProps(&results, am, am.Account.RootFolderID, "/"+name, depth-1)
				}
			}
		}
		d.writeMultistatus(w, results, pf)
		return
	}

	am := d.accounts[acctName]
	ve, _, err := d.resolveVirtualPath(am, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	baseHref := d.fullWebDAVPath(am.Account.Name, rel)
	results = append(results, d.buildResourceProps(am, ve, baseHref, rel == ""))
	if ve.File.IsFolder() && depth >= 1 {
		d.collectFolderProps(&results, am, ve.File.ID, baseHref, depth)
	}
	d.writeMultistatus(w, results, pf)
}

func (d *DriveFS) collectFolderProps(out *[]davResourceProps, am AccountMount, folderID, folderHref string, remainingDepth int) {
	if remainingDepth <= 0 || len(*out) >= maxPropfindResponses {
		return
	}
	snap, err := d.tree.GetDir(am.Account.Name, folderID)
	if err != nil {
		return
	}
	prefix := strings.TrimRight(folderHref, "/")
	seen := make(map[string]bool, len(snap.entries))

	for _, ch := range snap.entries {
		if len(*out) >= maxPropfindResponses {
			return
		}
		childHref := prefix + "/" + ch.VirtualName
		seen[strings.ToLower(normNFCName(ch.VirtualName))] = true
		*out = append(*out, d.buildResourceProps(am, ch, childHref, false))
		if ch.File.IsFolder() && remainingDepth > 1 {
			d.collectFolderProps(out, am, ch.File.ID, childHref, remainingDepth-1)
		}
	}

	for _, pe := range d.pending.ListInFolder(am.Account.Name, folderID) {
		if len(*out) >= maxPropfindResponses {
			return
		}
		if seen[strings.ToLower(normNFCName(pe.name))] {
			continue
		}
		ve := &virtualEntry{
			VirtualName: pe.name,
			IsPending:   true,
			File: &drive.File{
				ID:           "pending:" + pe.webdavPath,
				Name:         pe.name,
				MimeType:     detectContentTypeForName(pe.name, ""),
				Size:         0,
				ModifiedTime: pe.modTime,
				Parents:      []string{pe.parentID},
			},
		}
		*out = append(*out, d.buildResourceProps(am, ve, prefix+"/"+pe.name, false))
	}
}

func (d *DriveFS) buildResourceProps(am AccountMount, ve *virtualEntry, href string, isRoot bool) davResourceProps {
	isDir := ve.File.IsFolder()
	if isDir && !strings.HasSuffix(href, "/") {
		href += "/"
	}
	name := ve.VirtualName
	if href == "/" {
		name = ""
	}
	rp := davResourceProps{
		href:     href,
		name:     name,
		isDir:    isDir,
		modTime:  d.stableModTime(ve.File.ModifiedTime),
		mimeType: d.entryContentType(ve),
	}
	if isDir {
		if isRoot {
			rp.hasQuota = true
			rp.quotaAvail, rp.quotaUsed = d.computeQuota(am.Account.Name)
		}
	} else {
		rp.size = d.entryContentLength(am, ve)
		rp.etag = d.entryETag(am, ve)
	}
	return rp
}

func (d *DriveFS) writeMultistatus(w http.ResponseWriter, items []davResourceProps, pf propfindReq) {
	var buf bytes.Buffer
	buf.Grow(256 + len(items)*384)
	buf.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)

	for _, it := range items {
		buf.WriteString("<D:response><D:href>")
		writeEscapedXML(&buf, escapeWebDAVHref(it.href))
		buf.WriteString("</D:href><D:propstat><D:prop>")

		if pf.propName {
			buf.WriteString("<D:resourcetype/><D:displayname/><D:getlastmodified/><D:creationdate/>")
			if !it.isDir {
				buf.WriteString("<D:getcontentlength/><D:getcontenttype/><D:getetag/>")
			}
			if it.hasQuota {
				buf.WriteString("<D:quota-available-bytes/><D:quota-used-bytes/>")
			}
			if !d.opts.ReadOnly {
				buf.WriteString("<D:supportedlock/><D:lockdiscovery/>")
			}
		} else {
			if pf.wants("resourcetype") {
				if it.isDir {
					buf.WriteString("<D:resourcetype><D:collection/></D:resourcetype>")
				} else {
					buf.WriteString("<D:resourcetype/>")
				}
			}
			if pf.wants("displayname") {
				buf.WriteString("<D:displayname>")
				writeEscapedXML(&buf, it.name)
				buf.WriteString("</D:displayname>")
			}
			if pf.wants("getlastmodified") {
				buf.WriteString("<D:getlastmodified>")
				buf.WriteString(it.modTime.UTC().Format(http.TimeFormat))
				buf.WriteString("</D:getlastmodified>")
			}
			if pf.wants("creationdate") {
				buf.WriteString("<D:creationdate>")
				buf.WriteString(it.modTime.UTC().Format(time.RFC3339))
				buf.WriteString("</D:creationdate>")
			}
			if !it.isDir {
				if pf.wants("getcontentlength") {
					buf.WriteString("<D:getcontentlength>")
					buf.WriteString(strconv.FormatInt(it.size, 10))
					buf.WriteString("</D:getcontentlength>")
				}
				if pf.wants("getcontenttype") {
					buf.WriteString("<D:getcontenttype>")
					writeEscapedXML(&buf, it.mimeType)
					buf.WriteString("</D:getcontenttype>")
				}
				if pf.wants("getetag") && it.etag != "" {
					buf.WriteString("<D:getetag>")
					writeEscapedXML(&buf, it.etag)
					buf.WriteString("</D:getetag>")
				}
			}
			if it.hasQuota {
				if pf.wants("quota-available-bytes") || pf.wants("quota") {
					buf.WriteString("<D:quota-available-bytes>")
					buf.WriteString(strconv.FormatInt(it.quotaAvail, 10))
					buf.WriteString("</D:quota-available-bytes>")
				}
				if pf.wants("quota-used-bytes") || pf.wants("quota-used") {
					buf.WriteString("<D:quota-used-bytes>")
					buf.WriteString(strconv.FormatInt(it.quotaUsed, 10))
					buf.WriteString("</D:quota-used-bytes>")
				}
			}
			if !d.opts.ReadOnly && pf.wants("supportedlock") {
				buf.WriteString("<D:supportedlock><D:lockentry><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockentry></D:supportedlock>")
			}
			if !d.opts.ReadOnly && pf.wants("lockdiscovery") {
				if l, ok := d.locks.GetLock(it.href); ok {
					buf.WriteString("<D:lockdiscovery>")
					writeActiveLockXML(&buf, l)
					buf.WriteString("</D:lockdiscovery>")
				} else {
					buf.WriteString("<D:lockdiscovery/>")
				}
			}
		}

		buf.WriteString("</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>")
	}

	buf.WriteString("</D:multistatus>")
	payload := buf.Bytes()
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(payload)
}

func escapeWebDAVHref(p string) string {
	u := &url.URL{Path: p}
	return u.EscapedPath()
}

func writeEscapedXML(buf *bytes.Buffer, s string) {
	_ = xml.EscapeText(buf, []byte(s))
}

// --- GET & HEAD ---

func (d *DriveFS) handleGetOrHead(w http.ResponseWriter, r *http.Request, headOnly bool) {
	rawPath := r.URL.Path
	switch classifyMacPath(rawPath) {
	case macKindVirtualMarker:
		writeStaticFileHeaders(w, "application/octet-stream", `"marker-0"`, d.startTime, 0)
		w.WriteHeader(http.StatusOK)
		return
	case macKindSystemJunk:
		http.NotFound(w, r)
		return
	case macKindSidecar:
		if d.opts.ReadOnly {
			http.NotFound(w, r)
			return
		}
		data, mt, etag, ok := d.sidecars.Get(rawPath)
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveBytesWithRange(w, r, data, "application/octet-stream", etag, mt, headOnly)
		return
	}

	acctName, rel, isMultiRoot, err := d.splitAccountPath(rawPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if isMultiRoot {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	am := d.accounts[acctName]
	ve, _, err := d.resolveVirtualPath(am, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	d.serveDriveFile(w, r, am, ve, headOnly)
}

// --- PUT (Write-Coalescing, Disk-Spooled Large Uploads, Write-Through Cache Seeding) ---

func (d *DriveFS) handlePut(w http.ResponseWriter, r *http.Request) {
	rawPath := r.URL.Path
	cleanPath := path.Clean("/" + rawPath)

	if err := d.locks.Check(cleanPath, cleanPath, r.Header.Get("If"), r.Header.Get("Lock-Token")); err != nil {
		writeLockCheckErr(w, err)
		return
	}

	switch classifyMacPath(rawPath) {
	case macKindVirtualMarker, macKindSystemJunk:
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	case macKindSidecar:
		data, err := io.ReadAll(io.LimitReader(r.Body, maxSidecarUploadBytes+1))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if int64(len(data)) > maxSidecarUploadBytes {
			data = data[:maxSidecarUploadBytes]
		}
		etag, _ := d.sidecars.Put(cleanPath, data)
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusCreated)
		return
	}

	acctName, rel, isMultiRoot, err := d.splitAccountPath(rawPath)
	if err != nil {
		http.Error(w, "Conflict", http.StatusConflict)
		return
	}
	if isMultiRoot || rel == "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	am := d.accounts[acctName]
	if err := am.Account.RequireWrite(); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	existing, _, resolveErr := d.resolveVirtualPath(am, rel)
	if resolveErr == nil && existing != nil && !existing.IsPending {
		if existing.File.IsFolder() {
			http.Error(w, "Method Not Allowed (target is a folder)", http.StatusMethodNotAllowed)
			return
		}
		if existing.IsExport || existing.IsSyntheticURL {
			http.Error(w, "Forbidden (cannot overwrite native Google Workspace document with raw bytes)", http.StatusForbidden)
			return
		}
	}

	parentID, leafName, err := d.resolveParentDir(am, rel)
	if err != nil {
		if errors.Is(err, errNotFound) || errors.Is(err, errConflict) {
			http.Error(w, "Conflict (parent folder does not exist)", http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	// macOS webdavfs 0-byte create coalescing.
	if (resolveErr != nil || (existing != nil && existing.IsPending)) && r.ContentLength == 0 {
		pe, rerr := d.pending.Register(cleanPath, am.Account.Name, parentID, leafName, d.locks.IsLocked(cleanPath))
		if rerr != nil {
			http.Error(w, "Service Unavailable (mount shutting down)", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("ETag", fmt.Sprintf(`"pending-%d"`, pe.modTime.UnixNano()))
		w.WriteHeader(http.StatusCreated)
		return
	}

	// Claim any pending 0-byte create before reading body (waits if a timer flush is in flight).
	wasPending := d.pending.TakeForWrite(cleanPath)
	if wasPending {
		existing = nil
		resolveErr = errNotFound
	} else if existing != nil && existing.IsPending {
		existing, _, resolveErr = d.resolveVirtualPath(am, rel)
	}

	spool, err := d.spoolUploadBody(r.Body, d.opts.MaxUploadBytes)
	if err != nil {
		if errors.Is(err, errUploadTooLarge) {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, fmt.Sprintf("read upload body: %v", err), http.StatusBadRequest)
		return
	}
	defer spool.Cleanup()

	mt := detectContentTypeForName(leafName, "")
	var updated *drive.File
	existedBefore := resolveErr == nil && existing != nil && !existing.IsPending && !existing.File.IsFolder()
	if existedBefore {
		updated, err = am.Backend.UpdateContent(r.Context(), existing.File.ID, mt, spool.Reader())
	} else {
		updated, err = am.Backend.UploadNew(r.Context(), parentID, leafName, mt, spool.Reader())
	}
	if err != nil {
		d.opts.Logf("PUT %s failed: %v", cleanPath, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	_ = d.store.UpsertFile(am.Account.Name, updated)
	if existedBefore && existing != nil && existing.File != nil {
		d.memCache.Delete(blobCacheKey(am.Account.Name, existing.File))
	}
	if spool.tempFile != nil {
		tempPath := spool.DetachTempFile()
		d.seedReadCacheFromTempFile(am.Account.Name, updated, tempPath, spool.size)
	} else {
		d.seedReadCaches(am.Account.Name, updated, spool.memBytes)
	}
	d.tree.InvalidateFolder(am.Account.Name, parentID)

	ve := &virtualEntry{VirtualName: leafName, File: updated}
	w.Header().Set("ETag", d.entryETag(am, ve))
	if existedBefore {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}

var errUploadTooLarge = errors.New("upload exceeds mount max-upload-bytes limit")

type uploadSpool struct {
	memBytes []byte
	tempFile *os.File
	tempPath string
	size     int64
}

func (u *uploadSpool) Reader() io.Reader {
	if u.tempFile != nil {
		_, _ = u.tempFile.Seek(0, io.SeekStart)
		return u.tempFile
	}
	return bytes.NewReader(u.memBytes)
}

func (u *uploadSpool) DetachTempFile() string {
	if u.tempFile == nil {
		return ""
	}
	p := u.tempPath
	_ = u.tempFile.Close()
	u.tempFile = nil
	u.tempPath = ""
	return p
}

func (u *uploadSpool) Cleanup() {
	if u.tempFile != nil {
		_ = u.tempFile.Close()
		u.tempFile = nil
	}
	if u.tempPath != "" {
		_ = os.Remove(u.tempPath)
		u.tempPath = ""
	}
}

func (d *DriveFS) spoolUploadBody(r io.Reader, maxBytes int64) (*uploadSpool, error) {
	var mem bytes.Buffer
	buf := make([]byte, 32*1024)
	sp := &uploadSpool{}

	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			sp.size += int64(n)
			if maxBytes > 0 && sp.size > maxBytes {
				sp.Cleanup()
				return nil, fmt.Errorf("%w (%d bytes)", errUploadTooLarge, maxBytes)
			}
			if sp.tempFile == nil && sp.size > uploadSpoolThreshold {
				tf, err := d.diskCache.TempFile("upload-*")
				if err != nil {
					return nil, err
				}
				sp.tempFile = tf
				sp.tempPath = tf.Name()
				if mem.Len() > 0 {
					if _, werr := tf.Write(mem.Bytes()); werr != nil {
						sp.Cleanup()
						return nil, werr
					}
					mem.Reset()
				}
			}
			if sp.tempFile != nil {
				if _, werr := sp.tempFile.Write(buf[:n]); werr != nil {
					sp.Cleanup()
					return nil, werr
				}
			} else {
				mem.Write(buf[:n])
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			sp.Cleanup()
			return nil, rerr
		}
	}
	if sp.tempFile == nil {
		sp.memBytes = mem.Bytes()
	}
	return sp, nil
}

// --- MKCOL ---

func (d *DriveFS) handleMkcol(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > 0 {
		http.Error(w, "Unsupported Media Type", http.StatusUnsupportedMediaType)
		return
	}
	rawPath := r.URL.Path
	cleanPath := path.Clean("/" + rawPath)

	if err := d.locks.Check(cleanPath, cleanPath, r.Header.Get("If"), r.Header.Get("Lock-Token")); err != nil {
		writeLockCheckErr(w, err)
		return
	}

	// Reject /.Trashes and system junk dirs with 403 so Finder uses WebDAV DELETE (Google Drive Trash).
	if classifyMacPath(rawPath) != macKindNormal {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	acctName, rel, isMultiRoot, err := d.splitAccountPath(rawPath)
	if err != nil {
		http.Error(w, "Conflict", http.StatusConflict)
		return
	}
	if isMultiRoot || rel == "" {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	am := d.accounts[acctName]
	if err := am.Account.RequireWrite(); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	if _, _, err := d.resolveVirtualPath(am, rel); err == nil {
		http.Error(w, "Method Not Allowed (already exists)", http.StatusMethodNotAllowed)
		return
	}

	parentID, leafName, err := d.resolveParentDir(am, rel)
	if err != nil {
		if errors.Is(err, errNotFound) || errors.Is(err, errConflict) {
			http.Error(w, "Conflict (parent folder does not exist)", http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	fld, err := am.Backend.EnsureFolder(r.Context(), parentID, leafName)
	if err != nil {
		d.opts.Logf("MKCOL %s failed: %v", cleanPath, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	_ = d.store.UpsertFile(am.Account.Name, fld)
	d.tree.InvalidateFolder(am.Account.Name, parentID)
	w.WriteHeader(http.StatusCreated)
}

// --- DELETE (Reversible Google Drive Trash + Recursive SQLite Update) ---

func (d *DriveFS) handleDelete(w http.ResponseWriter, r *http.Request) {
	rawPath := r.URL.Path
	cleanPath := path.Clean("/" + rawPath)

	if err := d.locks.Check(cleanPath, cleanPath, r.Header.Get("If"), r.Header.Get("Lock-Token")); err != nil {
		writeLockCheckErr(w, err)
		return
	}

	switch classifyMacPath(rawPath) {
	case macKindVirtualMarker:
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	case macKindSystemJunk:
		http.NotFound(w, r)
		return
	case macKindSidecar:
		d.locks.ReleasePath(cleanPath)
		if d.sidecars.Delete(cleanPath) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
		return
	}

	acctName, rel, isMultiRoot, err := d.splitAccountPath(rawPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if isMultiRoot || rel == "" {
		http.Error(w, "Forbidden (cannot delete root)", http.StatusForbidden)
		return
	}
	am := d.accounts[acctName]
	if err := am.Account.RequireWrite(); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	// Cancel an unflushed pending 0-byte create without touching Google Drive.
	if d.pending.Cancel(cleanPath) {
		d.locks.ReleasePath(cleanPath)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	ve, parentID, err := d.resolveVirtualPath(am, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// Cancel any pending child timers BEFORE trashing a folder so no timer can upload
	// into an already-trashed folder mid-RPC.
	if ve.File.IsFolder() {
		d.pending.CancelPrefix(cleanPath)
	}

	if err := am.Backend.Trash(r.Context(), ve.File.ID); err != nil {
		d.opts.Logf("DELETE %s failed: %v", cleanPath, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	_ = d.store.MarkTrashed(am.Account.Name, ve.File.ID)
	d.memCache.Delete(blobCacheKey(am.Account.Name, ve.File))
	if ve.File.IsFolder() {
		d.locks.ReleasePrefix(cleanPath)
		d.tree.InvalidateAccount(am.Account.Name)
	} else {
		d.locks.ReleasePath(cleanPath)
		d.tree.InvalidateFolder(am.Account.Name, parentID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- MOVE (RFC 4918 Overwrite defaults to "T", Move-Before-Trash, Case-Only Rename, Google Doc Protection) ---

func parseDestinationPath(r *http.Request) (string, error) {
	raw := strings.TrimSpace(r.Header.Get("Destination"))
	if raw == "" {
		return "", errors.New("missing Destination header")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Host != "" && r.Host != "" && !strings.EqualFold(u.Host, r.Host) {
		return "", errors.New("cross-host destination not supported")
	}
	return path.Clean("/" + u.Path), nil
}

func parseOverwriteHeader(r *http.Request) bool {
	ov := strings.TrimSpace(r.Header.Get("Overwrite"))
	return !strings.EqualFold(ov, "F")
}

func (d *DriveFS) handleMove(w http.ResponseWriter, r *http.Request) {
	srcPath := path.Clean("/" + r.URL.Path)
	dstPath, err := parseDestinationPath(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if srcPath == dstPath {
		http.Error(w, "Forbidden (source and destination are identical)", http.StatusForbidden)
		return
	}
	normSrc := normLookupPath(srcPath)
	normDst := normLookupPath(dstPath)
	if normDst != normSrc && strings.HasPrefix(normDst+"/", normSrc+"/") {
		http.Error(w, "Forbidden (cannot move folder into itself)", http.StatusForbidden)
		return
	}

	ifHdr := r.Header.Get("If")
	tokHdr := r.Header.Get("Lock-Token")
	if err := d.locks.Check(srcPath, srcPath, ifHdr, tokHdr); err != nil {
		writeLockCheckErr(w, err)
		return
	}
	if normSrc != normDst {
		if err := d.locks.Check(dstPath, srcPath, ifHdr, tokHdr); err != nil {
			writeLockCheckErr(w, err)
			return
		}
	}

	srcKind := classifyMacPath(srcPath)
	dstKind := classifyMacPath(dstPath)
	if srcKind == macKindSidecar && dstKind == macKindSidecar {
		if d.sidecars.Move(srcPath, dstPath) {
			d.locks.MoveLock(srcPath, dstPath)
			w.WriteHeader(http.StatusCreated)
			return
		}
		http.NotFound(w, r)
		return
	}
	if srcKind != macKindNormal || dstKind != macKindNormal {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	srcAcct, srcRel, srcMulti, err := d.splitAccountPath(srcPath)
	if err != nil || srcMulti || srcRel == "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	dstAcct, dstRel, dstMulti, err := d.splitAccountPath(dstPath)
	if err != nil || dstMulti || dstRel == "" || srcAcct != dstAcct {
		http.Error(w, "Forbidden (cannot move across accounts)", http.StatusForbidden)
		return
	}

	am := d.accounts[srcAcct]
	if err := am.Account.RequireWrite(); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	// Ensure any pending 0-byte create at or beneath source is flushed before moving.
	if err := d.pending.FlushPrefix(r.Context(), srcPath); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	srcEnt, srcParentID, err := d.resolveVirtualPath(am, srcRel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if srcEnt.IsExport || srcEnt.IsSyntheticURL {
		http.Error(w, "Forbidden (cannot rename/move native Google Workspace document via WebDAV)", http.StatusForbidden)
		return
	}

	dstParentID, dstLeaf, err := d.resolveParentDir(am, dstRel)
	if err != nil {
		http.Error(w, "Conflict (destination parent does not exist)", http.StatusConflict)
		return
	}

	overwrite := parseOverwriteHeader(r)
	existed := false
	var dstToTrash *virtualEntry

	if dstEnt, _, derr := d.resolveVirtualPath(am, dstRel); derr == nil && dstEnt != nil {
		// Case-only rename (e.g. readme.md -> README.md) resolves to the same Drive file ID;
		// allow it even when Overwrite: F!
		if dstEnt.File.ID != srcEnt.File.ID {
			if !overwrite {
				http.Error(w, "Precondition Failed (destination exists)", http.StatusPreconditionFailed)
				return
			}
			if dstEnt.IsExport || dstEnt.IsSyntheticURL {
				http.Error(w, "Forbidden (cannot overwrite native Google Workspace document via MOVE)", http.StatusForbidden)
				return
			}
			existed = true
			if dstEnt.IsPending {
				d.pending.Cancel(dstPath)
			} else {
				dstToTrash = dstEnt
			}
		}
	}

	// Use the exact parent we walked from (handling multi-parent files safely).
	origParentID := srcParentID
	if origParentID == "" && len(srcEnt.File.Parents) > 0 {
		origParentID = srcEnt.File.Parents[0]
	}

	// Execute Move BEFORE trashing any overwritten destination (Drive allows temporary
	// same-name siblings by ID), so a failed Move never loses the existing destination!
	updated, err := am.Backend.Move(r.Context(), srcEnt.File.ID, dstParentID, origParentID, dstLeaf)
	if err != nil {
		d.opts.Logf("MOVE %s -> %s failed: %v", srcPath, dstPath, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	if dstToTrash != nil {
		if dstToTrash.File.IsFolder() {
			d.pending.CancelPrefix(dstPath)
		}
		if terr := am.Backend.Trash(r.Context(), dstToTrash.File.ID); terr != nil {
			d.opts.Logf("MOVE %s -> %s: warning trashing overwritten %s: %v", srcPath, dstPath, dstToTrash.File.ID, terr)
		} else {
			_ = d.store.MarkTrashed(am.Account.Name, dstToTrash.File.ID)
			d.memCache.Delete(blobCacheKey(am.Account.Name, dstToTrash.File))
		}
	}

	_ = d.store.UpsertFile(am.Account.Name, updated)
	d.locks.MoveLock(srcPath, dstPath)
	if srcEnt.File.IsFolder() || (dstToTrash != nil && dstToTrash.File.IsFolder()) {
		d.tree.InvalidateAccount(am.Account.Name)
	} else {
		d.tree.InvalidateFolder(am.Account.Name, srcParentID)
		if dstParentID != srcParentID {
			d.tree.InvalidateFolder(am.Account.Name, dstParentID)
		}
	}

	if existed {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}

// --- COPY ---

func (d *DriveFS) handleCopy(w http.ResponseWriter, r *http.Request) {
	srcPath := path.Clean("/" + r.URL.Path)
	dstPath, err := parseDestinationPath(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	normSrc := normLookupPath(srcPath)
	normDst := normLookupPath(dstPath)
	if normSrc == normDst {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if err := d.locks.Check(dstPath, srcPath, r.Header.Get("If"), r.Header.Get("Lock-Token")); err != nil {
		writeLockCheckErr(w, err)
		return
	}
	if classifyMacPath(srcPath) != macKindNormal || classifyMacPath(dstPath) != macKindNormal {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	srcAcct, srcRel, srcMulti, err := d.splitAccountPath(srcPath)
	if err != nil || srcMulti || srcRel == "" {
		http.NotFound(w, r)
		return
	}
	dstAcct, dstRel, dstMulti, err := d.splitAccountPath(dstPath)
	if err != nil || dstMulti || dstRel == "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	srcAM := d.accounts[srcAcct]
	dstAM := d.accounts[dstAcct]
	if err := dstAM.Account.RequireWrite(); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	// Flush any pending 0-byte creates at/under source before reading.
	if err := d.pending.FlushPrefix(r.Context(), srcPath); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	srcEnt, _, err := d.resolveVirtualPath(srcAM, srcRel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	dstParentID, dstLeaf, err := d.resolveParentDir(dstAM, dstRel)
	if err != nil {
		http.Error(w, "Conflict", http.StatusConflict)
		return
	}

	overwrite := parseOverwriteHeader(r)
	existed := false
	var existingDstID string
	var dstToTrash *virtualEntry

	if dstEnt, _, derr := d.resolveVirtualPath(dstAM, dstRel); derr == nil && dstEnt != nil {
		if dstAcct == srcAcct && dstEnt.File.ID == srcEnt.File.ID {
			http.Error(w, "Forbidden (cannot copy resource onto itself)", http.StatusForbidden)
			return
		}
		if !overwrite {
			http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
			return
		}
		if dstEnt.IsExport || dstEnt.IsSyntheticURL {
			http.Error(w, "Forbidden (cannot overwrite native Google Workspace document)", http.StatusForbidden)
			return
		}
		existed = true
		if dstEnt.IsPending {
			d.pending.Cancel(dstPath)
		} else if srcEnt.File.IsFolder() || dstEnt.File.IsFolder() {
			// Replace folder or mismatched file/folder cleanly per RFC 4918 §9.8.4.
			dstToTrash = dstEnt
		} else {
			existingDstID = dstEnt.File.ID
		}
	}

	if srcEnt.File.IsFolder() {
		if strings.HasPrefix(normDst+"/", normSrc+"/") {
			http.Error(w, "Forbidden (cannot copy folder into itself)", http.StatusForbidden)
			return
		}
		if dstToTrash != nil {
			d.pending.CancelPrefix(dstPath)
			if err := dstAM.Backend.Trash(r.Context(), dstToTrash.File.ID); err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			_ = d.store.MarkTrashed(dstAM.Account.Name, dstToTrash.File.ID)
		}
		recursive := !strings.EqualFold(strings.TrimSpace(r.Header.Get("Depth")), "0")
		if err := d.copyFolderRecursive(r.Context(), srcAM, dstAM, srcEnt.File.ID, dstParentID, dstLeaf, recursive); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		d.tree.InvalidateAccount(dstAM.Account.Name)
		if existed {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusCreated)
		}
		return
	}

	if dstToTrash != nil {
		d.pending.CancelPrefix(dstPath)
		if err := dstAM.Backend.Trash(r.Context(), dstToTrash.File.ID); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		_ = d.store.MarkTrashed(dstAM.Account.Name, dstToTrash.File.ID)
	}

	var reader io.Reader
	var closer io.Closer
	switch {
	case srcEnt.IsSyntheticURL:
		reader = bytes.NewReader(srcEnt.SyntheticContent)
	case srcEnt.IsExport:
		data, err := d.getOrExportDoc(srcAM, srcEnt)
		if err != nil {
			d.writeReadError(w, err)
			return
		}
		reader = bytes.NewReader(data)
	default:
		rc, _, err := srcAM.Backend.OpenDownload(r.Context(), srcEnt.File.ID, 0, -1)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		reader = rc
		closer = rc
	}
	if closer != nil {
		defer closer.Close()
	}

	mt := detectContentTypeForName(dstLeaf, srcEnt.File.MimeType)
	var updated *drive.File
	if existingDstID != "" {
		updated, err = dstAM.Backend.UpdateContent(r.Context(), existingDstID, mt, reader)
	} else {
		updated, err = dstAM.Backend.UploadNew(r.Context(), dstParentID, dstLeaf, mt, reader)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	_ = d.store.UpsertFile(dstAM.Account.Name, updated)
	if dstToTrash != nil && dstToTrash.File.IsFolder() {
		d.tree.InvalidateAccount(dstAM.Account.Name)
	} else {
		d.tree.InvalidateFolder(dstAM.Account.Name, dstParentID)
	}
	if existed {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}

func (d *DriveFS) copyFolderRecursive(ctx context.Context, srcAM, dstAM AccountMount, srcFolderID, dstParentID, dstName string, recursive bool) error {
	fld, err := dstAM.Backend.EnsureFolder(ctx, dstParentID, dstName)
	if err != nil {
		return err
	}
	_ = d.store.UpsertFile(dstAM.Account.Name, fld)
	if !recursive {
		return nil
	}
	snap, err := d.tree.GetDir(srcAM.Account.Name, srcFolderID)
	if err != nil {
		return err
	}
	for _, ch := range snap.entries {
		if ch.File.IsFolder() {
			if err := d.copyFolderRecursive(ctx, srcAM, dstAM, ch.File.ID, fld.ID, ch.VirtualName, true); err != nil {
				return err
			}
			continue
		}
		var reader io.Reader
		var closer io.Closer
		switch {
		case ch.IsSyntheticURL:
			reader = bytes.NewReader(ch.SyntheticContent)
		case ch.IsExport:
			data, err := d.getOrExportDoc(srcAM, ch)
			if err != nil {
				return err
			}
			reader = bytes.NewReader(data)
		default:
			rc, _, err := srcAM.Backend.OpenDownload(ctx, ch.File.ID, 0, -1)
			if err != nil {
				return err
			}
			reader = rc
			closer = rc
		}
		created, uerr := dstAM.Backend.UploadNew(ctx, fld.ID, ch.VirtualName, detectContentTypeForName(ch.VirtualName, ch.File.MimeType), reader)
		if closer != nil {
			_ = closer.Close()
		}
		if uerr != nil {
			return uerr
		}
		_ = d.store.UpsertFile(dstAM.Account.Name, created)
	}
	return nil
}

// --- LOCK & UNLOCK ---

func (d *DriveFS) handleLock(w http.ResponseWriter, r *http.Request) {
	rawPath := r.URL.Path
	cleanPath := path.Clean("/" + rawPath)
	timeout := parseLockTimeout(r.Header.Get("Timeout"))

	body, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))

	// Empty body = lock refresh per RFC 4918 §9.10.2.
	if len(bytes.TrimSpace(body)) == 0 {
		l, err := d.locks.Refresh(cleanPath, r.Header.Get("If"), timeout)
		if err != nil {
			http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
			return
		}
		writeLockResponse(w, http.StatusOK, l)
		return
	}

	if bytes.Contains(bytes.ToLower(body), []byte("<shared")) || bytes.Contains(bytes.ToLower(body), []byte(":shared")) {
		http.Error(w, "Not Implemented (shared locks unsupported)", http.StatusNotImplemented)
		return
	}
	ownerHref, ownerText := extractLockOwner(body)

	switch classifyMacPath(rawPath) {
	case macKindVirtualMarker, macKindSystemJunk:
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	case macKindSidecar:
		created := false
		if _, _, _, ok := d.sidecars.Stat(cleanPath); !ok {
			d.sidecars.Put(cleanPath, nil)
			created = true
		}
		l, err := d.locks.Lock(cleanPath, ownerHref, ownerText, timeout)
		if err != nil {
			http.Error(w, "Locked", http.StatusLocked)
			return
		}
		code := http.StatusOK
		if created {
			code = http.StatusCreated
		}
		writeLockResponse(w, code, l)
		return
	}

	acctName, rel, isMultiRoot, err := d.splitAccountPath(rawPath)
	if err != nil || isMultiRoot || rel == "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	am := d.accounts[acctName]
	if err := am.Account.RequireWrite(); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	created := false
	if _, _, err := d.resolveVirtualPath(am, rel); err != nil {
		parentID, leafName, perr := d.resolveParentDir(am, rel)
		if perr != nil {
			http.Error(w, "Conflict (parent folder does not exist)", http.StatusConflict)
			return
		}
		if _, rerr := d.pending.Register(cleanPath, am.Account.Name, parentID, leafName, true); rerr != nil {
			http.Error(w, "Service Unavailable (mount shutting down)", http.StatusServiceUnavailable)
			return
		}
		created = true
	} else {
		d.pending.PauseTimer(cleanPath)
	}

	l, err := d.locks.Lock(cleanPath, ownerHref, ownerText, timeout)
	if err != nil {
		http.Error(w, "Locked", http.StatusLocked)
		return
	}
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	writeLockResponse(w, code, l)
}

func (d *DriveFS) handleUnlock(w http.ResponseWriter, r *http.Request) {
	cleanPath := path.Clean("/" + r.URL.Path)
	lockedPath, err := d.locks.Unlock(cleanPath, r.Header.Get("Lock-Token"))
	if err != nil {
		http.Error(w, "Conflict (no such lock)", http.StatusConflict)
		return
	}
	// If a 0-byte pending placeholder was locked and unlocked without a real PUT (e.g. touch),
	// persist it cleanly to Drive now and propagate any Drive upload error.
	if _, isPend := d.pending.Get(lockedPath); isPend {
		if ferr := d.pending.FlushPath(r.Context(), lockedPath); ferr != nil {
			http.Error(w, ferr.Error(), http.StatusBadGateway)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// extractLockOwner safely parses <owner><href>...</href></owner> or <owner>text</owner>
// regardless of the client's XML namespace prefix (D:, A:, ns0:, etc.).
func extractLockOwner(body []byte) (ownerHref, ownerText string) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	inOwner := false
	ownerDepth := 0
	inHref := false
	var hrefBuf, textBuf strings.Builder

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if !inOwner && strings.EqualFold(t.Name.Local, "owner") {
				inOwner = true
				ownerDepth = 1
				continue
			}
			if inOwner {
				ownerDepth++
				if strings.EqualFold(t.Name.Local, "href") {
					inHref = true
				}
			}
		case xml.EndElement:
			if inOwner {
				if inHref && strings.EqualFold(t.Name.Local, "href") {
					inHref = false
				}
				ownerDepth--
				if ownerDepth == 0 {
					return strings.TrimSpace(hrefBuf.String()), strings.TrimSpace(textBuf.String())
				}
			}
		case xml.CharData:
			if inHref {
				hrefBuf.Write(t)
			} else if inOwner {
				textBuf.Write(t)
			}
		}
	}
	return strings.TrimSpace(hrefBuf.String()), strings.TrimSpace(textBuf.String())
}

func writeActiveLockXML(buf *bytes.Buffer, l davLock) {
	secs := int64(l.Timeout.Seconds())
	if secs <= 0 {
		secs = 600
	}
	buf.WriteString(`<D:activelock><D:locktype><D:write/></D:locktype><D:lockscope><D:exclusive/></D:lockscope><D:depth>0</D:depth>`)
	if l.OwnerHref != "" {
		buf.WriteString(`<D:owner><D:href>`)
		writeEscapedXML(buf, l.OwnerHref)
		buf.WriteString(`</D:href></D:owner>`)
	} else if l.OwnerText != "" {
		buf.WriteString(`<D:owner>`)
		writeEscapedXML(buf, l.OwnerText)
		buf.WriteString(`</D:owner>`)
	}
	buf.WriteString(`<D:timeout>Second-`)
	buf.WriteString(strconv.FormatInt(secs, 10))
	buf.WriteString(`</D:timeout><D:locktoken><D:href>`)
	writeEscapedXML(buf, l.Token)
	buf.WriteString(`</D:href></D:locktoken></D:activelock>`)
}

func writeLockResponse(w http.ResponseWriter, statusCode int, l davLock) {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:prop xmlns:D="DAV:"><D:lockdiscovery>`)
	writeActiveLockXML(&buf, l)
	buf.WriteString(`</D:lockdiscovery></D:prop>`)

	payload := buf.Bytes()
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Lock-Token", "<"+l.Token+">")
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(statusCode)
	_, _ = w.Write(payload)
}

// --- PROPPATCH (Safe — Never Truncates or Overwrites Drive File Bytes!) ---

func (d *DriveFS) handleProppatch(w http.ResponseWriter, r *http.Request) {
	rawPath := r.URL.Path
	cleanPath := path.Clean("/" + rawPath)

	if err := d.locks.Check(cleanPath, cleanPath, r.Header.Get("If"), r.Header.Get("Lock-Token")); err != nil {
		writeLockCheckErr(w, err)
		return
	}

	switch classifyMacPath(rawPath) {
	case macKindVirtualMarker, macKindSystemJunk:
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	case macKindSidecar:
		if _, _, _, ok := d.sidecars.Stat(cleanPath); !ok {
			http.NotFound(w, r)
			return
		}
	default:
		acctName, rel, isMultiRoot, err := d.splitAccountPath(rawPath)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if !isMultiRoot {
			am := d.accounts[acctName]
			if err := am.Account.RequireWrite(); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			if _, _, err := d.resolveVirtualPath(am, rel); err != nil {
				http.NotFound(w, r)
				return
			}
		}
	}

	raw, _ := io.ReadAll(io.LimitReader(r.Body, 128*1024))
	var propNames []xml.Name
	dec := xml.NewDecoder(bytes.NewReader(raw))
	propDepth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch el := tok.(type) {
		case xml.StartElement:
			if propDepth == 0 && strings.EqualFold(el.Name.Local, "prop") {
				propDepth = 1
			} else if propDepth > 0 {
				if propDepth == 1 {
					propNames = append(propNames, el.Name)
				}
				propDepth++
			}
		case xml.EndElement:
			if propDepth > 0 {
				propDepth--
			}
		}
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>`)
	writeEscapedXML(&buf, escapeWebDAVHref(cleanPath))
	buf.WriteString(`</D:href><D:propstat><D:prop>`)
	for _, pn := range propNames {
		if pn.Space == "" || pn.Space == "DAV:" {
			buf.WriteString("<D:")
			buf.WriteString(pn.Local)
			buf.WriteString("/>")
		} else {
			buf.WriteString("<")
			buf.WriteString(pn.Local)
			buf.WriteString(` xmlns="`)
			writeEscapedXML(&buf, pn.Space)
			buf.WriteString(`"/>`)
		}
	}
	buf.WriteString(`</D:prop><D:status>HTTP/1.1 403 Forbidden</D:status></D:propstat></D:response></D:multistatus>`)

	payload := buf.Bytes()
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(payload)
}
