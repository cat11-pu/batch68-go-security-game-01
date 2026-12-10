package task

import (
	"container/heap"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"unicode"
)

// errNotImplemented is retained as a historical sentinel for the original
// skeleton. All public operations are implemented below.
var errNotImplemented = errors.New("not implemented")

// Errors reported while issuing, redeeming, revoking, expiring and sweeping
// tokens, moving sessions across their bounds and restoring a snapshot.
var (
	ErrInvalidSession   = errors.New("csrf token cache: invalid session identifier")
	ErrInvalidToken     = errors.New("csrf token cache: invalid token")
	ErrInvalidCount     = errors.New("csrf token cache: invalid count")
	ErrTokenUnknown     = errors.New("csrf token cache: token unknown")
	ErrTokenSpent       = errors.New("csrf token cache: token already spent")
	ErrTokenRevoked     = errors.New("csrf token cache: token revoked")
	ErrTokenExpired     = errors.New("csrf token cache: token expired")
	ErrTokenEvicted     = errors.New("csrf token cache: token evicted")
	ErrSessionUnknown   = errors.New("csrf token cache: session unknown")
	ErrSessionLive      = errors.New("csrf token cache: session still holds live tokens")
	ErrBudgetBelowUsage = errors.New("csrf token cache: ceiling below current usage")
	ErrBadConfig        = errors.New("csrf token cache: invalid configuration")
	ErrBadSnapshot      = errors.New("csrf token cache: malformed snapshot")
	ErrInconsistent     = errors.New("csrf token cache: internal accounting inconsistent")
)

// Token format and hard bounds of one cache.
const (
	// TokenLength is the byte length of every issued token: lowercase
	// hexadecimal digits only.
	TokenLength = 32

	MinTokenTTL     = 1
	MaxTokenTTL     = 86400
	DefaultTokenTTL = 300

	DefaultMaxTokens = 50000
	MaxTotalTokens   = 1000000

	DefaultMaxPerSession = 64
	MaxPerSessionTokens  = 4096

	DefaultSweepBatch = 4096
	MaxSweepBatch     = 65536

	MaxIssueBatch     = 256
	MaxSessionIDBytes = 64

	snapshotMagic   = "CSRF-TOKEN-SESSION-CACHE"
	snapshotVersion = 1
)

// Config bounds one token cache. TokenTTL is the number of logical ticks a
// token stays live after issue. MaxTokens is the cache-wide ceiling on live
// tokens. MaxPerSession is the per-session ceiling on live tokens.
// SweepBatch bounds how many terminal token shells one Sweep frees. A zero or
// negative value is replaced by the documented default by the constructor; the
// constructor clips a value above its hard bound, while Configure rejects such
// a value.
type Config struct {
	TokenTTL      int64
	MaxTokens     int
	MaxPerSession int
	SweepBatch    int
}

// TokenState is the visible condition of one token.
type TokenState uint8

// Visible token conditions.
const (
	TokenLive TokenState = iota + 1
	TokenSpent
	TokenRevoked
	TokenExpired
	TokenEvicted
)

// String returns the lower-case name of the state.
func (s TokenState) String() string {
	switch s {
	case TokenLive:
		return "live"
	case TokenSpent:
		return "spent"
	case TokenRevoked:
		return "revoked"
	case TokenExpired:
		return "expired"
	case TokenEvicted:
		return "evicted"
	default:
		return "unknown"
	}
}

// TokenGrant is one successfully issued token. Sequence is the cache-wide
// issue order starting at one; ExpiresAt is IssuedAt plus TokenTTL. Evicted is
// the number of live tokens that stopped being redeemable while recording this
// token because a ceiling was reached.
type TokenGrant struct {
	Token     string
	Session   string
	Sequence  uint64
	IssuedAt  int64
	ExpiresAt int64
	Evicted   int
}

// TokenStatus is the visible view of one recorded token, including terminal
// tokens that are still retained. State is computed at the supplied instant:
// an unspent, unrevoked, unevicted token at or past its expiry is reported as
// expired.
type TokenStatus struct {
	Token     string
	Session   string
	State     TokenState
	Sequence  uint64
	IssuedAt  int64
	ExpiresAt int64
}

// SessionStamp aggregates the retained tokens of one session. Live counts the
// tokens that are still redeemable; every other count is the number of retained
// tokens in that terminal condition. Issued is the current number of retained
// shells in the session, equal to the sum of all state buckets.
type SessionStamp struct {
	Session string
	Issued  int
	Live    int
	Spent   int
	Revoked int
	Expired int
	Evicted int
}

// SweepResult summarizes one Sweep. Freed counts the terminal token shells
// released by this call, Remaining counts the terminal shells left for a later
// call and Live is the number of redeemable tokens afterwards.
type SweepResult struct {
	Freed     int
	Remaining int
	Live      int
}

// Stats is a point-in-time counter and gauge view of one cache. Invalid counts
// structural rejections: an empty or over-long session identifier, a token
// that is not TokenLength lowercase hexadecimal bytes and a batch count
// outside its bounds. Peeked counts the token-store lookups performed by valid
// Peek calls.
type Stats struct {
	Issued   uint64
	Redeemed uint64
	Replayed uint64
	Revoked  uint64
	Expired  uint64
	Evicted  uint64
	Swept    uint64
	Invalid  uint64
	Peeked   uint64
	Restores uint64
	Live     int
	Sessions int
	Capacity int
	Sequence uint64
}

