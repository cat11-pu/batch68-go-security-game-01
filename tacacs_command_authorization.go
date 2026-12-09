package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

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

const (
	ruleIDServiceUnavailable = "service-unavailable"
	ruleIDEvaluationBudget   = "evaluation-budget"
	ruleIDDefaultDeny        = "default-deny"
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

type ruleSetSnapshot struct {
	generation int
	rules      []PolicyRule
}

type sessionRecord struct {
	state     SessionState
	pendingID string
	audit     []Decision
}

type pendingRequest struct {
	id         string
	sessionID  string
	user       string
	command    string
	arguments  []string
	service    string
	protocol   string
	sequence   uint64
	generation int
	rules      *ruleSetSnapshot
}

// TacacsCommandAuthorization evaluates per-command authorization requests
// against an ordered, generational rule set.
type TacacsCommandAuthorization struct {
	cfg AuthzConfig

	mu            sync.Mutex
	sessions      map[string]*sessionRecord
	pendings      map[string]*pendingRequest
	currentRules  *ruleSetSnapshot
	generation    int
	nextPendingID uint64
	lastScanSteps int
	stats         AuthorizationStats
}

// NewTacacsCommandAuthorization builds an authorizer with the given limits.
func NewTacacsCommandAuthorization(cfg AuthzConfig) *TacacsCommandAuthorization {
	return &TacacsCommandAuthorization{
		cfg:      cfg,
		sessions: make(map[string]*sessionRecord),
		pendings: make(map[string]*pendingRequest),
		currentRules: &ruleSetSnapshot{
			generation: 0,
		},
	}
}

// Config returns the configured limits.
func (a *TacacsCommandAuthorization) Config() AuthzConfig {
	return a.cfg
}

func (a *TacacsCommandAuthorization) ensureLocked() {
	if a.sessions == nil {
		a.sessions = make(map[string]*sessionRecord)
	}
	if a.pendings == nil {
		a.pendings = make(map[string]*pendingRequest)
	}
	if a.currentRules == nil {
		a.currentRules = &ruleSetSnapshot{generation: a.generation}
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneDecision(decision Decision) Decision {
	decision.Arguments = cloneStrings(decision.Arguments)
	return decision
}

func normalizeArgumentsWithLimit(cfg AuthzConfig, values []string) ([]string, error) {
	if len(values) > cfg.MaxArguments {
		return nil, ErrBudgetExceeded
	}
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		if len(value) > cfg.MaxCommandBytes {
			return nil, ErrBudgetExceeded
		}
		token := strings.TrimSpace(value)
		if token == "" {
			continue
		}
		if len(token) > cfg.MaxCommandBytes {
			return nil, ErrBudgetExceeded
		}
		normalized = append(normalized, token)
	}
	return normalized, nil
}

func normalizePolicyTokens(values []string, cfg AuthzConfig) ([]string, error) {
	if len(values) > cfg.MaxArguments {
		return nil, ErrRuleSetInvalid
	}
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		if len(value) > cfg.MaxCommandBytes {
			return nil, ErrRuleSetInvalid
		}
		token := strings.TrimSpace(value)
		if token == "" {
			continue
		}
		if len(token) > cfg.MaxCommandBytes {
			return nil, ErrRuleSetInvalid
		}
		normalized = append(normalized, token)
	}
	return normalized, nil
}

func argumentsHavePrefix(pattern, actual []string) bool {
	if len(pattern) > len(actual) {
		return false
	}
	for index := range pattern {
		if pattern[index] != actual[index] {
			return false
		}
	}
	return true
}

func sameStringVector(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func rewriteArguments(original []string, rule PolicyRule) ([]string, bool) {
	if len(rule.AddArguments) == 0 && len(rule.RemoveArguments) == 0 {
		return original, false
	}

	removed := make(map[string]struct{}, len(rule.RemoveArguments))
	for _, value := range rule.RemoveArguments {
		removed[value] = struct{}{}
	}

	rewritten := make([]string, 0, len(original)+len(rule.AddArguments))
	for _, value := range original {
		if _, ok := removed[value]; ok {
			continue
		}
		rewritten = append(rewritten, value)
	}
	for _, value := range rule.AddArguments {
		rewritten = append(rewritten, value)
	}
	return rewritten, !sameStringVector(original, rewritten)
}

func serviceIsAvailable(services []string, service string) bool {
	for _, candidate := range services {
		if candidate == service {
			return true
		}
	}
	return false
}

func evaluateAuthorization(snapshot *ruleSetSnapshot, pending *pendingRequest, cfg AuthzConfig) (Decision, int) {
	decision := Decision{
		SessionID:  pending.sessionID,
		Command:    pending.command,
		Arguments:  []string{},
		Generation: pending.generation,
		Sequence:   pending.sequence,
	}

	if !serviceIsAvailable(cfg.AvailableServices, pending.service) {
		decision.RuleID = ruleIDServiceUnavailable
		return decision, 0
	}

	maxSteps := cfg.MaxEvaluationSteps
	if maxSteps < 0 {
		maxSteps = 0
	}

	for index, rule := range snapshot.rules {
		if index >= maxSteps {
			decision.RuleID = ruleIDEvaluationBudget
			return decision, maxSteps
		}
		scanSteps := index + 1

		if rule.Command != pending.command {
			continue
		}
		if !argumentsHavePrefix(rule.Arguments, pending.arguments) {
			continue
		}

		if !rule.Allow {
			decision.Allowed = false
			decision.RuleID = rule.RuleID
			return decision, scanSteps
		}

		rewrittenArguments, wasRewritten := rewriteArguments(pending.arguments, rule)
		decision.Allowed = true
		decision.RuleID = rule.RuleID
		decision.Arguments = rewrittenArguments
		decision.Rewritten = wasRewritten
		return decision, scanSteps
	}

	decision.RuleID = ruleIDDefaultDeny
	return decision, len(snapshot.rules)
}

// Authenticate registers one terminal session after user authentication.
func (a *TacacsCommandAuthorization) Authenticate(sessionID, user string) (SessionState, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(user) == "" {
		return SessionState{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if _, exists := a.sessions[sessionID]; exists {
		return SessionState{}, ErrInvalidRequest
	}

	state := SessionState{
		SessionID:     sessionID,
		User:          user,
		Authenticated: true,
	}
	a.sessions[sessionID] = &sessionRecord{state: state}
	a.stats.Sessions++
	return state, nil
}

// InstallRules replaces the rule set, bumps its generation and returns the new
// generation.
func (a *TacacsCommandAuthorization) InstallRules(rules []PolicyRule) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if a.cfg.MaxRules >= 0 && len(rules) > a.cfg.MaxRules {
		return 0, ErrRuleSetInvalid
	}

	prepared := make([]PolicyRule, 0, len(rules))
	seenRuleIDs := make(map[string]struct{}, len(rules))

	for _, rule := range rules {
		ruleID := strings.TrimSpace(rule.RuleID)
		command := strings.TrimSpace(rule.Command)
		if ruleID == "" || command == "" || len(command) > a.cfg.MaxCommandBytes {
			return 0, ErrRuleSetInvalid
		}
		if _, duplicate := seenRuleIDs[ruleID]; duplicate {
			return 0, ErrRuleSetInvalid
		}
		seenRuleIDs[ruleID] = struct{}{}

		arguments, err := normalizePolicyTokens(rule.Arguments, a.cfg)
		if err != nil {
			return 0, err
		}
		addArguments, err := normalizePolicyTokens(rule.AddArguments, a.cfg)
		if err != nil {
			return 0, err
		}
		removeArguments, err := normalizePolicyTokens(rule.RemoveArguments, a.cfg)
		if err != nil {
			return 0, err
		}

		preparedRule := PolicyRule{
			RuleID:          ruleID,
			Command:         command,
			Arguments:       arguments,
			Allow:           rule.Allow,
			AddArguments:    addArguments,
			RemoveArguments: removeArguments,
		}
		prepared = append(prepared, preparedRule)
	}

	a.generation++
	a.currentRules = &ruleSetSnapshot{
		generation: a.generation,
		rules:      prepared,
	}
	a.stats.Generations++
	return a.generation, nil
}

// Generation returns the current rule set generation.
func (a *TacacsCommandAuthorization) Generation() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.generation
}

// NormalizeArguments trims and drops empty tokens while preserving order.
func (a *TacacsCommandAuthorization) NormalizeArguments(args []string) ([]string, error) {
	return normalizeArgumentsWithLimit(a.cfg, args)
}

// Begin receives one authorization request, snapshots the rule set generation
// and records its sequence number.
func (a *TacacsCommandAuthorization) Begin(sessionID string, sequence uint64, req CommandRequest) (PendingAuthz, error) {
	command := strings.TrimSpace(req.Command)
	if command == "" {
		return PendingAuthz{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	session, exists := a.sessions[sessionID]
	if !exists {
		return PendingAuthz{}, ErrSessionUnknown
	}
	if session.state.Closed {
		return PendingAuthz{}, ErrSessionClosed
	}

	if len(command) > a.cfg.MaxCommandBytes {
		a.stats.BudgetRejected++
		return PendingAuthz{}, ErrBudgetExceeded
	}
	arguments, err := normalizeArgumentsWithLimit(a.cfg, req.Arguments)
	if err != nil {
		a.stats.BudgetRejected++
		return PendingAuthz{}, err
	}

	if session.state.Pending > 0 || session.pendingID != "" {
		return PendingAuthz{}, ErrRequestPending
	}
	if sequence != session.state.Sequence+1 {
		return PendingAuthz{}, ErrRequestOrder
	}

	snapshot := a.currentRules
	if snapshot == nil {
		snapshot = &ruleSetSnapshot{generation: a.generation}
		a.currentRules = snapshot
	}

	a.nextPendingID++
	pendingID := fmt.Sprintf("pending-%d", a.nextPendingID)
	pending := &pendingRequest{
		id:         pendingID,
		sessionID:  sessionID,
		user:       session.state.User,
		command:    command,
		arguments:  arguments,
		service:    req.Service,
		protocol:   req.Protocol,
		sequence:   sequence,
		generation: snapshot.generation,
		rules:      snapshot,
	}
	a.pendings[pendingID] = pending
	session.pendingID = pendingID
	session.state.Pending++
	session.state.Sequence = sequence
	session.state.Generation = snapshot.generation

	return PendingAuthz{
		PendingID:  pendingID,
		SessionID:  sessionID,
		User:       session.state.User,
		Command:    command,
		Arguments:  cloneStrings(arguments),
		Service:    req.Service,
		Protocol:   req.Protocol,
		Sequence:   sequence,
		Generation: snapshot.generation,
	}, nil
}

// Decide evaluates one pending authorization request against its generation.
func (a *TacacsCommandAuthorization) Decide(pendingID string) (Decision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	pending, exists := a.pendings[pendingID]
	if !exists {
		return Decision{}, ErrPendingUnknown
	}

	decision, scanSteps := evaluateAuthorization(pending.rules, pending, a.cfg)
	a.lastScanSteps = scanSteps

	delete(a.pendings, pendingID)
	if session, ok := a.sessions[pending.sessionID]; ok {
		if session.pendingID == pendingID {
			session.pendingID = ""
			if session.state.Pending > 0 {
				session.state.Pending--
			}
		}
		session.audit = append(session.audit, cloneDecision(decision))
	}

	a.stats.Evaluations++
	if decision.Allowed {
		a.stats.Allowed++
	} else {
		a.stats.Denied++
	}
	if decision.RuleID == ruleIDEvaluationBudget {
		a.stats.BudgetRejected++
	}

	return cloneDecision(decision), nil
}

// ApplyRewrites returns the argument vector the client must apply verbatim.
func (a *TacacsCommandAuthorization) ApplyRewrites(decision Decision, args []string) ([]string, error) {
	if !decision.Allowed {
		return nil, ErrInvalidRequest
	}
	return cloneStrings(decision.Arguments), nil
}

// Session returns the current state of one session.
func (a *TacacsCommandAuthorization) Session(sessionID string) (SessionState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, exists := a.sessions[sessionID]
	if !exists {
		return SessionState{}, ErrSessionUnknown
	}
	return session.state, nil
}

// PendingCount returns the number of undecided requests of one session.
func (a *TacacsCommandAuthorization) PendingCount(sessionID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, exists := a.sessions[sessionID]
	if !exists {
		return 0, ErrSessionUnknown
	}
	return session.state.Pending, nil
}

// CloseSession closes one session; repeated closes are idempotent.
func (a *TacacsCommandAuthorization) CloseSession(sessionID string) (SessionState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, exists := a.sessions[sessionID]
	if !exists {
		return SessionState{}, ErrSessionUnknown
	}
	session.state.Closed = true
	return session.state, nil
}

// AuditTrail returns the decisions of one session in decision order.
func (a *TacacsCommandAuthorization) AuditTrail(sessionID string) ([]Decision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, exists := a.sessions[sessionID]
	if !exists {
		return nil, ErrSessionUnknown
	}
	trail := make([]Decision, 0, len(session.audit))
	for _, decision := range session.audit {
		trail = append(trail, cloneDecision(decision))
	}
	return trail, nil
}

// Stats returns the accumulated counters.
func (a *TacacsCommandAuthorization) Stats() AuthorizationStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}
