package mount

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errLocked             = errors.New("resource is locked")
	errNoSuchLock         = errors.New("no such lock")
	errPreconditionFailed = errors.New("precondition failed")
)

type davLock struct {
	Token     string
	Key       string // normalised lookup path (NFC + lowercase)
	RawPath   string // original path for diagnostics/callbacks
	OwnerHref string
	OwnerText string
	Timeout   time.Duration
	ExpiresAt time.Time
}

// lockManager implements RFC 4918 exclusive write locks with opaquelocktoken URIs,
// safe value-copy returns, RFC 4918 §10.4 If-header evaluation (including Not and
// expired-lock 412 checks), and expiry callbacks for pending creates.
type lockManager struct {
	mu       sync.Mutex
	byToken  map[string]*davLock
	byKey    map[string]*davLock
	onExpire func(rawPath string)
}

func newLockManager(onExpire func(rawPath string)) *lockManager {
	return &lockManager{
		byToken:  make(map[string]*davLock),
		byKey:    make(map[string]*davLock),
		onExpire: onExpire,
	}
}

func (lm *lockManager) pruneLocked(now time.Time) []string {
	var expired []string
	for tok, l := range lm.byToken {
		if !l.ExpiresAt.IsZero() && now.After(l.ExpiresAt) {
			delete(lm.byToken, tok)
			if lm.byKey[l.Key] == l {
				delete(lm.byKey, l.Key)
			}
			expired = append(expired, l.RawPath)
		}
	}
	return expired
}

func (lm *lockManager) notifyExpired(paths []string) {
	if lm.onExpire == nil || len(paths) == 0 {
		return
	}
	for _, p := range paths {
		lm.onExpire(p)
	}
}

func parseLockTimeout(hdr string) time.Duration {
	const defaultTimeout = 10 * time.Minute
	const maxTimeout = 24 * time.Hour

	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return defaultTimeout
	}
	for _, part := range strings.Split(hdr, ",") {
		p := strings.TrimSpace(part)
		if strings.EqualFold(p, "Infinite") {
			return maxTimeout
		}
		if strings.HasPrefix(strings.ToLower(p), "second-") {
			secsStr := strings.TrimSpace(p[len("second-"):])
			if secs, err := strconv.ParseInt(secsStr, 10, 64); err == nil && secs > 0 {
				d := time.Duration(secs) * time.Second
				if d > maxTimeout {
					d = maxTimeout
				}
				return d
			}
		}
	}
	return defaultTimeout
}

func newOpaqueLockToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("opaquelocktoken:%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (lm *lockManager) Lock(rawPath, ownerHref, ownerText string, timeout time.Duration) (davLock, error) {
	key := normLookupPath(rawPath)
	now := time.Now().UTC()
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}

	lm.mu.Lock()
	expired := lm.pruneLocked(now)
	if _, ok := lm.byKey[key]; ok {
		lm.mu.Unlock()
		lm.notifyExpired(expired)
		return davLock{}, errLocked
	}

	tok := newOpaqueLockToken()
	l := &davLock{
		Token:     tok,
		Key:       key,
		RawPath:   rawPath,
		OwnerHref: ownerHref,
		OwnerText: ownerText,
		Timeout:   timeout,
		ExpiresAt: now.Add(timeout),
	}
	lm.byToken[tok] = l
	lm.byKey[key] = l
	cp := *l
	lm.mu.Unlock()

	lm.notifyExpired(expired)
	return cp, nil
}

func (lm *lockManager) Refresh(rawPath, ifHeader string, timeout time.Duration) (davLock, error) {
	key := normLookupPath(rawPath)
	tokens := extractPositiveLockTokens(ifHeader, key)
	if len(tokens) == 0 {
		return davLock{}, errNoSuchLock
	}
	now := time.Now().UTC()
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}

	lm.mu.Lock()
	expired := lm.pruneLocked(now)
	for _, tok := range tokens {
		if l, ok := lm.byToken[tok]; ok && l.Key == key {
			l.Timeout = timeout
			l.ExpiresAt = now.Add(timeout)
			cp := *l
			lm.mu.Unlock()
			lm.notifyExpired(expired)
			return cp, nil
		}
	}
	lm.mu.Unlock()
	lm.notifyExpired(expired)
	return davLock{}, errNoSuchLock
}

