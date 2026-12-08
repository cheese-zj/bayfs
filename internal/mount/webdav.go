package mount

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jameszhao/agentdrive/internal/config"
	"github.com/jameszhao/agentdrive/internal/drive"
	"github.com/jameszhao/agentdrive/internal/index"
	"golang.org/x/net/webdav"
)

// Options configures the local WebDAV mount server.
type Options struct {
	ReadOnly     bool
	MaxFileBytes int64         // safety cap per downloaded blob (default 250 MB)
	CacheMaxBytes int64        // in-memory LRU blob cache cap (default 128 MB)
	StormLimit   int           // max distinct remote downloads per 10s window before warning/blocking (0 = default 40)
	BlockStorms  bool          // if true, returns ErrPermission when storm limit trips
	Logf         func(string, ...any)
}

// AccountMount binds one Google Drive account + backend into the WebDAV tree.
type AccountMount struct {
	Account config.Account
	Backend drive.Backend
}

// DriveFS implements webdav.FileSystem over one or more Google Drive accounts backed by SQLite metadata.
type DriveFS struct {
	store    *index.Store
	accounts map[string]AccountMount // accountName -> AccountMount
	single   string                  // non-empty when mounting a single account directly at "/"
	opts     Options

	cacheMu    sync.Mutex
	cache      map[string]*cacheEntry
	cacheBytes int64

	stormMu   sync.Mutex
	dlStamps  []time.Time
}

type cacheEntry struct {
	key      string
	data     []byte
	lastUsed time.Time
}

// NewDriveFS builds a WebDAV virtual filesystem for one account (singleRoot=true) or multi-account tree.
func NewDriveFS(store *index.Store, mounts []AccountMount, opts Options) (*DriveFS, error) {
	if len(mounts) == 0 {
		return nil, errors.New("at least one account is required to mount")
	}
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = 250 * 1024 * 1024
	}
	if opts.CacheMaxBytes <= 0 {
		opts.CacheMaxBytes = 128 * 1024 * 1024
	}
	if opts.StormLimit <= 0 {
		opts.StormLimit = 40
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}

	m := make(map[string]AccountMount, len(mounts))
	for _, am := range mounts {
		m[am.Account.Name] = am
	}
	single := ""
	if len(mounts) == 1 {
		single = mounts[0].Account.Name
	}

	return &DriveFS{
		store:    store,
		accounts: m,
		single:   single,
		opts:     opts,
		cache:    make(map[string]*cacheEntry),
	}, nil
}

type stormCtxKey struct{}

// NewHandler wraps DriveFS in a standard WebDAV HTTP handler with proper 429 storm reporting.
func NewHandler(dfs *DriveFS) http.Handler {
	base := &webdav.Handler{
		FileSystem: dfs,
		LockSystem: webdav.NewMemLS(),
		Logger: func(r *http.Request, err error) {
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				dfs.opts.Logf("webdav %s %s: %v", r.Method, r.URL.Path, err)
			}
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tripped := false
		r2 := r.WithContext(context.WithValue(r.Context(), stormCtxKey{}, &tripped))
		sw := &stormAwareWriter{ResponseWriter: w, tripped: &tripped}
		base.ServeHTTP(sw, r2)
		if tripped && !sw.wroteDirect {
			http.Error(w, "agentdrive mount storm guard tripped: use `agentdrive search` instead of scanning the mount", http.StatusTooManyRequests)
		}
	})
}

// stormAwareWriter streams normal responses directly without buffering, while suppressing
// webdav's misleading 404 when the storm guard tripped during OpenFile.
type stormAwareWriter struct {
	http.ResponseWriter
	tripped     *bool
	wroteDirect bool
}

func (s *stormAwareWriter) WriteHeader(code int) {
	if *s.tripped {
		return
	}
	s.wroteDirect = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *stormAwareWriter) Write(p []byte) (int, error) {
	if *s.tripped {
		return len(p), nil
	}
	s.wroteDirect = true
	return s.ResponseWriter.Write(p)
}

func isMacJunk(name string) bool {
	base := path.Base(name)
	if base == ".DS_Store" || base == ".Spotlight-V100" || base == ".Trashes" || base == ".fseventsd" || base == ".TemporaryItems" || base == "._.DS_Store" {
		return true
	}
	return strings.HasPrefix(base, "._")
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
		return "", "", false, os.ErrNotExist
	}
	rel := ""
	if len(parts) == 2 {
		rel = parts[1]
	}
	return acctName, rel, false, nil
}

