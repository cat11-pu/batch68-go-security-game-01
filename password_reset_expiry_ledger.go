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

// Errors reported while issuing, consuming, revoking and expiring reset
// tokens, moving accounts across their bounds and restoring a snapshot.
var (
	ErrInvalidAccount   = errors.New("password reset ledger: invalid account identifier")
	ErrInvalidToken     = errors.New("password reset ledger: invalid token")
	ErrInvalidCount     = errors.New("password reset ledger: invalid count")
	ErrTokenUnknown     = errors.New("password reset ledger: token unknown")
	ErrTokenConsumed    = errors.New("password reset ledger: token already consumed")
	ErrTokenRevoked     = errors.New("password reset ledger: token revoked")
	ErrTokenExpired     = errors.New("password reset ledger: token expired")
	ErrTokenSuperseded  = errors.New("password reset ledger: token superseded")
	ErrAccountUnknown   = errors.New("password reset ledger: account unknown")
	ErrAccountLive      = errors.New("password reset ledger: account still holds live tokens")
	ErrBudgetBelowUsage = errors.New("password reset ledger: ceiling below current usage")
	ErrBadConfig        = errors.New("password reset ledger: invalid configuration")
	ErrBadSnapshot      = errors.New("password reset ledger: malformed snapshot")
	ErrInconsistent     = errors.New("password reset ledger: internal accounting inconsistent")
)

// Token format and hard bounds of one ledger.
const (
	// TokenLength is the byte length of every issued token: lowercase
	// hexadecimal digits only.
	TokenLength = 32

	MinTokenTTL     = 1
	MaxTokenTTL     = 86400
	DefaultTokenTTL = 900

	DefaultMaxTokens = 50000
	MaxTotalTokens   = 1000000

	DefaultMaxPerAccount = 5
	MaxPerAccountTokens  = 1024

	DefaultSweepBatch = 4096
	MaxSweepBatch     = 65536

	MaxIssueBatch     = 256
	MaxAccountIDBytes = 64

	snapshotMagic   = "PWRL-RESET-LEDGER"
	snapshotVersion = 1
)

// Config bounds one reset ledger. TokenTTL is the number of logical ticks a
// token stays live after issue. MaxTokens is the ledger-wide ceiling on live
// tokens. MaxPerAccount is the per-account ceiling on live tokens.
// SweepBatch bounds how many terminal token shells one Sweep frees. A zero or
// negative value is replaced by the documented default by the constructor; the
// constructor clips a value above its hard bound, while Configure rejects such
// a value.
type Config struct {
	TokenTTL      int64
	MaxTokens     int
	MaxPerAccount int
	SweepBatch    int
}

// ResetState is the visible condition of one reset token.
type ResetState uint8

// Visible reset-token conditions.
const (
	ResetLive ResetState = iota + 1
	ResetConsumed
	ResetRevoked
	ResetExpired
	ResetSuperseded
)

// String returns the lower-case name of the state.
func (s ResetState) String() string {
	switch s {
	case ResetLive:
		return "live"
	case ResetConsumed:
		return "consumed"
	case ResetRevoked:
		return "revoked"
	case ResetExpired:
		return "expired"
	case ResetSuperseded:
		return "superseded"
	default:
		return "unknown"
	}
}

// ResetTicket is one successfully issued token. Sequence is the ledger-wide
// issue order starting at one; ExpiresAt is IssuedAt plus TokenTTL.
// Superseded is the number of live tokens that stopped being consumable while
// recording this token because a ceiling was reached.
type ResetTicket struct {
	Token      string
	Account    string
	Sequence   uint64
	IssuedAt   int64
	ExpiresAt  int64
	Superseded int
}

// TokenStatus is the visible view of one recorded token, including terminal
// tokens that are still retained. State is computed at the supplied instant:
// an unspent, unrevoked, unsuperseded token at or past its expiry is reported
// as expired.
type TokenStatus struct {
	Token     string
	Account   string
	State     ResetState
	Sequence  uint64
	IssuedAt  int64
	ExpiresAt int64
}

// AccountStamp aggregates the retained tokens of one account. Live counts the
// tokens that are still consumable; every other count is the number of
// retained tokens in that terminal condition. Issued is the total number of
// shells currently retained for the account, i.e. the sum of all five state
// buckets.
type AccountStamp struct {
	Account    string
	Issued     int
	Live       int
	Consumed   int
	Revoked    int
	Expired    int
	Superseded int
}

// SweepResult summarizes one Sweep. Freed counts the terminal token shells
// released by this call, Remaining counts the terminal shells left for a later
// call and Live is the number of consumable tokens afterwards.
type SweepResult struct {
	Freed     int
	Remaining int
	Live      int
}

// Stats is a point-in-time counter and gauge view of one ledger. Invalid
// counts structural rejections: an empty or over-long account identifier, a
// token that is not TokenLength lowercase hexadecimal bytes and a batch count
// outside its bounds. Inspected counts the token-store lookups performed by
// valid Inspect calls.
type Stats struct {
	Issued     uint64
	Consumed   uint64
	Replayed   uint64
	Revoked    uint64
	Expired    uint64
	Superseded uint64
	Swept      uint64
	Invalid    uint64
	Inspected  uint64
	Restores   uint64
	Live       int
	Accounts   int
	Capacity   int
	Sequence   uint64
}

