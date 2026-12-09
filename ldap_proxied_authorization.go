package task

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
)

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

const (
	identityStateActive   = "active"
	identityStateDisabled = "disabled"
	credentialPrefix      = "secret:"

	defaultMaxControlsPerRequest = 1
	defaultMaxTargetDNLength     = 256
	defaultMaxNestedOperations   = 4
)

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

type operationRecord struct {
	context          IdentityContext
	actorDN          string
	actorGeneration  uint64
	targetDN         string
	targetGeneration uint64
	proxied          bool
	committed        bool
	commitErr        error
	result           OpResult
}

// LdapProxiedAuthorization evaluates the proxy authorization control on each
// individual directory operation without caching the effective identity.
type LdapProxiedAuthorization struct {
	cfg                ProxyConfig
	mu                 sync.RWMutex
	identities         map[string]IdentityRecord
	boundDN            string
	operations         map[string]*operationRecord
	stats              ProxyStats
	controlResolutions atomic.Int64
	snapshotCount      atomic.Int64
}

// NewLdapProxiedAuthorization builds a server with the given limits.
func NewLdapProxiedAuthorization(cfg ProxyConfig) *LdapProxiedAuthorization {
	return &LdapProxiedAuthorization{
		cfg:        cfg,
		identities: make(map[string]IdentityRecord),
		operations: make(map[string]*operationRecord),
	}
}

// Config returns the configured limits.
func (l *LdapProxiedAuthorization) Config() ProxyConfig {
	return l.cfg
}

func (l *LdapProxiedAuthorization) maxControlsPerRequest() int {
	if l.cfg.MaxControlsPerRequest > 0 {
		return l.cfg.MaxControlsPerRequest
	}
	return defaultMaxControlsPerRequest
}

func (l *LdapProxiedAuthorization) maxTargetDNLength() int {
	if l.cfg.MaxTargetDNLength > 0 {
		return l.cfg.MaxTargetDNLength
	}
	return defaultMaxTargetDNLength
}

func (l *LdapProxiedAuthorization) maxNestedOperations() int {
	if l.cfg.MaxNestedOperations > 0 {
		return l.cfg.MaxNestedOperations
	}
	return defaultMaxNestedOperations
}

func cloneIdentityRecord(record IdentityRecord) IdentityRecord {
	record.CanProxy = append([]string(nil), record.CanProxy...)
	return record
}

