package mount

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cheese-zj/agentdrive/internal/drive"
)

const (
	// FPRootIdentifier matches NSFileProviderItemIdentifier.rootContainer.rawValue on macOS.
	FPRootIdentifier = "NSFileProviderRootContainerItemIdentifier"

	fpAPIPrefix          = "/_agentdrive/fp/v1/"
	fpDefaultPageSize    = 500
	fpMaxPageSize        = 2000
	fpMaxWorkingSetItems = 1000
	fpChangeLogCap       = 512
)

// FPItem is the normalised item representation returned to the macOS File Provider extension.
type FPItem struct {
	ID              string `json:"id"`
	ParentID        string `json:"parent_id"`
	Name            string `json:"name"`
	MimeType        string `json:"mime_type"`
	IsFolder        bool   `json:"is_folder"`
	IsExport        bool   `json:"is_export,omitempty"`
	IsSyntheticURL  bool   `json:"is_synthetic_url,omitempty"`
	Size            *int64 `json:"size,omitempty"`
	ChildCount      *int   `json:"child_count,omitempty"`
	ModifiedTime    string `json:"modified_time"`
	ContentVersion  string `json:"content_version"`
	MetadataVersion string `json:"metadata_version"`
	Writable        bool   `json:"writable"`
	Renamable       bool   `json:"renamable"`
	Reparentable    bool   `json:"reparentable"`
	Deletable       bool   `json:"deletable"`
}

type fpListResponse struct {
	Items      []FPItem `json:"items"`
	NextCursor string   `json:"next_cursor,omitempty"`
	SyncAnchor string   `json:"sync_anchor,omitempty"`
}

type fpChangesResponse struct {
	Updated     []FPItem `json:"updated"`
	Deleted     []string `json:"deleted"`
	SyncAnchor  string   `json:"sync_anchor"`
	MoreComing  bool     `json:"more_coming"`
}

type fpHealthResponse struct {
	OK         bool     `json:"ok"`
	Accounts   []string `json:"accounts"`
	ReadOnly   bool     `json:"read_only"`
	SyncAnchor string   `json:"sync_anchor"`
}

type fpAnchorResponse struct {
	SyncAnchor string `json:"sync_anchor"`
}

type fpErrorResponse struct {
	Error      string  `json:"error"`
	Message    string  `json:"message,omitempty"`
	Item       *FPItem `json:"item,omitempty"`
	SyncAnchor string  `json:"sync_anchor,omitempty"`
}

type fpPatchRequest struct {
	Name     *string `json:"name,omitempty"`
	ParentID *string `json:"parent_id,omitempty"`
}

type fpChangeRecord struct {
	fromAnchor string
	toAnchor   string
	updatedIDs []string
	deletedIDs []string
}

type fpWorkingSetSnap struct {
	localMod int64
	dataVer  int64
	items    []FPItem
}

type fpBridge struct {
	dfs       *DriveFS
	authToken string
	bootID    string

	mu      sync.Mutex
	wsCache map[string]*fpWorkingSetSnap
	changes map[string][]fpChangeRecord
}

// NewFileProviderHandler returns an authenticated localhost HTTP bridge for the
// native macOS NSFileProviderReplicatedExtension, backed by DriveFS's SQLite index,
// 3-tier cache, streaming downloader, and Google Drive backend.
func NewFileProviderHandler(dfs *DriveFS, authToken string) http.Handler {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	b := &fpBridge{
		dfs:       dfs,
		authToken: strings.TrimSpace(authToken),
		bootID:    hex.EncodeToString(raw[:]),
		wsCache:   make(map[string]*fpWorkingSetSnap),
		changes:   make(map[string][]fpChangeRecord),
	}
	return http.HandlerFunc(b.serveHTTP)
}

func (b *fpBridge) currentAnchor() string {
	localMod, dataVer := b.dfs.store.ChangeVersion()
	return fmt.Sprintf("%s:%d:%d", b.bootID, localMod, dataVer)
}

func (b *fpBridge) recordMutation(account, fromAnchor string, updatedIDs, deletedIDs []string) {
	toAnchor := b.currentAnchor()
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.wsCache, account)
	if fromAnchor == toAnchor {
		return
	}
	log := b.changes[account]
	log = append(log, fpChangeRecord{
		fromAnchor: fromAnchor,
		toAnchor:   toAnchor,
		updatedIDs: append([]string(nil), updatedIDs...),
		deletedIDs: append([]string(nil), deletedIDs...),
	})
	if len(log) > fpChangeLogCap {
		log = log[len(log)-fpChangeLogCap:]
	}
	b.changes[account] = log
}