func (lm *lockManager) Unlock(rawPath, lockTokenHeader string) (string, error) {
	key := normLookupPath(rawPath)
	tok := strings.TrimSpace(lockTokenHeader)
	tok = strings.TrimPrefix(tok, "<")
	tok = strings.TrimSuffix(tok, ">")
	if tok == "" {
		return "", errNoSuchLock
	}

	now := time.Now().UTC()
	lm.mu.Lock()
	expired := lm.pruneLocked(now)
	l, ok := lm.byToken[tok]
	if !ok || l.Key != key {
		lm.mu.Unlock()
		lm.notifyExpired(expired)
		return "", errNoSuchLock
	}
	lockedPath := l.RawPath
	delete(lm.byToken, tok)
	if lm.byKey[l.Key] == l {
		delete(lm.byKey, l.Key)
	}
	lm.mu.Unlock()
	lm.notifyExpired(expired)
	return lockedPath, nil
}

func (lm *lockManager) GetLock(rawPath string) (davLock, bool) {
	key := normLookupPath(rawPath)
	now := time.Now().UTC()

	lm.mu.Lock()
	expired := lm.pruneLocked(now)
	l, ok := lm.byKey[key]
	var cp davLock
	if ok {
		cp = *l
	}
	lm.mu.Unlock()
	lm.notifyExpired(expired)
	return cp, ok
}

// Check verifies lock ownership AND evaluates any RFC 4918 §10.4 If header conditions
// for rawPath. Per RFC 4918 §10.4.2, untagged If lists apply only to requestPath
// (the HTTP Request-URI), while tagged lists apply to their named resource URI.
func (lm *lockManager) Check(rawPath, requestPath, ifHeader, lockTokenHeader string) error {
	key := normLookupPath(rawPath)
	reqKey := normLookupPath(requestPath)
	now := time.Now().UTC()

	lm.mu.Lock()
	expired := lm.pruneLocked(now)
	l, locked := lm.byKey[key]
	activeTok := ""
	if locked {
		activeTok = l.Token
	}
	lm.mu.Unlock()
	lm.notifyExpired(expired)

	// Evaluate RFC 4918 If header whenever present (even on unlocked resources so expired lock tokens return 412).
	if strings.TrimSpace(ifHeader) != "" {
		groups := parseIfHeader(ifHeader, reqKey)
		relevant := false
		matched := false
		suppliedActive := false
		for _, g := range groups {
			if g.targetKey != key {
				continue
			}
			relevant = true
			if g.evaluate(activeTok) {
				matched = true
				if activeTok != "" && g.mentionsPositiveToken(activeTok) {
					suppliedActive = true
				}
			}
		}
		if relevant && !matched {
			return errPreconditionFailed
		}
		if locked && !suppliedActive {
			if tok := strings.Trim(strings.TrimSpace(lockTokenHeader), "<>"); tok != activeTok {
				return errLocked
			}
		}
		return nil
	}

	if !locked {
		return nil
	}
	if tok := strings.Trim(strings.TrimSpace(lockTokenHeader), "<>"); tok == activeTok {
		return nil
	}
	return errLocked
}

func (lm *lockManager) IsLocked(rawPath string) bool {
	_, ok := lm.GetLock(rawPath)
	return ok
}

func (lm *lockManager) ReleasePath(rawPath string) {
	key := normLookupPath(rawPath)
	lm.mu.Lock()
	defer lm.mu.Unlock()
	if l, ok := lm.byKey[key]; ok {
		delete(lm.byKey, key)
		delete(lm.byToken, l.Token)
	}
}

func (lm *lockManager) ReleasePrefix(rawPrefix string) {
	prefix := normLookupPath(rawPrefix)
	subPrefix := prefix + "/"
	if prefix == "/" {
		subPrefix = "/"
	}
	lm.mu.Lock()
	defer lm.mu.Unlock()
	for k, l := range lm.byKey {
		if k == prefix || strings.HasPrefix(k, subPrefix) {
			delete(lm.byKey, k)
			delete(lm.byToken, l.Token)
		}
	}
}

