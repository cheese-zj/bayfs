package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/oauth2"
	gd "google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

const (
	driveFileFields = "id, name, mimeType, size, md5Checksum, modifiedTime, trashed, parents, webViewLink, shared, ownedByMe"
	driveListFields = googleapi.Field("nextPageToken, files(" + driveFileFields + ")")
)

// GoogleBackend implements Backend against the official Google Drive v3 API.
type GoogleBackend struct {
	svc *gd.Service
}

// NewGoogleBackend constructs a GoogleBackend authenticated via tokenSource.
func NewGoogleBackend(ctx context.Context, ts oauth2.TokenSource) (*GoogleBackend, error) {
	svc, err := gd.NewService(ctx, option.WithTokenSource(ts))
	if err != nil {
		return nil, fmt.Errorf("initialise google drive client: %w", err)
	}
	return &GoogleBackend{svc: svc}, nil
}

func convertFile(f *gd.File) *File {
	if f == nil {
		return nil
	}
	var mod time.Time
	if f.ModifiedTime != "" {
		mod, _ = time.Parse(time.RFC3339, f.ModifiedTime)
	}
	return &File{
		ID:           f.Id,
		Name:         f.Name,
		MimeType:     f.MimeType,
		Size:         f.Size,
		MD5:          f.Md5Checksum,
		ModifiedTime: mod,
		Trashed:      f.Trashed,
		Parents:      append([]string(nil), f.Parents...),
		WebViewLink:  f.WebViewLink,
		Shared:       f.Shared,
		OwnedByMe:    f.OwnedByMe,
	}
}

func (g *GoogleBackend) About(ctx context.Context) (*Quota, error) {
	res, err := g.svc.About.Get().
		Context(ctx).
		Fields("user(emailAddress, displayName), storageQuota(limit, usage, usageInDrive, usageInDriveTrash)").
		Do()
	if err != nil {
		return nil, fmt.Errorf("drive about: %w", err)
	}
	q := &Quota{}
	if res.User != nil {
		q.Email = res.User.EmailAddress
		q.DisplayName = res.User.DisplayName
	}
	if res.StorageQuota != nil {
		q.Limit = res.StorageQuota.Limit
		q.Usage = res.StorageQuota.Usage
		q.UsageInDrive = res.StorageQuota.UsageInDrive
		q.UsageInDriveTrash = res.StorageQuota.UsageInDriveTrash
	}
	return q, nil
}

func (g *GoogleBackend) EnsureFolder(ctx context.Context, parentID, name string) (*File, error) {
	escapedName := escapeDriveQuery(name)
	var q string
	if parentID != "" && parentID != "root" {
		q = fmt.Sprintf("name = '%s' and mimeType = '%s' and '%s' in parents and trashed = false",
			escapedName, MimeFolder, escapeDriveQuery(parentID))
	} else {
		q = fmt.Sprintf("name = '%s' and mimeType = '%s' and 'root' in parents and trashed = false",
			escapedName, MimeFolder)
	}

	res, err := g.svc.Files.List().
		Context(ctx).
		Q(q).
		PageSize(5).
		Fields(driveListFields).
		SupportsAllDrives(true).
		IncludeItemsFromAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("check folder %q: %w", name, err)
	}
	if len(res.Files) > 0 {
		return convertFile(res.Files[0]), nil
	}

	meta := &gd.File{
		Name:     name,
		MimeType: MimeFolder,
	}
	if parentID != "" && parentID != "root" {
		meta.Parents = []string{parentID}
	}
	created, err := g.svc.Files.Create(meta).
		Context(ctx).
		Fields(googleapi.Field(driveFileFields)).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("create folder %q: %w", name, err)
	}
	return convertFile(created), nil
}

func (g *GoogleBackend) GetFile(ctx context.Context, id string) (*File, error) {
	f, err := g.svc.Files.Get(id).
		Context(ctx).
		Fields(googleapi.Field(driveFileFields)).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("get file %q: %w", id, err)
	}
	return convertFile(f), nil
}