func (b *fpBridge) checkAuth(r *http.Request) bool {
	if b.authToken == "" {
		return true
	}
	const prefix = "Bearer "
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, prefix) {
		return false
	}
	got := hdr[len(prefix):]
	return subtle.ConstantTimeCompare([]byte(got), []byte(b.authToken)) == 1
}

func (b *fpBridge) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if !b.checkAuth(r) {
		writeFPJSON(w, http.StatusUnauthorized, fpErrorResponse{Error: "unauthorized", Message: "missing or invalid bearer token"})
		return
	}
	if !strings.HasPrefix(r.URL.Path, fpAPIPrefix) {
		writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
		return
	}
	tail := strings.TrimPrefix(r.URL.Path, fpAPIPrefix)
	tail = strings.Trim(tail, "/")

	if tail == "health" && r.Method == http.MethodGet {
		writeFPJSON(w, http.StatusOK, fpHealthResponse{
			OK:         true,
			Accounts:   append([]string(nil), b.dfs.acctOrder...),
			ReadOnly:   b.dfs.opts.ReadOnly,
			SyncAnchor: b.currentAnchor(),
		})
		return
	}

	parts := strings.Split(tail, "/")
	if len(parts) < 3 || parts[0] != "accounts" {
		writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
		return
	}
	acctName, err := url.PathUnescape(parts[1])
	if err != nil {
		writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "bad_request", Message: "invalid account path"})
		return
	}
	am, ok := b.dfs.accounts[acctName]
	if !ok {
		writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "account_not_found", Message: fmt.Sprintf("account %q is not mounted", acctName)})
		return
	}

	sub := parts[2:]
	switch {
	case len(sub) == 1 && sub[0] == "anchor" && r.Method == http.MethodGet:
		writeFPJSON(w, http.StatusOK, fpAnchorResponse{SyncAnchor: b.currentAnchor()})

	case len(sub) == 1 && sub[0] == "working-set" && r.Method == http.MethodGet:
		b.handleWorkingSet(w, r, am)

	case len(sub) == 1 && sub[0] == "changes" && r.Method == http.MethodGet:
		b.handleChanges(w, r, am)

	case len(sub) == 1 && sub[0] == "sync" && r.Method == http.MethodPost:
		b.handleSync(w, r, am)

	case len(sub) == 1 && sub[0] == "items" && r.Method == http.MethodPost:
		b.handleCreateItem(w, r, am)

	case len(sub) == 2 && sub[0] == "items":
		itemID, err := url.PathUnescape(sub[1])
		if err != nil || itemID == "" {
			writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "bad_request", Message: "invalid item id"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			b.handleGetItem(w, r, am, itemID)
		case http.MethodPatch:
			b.handlePatchItem(w, r, am, itemID)
		case http.MethodDelete:
			b.handleDeleteItem(w, r, am, itemID)
		default:
			writeFPJSON(w, http.StatusMethodNotAllowed, fpErrorResponse{Error: "method_not_allowed"})
		}

	case len(sub) == 3 && sub[0] == "items" && sub[2] == "children" && r.Method == http.MethodGet:
		itemID, err := url.PathUnescape(sub[1])
		if err != nil || itemID == "" {
			writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "bad_request", Message: "invalid item id"})
			return
		}
		b.handleListChildren(w, r, am, itemID)

	case len(sub) == 3 && sub[0] == "items" && sub[2] == "content":
		itemID, err := url.PathUnescape(sub[1])
		if err != nil || itemID == "" {
			writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "bad_request", Message: "invalid item id"})
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			b.handleGetContent(w, r, am, itemID, r.Method == http.MethodHead)
		case http.MethodPut:
			b.handlePutContent(w, r, am, itemID)
		default:
			writeFPJSON(w, http.StatusMethodNotAllowed, fpErrorResponse{Error: "method_not_allowed"})
		}

	default:
		writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
	}
}

func (b *fpBridge) accountWritable(am AccountMount) bool {
	return !b.dfs.opts.ReadOnly && am.Account.RequireWrite() == nil
}

func (b *fpBridge) toFPParentID(am AccountMount, parentDriveID string) string {
	if parentDriveID == "" || parentDriveID == am.Account.RootFolderID {
		return FPRootIdentifier
	}
	return parentDriveID
}

func (b *fpBridge) fromFPID(am AccountMount, fpID string) string {
	if fpID == "" || fpID == FPRootIdentifier {
		return am.Account.RootFolderID
	}
	return fpID
}

