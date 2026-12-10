package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the BPF token delegation ledger.
var (
	ErrConfig              = errors.New("invalid token config")
	ErrArgument            = errors.New("invalid token argument")
	ErrUnknownMount        = errors.New("unknown bpf mount")
	ErrDuplicateMount      = errors.New("bpf mount already registered")
	ErrMountLimit          = errors.New("bpf mount table full")
	ErrUnknownToken        = errors.New("unknown bpf token")
	ErrTokenLimit          = errors.New("token table full")
	ErrTokenRevoked        = errors.New("bpf token was revoked")
	ErrPermissionLimit     = errors.New("permission table full")
	ErrDuplicatePermission = errors.New("permission already granted")
	ErrUnknownPermission   = errors.New("permission is not carried")
	ErrPermissionDenied    = errors.New("permission is not granted")
	ErrStaleGeneration     = errors.New("stale mount generation")
	ErrStaleRevision       = errors.New("stale token revision")
	ErrMountGeneration     = errors.New("token predates the current mount generation")
	ErrUnknownTicket       = errors.New("unknown swap ticket")
	ErrDuplicateTicket     = errors.New("mount already has a pending swap")
	ErrTicketClosed        = errors.New("swap ticket already closed")
	ErrSnapshot            = errors.New("malformed token snapshot")
	ErrInvariant           = errors.New("token ledger invariant violated")
)

// Config bounds one BPF token delegation ledger. Every bound must be positive.
type Config struct {
	MaxMounts         int // bpf mounts that may be registered at once
	MaxTokensPerMount int // live tokens one mount may carry
	MaxPermissions    int // permissions one token may carry
	MaxScan           int // entries one operation may inspect
}

// MountView reports one registered bpf mount.
type MountView struct {
	Mount      string
	Path       string
	Generation uint64
	Tokens     int
}

// TokenView reports one issued token.
type TokenView struct {
	Token           string
	Mount           string
	Permissions     []string
	Revoked         bool
	MountGeneration uint64
	Revision        uint64
}

// IssueReceipt is the outcome of one accepted token issuance.
type IssueReceipt struct {
	Token           string
	Mount           string
	Permissions     []string
	MountGeneration uint64
	Revision        uint64
	Scanned         int
	Ledger          uint64
}

// UseReceipt is the outcome of one accepted token use.
type UseReceipt struct {
	Token           string
	Permission      string
	Allowed         bool
	Cached          bool
	TokenRevision   uint64
	MountGeneration uint64
	Scanned         int
	Ledger          uint64
}

// RevokeReceipt is the outcome of one accepted token revocation.
type RevokeReceipt struct {
	Token       string
	Mount       string
	Revoked     bool
	Permissions int
	Revision    uint64
	Scanned     int
	Ledger      uint64
}

// PermissionReceipt is the outcome of one accepted permission change.
type PermissionReceipt struct {
	Token       string
	Permission  string
	Granted     bool
	Permissions int
	Revision    uint64
	Scanned     int
	Ledger      uint64
}

// SwapTicket is one open mount-swap ceremony.
type SwapTicket struct {
	Ticket     string
	Mount      string
	FromPath   string
	ToPath     string
	Generation uint64
}

// SwapReport describes one confirmed mount swap.
type SwapReport struct {
	Mount       string
	FromPath    string
	ToPath      string
	Generation  uint64
	Tokens      int
	Invalidated int
	Scanned     int
	Ledger      uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Mounts      int
	Tokens      int
	LiveTokens  int
	Permissions int
	Delegations int
	Pending     int
	Revision    uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Added        int64
	Issued       int64
	RevokedToken int64
	RevokedPerm  int64
	GrantedPerm  int64
	Decisions    int64
	CacheHits    int64
	Swaps        int64
	Tickets      int64
	Aborts       int64
	Rejected     int64
	Restores     int64
	Scanned      int
	Mounts       int
	Tokens       int
	LiveTokens   int
	Permissions  int
	Delegations  int
	Revision     uint64
}

// mountRow keeps one bpf mount and its current generation.
type mountRow struct {
	mount      string
	path       string
	generation uint64
	live       int
}

// tokenRow keeps one issued token and its current permission set.
type tokenRow struct {
	token    string
	mount    string
	perms    map[string]struct{}
	revoked  bool
	mountGen uint64
	revision uint64
}

// delegationRow is the cached grant of one token. One delegation covers every
// permission the token carried when it was captured.
type delegationRow struct {
	revision uint64
	mountGen uint64
}

// swapRow is one mount-swap ceremony.
type swapRow struct {
	ticket     string
	mount      string
	fromPath   string
	toPath     string
	generation uint64
	open       bool
}