func (g *GoogleBackend) ListAllFiles(ctx context.Context) ([]*File, error) {
	var all []*File
	pageToken := ""
	for {
		call := g.svc.Files.List().
			Context(ctx).
			Q("trashed = false").
			PageSize(1000).
			Fields(driveListFields).
			SupportsAllDrives(true).
			IncludeItemsFromAllDrives(true)
		if pageToken != "" {
			call = call.PageToken(pageToken)
		}
		res, err := call.Do()
		if err != nil {
			return nil, fmt.Errorf("list files: %w", err)
		}
		for _, f := range res.Files {
			all = append(all, convertFile(f))
		}
		if res.NextPageToken == "" {
			break
		}
		pageToken = res.NextPageToken
	}
	return all, nil
}

func (g *GoogleBackend) GetStartPageToken(ctx context.Context) (string, error) {
	res, err := g.svc.Changes.GetStartPageToken().
		Context(ctx).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return "", fmt.Errorf("get start page token: %w", err)
	}
	return res.StartPageToken, nil
}

func (g *GoogleBackend) ListChanges(ctx context.Context, pageToken string) (*ListChangesResult, error) {
	res, err := g.svc.Changes.List(pageToken).
		Context(ctx).
		PageSize(1000).
		IncludeRemoved(true).
		SupportsAllDrives(true).
		IncludeItemsFromAllDrives(true).
		Fields(googleapi.Field("nextPageToken, newStartPageToken, changes(fileId, removed, file(" + driveFileFields + "))")).
		Do()
	if err != nil {
		return nil, fmt.Errorf("list changes: %w", err)
	}
	out := &ListChangesResult{
		NextPageToken:     res.NextPageToken,
		NewStartPageToken: res.NewStartPageToken,
	}
	for _, ch := range res.Changes {
		out.Changes = append(out.Changes, Change{
			FileID:  ch.FileId,
			Removed: ch.Removed,
			File:    convertFile(ch.File),
		})
	}
	return out, nil
}

func (g *GoogleBackend) Search(ctx context.Context, text string, limit int) ([]*File, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("search query cannot be empty")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	esc := escapeDriveQuery(text)
	q := fmt.Sprintf("trashed = false and (fullText contains '%s' or name contains '%s')", esc, esc)

	res, err := g.svc.Files.List().
		Context(ctx).
		Q(q).
		PageSize(int64(limit)).
		OrderBy("modifiedTime desc").
		Fields(driveListFields).
		SupportsAllDrives(true).
		IncludeItemsFromAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("drive search: %w", err)
	}
	out := make([]*File, 0, len(res.Files))
	for _, f := range res.Files {
		out = append(out, convertFile(f))
	}
	return out, nil
}

func (g *GoogleBackend) Download(ctx context.Context, id string, w io.Writer, maxBytes int64) (int64, bool, error) {
	resp, err := g.svc.Files.Get(id).
		Context(ctx).
		SupportsAllDrives(true).
		Download()
	if err != nil {
		return 0, false, fmt.Errorf("download file %q: %w", id, err)
	}
	defer resp.Body.Close()
	return copyLimited(w, resp.Body, maxBytes)
}

func (g *GoogleBackend) Export(ctx context.Context, id, exportMime string, w io.Writer, maxBytes int64) (int64, bool, error) {
	resp, err := g.svc.Files.Export(id, exportMime).
		Context(ctx).
		Download()
	if err != nil {
		return 0, false, fmt.Errorf("export file %q as %s: %w", id, exportMime, err)
	}
	defer resp.Body.Close()
	return copyLimited(w, resp.Body, maxBytes)
}