func (b *fpBridge) buildRootItem(am AccountMount) FPItem {
	mod := b.dfs.accountModTime(am.Account.Name)
	var childCount *int
	if snap, err := b.dfs.tree.GetDir(am.Account.Name, am.Account.RootFolderID); err == nil {
		n := len(snap.entries)
		childCount = &n
	}
	writable := b.accountWritable(am)
	return FPItem{
		ID:              FPRootIdentifier,
		ParentID:        FPRootIdentifier,
		Name:            am.Account.Name,
		MimeType:        drive.MimeFolder,
		IsFolder:        true,
		ChildCount:      childCount,
		ModifiedTime:    mod.UTC().Format(time.RFC3339Nano),
		ContentVersion:  "root",
		MetadataVersion: fmt.Sprintf("root:%d", mod.UTC().UnixNano()),
		Writable:        writable,
		Renamable:       false,
		Reparentable:    false,
		Deletable:       false,
	}
}

func (b *fpBridge) buildFPItem(am AccountMount, ve *virtualEntry, parentDriveID string) FPItem {
	f := ve.File
	mod := b.dfs.stableModTime(f.ModifiedTime)
	parentFPID := b.toFPParentID(am, parentDriveID)
	writableAcct := b.accountWritable(am)

	item := FPItem{
		ID:             f.ID,
		ParentID:       parentFPID,
		Name:           ve.VirtualName,
		MimeType:       b.dfs.entryContentType(ve),
		IsFolder:       f.IsFolder(),
		IsExport:       ve.IsExport,
		IsSyntheticURL: ve.IsSyntheticURL,
		ModifiedTime:   mod.UTC().Format(time.RFC3339Nano),
	}

	var sizeForVer int64
	if f.IsFolder() {
		item.ContentVersion = "dir"
		item.Writable = writableAcct
		item.Renamable = writableAcct
		item.Reparentable = writableAcct
		item.Deletable = writableAcct
	} else if ve.IsExport {
		// Leave Size nil until cached so File Provider does not assume an uncached Google Doc is 0 bytes.
		key := exportCacheKey(am.Account.Name, f)
		if n, ok := b.dfs.memCache.Len(key); ok {
			sz := int64(n)
			item.Size = &sz
			sizeForVer = sz
		} else if n, ok := b.dfs.diskCache.BlobSize(key); ok {
			sz := n
			item.Size = &sz
			sizeForVer = sz
		}
		item.ContentVersion = fmt.Sprintf("e:%d:%d", mod.UTC().UnixNano(), sizeForVer)
		item.Writable = false
		item.Renamable = false
		item.Reparentable = writableAcct
		item.Deletable = writableAcct
	} else if ve.IsSyntheticURL {
		sz := int64(len(ve.SyntheticContent))
		item.Size = &sz
		sizeForVer = sz
		item.ContentVersion = fmt.Sprintf("u:%d:%d", mod.UTC().UnixNano(), sz)
		item.Writable = false
		item.Renamable = false
		item.Reparentable = writableAcct
		item.Deletable = writableAcct
	} else {
		sz := f.Size
		if sz < 0 {
			sz = 0
		}
		item.Size = &sz
		sizeForVer = sz
		ver := f.MD5
		if ver == "" {
			ver = strconv.FormatInt(mod.UTC().UnixNano(), 10)
		}
		item.ContentVersion = fmt.Sprintf("f:%s:%d", ver, sz)
		item.Writable = writableAcct
		item.Renamable = writableAcct
		item.Reparentable = writableAcct
		item.Deletable = writableAcct
	}

	item.MetadataVersion = fmt.Sprintf("m:%s:%s:%s:%d:%d", parentFPID, ve.VirtualName, item.MimeType, sizeForVer, mod.UTC().UnixNano())
	return item
}

// resolveItemByID locates a non-trashed item reachable from the account's root folder
// and returns its disambiguated virtualEntry and canonical parent Drive ID.
func (b *fpBridge) resolveItemByID(am AccountMount, itemID string) (*virtualEntry, string, error) {
	if itemID == FPRootIdentifier || itemID == am.Account.RootFolderID {
		return nil, "", nil
	}
	f, err := b.dfs.store.GetFile(am.Account.Name, itemID)
	if err != nil || f == nil || f.Trashed {
		return nil, "", errNotFound
	}
	parentDriveID := b.pickCanonicalParent(am, f)
	if parentDriveID == "" {
		return nil, "", errNotFound
	}
	snap, err := b.dfs.tree.GetDir(am.Account.Name, parentDriveID)
	if err != nil {
		return nil, "", err
	}
	ve, ok := snap.byID[itemID]
	if !ok {
		return nil, "", errNotFound
	}
	return ve, parentDriveID, nil
}

