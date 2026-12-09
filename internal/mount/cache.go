package mount

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const staleTempFileAge = time.Hour

// sfCall represents an in-flight deduplicated remote fetch.
type sfCall[T any] struct {
	wg  sync.WaitGroup
	val T
	err error
}

// singleflight coalesces concurrent identical downloads into one network call.
type singleflight[T any] struct {
	mu    sync.Mutex
	calls map[string]*sfCall[T]
}

func newSingleflight[T any]() *singleflight[T] {
	return &singleflight[T]{
		calls: make(map[string]*sfCall[T]),
	}
}

// Do runs fn once for key among concurrent callers. Returns (val, err, shared).
func (g *singleflight[T]) Do(key string, fn func() (T, error)) (T, error, bool) {
	g.mu.Lock()
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err, true
	}
	c := &sfCall[T]{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		c.wg.Done()
	}()

	c.val, c.err = fn()
	return c.val, c.err, false
}

// memLRUEntry stores an immutable cached byte slice in RAM.
type memLRUEntry struct {
	key  string
	data []byte
}

// memLRU is a bounded O(1) in-memory LRU cache. Stored byte slices must be treated as immutable.
type memLRU struct {
	mu       sync.Mutex
	maxBytes int64
	curBytes int64
	ll       *list.List
	items    map[string]*list.Element
}

func newMemLRU(maxBytes int64) *memLRU {
	return &memLRU{
		maxBytes: maxBytes,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

func (c *memLRU) Get(key string) ([]byte, bool) {
	if c == nil || c.maxBytes <= 0 {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(*memLRUEntry).data, true
	}
	return nil, false
}

func (c *memLRU) Len(key string) (int64, bool) {
	if c == nil || c.maxBytes <= 0 {
		return 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		return int64(len(el.Value.(*memLRUEntry).data)), true
	}
	return 0, false
}

func (c *memLRU) Put(key string, data []byte) {
	if c == nil || c.maxBytes <= 0 || int64(len(data)) > c.maxBytes {
		return
	}
	owned := append([]byte(nil), data...)

	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[key]; ok {
		ent := el.Value.(*memLRUEntry)
		c.curBytes -= int64(len(ent.data))
		ent.data = owned
		c.curBytes += int64(len(owned))
		c.ll.MoveToFront(el)
	} else {
		el := c.ll.PushFront(&memLRUEntry{key: key, data: owned})
		c.items[key] = el
		c.curBytes += int64(len(owned))
	}

	for c.curBytes > c.maxBytes && c.ll.Len() > 0 {
		back := c.ll.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*memLRUEntry)
		c.ll.Remove(back)
		delete(c.items, ent.key)
		c.curBytes -= int64(len(ent.data))
	}
}

func (c *memLRU) Delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		ent := el.Value.(*memLRUEntry)
		c.ll.Remove(el)
		delete(c.items, key)
		c.curBytes -= int64(len(ent.data))
	}
}

// diskCache stores immutable file blobs and aligned range chunks on local NVMe/SSD
// so repeated reads survive restarts and stream at local disk speed.
type diskCache struct {
	dir       string
	blobsDir  string
	chunksDir string
	tmpDir    string
	maxBytes  int64

	approxBytes atomic.Int64
	evicting    atomic.Bool

	wgMu   sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func newDiskCache(dir string, maxBytes int64) (*diskCache, error) {
	if dir == "" || maxBytes <= 0 {
		return nil, nil
	}
	dc := &diskCache{
		dir:       dir,
		blobsDir:  filepath.Join(dir, "blobs"),
		chunksDir: filepath.Join(dir, "chunks"),
		tmpDir:    filepath.Join(dir, "tmp"),
		maxBytes:  maxBytes,
	}
	for _, sub := range []string{dc.blobsDir, dc.chunksDir, dc.tmpDir} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			return nil, fmt.Errorf("create mount cache dir %s: %w", sub, err)
		}
	}
	// Only remove orphaned temp files older than 1 hour so concurrent mounts sharing
	// the default cache directory never delete each other's active upload spools.
	cutoff := time.Now().Add(-staleTempFileAge)
	if entries, err := os.ReadDir(dc.tmpDir); err == nil {
		for _, ent := range entries {
			if fi, err := ent.Info(); err == nil && !fi.IsDir() && fi.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dc.tmpDir, ent.Name()))
			}
		}
	}
	dc.spawnEvictCheck()
	return dc, nil
}

func (d *diskCache) Close() {
	if d == nil {
		return
	}
	d.wgMu.Lock()
	d.closed = true
	d.wgMu.Unlock()
	d.wg.Wait()
}

func (d *diskCache) spawnEvictCheck() {
	if d == nil || d.maxBytes <= 0 {
		return
	}
	d.wgMu.Lock()
	if d.closed {
		d.wgMu.Unlock()
		return
	}
	if !d.evicting.CompareAndSwap(false, true) {
		d.wgMu.Unlock()
		return
	}
	d.wg.Add(1)
	d.wgMu.Unlock()

	go func() {
		defer d.wg.Done()
		defer d.evicting.Store(false)
		d.recountAndMaybeEvict()
	}()
}

func hashCacheKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (d *diskCache) blobPath(key string) string {
	h := hashCacheKey(key)
	return filepath.Join(d.blobsDir, h[:2], h)
}

func (d *diskCache) chunkPath(key string, chunkSize, idx int64) string {
	h := hashCacheKey(key)
	return filepath.Join(d.chunksDir, h[:2], h+"."+strconv.FormatInt(chunkSize, 10)+"."+strconv.FormatInt(idx, 10))
}

func (d *diskCache) TempFile(prefix string) (*os.File, error) {
	if d == nil {
		return os.CreateTemp("", prefix)
	}
	return os.CreateTemp(d.tmpDir, prefix)
}

func (d *diskCache) BlobSize(key string) (int64, bool) {
	if d == nil {
		return 0, false
	}
	fi, err := os.Stat(d.blobPath(key))
	if err != nil || fi.IsDir() {
		return 0, false
	}
	return fi.Size(), true
}

func (d *diskCache) OpenBlob(key string) (*os.File, int64, bool) {
	if d == nil {
		return nil, 0, false
	}
	p := d.blobPath(key)
	f, err := os.Open(p)
	if err != nil {
		return nil, 0, false
	}
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		_ = f.Close()
		return nil, 0, false
	}
	now := time.Now()
	if now.Sub(fi.ModTime()) > time.Minute {
		_ = os.Chtimes(p, now, now)
	}
	return f, fi.Size(), true
}

func (d *diskCache) ReadBlob(key string) ([]byte, bool) {
	f, _, ok := d.OpenBlob(key)
	if !ok {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, false
	}
	return data, true
}

func (d *diskCache) PutBlob(key string, data []byte) error {
	if d == nil || int64(len(data)) > d.maxBytes {
		return nil
	}
	return d.writeAtomic(d.blobPath(key), data)
}

// CommitTempBlob moves an already-written temp file into the blob cache atomically.
func (d *diskCache) CommitTempBlob(key, tempPath string, size int64) error {
	if d == nil || size > d.maxBytes {
		_ = os.Remove(tempPath)
		return nil
	}
	dst := d.blobPath(key)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, dst); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	d.addBytesAndTriggerEvict(size)
	return nil
}

func (d *diskCache) ReadChunk(key string, chunkSize, idx int64) ([]byte, bool) {
	if d == nil {
		return nil, false
	}
	p := d.chunkPath(key, chunkSize, idx)
	f, err := os.Open(p)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return nil, false
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, false
	}
	now := time.Now()
	if now.Sub(fi.ModTime()) > time.Minute {
		_ = os.Chtimes(p, now, now)
	}
	return data, true
}

func (d *diskCache) PutChunk(key string, chunkSize, idx int64, data []byte) error {
	if d == nil || int64(len(data)) > d.maxBytes {
		return nil
	}
	return d.writeAtomic(d.chunkPath(key, chunkSize, idx), data)
}

func (d *diskCache) writeAtomic(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tf, err := os.CreateTemp(d.tmpDir, "cache-*")
	if err != nil {
		return err
	}
	tmpName := tf.Name()
	if _, err := tf.Write(data); err != nil {
		_ = tf.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tf.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	d.addBytesAndTriggerEvict(int64(len(data)))
	return nil
}

func (d *diskCache) addBytesAndTriggerEvict(n int64) {
	total := d.approxBytes.Add(n)
	if total > d.maxBytes {
		d.spawnEvictCheck()
	}
}

func (d *diskCache) recountAndMaybeEvict() {
	if d == nil || d.maxBytes <= 0 {
		return
	}

	type diskItem struct {
		path    string
		size    int64
		modTime time.Time
	}
	beforeApprox := d.approxBytes.Load()
	var items []diskItem
	var total int64

	for _, root := range []string{d.blobsDir, d.chunksDir} {
		_ = filepath.WalkDir(root, func(p string, ent os.DirEntry, err error) error {
			if err != nil || ent.IsDir() {
				return nil
			}
			fi, serr := ent.Info()
			if serr != nil {
				return nil
			}
			total += fi.Size()
			items = append(items, diskItem{
				path:    p,
				size:    fi.Size(),
				modTime: fi.ModTime(),
			})
			return nil
		})
	}

	var evicted int64
	if total > d.maxBytes {
		target := (d.maxBytes * 85) / 100
		sort.Slice(items, func(i, j int) bool {
			return items[i].modTime.Before(items[j].modTime)
		})
		for _, it := range items {
			if total-evicted <= target {
				break
			}
			if err := os.Remove(it.path); err == nil {
				evicted += it.size
			}
		}
	}

	// Apply delta relative to beforeApprox so concurrent writes added during the walk are preserved.
	delta := (total - evicted) - beforeApprox
	if after := d.approxBytes.Add(delta); after < 0 {
		d.approxBytes.Store(0)
	}
}
