package mount

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

var errPendingClosed = errors.New("mount is shutting down")

// pendingSnapshot is an immutable value copy safe to read without holding pendingCreateStore.mu.
type pendingSnapshot struct {
	webdavPath string
	account    string
	parentID   string
	name       string
	modTime    time.Time
}

type pendingEntry struct {
	key        string
	webdavPath string
	account    string
	parentID   string
	name       string
	modTime    time.Time
	timer      *time.Timer
	flushing   bool
	done       chan struct{}
	flushErr   error
}

func (pe *pendingEntry) snapshot() pendingSnapshot {
	return pendingSnapshot{
		webdavPath: pe.webdavPath,
		account:    pe.account,
		parentID:   pe.parentID,
		name:       pe.name,
		modTime:    pe.modTime,
	}
}

// pendingCreateStore coalesces macOS webdavfs's 0-byte create pattern
// (PUT 0 bytes -> LOCK -> PUT actual bytes -> UNLOCK) into a single Drive UploadNew,
// while still persisting genuine empty files (e.g. `touch empty.txt`) on UNLOCK,
// debounce expiry, read/move, or clean shutdown.
type pendingCreateStore struct {
	mu       sync.Mutex
	debounce time.Duration
	entries  map[string]*pendingEntry
	flushFn  func(ctx context.Context, pe pendingSnapshot) error
	closed   bool
}

func newPendingCreateStore(debounce time.Duration, flushFn func(ctx context.Context, pe pendingSnapshot) error) *pendingCreateStore {
	if debounce <= 0 {
		debounce = 250 * time.Millisecond
	}
	return &pendingCreateStore{
		debounce: debounce,
		entries:  make(map[string]*pendingEntry),
		flushFn:  flushFn,
	}
}

// Register adds a newly created 0-byte placeholder and schedules an automatic flush
// unless paused by a LOCK or consumed by a real PUT.
func (s *pendingCreateStore) Register(rawPath, account, parentID, name string, locked bool) (pendingSnapshot, error) {
	key := normLookupPath(rawPath)
	name = normNFCName(name)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return pendingSnapshot{}, errPendingClosed
	}
	if existing, ok := s.entries[key]; ok {
		return existing.snapshot(), nil
	}
	pe := &pendingEntry{
		key:        key,
		webdavPath: rawPath,
		account:    account,
		parentID:   parentID,
		name:       name,
		modTime:    time.Now().UTC(),
		done:       make(chan struct{}),
	}
	if !locked {
		pe.timer = time.AfterFunc(s.debounce, func() {
			s.flushEntry(context.Background(), key, pe)
		})
	}
	s.entries[key] = pe
	return pe.snapshot(), nil
}

func (s *pendingCreateStore) Get(rawPath string) (pendingSnapshot, bool) {
	key := normLookupPath(rawPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	pe, ok := s.entries[key]
	if !ok {
		return pendingSnapshot{}, false
	}
	return pe.snapshot(), true
}

func (s *pendingCreateStore) ListInFolder(account, parentID string) []pendingSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []pendingSnapshot
	for _, pe := range s.entries {
		if pe.account == account && pe.parentID == parentID {
			out = append(out, pe.snapshot())
		}
	}
	return out
}

