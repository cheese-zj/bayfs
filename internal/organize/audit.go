package organize

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

// AuditSummary gives high-level health metrics for an account or subtree.
type AuditSummary struct {
	Account              string    `json:"account"`
	ScopePath            string    `json:"scope_path"`
	TotalFiles           int       `json:"total_files"`
	TotalFolders         int       `json:"total_folders"`
	TotalBytes           int64     `json:"total_bytes"`
	WastedDuplicateBytes int64     `json:"wasted_duplicate_bytes"`
	DuplicateGroupCount  int       `json:"duplicate_group_count"`
	NameCollisionCount   int       `json:"name_collision_count"`
	RootLooseFileCount   int       `json:"root_loose_file_count"`
	ClutterFileCount     int       `json:"clutter_file_count"`
	EmptyFolderCount     int       `json:"empty_folder_count"`
	GoogleNativeCount    int       `json:"google_native_count"`
	QuotaLimit           int64     `json:"quota_limit,omitempty"`
	QuotaUsage           int64     `json:"quota_usage,omitempty"`
	QuotaDriveUsage      int64     `json:"quota_drive_usage,omitempty"`
	QuotaTrashUsage      int64     `json:"quota_trash_usage,omitempty"`
	QuotaOtherUsage      int64     `json:"quota_other_usage,omitempty"`
	LastSyncAt           time.Time `json:"last_sync_at,omitempty,omitzero"`
	Stale6mCount         int       `json:"stale_6m_count"`
	Stale6mBytes         int64     `json:"stale_6m_bytes"`
	Stale1yCount         int       `json:"stale_1y_count"`
	Stale1yBytes         int64     `json:"stale_1y_bytes"`
	Stale2yCount         int       `json:"stale_2y_count"`
	Stale2yBytes         int64     `json:"stale_2y_bytes"`
	SharedFileCount      int       `json:"shared_file_count"`
	SharedFileBytes      int64     `json:"shared_file_bytes"`
	OwnedByMeCount       int       `json:"owned_by_me_count"`
	OwnedByMeBytes       int64     `json:"owned_by_me_bytes"`
	SharedWithMeCount    int       `json:"shared_with_me_count"`
	SharedWithMeBytes    int64     `json:"shared_with_me_bytes"`
	OrphanFileCount      int       `json:"orphan_file_count"`
	HealthScore          int       `json:"health_score"`
	HealthGrade          string    `json:"health_grade"`
	HealthNotes          []string  `json:"health_notes,omitempty"`
}

// CategoryStat aggregates file count and bytes by logical file category.
type CategoryStat struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

// AgeBucket aggregates file count and bytes by last-modified age bracket.
type AgeBucket struct {
	Label string `json:"label"`
	Count int    `json:"count"`
	Bytes int64  `json:"bytes"`
}

// FileRef is a compact file reference for agent consumption.
type FileRef struct {
	ID           string    `json:"id"`
	Path         string    `json:"path"`
	Name         string    `json:"name"`
	MimeType     string    `json:"mime_type"`
	Size         int64     `json:"size"`
	MD5          string    `json:"md5,omitempty"`
	ModifiedTime time.Time `json:"modified_time,omitempty,omitzero"`
	Shared       bool      `json:"shared,omitempty"`
	OwnedByMe    bool      `json:"owned_by_me,omitempty"`
	Hint         string    `json:"hint,omitempty"`
}

// DuplicateGroup groups exact MD5-identical files.
type DuplicateGroup struct {
	MD5         string    `json:"md5"`
	Size        int64     `json:"size"`
	WastedBytes int64     `json:"wasted_bytes"`
	Files       []FileRef `json:"files"`
}

// NameCollision groups sibling items sharing an identical path in Google Drive.
type NameCollision struct {
	Path  string    `json:"path"`
	Files []FileRef `json:"files"`
}

// AuditReport is the compact, token-efficient Drive health report returned by `agentdrive audit`.
type AuditReport struct {
	Summary         AuditSummary            `json:"summary"`
	ByCategory      map[string]CategoryStat `json:"by_category"`
	AgeBuckets      []AgeBucket             `json:"age_buckets,omitempty"`
	DuplicateGroups []DuplicateGroup        `json:"duplicate_groups,omitempty"`
	NameCollisions  []NameCollision         `json:"name_collisions,omitempty"`
	RootLooseFiles  []FileRef               `json:"root_loose_files,omitempty"`
	ClutterFiles    []FileRef               `json:"clutter_files,omitempty"`
	EmptyFolders    []FileRef               `json:"empty_folders,omitempty"`
	LargestFiles    []FileRef               `json:"largest_files,omitempty"`
	StaleLargest    []FileRef               `json:"stale_largest,omitempty"`
	SharedLargest   []FileRef               `json:"shared_largest,omitempty"`
}

