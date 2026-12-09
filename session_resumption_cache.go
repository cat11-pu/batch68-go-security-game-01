package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported while issuing, redeeming and rotating session tickets.
var (
	ErrInvalidTicket   = errors.New("invalid ticket")
	ErrTicketUnknown   = errors.New("ticket not cached")
	ErrTicketConsumed  = errors.New("ticket already redeemed")
	ErrTicketRevoked   = errors.New("ticket revoked")
	ErrTicketExpired   = errors.New("ticket key generation retired")
	ErrTicketDuplicate = errors.New("ticket already issued")
	ErrKeyUnknown      = errors.New("unknown key generation")
	ErrKeyCurrent      = errors.New("current key generation cannot be retired")
	ErrCacheCorrupt    = errors.New("cache state inconsistent")
	ErrBadSnapshot     = errors.New("malformed cache snapshot")
)

// Hard limits of one session ticket cache.
const (
	DefaultRetainGenerations = 3
	MinRetainGenerations     = 2
	MaxRetainGenerations     = 8
	DefaultMaxTickets        = 8192
	MaxTicketsCeiling        = 8192
	MinTicketLength          = 16
	MaxTicketLength          = 64
	MaxSessionLength         = 64
)

// KeyState is the life cycle state of one ticket key generation.
type KeyState int

const (
	// KeyCurrent is the generation that signs newly minted tickets.
	KeyCurrent KeyState = iota
	// KeyGrace is a former current generation whose tickets stay redeemable.
	KeyGrace
	// KeyRetired is a generation whose tickets are no longer redeemable.
	KeyRetired
)

// CacheConfig bounds one session ticket cache. RetainGenerations is the number
// of ticket key generations that stay live, including the current one. A value
// below 2 is replaced by 3 and a value above the hard ceiling of 8 is clipped
// to 8. MaxTickets is the number of cached ticket entries, including redeemed
// and revoked ones; a zero or negative value is replaced by 8192 and a value
// above the hard ceiling of 8192 is clipped to 8192.
type CacheConfig struct {
	RetainGenerations int
	MaxTickets        int
}

// Ticket is one cached session ticket. Sequence is the cache-wide issue order
// starting at one. Consumed reports that the ticket was already redeemed and
// Revoked reports that it was revoked before redemption.
type Ticket struct {
	ID         string
	Session    string
	Generation uint64
	Sequence   uint64
	Consumed   bool
	Revoked    bool
}

// SessionState is returned by a successful redemption. Generation and Sequence
// are the key generation and issue order the ticket was minted with.
type SessionState struct {
	TicketID   string
	Session    string
	Generation uint64
	Sequence   uint64
}

// KeyStamp summarizes one ticket key generation. Issued counts the tickets
// minted under the generation; Live counts the tickets that are still
// redeemable.
type KeyStamp struct {
	Generation uint64
	State      KeyState
	Issued     uint64
	Live       int
}

// CacheStats reports cumulative counters and current gauges of one cache.
// Issued, Redeemed, Reused, Revoked, Expired, Evicted, Rotations,
// Retirements, Invalid and Lookups are monotonic counters. Lookups counts the
// ticket cache lookups performed by RedeemTicket; one redemption attempt
// performs exactly one lookup. Tickets, Capacity and Generation describe the
// current state.
type CacheStats struct {
	Issued      uint64
	Redeemed    uint64
	Reused      uint64
	Revoked     uint64
	Expired     uint64
	Evicted     uint64
	Rotations   uint64
	Retirements uint64
	Invalid     uint64
	Lookups     uint64
	Tickets     int
	Capacity    int
	Generation  uint64
}

// SessionTicketCache owns the resumption ticket cache of one TLS terminator.
// Tickets are minted under the current key generation and are redeemable
// exactly once. A rotation makes a new generation current and demotes the
// previous current generation to grace; grace generations keep their tickets
// redeemable until they are retired, either explicitly or because the
// retention window overflows. Retired generations reject every ticket minted
// under them.
type SessionTicketCache struct {
	mu         sync.Mutex
	cfg        CacheConfig
	generation uint64
	sequence   uint64
	keys       map[uint64]*ticketKey
	order      []uint64
	entries    map[string]Ticket
	issueOrder []string
	stats      CacheStats
}

