package app

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/auth"
	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
	"github.com/cheese-zj/agentdrive/internal/mount"
	"github.com/cheese-zj/agentdrive/internal/organize"
	"github.com/cheese-zj/agentdrive/internal/workspace"
)

// BackendFactory creates a Drive Backend for a configured account.
type BackendFactory func(ctx context.Context, acct config.Account) (drive.Backend, error)

// App coordinates config, SQLite metadata index, Drive backends, and workspaces.
type App struct {
	Paths          config.Paths
	Config         *config.Config
	Store          *index.Store
	BackendFactory BackendFactory
}

// Open loads configuration and opens the SQLite index store using default or overridden paths.
func Open(paths config.Paths) (*App, error) {
	cfg, err := config.Load(paths)
	if err != nil {
		return nil, err
	}
	store, err := index.Open(paths.IndexDB())
	if err != nil {
		return nil, err
	}
	a := &App{
		Paths:  paths,
		Config: cfg,
		Store:  store,
	}
	a.BackendFactory = a.defaultBackendFactory
	return a, nil
}

func (a *App) Close() error {
	if a.Store != nil {
		return a.Store.Close()
	}
	return nil
}

func (a *App) defaultBackendFactory(ctx context.Context, acct config.Account) (drive.Backend, error) {
	if mockDir := strings.TrimSpace(os.Getenv(drive.EnvMockDir)); mockDir != "" {
		return drive.NewLocalMockBackend(filepath.Join(mockDir, acct.Name))
	}
	ts, err := auth.TokenSourceForAccount(ctx, a.Paths, a.Config, acct)
	if err != nil {
		return nil, err
	}
	return drive.NewGoogleBackend(ctx, ts)
}

func (a *App) backendFor(ctx context.Context, acct config.Account) (drive.Backend, error) {
	return a.BackendFactory(ctx, acct)
}

// AccountSummary combines configured account settings with cached index/quota statistics.
type AccountSummary struct {
	Name            string            `json:"name"`
	Email           string            `json:"email,omitempty"`
	Default         bool              `json:"default"`
	ClientName      string            `json:"client_name"`
	Mode            config.ScopeMode  `json:"mode"`
	Access          config.AccessMode `json:"access"`
	RootFolderID    string            `json:"root_folder_id,omitempty"`
	RootFolderName  string            `json:"root_folder_name,omitempty"`
	IndexedFiles    int               `json:"indexed_files"`
	LastSyncAt      *time.Time        `json:"last_sync_at,omitempty"`
	QuotaLimit      int64             `json:"quota_limit"`
	QuotaUsage      int64             `json:"quota_usage"`
	QuotaFree       int64             `json:"quota_free"`
	QuotaDriveUsage int64             `json:"quota_drive_usage"`
	QuotaTrashUsage int64             `json:"quota_trash_usage"`
}

// ListAccounts returns summaries for all configured Google accounts.
func (a *App) ListAccounts() ([]AccountSummary, error) {
	names := a.Config.SortedAccountNames()
	out := make([]AccountSummary, 0, len(names))
	for _, name := range names {
		acct := a.Config.Accounts[name]
		sum := AccountSummary{
			Name:           acct.Name,
			Email:          acct.Email,
			Default:        acct.Name == a.Config.DefaultAccount,
			ClientName:     acct.ClientName,
			Mode:           acct.Mode,
			Access:         acct.Access,
			RootFolderID:   acct.RootFolderID,
			RootFolderName: acct.RootFolderName,
		}
		if cnt, err := a.Store.CountFiles(acct.Name); err == nil {
			sum.IndexedFiles = cnt
		}
		if st, err := a.Store.GetAccountState(acct.Name); err == nil && st != nil {
			if st.Email != "" {
				sum.Email = st.Email
			}
			if !st.LastSyncAt.IsZero() {
				t := st.LastSyncAt
				sum.LastSyncAt = &t
			}
			sum.QuotaLimit = st.QuotaLimit
			sum.QuotaUsage = st.QuotaUsage
			if st.QuotaLimit > st.QuotaUsage {
				sum.QuotaFree = st.QuotaLimit - st.QuotaUsage
			}
			sum.QuotaDriveUsage = st.QuotaDriveUsage
			sum.QuotaTrashUsage = st.QuotaTrashUsage
		}
		out = append(out, sum)
	}
	return out, nil
}

