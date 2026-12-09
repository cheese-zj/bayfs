package drive

import (
	"context"
	"io"
	"time"
)

const (
	MimeFolder       = "application/vnd.google-apps.folder"
	MimeGoogleDoc    = "application/vnd.google-apps.document"
	MimeGoogleSheet  = "application/vnd.google-apps.spreadsheet"
	MimeGoogleSlides = "application/vnd.google-apps.presentation"
	MimeGoogleDraw   = "application/vnd.google-apps.drawing"
	MimeShortcut     = "application/vnd.google-apps.shortcut"
)

// File is the normalised metadata for a Google Drive item.
type File struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	MimeType     string    `json:"mime_type"`
	Size         int64     `json:"size"`
	MD5          string    `json:"md5,omitempty"`
	ModifiedTime time.Time `json:"modified_time"`
	Trashed      bool      `json:"trashed"`
	Parents      []string  `json:"parents,omitempty"`
	WebViewLink  string    `json:"web_view_link,omitempty"`
	Shared       bool      `json:"shared,omitempty"`
	OwnedByMe    bool      `json:"owned_by_me,omitempty"`
}

func (f *File) IsFolder() bool {
	return f != nil && f.MimeType == MimeFolder
}

func (f *File) IsGoogleNative() bool {
	if f == nil {
		return false
	}
	switch f.MimeType {
	case MimeGoogleDoc, MimeGoogleSheet, MimeGoogleSlides, MimeGoogleDraw:
		return true
	default:
		return false
	}
}

// ExportSpec defines how a Google Workspace native document is exported for agent/local use.
type ExportSpec struct {
	MimeType  string
	Extension string
}

// DefaultExportSpec returns the agent-friendly export format for Google Docs/Sheets/Slides/Drawings.
func (f *File) DefaultExportSpec() (ExportSpec, bool) {
	if f == nil {
		return ExportSpec{}, false
	}
	switch f.MimeType {
	case MimeGoogleDoc:
		return ExportSpec{MimeType: "text/markdown", Extension: ".md"}, true
	case MimeGoogleSheet:
		return ExportSpec{MimeType: "text/csv", Extension: ".csv"}, true
	case MimeGoogleSlides:
		return ExportSpec{MimeType: "text/plain", Extension: ".txt"}, true
	case MimeGoogleDraw:
		return ExportSpec{MimeType: "image/svg+xml", Extension: ".svg"}, true
	default:
		return ExportSpec{}, false
	}
}

// Quota holds Google Drive account storage statistics.
type Quota struct {
	Email             string `json:"email,omitempty"`
	DisplayName       string `json:"display_name,omitempty"`
	Limit             int64  `json:"limit"`
	Usage             int64  `json:"usage"`
	UsageInDrive      int64  `json:"usage_in_drive"`
	UsageInDriveTrash int64  `json:"usage_in_drive_trash"`
}

// Free returns remaining storage bytes (0 if unlimited/unknown or exceeded).
func (q *Quota) Free() int64 {
	if q == nil || q.Limit <= 0 {
		return 0
	}
	if q.Usage >= q.Limit {
		return 0
	}
	return q.Limit - q.Usage
}

// Change represents a single item returned by the Drive Changes API.
type Change struct {
	FileID  string
	Removed bool
	File    *File
}

// ListChangesResult holds one page of incremental Drive changes.
type ListChangesResult struct {
	Changes           []Change
	NextPageToken     string
	NewStartPageToken string
}

// Backend abstracts Google Drive operations for real API access and offline testing.
type Backend interface {
	About(ctx context.Context) (*Quota, error)
	EnsureFolder(ctx context.Context, parentID, name string) (*File, error)
	GetFile(ctx context.Context, id string) (*File, error)
	ListAllFiles(ctx context.Context) ([]*File, error)
	GetStartPageToken(ctx context.Context) (string, error)
	ListChanges(ctx context.Context, pageToken string) (*ListChangesResult, error)
	Search(ctx context.Context, text string, limit int) ([]*File, error)
	Download(ctx context.Context, id string, w io.Writer, maxBytes int64) (written int64, truncated bool, err error)
	Export(ctx context.Context, id, exportMime string, w io.Writer, maxBytes int64) (written int64, truncated bool, err error)
	// OpenDownload opens a streaming reader for a file, optionally bounded to inclusive byte range [start, end].
	// Pass start=0, end=-1 for the full file, or start>=0, end=-1 for [start, EOF).
	// Returns the stream, exact stream length (-1 if unknown), and error.
	OpenDownload(ctx context.Context, id string, start, end int64) (io.ReadCloser, int64, error)
	// OpenExport opens a streaming reader for an exported Google Workspace document.
	OpenExport(ctx context.Context, id, exportMime string) (io.ReadCloser, error)
	UploadNew(ctx context.Context, parentID, name, mimeType string, r io.Reader) (*File, error)
	UpdateContent(ctx context.Context, id, mimeType string, r io.Reader) (*File, error)
	Move(ctx context.Context, id, addParentID, removeParentID, newName string) (*File, error)
	Trash(ctx context.Context, id string) error
	Untrash(ctx context.Context, id string) (*File, error)
}
