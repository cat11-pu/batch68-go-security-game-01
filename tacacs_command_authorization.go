package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while evaluating per-command authorization requests.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSessionUnknown = errors.New("session unknown")
	ErrSessionClosed  = errors.New("session closed")
	ErrRequestOrder   = errors.New("request sequence out of order")
	ErrRequestPending = errors.New("an authorization request is still pending")
	ErrPendingUnknown = errors.New("pending authorization unknown")
	ErrRuleSetInvalid = errors.New("rule set invalid")
	ErrBudgetExceeded = errors.New("budget exceeded")
)

// AuthzConfig bounds the command size, the rule count and the evaluation steps.
type AuthzConfig struct {
	MaxCommandBytes    int
	MaxArguments       int
	MaxRules           int
	MaxEvaluationSteps int
	AvailableServices  []string
}

// PolicyRule is one ordered authorization rule. Arguments are matched as a
// prefix of the normalized argument vector; an empty list matches any vector.
type PolicyRule struct {
	RuleID          string
	Command         string
	Arguments       []string
	Allow           bool
	AddArguments    []string
	RemoveArguments []string
}

// CommandRequest is one command awaiting authorization.
type CommandRequest struct {
	Command   string
	Arguments []string
	Service   string
	Protocol  string
}

// PendingAuthz is one received authorization request with its rule set
// generation snapshot.
type PendingAuthz struct {
	PendingID  string
	SessionID  string
	User       string
	Command    string
	Arguments  []string
	Service    string
	Protocol   string
	Sequence   uint64
	Generation int
}

// Decision is the verdict returned for one authorization request.
type Decision struct {
	SessionID  string
	Command    string
	Allowed    bool
	RuleID     string
	Arguments  []string
	Rewritten  bool
	Generation int
	Sequence   uint64
}

// SessionState is the public view of one authenticated terminal session.
type SessionState struct {
	SessionID     string
	User          string
	Authenticated bool
	Closed        bool
	Sequence      uint64
	Pending       int
	Generation    int
}

// AuthorizationStats reports decision counters.
type AuthorizationStats struct {
	Sessions       int
	Allowed        int
	Denied         int
	BudgetRejected int
	Generations    int
	Evaluations    int
}

// TacacsCommandAuthorization evaluates per-command authorization requests
// against an ordered, generational rule set.
type TacacsCommandAuthorization struct {
	cfg AuthzConfig
}

// NewTacacsCommandAuthorization builds an authorizer with the given limits.
func NewTacacsCommandAuthorization(cfg AuthzConfig) *TacacsCommandAuthorization {
	return &TacacsCommandAuthorization{cfg: cfg}
}

// Config returns the configured limits.
func (a *TacacsCommandAuthorization) Config() AuthzConfig {
	return a.cfg
}

// Authenticate registers one terminal session after user authentication.
func (a *TacacsCommandAuthorization) Authenticate(sessionID, user string) (SessionState, error) {
	return SessionState{}, errNotImplemented
}

// InstallRules replaces the rule set, bumps its generation and returns the new
// generation.
func (a *TacacsCommandAuthorization) InstallRules(rules []PolicyRule) (int, error) {
	return 0, errNotImplemented
}

// Generation returns the current rule set generation.
func (a *TacacsCommandAuthorization) Generation() int {
	return 0
}

// NormalizeArguments trims and drops empty tokens while preserving order.
func (a *TacacsCommandAuthorization) NormalizeArguments(args []string) ([]string, error) {
	return nil, errNotImplemented
}

// Begin receives one authorization request, snapshots the rule set generation
// and records its sequence number.
func (a *TacacsCommandAuthorization) Begin(sessionID string, sequence uint64, req CommandRequest) (PendingAuthz, error) {
	return PendingAuthz{}, errNotImplemented
}

// Decide evaluates one pending authorization request against its generation.
func (a *TacacsCommandAuthorization) Decide(pendingID string) (Decision, error) {
	return Decision{}, errNotImplemented
}

// ApplyRewrites returns the argument vector the client must apply verbatim.
func (a *TacacsCommandAuthorization) ApplyRewrites(decision Decision, args []string) ([]string, error) {
	return nil, errNotImplemented
}

// Session returns the current state of one session.
func (a *TacacsCommandAuthorization) Session(sessionID string) (SessionState, error) {
	return SessionState{}, errNotImplemented
}

// PendingCount returns the number of undecided requests of one session.
func (a *TacacsCommandAuthorization) PendingCount(sessionID string) (int, error) {
	return 0, errNotImplemented
}

// CloseSession closes one session; repeated closes are idempotent.
func (a *TacacsCommandAuthorization) CloseSession(sessionID string) (SessionState, error) {
	return SessionState{}, errNotImplemented
}

// AuditTrail returns the decisions of one session in decision order.
func (a *TacacsCommandAuthorization) AuditTrail(sessionID string) ([]Decision, error) {
	return nil, errNotImplemented
}

// Stats returns the accumulated counters.
func (a *TacacsCommandAuthorization) Stats() AuthorizationStats {
	return AuthorizationStats{}
}
