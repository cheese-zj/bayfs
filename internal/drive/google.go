package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"strconv"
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

	smallUploadThreshold = 4 * 1024 * 1024 // < 4 MiB uses single-shot upload (zero 16 MiB chunk buffer)
	largeUploadChunkSize = 8 * 1024 * 1024 // >= 4 MiB uses 8 MiB resumable chunks
	maxRetryAttempts     = 4
)

// GoogleBackend implements Backend against the official Google Drive v3 API.
type GoogleBackend struct {
	svc       *gd.Service
	transport *http.Transport
}

// NewGoogleBackend constructs a GoogleBackend with a pooled HTTP/2 transport and automatic retries.
func NewGoogleBackend(ctx context.Context, ts oauth2.TokenSource) (*GoogleBackend, error) {
	baseTransport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	httpClient := &http.Client{
		Transport: &oauth2.Transport{
			Source: ts,
			Base:   baseTransport,
		},
	}

	svc, err := gd.NewService(
		ctx,
		option.WithHTTPClient(httpClient),
		option.WithTelemetryDisabled(),
	)
	if err != nil {
		return nil, fmt.Errorf("initialise google drive client: %w", err)
	}
	return &GoogleBackend{
		svc:       svc,
		transport: baseTransport,
	}, nil
}

// CloseIdleConnections releases idle HTTP connections held by this backend.
func (g *GoogleBackend) CloseIdleConnections() {
	if g != nil && g.transport != nil {
		g.transport.CloseIdleConnections()
	}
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

func isRetryableDriveErr(err error) (bool, time.Duration) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false, 0
	}
	var gerr *googleapi.Error
	if errors.As(err, &gerr) {
		var retryAfter time.Duration
		if gerr.Header != nil {
			if ra := strings.TrimSpace(gerr.Header.Get("Retry-After")); ra != "" {
				if secs, perr := strconv.Atoi(ra); perr == nil && secs > 0 && secs <= 30 {
					retryAfter = time.Duration(secs) * time.Second
				}
			}
		}
		if gerr.Code == http.StatusTooManyRequests || (gerr.Code >= 500 && gerr.Code <= 599) {
			return true, retryAfter
		}
		if gerr.Code == http.StatusForbidden {
			for _, item := range gerr.Errors {
				switch item.Reason {
				case "rateLimitExceeded", "userRateLimitExceeded", "sharingRateLimitExceeded", "backendError":
					return true, retryAfter
				}
			}
		}
		return false, 0
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true, 0
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true, 0
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "connection reset by peer") || strings.Contains(msg, "broken pipe") || strings.Contains(msg, "http2: server sent goaway") {
		return true, 0
	}
	return false, 0
}

