package drive

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const EnvMockDir = "BAYFS_MOCK_DIR"

type mockDiskState struct {
	RootID  string                       `json:"root_id"`
	Quota   Quota                        `json:"quota"`
	Files   map[string]*File             `json:"files"`
	Exports map[string]map[string]string `json:"exports"` // fileID -> exportMime -> text content
	Changes []Change                     `json:"changes"`
	Seq     int                          `json:"seq"`
}

// LocalMockBackend is a disk-persisted Drive backend used for demos, CI, and offline multi-agent labs.
type LocalMockBackend struct {
	mu          sync.Mutex
	dir         string
	cachedState *mockDiskState
	cachedMtime time.Time
	cachedSize  int64
}

// NewLocalMockBackend opens an existing mock Drive directory on disk.
func NewLocalMockBackend(dir string) (*LocalMockBackend, error) {
	if _, err := os.Stat(filepath.Join(dir, "state.json")); err != nil {
		return nil, fmt.Errorf("mock drive %s not initialised: %w", dir, err)
	}
	return &LocalMockBackend{dir: dir}, nil
}

// InitLocalMockBackend creates a new empty disk-persisted mock Drive at dir.
func InitLocalMockBackend(dir, email string, quotaLimit int64) (*LocalMockBackend, error) {
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o755); err != nil {
		return nil, err
	}
	rootID := "root_" + sanitizeID(email)
	st := &mockDiskState{
		RootID: rootID,
		Quota: Quota{
			Email:       email,
			DisplayName: email,
			Limit:       quotaLimit,
		},
		Files: map[string]*File{
			rootID: {
				ID:           rootID,
				Name:         "My Drive",
				MimeType:     MimeFolder,
				ModifiedTime: time.Now().UTC(),
				OwnedByMe:    true,
			},
		},
		Exports: make(map[string]map[string]string),
	}
	b := &LocalMockBackend{dir: dir}
	if err := b.saveLocked(st); err != nil {
		return nil, err
	}
	return b, nil
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "001"
	}
	if b.Len() > 12 {
		return b.String()[:12]
	}
	return b.String()
}

func (m *LocalMockBackend) statePath() string {
	return filepath.Join(m.dir, "state.json")
}

func (m *LocalMockBackend) blobPath(id string) string {
	return filepath.Join(m.dir, "blobs", id)
}

func (m *LocalMockBackend) loadLocked() (*mockDiskState, error) {
	fi, err := os.Stat(m.statePath())
	if err != nil {
		return nil, err
	}
	if m.cachedState != nil && fi.ModTime().Equal(m.cachedMtime) && fi.Size() == m.cachedSize {
		return m.cachedState, nil
	}
	raw, err := os.ReadFile(m.statePath())
	if err != nil {
		return nil, err
	}
	var st mockDiskState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if st.Files == nil {
		st.Files = make(map[string]*File)
	}
	if st.Exports == nil {
		st.Exports = make(map[string]map[string]string)
	}
	m.cachedState = &st
	m.cachedMtime = fi.ModTime()
	m.cachedSize = fi.Size()
	return &st, nil
}

func (m *LocalMockBackend) saveLocked(st *mockDiskState) error {
	var inDrive, inTrash int64
	for _, f := range st.Files {
		if f.IsFolder() {
			continue
		}
		if f.Trashed {
			inTrash += f.Size
		} else {
			inDrive += f.Size
		}
	}
	st.Quota.UsageInDrive = inDrive
	st.Quota.UsageInDriveTrash = inTrash
	st.Quota.Usage = inDrive + inTrash

	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.statePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		m.cachedState = nil
		return err
	}
	if err := os.Rename(tmp, m.statePath()); err != nil {
		m.cachedState = nil
		return err
	}
	if fi, err := os.Stat(m.statePath()); err == nil {
		m.cachedState = st
		m.cachedMtime = fi.ModTime()
		m.cachedSize = fi.Size()
	} else {
		m.cachedState = nil
	}
	return nil
}

func (m *LocalMockBackend) RootID() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return "", err
	}
	return st.RootID, nil
}

// SeedGoogleDoc inserts a Google Workspace native document with canned export text.
func (m *LocalMockBackend) SeedGoogleDoc(parentID, name, nativeMime, exportMime, content string) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if parentID == "" || parentID == "root" {
		parentID = st.RootID
	}
	st.Seq++
	id := fmt.Sprintf("gdoc_%04d", st.Seq)
	webURL := "https://docs.google.com/document/d/" + id
	switch nativeMime {
	case MimeGoogleSheet:
		webURL = "https://docs.google.com/spreadsheets/d/" + id
	case MimeGoogleSlides:
		webURL = "https://docs.google.com/presentation/d/" + id
	}
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     nativeMime,
		ModifiedTime: time.Now().UTC(),
		Parents:      []string{parentID},
		WebViewLink:  webURL,
		OwnedByMe:    true,
	}
	st.Files[id] = meta
	if st.Exports[id] == nil {
		st.Exports[id] = make(map[string]string)
	}
	st.Exports[id][exportMime] = content
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

