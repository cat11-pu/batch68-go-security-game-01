package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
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
// the live tokens one binding may carry per audience, and MaxTTL the longest
// audience lifetime the broker accepts.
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

// audienceEntry is one audience grant and its token index.
type audienceEntry struct {
	view     AudienceGrantView
	tokenIDs []string
}

// bindingEntry is one node binding and its token index.
type bindingEntry struct {
	view     BindingView
	tokenIDs []string
}

// tokenEntry is one projected token and its expiry tick.
type tokenEntry struct {
	view    TokenView
	expires int
}

// TokenProjectionBroker projects admitted service accounts onto node bindings
// and mints audience-scoped tokens that remain usable only while the binding
// epoch is current.
type TokenProjectionBroker struct {
	limits    ProjectionLimits
	mu        sync.Mutex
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

// ApplyLimits replaces the bounds of the broker. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (b *TokenProjectionBroker) ApplyLimits(limits ProjectionLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the broker was built with.
func (b *TokenProjectionBroker) Limits() ProjectionLimits {
	return b.limits
}

// AdmitAccount admits one service account in a namespace.
func (b *TokenProjectionBroker) AdmitAccount(name, namespace string) (AccountView, error) {
	return AccountView{}, errNotImplemented
}

// Account returns the public view of one admitted account.
func (b *TokenProjectionBroker) Account(name string) (AccountView, bool) {
	return AccountView{}, false
}

// Accounts lists every admitted account in name order.
func (b *TokenProjectionBroker) Accounts() []AccountView {
	return nil
}

// SuspendAccount suspends one account and blocks new projections and tokens.
func (b *TokenProjectionBroker) SuspendAccount(name string) (AccountView, error) {
	return AccountView{}, errNotImplemented
}

// CloseAccount closes one account and invalidates its bindings and tokens.
func (b *TokenProjectionBroker) CloseAccount(name string) (AccountView, error) {
	return AccountView{}, errNotImplemented
}

// GrantAudience grants one audience with its maximum token lifetime.
func (b *TokenProjectionBroker) GrantAudience(audience string, maxTTL int) (AudienceGrantView, error) {
	return AudienceGrantView{}, errNotImplemented
}

// AudienceGrant returns the public view of one granted audience.
func (b *TokenProjectionBroker) AudienceGrant(audience string) (AudienceGrantView, bool) {
	return AudienceGrantView{}, false
}

// AudienceGrants lists every granted audience in name order.
func (b *TokenProjectionBroker) AudienceGrants() []AudienceGrantView {
	return nil
}

// WithdrawAudience withdraws one audience and blocks further tokens and
// redemptions against it.
func (b *TokenProjectionBroker) WithdrawAudience(audience string) (AudienceGrantView, error) {
	return AudienceGrantView{}, errNotImplemented
}

// AccountCount reports how many accounts are admitted.
func (b *TokenProjectionBroker) AccountCount() int {
	return 0
}

// validProjectionLimits reports whether the bounds are usable.
func validProjectionLimits(limits ProjectionLimits) bool {
	return limits.MaxAccounts > 0 &&
		limits.MaxAudiences > 0 &&
		limits.MaxBindingsPerAccount > 0 &&
		limits.MaxTokensPerBinding > 0 &&
		limits.MaxTTL > 0
}