// resolveFile resolves relPath inside an account, also matching auto-exported Google Doc extensions (.md/.csv/.txt/.svg).
func (d *DriveFS) resolveFile(am AccountMount, relPath string) (*drive.File, bool, error) {
	if relPath == "" {
		return &drive.File{
			ID:           am.Account.RootFolderID,
			Name:         am.Account.Name,
			MimeType:     drive.MimeFolder,
			ModifiedTime: time.Now().UTC(),
		}, false, nil
	}
	if f, err := d.store.ResolvePath(am.Account.Name, am.Account.RootFolderID, relPath); err == nil {
		_, isExp := f.DefaultExportSpec()
		return f, isExp, nil
	}

	// Check if leaf matches an exported Google Workspace document (e.g. "Brief.md" -> "Brief").
	dir := path.Dir(relPath)
	base := path.Base(relPath)
	parentID := am.Account.RootFolderID
	if dir != "." && dir != "/" && dir != "" {
		parent, err := d.store.ResolvePath(am.Account.Name, am.Account.RootFolderID, dir)
		if err != nil {
			return nil, false, os.ErrNotExist
		}
		parentID = parent.ID
	}
	children, err := d.store.ListChildren(am.Account.Name, parentID, false, 5000)
	if err != nil {
		return nil, false, err
	}
	for _, ch := range children {
		if spec, ok := ch.DefaultExportSpec(); ok {
			virtualName := ch.Name
			if !strings.HasSuffix(strings.ToLower(virtualName), spec.Extension) {
				virtualName += spec.Extension
			}
			if virtualName == base {
				return ch, true, nil
			}
		}
	}
	return nil, false, os.ErrNotExist
}

func (d *DriveFS) recordDownloadAndCheckStorm(ctx context.Context, pathHint string) error {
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
			if tripped, ok := ctx.Value(stormCtxKey{}).(*bool); ok && tripped != nil {
				*tripped = true
			}
			return os.ErrPermission
		}
	}
	return nil
}

func (d *DriveFS) getCachedBytes(ctx context.Context, am AccountMount, f *drive.File, isExport bool) ([]byte, error) {
	key := fmt.Sprintf("%s:%s:%s:%v", am.Account.Name, f.ID, f.MD5, isExport)
	if isExport {
		key += ":" + f.ModifiedTime.UTC().Format(time.RFC3339Nano)
	}

	d.cacheMu.Lock()
	if ce, ok := d.cache[key]; ok {
		ce.lastUsed = time.Now()
		cp := append([]byte(nil), ce.data...)
		d.cacheMu.Unlock()
		return cp, nil
	}
	d.cacheMu.Unlock()

	if err := d.recordDownloadAndCheckStorm(ctx, am.Account.Name+":"+f.Name); err != nil {
		return nil, err
	}

	if !isExport && f.Size > d.opts.MaxFileBytes {
		return nil, fmt.Errorf("file %s (%d bytes) exceeds mount max-file-bytes (%d)", f.Name, f.Size, d.opts.MaxFileBytes)
	}

	var buf bytes.Buffer
	var truncated bool
	var err error
	if isExport {
		spec, _ := f.DefaultExportSpec()
		_, truncated, err = am.Backend.Export(ctx, f.ID, spec.MimeType, &buf, d.opts.MaxFileBytes)
	} else {
		_, truncated, err = am.Backend.Download(ctx, f.ID, &buf, d.opts.MaxFileBytes)
	}
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, fmt.Errorf("file %s truncated at mount limit (%d bytes)", f.Name, d.opts.MaxFileBytes)
	}

	data := buf.Bytes()
	d.putCache(key, data)
	return data, nil
}

func (d *DriveFS) putCache(key string, data []byte) {
	if int64(len(data)) > d.opts.CacheMaxBytes {
		return
	}
	d.cacheMu.Lock()
	defer d.cacheMu.Unlock()

	if existing, ok := d.cache[key]; ok {
		d.cacheBytes -= int64(len(existing.data))
	}
	for d.cacheBytes+int64(len(data)) > d.opts.CacheMaxBytes && len(d.cache) > 0 {
		// Evict least-recently-used entry.
		var oldestKey string
		var oldestTime time.Time
		for k, v := range d.cache {
			if oldestKey == "" || v.lastUsed.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.lastUsed
			}
		}
		if oldestKey == "" {
			break
		}
		d.cacheBytes -= int64(len(d.cache[oldestKey].data))
		delete(d.cache, oldestKey)
	}
	d.cache[key] = &cacheEntry{
		key:      key,
		data:     append([]byte(nil), data...),
		lastUsed: time.Now(),
	}
	d.cacheBytes += int64(len(data))
}