// tokenEntry is the retained shell of one token. Session order is the token's
// position in its session; sequence is the cache-wide issue order.
type tokenEntry struct {
	grant    TokenGrant
	state    TokenState
	session  *sessionEntry
	expIdx   int
	liveIdx  int
	sweepIdx int
	tokenIdx int
}

// sessionEntry groups the retained tokens of one session and keeps the
// session-wide counters.
type sessionEntry struct {
	stamp      SessionStamp
	tokens     []*tokenEntry
	live       []*tokenEntry
	lastActive uint64
}

// tokenHeap is an index-aware min-heap over token entries. The ordering and
// index bookkeeping are injected so one implementation serves expiry order,
// cache-wide live sequence order and sweep sequence order.
type tokenHeap struct {
	items    []*tokenEntry
	less     func(a, b *tokenEntry) bool
	setIndex func(entry *tokenEntry, index int)
}

func (h tokenHeap) Len() int { return len(h.items) }

func (h tokenHeap) Less(i, j int) bool { return h.less(h.items[i], h.items[j]) }

func (h *tokenHeap) Swap(i, j int) {
	h.items[i], h.items[j] = h.items[j], h.items[i]
	h.setIndex(h.items[i], i)
	h.setIndex(h.items[j], j)
}

func (h *tokenHeap) Push(value any) {
	entry := value.(*tokenEntry)
	h.setIndex(entry, len(h.items))
	h.items = append(h.items, entry)
}

func (h *tokenHeap) Pop() any {
	old := h.items
	last := len(old) - 1
	entry := old[last]
	old[last] = nil
	h.setIndex(entry, -1)
	h.items = old[:last]
	return entry
}

func expiryHeapLess(a, b *tokenEntry) bool {
	if a.grant.ExpiresAt != b.grant.ExpiresAt {
		return a.grant.ExpiresAt < b.grant.ExpiresAt
	}
	return a.grant.Sequence < b.grant.Sequence
}

func sequenceHeapLess(a, b *tokenEntry) bool {
	return a.grant.Sequence < b.grant.Sequence
}

// TokenCache owns one token store and the session index over that store.
// Tokens are recorded with a cache-wide issue sequence and grouped by session.
// The token store, the session index and the retention order share one
// cache-wide live ceiling, one per-session live ceiling and one issue sequence.
type TokenCache struct {
	mu       sync.Mutex
	cfg      Config
	sequence uint64
	activity uint64
	tokens   map[string]*tokenEntry
	order    []*tokenEntry
	sessions map[string]*sessionEntry
	expiry   tokenHeap
	live     tokenHeap
	sweep    tokenHeap
	stats    Stats
}

// NewTokenCache returns a ready cache. A zero or out-of-range configuration is
// clipped to the documented defaults and hard bounds; the returned object is
// never nil.
func NewTokenCache(cfg Config) *TokenCache {
	cfg = normalizeCacheConfig(cfg)
	cache := &TokenCache{
		cfg:      cfg,
		tokens:   make(map[string]*tokenEntry),
		sessions: make(map[string]*sessionEntry),
	}
	cache.expiry = tokenHeap{
		less:     expiryHeapLess,
		setIndex: func(entry *tokenEntry, index int) { entry.expIdx = index },
	}
	cache.live = tokenHeap{
		less:     sequenceHeapLess,
		setIndex: func(entry *tokenEntry, index int) { entry.liveIdx = index },
	}
	cache.sweep = tokenHeap{
		less:     sequenceHeapLess,
		setIndex: func(entry *tokenEntry, index int) { entry.sweepIdx = index },
	}
	heap.Init(&cache.expiry)
	heap.Init(&cache.live)
	heap.Init(&cache.sweep)
	return cache
}

// Config returns the effective configuration of the cache.
func (c *TokenCache) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. A cache-wide ceiling below the current live token
// count is rejected with ErrBudgetBelowUsage. Retained tokens, sessions, the
// issue sequence and the counters are kept on success.
func (c *TokenCache) Configure(cfg Config) error {
	if err := validateConfigBounds(cfg); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Live > cfg.MaxTokens {
		return ErrBudgetBelowUsage
	}
	if cfg.MaxPerSession > cfg.MaxTokens {
		return ErrBadConfig
	}
	c.cfg = cfg
	return nil
}

// Issue validates the session identifier and records one token at the logical
// instant at. The token is TokenLength lowercase hexadecimal digits, unique in
// the cache, with the next issue sequence and expiry at+TokenTTL. Expired live
// tokens are first recorded as expired. When the session already holds
// MaxPerSession live tokens the oldest live token of that session is evicted;
// otherwise, when the whole cache already holds MaxTokens live tokens, the
// oldest live token of the cache is evicted. An evicted token stops being
// redeemable and its shell stays retained until Sweep frees it.
func (c *TokenCache) Issue(session string, at int64) (TokenGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validSessionID(session) {
		c.stats.Invalid++
		return TokenGrant{}, ErrInvalidSession
	}
	return c.issueLocked(session, at)
}