func containsDN(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func isBindOperation(operationType string) bool {
	return strings.EqualFold(operationType, "bind")
}

// RegisterIdentity registers one directory identity and the identities it may
// act for.
func (l *LdapProxiedAuthorization) RegisterIdentity(dn string, canProxy []string, delegated bool) error {
	if strings.TrimSpace(dn) == "" {
		return ErrInvalidRequest
	}
	if len(dn) > l.maxTargetDNLength() || strings.ContainsRune(dn, 0) {
		return ErrBudgetExceeded
	}

	allowed := make([]string, 0, len(canProxy))
	seen := make(map[string]struct{}, len(canProxy))
	for _, targetDN := range canProxy {
		if strings.TrimSpace(targetDN) == "" {
			return ErrInvalidRequest
		}
		if len(targetDN) > l.maxTargetDNLength() || strings.ContainsRune(targetDN, 0) {
			return ErrBudgetExceeded
		}
		if _, duplicate := seen[targetDN]; duplicate {
			continue
		}
		seen[targetDN] = struct{}{}
		allowed = append(allowed, targetDN)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.identities[dn]; exists {
		return ErrInvalidRequest
	}
	l.identities[dn] = IdentityRecord{
		DN:         dn,
		State:      identityStateActive,
		CanProxy:   allowed,
		Delegated:  delegated,
		Generation: 1,
	}
	return nil
}

// Bind authenticates one identity for the following operations.
func (l *LdapProxiedAuthorization) Bind(bindDN, credential string) (IdentityRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.identities[bindDN]
	if !exists {
		return IdentityRecord{}, ErrIdentityUnknown
	}
	if record.State != identityStateActive {
		return IdentityRecord{}, ErrIdentityDisabled
	}
	if credential != credentialPrefix+bindDN {
		return IdentityRecord{}, ErrCredentialRejected
	}

	l.boundDN = bindDN
	l.stats.Binds++
	return cloneIdentityRecord(record), nil
}

// DisableIdentity disables one identity and invalidates its proxy snapshots.
func (l *LdapProxiedAuthorization) DisableIdentity(dn string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.identities[dn]
	if !exists {
		return ErrIdentityUnknown
	}
	if record.State == identityStateActive {
		record.State = identityStateDisabled
		record.Generation++
		l.identities[dn] = record
	}
	return nil
}

// DeleteIdentity removes one identity.
func (l *LdapProxiedAuthorization) DeleteIdentity(dn string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, exists := l.identities[dn]; !exists {
		return ErrIdentityUnknown
	}
	delete(l.identities, dn)
	return nil
}

// RevokeProxy removes one authorized proxy target from an identity.
func (l *LdapProxiedAuthorization) RevokeProxy(dn, target string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.identities[dn]
	if !exists {
		return ErrIdentityUnknown
	}
	index := -1
	for i, candidate := range record.CanProxy {
		if candidate == target {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrProxyDenied
	}
	record.CanProxy = append(append([]string(nil), record.CanProxy[:index]...), record.CanProxy[index+1:]...)
	record.Generation++
	l.identities[dn] = record
	return nil
}

// ParseControl validates and parses the proxy authorization control list.
func (l *LdapProxiedAuthorization) ParseControl(controls []Control) (ProxyControl, error) {
	l.controlResolutions.Add(1)
	if len(controls) == 0 {
		return ProxyControl{}, nil
	}

	parsed := ProxyControl{}
	proxyControlCount := 0
	for _, control := range controls {
		if control.Type != proxyControlType {
			return ProxyControl{}, ErrInvalidRequest
		}
		proxyControlCount++
		if !control.Critical {
			return ProxyControl{}, ErrControlNotCritical
		}
		if strings.TrimSpace(control.Value) == "" || strings.ContainsRune(control.Value, 0) {
			return ProxyControl{}, ErrInvalidRequest
		}
		if len(control.Value) > l.maxTargetDNLength() {
			return ProxyControl{}, ErrBudgetExceeded
		}
		if proxyControlCount > 1 || proxyControlCount > l.maxControlsPerRequest() {
			return ProxyControl{}, ErrControlDuplicate
		}
		parsed = ProxyControl{
			TargetDN: control.Value,
			Critical: true,
			Present:  true,
		}
	}
	return parsed, nil
}

func (l *LdapProxiedAuthorization) denyBegin(err error) (IdentityContext, error) {
	l.mu.Lock()
	l.stats.Denied++
	l.mu.Unlock()
	return IdentityContext{}, err
}

// Begin snapshots the effective identity of one operation.
func (l *LdapProxiedAuthorization) Begin(op Operation) (IdentityContext, error) {
	control, err := l.ParseControl(op.Controls)
	if err != nil {
		return l.denyBegin(err)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if strings.TrimSpace(op.OpID) == "" {
		l.stats.Denied++
		return IdentityContext{}, ErrInvalidRequest
	}
	if op.NestedOps < 0 {
		l.stats.Denied++
		return IdentityContext{}, ErrInvalidRequest
	}
	if op.NestedOps > l.maxNestedOperations() {
		l.stats.Denied++
		return IdentityContext{}, ErrBudgetExceeded
	}
	if control.Present && isBindOperation(op.Type) {
		l.stats.Denied++
		return IdentityContext{}, ErrOperationNotAllowed
	}
	if _, exists := l.operations[op.OpID]; exists {
		l.stats.Denied++
		return IdentityContext{}, ErrInvalidRequest
	}

	actorDN := l.boundDN
	if op.BindDN != "" && op.BindDN != actorDN {
		l.stats.Denied++
		return IdentityContext{}, ErrBindRequired
	}
	if actorDN == "" {
		l.stats.Denied++
		return IdentityContext{}, ErrBindRequired
	}

	actor, exists := l.identities[actorDN]
	if !exists {
		l.stats.Denied++
		return IdentityContext{}, ErrIdentityUnknown
	}
	if actor.State != identityStateActive {
		l.stats.Denied++
		return IdentityContext{}, ErrIdentityDisabled
	}

	if !control.Present {
		context := IdentityContext{
			OpID:       op.OpID,
			BindDN:     actor.DN,
			TargetDN:   "",
			Active:     true,
			Generation: actor.Generation,
		}
		l.operations[op.OpID] = &operationRecord{
			context:         context,
			actorDN:         actor.DN,
			actorGeneration: actor.Generation,
			proxied:         false,
		}
		l.snapshotCount.Add(1)
		return context, nil
	}

	target, exists := l.identities[control.TargetDN]
	if !exists {
		l.stats.Denied++
		return IdentityContext{}, ErrIdentityUnknown
	}
	if target.State != identityStateActive {
		l.stats.Denied++
		return IdentityContext{}, ErrIdentityDisabled
	}
	if actor.Delegated {
		l.stats.Denied++
		return IdentityContext{}, ErrProxyChain
	}
	if !containsDN(actor.CanProxy, target.DN) {
		l.stats.Denied++
		return IdentityContext{}, ErrProxyDenied
	}

	context := IdentityContext{
		OpID:       op.OpID,
		BindDN:     actor.DN,
		TargetDN:   target.DN,
		Active:     true,
		Generation: target.Generation,
	}
	l.operations[op.OpID] = &operationRecord{
		context:          context,
		actorDN:          actor.DN,
		actorGeneration:  actor.Generation,
		targetDN:         target.DN,
		targetGeneration: target.Generation,
		proxied:          true,
	}
	l.stats.Proxied++
	l.snapshotCount.Add(1)
	return context, nil
}

func (l *LdapProxiedAuthorization) revalidateLocked(record *operationRecord) error {
	actor, exists := l.identities[record.actorDN]
	if !exists {
		return ErrIdentityUnknown
	}
	if actor.State != identityStateActive {
		return ErrIdentityDisabled
	}
	if !record.proxied {
		return nil
	}

	target, exists := l.identities[record.targetDN]
	if !exists {
		return ErrIdentityUnknown
	}
	if target.State != identityStateActive {
		return ErrIdentityDisabled
	}
	if target.Generation != record.targetGeneration {
		return ErrIdentityDisabled
	}
	if actor.Delegated {
		return ErrProxyChain
	}
	if !containsDN(actor.CanProxy, record.targetDN) {
		return ErrProxyDenied
	}
	if actor.Generation != record.actorGeneration {
		return ErrProxyDenied
	}
	return nil
}

// Commit re-checks the snapshotted identity and executes the operation.
func (l *LdapProxiedAuthorization) Commit(opID string) (OpResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.operations[opID]
	if !exists {
		return OpResult{}, ErrOperationUnknown
	}
	if record.committed {
		return record.result, nil
	}
	if record.commitErr != nil {
		return OpResult{}, record.commitErr
	}

	if err := l.revalidateLocked(record); err != nil {
		record.context.Active = false
		record.commitErr = err
		l.stats.Denied++
		return OpResult{}, err
	}

	effectiveDN := record.context.BindDN
	if record.proxied {
		effectiveDN = record.context.TargetDN
	}
	result := OpResult{
		OpID:        opID,
		EffectiveDN: effectiveDN,
		Executed:    true,
		Reason:      "executed",
	}
	record.context.Active = false
	record.committed = true
	record.result = result
	l.stats.Operations++
	return result, nil
}

// ActiveIdentity returns the effective identity of one operation; a committed
// operation reports an inactive context.
func (l *LdapProxiedAuthorization) ActiveIdentity(opID string) (IdentityContext, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	record, exists := l.operations[opID]
	if !exists {
		return IdentityContext{}, ErrOperationUnknown
	}
	return record.context, nil
}

// Identity returns one registered identity.
func (l *LdapProxiedAuthorization) Identity(dn string) (IdentityRecord, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	record, exists := l.identities[dn]
	if !exists {
		return IdentityRecord{}, ErrIdentityUnknown
	}
	return cloneIdentityRecord(record), nil
}

// Stats returns the accumulated counters.
func (l *LdapProxiedAuthorization) Stats() ProxyStats {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.stats
}

// ActiveProxyCount returns the number of operation snapshots whose proxy
// identity is still active.
func (l *LdapProxiedAuthorization) ActiveProxyCount() int {
	l.mu.RLock()
	defer l.mu.RUnlock()

	count := 0
	for _, record := range l.operations {
		if record.proxied && record.context.Active {
			count++
		}
	}
	return count
}

// ControlResolutionCount reports total ParseControl calls.
func (l *LdapProxiedAuthorization) ControlResolutionCount() int64 {
	return l.controlResolutions.Load()
}

// IdentitySnapshotCount reports successful operation snapshots.
func (l *LdapProxiedAuthorization) IdentitySnapshotCount() int64 {
	return l.snapshotCount.Load()
}