// ticketKey is the live bookkeeping of one key generation. expired records the
// number of redeemable tickets invalidated when the generation was retired and
// is kept for ledger reconciliation and snapshots.
type ticketKey struct {
	state   KeyState
	issued  uint64
	live    int
	expired uint64
}

// NewSessionTicketCache builds an empty cache whose current key generation is
// one. A zero or out-of-range config is clipped to the documented bounds.
func NewSessionTicketCache(cfg CacheConfig) *SessionTicketCache {
	if cfg.RetainGenerations < MinRetainGenerations {
		cfg.RetainGenerations = DefaultRetainGenerations
	}
	if cfg.RetainGenerations > MaxRetainGenerations {
		cfg.RetainGenerations = MaxRetainGenerations
	}
	if cfg.MaxTickets <= 0 {
		cfg.MaxTickets = DefaultMaxTickets
	}
	if cfg.MaxTickets > MaxTicketsCeiling {
		cfg.MaxTickets = MaxTicketsCeiling
	}
	return &SessionTicketCache{
		cfg:        cfg,
		generation: 1,
		keys:       map[uint64]*ticketKey{1: {state: KeyCurrent}},
		order:      []uint64{1},
		entries:    make(map[string]Ticket),
	}
}

// Config returns the effective bounds of the cache.
func (c *SessionTicketCache) Config() CacheConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Capacity returns the maximum number of cached ticket entries.
func (c *SessionTicketCache) Capacity() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.MaxTickets
}

// Generation returns the current ticket key generation. A fresh cache starts
// at generation one.
func (c *SessionTicketCache) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// LiveTickets returns the number of cached tickets that are neither redeemed
// nor revoked.
func (c *SessionTicketCache) LiveTickets() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	live := 0
	for _, ticket := range c.entries {
		if !ticket.Consumed && !ticket.Revoked {
			live++
		}
	}
	return live
}