// IssueBatch validates the session identifier and the count before recording
// anything and then issues count tokens in order, each following the same
// expiry and eviction rules as a single issue. A count below one or above
// MaxIssueBatch is rejected with ErrInvalidCount. The returned grants are in
// issue order.
func (c *TokenCache) IssueBatch(session string, count int, at int64) ([]TokenGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validSessionID(session) {
		c.stats.Invalid++
		return nil, ErrInvalidSession
	}
	if count < 1 || count > MaxIssueBatch {
		c.stats.Invalid++
		return nil, ErrInvalidCount
	}
	grants := make([]TokenGrant, 0, count)
	for i := 0; i < count; i++ {
		grant, err := c.issueLocked(session, at)
		if err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	return grants, nil
}

// Redeem validates one token and performs exactly one token-store lookup. A
// malformed token is rejected with ErrInvalidToken before the lookup. A token
// at or past its expiry becomes expired and is rejected with ErrTokenExpired.
// A spent, revoked or evicted token is rejected with ErrTokenSpent,
// ErrTokenRevoked or ErrTokenEvicted respectively. A live token becomes spent
// and its grant is returned; it can never be redeemed again.
func (c *TokenCache) Redeem(token string, at int64) (TokenGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validTokenFormat(token) {
		c.stats.Invalid++
		return TokenGrant{}, ErrInvalidToken
	}
	c.advanceExpiryLocked(at)

	entry := c.tokens[token]
	if entry == nil {
		return TokenGrant{}, ErrTokenUnknown
	}

	switch entry.state {
	case TokenSpent:
		c.stats.Replayed++
		return TokenGrant{}, ErrTokenSpent
	case TokenRevoked:
		return TokenGrant{}, ErrTokenRevoked
	case TokenExpired:
		return TokenGrant{}, ErrTokenExpired
	case TokenEvicted:
		return TokenGrant{}, ErrTokenEvicted
	}

	if entry.grant.ExpiresAt <= at {
		c.terminalizeLocked(entry, TokenExpired)
		return TokenGrant{}, ErrTokenExpired
	}

	c.terminalizeLocked(entry, TokenSpent)
	c.touchSessionLocked(entry.session)
	return entry.grant, nil
}

// Peek validates one token and reports its visible state after exactly one
// token-store lookup. A live token at or past its expiry is reported and
// recorded as expired. Peeking never spends a token.
func (c *TokenCache) Peek(token string, at int64) (TokenStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validTokenFormat(token) {
		c.stats.Invalid++
		return TokenStatus{}, ErrInvalidToken
	}
	c.stats.Peeked++
	c.advanceExpiryLocked(at)

	entry := c.tokens[token]
	if entry == nil {
		return TokenStatus{}, ErrTokenUnknown
	}
	if entry.state == TokenLive && entry.grant.ExpiresAt <= at {
		c.terminalizeLocked(entry, TokenExpired)
	}
	return c.statusLocked(entry), nil
}

// Revoke marks one live token revoked and returns its grant. A token at or
// past its expiry is rejected with ErrTokenExpired, a spent token with
// ErrTokenSpent, an already revoked token with ErrTokenRevoked and an evicted
// token with ErrTokenEvicted. An unknown token is rejected with
// ErrTokenUnknown.
func (c *TokenCache) Revoke(token string, at int64) (TokenGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validTokenFormat(token) {
		c.stats.Invalid++
		return TokenGrant{}, ErrInvalidToken
	}
	c.advanceExpiryLocked(at)

	entry := c.tokens[token]
	if entry == nil {
		return TokenGrant{}, ErrTokenUnknown
	}
	switch entry.state {
	case TokenSpent:
		return TokenGrant{}, ErrTokenSpent
	case TokenRevoked:
		return TokenGrant{}, ErrTokenRevoked
	case TokenExpired:
		return TokenGrant{}, ErrTokenExpired
	case TokenEvicted:
		return TokenGrant{}, ErrTokenEvicted
	}
	if entry.grant.ExpiresAt <= at {
		c.terminalizeLocked(entry, TokenExpired)
		return TokenGrant{}, ErrTokenExpired
	}

	c.terminalizeLocked(entry, TokenRevoked)
	c.touchSessionLocked(entry.session)
	return entry.grant, nil
}

// RevokeSession revokes every live token of one session and reports how many
// were revoked. Tokens already spent, revoked, evicted or expired are left
// untouched. An unknown session is rejected with ErrSessionUnknown; a known
// session without live tokens revokes zero tokens.
func (c *TokenCache) RevokeSession(session string, at int64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.advanceExpiryLocked(at)
	sessionEntry := c.sessions[session]
	if sessionEntry == nil {
		return 0, ErrSessionUnknown
	}

	liveEntries := make([]*tokenEntry, len(sessionEntry.live))
	copy(liveEntries, sessionEntry.live)
	revoked := 0
	for _, entry := range liveEntries {
		if entry.state == TokenLive {
			c.terminalizeLocked(entry, TokenRevoked)
			revoked++
		}
	}
	if revoked > 0 {
		c.touchSessionLocked(sessionEntry)
	}
	return revoked, nil
}

// DropSession removes one session and all of its retained token shells when
// the session has no live token and reports how many shells were freed. A
// session that still holds a live token is rejected with ErrSessionLive; an
// unknown session with ErrSessionUnknown.
func (c *TokenCache) DropSession(session string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	sessionEntry := c.sessions[session]
	if sessionEntry == nil {
		return 0, ErrSessionUnknown
	}
	if sessionEntry.stamp.Live != 0 || len(sessionEntry.live) != 0 {
		return 0, ErrSessionLive
	}

	freed := len(sessionEntry.tokens)
	for _, entry := range sessionEntry.tokens {
		if entry.sweepIdx >= 0 {
			heap.Remove(&c.sweep, entry.sweepIdx)
		}
		if entry.expIdx >= 0 {
			heap.Remove(&c.expiry, entry.expIdx)
		}
		if entry.liveIdx >= 0 {
			heap.Remove(&c.live, entry.liveIdx)
		}
		delete(c.tokens, entry.grant.Token)
		entry.session = nil
	}
	delete(c.sessions, session)
	return freed, nil
}

// SessionTokens lists the retained tokens of one session newest first,
// including terminal shells and reporting the state at the supplied instant. A
// limit below one returns an empty list; an unknown session is rejected with
// ErrSessionUnknown.
func (c *TokenCache) SessionTokens(session string, limit int, at int64) ([]TokenStatus, error) {
	if limit < 1 {
		return []TokenStatus{}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	c.advanceExpiryLocked(at)
	sessionEntry := c.sessions[session]
	if sessionEntry == nil {
		return nil, ErrSessionUnknown
	}

	entries := make([]*tokenEntry, len(sessionEntry.tokens))
	copy(entries, sessionEntry.tokens)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].grant.Sequence > entries[j].grant.Sequence
	})
	if limit < len(entries) {
		entries = entries[:limit]
	}
	statuses := make([]TokenStatus, 0, len(entries))
	for _, entry := range entries {
		statuses = append(statuses, c.statusLocked(entry))
	}
	return statuses, nil
}

