package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

type StatusKind string

const (
	StatusAdded            StatusKind = "added"
	StatusModified         StatusKind = "modified"
	StatusDeleted          StatusKind = "deleted"
	StatusRemoteAdded      StatusKind = "remote_added"
	StatusRemoteModified   StatusKind = "remote_modified"
	StatusRemoteDeleted    StatusKind = "remote_deleted"
	StatusConflict         StatusKind = "conflict"
	StatusExportedModified StatusKind = "exported_modified"
)

// StatusEntry describes one difference between a local workspace and remote Drive state.
type StatusEntry struct {
	Path     string     `json:"path"`
	Kind     StatusKind `json:"kind"`
	RemoteID string     `json:"remote_id,omitempty"`
	Detail   string     `json:"detail,omitempty"`
}

// PullOptions configures Workspace.Pull.
type PullOptions struct {
	FilterPaths  []string
	MaxFileBytes int64
	Force        bool
	RefreshIndex bool
}

// PullResult summarises a workspace pull operation.
type PullResult struct {
	Downloaded []string `json:"downloaded"`
	Exported   []string `json:"exported"`
	Skipped    []string `json:"skipped"`
	Warnings   []string `json:"warnings,omitempty"`
}

// Pull materialises remote files from the bound Drive folder into the local workspace.
func Pull(ctx context.Context, ws *Workspace, acct config.Account, store *index.Store, backend drive.Backend, opts PullOptions) (*PullResult, error) {
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = DefaultMaxPullBytes
	}
	if opts.RefreshIndex {
		if _, err := store.SyncAccount(ctx, acct.Name, acct.RootFolderID, acct.RootFolderName, backend, false); err != nil {
			return nil, fmt.Errorf("refresh index: %w", err)
		}
	}

	items, err := store.ListSubtree(acct.Name, ws.Manifest.RemoteRootID)
	if err != nil {
		return nil, fmt.Errorf("list remote subtree: %w", err)
	}

	ignore := LoadIgnoreMatcher(ws.RootDir)
	res := &PullResult{
		Downloaded: []string{},
		Exported:   []string{},
		Skipped:    []string{},
	}
	seenLocalPaths := make(map[string]string) // localRel -> remoteID

	for _, item := range items {
		f := item.File
		if f.IsFolder() {
			continue
		}
		localRel := item.Path
		exportSpec, isExport := f.DefaultExportSpec()
		if isExport && !strings.HasSuffix(strings.ToLower(localRel), exportSpec.Extension) {
			localRel += exportSpec.Extension
		}
		if ignore.Match(localRel) {
			continue
		}
		if len(opts.FilterPaths) > 0 && !matchesAnyFilter(localRel, opts.FilterPaths) && !matchesAnyFilter(item.Path, opts.FilterPaths) {
			continue
		}

		// Guard against duplicate Drive filenames mapping to the same local path.
		if prevID, dup := seenLocalPaths[localRel]; dup {
			res.Warnings = append(res.Warnings, fmt.Sprintf("duplicate remote path %q (skipped id:%s; kept id:%s)", localRel, f.ID, prevID))
			res.Skipped = append(res.Skipped, localRel)
			continue
		}
		seenLocalPaths[localRel] = f.ID

		// Enforce size limit before downloading.
		if !isExport && opts.MaxFileBytes > 0 && f.Size > opts.MaxFileBytes {
			res.Warnings = append(res.Warnings, fmt.Sprintf("skipped %s (%d bytes exceeds --max-size %d bytes)", localRel, f.Size, opts.MaxFileBytes))
			res.Skipped = append(res.Skipped, localRel)
			continue
		}

		localAbs := filepath.Join(ws.RootDir, filepath.FromSlash(localRel))
		tracked, wasTracked := ws.Manifest.Files[localRel]

		// Check whether local file exists and has local modifications.
		_, localStatErr := os.Stat(localAbs)
		localExists := localStatErr == nil
		if localExists {
			localSHA, _, _, _, err := hashFile(localAbs)
			if err != nil {
				return nil, err
			}
			// Fast skip if remote hasn't changed and local matches baseline.
			if wasTracked && tracked.RemoteID == f.ID && !isExport && tracked.RemoteMD5 != "" && tracked.RemoteMD5 == f.MD5 && localSHA == tracked.LocalSHA256 {
				res.Skipped = append(res.Skipped, localRel)
				continue
			}
			if wasTracked && localSHA != tracked.LocalSHA256 && !opts.Force {
				res.Warnings = append(res.Warnings, fmt.Sprintf("skipped %s: local file has uncommitted edits (use --force to overwrite)", localRel))
				res.Skipped = append(res.Skipped, localRel)
				continue
			}
			if !wasTracked && !opts.Force {
				res.Warnings = append(res.Warnings, fmt.Sprintf("skipped %s: untracked local file already exists (use --force to overwrite)", localRel))
				res.Skipped = append(res.Skipped, localRel)
				continue
			}
		}

		if err := os.MkdirAll(filepath.Dir(localAbs), 0o755); err != nil {
			return nil, fmt.Errorf("create local dir for %s: %w", localRel, err)
		}

		tmpPath := localAbs + ".agentdrive.tmp"
		tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return nil, err
		}

		var (
			truncated bool
			dlErr     error
		)
		if isExport {
			_, truncated, dlErr = backend.Export(ctx, f.ID, exportSpec.MimeType, tmpFile, opts.MaxFileBytes)
		} else {
			_, truncated, dlErr = backend.Download(ctx, f.ID, tmpFile, opts.MaxFileBytes)
		}
		closeErr := tmpFile.Close()
		if dlErr != nil || closeErr != nil {
			_ = os.Remove(tmpPath)
			if dlErr != nil {
				return nil, fmt.Errorf("pull %s: %w", localRel, dlErr)
			}
			return nil, closeErr
		}
		if truncated {
			_ = os.Remove(tmpPath)
			res.Warnings = append(res.Warnings, fmt.Sprintf("skipped %s: download exceeded --max-size (%d bytes)", localRel, opts.MaxFileBytes))
			res.Skipped = append(res.Skipped, localRel)
			continue
		}

		if err := os.Rename(tmpPath, localAbs); err != nil {
			_ = os.Remove(tmpPath)
			return nil, err
		}

		shaHex, md5Hex, size, modTime, err := hashFile(localAbs)
		if err != nil {
			return nil, err
		}
		if size <= MaxBaselineSnapshotSize {
			if raw, rerr := os.ReadFile(localAbs); rerr == nil {
				_ = ws.SaveBaselineSnapshot(localRel, raw)
			}
		}

		tf := TrackedFile{
			RemoteID:    f.ID,
			RemoteName:  f.Name,
			MimeType:    f.MimeType,
			RemoteMD5:   f.MD5,
			RemoteMod:   f.ModifiedTime,
			LocalSHA256: shaHex,
			LocalMD5:    md5Hex,
			LocalSize:   size,
			LocalMod:    modTime,
		}
		if isExport {
			tf.ExportedMime = exportSpec.MimeType
			tf.ReadOnly = true
			res.Exported = append(res.Exported, localRel)
		} else {
			res.Downloaded = append(res.Downloaded, localRel)
		}
		ws.Manifest.Files[localRel] = tf
	}

	sort.Strings(res.Downloaded)
	sort.Strings(res.Exported)
	sort.Strings(res.Skipped)

	if err := ws.Save(); err != nil {
		return nil, err
	}
	return res, nil
}

