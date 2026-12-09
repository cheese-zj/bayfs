package organize

import (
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
	Account              string `json:"account"`
	ScopePath            string `json:"scope_path"`
	TotalFiles           int    `json:"total_files"`
	TotalFolders         int    `json:"total_folders"`
	TotalBytes           int64  `json:"total_bytes"`
	WastedDuplicateBytes int64  `json:"wasted_duplicate_bytes"`
	DuplicateGroupCount  int    `json:"duplicate_group_count"`
	NameCollisionCount   int    `json:"name_collision_count"`
	RootLooseFileCount   int    `json:"root_loose_file_count"`
	ClutterFileCount     int    `json:"clutter_file_count"`
	EmptyFolderCount     int    `json:"empty_folder_count"`
	GoogleNativeCount    int    `json:"google_native_count"`
}

// CategoryStat aggregates file count and bytes by logical file category.
type CategoryStat struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

// FileRef is a compact file reference for agent consumption.
type FileRef struct {
	ID           string    `json:"id"`
	Path         string    `json:"path"`
	Name         string    `json:"name"`
	MimeType     string    `json:"mime_type"`
	Size         int64     `json:"size"`
	MD5          string    `json:"md5,omitempty"`
	ModifiedTime time.Time `json:"modified_time,omitempty"`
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
	DuplicateGroups []DuplicateGroup        `json:"duplicate_groups,omitempty"`
	NameCollisions  []NameCollision         `json:"name_collisions,omitempty"`
	RootLooseFiles  []FileRef               `json:"root_loose_files,omitempty"`
	ClutterFiles    []FileRef               `json:"clutter_files,omitempty"`
	EmptyFolders    []FileRef               `json:"empty_folders,omitempty"`
	LargestFiles    []FileRef               `json:"largest_files,omitempty"`
}

var copySuffixRe = regexp.MustCompile(`\(\d+\)(\.[^.]+)?$`)

// AuditSubtree analyses an indexed Drive subtree directly in SQLite (zero API calls).
func AuditSubtree(store *index.Store, account, folderID, scopePath string, maxItems int) (*AuditReport, error) {
	if maxItems <= 0 {
		maxItems = 50
	}
	if scopePath == "" {
		scopePath = "/"
	}

	items, err := store.ListSubtree(account, folderID)
	if err != nil {
		return nil, err
	}

	rep := &AuditReport{
		Summary: AuditSummary{
			Account:   account,
			ScopePath: scopePath,
		},
		ByCategory: make(map[string]CategoryStat),
	}

	byMD5 := make(map[string][]FileRef)
	byPath := make(map[string][]FileRef)
	folderHasChild := make(map[string]bool)
	var allFiles []FileRef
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
		}
		byPath[ref.Path] = append(byPath[ref.Path], ref)

		if f.IsFolder() {
			rep.Summary.TotalFolders++
			allFolders = append(allFolders, ref)
			continue
		}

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

	// Exact MD5 duplicates sorted by wasted bytes descending.
	var dupGroups []DuplicateGroup
	for md5sum, refs := range byMD5 {
		if len(refs) < 2 {
			continue
		}
		sort.Slice(refs, func(i, j int) bool {
			return refs[i].Path < refs[j].Path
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

	// Top largest files (capped at min(20, maxItems)).
	sort.Slice(allFiles, func(i, j int) bool {
		if allFiles[i].Size != allFiles[j].Size {
			return allFiles[i].Size > allFiles[j].Size
		}
		return allFiles[i].Path < allFiles[j].Path
	})
	topN := 20
	if maxItems < topN {
		topN = maxItems
	}
	if len(allFiles) > topN {
		allFiles = allFiles[:topN]
	}
	rep.LargestFiles = allFiles

	return rep, nil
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