// AccountScope identifies one account root (or folder) to include in a pooled multi-account audit.
type AccountScope struct {
	Account      string
	RootFolderID string
	ScopePath    string
}

// CrossAccountFileRef pairs a FileRef with its owning account name for pooled reports.
type CrossAccountFileRef struct {
	Account string `json:"account"`
	FileRef
}

// CrossAccountDuplicateGroup groups exact MD5-identical files appearing across 2 or more accounts.
type CrossAccountDuplicateGroup struct {
	MD5         string                `json:"md5"`
	Size        int64                 `json:"size"`
	WastedBytes int64                 `json:"wasted_bytes"`
	Accounts    []string              `json:"accounts"`
	Files       []CrossAccountFileRef `json:"files"`
}

// PooledAuditReport aggregates storage, health, staleness, and cross-account duplicates across all accounts.
type PooledAuditReport struct {
	TotalAccounts                int                          `json:"total_accounts"`
	TotalFiles                   int                          `json:"total_files"`
	TotalFolders                 int                          `json:"total_folders"`
	TotalBytes                   int64                        `json:"total_bytes"`
	TotalQuotaLimit              int64                        `json:"total_quota_limit"`
	TotalQuotaUsage              int64                        `json:"total_quota_usage"`
	TotalQuotaDriveUsage         int64                        `json:"total_quota_drive_usage"`
	TotalQuotaTrashUsage         int64                        `json:"total_quota_trash_usage"`
	TotalQuotaOtherUsage         int64                        `json:"total_quota_other_usage"`
	TotalQuotaFree               int64                        `json:"total_quota_free"`
	TotalWastedDuplicateBytes    int64                        `json:"total_wasted_duplicate_bytes"`
	WithinAccountDuplicateGroups int                          `json:"within_account_duplicate_groups"`
	CrossAccountDuplicateGroups  int                          `json:"cross_account_duplicate_groups"`
	CombinedHealthScore          int                          `json:"combined_health_score"`
	CombinedHealthGrade          string                       `json:"combined_health_grade"`
	HealthNotes                  []string                     `json:"health_notes,omitempty"`
	Accounts                     []AuditSummary               `json:"accounts"`
	ByCategory                   map[string]CategoryStat      `json:"by_category"`
	AgeBuckets                   []AgeBucket                  `json:"age_buckets,omitempty"`
	CrossAccountDuplicates       []CrossAccountDuplicateGroup `json:"cross_account_duplicates,omitempty"`
	LargestFiles                 []CrossAccountFileRef        `json:"largest_files,omitempty"`
	StaleLargest                 []CrossAccountFileRef        `json:"stale_largest,omitempty"`
}

var copySuffixRe = regexp.MustCompile(`\(\d+\)(\.[^.]+)?$`)

const (
	ageIdxUnder30d = 0
	ageIdx30dTo6m  = 1
	ageIdx6mTo1y   = 2
	ageIdx1yTo2y   = 3
	ageIdxOver2y   = 4
	ageIdxUnknown  = 5
)

func newAgeBuckets() []AgeBucket {
	return []AgeBucket{
		{Label: "<30d"},
		{Label: "30d-6m"},
		{Label: "6m-1y"},
		{Label: "1y-2y"},
		{Label: ">2y"},
		{Label: "unknown"},
	}
}

type ageCutoffs struct {
	d30 time.Time
	m6  time.Time
	y1  time.Time
	y2  time.Time
}

func makeAgeCutoffs(now time.Time) ageCutoffs {
	return ageCutoffs{
		d30: now.AddDate(0, 0, -30),
		m6:  now.AddDate(0, -6, 0),
		y1:  now.AddDate(-1, 0, 0),
		y2:  now.AddDate(-2, 0, 0),
	}
}

func classifyAgeIndex(mod time.Time, c ageCutoffs) int {
	if mod.IsZero() {
		return ageIdxUnknown
	}
	switch {
	case !mod.Before(c.d30):
		return ageIdxUnder30d
	case !mod.Before(c.m6):
		return ageIdx30dTo6m
	case !mod.Before(c.y1):
		return ageIdx6mTo1y
	case !mod.Before(c.y2):
		return ageIdx1yTo2y
	default:
		return ageIdxOver2y
	}
}

// AuditSubtree analyses an indexed Drive subtree directly in SQLite (zero API calls).
func AuditSubtree(store *index.Store, account, folderID, scopePath string, maxItems int) (*AuditReport, error) {
	rep, _, err := auditSubtreeAt(store, account, folderID, scopePath, maxItems, time.Now().UTC())
	return rep, err
}