// validTicketID reports whether id is 16 to 64 lowercase hexadecimal bytes.
func validTicketID(id string) bool {
	if len(id) < MinTicketLength || len(id) > MaxTicketLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

// validSessionText reports whether session is 1 to 64 printable non-space
// ASCII bytes (0x21..0x7e).
func validSessionText(session string) bool {
	if len(session) < 1 || len(session) > MaxSessionLength {
		return false
	}
	for i := 0; i < len(session); i++ {
		b := session[i]
		if b < 0x21 || b > 0x7e {
			return false
		}
	}
	return true
}

// evictOldestLocked removes the oldest cached entry (issue order), redeemed
// and revoked entries included, and reconciles the generation ledger. The
// caller must hold c.mu.
func (c *SessionTicketCache) evictOldestLocked() {
	if len(c.issueOrder) == 0 {
		return
	}
	oldestID := c.issueOrder[0]
	c.issueOrder = c.issueOrder[1:]
	oldest := c.entries[oldestID]
	delete(c.entries, oldestID)
	c.stats.Evicted++
	if key := c.keys[oldest.Generation]; key != nil &&
		key.state != KeyRetired && !oldest.Consumed && !oldest.Revoked {
		key.live--
	}
}

// MintTicket caches one new session ticket under the current key generation.
// A ticket id must be 16 to 64 bytes long and consist only of lowercase
// hexadecimal digits; a session must be 1 to 64 bytes long and consist only of
// printable non-space bytes. Anything else is rejected with ErrInvalidTicket.
// An id that is already cached is rejected with ErrTicketDuplicate even when
// its ticket was redeemed or revoked. When the cache already holds MaxTickets
// entries, the oldest cached entry is evicted first, redeemed and revoked
// entries included. The new ticket gets the next issue sequence, the first
// issued ticket having sequence one.
func (c *SessionTicketCache) MintTicket(ticketID, session string) (Ticket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validTicketID(ticketID) || !validSessionText(session) {
		c.stats.Invalid++
		return Ticket{}, ErrInvalidTicket
	}
	if _, exists := c.entries[ticketID]; exists {
		return Ticket{}, ErrTicketDuplicate
	}

	for len(c.entries) >= c.cfg.MaxTickets {
		c.evictOldestLocked()
	}

	c.sequence++
	ticket := Ticket{
		ID:         ticketID,
		Session:    session,
		Generation: c.generation,
		Sequence:   c.sequence,
	}
	c.entries[ticketID] = ticket
	c.issueOrder = append(c.issueOrder, ticketID)

	key := c.keys[c.generation]
	key.issued++
	key.live++
	c.stats.Issued++
	return ticket, nil
}

// RedeemTicket returns the session of one cached ticket and consumes it. A
// ticket is redeemable only once, so a second redemption returns
// ErrTicketConsumed. The lookup order is: an unknown id returns
// ErrTicketUnknown, a revoked ticket returns ErrTicketRevoked, a consumed
// ticket returns ErrTicketConsumed, and a ticket whose key generation was
// retired returns ErrTicketExpired. A successful redemption marks the ticket
// consumed and returns its session together with the generation and issue
// sequence it was minted with.
func (c *SessionTicketCache) RedeemTicket(ticketID string) (SessionState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Exactly one ticket-cache lookup per redemption attempt.
	c.stats.Lookups++
	ticket, ok := c.entries[ticketID]
	if !ok {
		return SessionState{}, ErrTicketUnknown
	}
	if ticket.Revoked {
		return SessionState{}, ErrTicketRevoked
	}
	if ticket.Consumed {
		c.stats.Reused++
		return SessionState{}, ErrTicketConsumed
	}
	if key := c.keys[ticket.Generation]; key == nil || key.state == KeyRetired {
		return SessionState{}, ErrTicketExpired
	}

	// Check and consume are one atomic step under the cache lock, so concurrent
	// redemptions of the same ticket can never both succeed.
	ticket.Consumed = true
	c.entries[ticketID] = ticket
	c.keys[ticket.Generation].live--
	c.stats.Redeemed++

	return SessionState{
		TicketID:   ticket.ID,
		Session:    ticket.Session,
		Generation: ticket.Generation,
		Sequence:   ticket.Sequence,
	}, nil
}

// TicketDetail returns one cached ticket without consuming it, including a
// redeemed or revoked one. An unknown id is rejected with ErrTicketUnknown.
func (c *SessionTicketCache) TicketDetail(ticketID string) (Ticket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ticket, ok := c.entries[ticketID]
	if !ok {
		return Ticket{}, ErrTicketUnknown
	}
	return ticket, nil
}

// RevokeTicket marks one cached ticket revoked so that it cannot be redeemed.
// An unknown id is rejected with ErrTicketUnknown, an already redeemed ticket
// with ErrTicketConsumed and an already revoked ticket with ErrTicketRevoked.
func (c *SessionTicketCache) RevokeTicket(ticketID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	ticket, ok := c.entries[ticketID]
	if !ok {
		return ErrTicketUnknown
	}
	if ticket.Consumed {
		return ErrTicketConsumed
	}
	if ticket.Revoked {
		return ErrTicketRevoked
	}

	ticket.Revoked = true
	c.entries[ticketID] = ticket
	c.stats.Revoked++
	if key := c.keys[ticket.Generation]; key != nil && key.state != KeyRetired {
		key.live--
	}
	return nil
}

// keyStampLocked builds the public stamp of one generation. The caller holds
// c.mu.
func (c *SessionTicketCache) keyStampLocked(generation uint64) KeyStamp {
	key := c.keys[generation]
	return KeyStamp{
		Generation: generation,
		State:      key.state,
		Issued:     key.issued,
		Live:       key.live,
	}
}

// liveGenerationCountLocked counts generations still in Current or Grace.
func (c *SessionTicketCache) liveGenerationCountLocked() int {
	count := 0
	for _, generation := range c.order {
		if c.keys[generation].state != KeyRetired {
			count++
		}
	}
	return count
}

// oldestGraceGenerationLocked returns the oldest generation still in Grace, or
// zero when none exists.
func (c *SessionTicketCache) oldestGraceGenerationLocked() uint64 {
	for _, generation := range c.order {
		if key := c.keys[generation]; key != nil && key.state == KeyGrace {
			return generation
		}
	}
	return 0
}

// retireGenerationLocked transitions one Grace generation to Retired and
// accounts for the tickets that stop being redeemable. It returns the number of
// tickets that were still redeemable in the generation. The caller holds c.mu.
func (c *SessionTicketCache) retireGenerationLocked(generation uint64) int {
	key := c.keys[generation]
	invalidated := key.live
	key.state = KeyRetired
	key.live = 0
	key.expired += uint64(invalidated)
	c.stats.Retirements++
	c.stats.Expired += uint64(invalidated)
	return invalidated
}

// enforceRetentionLocked retires oldest grace generations until at most
// cfg.RetainGenerations live generations remain.
func (c *SessionTicketCache) enforceRetentionLocked() {
	for c.liveGenerationCountLocked() > c.cfg.RetainGenerations {
		oldest := c.oldestGraceGenerationLocked()
		if oldest == 0 {
			return
		}
		c.retireGenerationLocked(oldest)
	}
}

// RotateKey makes a new key generation current and demotes the previous
// current generation to grace. When more than RetainGenerations generations
// would stay live, the oldest grace generation is retired and its tickets stop
// being redeemable. The stamp of the new current generation is returned.
func (c *SessionTicketCache) RotateKey() (KeyStamp, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	previous := c.generation
	c.keys[previous].state = KeyGrace

	next := previous + 1
	c.generation = next
	c.keys[next] = &ticketKey{state: KeyCurrent}
	c.order = append(c.order, next)
	c.stats.Rotations++

	c.enforceRetentionLocked()
	return c.keyStampLocked(next), nil
}

// RetireKey retires one grace generation and invalidates its redeemable
// tickets. The current generation is rejected with ErrKeyCurrent, an unknown
// or already retired generation with ErrKeyUnknown. The return value is the
// number of tickets that were still redeemable in that generation.
func (c *SessionTicketCache) RetireKey(generation uint64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key, ok := c.keys[generation]
	if !ok {
		return 0, ErrKeyUnknown
	}
	switch key.state {
	case KeyCurrent:
		return 0, ErrKeyCurrent
	case KeyRetired:
		return 0, ErrKeyUnknown
	}
	return c.retireGenerationLocked(generation), nil
}

// KeyReport returns the stamp of one generation, including a retired one. A
// generation that was never created is rejected with ErrKeyUnknown.
func (c *SessionTicketCache) KeyReport(generation uint64) (KeyStamp, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.keys[generation]; !ok {
		return KeyStamp{}, ErrKeyUnknown
	}
	return c.keyStampLocked(generation), nil
}

// statsViewLocked returns the counters with the current gauges filled in.
func (c *SessionTicketCache) statsViewLocked() CacheStats {
	stats := c.stats
	stats.Tickets = len(c.entries)
	stats.Capacity = c.cfg.MaxTickets
	stats.Generation = c.generation
	return stats
}

// Stats reports the counters and current gauges of the cache.
func (c *SessionTicketCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statsViewLocked()
}

// VerifyCache checks that the key generation ledger, the cached tickets, the
// issue sequence and the counters agree with each other. Any disagreement is
// reported as ErrCacheCorrupt.
func (c *SessionTicketCache) VerifyCache() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.verifyLocked()
}