// SessionReport returns the retained-token counters of one session. An unknown
// session is rejected with ErrSessionUnknown.
func (c *TokenCache) SessionReport(session string) (SessionStamp, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sessionEntry := c.sessions[session]
	if sessionEntry == nil {
		return SessionStamp{}, ErrSessionUnknown
	}
	return sessionEntry.stamp, nil
}

// RecentSessions lists session stamps newest activity first. A limit below one
// returns an empty list.
func (c *TokenCache) RecentSessions(limit int) ([]SessionStamp, error) {
	if limit < 1 {
		return []SessionStamp{}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	type recentSession struct {
		stamp      SessionStamp
		lastActive uint64
	}
	recent := make([]recentSession, 0, len(c.sessions))
	for _, sessionEntry := range c.sessions {
		recent = append(recent, recentSession{
			stamp:      sessionEntry.stamp,
			lastActive: sessionEntry.lastActive,
		})
	}
	sort.Slice(recent, func(i, j int) bool {
		if recent[i].lastActive != recent[j].lastActive {
			return recent[i].lastActive > recent[j].lastActive
		}
		return recent[i].stamp.Session < recent[j].stamp.Session
	})
	if limit > len(recent) {
		limit = len(recent)
	}
	stamps := make([]SessionStamp, 0, limit)
	for i := 0; i < limit; i++ {
		stamps = append(stamps, recent[i].stamp)
	}
	return stamps, nil
}

// SessionCount returns the number of known sessions, including sessions that
// only retain terminal token shells.
func (c *TokenCache) SessionCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sessions)
}

// LiveCount returns the number of redeemable tokens.
func (c *TokenCache) LiveCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats.Live
}

// RetainedCount returns the number of token shells still recorded, including
// spent, revoked, expired and evicted shells that Sweep has not freed.
func (c *TokenCache) RetainedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.tokens)
}

// Capacity returns the effective cache-wide live ceiling.
func (c *TokenCache) Capacity() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.MaxTokens
}

// Sequence returns the issue sequence of the most recently issued token, zero
// when no token was ever issued.
func (c *TokenCache) Sequence() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sequence
}

// Sweep frees up to SweepBatch terminal token shells oldest first. Only spent,
// revoked, expired and evicted shells are freed; live tokens and session
// entries are kept even when a session becomes empty. The completed call
// reports the freed shells, the remaining terminal shells and the live count.
func (c *TokenCache) Sweep() (SweepResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	freed := 0
	for freed < c.cfg.SweepBatch && c.sweep.Len() > 0 {
		entry := heap.Pop(&c.sweep).(*tokenEntry)
		c.releaseShellLocked(entry)
		c.stats.Swept++
		freed++
	}
	return SweepResult{
		Freed:     freed,
		Remaining: c.sweep.Len(),
		Live:      c.stats.Live,
	}, nil
}

// Stats returns the counters and current gauges of the cache.
func (c *TokenCache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.Sessions = len(c.sessions)
	stats.Capacity = c.cfg.MaxTokens
	stats.Sequence = c.sequence
	return stats
}