func auditSubtreeAt(store *index.Store, account, folderID, scopePath string, maxItems int, now time.Time) (*AuditReport, []FileRef, error) {
	if maxItems <= 0 {
		maxItems = 50
	}
	if scopePath == "" {
		scopePath = "/"
	}

	items, err := store.ListSubtree(account, folderID)
	if err != nil {
		return nil, nil, err
	}

	acctState, _ := store.GetAccountState(account)

	rep := &AuditReport{
		Summary: AuditSummary{
			Account:   account,
			ScopePath: scopePath,
		},
		ByCategory: make(map[string]CategoryStat),
		AgeBuckets: newAgeBuckets(),
	}

	if acctState != nil {
		rep.Summary.QuotaLimit = acctState.QuotaLimit
		rep.Summary.QuotaUsage = acctState.QuotaUsage
		rep.Summary.QuotaDriveUsage = acctState.QuotaDriveUsage
		rep.Summary.QuotaTrashUsage = acctState.QuotaTrashUsage
		other := acctState.QuotaUsage - acctState.QuotaDriveUsage - acctState.QuotaTrashUsage
		if other < 0 {
			other = 0
		}
		rep.Summary.QuotaOtherUsage = other
		rep.Summary.LastSyncAt = acctState.LastSyncAt
	}

	cutoffs := makeAgeCutoffs(now)
	byMD5 := make(map[string][]FileRef)
	byPath := make(map[string][]FileRef)
	folderHasChild := make(map[string]bool)
	seenFileIDs := make(map[string]bool, len(items))
	seenFolderIDs := make(map[string]bool)

	var allFiles []FileRef
	var staleFiles []FileRef
	var sharedFiles []FileRef
	var allFolders []FileRef
	var rootLoose []FileRef
	var clutter []FileRef

	for _, it := range items {
		f := it.File
		for _, p := range f.Parents {
			folderHasChild[p] = true
		}

		ref := FileRef{
			ID:           f.ID,
			Path:         "/" + it.Path,
			Name:         f.Name,
			MimeType:     f.MimeType,
			Size:         f.Size,
			MD5:          f.MD5,
			ModifiedTime: f.ModifiedTime,
			Shared:       f.Shared,
			OwnedByMe:    f.OwnedByMe,
		}
		byPath[ref.Path] = append(byPath[ref.Path], ref)

		if f.IsFolder() {
			if !seenFolderIDs[f.ID] {
				seenFolderIDs[f.ID] = true
				rep.Summary.TotalFolders++
				allFolders = append(allFolders, ref)
			}
			continue
		}

		if seenFileIDs[f.ID] {
			continue
		}
		seenFileIDs[f.ID] = true

		rep.Summary.TotalFiles++
		rep.Summary.TotalBytes += f.Size
		if f.IsGoogleNative() {
			rep.Summary.GoogleNativeCount++
		}

		cat := classifyCategory(f)
		st := rep.ByCategory[cat]
		st.Count++
		st.Bytes += f.Size
		rep.ByCategory[cat] = st

		ageIdx := classifyAgeIndex(f.ModifiedTime, cutoffs)
		rep.AgeBuckets[ageIdx].Count++
		rep.AgeBuckets[ageIdx].Bytes += f.Size

		if !f.ModifiedTime.IsZero() {
			if f.ModifiedTime.Before(cutoffs.m6) {
				rep.Summary.Stale6mCount++
				rep.Summary.Stale6mBytes += f.Size
			}
			if f.ModifiedTime.Before(cutoffs.y1) {
				rep.Summary.Stale1yCount++
				rep.Summary.Stale1yBytes += f.Size
				staleFiles = append(staleFiles, ref)
			}
			if f.ModifiedTime.Before(cutoffs.y2) {
				rep.Summary.Stale2yCount++
				rep.Summary.Stale2yBytes += f.Size
			}
		}

		if f.Shared {
			rep.Summary.SharedFileCount++
			rep.Summary.SharedFileBytes += f.Size
			sharedFiles = append(sharedFiles, ref)
		}
		if f.OwnedByMe {
			rep.Summary.OwnedByMeCount++
			rep.Summary.OwnedByMeBytes += f.Size
		}
		if f.Shared && !f.OwnedByMe {
			rep.Summary.SharedWithMeCount++
			rep.Summary.SharedWithMeBytes += f.Size
		}

		allFiles = append(allFiles, ref)

		if f.MD5 != "" && f.Size > 0 {
			byMD5[f.MD5] = append(byMD5[f.MD5], ref)
		}
		if !strings.Contains(it.Path, "/") {
			rootLoose = append(rootLoose, ref)
		}
		if hint := detectClutterHint(f.Name); hint != "" {
			cRef := ref
			cRef.Hint = hint
			clutter = append(clutter, cRef)
		}
	}

	// Count indexed non-trashed items outside the account root subtree (empty/missing parent or unlinked).
	// Uses O(1)-memory SQLite COUNT(*) minus verified in-DB subtree+ancestor IDs rather than loading all IDs.
	isRootScope := scopePath == "/" || (acctState != nil && acctState.RootFolderID != "" && folderID == acctState.RootFolderID)
	if isRootScope {
		inDB := make(map[string]bool, len(items)+4)
		for _, it := range items {
			inDB[it.File.ID] = true
		}
		visitedAnc := make(map[string]bool, 4)
		ancQueue := []string{folderID}
		for len(ancQueue) > 0 {
			curr := ancQueue[0]
			ancQueue = ancQueue[1:]
			if curr == "" || visitedAnc[curr] {
				continue
			}
			visitedAnc[curr] = true
			f, gerr := store.GetFile(account, curr)
			if gerr != nil || f == nil {
				continue
			}
			if !f.Trashed {
				inDB[f.ID] = true
			}
			for _, p := range f.Parents {
				if p != "" && !visitedAnc[p] {
					ancQueue = append(ancQueue, p)
				}
			}
		}
		if totalNonTrashed, cerr := store.CountFiles(account); cerr == nil && totalNonTrashed > len(inDB) {
			rep.Summary.OrphanFileCount = totalNonTrashed - len(inDB)
		}
	}

	// Exact MD5 duplicates sorted by wasted bytes descending.
	var dupGroups []DuplicateGroup
	for md5sum, refs := range byMD5 {
		if len(refs) < 2 {
			continue
		}
		sort.Slice(refs, func(i, j int) bool {
			if refs[i].Path != refs[j].Path {
				return refs[i].Path < refs[j].Path
			}
			return refs[i].ID < refs[j].ID
		})
		wasted := refs[0].Size * int64(len(refs)-1)
		rep.Summary.WastedDuplicateBytes += wasted
		dupGroups = append(dupGroups, DuplicateGroup{
			MD5:         md5sum,
			Size:        refs[0].Size,
			WastedBytes: wasted,
			Files:       refs,
		})
	}
	sort.Slice(dupGroups, func(i, j int) bool {
		if dupGroups[i].WastedBytes != dupGroups[j].WastedBytes {
			return dupGroups[i].WastedBytes > dupGroups[j].WastedBytes
		}
		return dupGroups[i].MD5 < dupGroups[j].MD5
	})
	rep.Summary.DuplicateGroupCount = len(dupGroups)
	if len(dupGroups) > maxItems {
		dupGroups = dupGroups[:maxItems]
	}
	rep.DuplicateGroups = dupGroups

	// Duplicate path collisions.
	var collisions []NameCollision
	for p, refs := range byPath {
		if len(refs) > 1 {
			sort.Slice(refs, func(i, j int) bool { return refs[i].ID < refs[j].ID })
			collisions = append(collisions, NameCollision{Path: p, Files: refs})
		}
	}
	sort.Slice(collisions, func(i, j int) bool { return collisions[i].Path < collisions[j].Path })
	rep.Summary.NameCollisionCount = len(collisions)
	if len(collisions) > maxItems {
		collisions = collisions[:maxItems]
	}
	rep.NameCollisions = collisions

	// Root loose files.
	sort.Slice(rootLoose, func(i, j int) bool { return rootLoose[i].Name < rootLoose[j].Name })
	rep.Summary.RootLooseFileCount = len(rootLoose)
	if len(rootLoose) > maxItems {
		rootLoose = rootLoose[:maxItems]
	}
	rep.RootLooseFiles = rootLoose

	// Clutter pattern files.
	sort.Slice(clutter, func(i, j int) bool { return clutter[i].Path < clutter[j].Path })
	rep.Summary.ClutterFileCount = len(clutter)
	if len(clutter) > maxItems {
		clutter = clutter[:maxItems]
	}
	rep.ClutterFiles = clutter

	// Empty folders.
	var emptyFolders []FileRef
	for _, fld := range allFolders {
		if !folderHasChild[fld.ID] {
			emptyFolders = append(emptyFolders, fld)
		}
	}
	sort.Slice(emptyFolders, func(i, j int) bool { return emptyFolders[i].Path < emptyFolders[j].Path })
	rep.Summary.EmptyFolderCount = len(emptyFolders)
	if len(emptyFolders) > maxItems {
		emptyFolders = emptyFolders[:maxItems]
	}
	rep.EmptyFolders = emptyFolders

	topN := min(20, maxItems)

	// Top largest files (copy slice so full allFiles remains intact for AuditAll).
	largest := append([]FileRef(nil), allFiles...)
	sortFileRefsBySizeDesc(largest)
	if len(largest) > topN {
		largest = largest[:topN]
	}
	rep.LargestFiles = largest

	// Largest files untouched > 1 year.
	sortFileRefsBySizeDesc(staleFiles)
	if len(staleFiles) > topN {
		staleFiles = staleFiles[:topN]
	}
	rep.StaleLargest = staleFiles

	// Largest shared files.
	sortFileRefsBySizeDesc(sharedFiles)
	if len(sharedFiles) > topN {
		sharedFiles = sharedFiles[:topN]
	}
	rep.SharedLargest = sharedFiles

	// Composite health score, grade, and deduction notes.
	score, grade, notes := computeHealth(healthInput{
		TotalFiles:           rep.Summary.TotalFiles,
		TotalBytes:           rep.Summary.TotalBytes,
		DuplicateGroupCount:  rep.Summary.DuplicateGroupCount,
		WastedDuplicateBytes: rep.Summary.WastedDuplicateBytes,
		NameCollisionCount:   rep.Summary.NameCollisionCount,
		RootLooseFileCount:   rep.Summary.RootLooseFileCount,
		ClutterFileCount:     rep.Summary.ClutterFileCount,
		EmptyFolderCount:     rep.Summary.EmptyFolderCount,
		QuotaUsage:           rep.Summary.QuotaUsage,
		QuotaLimit:           rep.Summary.QuotaLimit,
		QuotaTrashUsage:      rep.Summary.QuotaTrashUsage,
		OldestSyncAt:         rep.Summary.LastSyncAt,
		Now:                  now,
	})
	rep.Summary.HealthScore = score
	rep.Summary.HealthGrade = grade
	rep.Summary.HealthNotes = notes

	return rep, allFiles, nil
}

