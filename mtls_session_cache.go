package task

import (
	"bytes"
	"container/heap"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"unicode"
)

// errNotImplemented is returned by every operation whose behaviour is
// described by its comment but is not supplied yet. Pure getters return the
// current field instead of this error.
var errNotImplemented = errors.New("not implemented")

// Errors reported while admitting, resuming, renewing and revoking sessions,
// rotating credential epochs, sweeping retired state and restoring a snapshot.
var (
	ErrInvalidSessionID   = errors.New("mtls session cache: invalid session id")
	ErrInvalidIdentity    = errors.New("mtls session cache: invalid identity")
	ErrSessionExists      = errors.New("mtls session cache: session already open")
	ErrSessionUnknown     = errors.New("mtls session cache: session not found")
	ErrSessionUsed        = errors.New("mtls session cache: session already resumed")
	ErrSessionExpired     = errors.New("mtls session cache: session expired")
	ErrSessionStale       = errors.New("mtls session cache: session bound to retired credentials")
	ErrEpochUnknown       = errors.New("mtls session cache: unknown credential epoch")
	ErrEpochCurrent       = errors.New("mtls session cache: credential epoch is current")
	ErrCapacityBelowUsage = errors.New("mtls session cache: capacity below live sessions")
	ErrBadConfig          = errors.New("mtls session cache: invalid configuration")
	ErrBadSnapshot        = errors.New("mtls session cache: malformed snapshot")
	ErrInconsistent       = errors.New("mtls session cache: internal accounting inconsistent")
)

// Accepted session id and identity bounds, plus the hard limits of one cache.
const (
	MinSessionIDLength = 16
	MaxSessionIDLength = 64
	MinIdentityLength  = 1
	MaxIdentityLength  = 128

	DefaultCapacity     = 50000
	MaxSessions         = 1000000
	DefaultIdleWindow   = 300
	MaxIdleWindow       = 86400
	DefaultRetainEpochs = 4
	MinRetainEpochs     = 1
	MaxRetainEpochs     = 64
	DefaultSweepBatch   = 4096
	MaxSweepBatch       = 65536
)

// Config bounds one mutual-TLS session cache. Capacity is the hard ceiling on
// live sessions; admitting a session while the cache is full frees the least
// recently admitted session first. IdleWindow is the number of logical ticks a
// session may stay unused before it is considered expired; a session expires
// when its last use plus IdleWindow is at or before the supplied now. RetainEpochs
// is the number of retired credential-epoch shells kept for reporting before a
// sweep drops them. SweepBatch bounds how many entries one sweep frees. A zero
// value is replaced by the documented default; the constructor clips a value
// outside the hard bounds, while Configure rejects it.
type Config struct {
	Capacity     int
	IdleWindow   int64
	RetainEpochs int
	SweepBatch   int
}

// Session is the public view of one session. Sequence is the cache-wide
// admission order starting at one; Epoch is the credential epoch the session
// was negotiated under. Used reports whether the session has already been
// consumed by a successful resume. IssuedAt and LastSeen are logical ticks.
type Session struct {
	ID       string
	Identity string
	Epoch    uint64
	Sequence uint64
	Used     bool
	IssuedAt int64
	LastSeen int64
}

// SessionRequest is one admission request for a batch. Now is the logical tick
// used for expiry checks and as the initial issue and last-seen time.
type SessionRequest struct {
	ID       string
	Identity string
	Now      int64
}

// OpenBatchResult summarizes one batch admission. Applied is the number of
// sessions admitted, Evicted is the number of live sessions freed to make room
// and Epoch is the current credential epoch after the batch.
type OpenBatchResult struct {
	Applied int
	Evicted int
	Epoch   uint64
}

// EpochStamp describes one credential epoch. Sessions is the number of live
// sessions bound to the epoch, Stale is how many of them can no longer be
// resumed because a newer epoch is current, Retired reports whether the epoch
// was retired explicitly and Current reports whether it is the current epoch.
type EpochStamp struct {
	Epoch    uint64
	Sessions int
	Stale    int
	Retired  bool
	Current  bool
}

// IdentityStamp is the aggregate view of one client identity across its live
// sessions. FirstSeq and LastSeq bound the admission sequences of those
// sessions and are zero when the identity has no live session.
type IdentityStamp struct {
	Sessions int
	Used     int
	Stale    int
	FirstSeq uint64
	LastSeq  uint64
}

// SweepResult summarizes one sweep. Expired is the number of sessions freed
// because their idle window elapsed, Freed is the total number of sessions
// removed, DroppedEpochs is the number of retired epoch shells dropped,
// Remaining is the number of expired sessions left for a later sweep, and Live
// and Epoch describe the cache afterwards.
type SweepResult struct {
	Expired       int
	Freed         int
	DroppedEpochs int
	Remaining     int
	Live          int
	Epoch         uint64
}

// Stats is a point-in-time counter and gauge view of one cache. Lookups counts
// the session-table lookups performed by structurally valid Open, Resume, Peek
// and Renew calls.
type Stats struct {
	Opened    uint64
	Exists    uint64
	Resumed   uint64
	Reused    uint64
	Stale     uint64
	Expired   uint64
	Revoked   uint64
	Rotated   uint64
	Evicted   uint64
	Retired   uint64
	Invalid   uint64
	Sweeps    uint64
	Restores  uint64
	Lookups   uint64
	Live      int
	StaleLive int
	Capacity  int
	Epochs    int
	Epoch     uint64
}

const (
	sessionStateUnused uint32 = iota
	sessionStateUsed
	sessionStateRemoved
)

// cacheEntry is one live session. The entry stays in the table after the
// session is consumed and while its credential epoch is stale; only expiry,
// revocation, retirement, eviction or a sweep remove it. The mutex is per
// session so concurrent resumes of distinct sessions do not serialize.
type cacheEntry struct {
	mu       sync.Mutex
	state    atomic.Uint32
	session  Session
	lastSeen atomic.Int64
	bucket   *identityBucket
	prev     *cacheEntry
	next     *cacheEntry
}

// identityBucket is the aggregate index for one identity. All fields except
// used are protected by MTLSSessionCache.stateMu. used is atomic because a
// successful resume only takes the cache read lock.
type identityBucket struct {
	sessions int
	used     atomic.Int64
	stale    int
	firstSeq uint64
	lastSeq  uint64
	ids      map[string]*cacheEntry
}

// epochBucket is one tracked credential epoch. A retired bucket keeps only its
// stamp until a sweep drops it.
type epochBucket struct {
	epoch    uint64
	sessions int
	stale    int
	retired  bool
	current  bool
}

// expiryItem is a lazily validated expiry index entry. Renewing or consuming a
// session does not rewrite the heap; a popped stale item is re-enqueued with
// the current last-seen value.
type expiryItem struct {
	entry    *cacheEntry
	sequence uint64
	lastSeen int64
	deadline int64
}

type expiryQueue []expiryItem