// pickCanonicalParent chooses the first parent of f that leads back to am.Account.RootFolderID.
func (b *fpBridge) pickCanonicalParent(am AccountMount, f *drive.File) string {
	for _, p := range f.Parents {
		if p == am.Account.RootFolderID {
			return p
		}
	}
	for _, p := range f.Parents {
		if b.isReachableFromRoot(am, p) {
			return p
		}
	}
	return ""
}

func (b *fpBridge) isReachableFromRoot(am AccountMount, folderID string) bool {
	curr := folderID
	visited := make(map[string]bool, 8)
	for depth := 0; depth < 128; depth++ {
		if curr == am.Account.RootFolderID {
			return true
		}
		if curr == "" || visited[curr] {
			return false
		}
		visited[curr] = true
		f, err := b.dfs.store.GetFile(am.Account.Name, curr)
		if err != nil || f == nil || f.Trashed || !f.IsFolder() || len(f.Parents) == 0 {
			return false
		}
		next := ""
		for _, p := range f.Parents {
			if p == am.Account.RootFolderID {
				return true
			}
			if !visited[p] {
				next = p
				break
			}
		}
		curr = next
	}
	return false
}

func (b *fpBridge) handleGetItem(w http.ResponseWriter, _ *http.Request, am AccountMount, itemID string) {
	if itemID == FPRootIdentifier || itemID == am.Account.RootFolderID {
		writeFPJSON(w, http.StatusOK, b.buildRootItem(am))
		return
	}
	ve, parentDriveID, err := b.resolveItemByID(am, itemID)
	if err != nil {
		if errors.Is(err, errNotFound) {
			writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
			return
		}
		writeFPJSON(w, http.StatusInternalServerError, fpErrorResponse{Error: "internal_error", Message: err.Error()})
		return
	}
	writeFPJSON(w, http.StatusOK, b.buildFPItem(am, ve, parentDriveID))
}

func parseCursorAndLimit(r *http.Request) (int, int) {
	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("cursor")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			offset = n
		}
	}
	limit := fpDefaultPageSize
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > fpMaxPageSize {
		limit = fpMaxPageSize
	}
	return offset, limit
}

func (b *fpBridge) handleListChildren(w http.ResponseWriter, r *http.Request, am AccountMount, itemID string) {
	folderDriveID := b.fromFPID(am, itemID)
	if folderDriveID != am.Account.RootFolderID {
		ve, _, err := b.resolveItemByID(am, folderDriveID)
		if err != nil {
			writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
			return
		}
		if !ve.File.IsFolder() {
			writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "not_a_folder"})
			return
		}
	}

	snap, err := b.dfs.tree.GetDir(am.Account.Name, folderDriveID)
	if err != nil {
		writeFPJSON(w, http.StatusInternalServerError, fpErrorResponse{Error: "internal_error", Message: err.Error()})
		return
	}

	offset, limit := parseCursorAndLimit(r)
	if offset > len(snap.entries) {
		offset = len(snap.entries)
	}
	end := offset + limit
	if end > len(snap.entries) {
		end = len(snap.entries)
	}

	items := make([]FPItem, 0, end-offset)
	for _, ve := range snap.entries[offset:end] {
		items = append(items, b.buildFPItem(am, ve, folderDriveID))
	}
	nextCursor := ""
	if end < len(snap.entries) {
		nextCursor = strconv.Itoa(end)
	}
	writeFPJSON(w, http.StatusOK, fpListResponse{
		Items:      items,
		NextCursor: nextCursor,
		SyncAnchor: b.currentAnchor(),
	})
}