// verifyLocked runs the full invariant audit. The caller holds c.mu.
func (c *SessionTicketCache) verifyLocked() error {
	if c.cfg.RetainGenerations < MinRetainGenerations || c.cfg.RetainGenerations > MaxRetainGenerations {
		return ErrCacheCorrupt
	}
	if c.cfg.MaxTickets <= 0 || c.cfg.MaxTickets > MaxTicketsCeiling {
		return ErrCacheCorrupt
	}
	if c.generation == 0 || len(c.order) != int(c.generation) || len(c.keys) != len(c.order) {
		return ErrCacheCorrupt
	}
	for i, generation := range c.order {
		if generation != uint64(i+1) {
			return ErrCacheCorrupt
		}
		key := c.keys[generation]
		if key == nil || key.state < KeyCurrent || key.state > KeyRetired {
			return ErrCacheCorrupt
		}
	}
	if current := c.keys[c.generation]; current == nil || current.state != KeyCurrent {
		return ErrCacheCorrupt
	}
	for generation, key := range c.keys {
		if generation != c.generation && key.state == KeyCurrent {
			return ErrCacheCorrupt
		}
	}
	if c.liveGenerationCountLocked() > c.cfg.RetainGenerations {
		return ErrCacheCorrupt
	}

	if c.sequence != c.stats.Issued {
		return ErrCacheCorrupt
	}
	var issuedSum uint64
	retiredCount := 0
	var expiredSum uint64
	for _, generation := range c.order {
		key := c.keys[generation]
		issuedSum += key.issued
		switch key.state {
		case KeyRetired:
			retiredCount++
			expiredSum += key.expired
			if key.live != 0 {
				return ErrCacheCorrupt
			}
		case KeyCurrent, KeyGrace:
			if key.expired != 0 {
				return ErrCacheCorrupt
			}
		}
	}
	if issuedSum != c.sequence {
		return ErrCacheCorrupt
	}
	if c.stats.Rotations != c.generation-1 {
		return ErrCacheCorrupt
	}
	if uint64(retiredCount) != c.stats.Retirements {
		return ErrCacheCorrupt
	}
	if expiredSum != c.stats.Expired {
		return ErrCacheCorrupt
	}

	if len(c.entries) != len(c.issueOrder) || len(c.entries) > c.cfg.MaxTickets {
		return ErrCacheCorrupt
	}
	if c.sequence != uint64(len(c.entries))+c.stats.Evicted {
		return ErrCacheCorrupt
	}

	keyLive := make(map[uint64]int, len(c.keys))
	seenSequence := make(map[uint64]struct{}, len(c.entries))
	var consumedCached uint64
	var revokedCached uint64
	var previousSequence uint64
	for i, id := range c.issueOrder {
		ticket, ok := c.entries[id]
		if !ok || ticket.ID != id {
			return ErrCacheCorrupt
		}
		if !validTicketID(ticket.ID) || !validSessionText(ticket.Session) {
			return ErrCacheCorrupt
		}
		key := c.keys[ticket.Generation]
		if key == nil {
			return ErrCacheCorrupt
		}
		if ticket.Sequence == 0 || ticket.Sequence > c.sequence {
			return ErrCacheCorrupt
		}
		if _, duplicate := seenSequence[ticket.Sequence]; duplicate {
			return ErrCacheCorrupt
		}
		seenSequence[ticket.Sequence] = struct{}{}
		if i > 0 && ticket.Sequence <= previousSequence {
			return ErrCacheCorrupt
		}
		previousSequence = ticket.Sequence
		if ticket.Consumed {
			consumedCached++
		}
		if ticket.Revoked {
			revokedCached++
		}
		if !ticket.Consumed && !ticket.Revoked && key.state != KeyRetired {
			keyLive[ticket.Generation]++
		}
	}
	for generation, key := range c.keys {
		if key.live != keyLive[generation] {
			return ErrCacheCorrupt
		}
	}
	if consumedCached > c.stats.Redeemed || revokedCached > c.stats.Revoked {
		return ErrCacheCorrupt
	}
	if c.stats.Lookups < c.stats.Redeemed+c.stats.Reused {
		return ErrCacheCorrupt
	}
	return nil
}

