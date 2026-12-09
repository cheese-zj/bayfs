package drive

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FakeBackend is an in-memory implementation of Backend for unit and integration tests.
type FakeBackend struct {
	mu       sync.Mutex
	rootID   string
	quota    Quota
	files    map[string]*File
	contents map[string][]byte
	exports  map[string]map[string][]byte // fileID -> exportMime -> bytes
	changes  []Change
	seq      int
}

// NewFakeBackend returns an initialised FakeBackend with a canonical My Drive root folder.
func NewFakeBackend(email string, quotaLimit int64) *FakeBackend {
	rootID := "root_canonical_001"
	now := time.Now().UTC()
	fb := &FakeBackend{
		rootID: rootID,
		quota: Quota{
			Email:       email,
			DisplayName: email,
			Limit:       quotaLimit,
		},
		files:    make(map[string]*File),
		contents: make(map[string][]byte),
		exports:  make(map[string]map[string][]byte),
	}
	fb.files[rootID] = &File{
		ID:           rootID,
		Name:         "My Drive",
		MimeType:     MimeFolder,
		ModifiedTime: now,
		OwnedByMe:    true,
	}
	return fb
}

func (f *FakeBackend) RootID() string {
	return f.rootID
}

func (f *FakeBackend) nextID(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s_%04d", prefix, f.seq)
}

func cloneFile(src *File) *File {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Parents != nil {
		cp.Parents = append([]string(nil), src.Parents...)
	}
	return &cp
}

func (f *FakeBackend) recordChange(ch Change) {
	if ch.File != nil {
		ch.File = cloneFile(ch.File)
	}
	f.changes = append(f.changes, ch)
}

func (f *FakeBackend) recomputeUsageLocked() {
	var inDrive, inTrash int64
	for _, meta := range f.files {
		if meta.IsFolder() {
			continue
		}
		if meta.Trashed {
			inTrash += meta.Size
		} else {
			inDrive += meta.Size
		}
	}
	f.quota.UsageInDrive = inDrive
	f.quota.UsageInDriveTrash = inTrash
	f.quota.Usage = inDrive + inTrash
}

// PutGoogleDoc inserts a native Google Workspace document with canned export content for testing.
func (f *FakeBackend) PutGoogleDoc(parentID, name, nativeMime, exportMime string, exported []byte) *File {
	f.mu.Lock()
	defer f.mu.Unlock()
	if parentID == "" || parentID == "root" {
		parentID = f.rootID
	}
	id := f.nextID("gdoc")
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     nativeMime,
		ModifiedTime: time.Now().UTC(),
		Parents:      []string{parentID},
		WebViewLink:  "https://docs.google.com/document/d/" + id,
		OwnedByMe:    true,
	}
	f.files[id] = meta
	if f.exports[id] == nil {
		f.exports[id] = make(map[string][]byte)
	}
	f.exports[id][exportMime] = append([]byte(nil), exported...)
	f.recordChange(Change{FileID: id, File: meta})
	return cloneFile(meta)
}

func (f *FakeBackend) About(_ context.Context) (*Quota, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recomputeUsageLocked()
	q := f.quota
	return &q, nil
}

func (f *FakeBackend) EnsureFolder(_ context.Context, parentID, name string) (*File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if parentID == "" || parentID == "root" {
		parentID = f.rootID
	}
	for _, meta := range f.files {
		if !meta.Trashed && meta.IsFolder() && meta.Name == name && slices.Contains(meta.Parents, parentID) {
			return cloneFile(meta), nil
		}
	}
	id := f.nextID("fld")
	meta := &File{
		ID:           id,
		Name:         name,
		MimeType:     MimeFolder,
		ModifiedTime: time.Now().UTC(),
		Parents:      []string{parentID},
		WebViewLink:  "https://drive.google.com/drive/folders/" + id,
		OwnedByMe:    true,
	}
	f.files[id] = meta
	f.recordChange(Change{FileID: id, File: meta})
	return cloneFile(meta), nil
}

func (f *FakeBackend) GetFile(_ context.Context, id string) (*File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == "root" {
		id = f.rootID
	}
	meta, ok := f.files[id]
	if !ok {
		return nil, fmt.Errorf("file %q not found", id)
	}
	return cloneFile(meta), nil
}

func (f *FakeBackend) ListAllFiles(_ context.Context) ([]*File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*File, 0, len(f.files))
	for _, meta := range f.files {
		out = append(out, cloneFile(meta))
	}
	return out, nil
}

func (f *FakeBackend) GetStartPageToken(_ context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strconv.Itoa(len(f.changes)), nil
}

func (f *FakeBackend) ListChanges(_ context.Context, pageToken string) (*ListChangesResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	idx, err := strconv.Atoi(pageToken)
	if err != nil || idx < 0 || idx > len(f.changes) {
		return nil, fmt.Errorf("invalid change token %q", pageToken)
	}
	res := &ListChangesResult{
		NewStartPageToken: strconv.Itoa(len(f.changes)),
	}
	for _, ch := range f.changes[idx:] {
		cp := ch
		cp.File = cloneFile(ch.File)
		res.Changes = append(res.Changes, cp)
	}
	return res, nil
}