func doWithRetry[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	var zero T
	var lastErr error
	backoff := 200 * time.Millisecond

	for attempt := 0; attempt < maxRetryAttempts; attempt++ {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		val, err := fn()
		if err == nil {
			return val, nil
		}
		lastErr = err
		retryable, retryAfter := isRetryableDriveErr(err)
		if !retryable || attempt == maxRetryAttempts-1 {
			return zero, err
		}
		wait := backoff + time.Duration(rand.Int64N(int64(backoff/2)+1))
		if retryAfter > wait {
			wait = retryAfter
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
	}
	return zero, lastErr
}

func (g *GoogleBackend) About(ctx context.Context) (*Quota, error) {
	res, err := doWithRetry(ctx, func() (*gd.About, error) {
		return g.svc.About.Get().
			Context(ctx).
			Fields("user(emailAddress, displayName), storageQuota(limit, usage, usageInDrive, usageInDriveTrash)").
			Do()
	})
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

	// Re-check existence on every retry attempt so a dropped response after server-side
	// creation never creates a duplicate folder.
	fld, err := doWithRetry(ctx, func() (*gd.File, error) {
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
			return res.Files[0], nil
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
		return created, nil
	})
	if err != nil {
		return nil, err
	}
	return convertFile(fld), nil
}

func (g *GoogleBackend) GetFile(ctx context.Context, id string) (*File, error) {
	f, err := doWithRetry(ctx, func() (*gd.File, error) {
		return g.svc.Files.Get(id).
			Context(ctx).
			Fields(googleapi.Field(driveFileFields)).
			SupportsAllDrives(true).
			Do()
	})
	if err != nil {
		return nil, fmt.Errorf("get file %q: %w", id, err)
	}
	return convertFile(f), nil
}

func (g *GoogleBackend) ListAllFiles(ctx context.Context) ([]*File, error) {
	var all []*File
	pageToken := ""
	for {
		tok := pageToken
		res, err := doWithRetry(ctx, func() (*gd.FileList, error) {
			call := g.svc.Files.List().
				Context(ctx).
				Q("trashed = false").
				PageSize(1000).
				Fields(driveListFields).
				SupportsAllDrives(true).
				IncludeItemsFromAllDrives(true)
			if tok != "" {
				call = call.PageToken(tok)
			}
			return call.Do()
		})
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
	res, err := doWithRetry(ctx, func() (*gd.StartPageToken, error) {
		return g.svc.Changes.GetStartPageToken().
			Context(ctx).
			SupportsAllDrives(true).
			Do()
	})
	if err != nil {
		return "", fmt.Errorf("get start page token: %w", err)
	}
	return res.StartPageToken, nil
}

func (g *GoogleBackend) ListChanges(ctx context.Context, pageToken string) (*ListChangesResult, error) {
	res, err := doWithRetry(ctx, func() (*gd.ChangeList, error) {
		return g.svc.Changes.List(pageToken).
			Context(ctx).
			PageSize(1000).
			IncludeRemoved(true).
			SupportsAllDrives(true).
			IncludeItemsFromAllDrives(true).
			Fields(googleapi.Field("nextPageToken, newStartPageToken, changes(fileId, removed, file(" + driveFileFields + "))")).
			Do()
	})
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

	res, err := doWithRetry(ctx, func() (*gd.FileList, error) {
		return g.svc.Files.List().
			Context(ctx).
			Q(q).
			PageSize(int64(limit)).
			OrderBy("modifiedTime desc").
			Fields(driveListFields).
			SupportsAllDrives(true).
			IncludeItemsFromAllDrives(true).
			Do()
	})
	if err != nil {
		return nil, fmt.Errorf("drive search: %w", err)
	}
	out := make([]*File, 0, len(res.Files))
	for _, f := range res.Files {
		out = append(out, convertFile(f))
	}
	return out, nil
}

func (g *GoogleBackend) OpenDownload(ctx context.Context, id string, start, end int64) (io.ReadCloser, int64, error) {
	resp, err := doWithRetry(ctx, func() (*http.Response, error) {
		call := g.svc.Files.Get(id).
			Context(ctx).
			AcknowledgeAbuse(true).
			SupportsAllDrives(true)
		if start > 0 || end >= 0 {
			if end >= start && end >= 0 {
				call.Header().Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
			} else if start > 0 {
				call.Header().Set("Range", fmt.Sprintf("bytes=%d-", start))
			}
		}
		return call.Download()
	})
	if err != nil {
		return nil, 0, fmt.Errorf("download file %q: %w", id, err)
	}
	if start > 0 && resp.StatusCode != http.StatusPartialContent {
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("download file %q range %d-%d: upstream returned HTTP %d instead of 206 Partial Content", id, start, end, resp.StatusCode)
	}
	return resp.Body, resp.ContentLength, nil
}

func (g *GoogleBackend) OpenExport(ctx context.Context, id, exportMime string) (io.ReadCloser, error) {
	resp, err := doWithRetry(ctx, func() (*http.Response, error) {
		return g.svc.Files.Export(id, exportMime).
			Context(ctx).
			Download()
	})
	if err != nil && exportMime == "text/markdown" {
		// Fall back to plain text if Google Drive rejects markdown export for a specific doc.
		var gerr *googleapi.Error
		if errors.As(err, &gerr) && (gerr.Code == http.StatusBadRequest || gerr.Code == http.StatusUnsupportedMediaType) {
			resp, err = doWithRetry(ctx, func() (*http.Response, error) {
				return g.svc.Files.Export(id, "text/plain").
					Context(ctx).
					Download()
			})
		}
	}
	if err != nil {
		return nil, fmt.Errorf("export file %q as %s: %w", id, exportMime, err)
	}
	return resp.Body, nil
}

func (g *GoogleBackend) Download(ctx context.Context, id string, w io.Writer, maxBytes int64) (int64, bool, error) {
	rc, _, err := g.OpenDownload(ctx, id, 0, -1)
	if err != nil {
		return 0, false, err
	}
	defer rc.Close()
	return copyLimited(w, rc, maxBytes)
}

func (g *GoogleBackend) Export(ctx context.Context, id, exportMime string, w io.Writer, maxBytes int64) (int64, bool, error) {
	rc, err := g.OpenExport(ctx, id, exportMime)
	if err != nil {
		return 0, false, err
	}
	defer rc.Close()
	return copyLimited(w, rc, maxBytes)
}

func mediaOptionsForUpload(r io.Reader, mimeType string) []googleapi.MediaOption {
	var opts []googleapi.MediaOption
	if mimeType != "" {
		opts = append(opts, googleapi.ContentType(mimeType))
	}
	if size, ok := readerKnownSize(r); ok && size < smallUploadThreshold {
		// Single-shot upload avoids allocating Google's 16 MiB resumable chunk buffer.
		opts = append(opts, googleapi.ChunkSize(0))
	} else {
		opts = append(opts, googleapi.ChunkSize(largeUploadChunkSize))
	}
	return opts
}

func readerKnownSize(r io.Reader) (int64, bool) {
	switch v := r.(type) {
	case interface{ Len() int }:
		return int64(v.Len()), true
	case *os.File:
		if fi, err := v.Stat(); err == nil {
			pos, serr := v.Seek(0, io.SeekCurrent)
			if serr == nil && fi.Size() >= pos {
				return fi.Size() - pos, true
			}
			return fi.Size(), true
		}
	}
	return 0, false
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
		SupportsAllDrives(true).
		Media(r, mediaOptionsForUpload(r, mimeType)...)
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
		SupportsAllDrives(true).
		Media(r, mediaOptionsForUpload(r, mimeType)...)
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
	updated, err := doWithRetry(ctx, func() (*gd.File, error) {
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
		return call.Do()
	})
	if err != nil {
		return nil, fmt.Errorf("move file %q: %w", id, err)
	}
	return convertFile(updated), nil
}

// Trash moves a file to Google Drive Trash. agentdrive never calls permanent Files.Delete.
func (g *GoogleBackend) Trash(ctx context.Context, id string) error {
	_, err := doWithRetry(ctx, func() (*gd.File, error) {
		return g.svc.Files.Update(id, &gd.File{Trashed: true}).
			Context(ctx).
			Fields("id, trashed").
			SupportsAllDrives(true).
			Do()
	})
	if err != nil {
		return fmt.Errorf("trash file %q: %w", id, err)
	}
	return nil
}

// Untrash restores a file from Google Drive Trash (used for plan rollbacks).
func (g *GoogleBackend) Untrash(ctx context.Context, id string) (*File, error) {
	updated, err := doWithRetry(ctx, func() (*gd.File, error) {
		return g.svc.Files.Update(id, &gd.File{Trashed: false, ForceSendFields: []string{"Trashed"}}).
			Context(ctx).
			Fields(googleapi.Field(driveFileFields)).
			SupportsAllDrives(true).
			Do()
	})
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