// tokenEntry is the retained shell of one token. The ledger also keeps these
// entries in expiry order so a due batch is taken without scanning the store.
type tokenEntry struct {
	ticket ResetTicket
	state  ResetState
	acct   *accountEntry

	// Indexes of this entry inside the three heaps. -1 means the entry is not
	// currently a member of that heap. A live entry belongs to the expiry and
	// sequence heaps; a terminal entry belongs to the sweep heap.
	expIdx int
	seqIdx int
	swIdx  int

	// tokIdx is the entry's position inside its account's retained shell
	// slice, enabling O(1) swap removal during Sweep.
	tokIdx int
}

// accountEntry groups the retained tokens of one account and keeps the
// account-wide counters. tokens is the full retained shell set; its order is
// not meaningful after swap removals and AccountTokens sorts newest first.
// live is the exact set of currently consumable shells kept in issue order so
// its first element is the oldest live token of the account.
type accountEntry struct {
	stamp      AccountStamp
	tokens     []*tokenEntry
	live       []*tokenEntry
	lastActive uint64
}

// tokenHeap is a small index-aware min-heap over token entries. The ordering
// and index bookkeeping are injected so one implementation serves the expiry
// order (deadline then sequence), the ledger-wide live sequence order and the
// sweep order (issue sequence).
type tokenHeap struct {
	items  []*tokenEntry
	less   func(a, b *tokenEntry) bool
	setIdx func(e *tokenEntry, idx int)
}

func (h tokenHeap) Len() int { return len(h.items) }

func (h tokenHeap) Less(i, j int) bool { return h.less(h.items[i], h.items[j]) }

func (h tokenHeap) Swap(i, j int) {
	h.items[i], h.items[j] = h.items[j], h.items[i]
	h.setIdx(h.items[i], i)
	h.setIdx(h.items[j], j)
}

func (h *tokenHeap) Push(x any) {
	e := x.(*tokenEntry)
	h.setIdx(e, len(h.items))
	h.items = append(h.items, e)
}

func (h *tokenHeap) Pop() any {
	old := h.items
	n := len(old)
	e := old[n-1]
	old[n-1] = nil
	h.setIdx(e, -1)
	h.items = old[:n-1]
	return e
}

func expiryHeapLess(a, b *tokenEntry) bool {
	if a.ticket.ExpiresAt != b.ticket.ExpiresAt {
		return a.ticket.ExpiresAt < b.ticket.ExpiresAt
	}
	return a.ticket.Sequence < b.ticket.Sequence
}

func sequenceHeapLess(a, b *tokenEntry) bool {
	return a.ticket.Sequence < b.ticket.Sequence
}

// PasswordResetLedger owns one reset-token store, the account index over that
// store and the expiry order over the same tokens. Tokens are recorded with a
// ledger-wide issue sequence. The store, the account index and the expiry
// order share one ledger-wide live ceiling, one per-account live ceiling, one
// issue sequence and one clock domain.
type PasswordResetLedger struct {
	mu       sync.Mutex
	cfg      Config
	sequence uint64
	activity uint64
	tokens   map[string]*tokenEntry
	accounts map[string]*accountEntry
	expiry   tokenHeap
	seqLive  tokenHeap
	sweep    tokenHeap
	stats    Stats
}

// NewPasswordResetLedger returns a ready ledger. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewPasswordResetLedger(cfg Config) *PasswordResetLedger {
	cfg = normalizeResetConfig(cfg)
	return &PasswordResetLedger{
		cfg:      cfg,
		tokens:   make(map[string]*tokenEntry),
		accounts: make(map[string]*accountEntry),
		expiry: tokenHeap{
			less:   expiryHeapLess,
			setIdx: func(e *tokenEntry, idx int) { e.expIdx = idx },
		},
		seqLive: tokenHeap{
			less:   sequenceHeapLess,
			setIdx: func(e *tokenEntry, idx int) { e.seqIdx = idx },
		},
		sweep: tokenHeap{
			less:   sequenceHeapLess,
			setIdx: func(e *tokenEntry, idx int) { e.swIdx = idx },
		},
	}
}