// Status compares local workspace files against baseline and indexed remote state.
func Status(ctx context.Context, ws *Workspace, acct config.Account, store *index.Store, backend drive.Backend, refreshRemote bool) ([]StatusEntry, error) {
	if refreshRemote && backend != nil {
		if _, err := store.SyncAccount(ctx, acct.Name, acct.RootFolderID, acct.RootFolderName, backend, false); err != nil {
			return nil, fmt.Errorf("refresh index: %w", err)
		}
	}

	ignore := LoadIgnoreMatcher(ws.RootDir)

	// Scan local files.
	localFiles := make(map[string]string) // relPath -> sha256
	err := filepath.WalkDir(ws.RootDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == ws.RootDir {
			return nil
		}
		rel, err := filepath.Rel(ws.RootDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if ignore.Match(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		shaHex, _, _, _, err := hashFile(p)
		if err != nil {
			return err
		}
		localFiles[rel] = shaHex
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan workspace: %w", err)
	}

	// Build remote map from local SQLite index.
	remoteByPath := make(map[string]*drive.File)
	remoteByID := make(map[string]*drive.File)
	if store != nil {
		items, err := store.ListSubtree(acct.Name, ws.Manifest.RemoteRootID)
		if err == nil {
			for _, it := range items {
				if it.File.IsFolder() {
					continue
				}
				localRel := it.Path
				if spec, ok := it.File.DefaultExportSpec(); ok && !strings.HasSuffix(strings.ToLower(localRel), spec.Extension) {
					localRel += spec.Extension
				}
				if ignore.Match(localRel) {
					continue
				}
				if _, exists := remoteByPath[localRel]; !exists {
					remoteByPath[localRel] = it.File
				}
				remoteByID[it.File.ID] = it.File
			}
		}
	}

	entries := []StatusEntry{}
	handled := make(map[string]bool)

	// Check all tracked files.
	for rel, tracked := range ws.Manifest.Files {
		handled[rel] = true
		localSHA, localExists := localFiles[rel]
		rem, remExists := remoteByID[tracked.RemoteID]

		localChanged := localExists && localSHA != tracked.LocalSHA256
		remoteChanged := false
		if remExists {
			if tracked.RemoteMD5 != "" && rem.MD5 != "" {
				remoteChanged = rem.MD5 != tracked.RemoteMD5
			} else if !tracked.RemoteMod.IsZero() && !rem.ModifiedTime.IsZero() {
				remoteChanged = rem.ModifiedTime.After(tracked.RemoteMod)
			}
		}

		switch {
		case !localExists && remExists:
			entries = append(entries, StatusEntry{
				Path:     rel,
				Kind:     StatusDeleted,
				RemoteID: tracked.RemoteID,
				Detail:   "removed locally",
			})
		case !localExists && !remExists:
			// Gone on both sides; no action needed.
		case localChanged && tracked.ReadOnly:
			entries = append(entries, StatusEntry{
				Path:     rel,
				Kind:     StatusExportedModified,
				RemoteID: tracked.RemoteID,
				Detail:   "exported Google Workspace file is read-only; push will not overwrite native doc",
			})
		case localChanged && (!remExists || remoteChanged):
			entries = append(entries, StatusEntry{
				Path:     rel,
				Kind:     StatusConflict,
				RemoteID: tracked.RemoteID,
				Detail:   "changed both locally and remotely since last pull",
			})
		case localChanged:
			entries = append(entries, StatusEntry{
				Path:     rel,
				Kind:     StatusModified,
				RemoteID: tracked.RemoteID,
				Detail:   "modified locally",
			})
		case !remExists:
			entries = append(entries, StatusEntry{
				Path:     rel,
				Kind:     StatusRemoteDeleted,
				RemoteID: tracked.RemoteID,
				Detail:   "deleted or trashed on remote Drive",
			})
		case remoteChanged:
			entries = append(entries, StatusEntry{
				Path:     rel,
				Kind:     StatusRemoteModified,
				RemoteID: tracked.RemoteID,
				Detail:   "updated remotely since last pull",
			})
		}
	}

	// Untracked local files -> added (or conflict if remote already has a file at that path).
	for rel := range localFiles {
		if handled[rel] {
			continue
		}
		handled[rel] = true
		if rem, exists := remoteByPath[rel]; exists {
			entries = append(entries, StatusEntry{
				Path:     rel,
				Kind:     StatusConflict,
				RemoteID: rem.ID,
				Detail:   "untracked local file collides with existing remote file",
			})
			continue
		}
		entries = append(entries, StatusEntry{
			Path:   rel,
			Kind:   StatusAdded,
			Detail: "new local file",
		})
	}

	// Remote files not yet pulled locally.
	for rel, rem := range remoteByPath {
		if handled[rel] {
			continue
		}
		entries = append(entries, StatusEntry{
			Path:     rel,
			Kind:     StatusRemoteAdded,
			RemoteID: rem.ID,
			Detail:   "present remotely, not yet pulled locally",
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Path != entries[j].Path {
			return entries[i].Path < entries[j].Path
		}
		return entries[i].Kind < entries[j].Kind
	})
	return entries, nil
}

// PushOptions controls workspace push safety and behaviour.
type PushOptions struct {
	FilterPaths []string
	DryRun      bool
	AllowDelete bool
	Force       bool
}

// PushAction records one planned or executed push mutation.
type PushAction struct {
	Op       string `json:"op"` // create, update, trash, skip
	Path     string `json:"path"`
	RemoteID string `json:"remote_id,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// PushResult reports the result of a workspace push (or dry-run).
type PushResult struct {
	DryRun  bool         `json:"dry_run"`
	Actions []PushAction `json:"actions"`
}

// Push uploads local additions/modifications (and optionally trashes deleted files) safely.
func Push(ctx context.Context, ws *Workspace, acct config.Account, store *index.Store, backend drive.Backend, opts PushOptions) (*PushResult, error) {
	if err := acct.RequireWrite(); err != nil {
		return nil, err
	}

	entries, err := Status(ctx, ws, acct, store, backend, true)
	if err != nil {
		return nil, err
	}

	var filtered []StatusEntry
	for _, e := range entries {
		if len(opts.FilterPaths) > 0 && !matchesAnyFilter(e.Path, opts.FilterPaths) {
			continue
		}
		filtered = append(filtered, e)
	}

	// Pre-flight safety checks.
	var blockers []string
	for _, e := range filtered {
		if e.Kind == StatusExportedModified {
			blockers = append(blockers, fmt.Sprintf("%s: exported Google Doc/Sheet cannot be pushed directly", e.Path))
		}
		if e.Kind == StatusConflict && !opts.Force {
			blockers = append(blockers, fmt.Sprintf("%s [conflict]: %s (pull first or pass --force)", e.Path, e.Detail))
		}
	}
	if len(blockers) > 0 {
		return nil, fmt.Errorf("push blocked by safety check:\n  - %s", strings.Join(blockers, "\n  - "))
	}

	res := &PushResult{DryRun: opts.DryRun, Actions: []PushAction{}}
	folderCache := map[string]string{"": ws.Manifest.RemoteRootID}

	for _, e := range filtered {
		switch e.Kind {
		case StatusAdded:
			if opts.DryRun {
				res.Actions = append(res.Actions, PushAction{Op: "create", Path: e.Path})
				continue
			}
			parentRel := path.Dir(e.Path)
			if parentRel == "." {
				parentRel = ""
			}
			parentID, err := ensureRemotePath(ctx, acct.Name, ws.Manifest.RemoteRootID, parentRel, folderCache, store, backend)
			if err != nil {
				return nil, err
			}
			localAbs := filepath.Join(ws.RootDir, filepath.FromSlash(e.Path))
			uploaded, err := uploadLocalFileNew(ctx, parentID, path.Base(e.Path), localAbs, backend)
			if err != nil {
				return nil, err
			}
			if err := store.UpsertFile(acct.Name, uploaded); err != nil {
				return nil, err
			}
			if err := recordTrackedLocal(ws, e.Path, localAbs, uploaded); err != nil {
				return nil, err
			}
			res.Actions = append(res.Actions, PushAction{Op: "create", Path: e.Path, RemoteID: uploaded.ID})

		case StatusModified, StatusConflict:
			if e.Kind == StatusConflict && !opts.Force {
				continue
			}
			if opts.DryRun {
				res.Actions = append(res.Actions, PushAction{Op: "update", Path: e.Path, RemoteID: e.RemoteID})
				continue
			}
			tracked, ok := ws.Manifest.Files[e.Path]
			targetID := e.RemoteID
			if ok && !opts.Force {
				// Live remote check to prevent race-condition clobbering.
				live, err := backend.GetFile(ctx, targetID)
				if err != nil {
					return nil, fmt.Errorf("verify remote state for %s: %w", e.Path, err)
				}
				if tracked.RemoteMD5 != "" && live.MD5 != "" && live.MD5 != tracked.RemoteMD5 {
					return nil, fmt.Errorf("conflict detected on live check for %s (remote changed since pull; pass --force to overwrite)", e.Path)
				}
			}
			localAbs := filepath.Join(ws.RootDir, filepath.FromSlash(e.Path))
			updated, err := updateLocalFile(ctx, targetID, localAbs, backend)
			if err != nil {
				return nil, err
			}
			if err := store.UpsertFile(acct.Name, updated); err != nil {
				return nil, err
			}
			if err := recordTrackedLocal(ws, e.Path, localAbs, updated); err != nil {
				return nil, err
			}
			res.Actions = append(res.Actions, PushAction{Op: "update", Path: e.Path, RemoteID: updated.ID})

		case StatusDeleted:
			if !opts.AllowDelete {
				res.Actions = append(res.Actions, PushAction{
					Op:       "skip",
					Path:     e.Path,
					RemoteID: e.RemoteID,
					Detail:   "local deletion skipped (pass --allow-delete to move remote file to Trash)",
				})
				continue
			}
			if opts.DryRun {
				res.Actions = append(res.Actions, PushAction{Op: "trash", Path: e.Path, RemoteID: e.RemoteID})
				continue
			}
			if err := backend.Trash(ctx, e.RemoteID); err != nil {
				return nil, err
			}
			_ = store.MarkTrashed(acct.Name, e.RemoteID)
			delete(ws.Manifest.Files, e.Path)
			_ = os.Remove(ws.BaselinePath(e.Path))
			res.Actions = append(res.Actions, PushAction{Op: "trash", Path: e.Path, RemoteID: e.RemoteID})
		}
	}

	if !opts.DryRun {
		if err := ws.Save(); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func ensureRemotePath(ctx context.Context, account, rootID, relDir string, cache map[string]string, store *index.Store, backend drive.Backend) (string, error) {
	relDir = strings.Trim(relDir, "/")
	if relDir == "" || relDir == "." {
		return rootID, nil
	}
	if id, ok := cache[relDir]; ok {
		return id, nil
	}

	segments := strings.Split(relDir, "/")
	currID := rootID
	built := ""
	for _, seg := range segments {
		if built == "" {
			built = seg
		} else {
			built += "/" + seg
		}
		if id, ok := cache[built]; ok {
			currID = id
			continue
		}
		fld, err := backend.EnsureFolder(ctx, currID, seg)
		if err != nil {
			return "", fmt.Errorf("ensure remote folder %q: %w", built, err)
		}
		if err := store.UpsertFile(account, fld); err != nil {
			return "", err
		}
		cache[built] = fld.ID
		currID = fld.ID
	}
	return currID, nil
}

func uploadLocalFileNew(ctx context.Context, parentID, name, localAbs string, backend drive.Backend) (*drive.File, error) {
	f, err := os.Open(localAbs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mimeType := detectMimeType(localAbs)
	return backend.UploadNew(ctx, parentID, name, mimeType, f)
}

func updateLocalFile(ctx context.Context, remoteID, localAbs string, backend drive.Backend) (*drive.File, error) {
	f, err := os.Open(localAbs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mimeType := detectMimeType(localAbs)
	return backend.UpdateContent(ctx, remoteID, mimeType, f)
}

func recordTrackedLocal(ws *Workspace, relPath, localAbs string, remote *drive.File) error {
	shaHex, md5Hex, size, modTime, err := hashFile(localAbs)
	if err != nil {
		return err
	}
	if size <= MaxBaselineSnapshotSize {
		if raw, rerr := os.ReadFile(localAbs); rerr == nil {
			_ = ws.SaveBaselineSnapshot(relPath, raw)
		}
	}
	ws.Manifest.Files[relPath] = TrackedFile{
		RemoteID:    remote.ID,
		RemoteName:  remote.Name,
		MimeType:    remote.MimeType,
		RemoteMD5:   remote.MD5,
		RemoteMod:   remote.ModifiedTime,
		LocalSHA256: shaHex,
		LocalMD5:    md5Hex,
		LocalSize:   size,
		LocalMod:    modTime,
	}
	return nil
}

func detectMimeType(localPath string) string {
	ext := strings.ToLower(filepath.Ext(localPath))
	switch ext {
	case ".md", ".markdown":
		return "text/markdown"
	case ".json":
		return "application/json"
	case ".csv":
		return "text/csv"
	case ".yaml", ".yml":
		return "text/yaml"
	case ".txt", ".log":
		return "text/plain"
	}
	if m := mime.TypeByExtension(ext); m != "" {
		return m
	}
	return "application/octet-stream"
}

func matchesAnyFilter(relPath string, filters []string) bool {
	relPath = strings.Trim(filepath.ToSlash(relPath), "/")
	for _, raw := range filters {
		f := strings.Trim(filepath.ToSlash(strings.TrimSpace(raw)), "/")
		if f == "" {
			continue
		}
		if relPath == f || strings.HasPrefix(relPath, f+"/") {
			return true
		}
		if ok, _ := path.Match(f, relPath); ok {
			return true
		}
		if ok, _ := path.Match(f, path.Base(relPath)); ok {
			return true
		}
	}
	return false
}

// ReadBounded reads a remote file (or exports a Google Doc/Sheet) into memory with a strict byte cap.
func ReadBounded(ctx context.Context, backend drive.Backend, f *drive.File, maxBytes int64) (content []byte, mimeUsed string, truncated bool, err error) {
	if f.IsFolder() {
		return nil, "", false, errors.New("target is a folder; use `ls` instead of `read`")
	}
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	var buf bytes.Buffer
	if spec, ok := f.DefaultExportSpec(); ok {
		_, truncated, err = backend.Export(ctx, f.ID, spec.MimeType, &buf, maxBytes)
		return buf.Bytes(), spec.MimeType, truncated, err
	}
	_, truncated, err = backend.Download(ctx, f.ID, &buf, maxBytes)
	return buf.Bytes(), f.MimeType, truncated, err
}