func (b *fpBridge) getWorkingSetItems(am AccountMount) ([]FPItem, string, error) {
	localMod, dataVer := b.dfs.store.ChangeVersion()
	anchor := fmt.Sprintf("%s:%d:%d", b.bootID, localMod, dataVer)

	b.mu.Lock()
	if snap, ok := b.wsCache[am.Account.Name]; ok && snap.localMod == localMod && snap.dataVer == dataVer {
		items := snap.items
		b.mu.Unlock()
		return items, anchor, nil
	}
	b.mu.Unlock()

	// BFS from account root folder, bounded by fpMaxWorkingSetItems so large Drives
	// (hundreds of thousands of items) activate in milliseconds while all deeper folders
	// remain browsable on-demand via GET /items/{folderID}/children.
	visitedFolders := map[string]bool{am.Account.RootFolderID: true}
	queue := []string{am.Account.RootFolderID}
	var all []FPItem

	for len(queue) > 0 && len(all) < fpMaxWorkingSetItems {
		folderID := queue[0]
		queue = queue[1:]

		snap, err := b.dfs.tree.GetDir(am.Account.Name, folderID)
		if err != nil {
			return nil, "", err
		}
		for _, ve := range snap.entries {
			all = append(all, b.buildFPItem(am, ve, folderID))
			if len(all) >= fpMaxWorkingSetItems {
				break
			}
			if ve.File.IsFolder() && !visitedFolders[ve.File.ID] {
				visitedFolders[ve.File.ID] = true
				queue = append(queue, ve.File.ID)
			}
		}
	}

	b.mu.Lock()
	b.wsCache[am.Account.Name] = &fpWorkingSetSnap{
		localMod: localMod,
		dataVer:  dataVer,
		items:    all,
	}
	b.mu.Unlock()
	return all, anchor, nil
}