// AuditAll runs a unified multi-account SQLite audit across all provided account scopes (zero API calls).
func AuditAll(store *index.Store, scopes []AccountScope, maxItems int) (*PooledAuditReport, error) {
	return auditAllAt(store, scopes, maxItems, time.Now().UTC())
}

func auditAllAt(store *index.Store, scopes []AccountScope, maxItems int, now time.Time) (*PooledAuditReport, error) {
	if maxItems <= 0 {
		maxItems = 50
	}

	pooled := &PooledAuditReport{
		TotalAccounts: len(scopes),
		Accounts:      make([]AuditSummary, 0, len(scopes)),
		ByCategory:    make(map[string]CategoryStat),
		AgeBuckets:    newAgeBuckets(),
	}

	cutoffs := makeAgeCutoffs(now)
	pooledByMD5 := make(map[string][]CrossAccountFileRef)
	var allRefs []CrossAccountFileRef
	var staleRefs []CrossAccountFileRef

	var (
		totalCollisions   int
		totalRootLoose    int
		totalClutter      int
		totalEmptyFolders int
		oldestSyncAt      time.Time
	)

	for _, sc := range scopes {
		scopePath := sc.ScopePath
		if scopePath == "" {
			scopePath = "/"
		}
		rep, acctFiles, err := auditSubtreeAt(store, sc.Account, sc.RootFolderID, scopePath, maxItems, now)
		if err != nil {
			return nil, fmt.Errorf("audit account %q: %w", sc.Account, err)
		}

		s := rep.Summary
		pooled.Accounts = append(pooled.Accounts, s)
		pooled.TotalFiles += s.TotalFiles
		pooled.TotalFolders += s.TotalFolders
		pooled.TotalBytes += s.TotalBytes
		pooled.TotalQuotaLimit += s.QuotaLimit
		pooled.TotalQuotaUsage += s.QuotaUsage
		pooled.TotalQuotaDriveUsage += s.QuotaDriveUsage
		pooled.TotalQuotaTrashUsage += s.QuotaTrashUsage
		pooled.TotalQuotaOtherUsage += s.QuotaOtherUsage
		if s.QuotaLimit > s.QuotaUsage {
			pooled.TotalQuotaFree += s.QuotaLimit - s.QuotaUsage
		}
		pooled.WithinAccountDuplicateGroups += s.DuplicateGroupCount

		totalCollisions += s.NameCollisionCount
		totalRootLoose += s.RootLooseFileCount
		totalClutter += s.ClutterFileCount
		totalEmptyFolders += s.EmptyFolderCount
		if !s.LastSyncAt.IsZero() && (oldestSyncAt.IsZero() || s.LastSyncAt.Before(oldestSyncAt)) {
			oldestSyncAt = s.LastSyncAt
		}

		for cat, st := range rep.ByCategory {
			cur := pooled.ByCategory[cat]
			cur.Count += st.Count
			cur.Bytes += st.Bytes
			pooled.ByCategory[cat] = cur
		}
		for i := range rep.AgeBuckets {
			if i < len(pooled.AgeBuckets) {
				pooled.AgeBuckets[i].Count += rep.AgeBuckets[i].Count
				pooled.AgeBuckets[i].Bytes += rep.AgeBuckets[i].Bytes
			}
		}

		for _, ref := range acctFiles {
			xref := CrossAccountFileRef{
				Account: sc.Account,
				FileRef: ref,
			}
			allRefs = append(allRefs, xref)
			if !ref.ModifiedTime.IsZero() && ref.ModifiedTime.Before(cutoffs.y1) {
				staleRefs = append(staleRefs, xref)
			}
			if ref.MD5 != "" && ref.Size > 0 {
				pooledByMD5[ref.MD5] = append(pooledByMD5[ref.MD5], xref)
			}
		}
	}

	// Compute unified pool duplicate waste (zero double-counting across within-account and cross-account groups).
	var crossGroups []CrossAccountDuplicateGroup
	for md5sum, refs := range pooledByMD5 {
		if len(refs) < 2 {
			continue
		}
		wasted := refs[0].Size * int64(len(refs)-1)
		pooled.TotalWastedDuplicateBytes += wasted

		acctSet := make(map[string]struct{})
		for _, r := range refs {
			acctSet[r.Account] = struct{}{}
		}
		if len(acctSet) < 2 {
			continue
		}

		accts := make([]string, 0, len(acctSet))
		for a := range acctSet {
			accts = append(accts, a)
		}
		sort.Strings(accts)

		sort.Slice(refs, func(i, j int) bool {
			if refs[i].Account != refs[j].Account {
				return refs[i].Account < refs[j].Account
			}
			if refs[i].Path != refs[j].Path {
				return refs[i].Path < refs[j].Path
			}
			return refs[i].ID < refs[j].ID
		})
		crossGroups = append(crossGroups, CrossAccountDuplicateGroup{
			MD5:         md5sum,
			Size:        refs[0].Size,
			WastedBytes: wasted,
			Accounts:    accts,
			Files:       refs,
		})
	}
	sort.Slice(crossGroups, func(i, j int) bool {
		if crossGroups[i].WastedBytes != crossGroups[j].WastedBytes {
			return crossGroups[i].WastedBytes > crossGroups[j].WastedBytes
		}
		return crossGroups[i].MD5 < crossGroups[j].MD5
	})
	pooled.CrossAccountDuplicateGroups = len(crossGroups)
	if len(crossGroups) > maxItems {
		crossGroups = crossGroups[:maxItems]
	}
	pooled.CrossAccountDuplicates = crossGroups

	topN := min(20, maxItems)

	sortCrossAccountFileRefsBySizeDesc(allRefs)
	if len(allRefs) > topN {
		allRefs = allRefs[:topN]
	}
	pooled.LargestFiles = allRefs

	sortCrossAccountFileRefsBySizeDesc(staleRefs)
	if len(staleRefs) > topN {
		staleRefs = staleRefs[:topN]
	}
	pooled.StaleLargest = staleRefs

	score, grade, notes := computeHealth(healthInput{
		TotalFiles:           pooled.TotalFiles,
		TotalBytes:           pooled.TotalBytes,
		DuplicateGroupCount:  pooled.WithinAccountDuplicateGroups,
		CrossAccountDupCount: pooled.CrossAccountDuplicateGroups,
		WastedDuplicateBytes: pooled.TotalWastedDuplicateBytes,
		NameCollisionCount:   totalCollisions,
		RootLooseFileCount:   totalRootLoose,
		ClutterFileCount:     totalClutter,
		EmptyFolderCount:     totalEmptyFolders,
		QuotaUsage:           pooled.TotalQuotaUsage,
		QuotaLimit:           pooled.TotalQuotaLimit,
		QuotaTrashUsage:      pooled.TotalQuotaTrashUsage,
		OldestSyncAt:         oldestSyncAt,
		Now:                  now,
	})
	pooled.CombinedHealthScore = score
	pooled.CombinedHealthGrade = grade
	pooled.HealthNotes = notes

	return pooled, nil
}