func (q expiryQueue) Len() int { return len(q) }
func (q expiryQueue) Less(i, j int) bool {
	if q[i].deadline != q[j].deadline {
		return q[i].deadline < q[j].deadline
	}
	if q[i].sequence != q[j].sequence {
		return q[i].sequence < q[j].sequence
	}
	return q[i].entry.session.ID < q[j].entry.session.ID
}
func (q expiryQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *expiryQueue) Push(x any)   { *q = append(*q, x.(expiryItem)) }
func (q *expiryQueue) Pop() any {
	old := *q
	n := len(old)
	item := old[n-1]
	old[n-1] = expiryItem{}
	*q = old[:n-1]
	return item
}

// cacheStats separates mutable counters from the public point-in-time Stats
// snapshot. Every counter is atomic because successful resumes hold only the
// cache read lock.
type cacheStats struct {
	opened   atomic.Uint64
	exists   atomic.Uint64
	resumed  atomic.Uint64
	reused   atomic.Uint64
	stale    atomic.Uint64
	expired  atomic.Uint64
	revoked  atomic.Uint64
	rotated  atomic.Uint64
	evicted  atomic.Uint64
	retired  atomic.Uint64
	invalid  atomic.Uint64
	sweeps   atomic.Uint64
	restores atomic.Uint64
	lookups  atomic.Uint64
}

// MTLSSessionCache owns the live session table and the credential-epoch index
// over that table. Sessions are admitted under the current epoch, consumed at
// most once, expire by idle window and are evicted by capacity. Rotating opens
// a new epoch and makes every earlier session stale without removing it, so the
// table, the epoch index, the admission sequence and the capacity budget are
// all shared by the session and rotation subsystems.
type MTLSSessionCache struct {
	stateMu sync.RWMutex

	cfg        Config
	epoch      uint64
	sequence   uint64
	sessions   map[string]*cacheEntry
	epochs     []*epochBucket
	epochByID  map[uint64]*epochBucket
	identities map[string]*identityBucket

	admitHead *cacheEntry
	admitTail *cacheEntry

	expiryMu sync.Mutex
	expiry   expiryQueue

	live      int
	staleLive int
	stats     cacheStats
}

// NewMTLSSessionCache returns a ready cache. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewMTLSSessionCache(cfg Config) *MTLSSessionCache {
	cfg = normalizeCacheConfig(cfg)
	first := &epochBucket{epoch: 1, current: true}
	return &MTLSSessionCache{
		cfg:        cfg,
		epoch:      1,
		sessions:   make(map[string]*cacheEntry),
		epochs:     []*epochBucket{first},
		epochByID:  map[uint64]*epochBucket{1: first},
		identities: make(map[string]*identityBucket),
		expiry:     make(expiryQueue, 0),
	}
}