// snapshotVersion is the only supported frozen-payload format version.
const snapshotVersion = 1

// snapshotMagic prefixes every snapshot payload so that arbitrary bytes are
// rejected before any parsing.
const snapshotMagic = "TSCRES1\n"

// snapshotKey is the serializable form of one generation ledger entry.
type snapshotKey struct {
	Generation uint64   `json:"generation"`
	State      KeyState `json:"state"`
	Issued     uint64   `json:"issued"`
	Live       int      `json:"live"`
	Expired    uint64   `json:"expired"`
}

// snapshotPayload is the self-contained frozen state of one cache.
type snapshotPayload struct {
	Version    int           `json:"version"`
	Config     CacheConfig   `json:"config"`
	Generation uint64        `json:"generation"`
	Sequence   uint64        `json:"sequence"`
	Keys       []snapshotKey `json:"keys"`
	Tickets    []Ticket      `json:"tickets"`
	Stats      CacheStats    `json:"stats"`
}

// Snapshot exports the cache as one self-contained payload: the effective
// bounds, the current generation, the issue sequence, the state and counters
// of every key generation, every cached ticket including redeemed and revoked
// ones, and all counters. A cache restored from the payload answers every
// redemption, detail, key report and count exactly like the source cache.
func (c *SessionTicketCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotVersion,
		Config:     c.cfg,
		Generation: c.generation,
		Sequence:   c.sequence,
		Keys:       make([]snapshotKey, 0, len(c.order)),
		Tickets:    make([]Ticket, 0, len(c.issueOrder)),
		Stats:      c.statsViewLocked(),
	}
	for _, generation := range c.order {
		key := c.keys[generation]
		payload.Keys = append(payload.Keys, snapshotKey{
			Generation: generation,
			State:      key.state,
			Issued:     key.issued,
			Live:       key.live,
			Expired:    key.expired,
		})
	}
	for _, id := range c.issueOrder {
		payload.Tickets = append(payload.Tickets, c.entries[id])
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(body)
	payloadBytes := make([]byte, 0, len(snapshotMagic)+len(body)+1+hex.EncodedLen(sha256.Size))
	payloadBytes = append(payloadBytes, snapshotMagic...)
	payloadBytes = append(payloadBytes, body...)
	payloadBytes = append(payloadBytes, '\n')
	payloadBytes = append(payloadBytes, hex.EncodeToString(digest[:])...)
	return payloadBytes, nil
}