// Sync refreshes metadata for a single account (or all accounts when allAccounts=true).
func (a *App) Sync(ctx context.Context, accountName string, allAccounts, fullReset bool) ([]*index.SyncStats, error) {
	var accounts []config.Account
	if allAccounts {
		for _, name := range a.Config.SortedAccountNames() {
			accounts = append(accounts, a.Config.Accounts[name])
		}
		if len(accounts) == 0 {
			return nil, errors.New("no accounts configured; run `agentdrive auth login <name>`")
		}
	} else {
		acct, err := a.Config.ResolveAccount(accountName)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, acct)
	}

	results := make([]*index.SyncStats, 0, len(accounts))
	for _, acct := range accounts {
		backend, err := a.backendFor(ctx, acct)
		if err != nil {
			return nil, fmt.Errorf("connect account %q: %w", acct.Name, err)
		}
		st, err := a.Store.SyncAccount(ctx, acct.Name, acct.RootFolderID, acct.RootFolderName, backend, fullReset)
		if err != nil {
			return nil, fmt.Errorf("sync account %q: %w", acct.Name, err)
		}
		results = append(results, st)
	}
	return results, nil
}

// ResolvedTarget bundles the resolved account, Drive file metadata, and display path.
type ResolvedTarget struct {
	Account config.Account
	File    *drive.File
	Path    string
}

// ResolveTarget resolves "<account>:/path", "<account>:id:<id>", "/path", or "id:<id>".
func (a *App) ResolveTarget(ctx context.Context, spec string, autoSyncIfEmpty bool) (*ResolvedTarget, error) {
	t, err := config.ParseTarget(spec, a.Config.DefaultAccount)
	if err != nil {
		return nil, err
	}
	acct, err := a.Config.ResolveAccount(t.Account)
	if err != nil {
		return nil, err
	}

	if autoSyncIfEmpty {
		if st, err := a.Store.GetAccountState(acct.Name); err == nil && st == nil {
			if _, err := a.Sync(ctx, acct.Name, false, true); err != nil {
				return nil, err
			}
		}
	}

	if t.FileID != "" {
		f, err := a.Store.GetFile(acct.Name, t.FileID)
		if err != nil {
			// Fall back to direct live lookup if not yet in index.
			backend, berr := a.backendFor(ctx, acct)
			if berr != nil {
				return nil, err
			}
			f, err = backend.GetFile(ctx, t.FileID)
			if err != nil {
				return nil, err
			}
			_ = a.Store.UpsertFile(acct.Name, f)
		}
		p, _ := a.Store.BuildPath(acct.Name, acct.RootFolderID, f.ID)
		return &ResolvedTarget{Account: acct, File: f, Path: p}, nil
	}

	f, err := a.Store.ResolvePath(acct.Name, acct.RootFolderID, t.Path)
	if err != nil {
		return nil, err
	}
	p := "/" + t.Path
	if t.Path == "" {
		p = "/"
	}
	return &ResolvedTarget{Account: acct, File: f, Path: p}, nil
}

// ListEntry represents one item returned by List.
type ListEntry struct {
	Account      string    `json:"account"`
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	MimeType     string    `json:"mime_type"`
	IsFolder     bool      `json:"is_folder"`
	Size         int64     `json:"size"`
	ModifiedTime time.Time `json:"modified_time"`
	WebViewLink  string    `json:"web_view_link,omitempty"`
}

// List lists children of a folder target (or returns the single file if target is a file).
func (a *App) List(ctx context.Context, targetSpec string, limit int, refresh bool) ([]ListEntry, error) {
	t, err := config.ParseTarget(targetSpec, a.Config.DefaultAccount)
	if err != nil {
		return nil, err
	}
	acct, err := a.Config.ResolveAccount(t.Account)
	if err != nil {
		return nil, err
	}
	if refresh {
		if _, err := a.Sync(ctx, acct.Name, false, false); err != nil {
			return nil, err
		}
	}

	resolved, err := a.ResolveTarget(ctx, targetSpec, true)
	if err != nil {
		return nil, err
	}

	if !resolved.File.IsFolder() {
		return []ListEntry{toListEntry(acct.Name, resolved.Path, resolved.File)}, nil
	}

	children, err := a.Store.ListChildren(acct.Name, resolved.File.ID, false, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ListEntry, 0, len(children))
	base := strings.TrimRight(resolved.Path, "/")
	for _, ch := range children {
		itemPath := base + "/" + ch.Name
		if base == "" {
			itemPath = "/" + ch.Name
		}
		out = append(out, toListEntry(acct.Name, itemPath, ch))
	}
	return out, nil
}