func (g *GoogleBackend) UploadNew(ctx context.Context, parentID, name, mimeType string, r io.Reader) (*File, error) {
	meta := &gd.File{
		Name: name,
	}
	if parentID != "" && parentID != "root" {
		meta.Parents = []string{parentID}
	}
	if mimeType != "" {
		meta.MimeType = mimeType
	}
	call := g.svc.Files.Create(meta).
		Context(ctx).
		Fields(googleapi.Field(driveFileFields)).
		SupportsAllDrives(true)
	if mimeType != "" {
		call = call.Media(r, googleapi.ContentType(mimeType))
	} else {
		call = call.Media(r)
	}
	created, err := call.Do()
	if err != nil {
		return nil, fmt.Errorf("upload %q: %w", name, err)
	}
	return convertFile(created), nil
}

func (g *GoogleBackend) UpdateContent(ctx context.Context, id, mimeType string, r io.Reader) (*File, error) {
	call := g.svc.Files.Update(id, &gd.File{}).
		Context(ctx).
		Fields(googleapi.Field(driveFileFields)).
		SupportsAllDrives(true)
	if mimeType != "" {
		call = call.Media(r, googleapi.ContentType(mimeType))
	} else {
		call = call.Media(r)
	}
	updated, err := call.Do()
	if err != nil {
		return nil, fmt.Errorf("update file %q: %w", id, err)
	}
	return convertFile(updated), nil
}

// Move moves a file/folder between parents and/or renames it.
func (g *GoogleBackend) Move(ctx context.Context, id, addParentID, removeParentID, newName string) (*File, error) {
	meta := &gd.File{}
	if newName != "" {
		meta.Name = newName
	}
	call := g.svc.Files.Update(id, meta).
		Context(ctx).
		Fields(googleapi.Field(driveFileFields)).
		SupportsAllDrives(true)
	if addParentID != "" && addParentID != removeParentID {
		call = call.AddParents(addParentID)
	}
	if removeParentID != "" && removeParentID != addParentID {
		call = call.RemoveParents(removeParentID)
	}
	updated, err := call.Do()
	if err != nil {
		return nil, fmt.Errorf("move file %q: %w", id, err)
	}
	return convertFile(updated), nil
}

// Trash moves a file to Google Drive Trash. agentdrive never calls permanent Files.Delete.
func (g *GoogleBackend) Trash(ctx context.Context, id string) error {
	_, err := g.svc.Files.Update(id, &gd.File{Trashed: true}).
		Context(ctx).
		Fields("id, trashed").
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return fmt.Errorf("trash file %q: %w", id, err)
	}
	return nil
}

// Untrash restores a file from Google Drive Trash (used for plan rollbacks).
func (g *GoogleBackend) Untrash(ctx context.Context, id string) (*File, error) {
	updated, err := g.svc.Files.Update(id, &gd.File{Trashed: false, ForceSendFields: []string{"Trashed"}}).
		Context(ctx).
		Fields(googleapi.Field(driveFileFields)).
		SupportsAllDrives(true).
		Do()
	if err != nil {
		return nil, fmt.Errorf("untrash file %q: %w", id, err)
	}
	return convertFile(updated), nil
}

func copyLimited(dst io.Writer, src io.Reader, maxBytes int64) (int64, bool, error) {
	if maxBytes <= 0 {
		n, err := io.Copy(dst, src)
		return n, false, err
	}
	lr := io.LimitReader(src, maxBytes+1)
	buf := make([]byte, 32*1024)
	var total int64
	truncated := false

	for {
		n, rerr := lr.Read(buf)
		if n > 0 {
			remaining := maxBytes - total
			if int64(n) > remaining {
				if remaining > 0 {
					w, werr := dst.Write(buf[:remaining])
					total += int64(w)
					if werr != nil {
						return total, true, werr
					}
				}
				truncated = true
				break
			}
			w, werr := dst.Write(buf[:n])
			total += int64(w)
			if werr != nil {
				return total, false, werr
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return total, truncated, rerr
		}
	}
	return total, truncated, nil
}

func escapeDriveQuery(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return s
}