// decodeSnapshot verifies the envelope checksum and parses the payload. It does
// not touch any cache state.
func decodeSnapshot(data []byte) (*snapshotPayload, error) {
	if len(data) <= len(snapshotMagic) || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return nil, ErrBadSnapshot
	}
	rest := data[len(snapshotMagic):]
	separator := bytes.LastIndexByte(rest, '\n')
	if separator < 0 {
		return nil, ErrBadSnapshot
	}
	body := rest[:separator]
	checksumText := rest[separator+1:]
	if len(checksumText) != hex.EncodedLen(sha256.Size) {
		return nil, ErrBadSnapshot
	}
	checksum, err := hex.DecodeString(string(checksumText))
	if err != nil || len(checksum) != sha256.Size {
		return nil, ErrBadSnapshot
	}
	digest := sha256.Sum256(body)
	if !bytes.Equal(checksum, digest[:]) {
		return nil, ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, ErrBadSnapshot
	}
	return &payload, nil
}

// buildRestoredCache fully validates the frozen payload and constructs a fresh
// cache without touching the receiver. Every ledger, ticket and counter
// invariant is checked so that a truncated, corrupted or inconsistent
// payload is rejected as a whole.
func (p *snapshotPayload) buildRestoredCache() (*SessionTicketCache, error) {
	if p.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if p.Config.RetainGenerations < MinRetainGenerations || p.Config.RetainGenerations > MaxRetainGenerations {
		return nil, ErrBadSnapshot
	}
	if p.Config.MaxTickets <= 0 || p.Config.MaxTickets > MaxTicketsCeiling {
		return nil, ErrBadSnapshot
	}
	if p.Generation == 0 || len(p.Keys) != int(p.Generation) {
		return nil, ErrBadSnapshot
	}

	keys := make(map[uint64]*ticketKey, len(p.Keys))
	order := make([]uint64, 0, len(p.Keys))
	var issuedSum uint64
	retiredCount := 0
	var expiredSum uint64
	for i, stamp := range p.Keys {
		if stamp.Generation != uint64(i+1) {
			return nil, ErrBadSnapshot
		}
		if stamp.State < KeyCurrent || stamp.State > KeyRetired {
			return nil, ErrBadSnapshot
		}
		if _, exists := keys[stamp.Generation]; exists {
			return nil, ErrBadSnapshot
		}
		keys[stamp.Generation] = &ticketKey{
			state:   stamp.State,
			issued:  stamp.Issued,
			live:    stamp.Live,
			expired: stamp.Expired,
		}
		order = append(order, stamp.Generation)
		issuedSum += stamp.Issued
		switch stamp.State {
		case KeyCurrent:
			if stamp.Generation != p.Generation {
				return nil, ErrBadSnapshot
			}
		case KeyRetired:
			retiredCount++
			expiredSum += stamp.Expired
			if stamp.Live != 0 {
				return nil, ErrBadSnapshot
			}
		case KeyGrace:
			if stamp.Expired != 0 {
				return nil, ErrBadSnapshot
			}
		}
	}
	if current := keys[p.Generation]; current == nil || current.state != KeyCurrent {
		return nil, ErrBadSnapshot
	}
	for generation, key := range keys {
		if generation != p.Generation && key.state == KeyCurrent {
			return nil, ErrBadSnapshot
		}
	}
	liveGenerations := 0
	for _, generation := range order {
		if keys[generation].state != KeyRetired {
			liveGenerations++
		}
	}
	if liveGenerations > p.Config.RetainGenerations {
		return nil, ErrBadSnapshot
	}

	if p.Sequence == 0 && len(p.Tickets) != 0 {
		return nil, ErrBadSnapshot
	}
	if p.Sequence != p.Stats.Issued || issuedSum != p.Sequence {
		return nil, ErrBadSnapshot
	}
	if p.Stats.Rotations != p.Generation-1 {
		return nil, ErrBadSnapshot
	}
	if uint64(retiredCount) != p.Stats.Retirements {
		return nil, ErrBadSnapshot
	}
	if expiredSum != p.Stats.Expired {
		return nil, ErrBadSnapshot
	}
	if p.Stats.Tickets != len(p.Tickets) ||
		p.Stats.Capacity != p.Config.MaxTickets ||
		p.Stats.Generation != p.Generation {
		return nil, ErrBadSnapshot
	}
	if len(p.Tickets) > p.Config.MaxTickets {
		return nil, ErrBadSnapshot
	}

	entries := make(map[string]Ticket, len(p.Tickets))
	issueOrder := make([]string, 0, len(p.Tickets))
	seenSequence := make(map[uint64]struct{}, len(p.Tickets))
	keyLive := make(map[uint64]int, len(keys))
	var consumedCached uint64
	var revokedCached uint64
	var previousSequence uint64
	for i, ticket := range p.Tickets {
		if !validTicketID(ticket.ID) || !validSessionText(ticket.Session) {
			return nil, ErrBadSnapshot
		}
		if _, exists := entries[ticket.ID]; exists {
			return nil, ErrBadSnapshot
		}
		key := keys[ticket.Generation]
		if key == nil {
			return nil, ErrBadSnapshot
		}
		if ticket.Sequence == 0 || ticket.Sequence > p.Sequence {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := seenSequence[ticket.Sequence]; duplicate {
			return nil, ErrBadSnapshot
		}
		seenSequence[ticket.Sequence] = struct{}{}
		if i > 0 && ticket.Sequence <= previousSequence {
			return nil, ErrBadSnapshot
		}
		previousSequence = ticket.Sequence

		entries[ticket.ID] = ticket
		issueOrder = append(issueOrder, ticket.ID)
		if ticket.Consumed {
			consumedCached++
		}
		if ticket.Revoked {
			revokedCached++
		}
		if !ticket.Consumed && !ticket.Revoked && key.state != KeyRetired {
			keyLive[ticket.Generation]++
		}
	}
	for generation, key := range keys {
		if key.live != keyLive[generation] {
			return nil, ErrBadSnapshot
		}
	}
	if consumedCached > p.Stats.Redeemed || revokedCached > p.Stats.Revoked {
		return nil, ErrBadSnapshot
	}
	if p.Sequence != uint64(len(p.Tickets))+p.Stats.Evicted {
		return nil, ErrBadSnapshot
	}
	if p.Stats.Lookups < p.Stats.Redeemed+p.Stats.Reused {
		return nil, ErrBadSnapshot
	}

	return &SessionTicketCache{
		cfg:        p.Config,
		generation: p.Generation,
		sequence:   p.Sequence,
		keys:       keys,
		order:      order,
		entries:    entries,
		issueOrder: issueOrder,
		stats:      p.Stats,
	}, nil
}

// Restore validates a snapshot in full and only then replaces the cache state.
// A payload that is nil, truncated, corrupted or inconsistent is rejected with
// ErrBadSnapshot and leaves the cache atomically unchanged.
func (c *SessionTicketCache) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	restored, err := payload.buildRestoredCache()
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	c.cfg = restored.cfg
	c.generation = restored.generation
	c.sequence = restored.sequence
	c.keys = restored.keys
	c.order = restored.order
	c.entries = restored.entries
	c.issueOrder = restored.issueOrder
	c.stats = restored.stats
	c.mu.Unlock()
	return nil
}
