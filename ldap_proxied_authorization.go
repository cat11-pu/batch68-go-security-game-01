package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while evaluating proxied authorization controls.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrBindRequired        = errors.New("bind required")
	ErrIdentityUnknown     = errors.New("identity unknown")
	ErrIdentityDisabled    = errors.New("identity disabled")
	ErrCredentialRejected  = errors.New("credential rejected")
	ErrControlDuplicate    = errors.New("proxy control duplicated")
	ErrControlNotCritical  = errors.New("proxy control must be critical")
	ErrOperationNotAllowed = errors.New("proxy control not allowed on this operation")
	ErrProxyDenied         = errors.New("proxy authority missing")
	ErrProxyChain          = errors.New("chained proxy denied")
	ErrOperationUnknown    = errors.New("operation unknown")
	ErrOperationFailed     = errors.New("operation failed")
	ErrBudgetExceeded      = errors.New("budget exceeded")
)

const proxyControlType = "2.16.840.1.113730.3.4.18"

// ProxyConfig bounds controls, target identifiers and nested operations.
type ProxyConfig struct {
	MaxControlsPerRequest int
	MaxTargetDNLength     int
	MaxNestedOperations   int
}

// IdentityRecord is one directory identity known to the server.
type IdentityRecord struct {
	DN         string
	State      string
	CanProxy   []string
	Delegated  bool
	Generation uint64
}

// Control is one LDAP request control.
type Control struct {
	Type     string
	Critical bool
	Value    string
}

// Operation is one directory operation carrying optional controls.
type Operation struct {
	OpID      string
	Type      string
	BindDN    string
	TargetDN  string
	Controls  []Control
	NestedOps int
}

// ProxyControl is the parsed form of the proxy authorization control.
type ProxyControl struct {
	TargetDN string
	Critical bool
	Present  bool
}

// IdentityContext is the per-operation effective identity.
type IdentityContext struct {
	OpID       string
	BindDN     string
	TargetDN   string
	Active     bool
	Generation uint64
}

// OpResult is the outcome of one committed operation.
type OpResult struct {
	OpID        string
	EffectiveDN string
	Executed    bool
	Reason      string
}

// ProxyStats reports bind, proxy and commit counters.
type ProxyStats struct {
	Binds      int
	Operations int
	Proxied    int
	Denied     int
	Failed     int
}

// LdapProxiedAuthorization evaluates the proxy authorization control on each
// individual directory operation without caching the effective identity.
type LdapProxiedAuthorization struct {
	cfg ProxyConfig
}

// NewLdapProxiedAuthorization builds a server with the given limits.
func NewLdapProxiedAuthorization(cfg ProxyConfig) *LdapProxiedAuthorization {
	return &LdapProxiedAuthorization{cfg: cfg}
}

// Config returns the configured limits.
func (l *LdapProxiedAuthorization) Config() ProxyConfig {
	return l.cfg
}

// RegisterIdentity registers one directory identity and the identities it may
// act for.
func (l *LdapProxiedAuthorization) RegisterIdentity(dn string, canProxy []string, delegated bool) error {
	return errNotImplemented
}

// Bind authenticates one identity for the following operations.
func (l *LdapProxiedAuthorization) Bind(bindDN, credential string) (IdentityRecord, error) {
	return IdentityRecord{}, errNotImplemented
}

// DisableIdentity disables one identity and invalidates its proxy snapshots.
func (l *LdapProxiedAuthorization) DisableIdentity(dn string) error {
	return errNotImplemented
}

// DeleteIdentity removes one identity.
func (l *LdapProxiedAuthorization) DeleteIdentity(dn string) error {
	return errNotImplemented
}

// RevokeProxy removes one authorized proxy target from an identity.
func (l *LdapProxiedAuthorization) RevokeProxy(dn, target string) error {
	return errNotImplemented
}

// ParseControl validates and parses the proxy authorization control list.
func (l *LdapProxiedAuthorization) ParseControl(controls []Control) (ProxyControl, error) {
	return ProxyControl{}, errNotImplemented
}

// Begin snapshots the effective identity of one operation.
func (l *LdapProxiedAuthorization) Begin(op Operation) (IdentityContext, error) {
	return IdentityContext{}, errNotImplemented
}

// Commit re-checks the snapshotted identity and executes the operation.
func (l *LdapProxiedAuthorization) Commit(opID string) (OpResult, error) {
	return OpResult{}, errNotImplemented
}

// ActiveIdentity returns the effective identity of one operation; a committed
// operation reports an inactive context.
func (l *LdapProxiedAuthorization) ActiveIdentity(opID string) (IdentityContext, error) {
	return IdentityContext{}, errNotImplemented
}

// Identity returns one registered identity.
func (l *LdapProxiedAuthorization) Identity(dn string) (IdentityRecord, error) {
	return IdentityRecord{}, errNotImplemented
}

// Stats returns the accumulated counters.
func (l *LdapProxiedAuthorization) Stats() ProxyStats {
	return ProxyStats{}
}