func (d *DriveFS) Stat(_ context.Context, name string) (os.FileInfo, error) {
	if isMacJunk(name) {
		return nil, os.ErrNotExist
	}
	acctName, rel, isMultiRoot, err := d.splitAccountPath(name)
	if err != nil {
		return nil, err
	}
	if isMultiRoot {
		return &virtualInfo{name: "/", isDir: true, modTime: time.Now().UTC()}, nil
	}
	am := d.accounts[acctName]
	f, isExp, err := d.resolveFile(am, rel)
	if err != nil {
		return nil, os.ErrNotExist
	}
	displayName := f.Name
	if rel == "" {
		displayName = am.Account.Name
	} else if isExp {
		if spec, ok := f.DefaultExportSpec(); ok && !strings.HasSuffix(strings.ToLower(displayName), spec.Extension) {
			displayName += spec.Extension
		}
	}
	return &virtualInfo{
		name:    displayName,
		size:    f.Size,
		isDir:   f.IsFolder(),
		modTime: f.ModifiedTime,
	}, nil
}

func (d *DriveFS) Mkdir(ctx context.Context, name string, _ os.FileMode) error {
	if isMacJunk(name) {
		return nil // silently absorb macOS Finder junk dirs
	}
	if d.opts.ReadOnly {
		return os.ErrPermission
	}
	acctName, rel, isMultiRoot, err := d.splitAccountPath(name)
	if err != nil || isMultiRoot || rel == "" {
		return os.ErrPermission
	}
	am := d.accounts[acctName]
	if err := am.Account.RequireWrite(); err != nil {
		return os.ErrPermission
	}
	dir := path.Dir(rel)
	base := path.Base(rel)
	parentID := am.Account.RootFolderID
	if dir != "." && dir != "/" && dir != "" {
		parent, err := d.store.ResolvePath(am.Account.Name, am.Account.RootFolderID, dir)
		if err != nil {
			return os.ErrNotExist
		}
		parentID = parent.ID
	}
	fld, err := am.Backend.EnsureFolder(ctx, parentID, base)
	if err != nil {
		return err
	}
	return d.store.UpsertFile(am.Account.Name, fld)
}

func (d *DriveFS) RemoveAll(ctx context.Context, name string) error {
	if isMacJunk(name) {
		return nil
	}
	if d.opts.ReadOnly {
		return os.ErrPermission
	}
	acctName, rel, isMultiRoot, err := d.splitAccountPath(name)
	if err != nil || isMultiRoot || rel == "" {
		return os.ErrPermission
	}
	am := d.accounts[acctName]
	if err := am.Account.RequireWrite(); err != nil {
		return os.ErrPermission
	}
	f, _, err := d.resolveFile(am, rel)
	if err != nil {
		return os.ErrNotExist
	}
	if err := am.Backend.Trash(ctx, f.ID); err != nil {
		return err
	}
	return d.store.MarkTrashed(am.Account.Name, f.ID)
}

func (d *DriveFS) Rename(ctx context.Context, oldName, newName string) error {
	if isMacJunk(oldName) || isMacJunk(newName) {
		return nil
	}
	if d.opts.ReadOnly {
		return os.ErrPermission
	}
	oldAcct, oldRel, oldMulti, err := d.splitAccountPath(oldName)
	if err != nil || oldMulti || oldRel == "" {
		return os.ErrPermission
	}
	newAcct, newRel, newMulti, err := d.splitAccountPath(newName)
	if err != nil || newMulti || newRel == "" || oldAcct != newAcct {
		return os.ErrPermission
	}
	am := d.accounts[oldAcct]
	if err := am.Account.RequireWrite(); err != nil {
		return os.ErrPermission
	}
	src, isExp, err := d.resolveFile(am, oldRel)
	if err != nil {
		return os.ErrNotExist
	}
	if isExp {
		return os.ErrPermission
	}
	newDir := path.Dir(newRel)
	newBase := path.Base(newRel)
	destParentID := am.Account.RootFolderID
	if newDir != "." && newDir != "/" && newDir != "" {
		dp, err := d.store.ResolvePath(am.Account.Name, am.Account.RootFolderID, newDir)
		if err != nil {
			return os.ErrNotExist
		}
		destParentID = dp.ID
	}
	origParentID := ""
	if len(src.Parents) > 0 {
		origParentID = src.Parents[0]
	}
	updated, err := am.Backend.Move(ctx, src.ID, destParentID, origParentID, newBase)
	if err != nil {
		return err
	}
	return d.store.UpsertFile(am.Account.Name, updated)
}

