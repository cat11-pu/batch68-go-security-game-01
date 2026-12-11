package task

import (
	"errors"
	"sort"
	"strconv"
	"sync"
)

// errNotImplemented marks operations that are not part of the completed ledger.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the projection broker.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrAccountExists     = errors.New("service account already admitted")
	ErrAccountUnknown    = errors.New("service account not admitted")
	ErrAccountSuspended  = errors.New("service account suspended")
	ErrAccountClosed     = errors.New("service account closed")
	ErrAccountCap        = errors.New("service account capacity exhausted")
	ErrAudienceExists    = errors.New("audience already granted")
	ErrAudienceUnknown   = errors.New("audience not granted")
	ErrAudienceWithdrawn = errors.New("audience withdrawn")
	ErrAudienceCap       = errors.New("audience capacity exhausted")
	ErrBindingExists     = errors.New("binding already projected")
	ErrBindingUnknown    = errors.New("binding not found")
	ErrBindingReleased   = errors.New("binding released")
	ErrBindingCap        = errors.New("binding capacity exhausted")
	ErrEpochMismatch     = errors.New("binding epoch is no longer current")
	ErrTokenExists       = errors.New("an active token already exists for this audience and epoch")
	ErrTokenUnknown      = errors.New("token not found")
	ErrTokenRevoked      = errors.New("token revoked")
	ErrTokenExpired      = errors.New("token expired")
	ErrTokenCap          = errors.New("token capacity exhausted")
	ErrAudienceMismatch  = errors.New("token audience mismatch")
	ErrBadProjection     = errors.New("malformed projection state")
)

// Account, audience grant, binding and token states kept by the broker.
const (
	AccountAdmitted   = "admitted"
	AccountSuspended  = "suspended"
	AccountClosed     = "closed"
	AudienceGranted   = "granted"
	AudienceWithdrawn = "withdrawn"
	BindingProjected  = "projected"
	BindingRotated    = "rotated"
	BindingReleased   = "released"
	TokenMinted       = "minted"
	TokenStale        = "stale"
	TokenRevoked      = "revoked"
	TokenExpired      = "expired"
)

// ProjectionLimits bounds one projected token broker. MaxBindingsPerAccount is
// the number of node bindings one service account may hold, MaxTokensPerBinding
// the live tokens one binding may carry, and MaxTTL the longest audience
// lifetime the broker accepts.
type ProjectionLimits struct {
	MaxAccounts           int
	MaxAudiences          int
	MaxBindingsPerAccount int
	MaxTokensPerBinding   int
	MaxTTL                int
}

// AccountView is the externally visible state of one admitted service account.
type AccountView struct {
	Name      string
	Namespace string
	State     string
	Bindings  int
	Tokens    int
}

// AudienceGrantView is the externally visible state of one audience grant.
type AudienceGrantView struct {
	Audience string
	MaxTTL   int
	Tokens   int
	State    string
}

// BindingView is the externally visible state of one node binding. Epoch
// advances on every rebind and tokens from older epochs are stale.
type BindingView struct {
	BindingID string
	Account   string
	Node      string
	Epoch     uint64
	Tokens    int
	State     string
}

// TokenView is the externally visible state of one projected token.
type TokenView struct {
	TokenID      string
	Account      string
	Audience     string
	BindingID    string
	Epoch        uint64
	State        string
	RemainingTTL int
}

// TokenClaim is the identity carried by a redeemable projected token.
type TokenClaim struct {
	TokenID   string
	Account   string
	Namespace string
	Audience  string
	BindingID string
	Epoch     uint64
	Valid     bool
}

// accountEntry is one admitted account and its binding index.
type accountEntry struct {
	view     AccountView
	bindings []string
}

// audienceEntry is one audience grant and its aggregate token count.
type audienceEntry struct {
	view AudienceGrantView
}

// bindingEntry is one node binding and its mint-ordered token index.
type bindingEntry struct {
	view     BindingView
	tokenIDs []string
}

