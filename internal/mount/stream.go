package mount

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/drive"
)

const (
	defaultChunkSizeBytes  int64 = 4 * 1024 * 1024  // 4 MiB aligned chunks for large-file streaming
	defaultPrefetchChunks        = 2                // read-ahead 2 chunks asynchronously
	defaultExportMaxBytes  int64 = 32 * 1024 * 1024 // 32 MiB cap for exported Google Workspace docs
	memCacheSingleFileMax  int64 = 8 * 1024 * 1024  // keep blobs <= 8 MiB in RAM LRU; larger blobs live in disk cache
	maxPrefetchConcurrency       = 6
)

func blobCacheKey(account string, f *drive.File) string {
	ver := f.MD5
	if ver == "" {
		ver = f.ModifiedTime.UTC().Format(time.RFC3339Nano)
	}
	return fmt.Sprintf("blob:%s:%s:%s:%d", account, f.ID, ver, f.Size)
}

func exportCacheKey(account string, f *drive.File) string {
	return fmt.Sprintf("export:%s:%s:%s", account, f.ID, f.ModifiedTime.UTC().Format(time.RFC3339Nano))
}

func chunkCacheKey(blobKey string, chunkSize, idx int64) string {
	return blobKey + "#s" + strconv.FormatInt(chunkSize, 10) + "#c" + strconv.FormatInt(idx, 10)
}

// seedReadCaches populates RAM and Disk caches right after a successful upload
// so immediate macOS Finder read-backs hit local memory/NVMe with zero network calls.
func (d *DriveFS) seedReadCaches(account string, f *drive.File, data []byte) {
	if f == nil || f.IsFolder() {
		return
	}
	key := blobCacheKey(account, f)
	if int64(len(data)) <= memCacheSingleFileMax {
		d.memCache.Put(key, data)
	}
	if d.diskCache != nil {
		_ = d.diskCache.PutBlob(key, data)
	}
}

func (d *DriveFS) seedReadCacheFromTempFile(account string, f *drive.File, tempPath string, size int64) {
	if tempPath == "" {
		return
	}
	if f == nil || f.IsFolder() || d.diskCache == nil {
		_ = os.Remove(tempPath)
		return
	}
	key := blobCacheKey(account, f)
	_ = d.diskCache.CommitTempBlob(key, tempPath, size)
}

// parseSingleByteRange parses an RFC 7233 single byte range header (bytes=start-end, bytes=start-, bytes=-suffix).
func parseSingleByteRange(hdr string, total int64) (start, end int64, hasRange, unsatisfiable bool) {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return 0, total - 1, false, false
	}
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, total - 1, false, false
	}
	spec := strings.TrimSpace(hdr[len("bytes="):])
	if strings.Contains(spec, ",") {
		return 0, total - 1, false, false
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 || total <= 0 {
		return 0, 0, true, true
	}
	left := strings.TrimSpace(spec[:dash])
	right := strings.TrimSpace(spec[dash+1:])

	if left == "" {
		suffix, err := strconv.ParseInt(right, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, true, true
		}
		if suffix >= total {
			return 0, total - 1, true, false
		}
		return total - suffix, total - 1, true, false
	}

	s, err := strconv.ParseInt(left, 10, 64)
	if err != nil || s < 0 || s >= total {
		return 0, 0, true, true
	}
	if right == "" {
		return s, total - 1, true, false
	}
	e, err := strconv.ParseInt(right, 10, 64)
	if err != nil || e < s {
		return 0, 0, true, true
	}
	if e >= total {
		e = total - 1
	}
	return s, e, true, false
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	if strings.TrimSpace(ifNoneMatch) == "*" {
		return true
	}
	for _, part := range strings.Split(ifNoneMatch, ",") {
		p := strings.TrimSpace(part)
		p = strings.TrimPrefix(p, "W/")
		if p == etag {
			return true
		}
	}
	return false
}