func (d *DriveFS) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	writing := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC) != 0

	// Drop macOS Finder junk writes silently; hide junk on reads.
	if isMacJunk(name) {
		if writing {
			return &discardFile{name: path.Base(name)}, nil
		}
		return nil, os.ErrNotExist
	}

	acctName, rel, isMultiRoot, err := d.splitAccountPath(name)
	if err != nil {
		return nil, os.ErrNotExist
	}
	if isMultiRoot {
		if writing {
			return nil, os.ErrPermission
		}
		var entries []os.FileInfo
		names := make([]string, 0, len(d.accounts))
		for k := range d.accounts {
			names = append(names, k)
		}
		sort.Strings(names)
		now := time.Now().UTC()
		for _, n := range names {
			entries = append(entries, &virtualInfo{name: n, isDir: true, modTime: now})
		}
		return &dirHandle{info: &virtualInfo{name: "/", isDir: true, modTime: now}, entries: entries}, nil
	}

	am := d.accounts[acctName]

	if writing {
		if d.opts.ReadOnly || am.Account.RequireWrite() != nil {
			return nil, os.ErrPermission
		}
		if rel == "" {
			return nil, os.ErrPermission
		}
		existing, isExp, resolveErr := d.resolveFile(am, rel)
		if resolveErr == nil && isExp {
			return nil, os.ErrPermission // never overwrite native Google Doc with raw bytes
		}
		parentID := am.Account.RootFolderID
		dir := path.Dir(rel)
		if dir != "." && dir != "/" && dir != "" {
			parent, err := d.store.ResolvePath(am.Account.Name, am.Account.RootFolderID, dir)
			if err != nil {
				return nil, os.ErrNotExist
			}
			parentID = parent.ID
		}
		existingID := ""
		if resolveErr == nil && existing != nil && !existing.IsFolder() {
			existingID = existing.ID
		}
		return &writeFileHandle{
			ctx:        ctx,
			dfs:        d,
			am:         am,
			parentID:   parentID,
			existingID: existingID,
			name:       path.Base(rel),
		}, nil
	}

	// Read path: folder or file.
	f, isExp, err := d.resolveFile(am, rel)
	if err != nil {
		return nil, os.ErrNotExist
	}
	if f.IsFolder() {
		children, err := d.store.ListChildren(am.Account.Name, f.ID, false, 5000)
		if err != nil {
			return nil, err
		}
		var entries []os.FileInfo
		seen := make(map[string]bool)
		for _, ch := range children {
			vName := ch.Name
			if spec, ok := ch.DefaultExportSpec(); ok && !strings.HasSuffix(strings.ToLower(vName), spec.Extension) {
				vName += spec.Extension
			}
			if seen[vName] {
				continue
			}
			seen[vName] = true
			entries = append(entries, &virtualInfo{
				name:    vName,
				size:    ch.Size,
				isDir:   ch.IsFolder(),
				modTime: ch.ModifiedTime,
			})
		}
		return &dirHandle{
			info:    &virtualInfo{name: f.Name, isDir: true, modTime: f.ModifiedTime},
			entries: entries,
		}, nil
	}

	data, err := d.getCachedBytes(ctx, am, f, isExp)
	if err != nil {
		return nil, err
	}
	displayName := f.Name
	if isExp {
		if spec, ok := f.DefaultExportSpec(); ok && !strings.HasSuffix(strings.ToLower(displayName), spec.Extension) {
			displayName += spec.Extension
		}
	}
	return &readFileHandle{
		info: &virtualInfo{
			name:    displayName,
			size:    int64(len(data)),
			isDir:   false,
			modTime: f.ModifiedTime,
		},
		r: bytes.NewReader(data),
	}, nil
}