// tokenEntry is one projected token and its expiry tick.
type tokenEntry struct {
	view    TokenView
	expires int
}

// nodeBindingKey enforces one binding per account and node during restoration.
type nodeBindingKey struct {
	Account string
	Node    string
}

// TokenProjectionBroker projects admitted service accounts onto node bindings
// and mints audience-scoped tokens that remain usable only while the binding
// epoch is current.
type TokenProjectionBroker struct {
	limits    ProjectionLimits
	mu        sync.RWMutex
	seq       uint64
	clock     int
	accounts  map[string]*accountEntry
	audiences map[string]*audienceEntry
	bindings  map[string]*bindingEntry
	tokens    map[string]*tokenEntry
}

// NewTokenProjectionBroker builds an empty broker with the given bounds.
func NewTokenProjectionBroker(limits ProjectionLimits) *TokenProjectionBroker {
	return &TokenProjectionBroker{
		limits:    limits,
		accounts:  make(map[string]*accountEntry),
		audiences: make(map[string]*audienceEntry),
		bindings:  make(map[string]*bindingEntry),
		tokens:    make(map[string]*tokenEntry),
	}
}

func (b *TokenProjectionBroker) nextID(prefix string) string {
	b.seq++
	return prefix + "-" + strconv.FormatUint(b.seq, 10)
}

func accountSnapshotLocked(entry *accountEntry) AccountView {
	view := entry.view
	view.Bindings = len(entry.bindings)
	return view
}

func bindingSnapshotLocked(entry *bindingEntry) BindingView {
	view := entry.view
	view.Tokens = len(entry.tokenIDs)
	return view
}

func tokenSnapshotLocked(entry *tokenEntry, clock int) TokenView {
	view := entry.view
	remaining := entry.expires - clock
	if remaining < 0 {
		remaining = 0
	}
	view.RemainingTTL = remaining
	if view.State == TokenMinted && entry.expires <= clock {
		view.State = TokenExpired
	}
	return view
}

// tokenIsActiveLocked reports whether a token is the live member of its
// binding/audience/epoch account.
func tokenIsActiveLocked(token *tokenEntry, clock int, binding *bindingEntry) bool {
	if token.view.State != TokenMinted || token.expires <= clock {
		return false
	}
	if binding == nil || binding.view.State == BindingReleased {
		return false
	}
	return token.view.Epoch == binding.view.Epoch
}

// ApplyLimits replaces the bounds of the broker. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (b *TokenProjectionBroker) ApplyLimits(limits ProjectionLimits) error {
	if !validProjectionLimits(limits) {
		return ErrInvalidArgument
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.limits = limits
	return nil
}

// Limits returns the bounds the broker was built with.
func (b *TokenProjectionBroker) Limits() ProjectionLimits {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.limits
}