// BPFTokenDelegation arbitrates the bpf mount table and the token delegations.
// The mount side keeps mounts, their generation and their live tokens; the
// token side keeps issued tokens, their permission sets, revocations and the
// cached delegations. Both sides share one mount cap, one token cap, one
// permission cap, one ledger revision and one set of counters.
type BPFTokenDelegation struct {
	cfg Config

	mu          sync.Mutex
	ledger      uint64
	mounts      map[string]*mountRow
	tokens      map[string]*tokenRow
	delegations map[string]delegationRow
	tickets     map[string]*swapRow
	pending     map[string]string
	nextToken   uint64
	nextTicket  uint64
	lastUse     UseReceipt
	lastSwap    SwapReport
	stats       Stats
}

// NewBPFTokenDelegation builds an empty ledger with the given bounds.
func NewBPFTokenDelegation(cfg Config) *BPFTokenDelegation {
	return &BPFTokenDelegation{
		cfg:         cfg,
		mounts:      make(map[string]*mountRow),
		tokens:      make(map[string]*tokenRow),
		delegations: make(map[string]delegationRow),
		tickets:     make(map[string]*swapRow),
		pending:     make(map[string]string),
	}
}

// Config returns the bounds the ledger was built with.
func (b *BPFTokenDelegation) Config() Config {
	return b.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the mounts, live tokens or permissions the
// ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (b *BPFTokenDelegation) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (b *BPFTokenDelegation) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ledger
}

// MountCount reports how many mounts are registered.
func (b *BPFTokenDelegation) MountCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.mounts)
}

// Mounts lists the registered mounts in ascending identifier order.
func (b *BPFTokenDelegation) Mounts() []MountView {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([]string, 0, len(b.mounts))
	for id := range b.mounts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]MountView, 0, len(ids))
	for _, id := range ids {
		views = append(views, b.mountView(b.mounts[id]))
	}
	return views
}

// Mount reports one registered mount. Generation is the current mount
// generation.
func (b *BPFTokenDelegation) Mount(mountID string) (MountView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.mounts[mountID]
	if !ok {
		return MountView{}, false
	}
	return b.mountView(row), true
}

// Token reports one issued token. Revision is the token revision and
// MountGeneration the mount generation the token was issued against.
func (b *BPFTokenDelegation) Token(tokenID string) (TokenView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.tokens[tokenID]
	if !ok {
		return TokenView{}, false
	}
	return b.tokenView(row), true
}

// Tokens lists the live token identifiers of one mount in ascending order.
func (b *BPFTokenDelegation) Tokens(mountID string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0)
	for id, row := range b.tokens {
		if row.mount == mountID && !row.revoked {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// TokenCount reports how many live tokens one mount carries.
func (b *BPFTokenDelegation) TokenCount(mountID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.mounts[mountID]
	if !ok {
		return 0
	}
	return row.live
}

// Permissions lists, in ascending order, the permissions one token currently
// carries.
func (b *BPFTokenDelegation) Permissions(tokenID string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.tokens[tokenID]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(row.perms))
	for perm := range row.perms {
		out = append(out, perm)
	}
	sort.Strings(out)
	return out
}

// DelegationCount reports how many delegations are currently cached.
func (b *BPFTokenDelegation) DelegationCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.delegations)
}

// PendingSwap reports the open swap ticket of one mount.
func (b *BPFTokenDelegation) PendingSwap(mountID string) (SwapTicket, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ticketID, ok := b.pending[mountID]
	if !ok {
		return SwapTicket{}, false
	}
	row, ok := b.tickets[ticketID]
	if !ok || !row.open {
		return SwapTicket{}, false
	}
	return SwapTicket{
		Ticket:     row.ticket,
		Mount:      row.mount,
		FromPath:   row.fromPath,
		ToPath:     row.toPath,
		Generation: row.generation,
	}, true
}

// AddMount registers one bpf mount. The identifier and the path must be
// non-empty, the identifier must be unique and the mount table must still have
// room. A new mount starts at generation zero with no tokens.
func (b *BPFTokenDelegation) AddMount(mountID, path string) (MountView, error) {
	return MountView{}, errNotImplemented
}

// IssueToken issues one token against one mount. The expected generation must
// equal the current mount generation; a stale generation is rejected with
// ErrStaleGeneration. The permission list must be non-empty, must not repeat a
// permission and must fit the permission bound. A new token starts at revision
// zero, records the mount generation it was issued against and reports the new
// token revision in the receipt.
func (b *BPFTokenDelegation) IssueToken(mountID string, permissions []string, expected uint64) (IssueReceipt, error) {
	return IssueReceipt{}, errNotImplemented
}