// Config returns the effective configuration of the cache.
func (c *MTLSSessionCache) Config() Config {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard bounds
// with ErrBadConfig. A capacity below the current live session count is rejected
// with ErrCapacityBelowUsage. On success the live sessions, the current epoch,
// the admission sequence and the counters are kept.
func (c *MTLSSessionCache) Configure(cfg Config) error {
	if err := validateCacheConfig(cfg); err != nil {
		return err
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if cfg.Capacity < c.live {
		return ErrCapacityBelowUsage
	}
	oldIdle := c.cfg.IdleWindow
	c.cfg = cfg
	if oldIdle != cfg.IdleWindow {
		c.expiryMu.Lock()
		c.rebuildExpiryLocked()
		c.expiryMu.Unlock()
	}
	return nil
}

// Open validates the session id and identity and admits one newly negotiated
// session under the current credential epoch. A session id is 16 to 64
// lowercase hexadecimal characters; an identity is 1 to 128 bytes and must not
// contain control characters. A structurally valid id that is already live is
// rejected with ErrSessionExists before any state changes. Admission assigns
// the next cache-wide sequence starting at one, records now as both IssuedAt
// and LastSeen, marks the session unused and binds it to the current epoch.
// Before the new session is inserted, sessions whose LastSeen plus IdleWindow
// is at or before now are expired and freed, and while the live count is at
// Capacity the least recently admitted session is freed first, ties broken by
// sequence. A valid admission performs exactly one session-table lookup for the
// id uniqueness check.
func (c *MTLSSessionCache) Open(id, identity string, now int64) (Session, error) {
	if !validSessionID(id) {
		c.stats.invalid.Add(1)
		return Session{}, ErrInvalidSessionID
	}
	if !validIdentity(identity) {
		c.stats.invalid.Add(1)
		return Session{}, ErrInvalidIdentity
	}

	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	c.stats.lookups.Add(1)
	if _, ok := c.sessions[id]; ok {
		c.stats.exists.Add(1)
		return Session{}, ErrSessionExists
	}

	c.expireAllLocked(now)
	if err := c.makeRoomLocked(); err != nil {
		return Session{}, err
	}
	return c.openLocked(id, identity, now)
}

// OpenBatch validates the whole batch before admitting anything. A malformed
// request, a duplicate id inside the batch, or an id that is already live
// rejects the entire batch with the corresponding error and leaves the cache
// unchanged. Otherwise the requests are admitted in order with the same expiry,
// capacity and sequence rules as Open. The result reports the number of
// sessions admitted, the number of live sessions evicted to make room and the
// current epoch.
func (c *MTLSSessionCache) OpenBatch(requests []SessionRequest) (OpenBatchResult, error) {
	seen := make(map[string]struct{}, len(requests))
	for _, request := range requests {
		if !validSessionID(request.ID) {
			c.stats.invalid.Add(1)
			return OpenBatchResult{}, ErrInvalidSessionID
		}
		if !validIdentity(request.Identity) {
			c.stats.invalid.Add(1)
			return OpenBatchResult{}, ErrInvalidIdentity
		}
		if _, ok := seen[request.ID]; ok {
			return OpenBatchResult{}, ErrSessionExists
		}
		seen[request.ID] = struct{}{}
	}

	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	for _, request := range requests {
		if _, ok := c.sessions[request.ID]; ok {
			return OpenBatchResult{}, ErrSessionExists
		}
	}
	if c.sequence > math.MaxUint64-uint64(len(requests)) {
		return OpenBatchResult{}, ErrInconsistent
	}

	c.stats.lookups.Add(uint64(len(requests)))
	result := OpenBatchResult{Applied: 0, Epoch: c.epoch}
	for _, request := range requests {
		c.expireAllLocked(request.Now)
		before := c.live
		if err := c.makeRoomLocked(); err != nil {
			return OpenBatchResult{}, err
		}
		if before-c.live > 0 {
			result.Evicted += before - c.live
		}
		if _, err := c.openLocked(request.ID, request.Identity, request.Now); err != nil {
			return OpenBatchResult{}, err
		}
		result.Applied++
	}
	result.Epoch = c.epoch
	return result, nil
}

// Resume consumes one live session exactly once. It validates the id first and
// then performs exactly one session-table lookup. An unknown id is rejected
// with ErrSessionUnknown. A session bound to an epoch other than the current
// one is rejected with ErrSessionStale. A session whose LastSeen plus IdleWindow
// is at or before now is expired, is freed, and is rejected with
// ErrSessionExpired. A session that was already consumed is rejected with
// ErrSessionUsed. On success the session is marked used, LastSeen is set to now
// and the returned Session has Used true. Concurrent calls for the same id must
// produce exactly one success; every other caller must observe ErrSessionUsed.
func (c *MTLSSessionCache) Resume(id string, now int64) (Session, error) {
	if !validSessionID(id) {
		c.stats.invalid.Add(1)
		return Session{}, ErrInvalidSessionID
	}

	c.stateMu.RLock()
	c.stats.lookups.Add(1)
	entry, ok := c.sessions[id]
	if !ok {
		c.stateMu.RUnlock()
		return Session{}, ErrSessionUnknown
	}

	entry.mu.Lock()
	if entry.state.Load() == sessionStateRemoved {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		return Session{}, ErrSessionUnknown
	}
	if entry.session.Epoch != c.epoch {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		c.stats.stale.Add(1)
		return Session{}, ErrSessionStale
	}
	if idleExpired(entry.lastSeen.Load(), now, c.cfg.IdleWindow) {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		return c.resumeExpiredExclusive(id, entry, now)
	}
	session, err, requeue := c.resumeEntryLocked(entry, now)
	entry.mu.Unlock()
	if requeue {
		c.enqueueExpiry(entry, entry.lastSeen.Load())
	}
	c.stateMu.RUnlock()
	return session, err
}

// Peek inspects one live session without consuming it. An unknown id is rejected
// with ErrSessionUnknown, a stale session with ErrSessionStale and an expired
// session with ErrSessionExpired after freeing it. A consumed session is still
// returned with Used true. Peek does not change LastSeen or the used flag and
// performs exactly one session-table lookup for a structurally valid id.
func (c *MTLSSessionCache) Peek(id string, now int64) (Session, error) {
	if !validSessionID(id) {
		c.stats.invalid.Add(1)
		return Session{}, ErrInvalidSessionID
	}

	c.stateMu.RLock()
	c.stats.lookups.Add(1)
	entry, ok := c.sessions[id]
	if !ok {
		c.stateMu.RUnlock()
		return Session{}, ErrSessionUnknown
	}
	entry.mu.Lock()
	if entry.state.Load() == sessionStateRemoved {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		return Session{}, ErrSessionUnknown
	}
	if entry.session.Epoch != c.epoch {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		c.stats.stale.Add(1)
		return Session{}, ErrSessionStale
	}
	if idleExpired(entry.lastSeen.Load(), now, c.cfg.IdleWindow) {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		return c.peekExpiredExclusive(id, entry, now)
	}
	session := entry.session
	entry.mu.Unlock()
	c.stateMu.RUnlock()
	return session, nil
}

// Renew extends the idle deadline of one live, unused, current-epoch session
// without consuming it. An unknown id is rejected with ErrSessionUnknown, a
// stale session with ErrSessionStale, an expired session with ErrSessionExpired
// and a consumed session with ErrSessionUsed. On success LastSeen becomes now
// and the returned Session has Used false.
func (c *MTLSSessionCache) Renew(id string, now int64) (Session, error) {
	if !validSessionID(id) {
		c.stats.invalid.Add(1)
		return Session{}, ErrInvalidSessionID
	}

	c.stateMu.RLock()
	c.stats.lookups.Add(1)
	entry, ok := c.sessions[id]
	if !ok {
		c.stateMu.RUnlock()
		return Session{}, ErrSessionUnknown
	}
	entry.mu.Lock()
	if entry.state.Load() == sessionStateRemoved {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		return Session{}, ErrSessionUnknown
	}
	if entry.session.Epoch != c.epoch {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		c.stats.stale.Add(1)
		return Session{}, ErrSessionStale
	}
	if idleExpired(entry.lastSeen.Load(), now, c.cfg.IdleWindow) {
		entry.mu.Unlock()
		c.stateMu.RUnlock()
		return c.renewExpiredExclusive(id, entry, now)
	}
	session, err, requeue := c.renewEntryLocked(entry, now)
	entry.mu.Unlock()
	if requeue {
		c.enqueueExpiry(entry, entry.lastSeen.Load())
	}
	c.stateMu.RUnlock()
	return session, err
}

// Revoke removes one live session and reports how many sessions were removed,
// which is one for a known id. An unknown id is rejected with
// ErrSessionUnknown. Revocation removes consumed, stale and unused sessions
// alike and frees their capacity immediately.
func (c *MTLSSessionCache) Revoke(id string) (int, error) {
	if !validSessionID(id) {
		c.stats.invalid.Add(1)
		return 0, ErrInvalidSessionID
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	entry, ok := c.sessions[id]
	if !ok {
		return 0, ErrSessionUnknown
	}
	entry.mu.Lock()
	if entry.state.Load() == sessionStateRemoved {
		entry.mu.Unlock()
		return 0, ErrSessionUnknown
	}
	c.detachEntryLocked(entry)
	entry.mu.Unlock()
	c.stats.revoked.Add(1)
	c.maybeCompactExpiryLocked()
	return 1, nil
}

// RevokeIdentity removes every live session of one identity and reports how
// many were removed. An empty or control-containing identity is rejected with
// ErrInvalidIdentity. An identity without live sessions returns zero and no
// error. Removing the sessions must also remove them from every index used by
// the cache.
func (c *MTLSSessionCache) RevokeIdentity(identity string) (int, error) {
	if !validIdentity(identity) {
		c.stats.invalid.Add(1)
		return 0, ErrInvalidIdentity
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	bucket := c.identities[identity]
	if bucket == nil {
		return 0, nil
	}
	removed := 0
	for _, entry := range bucket.ids {
		entry.mu.Lock()
		if entry.state.Load() != sessionStateRemoved {
			c.detachEntryLocked(entry)
			removed++
		}
		entry.mu.Unlock()
	}
	if removed > 0 {
		c.stats.revoked.Add(uint64(removed))
	}
	c.maybeCompactExpiryLocked()
	return removed, nil
}

// Rotate opens the next credential epoch. The returned stamp describes the new
// current epoch with zero sessions. Every session bound to an earlier epoch
// becomes stale immediately: it can no longer be resumed, peeked or renewed,
// but it stays in the table and keeps consuming capacity until it is retired or
// swept. Rotate does not evict sessions by itself and never changes the
// cache-wide admission sequence.
func (c *MTLSSessionCache) Rotate() (EpochStamp, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.epoch == math.MaxUint64 {
		return EpochStamp{}, ErrInconsistent
	}
	old := c.epochByID[c.epoch]
	old.current = false
	old.stale = old.sessions
	c.epoch++
	next := &epochBucket{epoch: c.epoch, current: true}
	c.epochs = append(c.epochs, next)
	c.epochByID[c.epoch] = next
	c.staleLive = c.live
	for _, bucket := range c.identities {
		bucket.stale = bucket.sessions
	}
	c.stats.rotated.Add(1)
	return c.epochStamp(next), nil
}

// Epoch returns the current credential epoch.
func (c *MTLSSessionCache) Epoch() uint64 {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.epoch
}

// EpochReport returns the stamp of one tracked credential epoch, including a
// retired shell that has not been dropped by a sweep. An epoch that was never
// opened, was already retired or was dropped is rejected with ErrEpochUnknown.
func (c *MTLSSessionCache) EpochReport(epoch uint64) (EpochStamp, error) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	bucket := c.epochByID[epoch]
	if bucket == nil {
		return EpochStamp{}, ErrEpochUnknown
	}
	return c.epochStamp(bucket), nil
}

// RecentEpochs lists tracked epoch stamps newest first, including the current
// epoch and retired shells until they are dropped. A limit below one returns an
// empty list.
func (c *MTLSSessionCache) RecentEpochs(limit int) ([]EpochStamp, error) {
	if limit < 1 {
		return []EpochStamp{}, nil
	}
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	n := limit
	if n > len(c.epochs) {
		n = len(c.epochs)
	}
	stamps := make([]EpochStamp, 0, n)
	for i := len(c.epochs) - 1; i >= 0 && len(stamps) < n; i-- {
		stamps = append(stamps, c.epochStamp(c.epochs[i]))
	}
	return stamps, nil
}

// EpochCount returns the number of tracked credential epochs, including retired
// shells that a sweep has not dropped yet.
func (c *MTLSSessionCache) EpochCount() int {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return len(c.epochs)
}

// RetireEpoch removes every session bound to one non-current credential epoch
// and reports how many sessions were freed. The current epoch is rejected with
// ErrEpochCurrent. An epoch that was never opened, was already retired or was
// dropped is rejected with ErrEpochUnknown. The retired stamp stays reportable
// with zero sessions until a sweep drops it.
func (c *MTLSSessionCache) RetireEpoch(epoch uint64) (int, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	bucket := c.epochByID[epoch]
	if bucket == nil {
		return 0, ErrEpochUnknown
	}
	if bucket.epoch == c.epoch {
		return 0, ErrEpochCurrent
	}
	if bucket.retired {
		return 0, ErrEpochUnknown
	}

	entries := make([]*cacheEntry, 0, bucket.sessions)
	for _, entry := range c.sessions {
		if entry.session.Epoch == epoch {
			entries = append(entries, entry)
		}
	}
	removed := 0
	for _, entry := range entries {
		entry.mu.Lock()
		if entry.state.Load() != sessionStateRemoved {
			c.detachEntryLocked(entry)
			removed++
		}
		entry.mu.Unlock()
	}
	bucket.sessions = 0
	bucket.stale = 0
	bucket.retired = true
	bucket.current = false
	if removed > 0 {
		c.stats.retired.Add(uint64(removed))
	}
	c.maybeCompactExpiryLocked()
	return removed, nil
}

// Sweep frees idle-expired sessions and then drops retired epoch shells beyond
// RetainEpochs, freeing at most SweepBatch sessions in total. Expired counts the
// sessions freed because LastSeen plus IdleWindow is at or before now, Freed is
// the total number of sessions removed, DroppedEpochs is the number of retired
// shells dropped, and Remaining is the number of expired sessions left for a
// later sweep. Live and Epoch describe the cache after the sweep.
func (c *MTLSSessionCache) Sweep(now int64) (SweepResult, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	candidates := make([]*cacheEntry, 0)
	for _, entry := range c.sessions {
		if idleExpired(entry.lastSeen.Load(), now, c.cfg.IdleWindow) {
			candidates = append(candidates, entry)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].session.Sequence < candidates[j].session.Sequence
	})

	count := len(candidates)
	if count > c.cfg.SweepBatch {
		count = c.cfg.SweepBatch
	}
	for i := 0; i < count; i++ {
		entry := candidates[i]
		entry.mu.Lock()
		if entry.state.Load() != sessionStateRemoved {
			c.detachEntryLocked(entry)
		}
		entry.mu.Unlock()
	}
	if count > 0 {
		c.stats.expired.Add(uint64(count))
	}
	c.stats.sweeps.Add(1)

	dropped := c.dropRetiredEpochsLocked()
	c.maybeCompactExpiryLocked()
	return SweepResult{
		Expired:       count,
		Freed:         count,
		DroppedEpochs: dropped,
		Remaining:     len(candidates) - count,
		Live:          c.live,
		Epoch:         c.epoch,
	}, nil
}

// IdentityReport returns aggregate counts for one identity across its live
// sessions: how many are live, how many were consumed, how many are stale and
// the first and last admission sequences. An empty or control-containing
// identity is rejected with ErrInvalidIdentity. An identity without live
// sessions returns a zero stamp and no error.
func (c *MTLSSessionCache) IdentityReport(identity string) (IdentityStamp, error) {
	if !validIdentity(identity) {
		c.stats.invalid.Add(1)
		return IdentityStamp{}, ErrInvalidIdentity
	}
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	bucket := c.identities[identity]
	if bucket == nil {
		return IdentityStamp{}, nil
	}
	return IdentityStamp{
		Sessions: bucket.sessions,
		Used:     int(bucket.used.Load()),
		Stale:    bucket.stale,
		FirstSeq: bucket.firstSeq,
		LastSeq:  bucket.lastSeq,
	}, nil
}

// LiveCount returns the number of live sessions, including consumed and stale
// sessions that still occupy the table.
func (c *MTLSSessionCache) LiveCount() int {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.live
}

// Capacity returns the effective live session ceiling of the cache.
func (c *MTLSSessionCache) Capacity() int {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.cfg.Capacity
}

// StaleCount returns the number of live sessions that are bound to an epoch
// other than the current one.
func (c *MTLSSessionCache) StaleCount() int {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.staleLive
}

// Stats returns the counters and current gauges of the cache. Lookups counts
// the session-table lookups performed by structurally valid Open, Resume, Peek
// and Renew calls.
func (c *MTLSSessionCache) Stats() Stats {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.statsSnapshotLocked()
}

// Verify checks that the session table, the credential-epoch index, the
// identity accounting and the counters agree with each other. Any disagreement
// is reported as ErrInconsistent.
func (c *MTLSSessionCache) Verify() error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.live != len(c.sessions) {
		return ErrInconsistent
	}
	if c.stats.opened.Load() != c.sequence {
		return ErrInconsistent
	}

	var previous uint64
	listed := 0
	for entry := c.admitHead; entry != nil; entry = entry.next {
		listed++
		if entry.state.Load() == sessionStateRemoved || entry.session.Sequence <= previous {
			return ErrInconsistent
		}
		previous = entry.session.Sequence
		if c.sessions[entry.session.ID] != entry {
			return ErrInconsistent
		}
		if entry.session.ID == "" || !validSessionID(entry.session.ID) || !validIdentity(entry.session.Identity) {
			return ErrInconsistent
		}
		if entry.lastSeen.Load() != entry.session.LastSeen {
			return ErrInconsistent
		}
		if (entry.state.Load() == sessionStateUsed) != entry.session.Used {
			return ErrInconsistent
		}
		bucket := c.identities[entry.session.Identity]
		if bucket == nil || bucket.ids[entry.session.ID] != entry {
			return ErrInconsistent
		}
		epoch := c.epochByID[entry.session.Epoch]
		if epoch == nil || epoch.retired {
			return ErrInconsistent
		}
	}
	if listed != c.live {
		return ErrInconsistent
	}
	for entry := c.admitHead; entry != nil; entry = entry.next {
		if entry.prev != nil && entry.prev.next != entry {
			return ErrInconsistent
		}
		if entry.next != nil && entry.next.prev != entry {
			return ErrInconsistent
		}
	}

	if len(c.epochByID) != len(c.epochs) {
		return ErrInconsistent
	}
	epochSessions := 0
	epochStale := 0
	current := 0
	for _, bucket := range c.epochs {
		if c.epochByID[bucket.epoch] != bucket {
			return ErrInconsistent
		}
		if bucket.current {
			current++
			if bucket.epoch != c.epoch || bucket.retired || bucket.stale != 0 {
				return ErrInconsistent
			}
		}
		if bucket.retired && (bucket.current || bucket.sessions != 0 || bucket.stale != 0) {
			return ErrInconsistent
		}
		if !bucket.current && bucket.stale != bucket.sessions {
			return ErrInconsistent
		}
		epochSessions += bucket.sessions
		epochStale += bucket.stale
	}
	if current != 1 || epochSessions != c.live || epochStale != c.staleLive {
		return ErrInconsistent
	}

	identitySessions := 0
	identityStale := 0
	for identity, bucket := range c.identities {
		if bucket.sessions != len(bucket.ids) || bucket.sessions < 1 {
			return ErrInconsistent
		}
		used := 0
		stale := 0
		first := uint64(0)
		last := uint64(0)
		for id, entry := range bucket.ids {
			if entry.session.Identity != identity || c.sessions[id] != entry {
				return ErrInconsistent
			}
			if entry.state.Load() == sessionStateUsed {
				used++
			}
			if entry.session.Epoch != c.epoch {
				stale++
			}
			if first == 0 || entry.session.Sequence < first {
				first = entry.session.Sequence
			}
			if entry.session.Sequence > last {
				last = entry.session.Sequence
			}
		}
		if int(bucket.used.Load()) != used || bucket.stale != stale || bucket.firstSeq != first || bucket.lastSeq != last {
			return ErrInconsistent
		}
		identitySessions += bucket.sessions
		identityStale += bucket.stale
	}
	if identitySessions != c.live || identityStale != c.staleLive {
		return ErrInconsistent
	}

	removed := c.stats.expired.Load() + c.stats.revoked.Load() + c.stats.retired.Load() + c.stats.evicted.Load()
	if c.stats.opened.Load() < uint64(c.live) || removed != c.stats.opened.Load()-uint64(c.live) {
		return ErrInconsistent
	}
	return nil
}

// Snapshot returns one opaque, self-contained image of the cache: the effective
// configuration, the current epoch, the admission sequence, every live session
// with its used and stale state, every tracked epoch and the counters. A cache
// restored from the image answers every check and continues every admission and
// resume exactly like the source cache.
func (c *MTLSSessionCache) Snapshot() ([]byte, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	sessions := make([]Session, 0, c.live)
	for entry := c.admitHead; entry != nil; entry = entry.next {
		sessions = append(sessions, entry.session)
	}
	epochs := make([]EpochStamp, 0, len(c.epochs))
	for _, bucket := range c.epochs {
		epochs = append(epochs, c.epochStamp(bucket))
	}
	payload := snapshotPayload{
		Version:  1,
		Config:   c.cfg,
		Epoch:    c.epoch,
		Sequence: c.sequence,
		Sessions: sessions,
		Epochs:   epochs,
		Stats:    c.statsSnapshotLocked(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(body)
	header := snapshotTag + " " + hex.EncodeToString(sum[:]) + "\n"
	return append([]byte(header), body...), nil
}

// Restore validates a snapshot in full and only then replaces the cache state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the cache unchanged.
func (c *MTLSSessionCache) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(payload); err != nil {
		return ErrBadSnapshot
	}

	sortedSessions := append([]Session(nil), payload.Sessions...)
	sort.Slice(sortedSessions, func(i, j int) bool {
		return sortedSessions[i].Sequence < sortedSessions[j].Sequence
	})

	sessions := make(map[string]*cacheEntry, len(sortedSessions))
	identities := make(map[string]*identityBucket)
	expiry := make(expiryQueue, 0, len(sortedSessions))
	var head *cacheEntry
	var tail *cacheEntry
	staleLive := 0
	for i := range sortedSessions {
		session := sortedSessions[i]
		entry := &cacheEntry{session: session}
		entry.lastSeen.Store(session.LastSeen)
		if session.Used {
			entry.state.Store(sessionStateUsed)
		}

		bucket := identities[session.Identity]
		if bucket == nil {
			bucket = &identityBucket{ids: make(map[string]*cacheEntry)}
			identities[session.Identity] = bucket
		}
		entry.bucket = bucket
		bucket.ids[session.ID] = entry
		bucket.sessions++
		if session.Used {
			bucket.used.Add(1)
		}
		if session.Epoch != payload.Epoch {
			bucket.stale++
			staleLive++
		}
		if bucket.firstSeq == 0 {
			bucket.firstSeq = session.Sequence
		}
		bucket.lastSeq = session.Sequence

		if tail == nil {
			head = entry
		} else {
			tail.next = entry
			entry.prev = tail
		}
		tail = entry
		sessions[session.ID] = entry
		expiry = append(expiry, expiryItem{
			entry:    entry,
			sequence: session.Sequence,
			lastSeen: session.LastSeen,
			deadline: idleDeadline(session.LastSeen, payload.Config.IdleWindow),
		})
	}

	epochs := make([]*epochBucket, 0, len(payload.Epochs))
	epochByID := make(map[uint64]*epochBucket, len(payload.Epochs))
	for _, stamp := range payload.Epochs {
		bucket := &epochBucket{
			epoch:    stamp.Epoch,
			sessions: stamp.Sessions,
			stale:    stamp.Stale,
			retired:  stamp.Retired,
			current:  stamp.Current,
		}
		epochs = append(epochs, bucket)
		epochByID[bucket.epoch] = bucket
	}

	c.stateMu.Lock()
	c.cfg = payload.Config
	c.epoch = payload.Epoch
	c.sequence = payload.Sequence
	c.sessions = sessions
	c.epochs = epochs
	c.epochByID = epochByID
	c.identities = identities
	c.admitHead = head
	c.admitTail = tail
	c.live = len(sessions)
	c.staleLive = staleLive
	c.restoreStats(payload.Stats)
	c.stats.restores.Add(1)
	c.expiryMu.Lock()
	c.expiry = expiry
	heap.Init(&c.expiry)
	c.expiryMu.Unlock()
	c.stateMu.Unlock()
	return nil
}

const snapshotTag = "mtls-session-cache-v1"

type snapshotPayload struct {
	Version  int          `json:"version"`
	Config   Config       `json:"config"`
	Epoch    uint64       `json:"epoch"`
	Sequence uint64       `json:"sequence"`
	Sessions []Session    `json:"sessions"`
	Epochs   []EpochStamp `json:"epochs"`
	Stats    Stats        `json:"stats"`
}

func validSessionID(id string) bool {
	if len(id) < MinSessionIDLength || len(id) > MaxSessionIDLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

func validIdentity(identity string) bool {
	if len(identity) < MinIdentityLength || len(identity) > MaxIdentityLength {
		return false
	}
	for _, r := range identity {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func idleDeadline(lastSeen, idleWindow int64) int64 {
	if lastSeen > math.MaxInt64-idleWindow {
		return math.MaxInt64
	}
	return lastSeen + idleWindow
}

func idleExpired(lastSeen, now, idleWindow int64) bool {
	if lastSeen > now {
		return false
	}
	if lastSeen > math.MaxInt64-idleWindow {
		return false
	}
	return lastSeen+idleWindow <= now
}

// openLocked inserts an already validated, non-duplicate request. The caller
// holds stateMu for writing and has already expired idle entries and made room.
func (c *MTLSSessionCache) openLocked(id, identity string, now int64) (Session, error) {
	if c.sequence == math.MaxUint64 {
		return Session{}, ErrInconsistent
	}
	c.sequence++
	entry := &cacheEntry{session: Session{
		ID:       id,
		Identity: identity,
		Epoch:    c.epoch,
		Sequence: c.sequence,
		Used:     false,
		IssuedAt: now,
		LastSeen: now,
	}}
	entry.lastSeen.Store(now)

	bucket := c.identities[identity]
	if bucket == nil {
		bucket = &identityBucket{ids: make(map[string]*cacheEntry)}
		c.identities[identity] = bucket
	}
	entry.bucket = bucket
	bucket.ids[id] = entry
	bucket.sessions++
	if bucket.firstSeq == 0 {
		bucket.firstSeq = entry.session.Sequence
	}
	bucket.lastSeq = entry.session.Sequence

	c.sessions[id] = entry
	if c.admitTail == nil {
		c.admitHead = entry
	} else {
		c.admitTail.next = entry
		entry.prev = c.admitTail
	}
	c.admitTail = entry
	c.live++
	c.epochByID[c.epoch].sessions++
	c.stats.opened.Add(1)
	c.enqueueExpiry(entry, now)
	return entry.session, nil
}

// makeRoomLocked evicts the least recently admitted sessions until the cache
// stays inside its capacity.
func (c *MTLSSessionCache) makeRoomLocked() error {
	for c.live >= c.cfg.Capacity {
		entry := c.admitHead
		if entry == nil {
			return ErrInconsistent
		}
		entry.mu.Lock()
		if entry.state.Load() == sessionStateRemoved {
			entry.mu.Unlock()
			return ErrInconsistent
		}
		c.detachEntryLocked(entry)
		entry.mu.Unlock()
		c.stats.evicted.Add(1)
	}
	return nil
}

// expireAllLocked drains every expiry candidate whose lazy index says it may
// be due at now. The caller holds stateMu for writing.
func (c *MTLSSessionCache) expireAllLocked(now int64) {
	for {
		item, ok := c.popExpiryAtOrBefore(now)
		if !ok {
			return
		}
		entry := item.entry
		if entry.state.Load() == sessionStateRemoved {
			continue
		}
		entry.mu.Lock()
		if entry.state.Load() == sessionStateRemoved || c.sessions[entry.session.ID] != entry {
			entry.mu.Unlock()
			continue
		}
		lastSeen := entry.lastSeen.Load()
		if lastSeen != item.lastSeen {
			entry.mu.Unlock()
			c.enqueueExpiry(entry, lastSeen)
			continue
		}
		if !idleExpired(lastSeen, now, c.cfg.IdleWindow) {
			entry.mu.Unlock()
			continue
		}
		c.detachEntryLocked(entry)
		entry.mu.Unlock()
		c.stats.expired.Add(1)
	}
}

func (c *MTLSSessionCache) resumeEntryLocked(entry *cacheEntry, now int64) (Session, error, bool) {
	if entry.state.Load() == sessionStateUsed {
		c.stats.reused.Add(1)
		return Session{}, ErrSessionUsed, false
	}
	oldLastSeen := entry.lastSeen.Load()
	entry.state.Store(sessionStateUsed)
	entry.session.Used = true
	entry.session.LastSeen = now
	entry.lastSeen.Store(now)
	entry.bucket.used.Add(1)
	c.stats.resumed.Add(1)
	return entry.session, nil, now < oldLastSeen
}

func (c *MTLSSessionCache) renewEntryLocked(entry *cacheEntry, now int64) (Session, error, bool) {
	if entry.state.Load() == sessionStateUsed {
		c.stats.reused.Add(1)
		return Session{}, ErrSessionUsed, false
	}
	oldLastSeen := entry.lastSeen.Load()
	entry.session.LastSeen = now
	entry.lastSeen.Store(now)
	return entry.session, nil, now < oldLastSeen
}

func (c *MTLSSessionCache) resumeExpiredExclusive(id string, expected *cacheEntry, now int64) (Session, error) {
	c.stateMu.Lock()
	entry := c.sessions[id]
	if entry != expected {
		c.stateMu.Unlock()
		return Session{}, ErrSessionUnknown
	}
	entry.mu.Lock()
	if entry.state.Load() == sessionStateRemoved {
		entry.mu.Unlock()
		c.stateMu.Unlock()
		return Session{}, ErrSessionUnknown
	}
	if entry.session.Epoch != c.epoch {
		entry.mu.Unlock()
		c.stateMu.Unlock()
		c.stats.stale.Add(1)
		return Session{}, ErrSessionStale
	}
	if idleExpired(entry.lastSeen.Load(), now, c.cfg.IdleWindow) {
		c.detachEntryLocked(entry)
		entry.mu.Unlock()
		c.stats.expired.Add(1)
		c.maybeCompactExpiryLocked()
		c.stateMu.Unlock()
		return Session{}, ErrSessionExpired
	}
	session, err, requeue := c.resumeEntryLocked(entry, now)
	entry.mu.Unlock()
	if requeue {
		c.enqueueExpiry(entry, entry.lastSeen.Load())
	}
	c.stateMu.Unlock()
	return session, err
}

func (c *MTLSSessionCache) peekExpiredExclusive(id string, expected *cacheEntry, now int64) (Session, error) {
	c.stateMu.Lock()
	entry := c.sessions[id]
	if entry != expected {
		c.stateMu.Unlock()
		return Session{}, ErrSessionUnknown
	}
	entry.mu.Lock()
	if entry.state.Load() == sessionStateRemoved {
		entry.mu.Unlock()
		c.stateMu.Unlock()
		return Session{}, ErrSessionUnknown
	}
	if entry.session.Epoch != c.epoch {
		entry.mu.Unlock()
		c.stateMu.Unlock()
		c.stats.stale.Add(1)
		return Session{}, ErrSessionStale
	}
	if idleExpired(entry.lastSeen.Load(), now, c.cfg.IdleWindow) {
		c.detachEntryLocked(entry)
		entry.mu.Unlock()
		c.stats.expired.Add(1)
		c.maybeCompactExpiryLocked()
		c.stateMu.Unlock()
		return Session{}, ErrSessionExpired
	}
	session := entry.session
	entry.mu.Unlock()
	c.stateMu.Unlock()
	return session, nil
}

func (c *MTLSSessionCache) renewExpiredExclusive(id string, expected *cacheEntry, now int64) (Session, error) {
	c.stateMu.Lock()
	entry := c.sessions[id]
	if entry != expected {
		c.stateMu.Unlock()
		return Session{}, ErrSessionUnknown
	}
	entry.mu.Lock()
	if entry.state.Load() == sessionStateRemoved {
		entry.mu.Unlock()
		c.stateMu.Unlock()
		return Session{}, ErrSessionUnknown
	}
	if entry.session.Epoch != c.epoch {
		entry.mu.Unlock()
		c.stateMu.Unlock()
		c.stats.stale.Add(1)
		return Session{}, ErrSessionStale
	}
	if idleExpired(entry.lastSeen.Load(), now, c.cfg.IdleWindow) {
		c.detachEntryLocked(entry)
		entry.mu.Unlock()
		c.stats.expired.Add(1)
		c.maybeCompactExpiryLocked()
		c.stateMu.Unlock()
		return Session{}, ErrSessionExpired
	}
	session, err, requeue := c.renewEntryLocked(entry, now)
	entry.mu.Unlock()
	if requeue {
		c.enqueueExpiry(entry, entry.lastSeen.Load())
	}
	c.stateMu.Unlock()
	return session, err
}

func (c *MTLSSessionCache) enqueueExpiry(entry *cacheEntry, lastSeen int64) {
	c.expiryMu.Lock()
	defer c.expiryMu.Unlock()
	if len(c.expiry) > 2*c.live+1024 {
		c.rebuildExpiryLocked()
		return
	}
	heap.Push(&c.expiry, expiryItem{
		entry:    entry,
		sequence: entry.session.Sequence,
		lastSeen: lastSeen,
		deadline: idleDeadline(lastSeen, c.cfg.IdleWindow),
	})
}

func (c *MTLSSessionCache) popExpiryAtOrBefore(now int64) (expiryItem, bool) {
	c.expiryMu.Lock()
	defer c.expiryMu.Unlock()
	if len(c.expiry) == 0 || c.expiry[0].deadline > now {
		return expiryItem{}, false
	}
	return heap.Pop(&c.expiry).(expiryItem), true
}

// rebuildExpiryLocked reindexes live sessions with their current last-seen
// value. The caller holds expiryMu and either side of stateMu.
func (c *MTLSSessionCache) rebuildExpiryLocked() {
	items := make(expiryQueue, 0, c.live)
	for _, entry := range c.sessions {
		if entry.state.Load() == sessionStateRemoved {
			continue
		}
		lastSeen := entry.lastSeen.Load()
		items = append(items, expiryItem{
			entry:    entry,
			sequence: entry.session.Sequence,
			lastSeen: lastSeen,
			deadline: idleDeadline(lastSeen, c.cfg.IdleWindow),
		})
	}
	c.expiry = items
	heap.Init(&c.expiry)
}

func (c *MTLSSessionCache) maybeCompactExpiryLocked() {
	c.expiryMu.Lock()
	if len(c.expiry) > 2*c.live+1024 {
		c.rebuildExpiryLocked()
	}
	c.expiryMu.Unlock()
}

// detachEntryLocked removes one live entry. The caller holds stateMu for
// writing and entry.mu.
func (c *MTLSSessionCache) detachEntryLocked(entry *cacheEntry) {
	wasUsed := entry.state.Load() == sessionStateUsed
	entry.state.Store(sessionStateRemoved)
	delete(c.sessions, entry.session.ID)
	c.unlinkEntryLocked(entry)
	c.live--
	if entry.session.Epoch != c.epoch {
		c.staleLive--
	}
	epochBucket := c.epochByID[entry.session.Epoch]
	if epochBucket != nil {
		epochBucket.sessions--
		if entry.session.Epoch != c.epoch {
			epochBucket.stale--
		}
	}

	bucket := entry.bucket
	if bucket == nil {
		return
	}
	delete(bucket.ids, entry.session.ID)
	bucket.sessions--
	if wasUsed {
		bucket.used.Add(-1)
	}
	if entry.session.Epoch != c.epoch {
		bucket.stale--
	}
	if bucket.sessions == 0 {
		delete(c.identities, entry.session.Identity)
		return
	}
	if entry.session.Sequence == bucket.firstSeq || entry.session.Sequence == bucket.lastSeq {
		c.recomputeIdentityBoundsLocked(bucket)
	}
}

func (c *MTLSSessionCache) unlinkEntryLocked(entry *cacheEntry) {
	if entry.prev == nil {
		c.admitHead = entry.next
	} else {
		entry.prev.next = entry.next
	}
	if entry.next == nil {
		c.admitTail = entry.prev
	} else {
		entry.next.prev = entry.prev
	}
	entry.prev = nil
	entry.next = nil
}

func (c *MTLSSessionCache) recomputeIdentityBoundsLocked(bucket *identityBucket) {
	bucket.firstSeq = 0
	bucket.lastSeq = 0
	for _, entry := range bucket.ids {
		sequence := entry.session.Sequence
		if bucket.firstSeq == 0 || sequence < bucket.firstSeq {
			bucket.firstSeq = sequence
		}
		if sequence > bucket.lastSeq {
			bucket.lastSeq = sequence
		}
	}
}

func (c *MTLSSessionCache) epochStamp(bucket *epochBucket) EpochStamp {
	return EpochStamp{
		Epoch:    bucket.epoch,
		Sessions: bucket.sessions,
		Stale:    bucket.stale,
		Retired:  bucket.retired,
		Current:  bucket.current,
	}
}

func (c *MTLSSessionCache) dropRetiredEpochsLocked() int {
	retired := make([]*epochBucket, 0)
	for _, bucket := range c.epochs {
		if bucket.retired {
			retired = append(retired, bucket)
		}
	}
	if len(retired) <= c.cfg.RetainEpochs {
		return 0
	}
	dropCount := len(retired) - c.cfg.RetainEpochs
	dropped := make(map[*epochBucket]struct{}, dropCount)
	for i := 0; i < dropCount; i++ {
		dropped[retired[i]] = struct{}{}
		delete(c.epochByID, retired[i].epoch)
	}
	epochs := make([]*epochBucket, 0, len(c.epochs)-dropCount)
	for _, bucket := range c.epochs {
		if _, ok := dropped[bucket]; !ok {
			epochs = append(epochs, bucket)
		}
	}
	c.epochs = epochs
	return dropCount
}

func (c *MTLSSessionCache) statsSnapshotLocked() Stats {
	return Stats{
		Opened:    c.stats.opened.Load(),
		Exists:    c.stats.exists.Load(),
		Resumed:   c.stats.resumed.Load(),
		Reused:    c.stats.reused.Load(),
		Stale:     c.stats.stale.Load(),
		Expired:   c.stats.expired.Load(),
		Revoked:   c.stats.revoked.Load(),
		Rotated:   c.stats.rotated.Load(),
		Evicted:   c.stats.evicted.Load(),
		Retired:   c.stats.retired.Load(),
		Invalid:   c.stats.invalid.Load(),
		Sweeps:    c.stats.sweeps.Load(),
		Restores:  c.stats.restores.Load(),
		Lookups:   c.stats.lookups.Load(),
		Live:      c.live,
		StaleLive: c.staleLive,
		Capacity:  c.cfg.Capacity,
		Epochs:    len(c.epochs),
		Epoch:     c.epoch,
	}
}

func (c *MTLSSessionCache) restoreStats(stats Stats) {
	c.stats.opened.Store(stats.Opened)
	c.stats.exists.Store(stats.Exists)
	c.stats.resumed.Store(stats.Resumed)
	c.stats.reused.Store(stats.Reused)
	c.stats.stale.Store(stats.Stale)
	c.stats.expired.Store(stats.Expired)
	c.stats.revoked.Store(stats.Revoked)
	c.stats.rotated.Store(stats.Rotated)
	c.stats.evicted.Store(stats.Evicted)
	c.stats.retired.Store(stats.Retired)
	c.stats.invalid.Store(stats.Invalid)
	c.stats.sweeps.Store(stats.Sweeps)
	c.stats.restores.Store(stats.Restores)
	c.stats.lookups.Store(stats.Lookups)
}

func decodeSnapshot(data []byte) (*snapshotPayload, error) {
	prefix := snapshotTag + " "
	if !bytes.HasPrefix(data, []byte(prefix)) {
		return nil, ErrBadSnapshot
	}
	rest := data[len(prefix):]
	if len(rest) < sha256.Size*2+1 || rest[sha256.Size*2] != '\n' {
		return nil, ErrBadSnapshot
	}
	encodedSum := rest[:sha256.Size*2]
	body := rest[sha256.Size*2+1:]
	expected, err := hex.DecodeString(string(encodedSum))
	if err != nil || len(expected) != sha256.Size {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(body)
	if !bytes.Equal(expected, sum[:]) {
		return nil, ErrBadSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return nil, ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	return &payload, nil
}

func validateSnapshot(payload *snapshotPayload) error {
	if payload.Version != 1 {
		return ErrBadSnapshot
	}
	if validateCacheConfig(payload.Config) != nil {
		return ErrBadSnapshot
	}
	if payload.Epoch < 1 || payload.Epoch > math.MaxUint64 {
		return ErrBadSnapshot
	}
	if len(payload.Sessions) > payload.Config.Capacity || len(payload.Sessions) > MaxSessions {
		return ErrBadSnapshot
	}
	if payload.Stats.Opened != payload.Sequence || payload.Stats.Live != len(payload.Sessions) {
		return ErrBadSnapshot
	}
	if payload.Stats.Capacity != payload.Config.Capacity || payload.Stats.Epochs != len(payload.Epochs) || payload.Stats.Epoch != payload.Epoch {
		return ErrBadSnapshot
	}
	if payload.Stats.Resumed > payload.Stats.Opened {
		return ErrBadSnapshot
	}

	if len(payload.Epochs) == 0 {
		return ErrBadSnapshot
	}
	epochStamps := make(map[uint64]EpochStamp, len(payload.Epochs))
	var previousEpoch uint64
	for i, stamp := range payload.Epochs {
		if stamp.Epoch < 1 || stamp.Epoch > payload.Epoch || stamp.Epoch <= previousEpoch {
			return ErrBadSnapshot
		}
		previousEpoch = stamp.Epoch
		if _, ok := epochStamps[stamp.Epoch]; ok {
			return ErrBadSnapshot
		}
		if stamp.Current != (stamp.Epoch == payload.Epoch) {
			return ErrBadSnapshot
		}
		if stamp.Retired && stamp.Current {
			return ErrBadSnapshot
		}
		if stamp.Retired && (stamp.Sessions != 0 || stamp.Stale != 0) {
			return ErrBadSnapshot
		}
		if stamp.Sessions < 0 || stamp.Stale < 0 || stamp.Stale > stamp.Sessions {
			return ErrBadSnapshot
		}
		if stamp.Epoch != payload.Epoch && stamp.Stale != stamp.Sessions {
			return ErrBadSnapshot
		}
		if stamp.Epoch == payload.Epoch && stamp.Stale != 0 {
			return ErrBadSnapshot
		}
		epochStamps[stamp.Epoch] = stamp
		if i == len(payload.Epochs)-1 && stamp.Epoch != payload.Epoch {
			return ErrBadSnapshot
		}
	}

	ids := make(map[string]struct{}, len(payload.Sessions))
	sequences := make(map[uint64]struct{}, len(payload.Sessions))
	epochSessions := make(map[uint64]int, len(payload.Epochs))
	epochStale := make(map[uint64]int, len(payload.Epochs))
	staleLive := 0
	for _, session := range payload.Sessions {
		if !validSessionID(session.ID) || !validIdentity(session.Identity) {
			return ErrBadSnapshot
		}
		if _, ok := ids[session.ID]; ok {
			return ErrBadSnapshot
		}
		ids[session.ID] = struct{}{}
		if session.Sequence < 1 || session.Sequence > payload.Sequence {
			return ErrBadSnapshot
		}
		if _, ok := sequences[session.Sequence]; ok {
			return ErrBadSnapshot
		}
		sequences[session.Sequence] = struct{}{}
		if session.Epoch < 1 || session.Epoch > payload.Epoch {
			return ErrBadSnapshot
		}
		if _, ok := epochStamps[session.Epoch]; !ok {
			return ErrBadSnapshot
		}
		epochSessions[session.Epoch]++
		if session.Epoch != payload.Epoch {
			epochStale[session.Epoch]++
			staleLive++
		}
	}
	for epoch, stamp := range epochStamps {
		if stamp.Sessions != epochSessions[epoch] || stamp.Stale != epochStale[epoch] {
			return ErrBadSnapshot
		}
	}
	if payload.Stats.StaleLive != staleLive {
		return ErrBadSnapshot
	}
	if payload.Stats.Opened < uint64(len(payload.Sessions)) {
		return ErrBadSnapshot
	}
	removed := payload.Stats.Expired + payload.Stats.Revoked + payload.Stats.Retired + payload.Stats.Evicted
	if removed != payload.Stats.Opened-uint64(len(payload.Sessions)) {
		return ErrBadSnapshot
	}
	return nil
}

// normalizeCacheConfig clips a configuration into the documented bounds.
func normalizeCacheConfig(cfg Config) Config {
	if cfg.Capacity <= 0 {
		cfg.Capacity = DefaultCapacity
	}
	if cfg.Capacity > MaxSessions {
		cfg.Capacity = MaxSessions
	}
	if cfg.IdleWindow <= 0 {
		cfg.IdleWindow = DefaultIdleWindow
	}
	if cfg.IdleWindow > MaxIdleWindow {
		cfg.IdleWindow = MaxIdleWindow
	}
	if cfg.RetainEpochs <= 0 {
		cfg.RetainEpochs = DefaultRetainEpochs
	}
	if cfg.RetainEpochs < MinRetainEpochs {
		cfg.RetainEpochs = MinRetainEpochs
	}
	if cfg.RetainEpochs > MaxRetainEpochs {
		cfg.RetainEpochs = MaxRetainEpochs
	}
	if cfg.SweepBatch <= 0 {
		cfg.SweepBatch = DefaultSweepBatch
	}
	if cfg.SweepBatch > MaxSweepBatch {
		cfg.SweepBatch = MaxSweepBatch
	}
	return cfg
}

// validateCacheConfig reports whether a configuration is inside the hard
// bounds.
func validateCacheConfig(cfg Config) error {
	if cfg.Capacity < 1 || cfg.Capacity > MaxSessions {
		return ErrBadConfig
	}
	if cfg.IdleWindow < 1 || cfg.IdleWindow > MaxIdleWindow {
		return ErrBadConfig
	}
	if cfg.RetainEpochs < MinRetainEpochs || cfg.RetainEpochs > MaxRetainEpochs {
		return ErrBadConfig
	}
	if cfg.SweepBatch < 1 || cfg.SweepBatch > MaxSweepBatch {
		return ErrBadConfig
	}
	return nil
}