// TreeEntry is one item in a recursive folder tree listing from local SQLite.
type TreeEntry struct {
	Account  string `json:"account"`
	ID       string `json:"id"`
	ParentID string `json:"parent_id,omitempty"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Depth    int    `json:"depth"`
	IsFolder bool   `json:"is_folder"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size"`
}

// Tree returns a deterministic depth-first listing of a remote folder from SQLite (zero API calls).
// A limit <= 0 returns the complete uncapped tree.
func (a *App) Tree(ctx context.Context, targetSpec string, maxDepth, limit int) ([]TreeEntry, error) {
	resolved, err := a.ResolveTarget(ctx, targetSpec, true)
	if err != nil {
		return nil, err
	}
	if !resolved.File.IsFolder() {
		parentID := ""
		if len(resolved.File.Parents) > 0 {
			parentID = resolved.File.Parents[0]
		}
		return []TreeEntry{{
			Account:  resolved.Account.Name,
			ID:       resolved.File.ID,
			ParentID: parentID,
			Path:     resolved.Path,
			Name:     resolved.File.Name,
			Depth:    0,
			IsFolder: false,
			MimeType: resolved.File.MimeType,
			Size:     resolved.File.Size,
		}}, nil
	}

	out := []TreeEntry{}
	visited := map[string]bool{resolved.File.ID: true}
	var walk func(folderID, prefix string, depth int) error
	walk = func(folderID, prefix string, depth int) error {
		if maxDepth > 0 && depth > maxDepth {
			return nil
		}
		if limit > 0 && len(out) >= limit {
			return nil
		}
		children, err := a.Store.ListChildrenAll(resolved.Account.Name, folderID)
		if err != nil {
			return err
		}
		sort.Slice(children, func(i, j int) bool {
			if children[i].IsFolder() != children[j].IsFolder() {
				return children[i].IsFolder()
			}
			ni := strings.ToLower(children[i].Name)
			nj := strings.ToLower(children[j].Name)
			if ni != nj {
				return ni < nj
			}
			return children[i].ID < children[j].ID
		})
		for _, ch := range children {
			if limit > 0 && len(out) >= limit {
				return nil
			}
			fullPath := strings.TrimRight(prefix, "/") + "/" + ch.Name
			out = append(out, TreeEntry{
				Account:  resolved.Account.Name,
				ID:       ch.ID,
				ParentID: folderID,
				Path:     fullPath,
				Name:     ch.Name,
				Depth:    depth,
				IsFolder: ch.IsFolder(),
				MimeType: ch.MimeType,
				Size:     ch.Size,
			})
			if ch.IsFolder() && !visited[ch.ID] {
				visited[ch.ID] = true
				if err := walk(ch.ID, fullPath, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(resolved.File.ID, resolved.Path, 1); err != nil {
		return nil, err
	}
	return out, nil
}

func toListEntry(account, p string, f *drive.File) ListEntry {
	return ListEntry{
		Account:      account,
		ID:           f.ID,
		Name:         f.Name,
		Path:         p,
		MimeType:     f.MimeType,
		IsFolder:     f.IsFolder(),
		Size:         f.Size,
		ModifiedTime: f.ModifiedTime,
		WebViewLink:  f.WebViewLink,
	}
}

// SearchHit represents one search result across local or remote search.
type SearchHit struct {
	Account      string    `json:"account"`
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	MimeType     string    `json:"mime_type"`
	IsFolder     bool      `json:"is_folder"`
	Size         int64     `json:"size"`
	ModifiedTime time.Time `json:"modified_time"`
	Source       string    `json:"source"` // "remote" or "local"
	WebViewLink  string    `json:"web_view_link,omitempty"`
}

// Search finds matching files via Google Drive server-side full-text search (remote=true) or local SQLite (remote=false).
func (a *App) Search(ctx context.Context, query, accountName string, allAccounts, remote bool, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("search query cannot be empty")
	}
	if limit <= 0 {
		limit = 30
	}

	var accounts []config.Account
	if allAccounts {
		for _, name := range a.Config.SortedAccountNames() {
			accounts = append(accounts, a.Config.Accounts[name])
		}
	} else {
		acct, err := a.Config.ResolveAccount(accountName)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, acct)
	}
	if len(accounts) == 0 {
		return nil, errors.New("no accounts configured; run `agentdrive auth login <name>`")
	}

	if !remote {
		names := make([]string, 0, len(accounts))
		roots := make(map[string]string, len(accounts))
		for _, acct := range accounts {
			names = append(names, acct.Name)
			roots[acct.Name] = acct.RootFolderID
		}
		items, err := a.Store.FindLocal(names, roots, query, limit)
		if err != nil {
			return nil, err
		}
		hits := make([]SearchHit, 0, len(items))
		for _, it := range items {
			hits = append(hits, SearchHit{
				Account:      it.Account,
				ID:           it.File.ID,
				Name:         it.File.Name,
				Path:         it.Path,
				MimeType:     it.File.MimeType,
				IsFolder:     it.File.IsFolder(),
				Size:         it.File.Size,
				ModifiedTime: it.File.ModifiedTime,
				Source:       "local",
				WebViewLink:  it.File.WebViewLink,
			})
		}
		return hits, nil
	}

	hits := make([]SearchHit, 0)
	for _, acct := range accounts {
		backend, err := a.backendFor(ctx, acct)
		if err != nil {
			return nil, fmt.Errorf("connect account %q: %w", acct.Name, err)
		}
		files, err := backend.Search(ctx, query, limit)
		if err != nil {
			return nil, fmt.Errorf("search account %q: %w", acct.Name, err)
		}
		for _, f := range files {
			_ = a.Store.UpsertFile(acct.Name, f)
			p, _ := a.Store.BuildPath(acct.Name, acct.RootFolderID, f.ID)
			hits = append(hits, SearchHit{
				Account:      acct.Name,
				ID:           f.ID,
				Name:         f.Name,
				Path:         p,
				MimeType:     f.MimeType,
				IsFolder:     f.IsFolder(),
				Size:         f.Size,
				ModifiedTime: f.ModifiedTime,
				Source:       "remote",
				WebViewLink:  f.WebViewLink,
			})
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		return hits[i].ModifiedTime.After(hits[j].ModifiedTime)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// ReadResult holds bounded file content returned by Read.
type ReadResult struct {
	Account      string `json:"account"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	MimeType     string `json:"mime_type"`
	ExportedFrom string `json:"exported_from,omitempty"`
	Bytes        int    `json:"bytes"`
	Truncated    bool   `json:"truncated"`
	Content      string `json:"content"`
}

// Read downloads (or exports) a remote file with a strict byte cap for safe agent consumption.
func (a *App) Read(ctx context.Context, targetSpec string, maxBytes int64) (*ReadResult, error) {
	resolved, err := a.ResolveTarget(ctx, targetSpec, true)
	if err != nil {
		return nil, err
	}
	backend, err := a.backendFor(ctx, resolved.Account)
	if err != nil {
		return nil, err
	}
	data, mimeUsed, truncated, err := workspace.ReadBounded(ctx, backend, resolved.File, maxBytes)
	if err != nil {
		return nil, err
	}
	res := &ReadResult{
		Account:   resolved.Account.Name,
		ID:        resolved.File.ID,
		Name:      resolved.File.Name,
		Path:      resolved.Path,
		MimeType:  mimeUsed,
		Bytes:     len(data),
		Truncated: truncated,
		Content:   string(data),
	}
	if resolved.File.IsGoogleNative() {
		res.ExportedFrom = resolved.File.MimeType
	}
	return res, nil
}

// DownloadResult describes a completed single-file download or Google Workspace export.
type DownloadResult struct {
	Account      string `json:"account"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	LocalPath    string `json:"local_path"`
	MimeType     string `json:"mime_type"`
	ExportedFrom string `json:"exported_from,omitempty"`
	Bytes        int64  `json:"bytes"`
}

// Download fetches a single remote file (or auto-exports a Google Doc/Sheet/Slides) to localDest.
// If localDest is empty or an existing directory, the filename is derived from the remote item.
func (a *App) Download(ctx context.Context, targetSpec, localDest string, maxBytes int64) (*DownloadResult, error) {
	resolved, err := a.ResolveTarget(ctx, targetSpec, true)
	if err != nil {
		return nil, err
	}
	f := resolved.File
	if f.IsFolder() {
		return nil, errors.New("target is a folder; use `agentdrive workspace bind` + `pull` for directories")
	}
	if maxBytes <= 0 {
		maxBytes = workspace.DefaultMaxPullBytes
	}

	spec, isExport := f.DefaultExportSpec()
	if !isExport && f.Size > maxBytes {
		return nil, fmt.Errorf("file %s (%d bytes) exceeds --max-size (%d bytes)", f.Name, f.Size, maxBytes)
	}

	defaultName := f.Name
	if isExport && !strings.HasSuffix(strings.ToLower(defaultName), spec.Extension) {
		defaultName += spec.Extension
	}

	dest := strings.TrimSpace(localDest)
	if dest == "" {
		dest = defaultName
	} else if info, statErr := os.Stat(dest); statErr == nil && info.IsDir() {
		dest = filepath.Join(dest, defaultName)
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absDest), 0o755); err != nil {
		return nil, fmt.Errorf("create destination directory: %w", err)
	}

	backend, err := a.backendFor(ctx, resolved.Account)
	if err != nil {
		return nil, err
	}

	tmpPath := absDest + ".agentdrive.tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}

	var (
		n         int64
		truncated bool
		dlErr     error
	)
	if isExport {
		n, truncated, dlErr = backend.Export(ctx, f.ID, spec.MimeType, out, maxBytes)
	} else {
		n, truncated, dlErr = backend.Download(ctx, f.ID, out, maxBytes)
	}
	closeErr := out.Close()
	if dlErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if dlErr != nil {
			return nil, dlErr
		}
		return nil, closeErr
	}
	if truncated {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("download of %s exceeded --max-size (%d bytes)", f.Name, maxBytes)
	}
	if err := os.Rename(tmpPath, absDest); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}

	res := &DownloadResult{
		Account:   resolved.Account.Name,
		ID:        f.ID,
		Name:      f.Name,
		LocalPath: absDest,
		MimeType:  f.MimeType,
		Bytes:     n,
	}
	if isExport {
		res.ExportedFrom = f.MimeType
		res.MimeType = spec.MimeType
	}
	return res, nil
}

// Mkdir ensures every segment in targetSpec exists under the account's root folder.
func (a *App) Mkdir(ctx context.Context, targetSpec string) (*ResolvedTarget, error) {
	t, err := config.ParseTarget(targetSpec, a.Config.DefaultAccount)
	if err != nil {
		return nil, err
	}
	if t.FileID != "" || t.Path == "" {
		return nil, errors.New("mkdir requires a folder path such as personal:/datasets/2026")
	}
	acct, err := a.Config.ResolveAccount(t.Account)
	if err != nil {
		return nil, err
	}
	if err := acct.RequireWrite(); err != nil {
		return nil, err
	}
	backend, err := a.backendFor(ctx, acct)
	if err != nil {
		return nil, err
	}

	currID := acct.RootFolderID
	var last *drive.File
	for _, seg := range strings.Split(t.Path, "/") {
		if seg == "" {
			continue
		}
		fld, err := backend.EnsureFolder(ctx, currID, seg)
		if err != nil {
			return nil, err
		}
		if err := a.Store.UpsertFile(acct.Name, fld); err != nil {
			return nil, err
		}
		currID = fld.ID
		last = fld
	}
	return &ResolvedTarget{Account: acct, File: last, Path: "/" + t.Path}, nil
}

// Upload uploads a single local file to remoteTargetSpec (which may be a remote folder or full remote file path).
func (a *App) Upload(ctx context.Context, localPath, remoteTargetSpec string) (*ResolvedTarget, error) {
	t, err := config.ParseTarget(remoteTargetSpec, a.Config.DefaultAccount)
	if err != nil {
		return nil, err
	}
	acct, err := a.Config.ResolveAccount(t.Account)
	if err != nil {
		return nil, err
	}
	if err := acct.RequireWrite(); err != nil {
		return nil, err
	}
	info, err := os.Stat(localPath)
	if err != nil {
		return nil, fmt.Errorf("stat local file %s: %w", localPath, err)
	}
	if info.IsDir() {
		return nil, errors.New("upload takes a single file; for directories use `agentdrive workspace bind` + `push`")
	}

	backend, err := a.backendFor(ctx, acct)
	if err != nil {
		return nil, err
	}

	parentID := acct.RootFolderID
	fileName := filepath.Base(localPath)
	destPath := "/" + fileName

	if t.FileID != "" {
		existing, err := backend.GetFile(ctx, t.FileID)
		if err != nil {
			return nil, err
		}
		if existing.IsFolder() {
			parentID = existing.ID
		} else {
			// Update existing file by ID.
			f, err := os.Open(localPath)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			updated, err := backend.UpdateContent(ctx, existing.ID, detectUploadMime(localPath), f)
			if err != nil {
				return nil, err
			}
			_ = a.Store.UpsertFile(acct.Name, updated)
			p, _ := a.Store.BuildPath(acct.Name, acct.RootFolderID, updated.ID)
			return &ResolvedTarget{Account: acct, File: updated, Path: p}, nil
		}
	} else if t.Path != "" {
		// Check if remote path already resolves to a folder or existing file.
		existing, resolveErr := a.Store.ResolvePath(acct.Name, acct.RootFolderID, t.Path)
		if resolveErr == nil && existing != nil {
			if existing.IsFolder() {
				parentID = existing.ID
				destPath = "/" + t.Path + "/" + fileName
			} else {
				f, err := os.Open(localPath)
				if err != nil {
					return nil, err
				}
				defer f.Close()
				updated, err := backend.UpdateContent(ctx, existing.ID, detectUploadMime(localPath), f)
				if err != nil {
					return nil, err
				}
				_ = a.Store.UpsertFile(acct.Name, updated)
				return &ResolvedTarget{Account: acct, File: updated, Path: "/" + t.Path}, nil
			}
		} else {
			// Ensure parent directories exist and upload under the leaf name.
			dirPart := path.Dir(t.Path)
			fileName = path.Base(t.Path)
			destPath = "/" + t.Path
			if dirPart != "." && dirPart != "/" && dirPart != "" {
				mkRes, err := a.Mkdir(ctx, acct.Name+":/"+dirPart)
				if err != nil {
					return nil, err
				}
				parentID = mkRes.File.ID
			}
		}
	}

	f, err := os.Open(localPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	created, err := backend.UploadNew(ctx, parentID, fileName, detectUploadMime(localPath), f)
	if err != nil {
		return nil, err
	}
	_ = a.Store.UpsertFile(acct.Name, created)
	return &ResolvedTarget{Account: acct, File: created, Path: destPath}, nil
}

// Trash moves a remote file or folder to Google Drive Trash (never permanent delete).
func (a *App) Trash(ctx context.Context, targetSpec string) (*ResolvedTarget, error) {
	resolved, err := a.ResolveTarget(ctx, targetSpec, true)
	if err != nil {
		return nil, err
	}
	if err := resolved.Account.RequireWrite(); err != nil {
		return nil, err
	}
	if resolved.File.ID == resolved.Account.RootFolderID {
		return nil, errors.New("refusing to trash the account's root folder")
	}
	backend, err := a.backendFor(ctx, resolved.Account)
	if err != nil {
		return nil, err
	}
	if err := backend.Trash(ctx, resolved.File.ID); err != nil {
		return nil, err
	}
	_ = a.Store.MarkTrashed(resolved.Account.Name, resolved.File.ID)
	return resolved, nil
}

// WorkspaceBind binds localDir to a remote folder (creating the remote folder if writable and missing).
func (a *App) WorkspaceBind(ctx context.Context, localDir, remoteTargetSpec string, force bool) (*workspace.Workspace, error) {
	t, err := config.ParseTarget(remoteTargetSpec, a.Config.DefaultAccount)
	if err != nil {
		return nil, err
	}
	acct, err := a.Config.ResolveAccount(t.Account)
	if err != nil {
		return nil, err
	}

	resolved, err := a.ResolveTarget(ctx, remoteTargetSpec, true)
	if err != nil {
		// If path doesn't exist yet and account is writable, create the remote folder automatically!
		if t.FileID == "" && t.Path != "" && acct.Access == config.AccessRW && acct.Mode != config.ModeReadOnly {
			resolved, err = a.Mkdir(ctx, acct.Name+":/"+t.Path)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	if !resolved.File.IsFolder() {
		return nil, fmt.Errorf("remote target %s is a file, not a folder", remoteTargetSpec)
	}
	return workspace.Bind(localDir, acct.Name, resolved.File.ID, resolved.Path, force)
}

func (a *App) WorkspacePull(ctx context.Context, dir string, opts workspace.PullOptions) (*workspace.PullResult, error) {
	ws, err := workspace.Discover(dir)
	if err != nil {
		return nil, err
	}
	acct, err := a.Config.ResolveAccount(ws.Manifest.Account)
	if err != nil {
		return nil, err
	}
	backend, err := a.backendFor(ctx, acct)
	if err != nil {
		return nil, err
	}
	res, err := workspace.Pull(ctx, ws, acct, a.Store, backend, opts)
	if err != nil {
		return nil, err
	}
	if res != nil {
		if res.Downloaded == nil {
			res.Downloaded = []string{}
		}
		if res.Exported == nil {
			res.Exported = []string{}
		}
		if res.Skipped == nil {
			res.Skipped = []string{}
		}
	}
	return res, nil
}

func (a *App) WorkspaceStatus(ctx context.Context, dir string, refreshRemote bool) (*workspace.Workspace, []workspace.StatusEntry, error) {
	ws, err := workspace.Discover(dir)
	if err != nil {
		return nil, nil, err
	}
	acct, err := a.Config.ResolveAccount(ws.Manifest.Account)
	if err != nil {
		return nil, nil, err
	}
	var backend drive.Backend
	if refreshRemote {
		backend, err = a.backendFor(ctx, acct)
		if err != nil {
			return nil, nil, err
		}
	}
	entries, err := workspace.Status(ctx, ws, acct, a.Store, backend, refreshRemote)
	if err != nil {
		return ws, nil, err
	}
	if entries == nil {
		entries = []workspace.StatusEntry{}
	}
	return ws, entries, nil
}

func (a *App) WorkspaceDiff(ctx context.Context, dir string, filterPaths []string) ([]workspace.FileDiff, error) {
	ws, entries, err := a.WorkspaceStatus(ctx, dir, false)
	if err != nil {
		return nil, err
	}
	diffs, err := workspace.Diff(ws, entries, filterPaths)
	if err != nil {
		return nil, err
	}
	if diffs == nil {
		diffs = []workspace.FileDiff{}
	}
	return diffs, nil
}

func (a *App) WorkspacePush(ctx context.Context, dir string, opts workspace.PushOptions) (*workspace.PushResult, error) {
	ws, err := workspace.Discover(dir)
	if err != nil {
		return nil, err
	}
	acct, err := a.Config.ResolveAccount(ws.Manifest.Account)
	if err != nil {
		return nil, err
	}
	backend, err := a.backendFor(ctx, acct)
	if err != nil {
		return nil, err
	}
	res, err := workspace.Push(ctx, ws, acct, a.Store, backend, opts)
	if err != nil {
		return nil, err
	}
	if res != nil && res.Actions == nil {
		res.Actions = []workspace.PushAction{}
	}
	return res, nil
}

// Move moves a remote file or folder into destFolderSpec with an optional rename.
func (a *App) Move(ctx context.Context, srcSpec, destFolderSpec, rename string) (*ResolvedTarget, error) {
	src, err := a.ResolveTarget(ctx, srcSpec, true)
	if err != nil {
		return nil, err
	}
	if err := src.Account.RequireWrite(); err != nil {
		return nil, err
	}
	if src.File.ID == src.Account.RootFolderID {
		return nil, errors.New("refusing to move account root folder")
	}

	destTarget, err := config.ParseTarget(destFolderSpec, src.Account.Name)
	if err != nil {
		return nil, err
	}
	if destTarget.Account != src.Account.Name {
		return nil, fmt.Errorf("cannot move across accounts (%s -> %s); copy via local pull/upload instead", src.Account.Name, destTarget.Account)
	}
	dest, err := a.ResolveTarget(ctx, destTarget.Display(), true)
	if err != nil {
		if destTarget.FileID == "" && destTarget.Path != "" {
			dest, err = a.Mkdir(ctx, src.Account.Name+":/"+destTarget.Path)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	if !dest.File.IsFolder() {
		return nil, fmt.Errorf("destination %s is not a folder", destFolderSpec)
	}

	backend, err := a.backendFor(ctx, src.Account)
	if err != nil {
		return nil, err
	}
	origParent := ""
	if len(src.File.Parents) > 0 {
		origParent = src.File.Parents[0]
	}
	updated, err := backend.Move(ctx, src.File.ID, dest.File.ID, origParent, rename)
	if err != nil {
		return nil, err
	}
	_ = a.Store.UpsertFile(src.Account.Name, updated)
	newPath, _ := a.Store.BuildPath(src.Account.Name, src.Account.RootFolderID, updated.ID)
	return &ResolvedTarget{Account: src.Account, File: updated, Path: newPath}, nil
}

// Audit runs an instant SQLite health & messiness audit on a Drive account or folder subtree.
func (a *App) Audit(ctx context.Context, targetSpec string, maxItems int, refresh bool) (*organize.AuditReport, error) {
	t, err := config.ParseTarget(targetSpec, a.Config.DefaultAccount)
	if err != nil {
		return nil, err
	}
	acct, err := a.Config.ResolveAccount(t.Account)
	if err != nil {
		return nil, err
	}
	if refresh {
		if _, err := a.Sync(ctx, acct.Name, false, false); err != nil {
			return nil, err
		}
	}
	resolved, err := a.ResolveTarget(ctx, targetSpec, true)
	if err != nil {
		return nil, err
	}
	if !resolved.File.IsFolder() {
		return nil, fmt.Errorf("audit target %s is a file, not a folder", targetSpec)
	}
	return organize.AuditSubtree(a.Store, acct.Name, resolved.File.ID, resolved.Path, maxItems)
}

// AuditAll runs a unified SQLite health & storage audit across all configured accounts.
func (a *App) AuditAll(ctx context.Context, maxItems int, refresh bool) (*organize.PooledAuditReport, error) {
	names := a.Config.SortedAccountNames()
	if len(names) == 0 {
		return nil, errors.New("no accounts configured; run `agentdrive auth login <name>`")
	}
	if refresh {
		if _, err := a.Sync(ctx, "", true, false); err != nil {
			return nil, err
		}
	}

	scopes := make([]organize.AccountScope, 0, len(names))
	for _, name := range names {
		acct := a.Config.Accounts[name]
		if st, err := a.Store.GetAccountState(acct.Name); err == nil && st == nil {
			if _, err := a.Sync(ctx, acct.Name, false, true); err != nil {
				return nil, err
			}
		}
		scopes = append(scopes, organize.AccountScope{
			Account:      acct.Name,
			RootFolderID: acct.RootFolderID,
			ScopePath:    "/",
		})
	}
	return organize.AuditAll(a.Store, scopes, maxItems)
}

// ValidatePlan validates a declarative reorganisation plan against SQLite without touching Drive.
func (a *App) ValidatePlan(plan *organize.Plan, accountOverride string) (*organize.ValidationReport, error) {
	acctName := accountOverride
	if acctName == "" {
		acctName = plan.Account
	}
	acct, err := a.Config.ResolveAccount(acctName)
	if err != nil {
		return nil, err
	}
	return organize.ValidatePlan(plan, acct, a.Store), nil
}

// ApplyPlan validates and executes (or dry-runs) a declarative reorganisation plan.
func (a *App) ApplyPlan(ctx context.Context, plan *organize.Plan, accountOverride string, dryRun bool) (*organize.ApplyResult, error) {
	acctName := accountOverride
	if acctName == "" {
		acctName = plan.Account
	}
	acct, err := a.Config.ResolveAccount(acctName)
	if err != nil {
		return nil, err
	}
	var backend drive.Backend
	if !dryRun {
		backend, err = a.backendFor(ctx, acct)
		if err != nil {
			return nil, err
		}
	}
	return organize.ApplyPlan(ctx, plan, acct, a.Store, backend, a.Paths.JournalsDir(), dryRun)
}

// RollbackJournal reverts an applied reorganisation journal in reverse order.
func (a *App) RollbackJournal(ctx context.Context, journal *organize.Journal, accountOverride string, dryRun bool) (*organize.RollbackResult, error) {
	acctName := accountOverride
	if acctName == "" {
		acctName = journal.Account
	}
	acct, err := a.Config.ResolveAccount(acctName)
	if err != nil {
		return nil, err
	}
	var backend drive.Backend
	if !dryRun {
		backend, err = a.backendFor(ctx, acct)
		if err != nil {
			return nil, err
		}
	}
	return organize.RollbackJournal(ctx, journal, acct, a.Store, backend, dryRun)
}

// BuildMountFS creates a WebDAV DriveFS for one account or all accounts.
func (a *App) BuildMountFS(ctx context.Context, accountName string, allAccounts bool, opts mount.Options) (*mount.DriveFS, []config.Account, error) {
	var accounts []config.Account
	if allAccounts {
		for _, name := range a.Config.SortedAccountNames() {
			accounts = append(accounts, a.Config.Accounts[name])
		}
		if len(accounts) == 0 {
			return nil, nil, errors.New("no accounts configured; run `agentdrive auth login <name>`")
		}
	} else {
		acct, err := a.Config.ResolveAccount(accountName)
		if err != nil {
			return nil, nil, err
		}
		accounts = append(accounts, acct)
	}

	mounts := make([]mount.AccountMount, 0, len(accounts))
	for _, acct := range accounts {
		backend, err := a.backendFor(ctx, acct)
		if err != nil {
			return nil, nil, fmt.Errorf("connect account %q: %w", acct.Name, err)
		}
		if st, _ := a.Store.GetAccountState(acct.Name); st == nil {
			if _, err := a.Store.SyncAccount(ctx, acct.Name, acct.RootFolderID, acct.RootFolderName, backend, true); err != nil {
				return nil, nil, fmt.Errorf("initial sync %q: %w", acct.Name, err)
			}
		}
		mounts = append(mounts, mount.AccountMount{Account: acct, Backend: backend})
	}
	if opts.CacheDir == "" && opts.DiskCacheMaxBytes >= 0 {
		opts.CacheDir = a.Paths.MountCacheDir()
	}
	dfs, err := mount.NewDriveFS(a.Store, mounts, opts)
	return dfs, accounts, err
}

func detectUploadMime(localPath string) string {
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