func sortFileRefsBySizeDesc(refs []FileRef) {
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Size != refs[j].Size {
			return refs[i].Size > refs[j].Size
		}
		if refs[i].Path != refs[j].Path {
			return refs[i].Path < refs[j].Path
		}
		return refs[i].ID < refs[j].ID
	})
}

func sortCrossAccountFileRefsBySizeDesc(refs []CrossAccountFileRef) {
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Size != refs[j].Size {
			return refs[i].Size > refs[j].Size
		}
		if refs[i].Account != refs[j].Account {
			return refs[i].Account < refs[j].Account
		}
		if refs[i].Path != refs[j].Path {
			return refs[i].Path < refs[j].Path
		}
		return refs[i].ID < refs[j].ID
	})
}

type healthInput struct {
	TotalFiles           int
	TotalBytes           int64
	DuplicateGroupCount  int
	CrossAccountDupCount int
	WastedDuplicateBytes int64
	NameCollisionCount   int
	RootLooseFileCount   int
	ClutterFileCount     int
	EmptyFolderCount     int
	QuotaUsage           int64
	QuotaLimit           int64
	QuotaTrashUsage      int64
	OldestSyncAt         time.Time
	Now                  time.Time
}

func computeHealth(in healthInput) (int, string, []string) {
	score := 100
	var notes []string

	// 1. Duplicate waste ratio (max 30 pts).
	if in.WastedDuplicateBytes > 0 || in.DuplicateGroupCount > 0 || in.CrossAccountDupCount > 0 {
		dupRatio := 0.0
		if in.TotalBytes > 0 {
			dupRatio = float64(in.WastedDuplicateBytes) / float64(in.TotalBytes)
		}
		pen := int(math.Round(dupRatio * 120))
		if pen < 2 {
			pen = 2
		}
		if pen > 30 {
			pen = 30
		}
		score -= pen
		switch {
		case in.CrossAccountDupCount > 0 && in.DuplicateGroupCount > 0:
			notes = append(notes, fmt.Sprintf("%d within-account and %d cross-account duplicate groups wasting %s",
				in.DuplicateGroupCount, in.CrossAccountDupCount, formatAuditBytes(in.WastedDuplicateBytes)))
		case in.CrossAccountDupCount > 0:
			notes = append(notes, fmt.Sprintf("%d cross-account duplicate %s wasting %s",
				in.CrossAccountDupCount, pluralWord(in.CrossAccountDupCount, "group", "groups"), formatAuditBytes(in.WastedDuplicateBytes)))
		default:
			notes = append(notes, fmt.Sprintf("%d duplicate %s wasting %s",
				in.DuplicateGroupCount, pluralWord(in.DuplicateGroupCount, "group", "groups"), formatAuditBytes(in.WastedDuplicateBytes)))
		}
	}

	// 2. Sibling name collisions (max 20 pts).
	if in.NameCollisionCount > 0 {
		pen := min(20, in.NameCollisionCount*4)
		score -= pen
		notes = append(notes, fmt.Sprintf("%d sibling name %s",
			in.NameCollisionCount, pluralWord(in.NameCollisionCount, "collision", "collisions")))
	}

	// 3. Root loose file ratio (max 15 pts).
	if in.RootLooseFileCount > 0 && in.TotalFiles > 0 {
		looseRatio := float64(in.RootLooseFileCount) / float64(in.TotalFiles)
		pen := int(math.Round(looseRatio * 15))
		if in.RootLooseFileCount >= 3 && pen < 2 {
			pen = 2
		}
		if pen > 15 {
			pen = 15
		}
		if pen > 0 {
			score -= pen
			notes = append(notes, fmt.Sprintf("%d loose %s in root (%.0f%%)",
				in.RootLooseFileCount, pluralWord(in.RootLooseFileCount, "file", "files"), looseRatio*100))
		}
	}

	// 4. Clutter filename ratio (max 15 pts).
	if in.ClutterFileCount > 0 && in.TotalFiles > 0 {
		clutterRatio := float64(in.ClutterFileCount) / float64(in.TotalFiles)
		pen := int(math.Round(clutterRatio * 15))
		if pen < 1 {
			pen = 1
		}
		if pen > 15 {
			pen = 15
		}
		score -= pen
		notes = append(notes, fmt.Sprintf("%d clutter-named %s (%.0f%%)",
			in.ClutterFileCount, pluralWord(in.ClutterFileCount, "file", "files"), clutterRatio*100))
	}

	// 5. Empty folders (max 10 pts).
	if in.EmptyFolderCount > 0 {
		pen := min(10, in.EmptyFolderCount)
		score -= pen
		notes = append(notes, fmt.Sprintf("%d empty %s",
			in.EmptyFolderCount, pluralWord(in.EmptyFolderCount, "folder", "folders")))
	}

	// 6. Trash bloat (max 10 pts).
	if in.QuotaTrashUsage > 0 {
		base := in.QuotaUsage
		if base <= 0 {
			base = in.QuotaLimit
		}
		trashRatio := 0.0
		if base > 0 {
			trashRatio = float64(in.QuotaTrashUsage) / float64(base)
		}
		if trashRatio >= 0.05 || in.QuotaTrashUsage >= 500*1024*1024 {
			pen := int(math.Round(trashRatio * 30))
			if pen < 2 {
				pen = 2
			}
			if pen > 10 {
				pen = 10
			}
			score -= pen
			if base > 0 {
				notes = append(notes, fmt.Sprintf("Trash holds %s (%.0f%% of quota usage)",
					formatAuditBytes(in.QuotaTrashUsage), trashRatio*100))
			} else {
				notes = append(notes, fmt.Sprintf("Trash holds %s", formatAuditBytes(in.QuotaTrashUsage)))
			}
		}
	}

	// 7. Index sync staleness (max 10 pts).
	if !in.OldestSyncAt.IsZero() && !in.Now.IsZero() {
		age := in.Now.Sub(in.OldestSyncAt)
		switch {
		case age >= 7*24*time.Hour:
			days := max(7, int(age.Hours()/24))
			score -= 10
			notes = append(notes, fmt.Sprintf("index last synced %d days ago", days))
		case age >= 24*time.Hour:
			days := max(1, int(age.Hours()/24))
			score -= 4
			notes = append(notes, fmt.Sprintf("index last synced %d %s ago", days, pluralWord(days, "day", "days")))
		}
	}

	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return score, healthGradeForScore(score), notes
}