// SeedVirtualLargeFile inserts a metadata-only huge file (e.g. 400 MB) to test size guards without filling disk.
func (m *LocalMockBackend) SeedVirtualLargeFile(parentID, name, mimeType string, virtualSize int64, fakeMD5 string) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if parentID == "" || parentID == "root" {
		parentID = st.RootID
	}
	st.Seq++
	id := fmt.Sprintf("big_%04d", st.Seq)
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     mimeType,
		Size:         virtualSize,
		MD5:          fakeMD5,
		ModifiedTime: time.Now().UTC(),
		Parents:      []string{parentID},
		WebViewLink:  "https://drive.google.com/file/d/" + id + "/view",
		OwnedByMe:    true,
	}
	st.Files[id] = meta
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	_ = os.WriteFile(m.blobPath(id), []byte("placeholder-virtual-large-blob"), 0o644)
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

// MockSeedMeta describes optional metadata for seeding rich showcase files without disk bloat.
type MockSeedMeta struct {
	Size         int64
	MD5          string
	ModifiedTime time.Time
	Shared       bool
	Trashed      bool
	Content      string
}

// SeedRichFile inserts a virtual or text file with explicit size, MD5, timestamp, shared, and trashed flags.
func (m *LocalMockBackend) SeedRichFile(parentID, name, mimeType string, opts MockSeedMeta) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if parentID == "" || parentID == "root" {
		parentID = st.RootID
	}
	st.Seq++
	id := fmt.Sprintf("fil_%04d", st.Seq)
	mod := opts.ModifiedTime
	if mod.IsZero() {
		mod = time.Now().UTC()
	}
	body := opts.Content
	if body == "" {
		body = "virtual-showcase-blob:" + name
	}
	size := opts.Size
	if size == 0 && opts.Content != "" {
		size = int64(len(opts.Content))
	}
	md5Hex := opts.MD5
	if md5Hex == "" {
		sum := md5.Sum([]byte(fmt.Sprintf("%s:%s:%s:%d:%s", st.Quota.Email, parentID, name, size, body)))
		md5Hex = hex.EncodeToString(sum[:])
	}
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     mimeType,
		Size:         size,
		MD5:          md5Hex,
		ModifiedTime: mod.UTC(),
		Trashed:      opts.Trashed,
		Parents:      []string{parentID},
		WebViewLink:  "https://drive.google.com/file/d/" + id + "/view",
		Shared:       opts.Shared,
		OwnedByMe:    true,
	}
	st.Files[id] = meta
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	_ = os.WriteFile(m.blobPath(id), []byte(body), 0o644)
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

// SeedRichGoogleDoc inserts a Google Workspace document with explicit timestamp and shared flags.
func (m *LocalMockBackend) SeedRichGoogleDoc(parentID, name, nativeMime, exportMime, content string, mod time.Time, shared bool) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if parentID == "" || parentID == "root" {
		parentID = st.RootID
	}
	st.Seq++
	id := fmt.Sprintf("gdoc_%04d", st.Seq)
	webURL := "https://docs.google.com/document/d/" + id
	switch nativeMime {
	case MimeGoogleSheet:
		webURL = "https://docs.google.com/spreadsheets/d/" + id
	case MimeGoogleSlides:
		webURL = "https://docs.google.com/presentation/d/" + id
	}
	if mod.IsZero() {
		mod = time.Now().UTC()
	}
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     nativeMime,
		ModifiedTime: mod.UTC(),
		Parents:      []string{parentID},
		WebViewLink:  webURL,
		Shared:       shared,
		OwnedByMe:    true,
	}
	st.Files[id] = meta
	if st.Exports[id] == nil {
		st.Exports[id] = make(map[string]string)
	}
	st.Exports[id][exportMime] = content
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

func (m *LocalMockBackend) About(_ context.Context) (*Quota, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	q := st.Quota
	return &q, nil
}

func (m *LocalMockBackend) EnsureFolder(_ context.Context, parentID, name string) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if parentID == "" || parentID == "root" {
		parentID = st.RootID
	}
	for _, meta := range st.Files {
		if !meta.Trashed && meta.IsFolder() && meta.Name == name && slices.Contains(meta.Parents, parentID) {
			return cloneFile(meta), nil
		}
	}
	st.Seq++
	id := fmt.Sprintf("fld_%04d", st.Seq)
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     MimeFolder,
		ModifiedTime: time.Now().UTC(),
		Parents:      []string{parentID},
		WebViewLink:  "https://drive.google.com/drive/folders/" + id,
		OwnedByMe:    true,
	}
	st.Files[id] = meta
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