// Config returns the effective configuration of the ledger.
func (l *PasswordResetLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. A ledger-wide ceiling below the current live token
// count is rejected with ErrBudgetBelowUsage. Retained tokens, accounts, the
// issue sequence and the counters are kept on success.
func (l *PasswordResetLedger) Configure(cfg Config) error {
	if err := validateConfigBounds(cfg); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stats.Live > cfg.MaxTokens {
		return ErrBudgetBelowUsage
	}
	if cfg.MaxPerAccount > cfg.MaxTokens {
		return ErrBadConfig
	}
	l.cfg = cfg
	return nil
}

// Issue validates the account identifier and records one token at the logical
// instant at. The token is TokenLength lowercase hexadecimal digits, unique in
// the ledger, with the next issue sequence and expiry at+TokenTTL. Expired
// live tokens are first recorded as expired. When the account already holds
// MaxPerAccount live tokens the oldest live token of that account is
// superseded; otherwise, when the whole ledger already holds MaxTokens live
// tokens, the oldest live token of the ledger is superseded. A superseded
// token stops being consumable and its shell stays retained until Sweep frees
// it.
func (l *PasswordResetLedger) Issue(account string, at int64) (ResetTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validAccountID(account) {
		l.stats.Invalid++
		return ResetTicket{}, ErrInvalidAccount
	}
	return l.issueLocked(account, at)
}

// IssueBatch validates the account identifier and the count before recording
// anything and then issues count tokens in order, each following the same
// expiry and supersession rules as a single issue. A count below one or above
// MaxIssueBatch is rejected with ErrInvalidCount. The returned tickets are in
// issue order.
func (l *PasswordResetLedger) IssueBatch(account string, count int, at int64) ([]ResetTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validAccountID(account) {
		l.stats.Invalid++
		return nil, ErrInvalidAccount
	}
	if count < 1 || count > MaxIssueBatch {
		l.stats.Invalid++
		return nil, ErrInvalidCount
	}
	tickets := make([]ResetTicket, 0, count)
	for i := 0; i < count; i++ {
		ticket, err := l.issueLocked(account, at)
		if err != nil {
			return nil, err
		}
		tickets = append(tickets, ticket)
	}
	return tickets, nil
}

// Consume validates one token and performs exactly one token-store lookup. A
// malformed token is rejected with ErrInvalidToken before the lookup. A token
// at or past its expiry becomes expired and is rejected with ErrTokenExpired.
// A consumed, revoked or superseded token is rejected with ErrTokenConsumed,
// ErrTokenRevoked or ErrTokenSuperseded respectively. A live token becomes
// consumed, every other live token of the same account becomes revoked and the
// ticket is returned; the token can never be consumed again.
func (l *PasswordResetLedger) Consume(token string, at int64) (ResetTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validTokenFormat(token) {
		l.stats.Invalid++
		return ResetTicket{}, ErrInvalidToken
	}
	l.advanceExpiryLocked(at)

	// The single token-store lookup of this decision.
	entry := l.tokens[token]
	if entry == nil {
		return ResetTicket{}, ErrTokenUnknown
	}
	switch entry.state {
	case ResetConsumed:
		l.stats.Replayed++
		return ResetTicket{}, ErrTokenConsumed
	case ResetRevoked:
		return ResetTicket{}, ErrTokenRevoked
	case ResetExpired:
		return ResetTicket{}, ErrTokenExpired
	case ResetSuperseded:
		return ResetTicket{}, ErrTokenSuperseded
	}
	if entry.ticket.ExpiresAt <= at {
		l.terminalizeLocked(entry, ResetExpired)
		return ResetTicket{}, ErrTokenExpired
	}

	// The state check and transition happen in the same critical section, so
	// concurrent submissions for the same token are linearized: exactly one
	// caller observes ResetLive and wins the consumption.
	l.terminalizeLocked(entry, ResetConsumed)

	siblings := make([]*tokenEntry, len(entry.acct.live))
	copy(siblings, entry.acct.live)
	for _, sibling := range siblings {
		if sibling.state == ResetLive {
			l.terminalizeLocked(sibling, ResetRevoked)
		}
	}
	l.touchAccountLocked(entry.acct)
	return entry.ticket, nil
}

// Inspect validates one token and reports its visible state after exactly one
// token-store lookup. A live token at or past its expiry is reported and
// recorded as expired. Inspecting never consumes a token.
func (l *PasswordResetLedger) Inspect(token string, at int64) (TokenStatus, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validTokenFormat(token) {
		l.stats.Invalid++
		return TokenStatus{}, ErrInvalidToken
	}
	l.stats.Inspected++
	l.advanceExpiryLocked(at)

	entry := l.tokens[token]
	if entry == nil {
		return TokenStatus{}, ErrTokenUnknown
	}
	return l.statusLocked(entry), nil
}

// Revoke marks one live token revoked and returns its ticket. The other tokens
// of the account are left untouched. A token at or past its expiry is rejected
// with ErrTokenExpired, a consumed token with ErrTokenConsumed, an already
// revoked token with ErrTokenRevoked and a superseded token with
// ErrTokenSuperseded. An unknown token is rejected with ErrTokenUnknown.
func (l *PasswordResetLedger) Revoke(token string, at int64) (ResetTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validTokenFormat(token) {
		l.stats.Invalid++
		return ResetTicket{}, ErrInvalidToken
	}
	l.advanceExpiryLocked(at)

	entry := l.tokens[token]
	if entry == nil {
		return ResetTicket{}, ErrTokenUnknown
	}
	switch entry.state {
	case ResetConsumed:
		return ResetTicket{}, ErrTokenConsumed
	case ResetRevoked:
		return ResetTicket{}, ErrTokenRevoked
	case ResetExpired:
		return ResetTicket{}, ErrTokenExpired
	case ResetSuperseded:
		return ResetTicket{}, ErrTokenSuperseded
	}
	if entry.ticket.ExpiresAt <= at {
		l.terminalizeLocked(entry, ResetExpired)
		return ResetTicket{}, ErrTokenExpired
	}
	l.terminalizeLocked(entry, ResetRevoked)
	l.touchAccountLocked(entry.acct)
	return entry.ticket, nil
}

// RevokeAccount revokes every live token of one account and reports how many
// were revoked. Tokens already consumed, revoked, superseded or expired are
// left untouched. An unknown account is rejected with ErrAccountUnknown; a
// known account without live tokens revokes zero tokens.
func (l *PasswordResetLedger) RevokeAccount(account string, at int64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.advanceExpiryLocked(at)
	acct := l.accounts[account]
	if acct == nil {
		return 0, ErrAccountUnknown
	}
	live := make([]*tokenEntry, len(acct.live))
	copy(live, acct.live)
	revoked := 0
	for _, entry := range live {
		if entry.state == ResetLive {
			l.terminalizeLocked(entry, ResetRevoked)
			revoked++
		}
	}
	if revoked > 0 {
		l.touchAccountLocked(acct)
	}
	return revoked, nil
}

// Expire records every live token whose expiry is at or before at as expired
// and reports how many were recorded. The token shells stay retained and keep
// occupying their account entries until Sweep frees them.
func (l *PasswordResetLedger) Expire(at int64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.advanceExpiryLocked(at), nil
}

// Sweep frees up to SweepBatch terminal token shells oldest issue order first.
// Only consumed, revoked, expired and superseded shells are freed; live tokens
// and account entries are kept even when an account becomes empty. The
// completed call reports the freed shells, the remaining terminal shells and
// the live count.
func (l *PasswordResetLedger) Sweep() (SweepResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	freed := 0
	for freed < l.cfg.SweepBatch && l.sweep.Len() > 0 {
		entry := heap.Pop(&l.sweep).(*tokenEntry)
		l.releaseShellLocked(entry)
		l.stats.Swept++
		freed++
	}
	return SweepResult{
		Freed:     freed,
		Remaining: l.sweep.Len(),
		Live:      l.stats.Live,
	}, nil
}

// NextExpiry returns the earliest expiry among live tokens and true, or zero
// and false when no live token exists. It does not change any state.
func (l *PasswordResetLedger) NextExpiry() (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for l.expiry.Len() > 0 {
		top := l.expiry.items[0]
		if top.state == ResetLive {
			return top.ticket.ExpiresAt, true
		}
		heap.Pop(&l.expiry)
	}
	return 0, false
}

// AccountReport returns the retained-token counters of one account. An unknown
// account is rejected with ErrAccountUnknown.
func (l *PasswordResetLedger) AccountReport(account string) (AccountStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	acct := l.accounts[account]
	if acct == nil {
		return AccountStamp{}, ErrAccountUnknown
	}
	return acct.stamp, nil
}

// RecentAccounts lists account stamps newest activity first. A limit below one
// returns an empty list.
func (l *PasswordResetLedger) RecentAccounts(limit int) ([]AccountStamp, error) {
	if limit < 1 {
		return []AccountStamp{}, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	type recentAccount struct {
		stamp      AccountStamp
		lastActive uint64
	}
	recent := make([]recentAccount, 0, len(l.accounts))
	for _, acct := range l.accounts {
		recent = append(recent, recentAccount{stamp: acct.stamp, lastActive: acct.lastActive})
	}
	sort.Slice(recent, func(i, j int) bool {
		if recent[i].lastActive != recent[j].lastActive {
			return recent[i].lastActive > recent[j].lastActive
		}
		return recent[i].stamp.Account < recent[j].stamp.Account
	})
	count := limit
	if count > len(recent) {
		count = len(recent)
	}
	stamps := make([]AccountStamp, 0, count)
	for i := 0; i < count; i++ {
		stamps = append(stamps, recent[i].stamp)
	}
	return stamps, nil
}

// AccountTokens lists the retained tokens of one account newest first,
// including terminal shells and reporting the state at the supplied instant. A
// limit below one returns an empty list; an unknown account is rejected with
// ErrAccountUnknown.
func (l *PasswordResetLedger) AccountTokens(account string, limit int, at int64) ([]TokenStatus, error) {
	if limit < 1 {
		return []TokenStatus{}, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.advanceExpiryLocked(at)
	acct := l.accounts[account]
	if acct == nil {
		return nil, ErrAccountUnknown
	}
	entries := make([]*tokenEntry, len(acct.tokens))
	copy(entries, acct.tokens)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ticket.Sequence > entries[j].ticket.Sequence
	})
	if limit < len(entries) {
		entries = entries[:limit]
	}
	statuses := make([]TokenStatus, 0, len(entries))
	for _, entry := range entries {
		statuses = append(statuses, l.statusLocked(entry))
	}
	return statuses, nil
}

// ForgetAccount removes one account and all of its retained token shells when
// the account has no live token and reports how many shells were freed. An
// account that still holds a live token is rejected with ErrAccountLive; an
// unknown account with ErrAccountUnknown.
func (l *PasswordResetLedger) ForgetAccount(account string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	acct := l.accounts[account]
	if acct == nil {
		return 0, ErrAccountUnknown
	}
	if acct.stamp.Live != 0 || len(acct.live) != 0 {
		return 0, ErrAccountLive
	}
	freed := len(acct.tokens)
	for _, entry := range acct.tokens {
		if entry.swIdx >= 0 {
			heap.Remove(&l.sweep, entry.swIdx)
		}
		delete(l.tokens, entry.ticket.Token)
	}
	delete(l.accounts, account)
	return freed, nil
}

// AccountCount returns the number of known accounts, including accounts that
// only retain terminal token shells.
func (l *PasswordResetLedger) AccountCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.accounts)
}