func (b *fpBridge) handleWorkingSet(w http.ResponseWriter, r *http.Request, am AccountMount) {
	all, anchor, err := b.getWorkingSetItems(am)
	if err != nil {
		writeFPJSON(w, http.StatusInternalServerError, fpErrorResponse{Error: "internal_error", Message: err.Error()})
		return
	}
	offset, limit := parseCursorAndLimit(r)
	if offset > len(all) {
		offset = len(all)
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	nextCursor := ""
	if end < len(all) {
		nextCursor = strconv.Itoa(end)
	}
	writeFPJSON(w, http.StatusOK, fpListResponse{
		Items:      all[offset:end],
		NextCursor: nextCursor,
		SyncAnchor: anchor,
	})
}

func (b *fpBridge) handleChanges(w http.ResponseWriter, r *http.Request, am AccountMount) {
	oldAnchor := strings.TrimSpace(r.URL.Query().Get("anchor"))
	currAnchor := b.currentAnchor()

	if oldAnchor != "" && oldAnchor == currAnchor {
		writeFPJSON(w, http.StatusOK, fpChangesResponse{
			Updated:    []FPItem{},
			Deleted:    []string{},
			SyncAnchor: currAnchor,
			MoreComing: false,
		})
		return
	}

	// Attempt to stitch tracked FP mutation records from oldAnchor -> currAnchor.
	b.mu.Lock()
	log := append([]fpChangeRecord(nil), b.changes[am.Account.Name]...)
	b.mu.Unlock()

	if oldAnchor != "" && len(log) > 0 {
		startIdx := -1
		for i, rec := range log {
			if rec.fromAnchor == oldAnchor {
				startIdx = i
				break
			}
		}
		if startIdx >= 0 {
			cursor := oldAnchor
			updatedSet := make(map[string]bool)
			deletedSet := make(map[string]bool)
			contiguous := true
			for i := startIdx; i < len(log); i++ {
				rec := log[i]
				if rec.fromAnchor != cursor {
					contiguous = false
					break
				}
				for _, id := range rec.updatedIDs {
					delete(deletedSet, id)
					updatedSet[id] = true
				}
				for _, id := range rec.deletedIDs {
					delete(updatedSet, id)
					deletedSet[id] = true
				}
				cursor = rec.toAnchor
			}
			if contiguous && cursor == currAnchor {
				updated := make([]FPItem, 0, len(updatedSet))
				deleted := make([]string, 0, len(deletedSet))
				for id := range updatedSet {
					ve, parentID, err := b.resolveItemByID(am, id)
					if err == nil && ve != nil {
						updated = append(updated, b.buildFPItem(am, ve, parentID))
					} else {
						deleted = append(deleted, id)
					}
				}
				for id := range deletedSet {
					deleted = append(deleted, id)
				}
				writeFPJSON(w, http.StatusOK, fpChangesResponse{
					Updated:    updated,
					Deleted:    deleted,
					SyncAnchor: currAnchor,
					MoreComing: false,
				})
				return
			}
		}
	}

	// Anchor is from an earlier process boot, full sync, or external CLI write:
	// signal syncAnchorExpired so macOS fileproviderd reconciles cleanly from SQLite.
	writeFPJSON(w, http.StatusGone, fpErrorResponse{
		Error:      "sync_anchor_expired",
		SyncAnchor: currAnchor,
	})
}

func (b *fpBridge) handleSync(w http.ResponseWriter, r *http.Request, am AccountMount) {
	st, err := b.dfs.SyncAccount(r.Context(), am.Account.Name)
	if err != nil {
		writeFPJSON(w, http.StatusBadGateway, fpErrorResponse{Error: "sync_failed", Message: err.Error()})
		return
	}
	writeFPJSON(w, http.StatusOK, map[string]any{
		"mode":          st.Mode,
		"files_indexed": st.FilesIndexed,
		"changes_count": st.ChangesCount,
		"sync_anchor":   b.currentAnchor(),
	})
}

func (b *fpBridge) handleGetContent(w http.ResponseWriter, r *http.Request, am AccountMount, itemID string, headOnly bool) {
	ve, _, err := b.resolveItemByID(am, itemID)
	if err != nil {
		writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
		return
	}
	if ve.File.IsFolder() {
		writeFPJSON(w, http.StatusMethodNotAllowed, fpErrorResponse{Error: "is_folder"})
		return
	}
	b.dfs.serveDriveFile(w, r, am, ve, headOnly)
}

func (b *fpBridge) handleCreateItem(w http.ResponseWriter, r *http.Request, am AccountMount) {
	if !b.accountWritable(am) {
		writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "read_only", Message: "mount or account is read-only"})
		return
	}

	q := r.URL.Query()
	parentFPID := strings.TrimSpace(q.Get("parent_id"))
	if parentFPID == "" {
		parentFPID = FPRootIdentifier
	}
	parentDriveID := b.fromFPID(am, parentFPID)
	if parentDriveID != am.Account.RootFolderID {
		pve, _, err := b.resolveItemByID(am, parentDriveID)
		if err != nil || pve == nil || !pve.File.IsFolder() {
			writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "parent_not_found"})
			return
		}
	}

	name := normNFCName(strings.TrimSpace(q.Get("name")))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "invalid_name"})
		return
	}
	isFolder := strings.EqualFold(q.Get("is_folder"), "true") || q.Get("is_folder") == "1"
	allowOverwrite := strings.EqualFold(q.Get("allow_overwrite"), "true") || q.Get("allow_overwrite") == "1"

	snap, err := b.dfs.tree.GetDir(am.Account.Name, parentDriveID)
	if err != nil {
		writeFPJSON(w, http.StatusInternalServerError, fpErrorResponse{Error: "internal_error", Message: err.Error()})
		return
	}
	if existing, exists := snap.byLower[strings.ToLower(name)]; exists && !allowOverwrite {
		exItem := b.buildFPItem(am, existing, parentDriveID)
		writeFPJSON(w, http.StatusConflict, fpErrorResponse{
			Error:   "filename_collision",
			Message: fmt.Sprintf("item %q already exists", name),
			Item:    &exItem,
		})
		return
	}

	fromAnchor := b.currentAnchor()

	if isFolder {
		fld, err := am.Backend.EnsureFolder(r.Context(), parentDriveID, name)
		if err != nil {
			writeFPJSON(w, http.StatusBadGateway, fpErrorResponse{Error: "drive_error", Message: err.Error()})
			return
		}
		_ = b.dfs.store.UpsertFile(am.Account.Name, fld)
		b.dfs.tree.InvalidateFolder(am.Account.Name, parentDriveID)
		b.recordMutation(am.Account.Name, fromAnchor, []string{fld.ID}, nil)

		ve, pID, err := b.resolveItemByID(am, fld.ID)
		if err != nil {
			ve = &virtualEntry{VirtualName: name, File: fld}
			pID = parentDriveID
		}
		writeFPJSON(w, http.StatusCreated, b.buildFPItem(am, ve, pID))
		return
	}

	spool, err := b.dfs.spoolUploadBody(r.Body, b.dfs.opts.MaxUploadBytes)
	if err != nil {
		if errors.Is(err, errUploadTooLarge) {
			writeFPJSON(w, http.StatusRequestEntityTooLarge, fpErrorResponse{Error: "too_large", Message: err.Error()})
			return
		}
		writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "read_body_failed", Message: err.Error()})
		return
	}
	defer spool.Cleanup()

	mt := detectContentTypeForName(name, q.Get("mime_type"))
	created, err := am.Backend.UploadNew(r.Context(), parentDriveID, name, mt, spool.Reader())
	if err != nil {
		writeFPJSON(w, http.StatusBadGateway, fpErrorResponse{Error: "drive_error", Message: err.Error()})
		return
	}
	_ = b.dfs.store.UpsertFile(am.Account.Name, created)
	if spool.tempFile != nil {
		tempPath := spool.DetachTempFile()
		b.dfs.seedReadCacheFromTempFile(am.Account.Name, created, tempPath, spool.size)
	} else {
		b.dfs.seedReadCaches(am.Account.Name, created, spool.memBytes)
	}
	b.dfs.tree.InvalidateFolder(am.Account.Name, parentDriveID)
	b.recordMutation(am.Account.Name, fromAnchor, []string{created.ID}, nil)

	ve, pID, err := b.resolveItemByID(am, created.ID)
	if err != nil {
		ve = &virtualEntry{VirtualName: name, File: created}
		pID = parentDriveID
	}
	writeFPJSON(w, http.StatusCreated, b.buildFPItem(am, ve, pID))
}