// UseToken arbitrates one permission of one token. A revoked token is rejected
// with ErrTokenRevoked, a token issued against an older mount generation with
// ErrMountGeneration, and a permission the token does not carry with
// ErrPermissionDenied. A token's grant is cached as one unit: the first
// arbitration captures the token revision and mount generation, and later
// arbitrations reuse the delegation while both are still current. The receipt's
// TokenRevision and MountGeneration are the values the grant was validated
// against.
func (b *BPFTokenDelegation) UseToken(tokenID, permission string) (UseReceipt, error) {
	return UseReceipt{}, errNotImplemented
}

// RevokeToken revokes one whole token. The expected revision must equal the
// current token revision. An accepted revocation retires the token, drops its
// cached delegation, releases its slot on the mount and advances the ledger. The
// receipt's Revision is the token revision after the revocation.
func (b *BPFTokenDelegation) RevokeToken(tokenID string, expected uint64) (RevokeReceipt, error) {
	return RevokeReceipt{}, errNotImplemented
}

// RevokePermission drops one permission from one token. The expected revision
// must equal the current token revision and the permission must currently be
// carried. An accepted change advances the token revision and drops the cached
// delegation. The receipt's Revision is the token revision after the change.
func (b *BPFTokenDelegation) RevokePermission(tokenID, permission string, expected uint64) (PermissionReceipt, error) {
	return PermissionReceipt{}, errNotImplemented
}

// GrantPermission adds one permission to one token. The expected revision must
// equal the current token revision, the permission must not already be carried
// and the permission bound must still have room. The receipt's Revision is the
// token revision after the change.
func (b *BPFTokenDelegation) GrantPermission(tokenID, permission string, expected uint64) (PermissionReceipt, error) {
	return PermissionReceipt{}, errNotImplemented
}

// BeginMountSwap opens one mount-swap ceremony. The ticket records the current
// path and generation. One mount may carry at most one open ticket. The ticket's
// Generation is the mount generation at open time.
func (b *BPFTokenDelegation) BeginMountSwap(mountID, newPath string) (SwapTicket, error) {
	return SwapTicket{}, errNotImplemented
}

// ConfirmMountSwap completes one swap ceremony. The ticket must still be open,
// the mount must still exist and the mount generation must still equal the
// generation captured at open time; a mount that changed in between is rejected
// with ErrStaleGeneration. An accepted swap installs the new path, advances the
// mount generation and drops every delegation of the mount, so tokens issued
// against the old generation no longer authorize use. The report's Generation is
// the mount generation after the swap.
func (b *BPFTokenDelegation) ConfirmMountSwap(ticketID string) (SwapReport, error) {
	return SwapReport{}, errNotImplemented
}

// AbortMountSwap closes one open swap ticket without touching the mount.
func (b *BPFTokenDelegation) AbortMountSwap(ticketID string) error {
	return errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (b *BPFTokenDelegation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, ledger
// revision, mounts, tokens, permission sets, mount generations, swap tickets
// and counters are restored together; a malformed payload is rejected without
// changing the current ledger.
func (b *BPFTokenDelegation) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (b *BPFTokenDelegation) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger. Delegations counts the cached token
// grants currently held.
func (b *BPFTokenDelegation) Summary() Summary {
	b.mu.Lock()
	defer b.mu.Unlock()
	summary := Summary{
		Mounts:      len(b.mounts),
		Tokens:      len(b.tokens),
		Delegations: len(b.delegations),
		Pending:     len(b.pending),
		Revision:    b.ledger,
	}
	for _, row := range b.tokens {
		summary.Permissions += len(row.perms)
		if !row.revoked {
			summary.LiveTokens++
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (b *BPFTokenDelegation) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	stats := b.stats
	stats.Mounts = len(b.mounts)
	stats.Tokens = len(b.tokens)
	stats.LiveTokens = 0
	stats.Permissions = 0
	for _, row := range b.tokens {
		stats.Permissions += len(row.perms)
		if !row.revoked {
			stats.LiveTokens++
		}
	}
	stats.Delegations = len(b.delegations)
	stats.Revision = b.ledger
	return stats
}

// LastUse reports the most recent accepted token use.
func (b *BPFTokenDelegation) LastUse() UseReceipt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastUse
}

// LastSwap reports the most recent confirmed mount swap.
func (b *BPFTokenDelegation) LastSwap() SwapReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastSwap
}

func (b *BPFTokenDelegation) mountView(row *mountRow) MountView {
	return MountView{Mount: row.mount, Path: row.path, Generation: row.generation, Tokens: row.live}
}

func (b *BPFTokenDelegation) tokenView(row *tokenRow) TokenView {
	perms := make([]string, 0, len(row.perms))
	for perm := range row.perms {
		perms = append(perms, perm)
	}
	sort.Strings(perms)
	return TokenView{
		Token:           row.token,
		Mount:           row.mount,
		Permissions:     perms,
		Revoked:         row.revoked,
		MountGeneration: row.mountGen,
		Revision:        row.revision,
	}
}