// PauseTimer stops the auto-flush timer while macOS holds a LOCK on the placeholder.
func (s *pendingCreateStore) PauseTimer(rawPath string) {
	key := normLookupPath(rawPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	if pe, ok := s.entries[key]; ok && !pe.flushing && pe.timer != nil {
		pe.timer.Stop()
		pe.timer = nil
	}
}

// ResumeTimer re-arms the debounce timer (e.g. if a lock expired after a client crash).
func (s *pendingCreateStore) ResumeTimer(rawPath string) {
	key := normLookupPath(rawPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if pe, ok := s.entries[key]; ok && !pe.flushing && pe.timer == nil {
		target := pe
		pe.timer = time.AfterFunc(s.debounce, func() {
			s.flushEntry(context.Background(), key, target)
		})
	}
}

// TakeForWrite claims a pending placeholder when the real PUT payload arrives.
// If a background flush is already running for it, waits for it to finish so the caller
// can cleanly update the newly created Drive file without racing.
func (s *pendingCreateStore) TakeForWrite(rawPath string) (claimedPending bool) {
	key := normLookupPath(rawPath)
	for {
		s.mu.Lock()
		pe, ok := s.entries[key]
		if !ok {
			s.mu.Unlock()
			return false
		}
		if pe.flushing {
			done := pe.done
			s.mu.Unlock()
			<-done
			continue
		}
		if pe.timer != nil {
			pe.timer.Stop()
			pe.timer = nil
		}
		delete(s.entries, key)
		close(pe.done)
		s.mu.Unlock()
		return true
	}
}

// Cancel drops an unflushed pending placeholder (e.g. on DELETE before flush).
func (s *pendingCreateStore) Cancel(rawPath string) bool {
	return s.TakeForWrite(rawPath)
}

// FlushPath synchronously uploads a pending 0-byte placeholder if it still exists.
// If the Drive upload fails, the entry stays registered (with a re-armed timer) instead
// of being silently lost.
func (s *pendingCreateStore) FlushPath(ctx context.Context, rawPath string) error {
	key := normLookupPath(rawPath)
	s.mu.Lock()
	pe, ok := s.entries[key]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	if pe.flushing {
		done := pe.done
		s.mu.Unlock()
		<-done
		s.mu.Lock()
		err := pe.flushErr
		s.mu.Unlock()
		return err
	}
	if pe.timer != nil {
		pe.timer.Stop()
		pe.timer = nil
	}
	pe.flushing = true
	snap := pe.snapshot()
	s.mu.Unlock()

	err := s.flushFn(ctx, snap)

	s.mu.Lock()
	pe.flushErr = err
	if err == nil {
		if s.entries[key] == pe {
			delete(s.entries, key)
		}
		close(pe.done)
	} else {
		// Preserve entry on transient failure so UNLOCK / retry does not silently lose it.
		oldDone := pe.done
		pe.flushing = false
		pe.done = make(chan struct{})
		if !s.closed && s.entries[key] == pe {
			target := pe
			pe.timer = time.AfterFunc(s.debounce*4, func() {
				s.flushEntry(context.Background(), key, target)
			})
		}
		close(oldDone)
	}
	s.mu.Unlock()
	return err
}

func (s *pendingCreateStore) flushEntry(ctx context.Context, key string, target *pendingEntry) {
	s.mu.Lock()
	pe, ok := s.entries[key]
	if !ok || pe != target || pe.flushing {
		s.mu.Unlock()
		return
	}
	pe.timer = nil
	pe.flushing = true
	snap := pe.snapshot()
	s.mu.Unlock()

	err := s.flushFn(ctx, snap)

	s.mu.Lock()
	pe.flushErr = err
	if err == nil {
		if s.entries[key] == pe {
			delete(s.entries, key)
		}
		close(pe.done)
	} else {
		oldDone := pe.done
		pe.flushing = false
		pe.done = make(chan struct{})
		close(oldDone)
	}
	s.mu.Unlock()
}

// FlushPrefix synchronously flushes any pending 0-byte creates at or beneath rawPrefix.
func (s *pendingCreateStore) FlushPrefix(ctx context.Context, rawPrefix string) error {
	prefix := normLookupPath(rawPrefix)
	subPrefix := prefix + "/"
	if prefix == "/" {
		subPrefix = "/"
	}
	s.mu.Lock()
	var paths []string
	for k, pe := range s.entries {
		if k == prefix || strings.HasPrefix(k, subPrefix) {
			paths = append(paths, pe.webdavPath)
		}
	}
	s.mu.Unlock()

	var firstErr error
	for _, p := range paths {
		if err := s.FlushPath(ctx, p); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// CancelPrefix drops any unflushed pending 0-byte creates at or beneath rawPrefix.
func (s *pendingCreateStore) CancelPrefix(rawPrefix string) {
	prefix := normLookupPath(rawPrefix)
	subPrefix := prefix + "/"
	if prefix == "/" {
		subPrefix = "/"
	}
	s.mu.Lock()
	var paths []string
	for k, pe := range s.entries {
		if k == prefix || strings.HasPrefix(k, subPrefix) {
			paths = append(paths, pe.webdavPath)
		}
	}
	s.mu.Unlock()
	for _, p := range paths {
		s.Cancel(p)
	}
}

// FlushAll synchronously flushes every currently pending 0-byte create without closing the store.
func (s *pendingCreateStore) FlushAll(ctx context.Context) error {
	s.mu.Lock()
	paths := make([]string, 0, len(s.entries))
	for _, pe := range s.entries {
		paths = append(paths, pe.webdavPath)
	}
	s.mu.Unlock()

	var firstErr error
	for _, p := range paths {
		if err := s.FlushPath(ctx, p); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Close permanently stops new registrations and flushes all remaining pending 0-byte creates.
func (s *pendingCreateStore) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	paths := make([]string, 0, len(s.entries))
	for _, pe := range s.entries {
		if pe.timer != nil {
			pe.timer.Stop()
			pe.timer = nil
		}
		paths = append(paths, pe.webdavPath)
	}
	s.mu.Unlock()

	var firstErr error
	for _, p := range paths {
		if err := s.FlushPath(ctx, p); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// flushPendingCreateToDrive uploads a 0-byte file to Drive and updates SQLite + dir cache.
func (d *DriveFS) flushPendingCreateToDrive(ctx context.Context, pe pendingSnapshot) error {
	am, ok := d.accounts[pe.account]
	if !ok {
		return nil
	}
	mt := detectContentTypeForName(pe.name, "")
	created, err := am.Backend.UploadNew(ctx, pe.parentID, pe.name, mt, bytes.NewReader(nil))
	if err != nil {
		d.opts.Logf("flush pending empty file %s failed: %v", pe.webdavPath, err)
		return err
	}
	_ = d.store.UpsertFile(am.Account.Name, created)
	d.seedReadCaches(am.Account.Name, created, nil)
	d.tree.InvalidateFolder(am.Account.Name, pe.parentID)
	return nil
}