// Verify checks that the token store, the retention order, the session index
// and the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (c *TokenCache) Verify() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.sequence != c.stats.Issued {
		return ErrInconsistent
	}

	liveTotal := 0
	for token, entry := range c.tokens {
		if entry == nil || entry.grant.Token != token {
			return ErrInconsistent
		}
		if !validTokenFormat(token) {
			return ErrInconsistent
		}
		if entry.session == nil {
			return ErrInconsistent
		}
		sessionEntry := c.sessions[entry.grant.Session]
		if sessionEntry == nil || sessionEntry != entry.session || sessionEntry.stamp.Session != entry.grant.Session {
			return ErrInconsistent
		}
		switch entry.state {
		case TokenLive:
			liveTotal++
		case TokenSpent, TokenRevoked, TokenExpired, TokenEvicted:
		default:
			return ErrInconsistent
		}
	}
	if c.stats.Live != liveTotal {
		return ErrInconsistent
	}

	for name, sessionEntry := range c.sessions {
		if sessionEntry == nil || sessionEntry.stamp.Session != name {
			return ErrInconsistent
		}
		var issued, live, spent, revoked, expired, evicted int
		seen := make(map[*tokenEntry]struct{}, len(sessionEntry.tokens))
		for i, entry := range sessionEntry.tokens {
			if entry == nil || entry.session != sessionEntry || entry.tokenIdx != i {
				return ErrInconsistent
			}
			if _, duplicate := seen[entry]; duplicate {
				return ErrInconsistent
			}
			seen[entry] = struct{}{}
			issued++
			switch entry.state {
			case TokenLive:
				live++
			case TokenSpent:
				spent++
			case TokenRevoked:
				revoked++
			case TokenExpired:
				expired++
			case TokenEvicted:
				evicted++
			default:
				return ErrInconsistent
			}
		}
		want := SessionStamp{
			Session: name,
			Issued:  issued,
			Live:    live,
			Spent:   spent,
			Revoked: revoked,
			Expired: expired,
			Evicted: evicted,
		}
		if sessionEntry.stamp != want {
			return ErrInconsistent
		}
		if len(sessionEntry.live) != live {
			return ErrInconsistent
		}
		for i, entry := range sessionEntry.live {
			if entry.state != TokenLive {
				return ErrInconsistent
			}
			if i > 0 && sessionEntry.live[i-1].grant.Sequence >= entry.grant.Sequence {
				return ErrInconsistent
			}
		}
	}

	if c.expiry.Len() != liveTotal || c.live.Len() != liveTotal {
		return ErrInconsistent
	}
	terminalTotal := len(c.tokens) - liveTotal
	if c.sweep.Len() != terminalTotal {
		return ErrInconsistent
	}
	if err := checkTokenHeap(&c.expiry, func(entry *tokenEntry) int { return entry.expIdx }, true); err != nil {
		return err
	}
	if err := checkTokenHeap(&c.live, func(entry *tokenEntry) int { return entry.liveIdx }, true); err != nil {
		return err
	}
	if err := checkTokenHeap(&c.sweep, func(entry *tokenEntry) int { return entry.sweepIdx }, false); err != nil {
		return err
	}
	return nil
}

func checkTokenHeap(h *tokenHeap, indexOf func(*tokenEntry) int, liveOnly bool) error {
	for i, entry := range h.items {
		if entry == nil || indexOf(entry) != i {
			return ErrInconsistent
		}
		if liveOnly && entry.state != TokenLive {
			return ErrInconsistent
		}
		if !liveOnly && entry.state == TokenLive {
			return ErrInconsistent
		}
		if i > 0 {
			parent := (i - 1) / 2
			if h.Less(i, parent) {
				return ErrInconsistent
			}
		}
	}
	return nil
}

// Snapshot returns one opaque, self-contained image of the cache: the
// effective configuration, the issue sequence, every retained token shell,
// every session with its counters and the counters of the cache. A cache
// restored from the image answers every check and continues every issue and
// redemption exactly like the source cache.
func (c *TokenCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := c.stats
	stats.Sessions = len(c.sessions)
	stats.Capacity = c.cfg.MaxTokens
	stats.Sequence = c.sequence
	image := snapshotImage{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Config:   c.cfg,
		Sequence: c.sequence,
		Activity: c.activity,
		Stats:    stats,
		Sessions: make([]snapshotSession, 0, len(c.sessions)),
		Tokens:   make([]snapshotToken, 0, len(c.tokens)),
	}

	sessionNames := make([]string, 0, len(c.sessions))
	for name := range c.sessions {
		sessionNames = append(sessionNames, name)
	}
	sort.Strings(sessionNames)
	for _, name := range sessionNames {
		sessionEntry := c.sessions[name]
		image.Sessions = append(image.Sessions, snapshotSession{
			Stamp:      sessionEntry.stamp,
			LastActive: sessionEntry.lastActive,
		})
	}

	entries := make([]*tokenEntry, 0, len(c.tokens))
	for _, entry := range c.tokens {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].grant.Sequence < entries[j].grant.Sequence
	})
	for _, entry := range entries {
		grant := entry.grant
		image.Tokens = append(image.Tokens, snapshotToken{
			Token:     grant.Token,
			Session:   grant.Session,
			Sequence:  grant.Sequence,
			IssuedAt:  grant.IssuedAt,
			ExpiresAt: grant.ExpiresAt,
			Evicted:   grant.Evicted,
			State:     entry.state,
		})
	}

	data, err := json.Marshal(&image)
	if err != nil {
		return nil, fmt.Errorf("csrf token cache: encode snapshot: %w", err)
	}
	return data, nil
}