func healthGradeForScore(score int) string {
	switch {
	case score >= 90:
		return "A"
	case score >= 80:
		return "B"
	case score >= 70:
		return "C"
	case score >= 60:
		return "D"
	default:
		return "F"
	}
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func formatAuditBytes(n int64) string {
	if n < 0 {
		return "0 B"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(div), suffixes[exp])
}

func classifyCategory(f *drive.File) string {
	switch f.MimeType {
	case drive.MimeGoogleDoc:
		return "documents"
	case drive.MimeGoogleSheet:
		return "spreadsheets"
	case drive.MimeGoogleSlides:
		return "presentations"
	case drive.MimeGoogleDraw:
		return "images"
	}

	if strings.HasPrefix(f.MimeType, "image/") {
		return "images"
	}
	if strings.HasPrefix(f.MimeType, "video/") {
		return "video"
	}
	if strings.HasPrefix(f.MimeType, "audio/") {
		return "audio"
	}

	ext := strings.ToLower(path.Ext(f.Name))
	switch ext {
	case ".pdf", ".doc", ".docx", ".md", ".markdown", ".txt", ".rtf", ".odt":
		return "documents"
	case ".csv", ".tsv", ".xls", ".xlsx", ".ods", ".parquet":
		return "spreadsheets"
	case ".ppt", ".pptx", ".key":
		return "presentations"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".heic", ".tiff":
		return "images"
	case ".mp4", ".mov", ".mkv", ".avi", ".webm":
		return "video"
	case ".mp3", ".wav", ".m4a", ".flac", ".ogg":
		return "audio"
	case ".zip", ".tar", ".gz", ".tgz", ".7z", ".rar", ".bz2", ".xz":
		return "archives"
	case ".go", ".py", ".ts", ".tsx", ".js", ".jsx", ".rs", ".java", ".c", ".cpp", ".h", ".sh", ".json", ".yaml", ".yml", ".toml", ".sql", ".xml", ".html", ".css":
		return "code_data"
	default:
		return "other"
	}
}

func detectClutterHint(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasPrefix(lower, "untitled"):
		return "untitled"
	case strings.HasPrefix(lower, "copy of "):
		return "copy_prefix"
	case strings.HasPrefix(lower, "screenshot") || strings.HasPrefix(lower, "screen shot"):
		return "screenshot"
	case strings.HasPrefix(lower, "img_") || strings.HasPrefix(lower, "dsc_") || strings.HasPrefix(lower, "pxl_"):
		return "camera_dump"
	case strings.HasPrefix(lower, "scan_") || strings.HasPrefix(lower, "document"):
		return "generic_scan"
	case copySuffixRe.MatchString(lower):
		return "numbered_copy"
	default:
		return ""
	}
}