func (b *fpBridge) handlePutContent(w http.ResponseWriter, r *http.Request, am AccountMount, itemID string) {
	if !b.accountWritable(am) {
		writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "read_only"})
		return
	}
	ve, parentDriveID, err := b.resolveItemByID(am, itemID)
	if err != nil {
		writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
		return
	}
	if ve.File.IsFolder() {
		writeFPJSON(w, http.StatusMethodNotAllowed, fpErrorResponse{Error: "is_folder"})
		return
	}
	if ve.IsExport || ve.IsSyntheticURL {
		writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "google_native_readonly", Message: "cannot overwrite native Google Workspace document with raw bytes"})
		return
	}

	spool, err := b.dfs.spoolUploadBody(r.Body, b.dfs.opts.MaxUploadBytes)
	if err != nil {
		if errors.Is(err, errUploadTooLarge) {
			writeFPJSON(w, http.StatusRequestEntityTooLarge, fpErrorResponse{Error: "too_large", Message: err.Error()})
			return
		}
		writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "read_body_failed", Message: err.Error()})
		return
	}
	defer spool.Cleanup()

	fromAnchor := b.currentAnchor()
	mt := detectContentTypeForName(ve.VirtualName, r.Header.Get("Content-Type"))
	updated, err := am.Backend.UpdateContent(r.Context(), ve.File.ID, mt, spool.Reader())
	if err != nil {
		writeFPJSON(w, http.StatusBadGateway, fpErrorResponse{Error: "drive_error", Message: err.Error()})
		return
	}

	_ = b.dfs.store.UpsertFile(am.Account.Name, updated)
	b.dfs.memCache.Delete(blobCacheKey(am.Account.Name, ve.File))
	if spool.tempFile != nil {
		tempPath := spool.DetachTempFile()
		b.dfs.seedReadCacheFromTempFile(am.Account.Name, updated, tempPath, spool.size)
	} else {
		b.dfs.seedReadCaches(am.Account.Name, updated, spool.memBytes)
	}
	b.dfs.tree.InvalidateFolder(am.Account.Name, parentDriveID)
	b.recordMutation(am.Account.Name, fromAnchor, []string{updated.ID}, nil)

	nve, pID, err := b.resolveItemByID(am, updated.ID)
	if err != nil {
		nve = &virtualEntry{VirtualName: ve.VirtualName, File: updated}
		pID = parentDriveID
	}
	writeFPJSON(w, http.StatusOK, b.buildFPItem(am, nve, pID))
}