// LiveCount returns the number of consumable tokens.
func (l *PasswordResetLedger) LiveCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.Live
}

// RetainedCount returns the number of token shells still recorded, including
// consumed, revoked, expired and superseded shells that Sweep has not freed.
func (l *PasswordResetLedger) RetainedCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.tokens)
}

// Capacity returns the effective ledger-wide live ceiling.
func (l *PasswordResetLedger) Capacity() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.MaxTokens
}

// Sequence returns the issue sequence of the most recently issued token, zero
// when no token was ever issued.
func (l *PasswordResetLedger) Sequence() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sequence
}

// Stats returns the counters and current gauges of the ledger.
func (l *PasswordResetLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.Accounts = len(l.accounts)
	stats.Capacity = l.cfg.MaxTokens
	stats.Sequence = l.sequence
	return stats
}

// Verify checks that the token store, the expiry order, the account index and
// the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (l *PasswordResetLedger) Verify() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.sequence != l.stats.Issued {
		return ErrInconsistent
	}

	liveTotal := 0
	for token, entry := range l.tokens {
		if entry == nil || entry.ticket.Token != token {
			return ErrInconsistent
		}
		if !validTokenFormat(token) {
			return ErrInconsistent
		}
		if entry.acct == nil {
			return ErrInconsistent
		}
		acct := l.accounts[entry.ticket.Account]
		if acct == nil || acct != entry.acct || acct.stamp.Account != entry.ticket.Account {
			return ErrInconsistent
		}
		switch entry.state {
		case ResetLive:
			liveTotal++
		case ResetConsumed, ResetRevoked, ResetExpired, ResetSuperseded:
		default:
			return ErrInconsistent
		}
	}
	if l.stats.Live != liveTotal {
		return ErrInconsistent
	}

	for name, acct := range l.accounts {
		if acct.stamp.Account != name {
			return ErrInconsistent
		}
		var issued, live, consumed, revoked, expired, superseded int
		seen := make(map[*tokenEntry]struct{}, len(acct.tokens))
		for i, entry := range acct.tokens {
			if entry == nil || entry.acct != acct {
				return ErrInconsistent
			}
			if entry.tokIdx != i {
				return ErrInconsistent
			}
			if _, dup := seen[entry]; dup {
				return ErrInconsistent
			}
			seen[entry] = struct{}{}
			issued++
			switch entry.state {
			case ResetLive:
				live++
			case ResetConsumed:
				consumed++
			case ResetRevoked:
				revoked++
			case ResetExpired:
				expired++
			case ResetSuperseded:
				superseded++
			default:
				return ErrInconsistent
			}
		}
		want := AccountStamp{
			Account: name, Issued: issued, Live: live,
			Consumed: consumed, Revoked: revoked, Expired: expired, Superseded: superseded,
		}
		if acct.stamp != want {
			return ErrInconsistent
		}
		if len(acct.live) != live {
			return ErrInconsistent
		}
		for _, entry := range acct.live {
			if entry.state != ResetLive {
				return ErrInconsistent
			}
		}
	}

	if err := checkTokenHeap(&l.expiry, func(e *tokenEntry) int { return e.expIdx }, true); err != nil {
		return err
	}
	if err := checkTokenHeap(&l.seqLive, func(e *tokenEntry) int { return e.seqIdx }, true); err != nil {
		return err
	}
	if err := checkTokenHeap(&l.sweep, func(e *tokenEntry) int { return e.swIdx }, false); err != nil {
		return err
	}
	if l.expiry.Len() != liveTotal || l.seqLive.Len() != liveTotal {
		return ErrInconsistent
	}
	terminalTotal := len(l.tokens) - liveTotal
	if l.sweep.Len() != terminalTotal {
		return ErrInconsistent
	}
	return nil
}