// Restore validates a snapshot in full and only then replaces the cache state.
// A nil, truncated, corrupted or internally inconsistent image is rejected
// with ErrBadSnapshot and leaves the cache unchanged.
func (c *TokenCache) Restore(data []byte) error {
	image, err := decodeSnapshotImage(data)
	if err != nil {
		return ErrBadSnapshot
	}
	restored, err := buildRestoredCache(image)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = restored.cfg
	c.sequence = restored.sequence
	c.activity = restored.activity
	c.tokens = restored.tokens
	c.sessions = restored.sessions
	c.expiry = restored.expiry
	c.live = restored.live
	c.sweep = restored.sweep
	c.stats = restored.stats
	c.stats.Restores++
	return nil
}

type snapshotImage struct {
	Magic    string            `json:"magic"`
	Version  int               `json:"version"`
	Config   Config            `json:"config"`
	Sequence uint64            `json:"sequence"`
	Activity uint64            `json:"activity"`
	Stats    Stats             `json:"stats"`
	Sessions []snapshotSession `json:"sessions"`
	Tokens   []snapshotToken   `json:"tokens"`
}

type snapshotSession struct {
	Stamp      SessionStamp `json:"stamp"`
	LastActive uint64       `json:"last_active"`
}

type snapshotToken struct {
	Token     string     `json:"token"`
	Session   string     `json:"session"`
	Sequence  uint64     `json:"sequence"`
	IssuedAt  int64      `json:"issued_at"`
	ExpiresAt int64      `json:"expires_at"`
	Evicted   int        `json:"evicted"`
	State     TokenState `json:"state"`
}

func decodeSnapshotImage(data []byte) (*snapshotImage, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}
	var image snapshotImage
	if err := json.Unmarshal(data, &image); err != nil {
		return nil, err
	}
	if image.Magic != snapshotMagic || image.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	return &image, nil
}

func buildRestoredCache(image *snapshotImage) (*TokenCache, error) {
	if err := validateCacheConfig(image.Config); err != nil {
		return nil, err
	}
	if image.Sequence != image.Stats.Issued {
		return nil, ErrInconsistent
	}

	restored := NewTokenCache(image.Config)
	restored.sequence = image.Sequence
	restored.activity = image.Activity
	restored.stats = image.Stats

	sessions := make(map[string]*sessionEntry, len(image.Sessions))
	for _, record := range image.Sessions {
		name := record.Stamp.Session
		if !validSessionID(name) {
			return nil, ErrInconsistent
		}
		if _, exists := sessions[name]; exists {
			return nil, ErrInconsistent
		}
		sessionEntry := &sessionEntry{
			stamp:      record.Stamp,
			tokens:     make([]*tokenEntry, 0),
			live:       make([]*tokenEntry, 0),
			lastActive: record.LastActive,
		}
		sessions[name] = sessionEntry
		restored.sessions[name] = sessionEntry
	}

	tokenStore := make(map[string]*tokenEntry, len(image.Tokens))
	sequences := make(map[uint64]struct{}, len(image.Tokens))
	entries := make([]*tokenEntry, 0, len(image.Tokens))
	liveTotal := 0

	for _, record := range image.Tokens {
		if !validTokenFormat(record.Token) || !validSessionID(record.Session) {
			return nil, ErrInconsistent
		}
		sessionEntry := sessions[record.Session]
		if sessionEntry == nil {
			return nil, ErrInconsistent
		}
		if _, exists := tokenStore[record.Token]; exists {
			return nil, ErrInconsistent
		}
		if record.Sequence == 0 {
			return nil, ErrInconsistent
		}
		if _, exists := sequences[record.Sequence]; exists {
			return nil, ErrInconsistent
		}
		if record.State < TokenLive || record.State > TokenEvicted {
			return nil, ErrInconsistent
		}
		lifetime := record.ExpiresAt - record.IssuedAt
		if lifetime < MinTokenTTL || lifetime > MaxTokenTTL {
			return nil, ErrInconsistent
		}
		if record.Evicted < 0 {
			return nil, ErrInconsistent
		}

		grant := TokenGrant{
			Token:     record.Token,
			Session:   record.Session,
			Sequence:  record.Sequence,
			IssuedAt:  record.IssuedAt,
			ExpiresAt: record.ExpiresAt,
			Evicted:   record.Evicted,
		}
		entry := &tokenEntry{
			grant:    grant,
			state:    record.State,
			session:  sessionEntry,
			expIdx:   -1,
			liveIdx:  -1,
			sweepIdx: -1,
			tokenIdx: len(sessionEntry.tokens),
		}
		sessionEntry.tokens = append(sessionEntry.tokens, entry)
		if record.State == TokenLive {
			sessionEntry.live = append(sessionEntry.live, entry)
			liveTotal++
		}
		tokenStore[record.Token] = entry
		restored.tokens[record.Token] = entry
		sequences[record.Sequence] = struct{}{}
		entries = append(entries, entry)
	}

	for name, sessionEntry := range sessions {
		var issued, live, spent, revoked, expired, evicted int
		for _, entry := range sessionEntry.tokens {
			issued++
			switch entry.state {
			case TokenLive:
				live++
			case TokenSpent:
				spent++
			case TokenRevoked:
				revoked++
			case TokenExpired:
				expired++
			case TokenEvicted:
				evicted++
			}
		}
		want := SessionStamp{
			Session: name,
			Issued:  issued,
			Live:    live,
			Spent:   spent,
			Revoked: revoked,
			Expired: expired,
			Evicted: evicted,
		}
		if sessionEntry.stamp != want {
			return nil, ErrInconsistent
		}
	}

	if image.Stats.Live != liveTotal ||
		image.Stats.Sessions != len(sessions) ||
		image.Stats.Capacity != image.Config.MaxTokens ||
		image.Stats.Sequence != image.Sequence {
		return nil, ErrInconsistent
	}

	restored.stats.Live = liveTotal
	restored.stats.Sessions = len(sessions)
	restored.stats.Capacity = image.Config.MaxTokens
	restored.stats.Sequence = image.Sequence

	for _, entry := range entries {
		if entry.state == TokenLive {
			heap.Push(&restored.expiry, entry)
			heap.Push(&restored.live, entry)
		} else {
			heap.Push(&restored.sweep, entry)
		}
	}
	if err := restored.Verify(); err != nil {
		return nil, err
	}
	return restored, nil
}