// AdmitAccount admits one service account in a namespace.
func (b *TokenProjectionBroker) AdmitAccount(name, namespace string) (AccountView, error) {
	if name == "" || namespace == "" {
		return AccountView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.accounts[name]; exists {
		return AccountView{}, ErrAccountExists
	}
	if len(b.accounts) >= b.limits.MaxAccounts {
		return AccountView{}, ErrAccountCap
	}

	entry := &accountEntry{view: AccountView{
		Name:      name,
		Namespace: namespace,
		State:     AccountAdmitted,
	}}
	b.accounts[name] = entry
	return entry.view, nil
}

// Account returns the public view of one admitted account.
func (b *TokenProjectionBroker) Account(name string) (AccountView, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	entry, ok := b.accounts[name]
	if !ok {
		return AccountView{}, false
	}
	return accountSnapshotLocked(entry), true
}

// Accounts lists every account record in name order.
func (b *TokenProjectionBroker) Accounts() []AccountView {
	b.mu.RLock()
	defer b.mu.RUnlock()

	names := make([]string, 0, len(b.accounts))
	for name := range b.accounts {
		names = append(names, name)
	}
	sort.Strings(names)

	accounts := make([]AccountView, 0, len(names))
	for _, name := range names {
		accounts = append(accounts, accountSnapshotLocked(b.accounts[name]))
	}
	return accounts
}

// SuspendAccount suspends one account and blocks new projections, minting and
// redemptions.
func (b *TokenProjectionBroker) SuspendAccount(name string) (AccountView, error) {
	if name == "" {
		return AccountView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.accounts[name]
	if !ok {
		return AccountView{}, ErrAccountUnknown
	}
	switch entry.view.State {
	case AccountSuspended:
		return AccountView{}, ErrAccountSuspended
	case AccountClosed:
		return AccountView{}, ErrAccountClosed
	}

	entry.view.State = AccountSuspended
	return entry.view, nil
}

// CloseAccount closes one account. Its binding and token records remain in the
// ledger for chain validation, but their public binding views are withdrawn
// and every redemption is rejected through the account gate.
func (b *TokenProjectionBroker) CloseAccount(name string) (AccountView, error) {
	if name == "" {
		return AccountView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.accounts[name]
	if !ok {
		return AccountView{}, ErrAccountUnknown
	}
	if entry.view.State == AccountClosed {
		return AccountView{}, ErrAccountClosed
	}

	entry.view.State = AccountClosed
	return entry.view, nil
}

// GrantAudience grants one audience with its maximum token lifetime.
func (b *TokenProjectionBroker) GrantAudience(audience string, maxTTL int) (AudienceGrantView, error) {
	if audience == "" || maxTTL <= 0 {
		return AudienceGrantView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.audiences[audience]; exists {
		return AudienceGrantView{}, ErrAudienceExists
	}
	if maxTTL > b.limits.MaxTTL {
		return AudienceGrantView{}, ErrInvalidArgument
	}
	if len(b.audiences) >= b.limits.MaxAudiences {
		return AudienceGrantView{}, ErrAudienceCap
	}

	entry := &audienceEntry{view: AudienceGrantView{
		Audience: audience,
		MaxTTL:   maxTTL,
		State:    AudienceGranted,
	}}
	b.audiences[audience] = entry
	return entry.view, nil
}

// AudienceGrant returns the public view of one granted audience.
func (b *TokenProjectionBroker) AudienceGrant(audience string) (AudienceGrantView, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	entry, ok := b.audiences[audience]
	if !ok {
		return AudienceGrantView{}, false
	}
	return entry.view, true
}

// AudienceGrants lists every audience grant in name order.
func (b *TokenProjectionBroker) AudienceGrants() []AudienceGrantView {
	b.mu.RLock()
	defer b.mu.RUnlock()

	names := make([]string, 0, len(b.audiences))
	for audience := range b.audiences {
		names = append(names, audience)
	}
	sort.Strings(names)

	grants := make([]AudienceGrantView, 0, len(names))
	for _, audience := range names {
		grants = append(grants, b.audiences[audience].view)
	}
	return grants
}

// WithdrawAudience withdraws one audience and blocks further tokens and
// redemptions against it.
func (b *TokenProjectionBroker) WithdrawAudience(audience string) (AudienceGrantView, error) {
	if audience == "" {
		return AudienceGrantView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.audiences[audience]
	if !ok {
		return AudienceGrantView{}, ErrAudienceUnknown
	}
	if entry.view.State == AudienceWithdrawn {
		return AudienceGrantView{}, ErrAudienceWithdrawn
	}

	entry.view.State = AudienceWithdrawn
	return entry.view, nil
}

// AccountCount reports how many account records are held.
func (b *TokenProjectionBroker) AccountCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.accounts)
}

// validProjectionLimits reports whether the bounds are usable.
func validProjectionLimits(limits ProjectionLimits) bool {
	return limits.MaxAccounts > 0 &&
		limits.MaxAudiences > 0 &&
		limits.MaxBindingsPerAccount > 0 &&
		limits.MaxTokensPerBinding > 0 &&
		limits.MaxTTL > 0
}