func checkTokenHeap(h *tokenHeap, indexOf func(*tokenEntry) int, liveOnly bool) error {
	for i, entry := range h.items {
		if entry == nil {
			return ErrInconsistent
		}
		if indexOf(entry) != i {
			return ErrInconsistent
		}
		if liveOnly && entry.state != ResetLive {
			return ErrInconsistent
		}
		if !liveOnly && entry.state == ResetLive {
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

// Snapshot returns one opaque, self-contained image of the ledger: the
// effective configuration, the issue sequence, every retained token shell,
// every account with its counters, the expiry order and the counters of the
// ledger. A ledger restored from the image answers every check and continues
// every issue, consumption and expiry exactly like the source ledger.
func (l *PasswordResetLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	image := snapshotImage{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Config:   l.cfg,
		Sequence: l.sequence,
		Activity: l.activity,
		Stats:    l.stats,
		Accounts: make([]snapshotAccount, 0, len(l.accounts)),
		Tokens:   make([]snapshotToken, 0, len(l.tokens)),
	}

	names := make([]string, 0, len(l.accounts))
	for name := range l.accounts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		acct := l.accounts[name]
		image.Accounts = append(image.Accounts, snapshotAccount{
			Stamp:      acct.stamp,
			LastActive: acct.lastActive,
		})
	}

	entries := make([]*tokenEntry, 0, len(l.tokens))
	for _, entry := range l.tokens {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ticket.Sequence < entries[j].ticket.Sequence
	})
	for _, entry := range entries {
		ticket := entry.ticket
		image.Tokens = append(image.Tokens, snapshotToken{
			Token:      ticket.Token,
			Account:    ticket.Account,
			Sequence:   ticket.Sequence,
			IssuedAt:   ticket.IssuedAt,
			ExpiresAt:  ticket.ExpiresAt,
			Superseded: ticket.Superseded,
			State:      entry.state,
		})
	}

	data, err := json.Marshal(&image)
	if err != nil {
		return nil, fmt.Errorf("password reset ledger: encode snapshot: %w", err)
	}
	return data, nil
}

// Restore validates a snapshot in full and only then replaces the ledger
// state. A nil, truncated, corrupted or internally inconsistent image is
// rejected with ErrBadSnapshot and leaves the ledger unchanged.
func (l *PasswordResetLedger) Restore(data []byte) error {
	image, err := decodeSnapshotImage(data)
	if err != nil {
		return ErrBadSnapshot
	}
	restored, err := buildRestoredLedger(image)
	if err != nil {
		return ErrBadSnapshot
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = restored.cfg
	l.sequence = restored.sequence
	l.activity = restored.activity
	l.stats = restored.stats
	l.stats.Restores = restored.stats.Restores + 1
	l.tokens = restored.tokens
	l.accounts = restored.accounts
	l.expiry = restored.expiry
	l.seqLive = restored.seqLive
	l.sweep = restored.sweep
	return nil
}

// snapshotImage is the self-contained frozen form of the ledger.
type snapshotImage struct {
	Magic    string            `json:"magic"`
	Version  int               `json:"version"`
	Config   Config            `json:"config"`
	Sequence uint64            `json:"sequence"`
	Activity uint64            `json:"activity"`
	Stats    Stats             `json:"stats"`
	Accounts []snapshotAccount `json:"accounts"`
	Tokens   []snapshotToken   `json:"tokens"`
}

type snapshotAccount struct {
	Stamp      AccountStamp `json:"stamp"`
	LastActive uint64       `json:"last_active"`
}

type snapshotToken struct {
	Token      string     `json:"token"`
	Account    string     `json:"account"`
	Sequence   uint64     `json:"sequence"`
	IssuedAt   int64      `json:"issued_at"`
	ExpiresAt  int64      `json:"expires_at"`
	Superseded int        `json:"superseded"`
	State      ResetState `json:"state"`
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

// buildRestoredLedger parses and cross-checks an image into fresh indexes. It
// never touches the receiving ledger, so a rejected image leaves the live
// state untouched.
func buildRestoredLedger(image *snapshotImage) (*PasswordResetLedger, error) {
	if err := validateResetConfig(image.Config); err != nil {
		return nil, err
	}
	if image.Sequence != image.Stats.Issued {
		return nil, ErrInconsistent
	}

	restored := NewPasswordResetLedger(image.Config)
	restored.sequence = image.Sequence
	restored.activity = image.Activity
	restored.stats = image.Stats

	accounts := make(map[string]*accountEntry, len(image.Accounts))
	for _, record := range image.Accounts {
		name := record.Stamp.Account
		if !validAccountID(name) {
			return nil, ErrInconsistent
		}
		if _, duplicate := accounts[name]; duplicate {
			return nil, ErrInconsistent
		}
		acct := &accountEntry{stamp: record.Stamp, lastActive: record.LastActive}
		accounts[name] = acct
		restored.accounts[name] = acct
	}

	seenTokens := make(map[string]struct{}, len(image.Tokens))
	seenSequences := make(map[uint64]struct{}, len(image.Tokens))
	liveTotal := 0

	for _, record := range image.Tokens {
		if !validTokenFormat(record.Token) || !validAccountID(record.Account) {
			return nil, ErrInconsistent
		}
		if record.State < ResetLive || record.State > ResetSuperseded {
			return nil, ErrInconsistent
		}
		if record.Sequence == 0 || record.Sequence > image.Sequence {
			return nil, ErrInconsistent
		}
		if record.ExpiresAt != record.IssuedAt+image.Config.TokenTTL {
			return nil, ErrInconsistent
		}
		if _, duplicate := seenTokens[record.Token]; duplicate {
			return nil, ErrInconsistent
		}
		if _, duplicate := seenSequences[record.Sequence]; duplicate {
			return nil, ErrInconsistent
		}
		acct := accounts[record.Account]
		if acct == nil {
			return nil, ErrInconsistent
		}
		seenTokens[record.Token] = struct{}{}
		seenSequences[record.Sequence] = struct{}{}

		entry := &tokenEntry{
			ticket: ResetTicket{
				Token:      record.Token,
				Account:    record.Account,
				Sequence:   record.Sequence,
				IssuedAt:   record.IssuedAt,
				ExpiresAt:  record.ExpiresAt,
				Superseded: record.Superseded,
			},
			state:  record.State,
			acct:   acct,
			expIdx: -1,
			seqIdx: -1,
			swIdx:  -1,
		}
		restored.tokens[record.Token] = entry
		entry.tokIdx = len(acct.tokens)
		acct.tokens = append(acct.tokens, entry)
		if record.State == ResetLive {
			liveTotal++
			acct.live = append(acct.live, entry)
		}
	}

	for name, acct := range restored.accounts {
		var issued, live, consumed, revoked, expired, superseded int
		for _, entry := range acct.tokens {
			issued++
			switch entry.state {
			case ResetLive:
				live++
			case ResetConsumed:
				consumed++
			case ResetRevoked:
				revoked++
			case ResetExpired:
				expired++
			case ResetSuperseded:
				superseded++
			default:
				return nil, ErrInconsistent
			}
		}
		want := AccountStamp{
			Account:    name,
			Issued:     issued,
			Live:       live,
			Consumed:   consumed,
			Revoked:    revoked,
			Expired:    expired,
			Superseded: superseded,
		}
		if acct.stamp != want {
			return nil, ErrInconsistent
		}
	}
	if liveTotal != image.Stats.Live {
		return nil, ErrInconsistent
	}

	for _, entry := range restored.tokens {
		switch entry.state {
		case ResetLive:
			heap.Push(&restored.expiry, entry)
			heap.Push(&restored.seqLive, entry)
		default:
			heap.Push(&restored.sweep, entry)
		}
	}
	return restored, nil
}

// issueLocked records one token. The caller holds l.mu.
func (l *PasswordResetLedger) issueLocked(account string, at int64) (ResetTicket, error) {
	acct := l.accounts[account]
	if acct == nil {
		acct = &accountEntry{stamp: AccountStamp{Account: account}}
		l.accounts[account] = acct
	}

	superseded := 0
	switch {
	case len(acct.live) >= l.cfg.MaxPerAccount:
		// Per-account ceiling takes precedence over the ledger-wide one.
		l.terminalizeLocked(acct.live[0], ResetSuperseded)
		superseded++
	case l.stats.Live >= l.cfg.MaxTokens:
		oldest := l.seqLive.items[0]
		l.terminalizeLocked(oldest, ResetSuperseded)
		superseded++
	}

	token, err := l.generateTokenLocked()
	if err != nil {
		return ResetTicket{}, err
	}

	l.sequence++
	sequence := l.sequence
	ticket := ResetTicket{
		Token:      token,
		Account:    acct.stamp.Account,
		Sequence:   sequence,
		IssuedAt:   at,
		ExpiresAt:  at + l.cfg.TokenTTL,
		Superseded: superseded,
	}
	entry := &tokenEntry{
		ticket: ticket,
		state:  ResetLive,
		acct:   acct,
		expIdx: -1,
		seqIdx: -1,
		swIdx:  -1,
	}
	l.tokens[token] = entry
	entry.tokIdx = len(acct.tokens)
	acct.tokens = append(acct.tokens, entry)
	acct.live = append(acct.live, entry)
	acct.stamp.Issued++
	acct.stamp.Live++
	l.stats.Issued++
	l.stats.Live++
	l.touchAccountLocked(acct)

	heap.Push(&l.expiry, entry)
	heap.Push(&l.seqLive, entry)
	return ticket, nil
}

// generateTokenLocked returns a fresh ledger-unique 32-char lowercase hex
// token. The uniqueness check is the single token-store lookup on issue.
func (l *PasswordResetLedger) generateTokenLocked() (string, error) {
	var random [16]byte
	var encoded [TokenLength]byte
	for {
		if _, err := rand.Read(random[:]); err != nil {
			return "", fmt.Errorf("password reset ledger: generate token: %w", err)
		}
		hex.Encode(encoded[:], random[:])
		token := string(encoded[:])
		if _, exists := l.tokens[token]; !exists {
			return token, nil
		}
	}
}

// terminalizeLocked moves one live shell into a terminal state and keeps every
// index, counter and the sweep order consistent. The caller holds l.mu and
// entry.state must be ResetLive.
func (l *PasswordResetLedger) terminalizeLocked(entry *tokenEntry, state ResetState) {
	if entry.state != ResetLive {
		return
	}
	entry.state = state
	acct := entry.acct

	acct.stamp.Live--
	l.stats.Live--
	switch state {
	case ResetConsumed:
		acct.stamp.Consumed++
		l.stats.Consumed++
	case ResetRevoked:
		acct.stamp.Revoked++
		l.stats.Revoked++
	case ResetExpired:
		acct.stamp.Expired++
		l.stats.Expired++
	case ResetSuperseded:
		acct.stamp.Superseded++
		l.stats.Superseded++
	}

	if entry.expIdx >= 0 {
		heap.Remove(&l.expiry, entry.expIdx)
	}
	if entry.seqIdx >= 0 {
		heap.Remove(&l.seqLive, entry.seqIdx)
	}
	acct.removeLive(entry)
	heap.Push(&l.sweep, entry)
}

// releaseShellLocked drops one swept shell from the store and the account
// index and adjusts the retained-account counters. The caller has already
// removed the entry from the sweep heap.
func (l *PasswordResetLedger) releaseShellLocked(entry *tokenEntry) {
	acct := entry.acct
	delete(l.tokens, entry.ticket.Token)
	acct.removeToken(entry)
	acct.stamp.Issued--
	switch entry.state {
	case ResetConsumed:
		acct.stamp.Consumed--
	case ResetRevoked:
		acct.stamp.Revoked--
	case ResetExpired:
		acct.stamp.Expired--
	case ResetSuperseded:
		acct.stamp.Superseded--
	}
}

// advanceExpiryLocked records every live token whose deadline is at or before
// at. The expiry heap is ordered by deadline, so only the due prefix is
// touched; the returned count is the number of newly expired tokens.
func (l *PasswordResetLedger) advanceExpiryLocked(at int64) int {
	expired := 0
	for l.expiry.Len() > 0 {
		top := l.expiry.items[0]
		if top.ticket.ExpiresAt > at {
			break
		}
		heap.Pop(&l.expiry)
		if top.state == ResetLive {
			l.terminalizeLocked(top, ResetExpired)
			expired++
		}
	}
	return expired
}

func (l *PasswordResetLedger) statusLocked(entry *tokenEntry) TokenStatus {
	return TokenStatus{
		Token:     entry.ticket.Token,
		Account:   entry.ticket.Account,
		State:     entry.state,
		Sequence:  entry.ticket.Sequence,
		IssuedAt:  entry.ticket.IssuedAt,
		ExpiresAt: entry.ticket.ExpiresAt,
	}
}

func (l *PasswordResetLedger) touchAccountLocked(acct *accountEntry) {
	l.activity++
	acct.lastActive = l.activity
}

func (a *accountEntry) removeLive(target *tokenEntry) {
	for i, entry := range a.live {
		if entry == target {
			n := len(a.live)
			copy(a.live[i:n-1], a.live[i+1:n])
			a.live[n-1] = nil
			a.live = a.live[:n-1]
			return
		}
	}
}

// removeToken detaches one shell from the account slice in O(1) by swapping
// the last element into the freed slot and repairing the moved entry index.
func (a *accountEntry) removeToken(target *tokenEntry) {
	i := target.tokIdx
	last := len(a.tokens) - 1
	if i < 0 || i > last || a.tokens[i] != target {
		return
	}
	if i != last {
		moved := a.tokens[last]
		a.tokens[i] = moved
		moved.tokIdx = i
	}
	a.tokens[last] = nil
	a.tokens = a.tokens[:last]
	target.tokIdx = -1
}

// validAccountID reports whether account is a non-empty identifier within
// MaxAccountIDBytes that contains no Unicode whitespace or control character.
func validAccountID(account string) bool {
	if len(account) == 0 || len(account) > MaxAccountIDBytes {
		return false
	}
	for _, r := range account {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validTokenFormat reports whether token is exactly TokenLength lowercase
// hexadecimal bytes.
func validTokenFormat(token string) bool {
	if len(token) != TokenLength {
		return false
	}
	for i := 0; i < TokenLength; i++ {
		c := token[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// normalizeResetConfig clips a configuration into the documented bounds.
func normalizeResetConfig(cfg Config) Config {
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
	if cfg.MaxPerAccount <= 0 {
		cfg.MaxPerAccount = DefaultMaxPerAccount
	}
	if cfg.MaxPerAccount > MaxPerAccountTokens {
		cfg.MaxPerAccount = MaxPerAccountTokens
	}
	if cfg.MaxPerAccount > cfg.MaxTokens {
		cfg.MaxPerAccount = cfg.MaxTokens
	}
	if cfg.SweepBatch <= 0 {
		cfg.SweepBatch = DefaultSweepBatch
	}
	if cfg.SweepBatch > MaxSweepBatch {
		cfg.SweepBatch = MaxSweepBatch
	}
	return cfg
}

// validateConfigBounds reports whether every field is inside its hard bound.
func validateConfigBounds(cfg Config) error {
	if cfg.TokenTTL < MinTokenTTL || cfg.TokenTTL > MaxTokenTTL {
		return ErrBadConfig
	}
	if cfg.MaxTokens < 1 || cfg.MaxTokens > MaxTotalTokens {
		return ErrBadConfig
	}
	if cfg.MaxPerAccount < 1 || cfg.MaxPerAccount > MaxPerAccountTokens {
		return ErrBadConfig
	}
	if cfg.SweepBatch < 1 || cfg.SweepBatch > MaxSweepBatch {
		return ErrBadConfig
	}
	return nil
}

// validateResetConfig reports whether a configuration is inside the hard
// bounds, including the per-account ceiling never exceeding the ledger-wide
// ceiling.
func validateResetConfig(cfg Config) error {
	if err := validateConfigBounds(cfg); err != nil {
		return err
	}
	if cfg.MaxPerAccount > cfg.MaxTokens {
		return ErrBadConfig
	}
	return nil
}