func (c *TokenCache) issueLocked(session string, at int64) (TokenGrant, error) {
	c.advanceExpiryLocked(at)

	sessionEntry := c.sessions[session]
	if sessionEntry == nil {
		sessionEntry = newSessionEntry(session)
		c.sessions[session] = sessionEntry
	}

	evicted := 0
	for sessionEntry.stamp.Live >= c.cfg.MaxPerSession {
		oldest := sessionEntry.live[0]
		c.terminalizeLocked(oldest, TokenEvicted)
		evicted++
	}
	for c.stats.Live >= c.cfg.MaxTokens {
		oldest := c.live.items[0]
		c.terminalizeLocked(oldest, TokenEvicted)
		evicted++
	}

	token, err := generateTokenLocked(c.tokens)
	if err != nil {
		return TokenGrant{}, err
	}

	c.sequence++
	grant := TokenGrant{
		Token:     token,
		Session:   session,
		Sequence:  c.sequence,
		IssuedAt:  at,
		ExpiresAt: at + c.cfg.TokenTTL,
		Evicted:   evicted,
	}
	entry := &tokenEntry{
		grant:    grant,
		state:    TokenLive,
		session:  sessionEntry,
		expIdx:   -1,
		liveIdx:  -1,
		sweepIdx: -1,
		tokenIdx: len(sessionEntry.tokens),
	}
	c.tokens[token] = entry
	sessionEntry.tokens = append(sessionEntry.tokens, entry)
	sessionEntry.live = append(sessionEntry.live, entry)
	sessionEntry.stamp.Issued++
	sessionEntry.stamp.Live++
	c.stats.Issued++
	c.stats.Live++
	c.touchSessionLocked(sessionEntry)

	heap.Push(&c.expiry, entry)
	heap.Push(&c.live, entry)
	return grant, nil
}

func generateTokenLocked(tokenStore map[string]*tokenEntry) (string, error) {
	var randomBytes [16]byte
	var encoded [TokenLength]byte
	for attempt := 0; attempt < 4; attempt++ {
		if _, err := rand.Read(randomBytes[:]); err != nil {
			return "", fmt.Errorf("csrf token cache: generate token: %w", err)
		}
		hex.Encode(encoded[:], randomBytes[:])
		token := string(encoded[:])
		if _, exists := tokenStore[token]; !exists {
			return token, nil
		}
	}
	return "", errors.New("csrf token cache: unable to generate unique token")
}

func (c *TokenCache) terminalizeLocked(entry *tokenEntry, state TokenState) {
	if entry.state != TokenLive {
		return
	}
	entry.state = state
	sessionEntry := entry.session

	sessionEntry.stamp.Live--
	c.stats.Live--
	switch state {
	case TokenSpent:
		sessionEntry.stamp.Spent++
		c.stats.Redeemed++
	case TokenRevoked:
		sessionEntry.stamp.Revoked++
		c.stats.Revoked++
	case TokenExpired:
		sessionEntry.stamp.Expired++
		c.stats.Expired++
	case TokenEvicted:
		sessionEntry.stamp.Evicted++
		c.stats.Evicted++
	}

	removeSessionLiveLocked(sessionEntry, entry)
	if entry.expIdx >= 0 {
		heap.Remove(&c.expiry, entry.expIdx)
	}
	if entry.liveIdx >= 0 {
		heap.Remove(&c.live, entry.liveIdx)
	}
	heap.Push(&c.sweep, entry)
}