// serveDriveFile serves GET and HEAD for a resolved Drive virtualEntry using
// 3-tier caching (RAM LRU -> Persistent Disk Cache -> Streaming/Chunked Drive Range Download)
// with singleflight coalescing and async read-ahead prefetching.
func (d *DriveFS) serveDriveFile(w http.ResponseWriter, r *http.Request, am AccountMount, ve *virtualEntry, headOnly bool) {
	f := ve.File
	if f.IsFolder() {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	ct := d.entryContentType(ve)
	mod := d.stableModTime(f.ModifiedTime)

	// 1. Pending 0-byte create placeholder.
	if ve.IsPending {
		etag := d.entryETag(am, ve)
		writeStaticFileHeaders(w, ct, etag, mod, 0)
		w.WriteHeader(http.StatusOK)
		return
	}

	// 2. Synthetic read-only link file for unsupported Google Workspace items (Forms/Shortcuts/etc.).
	if ve.IsSyntheticURL {
		etag := d.entryETag(am, ve)
		serveBytesWithRange(w, r, ve.SyntheticContent, ct, etag, mod, headOnly)
		return
	}

	// 3. Exportable native Google Workspace Docs/Sheets/Slides/Drawings.
	if ve.IsExport {
		data, err := d.getOrExportDoc(am, ve)
		if err != nil {
			d.writeReadError(w, err)
			return
		}
		etag := fmt.Sprintf(`"%s-%x-%x"`, f.ID, mod.UnixNano(), len(data))
		serveBytesWithRange(w, r, data, ct, etag, mod, headOnly)
		return
	}

	// 4. Regular Drive file.
	etag := d.entryETag(am, ve)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	// HEAD never downloads bytes for regular Drive files.
	if headOnly {
		writeStaticFileHeaders(w, ct, etag, mod, f.Size)
		w.WriteHeader(http.StatusOK)
		return
	}

	// Explicit user-configured max-file-bytes cap (0 = unlimited streaming).
	if d.opts.MaxFileBytes > 0 && f.Size > d.opts.MaxFileBytes {
		http.Error(w, fmt.Sprintf("file %s (%d bytes) exceeds mount max-file-bytes (%d)", f.Name, f.Size, d.opts.MaxFileBytes), http.StatusRequestEntityTooLarge)
		return
	}

	// 0-byte regular file: no network needed.
	if f.Size <= 0 {
		writeStaticFileHeaders(w, ct, etag, mod, 0)
		w.WriteHeader(http.StatusOK)
		return
	}

	start, end, hasRange, unsatisfiable := parseSingleByteRange(r.Header.Get("Range"), f.Size)
	if unsatisfiable {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", f.Size))
		http.Error(w, "Requested Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
		return
	}

	key := blobCacheKey(am.Account.Name, f)

	// Tier 1: Hot RAM LRU hit (<50 us, zero copy).
	if data, ok := d.memCache.Get(key); ok && int64(len(data)) == f.Size {
		serveBytesWithRange(w, r, data, ct, etag, mod, false)
		return
	}

	// Tier 2: Persistent Disk Cache full-blob hit (<0.5 ms, NVMe speed).
	if df, sz, ok := d.diskCache.OpenBlob(key); ok {
		if sz == f.Size {
			defer df.Close()
			serveFileSlice(w, df, f.Size, start, end, hasRange, ct, etag, mod)
			return
		}
		_ = df.Close()
	}

	// Tier 3A: Small/medium file (<= chunkSize): singleflight download into RAM + Disk Cache.
	if f.Size <= d.chunkSize {
		data, err := d.fetchSmallBlob(am, f, key)
		if err != nil {
			d.writeReadError(w, err)
			return
		}
		serveBytesWithRange(w, r, data, ct, etag, mod, false)
		return
	}

	// Tier 3B: Large file (> chunkSize, up to multi-GB): aligned chunked range streaming + async prefetch!
	d.serveChunkedLargeFile(w, r, am, f, key, start, end, hasRange, ct, etag, mod)
}

func (d *DriveFS) writeReadError(w http.ResponseWriter, err error) {
	if errors.Is(err, errStormBlocked) {
		http.Error(w, "agentdrive mount storm guard tripped: use `agentdrive search` instead of scanning the mount", http.StatusTooManyRequests)
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	http.Error(w, err.Error(), http.StatusBadGateway)
}

func writeStaticFileHeaders(w http.ResponseWriter, ct, etag string, mod time.Time, length int64) {
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.Header().Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
}

func serveBytesWithRange(w http.ResponseWriter, r *http.Request, data []byte, ct, etag string, mod time.Time, headOnly bool) {
	total := int64(len(data))
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if total == 0 {
		writeStaticFileHeaders(w, ct, etag, mod, 0)
		w.WriteHeader(http.StatusOK)
		return
	}

	start, end, hasRange, unsatisfiable := parseSingleByteRange(r.Header.Get("Range"), total)
	if unsatisfiable {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		http.Error(w, "Requested Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
		return
	}

	slice := data[start : end+1]
	writeStaticFileHeaders(w, ct, etag, mod, int64(len(slice)))
	if hasRange {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	if !headOnly {
		_, _ = w.Write(slice)
	}
}

func serveFileSlice(w http.ResponseWriter, rs io.ReadSeeker, total, start, end int64, hasRange bool, ct, etag string, mod time.Time) {
	length := end - start + 1
	if start > 0 {
		if _, err := rs.Seek(start, io.SeekStart); err != nil {
			http.Error(w, "seek cached blob failed", http.StatusInternalServerError)
			return
		}
	}
	writeStaticFileHeaders(w, ct, etag, mod, length)
	if hasRange {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	_, _ = io.CopyN(w, rs, length)
}

func (d *DriveFS) getOrExportDoc(am AccountMount, ve *virtualEntry) ([]byte, error) {
	key := exportCacheKey(am.Account.Name, ve.File)
	if data, ok := d.memCache.Get(key); ok {
		return data, nil
	}
	if data, ok := d.diskCache.ReadBlob(key); ok {
		d.memCache.Put(key, data)
		return data, nil
	}

	data, err, _ := d.blobSF.Do(key, func() ([]byte, error) {
		if data, ok := d.memCache.Get(key); ok {
			return data, nil
		}
		if err := d.recordDownloadAndCheckStorm(am.Account.Name + ":" + ve.File.Name); err != nil {
			return nil, err
		}
		fetchCtx, cancel := context.WithTimeout(d.bgCtx, 2*time.Minute)
		defer cancel()

		rc, err := am.Backend.OpenExport(fetchCtx, ve.File.ID, ve.ExportSpec.MimeType)
		if err != nil {
			return nil, err
		}
		defer rc.Close()

		maxCap := defaultExportMaxBytes
		if d.opts.MaxFileBytes > 0 && d.opts.MaxFileBytes < maxCap {
			maxCap = d.opts.MaxFileBytes
		}
		var buf bytes.Buffer
		lr := io.LimitReader(rc, maxCap+1)
		if _, err := io.Copy(&buf, lr); err != nil {
			return nil, err
		}
		if int64(buf.Len()) > maxCap {
			return nil, fmt.Errorf("exported doc %s exceeds export limit (%d bytes)", ve.File.Name, maxCap)
		}
		out := buf.Bytes()
		d.memCache.Put(key, out)
		if d.diskCache != nil {
			_ = d.diskCache.PutBlob(key, out)
		}
		return out, nil
	})
	return data, err
}

func (d *DriveFS) fetchSmallBlob(am AccountMount, f *drive.File, key string) ([]byte, error) {
	data, err, _ := d.blobSF.Do(key, func() ([]byte, error) {
		if data, ok := d.memCache.Get(key); ok && int64(len(data)) == f.Size {
			return data, nil
		}
		if data, ok := d.diskCache.ReadBlob(key); ok && int64(len(data)) == f.Size {
			if int64(len(data)) <= memCacheSingleFileMax {
				d.memCache.Put(key, data)
			}
			return data, nil
		}
		if err := d.recordDownloadAndCheckStorm(am.Account.Name + ":" + f.Name); err != nil {
			return nil, err
		}

		fetchCtx, cancel := context.WithTimeout(d.bgCtx, 3*time.Minute)
		defer cancel()

		rc, _, err := am.Backend.OpenDownload(fetchCtx, f.ID, 0, -1)
		if err != nil {
			return nil, err
		}
		defer rc.Close()

		var buf bytes.Buffer
		if f.Size > 0 && f.Size <= d.chunkSize {
			buf.Grow(int(f.Size))
		}
		if _, err := io.Copy(&buf, io.LimitReader(rc, d.chunkSize+1)); err != nil {
			return nil, err
		}
		out := buf.Bytes()
		if int64(len(out)) > d.chunkSize {
			return nil, fmt.Errorf("remote file %s grew beyond cached size %d; run sync", f.Name, f.Size)
		}
		if f.Size > 0 && int64(len(out)) != f.Size {
			return nil, fmt.Errorf("remote file %s length mismatch (got %d, indexed %d): %w", f.Name, len(out), f.Size, io.ErrUnexpectedEOF)
		}
		if int64(len(out)) <= memCacheSingleFileMax {
			d.memCache.Put(key, out)
		}
		if d.diskCache != nil {
			_ = d.diskCache.PutBlob(key, out)
		}
		return out, nil
	})
	return data, err
}

func (d *DriveFS) serveChunkedLargeFile(
	w http.ResponseWriter,
	r *http.Request,
	am AccountMount,
	f *drive.File,
	blobKey string,
	start, end int64,
	hasRange bool,
	ct, etag string,
	mod time.Time,
) {
	chunkSize := d.chunkSize
	firstChunk := start / chunkSize
	lastChunk := end / chunkSize
	totalChunks := (f.Size + chunkSize - 1) / chunkSize

	firstData, err := d.getOrFetchChunk(am, f, blobKey, firstChunk, true)
	if err != nil {
		d.writeReadError(w, err)
		return
	}

	length := end - start + 1
	writeStaticFileHeaders(w, ct, etag, mod, length)
	if hasRange {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, f.Size))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}

	flusher, canFlush := w.(http.Flusher)

	d.schedulePrefetch(am, f, blobKey, firstChunk+1, lastChunk, totalChunks)

	if err := writeChunkSlice(w, firstData, firstChunk*chunkSize, start, end); err != nil {
		return
	}
	if canFlush {
		flusher.Flush()
	}

	for c := firstChunk + 1; c <= lastChunk; c++ {
		if r.Context().Err() != nil {
			return
		}
		if nextAhead := c + int64(d.prefetchChunks); nextAhead <= lastChunk && nextAhead < totalChunks {
			d.schedulePrefetch(am, f, blobKey, nextAhead, nextAhead, totalChunks)
		}

		chunkData, err := d.getOrFetchChunk(am, f, blobKey, c, false)
		if err != nil {
			return
		}
		if err := writeChunkSlice(w, chunkData, c*chunkSize, start, end); err != nil {
			return
		}
		if canFlush {
			flusher.Flush()
		}
	}
}

func writeChunkSlice(w io.Writer, chunk []byte, chunkStart, reqStart, reqEnd int64) error {
	chunkEnd := chunkStart + int64(len(chunk)) - 1
	sliceStart := reqStart
	if sliceStart < chunkStart {
		sliceStart = chunkStart
	}
	sliceEnd := reqEnd
	if sliceEnd > chunkEnd {
		sliceEnd = chunkEnd
	}
	if sliceStart > sliceEnd {
		return nil
	}
	_, err := w.Write(chunk[sliceStart-chunkStart : sliceEnd-chunkStart+1])
	return err
}

func (d *DriveFS) getOrFetchChunk(am AccountMount, f *drive.File, blobKey string, chunkIdx int64, countStorm bool) ([]byte, error) {
	cStart := chunkIdx * d.chunkSize
	cEnd := cStart + d.chunkSize - 1
	if cEnd >= f.Size {
		cEnd = f.Size - 1
	}
	expected := cEnd - cStart + 1
	if expected <= 0 {
		return nil, io.ErrUnexpectedEOF
	}

	ckey := chunkCacheKey(blobKey, d.chunkSize, chunkIdx)

	if data, ok := d.memCache.Get(ckey); ok && int64(len(data)) == expected {
		return data, nil
	}
	if data, ok := d.diskCache.ReadChunk(blobKey, d.chunkSize, chunkIdx); ok && int64(len(data)) == expected {
		d.memCache.Put(ckey, data)
		return data, nil
	}

	data, err, _ := d.chunkSF.Do(ckey, func() ([]byte, error) {
		if data, ok := d.memCache.Get(ckey); ok && int64(len(data)) == expected {
			return data, nil
		}
		if data, ok := d.diskCache.ReadChunk(blobKey, d.chunkSize, chunkIdx); ok && int64(len(data)) == expected {
			d.memCache.Put(ckey, data)
			return data, nil
		}
		if countStorm {
			if err := d.recordDownloadAndCheckStorm(am.Account.Name + ":" + f.Name); err != nil {
				return nil, err
			}
		}

		fetchCtx, cancel := context.WithTimeout(d.bgCtx, 2*time.Minute)
		defer cancel()

		rc, _, err := am.Backend.OpenDownload(fetchCtx, f.ID, cStart, cEnd)
		if err != nil {
			return nil, err
		}
		defer rc.Close()

		var buf bytes.Buffer
		buf.Grow(int(expected))
		if _, err := io.Copy(&buf, io.LimitReader(rc, expected)); err != nil {
			return nil, err
		}
		out := buf.Bytes()
		if int64(len(out)) != expected {
			return nil, fmt.Errorf("short chunk %d for %s (got %d, want %d): %w", chunkIdx, f.Name, len(out), expected, io.ErrUnexpectedEOF)
		}
		d.memCache.Put(ckey, out)
		if d.diskCache != nil {
			_ = d.diskCache.PutChunk(blobKey, d.chunkSize, chunkIdx, out)
		}
		return out, nil
	})
	return data, err
}

func (d *DriveFS) schedulePrefetch(am AccountMount, f *drive.File, blobKey string, fromChunk, maxChunk, totalChunks int64) {
	if d.prefetchChunks <= 0 {
		return
	}
	limit := fromChunk + int64(d.prefetchChunks) - 1
	if limit > maxChunk {
		limit = maxChunk
	}
	if limit >= totalChunks {
		limit = totalChunks - 1
	}
	for c := fromChunk; c <= limit; c++ {
		ckey := chunkCacheKey(blobKey, d.chunkSize, c)
		if _, ok := d.memCache.Len(ckey); ok {
			continue
		}
		chunkIdx := c
		select {
		case d.prefetchSem <- struct{}{}:
			d.bgMu.Lock()
			if d.closed {
				d.bgMu.Unlock()
				<-d.prefetchSem
				return
			}
			d.prefetchWG.Add(1)
			d.bgMu.Unlock()

			go func() {
				defer func() {
					<-d.prefetchSem
					d.prefetchWG.Done()
				}()
				_, _ = d.getOrFetchChunk(am, f, blobKey, chunkIdx, false)
			}()
		default:
			return
		}
	}
}