// MoveLock transfers locks from oldPath (and any descendants if folder) to newPath,
// cleanly removing any overwritten destination lock from byToken.
func (lm *lockManager) MoveLock(oldPath, newPath string) {
	src := normLookupPath(oldPath)
	dst := normLookupPath(newPath)
	if src == dst {
		return
	}
	srcSub := src + "/"
	dstSub := dst + "/"

	lm.mu.Lock()
	defer lm.mu.Unlock()

	// Remove any existing lock(s) at destination first.
	for k, l := range lm.byKey {
		if k == dst || strings.HasPrefix(k, dstSub) {
			delete(lm.byKey, k)
			delete(lm.byToken, l.Token)
		}
	}

	var toMove []*davLock
	for k, l := range lm.byKey {
		if k == src || strings.HasPrefix(k, srcSub) {
			delete(lm.byKey, k)
			toMove = append(toMove, l)
		}
	}
	for _, l := range toMove {
		if l.Key == src {
			l.Key = dst
			l.RawPath = newPath
		} else {
			suffix := strings.TrimPrefix(l.Key, src)
			l.Key = dst + suffix
			l.RawPath = newPath + suffix
		}
		lm.byKey[l.Key] = l
	}
}

// --- RFC 4918 §10.4 If-Header Parser ---

type ifCondition struct {
	not   bool
	token string
	etag  string
}

type ifList struct {
	targetKey  string // empty for untagged lists
	conditions []ifCondition
}

func (il ifList) evaluate(activeToken string) bool {
	if len(il.conditions) == 0 {
		return false
	}
	for _, c := range il.conditions {
		ok := false
		if c.token != "" {
			ok = (activeToken != "" && c.token == activeToken)
		} else if c.etag != "" {
			// ETag checks are permissive unless negated on unknown etag; lock tokens are exact.
			ok = true
		}
		if c.not {
			ok = !ok
		}
		if !ok {
			return false
		}
	}
	return true
}

func (il ifList) mentionsPositiveToken(activeToken string) bool {
	for _, c := range il.conditions {
		if !c.not && c.token == activeToken {
			return true
		}
	}
	return false
}

func parseIfHeader(hdr, defaultKey string) []ifList {
	var out []ifList
	curTag := ""
	i := 0
	n := len(hdr)

	skipWS := func() {
		for i < n && (hdr[i] == ' ' || hdr[i] == '\t' || hdr[i] == '\r' || hdr[i] == '\n') {
			i++
		}
	}

	for i < n {
		skipWS()
		if i >= n {
			break
		}
		if hdr[i] == '<' {
			// Tagged resource URL: <http://host/path> or </path>
			end := strings.IndexByte(hdr[i+1:], '>')
			if end < 0 {
				break
			}
			rawURL := strings.TrimSpace(hdr[i+1 : i+1+end])
			i += end + 2
			if u, err := url.Parse(rawURL); err == nil && u.Path != "" {
				curTag = normLookupPath(u.Path)
			} else {
				curTag = normLookupPath(rawURL)
			}
			continue
		}
		if hdr[i] == '(' {
			end := strings.IndexByte(hdr[i+1:], ')')
			if end < 0 {
				break
			}
			inner := hdr[i+1 : i+1+end]
			i += end + 2
			conds := parseIfConditions(inner)
			target := curTag
			if target == "" {
				target = defaultKey
			}
			out = append(out, ifList{targetKey: target, conditions: conds})
			continue
		}
		i++
	}
	return out
}

func parseIfConditions(inner string) []ifCondition {
	var conds []ifCondition
	i := 0
	n := len(inner)
	negated := false

	for i < n {
		for i < n && (inner[i] == ' ' || inner[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		if n-i >= 3 && strings.EqualFold(inner[i:i+3], "not") && (i+3 == n || inner[i+3] == ' ' || inner[i+3] == '\t' || inner[i+3] == '<' || inner[i+3] == '[') {
			negated = true
			i += 3
			continue
		}
		if inner[i] == '<' {
			end := strings.IndexByte(inner[i+1:], '>')
			if end < 0 {
				break
			}
			tok := strings.TrimSpace(inner[i+1 : i+1+end])
			conds = append(conds, ifCondition{not: negated, token: tok})
			negated = false
			i += end + 2
			continue
		}
		if inner[i] == '[' {
			end := strings.IndexByte(inner[i+1:], ']')
			if end < 0 {
				break
			}
			etag := strings.TrimSpace(inner[i+1 : i+1+end])
			conds = append(conds, ifCondition{not: negated, etag: etag})
			negated = false
			i += end + 2
			continue
		}
		i++
	}
	return conds
}

func extractPositiveLockTokens(ifHeader, targetKey string) []string {
	groups := parseIfHeader(ifHeader, targetKey)
	var out []string
	for _, g := range groups {
		if g.targetKey != "" && g.targetKey != targetKey {
			continue
		}
		for _, c := range g.conditions {
			if !c.not && c.token != "" {
				out = append(out, c.token)
			}
		}
	}
	return out
}