func (m *LocalMockBackend) GetFile(_ context.Context, id string) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if id == "root" {
		id = st.RootID
	}
	meta, ok := st.Files[id]
	if !ok {
		return nil, fmt.Errorf("file %q not found", id)
	}
	return cloneFile(meta), nil
}

func (m *LocalMockBackend) ListAllFiles(_ context.Context) ([]*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	out := make([]*File, 0, len(st.Files))
	for _, f := range st.Files {
		out = append(out, cloneFile(f))
	}
	return out, nil
}

func (m *LocalMockBackend) GetStartPageToken(_ context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return "", err
	}
	return strconv.Itoa(len(st.Changes)), nil
}

func (m *LocalMockBackend) ListChanges(_ context.Context, pageToken string) (*ListChangesResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	idx, err := strconv.Atoi(pageToken)
	if err != nil || idx < 0 || idx > len(st.Changes) {
		return nil, fmt.Errorf("invalid change token %q", pageToken)
	}
	res := &ListChangesResult{NewStartPageToken: strconv.Itoa(len(st.Changes))}
	for _, ch := range st.Changes[idx:] {
		cp := ch
		cp.File = cloneFile(ch.File)
		res.Changes = append(res.Changes, cp)
	}
	return res, nil
}

func (m *LocalMockBackend) Search(_ context.Context, text string, limit int) ([]*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(text))
	if limit <= 0 {
		limit = 50
	}
	var out []*File
	for id, meta := range st.Files {
		if meta.Trashed || id == st.RootID {
			continue
		}
		matched := strings.Contains(strings.ToLower(meta.Name), needle)
		if !matched {
			if body, err := os.ReadFile(m.blobPath(id)); err == nil && strings.Contains(strings.ToLower(string(body)), needle) {
				matched = true
			}
		}
		if !matched {
			for _, exp := range st.Exports[id] {
				if strings.Contains(strings.ToLower(exp), needle) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, cloneFile(meta))
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

type repeatingRangeReader struct {
	pattern []byte
	pos     int64
	end     int64 // exclusive
}

func (r *repeatingRangeReader) Read(p []byte) (int, error) {
	if r.pos >= r.end {
		return 0, io.EOF
	}
	rem := r.end - r.pos
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	plen := int64(len(r.pattern))
	written := 0
	for written < len(p) {
		off := int((r.pos + int64(written)) % plen)
		n := copy(p[written:], r.pattern[off:])
		written += n
	}
	r.pos += int64(written)
	return written, nil
}

func (r *repeatingRangeReader) Close() error { return nil }

func (m *LocalMockBackend) OpenDownload(_ context.Context, id string, start, end int64) (io.ReadCloser, int64, error) {
	m.mu.Lock()
	st, err := m.loadLocked()
	if err != nil {
		m.mu.Unlock()
		return nil, 0, err
	}
	meta, ok := st.Files[id]
	var metaCopy File
	if ok {
		metaCopy = *meta
	}
	m.mu.Unlock()
	if !ok {
		return nil, 0, fmt.Errorf("file %q not found", id)
	}
	if metaCopy.IsFolder() {
		return nil, 0, errors.New("cannot download folder")
	}
	if metaCopy.IsGoogleNative() {
		return nil, 0, errors.New("google native document requires Export")
	}
	f, err := os.Open(m.blobPath(id))
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	// Handle virtual large seeded files without allocating hundreds of MB on disk.
	if metaCopy.Size > fi.Size() && fi.Size() <= 64 {
		raw, _ := io.ReadAll(f)
		_ = f.Close()
		if len(raw) == 0 {
			raw = []byte("virtual-large-blob")
		}
		total := metaCopy.Size
		if start < 0 {
			start = 0
		}
		if start > total {
			start = total
		}
		if end < 0 || end >= total {
			end = total - 1
		}
		length := int64(0)
		if start <= end && total > 0 {
			length = end - start + 1
		}
		return &repeatingRangeReader{pattern: raw, pos: start, end: start + length}, length, nil
	}

	total := fi.Size()
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	if end < 0 || end >= total {
		end = total - 1
	}
	length := int64(0)
	if start <= end && total > 0 {
		length = end - start + 1
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, 0, err
		}
	}
	return struct {
		io.Reader
		io.Closer
	}{
		Reader: io.LimitReader(f, length),
		Closer: f,
	}, length, nil
}

func (m *LocalMockBackend) OpenExport(_ context.Context, id, exportMime string) (io.ReadCloser, error) {
	m.mu.Lock()
	st, err := m.loadLocked()
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	content, ok := st.Exports[id][exportMime]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("export %q not available for %q", exportMime, id)
	}
	return io.NopCloser(strings.NewReader(content)), nil
}