func (f *FakeBackend) Search(_ context.Context, text string, limit int) ([]*File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	needle := strings.ToLower(strings.TrimSpace(text))
	if limit <= 0 {
		limit = 50
	}
	var out []*File
	for id, meta := range f.files {
		if meta.Trashed || id == f.rootID {
			continue
		}
		matched := strings.Contains(strings.ToLower(meta.Name), needle)
		if !matched {
			if body, ok := f.contents[id]; ok && strings.Contains(strings.ToLower(string(body)), needle) {
				matched = true
			}
		}
		if !matched {
			for _, exp := range f.exports[id] {
				if strings.Contains(strings.ToLower(string(exp)), needle) {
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

func copyWithLimit(dst io.Writer, data []byte, maxBytes int64) (int64, bool, error) {
	truncated := false
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}
	n, err := io.Copy(dst, bytes.NewReader(data))
	return n, truncated, err
}

func (f *FakeBackend) OpenDownload(_ context.Context, id string, start, end int64) (io.ReadCloser, int64, error) {
	f.mu.Lock()
	meta, ok := f.files[id]
	data := append([]byte(nil), f.contents[id]...)
	f.mu.Unlock()

	if !ok {
		return nil, 0, fmt.Errorf("file %q not found", id)
	}
	if meta.IsFolder() {
		return nil, 0, errors.New("cannot download folder")
	}
	if meta.IsGoogleNative() {
		return nil, 0, errors.New("google native document requires Export")
	}
	total := int64(len(data))
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	if end < 0 || end >= total {
		end = total - 1
	}
	var slice []byte
	if start <= end && total > 0 {
		slice = data[start : end+1]
	}
	return io.NopCloser(bytes.NewReader(slice)), int64(len(slice)), nil
}

func (f *FakeBackend) OpenExport(_ context.Context, id, exportMime string) (io.ReadCloser, error) {
	f.mu.Lock()
	exps, ok := f.exports[id]
	var data []byte
	if ok {
		data = append([]byte(nil), exps[exportMime]...)
	}
	f.mu.Unlock()

	if !ok || data == nil {
		return nil, fmt.Errorf("export %q not available for %q", exportMime, id)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (f *FakeBackend) Download(_ context.Context, id string, w io.Writer, maxBytes int64) (int64, bool, error) {
	f.mu.Lock()
	meta, ok := f.files[id]
	data := append([]byte(nil), f.contents[id]...)
	f.mu.Unlock()

	if !ok {
		return 0, false, fmt.Errorf("file %q not found", id)
	}
	if meta.IsFolder() {
		return 0, false, errors.New("cannot download folder")
	}
	if meta.IsGoogleNative() {
		return 0, false, errors.New("google native document requires Export")
	}
	return copyWithLimit(w, data, maxBytes)
}

func (f *FakeBackend) Export(_ context.Context, id, exportMime string, w io.Writer, maxBytes int64) (int64, bool, error) {
	f.mu.Lock()
	exps, ok := f.exports[id]
	var data []byte
	if ok {
		data = append([]byte(nil), exps[exportMime]...)
	}
	f.mu.Unlock()

	if !ok || data == nil {
		return 0, false, fmt.Errorf("export %q not available for %q", exportMime, id)
	}
	return copyWithLimit(w, data, maxBytes)
}

func (f *FakeBackend) UploadNew(_ context.Context, parentID, name, mimeType string, r io.Reader) (*File, error) {
	body, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	sum := md5.Sum(body)

	f.mu.Lock()
	defer f.mu.Unlock()
	if parentID == "" || parentID == "root" {
		parentID = f.rootID
	}
	id := f.nextID("fil")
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
	f.files[id] = meta
	f.contents[id] = body
	f.recomputeUsageLocked()
	f.recordChange(Change{FileID: id, File: meta})
	return cloneFile(meta), nil
}

func (f *FakeBackend) UpdateContent(_ context.Context, id, mimeType string, r io.Reader) (*File, error) {
	body, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	sum := md5.Sum(body)

	f.mu.Lock()
	defer f.mu.Unlock()
	meta, ok := f.files[id]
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
	f.contents[id] = body
	f.recomputeUsageLocked()
	f.recordChange(Change{FileID: id, File: meta})
	return cloneFile(meta), nil
}

func (f *FakeBackend) Move(_ context.Context, id, addParentID, removeParentID, newName string) (*File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	meta, ok := f.files[id]
	if !ok {
		return nil, fmt.Errorf("file %q not found", id)
	}
	if addParentID == "root" {
		addParentID = f.rootID
	}
	if removeParentID == "root" {
		removeParentID = f.rootID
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
	f.recordChange(Change{FileID: id, File: meta})
	return cloneFile(meta), nil
}

func (f *FakeBackend) Trash(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	meta, ok := f.files[id]
	if !ok {
		return fmt.Errorf("file %q not found", id)
	}
	meta.Trashed = true
	meta.ModifiedTime = time.Now().UTC().Add(time.Millisecond)
	f.recomputeUsageLocked()
	f.recordChange(Change{FileID: id, File: meta})
	return nil
}

func (f *FakeBackend) Untrash(_ context.Context, id string) (*File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	meta, ok := f.files[id]
	if !ok {
		return nil, fmt.Errorf("file %q not found", id)
	}
	meta.Trashed = false
	meta.ModifiedTime = time.Now().UTC().Add(time.Millisecond)
	f.recomputeUsageLocked()
	f.recordChange(Change{FileID: id, File: meta})
	return cloneFile(meta), nil
}