// virtualInfo implements fs.FileInfo.
type virtualInfo struct {
	name    string
	size    int64
	isDir   bool
	modTime time.Time
}

func (v *virtualInfo) Name() string { return v.name }
func (v *virtualInfo) Size() int64  { return v.size }
func (v *virtualInfo) Mode() fs.FileMode {
	if v.isDir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
func (v *virtualInfo) ModTime() time.Time {
	if v.modTime.IsZero() {
		return time.Now().UTC()
	}
	return v.modTime
}
func (v *virtualInfo) IsDir() bool { return v.isDir }
func (v *virtualInfo) Sys() any    { return nil }

// dirHandle implements webdav.File for directories.
type dirHandle struct {
	info    *virtualInfo
	entries []os.FileInfo
	pos     int
}

func (h *dirHandle) Close() error                                { return nil }
func (h *dirHandle) Read([]byte) (int, error)                    { return 0, io.EOF }
func (h *dirHandle) Seek(int64, int) (int64, error)              { return 0, nil }
func (h *dirHandle) Write([]byte) (int, error)                   { return 0, os.ErrPermission }
func (h *dirHandle) Stat() (os.FileInfo, error)                  { return h.info, nil }
func (h *dirHandle) Readdir(count int) ([]os.FileInfo, error) {
	if h.pos >= len(h.entries) {
		if count <= 0 {
			return nil, nil
		}
		return nil, io.EOF
	}
	if count <= 0 || h.pos+count > len(h.entries) {
		out := h.entries[h.pos:]
		h.pos = len(h.entries)
		return out, nil
	}
	out := h.entries[h.pos : h.pos+count]
	h.pos += count
	return out, nil
}

// readFileHandle implements webdav.File for buffered file reads.
type readFileHandle struct {
	info *virtualInfo
	r    *bytes.Reader
}

func (h *readFileHandle) Close() error                       { return nil }
func (h *readFileHandle) Read(p []byte) (int, error)         { return h.r.Read(p) }
func (h *readFileHandle) Seek(o int64, w int) (int64, error) { return h.r.Seek(o, w) }
func (h *readFileHandle) Write([]byte) (int, error)          { return 0, os.ErrPermission }
func (h *readFileHandle) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (h *readFileHandle) Stat() (os.FileInfo, error)         { return h.info, nil }

// writeFileHandle buffers uploaded bytes and flushes to Google Drive on Close().
type writeFileHandle struct {
	ctx        context.Context
	dfs        *DriveFS
	am         AccountMount
	parentID   string
	existingID string
	name       string
	buf        bytes.Buffer
	closed     bool
}

func (h *writeFileHandle) Read([]byte) (int, error)          { return 0, io.EOF }
func (h *writeFileHandle) Seek(int64, int) (int64, error)    { return 0, nil }
func (h *writeFileHandle) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (h *writeFileHandle) Stat() (os.FileInfo, error) {
	return &virtualInfo{name: h.name, size: int64(h.buf.Len()), modTime: time.Now().UTC()}, nil
}
func (h *writeFileHandle) Write(p []byte) (int, error) { return h.buf.Write(p) }
func (h *writeFileHandle) Close() error {
	if h.closed {
		return nil
	}
	h.closed = true
	mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(h.name)))
	if mt == "" {
		mt = "application/octet-stream"
	}
	var updated *drive.File
	var err error
	if h.existingID != "" {
		updated, err = h.am.Backend.UpdateContent(h.ctx, h.existingID, mt, bytes.NewReader(h.buf.Bytes()))
	} else {
		updated, err = h.am.Backend.UploadNew(h.ctx, h.parentID, h.name, mt, bytes.NewReader(h.buf.Bytes()))
	}
	if err != nil {
		return err
	}
	return h.dfs.store.UpsertFile(h.am.Account.Name, updated)
}

// discardFile silently absorbs macOS .DS_Store / ._* writes without touching Google Drive.
type discardFile struct{ name string }

func (f *discardFile) Close() error                       { return nil }
func (f *discardFile) Read([]byte) (int, error)           { return 0, io.EOF }
func (f *discardFile) Seek(int64, int) (int64, error)     { return 0, nil }
func (f *discardFile) Write(p []byte) (int, error)        { return len(p), nil }
func (f *discardFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (f *discardFile) Stat() (os.FileInfo, error) {
	return &virtualInfo{name: f.name, modTime: time.Now().UTC()}, nil
}