func (m *LocalMockBackend) Download(_ context.Context, id string, w io.Writer, maxBytes int64) (int64, bool, error) {
	m.mu.Lock()
	st, err := m.loadLocked()
	if err != nil {
		m.mu.Unlock()
		return 0, false, err
	}
	meta, ok := st.Files[id]
	m.mu.Unlock()
	if !ok {
		return 0, false, fmt.Errorf("file %q not found", id)
	}
	if meta.IsFolder() {
		return 0, false, errors.New("cannot download folder")
	}
	if meta.IsGoogleNative() {
		return 0, false, errors.New("google native document requires Export")
	}
	raw, err := os.ReadFile(m.blobPath(id))
	if err != nil {
		return 0, false, err
	}
	return copyWithLimit(w, raw, maxBytes)
}

func (m *LocalMockBackend) Export(_ context.Context, id, exportMime string, w io.Writer, maxBytes int64) (int64, bool, error) {
	m.mu.Lock()
	st, err := m.loadLocked()
	if err != nil {
		m.mu.Unlock()
		return 0, false, err
	}
	content, ok := st.Exports[id][exportMime]
	m.mu.Unlock()
	if !ok {
		return 0, false, fmt.Errorf("export %q not available for %q", exportMime, id)
	}
	return copyWithLimit(w, []byte(content), maxBytes)
}

func (m *LocalMockBackend) UploadNew(_ context.Context, parentID, name, mimeType string, r io.Reader) (*File, error) {
	body, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	sum := md5.Sum(body)

	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if parentID == "" || parentID == "root" {
		parentID = st.RootID
	}
	st.Seq++
	id := fmt.Sprintf("fil_%04d", st.Seq)
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     mimeType,
		Size:         int64(len(body)),
		MD5:          hex.EncodeToString(sum[:]),
		ModifiedTime: time.Now().UTC(),
		Parents:      []string{parentID},
		WebViewLink:  "https://drive.google.com/file/d/" + id + "/view",
		OwnedByMe:    true,
	}
	if err := os.WriteFile(m.blobPath(id), body, 0o644); err != nil {
		return nil, err
	}
	st.Files[id] = meta
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

func (m *LocalMockBackend) UpdateContent(_ context.Context, id, mimeType string, r io.Reader) (*File, error) {
	body, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	sum := md5.Sum(body)

	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	meta, ok := st.Files[id]
	if !ok {
		return nil, fmt.Errorf("file %q not found", id)
	}
	if mimeType != "" {
		meta.MimeType = mimeType
	}
	meta.Size = int64(len(body))
	meta.MD5 = hex.EncodeToString(sum[:])
	meta.ModifiedTime = time.Now().UTC().Add(time.Millisecond)
	meta.Trashed = false
	if err := os.WriteFile(m.blobPath(id), body, 0o644); err != nil {
		return nil, err
	}
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

func (m *LocalMockBackend) Move(_ context.Context, id, addParentID, removeParentID, newName string) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	meta, ok := st.Files[id]
	if !ok {
		return nil, fmt.Errorf("file %q not found", id)
	}
	if addParentID == "root" {
		addParentID = st.RootID
	}
	if removeParentID == "root" {
		removeParentID = st.RootID
	}
	if removeParentID != "" && removeParentID != addParentID {
		filtered := make([]string, 0, len(meta.Parents))
		for _, p := range meta.Parents {
			if p != removeParentID {
				filtered = append(filtered, p)
			}
		}
		meta.Parents = filtered
	}
	if addParentID != "" && !slices.Contains(meta.Parents, addParentID) {
		meta.Parents = append(meta.Parents, addParentID)
	}
	if newName != "" {
		meta.Name = newName
	}
	meta.ModifiedTime = time.Now().UTC().Add(time.Millisecond)
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

func (m *LocalMockBackend) Trash(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return err
	}
	meta, ok := st.Files[id]
	if !ok {
		return fmt.Errorf("file %q not found", id)
	}
	meta.Trashed = true
	meta.ModifiedTime = time.Now().UTC().Add(time.Millisecond)
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	return m.saveLocked(st)
}

func (m *LocalMockBackend) Untrash(_ context.Context, id string) (*File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	meta, ok := st.Files[id]
	if !ok {
		return nil, fmt.Errorf("file %q not found", id)
	}
	meta.Trashed = false
	meta.ModifiedTime = time.Now().UTC().Add(time.Millisecond)
	st.Changes = append(st.Changes, Change{FileID: id, File: cloneFile(meta)})
	if err := m.saveLocked(st); err != nil {
		return nil, err
	}
	return cloneFile(meta), nil
}

// unused import guard for bytes
var _ = bytes.NewReader