func removeSessionLiveLocked(sessionEntry *sessionEntry, target *tokenEntry) {
	for i, entry := range sessionEntry.live {
		if entry != target {
			continue
		}
		copy(sessionEntry.live[i:], sessionEntry.live[i+1:])
		last := len(sessionEntry.live) - 1
		sessionEntry.live[last] = nil
		sessionEntry.live = sessionEntry.live[:last]
		return
	}
}

func (c *TokenCache) releaseShellLocked(entry *tokenEntry) {
	sessionEntry := entry.session
	delete(c.tokens, entry.grant.Token)
	removeSessionTokenLocked(sessionEntry, entry)

	sessionEntry.stamp.Issued--
	switch entry.state {
	case TokenSpent:
		sessionEntry.stamp.Spent--
	case TokenRevoked:
		sessionEntry.stamp.Revoked--
	case TokenExpired:
		sessionEntry.stamp.Expired--
	case TokenEvicted:
		sessionEntry.stamp.Evicted--
	}
	entry.session = nil
}

func removeSessionTokenLocked(sessionEntry *sessionEntry, target *tokenEntry) {
	index := target.tokenIdx
	last := len(sessionEntry.tokens) - 1
	if index < 0 || index > last || sessionEntry.tokens[index] != target {
		return
	}
	if index != last {
		moved := sessionEntry.tokens[last]
		sessionEntry.tokens[index] = moved
		moved.tokenIdx = index
	}
	sessionEntry.tokens[last] = nil
	sessionEntry.tokens = sessionEntry.tokens[:last]
	target.tokenIdx = -1
}

func (c *TokenCache) advanceExpiryLocked(at int64) int {
	expired := 0
	for c.expiry.Len() > 0 {
		entry := c.expiry.items[0]
		if entry.grant.ExpiresAt > at {
			break
		}
		c.terminalizeLocked(entry, TokenExpired)
		expired++
	}
	return expired
}

func (c *TokenCache) statusLocked(entry *tokenEntry) TokenStatus {
	return TokenStatus{
		Token:     entry.grant.Token,
		Session:   entry.grant.Session,
		State:     entry.state,
		Sequence:  entry.grant.Sequence,
		IssuedAt:  entry.grant.IssuedAt,
		ExpiresAt: entry.grant.ExpiresAt,
	}
}

func (c *TokenCache) touchSessionLocked(sessionEntry *sessionEntry) {
	c.activity++
	sessionEntry.lastActive = c.activity
}

func validSessionID(session string) bool {
	if len(session) == 0 || len(session) > MaxSessionIDBytes {
		return false
	}
	for _, r := range session {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func newSessionEntry(session string) *sessionEntry {
	return &sessionEntry{
		stamp:  SessionStamp{Session: session},
		tokens: make([]*tokenEntry, 0),
		live:   make([]*tokenEntry, 0),
	}
}

func validTokenFormat(token string) bool {
	if len(token) != TokenLength {
		return false
	}
	for i := 0; i < TokenLength; i++ {
		character := token[i]
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return false
		}
	}
	return true
}

// normalizeCacheConfig clips a configuration into the documented bounds.
func normalizeCacheConfig(cfg Config) Config {
	if cfg.TokenTTL <= 0 {
		cfg.TokenTTL = DefaultTokenTTL
	}
	if cfg.TokenTTL > MaxTokenTTL {
		cfg.TokenTTL = MaxTokenTTL
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = DefaultMaxTokens
	}
	if cfg.MaxTokens > MaxTotalTokens {
		cfg.MaxTokens = MaxTotalTokens
	}
	if cfg.MaxPerSession <= 0 {
		cfg.MaxPerSession = DefaultMaxPerSession
	}
	if cfg.MaxPerSession > MaxPerSessionTokens {
		cfg.MaxPerSession = MaxPerSessionTokens
	}
	if cfg.MaxPerSession > cfg.MaxTokens {
		cfg.MaxPerSession = cfg.MaxTokens
	}
	if cfg.SweepBatch <= 0 {
		cfg.SweepBatch = DefaultSweepBatch
	}
	if cfg.SweepBatch > MaxSweepBatch {
		cfg.SweepBatch = MaxSweepBatch
	}
	return cfg
}

// validateConfigBounds reports whether each configuration field is inside its
// independent hard bound. Cross-field relationships are checked by callers in
// the required operation-specific order.
func validateConfigBounds(cfg Config) error {
	if cfg.TokenTTL < MinTokenTTL || cfg.TokenTTL > MaxTokenTTL {
		return ErrBadConfig
	}
	if cfg.MaxTokens < 1 || cfg.MaxTokens > MaxTotalTokens {
		return ErrBadConfig
	}
	if cfg.MaxPerSession < 1 || cfg.MaxPerSession > MaxPerSessionTokens {
		return ErrBadConfig
	}
	if cfg.SweepBatch < 1 || cfg.SweepBatch > MaxSweepBatch {
		return ErrBadConfig
	}
	return nil
}

// validateCacheConfig reports whether a configuration is inside the hard
// bounds, including the per-session ceiling never exceeding the cache-wide
// ceiling.
func validateCacheConfig(cfg Config) error {
	if err := validateConfigBounds(cfg); err != nil {
		return err
	}
	if cfg.MaxPerSession > cfg.MaxTokens {
		return ErrBadConfig
	}
	return nil
}