func (b *fpBridge) handlePatchItem(w http.ResponseWriter, r *http.Request, am AccountMount, itemID string) {
	if !b.accountWritable(am) {
		writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "read_only"})
		return
	}
	if itemID == FPRootIdentifier || itemID == am.Account.RootFolderID {
		writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "cannot_modify_root"})
		return
	}

	ve, origParentID, err := b.resolveItemByID(am, itemID)
	if err != nil {
		writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "not_found"})
		return
	}

	var req fpPatchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "bad_json", Message: err.Error()})
		return
	}

	newName := ""
	if req.Name != nil {
		if ve.IsExport || ve.IsSyntheticURL {
			writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "google_native_no_rename", Message: "cannot rename native Google Workspace document"})
			return
		}
		cleaned := normNFCName(strings.TrimSpace(*req.Name))
		if cleaned == "" || cleaned == "." || cleaned == ".." || strings.ContainsAny(cleaned, "/\x00") {
			writeFPJSON(w, http.StatusBadRequest, fpErrorResponse{Error: "invalid_name"})
			return
		}
		if cleaned != ve.File.Name {
			newName = cleaned
		}
	}

	dstParentID := origParentID
	if req.ParentID != nil {
		cand := b.fromFPID(am, strings.TrimSpace(*req.ParentID))
		if cand != am.Account.RootFolderID {
			pve, _, perr := b.resolveItemByID(am, cand)
			if perr != nil || pve == nil || !pve.File.IsFolder() {
				writeFPJSON(w, http.StatusNotFound, fpErrorResponse{Error: "parent_not_found"})
				return
			}
		}
		if ve.File.IsFolder() && b.isDescendantOrSelf(am, cand, ve.File.ID) {
			writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "cannot_move_into_self"})
			return
		}
		dstParentID = cand
	}

	if newName == "" && dstParentID == origParentID {
		writeFPJSON(w, http.StatusOK, b.buildFPItem(am, ve, origParentID))
		return
	}

	targetName := ve.VirtualName
	if newName != "" {
		targetName = newName
	}
	if snap, serr := b.dfs.tree.GetDir(am.Account.Name, dstParentID); serr == nil {
		if existing, exists := snap.byLower[strings.ToLower(normNFCName(targetName))]; exists && existing.File.ID != ve.File.ID {
			exItem := b.buildFPItem(am, existing, dstParentID)
			writeFPJSON(w, http.StatusConflict, fpErrorResponse{
				Error:   "filename_collision",
				Message: fmt.Sprintf("item %q already exists in destination folder", targetName),
				Item:    &exItem,
			})
			return
		}
	}

	fromAnchor := b.currentAnchor()
	updated, err := am.Backend.Move(r.Context(), ve.File.ID, dstParentID, origParentID, newName)
	if err != nil {
		writeFPJSON(w, http.StatusBadGateway, fpErrorResponse{Error: "drive_error", Message: err.Error()})
		return
	}
	_ = b.dfs.store.UpsertFile(am.Account.Name, updated)
	if ve.File.IsFolder() {
		b.dfs.tree.InvalidateAccount(am.Account.Name)
	} else {
		b.dfs.tree.InvalidateFolder(am.Account.Name, origParentID)
		if dstParentID != origParentID {
			b.dfs.tree.InvalidateFolder(am.Account.Name, dstParentID)
		}
	}
	b.recordMutation(am.Account.Name, fromAnchor, []string{updated.ID}, nil)

	nve, pID, err := b.resolveItemByID(am, updated.ID)
	if err != nil {
		name := updated.Name
		if name == "" {
			name = ve.VirtualName
		}
		nve = &virtualEntry{VirtualName: name, File: updated, IsExport: ve.IsExport, ExportSpec: ve.ExportSpec, IsSyntheticURL: ve.IsSyntheticURL, SyntheticContent: ve.SyntheticContent}
		pID = dstParentID
	}
	writeFPJSON(w, http.StatusOK, b.buildFPItem(am, nve, pID))
}

func (b *fpBridge) isDescendantOrSelf(am AccountMount, candidateID, ancestorID string) bool {
	if candidateID == ancestorID {
		return true
	}
	curr := candidateID
	visited := make(map[string]bool, 8)
	for depth := 0; depth < 128; depth++ {
		if curr == "" || curr == am.Account.RootFolderID || visited[curr] {
			return false
		}
		if curr == ancestorID {
			return true
		}
		visited[curr] = true
		f, err := b.dfs.store.GetFile(am.Account.Name, curr)
		if err != nil || f == nil || len(f.Parents) == 0 {
			return false
		}
		curr = f.Parents[0]
	}
	return false
}

func (b *fpBridge) handleDeleteItem(w http.ResponseWriter, r *http.Request, am AccountMount, itemID string) {
	if !b.accountWritable(am) {
		writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "read_only"})
		return
	}
	if itemID == FPRootIdentifier || itemID == am.Account.RootFolderID {
		writeFPJSON(w, http.StatusForbidden, fpErrorResponse{Error: "cannot_delete_root"})
		return
	}

	ve, parentDriveID, err := b.resolveItemByID(am, itemID)
	if err != nil {
		if errors.Is(err, errNotFound) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeFPJSON(w, http.StatusInternalServerError, fpErrorResponse{Error: "internal_error", Message: err.Error()})
		return
	}

	fromAnchor := b.currentAnchor()
	if err := am.Backend.Trash(r.Context(), ve.File.ID); err != nil {
		writeFPJSON(w, http.StatusBadGateway, fpErrorResponse{Error: "drive_error", Message: err.Error()})
		return
	}
	_ = b.dfs.store.MarkTrashed(am.Account.Name, ve.File.ID)
	b.dfs.memCache.Delete(blobCacheKey(am.Account.Name, ve.File))
	if ve.File.IsFolder() {
		b.dfs.tree.InvalidateAccount(am.Account.Name)
	} else {
		b.dfs.tree.InvalidateFolder(am.Account.Name, parentDriveID)
	}
	b.recordMutation(am.Account.Name, fromAnchor, nil, []string{ve.File.ID})
	w.WriteHeader(http.StatusNoContent)
}

func writeFPJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
