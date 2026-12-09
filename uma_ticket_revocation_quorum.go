package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Errors reported while issuing permission tickets, exchanging them for
// requesting party tokens, resolving quorum revocations and reloading state.
var (
	ErrInvalidConfig       = errors.New("invalid configuration")
	ErrInvalidPolicy       = errors.New("invalid resource policy")
	ErrUnknownResource     = errors.New("unknown resource policy")
	ErrInvalidTicket       = errors.New("invalid permission ticket request")
	ErrUnknownTicket       = errors.New("unknown permission ticket")
	ErrTicketExpired       = errors.New("permission ticket expired")
	ErrTicketConsumed      = errors.New("permission ticket already consumed")
	ErrTicketTableFull     = errors.New("permission ticket table is full")
	ErrScopeNotGranted     = errors.New("requested scope not granted")
	ErrClaimsRequired      = errors.New("required claims missing")
	ErrUnknownToken        = errors.New("unknown requesting party token")
	ErrTokenExpired        = errors.New("requesting party token expired")
	ErrAudienceMismatch    = errors.New("token audience does not match the resource server")
	ErrAccessDenied        = errors.New("access denied")
	ErrInvalidRevocation   = errors.New("invalid revocation request")
	ErrUnknownRevocation   = errors.New("unknown revocation request")
	ErrRevocationPending   = errors.New("revocation request already pending")
	ErrDuplicateApprover   = errors.New("approver already counted")
	ErrQuorumNotReached    = errors.New("revocation quorum not reached")
	ErrRevocationClosed    = errors.New("revocation request already confirmed")
	ErrRevocationTableFull = errors.New("revocation table is full")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// QuorumConfig carries the server identity, credential lifetimes, strict
// ticket and revocation table limits, introspection cache bound, revocation
// quorum size and revocation reason byte limit.
type QuorumConfig struct {
	ServerID           string
	TicketTTL          time.Duration
	TokenTTL           time.Duration
	MaxScopesPerTicket int
	MaxCacheEntries    int
	MaxTickets         int
	MaxRevocations     int
	RevocationQuorum   int
	MaxReasonBytes     int
}

// ResourcePolicy is the resource owner policy for one protected resource. A
// replacement policy applies to every later exchange, including tickets that
// were issued before the replacement.
type ResourcePolicy struct {
	ResourceID      string
	ResourceOwner   string
	GrantableScopes []string
	RequiredClaims  []string
	Generation      int
}

// PermissionTicket is the one-time challenge credential issued for one
// resource. It is consumed exactly once by a successful exchange; every
// rejected exchange leaves Consumed false.
type PermissionTicket struct {
	ID                    string
	ResourceID            string
	Scopes                []string
	Issuer                string
	IssuingResourceServer string
	ExpiresAt             time.Time
	Consumed              bool
	ConsumedAt            time.Time
}

// PartyToken is the requesting party token issued by a successful ticket
// exchange. Its audience is the resource server that issued the ticket, and
// its generation advances when a quorum revocation is confirmed.
type PartyToken struct {
	Value      string
	TicketID   string
	ResourceID string
	Scopes     []string
	Audience   string
	IssuedAt   time.Time
	ExpiresAt  time.Time
	Generation int
	Revoked    bool
}

// IntrospectionResult is the authorization server answer about one token.
// Generation lets a cached answer be rejected once the token generation has
// advanced.
type IntrospectionResult struct {
	Active     bool
	Scopes     []string
	Audience   string
	ExpiresAt  time.Time
	Generation int
}

// AccessRequest is the resource server request that must be authorized.
type AccessRequest struct {
	ResourceServer string
	ResourceID     string
	Scopes         []string
	Token          string
}

// AccessDecision is the resource server authorization decision.
type AccessDecision struct {
	Allowed    bool
	ResourceID string
	Scopes     []string
}

// RevocationStatus is the lifecycle state of one quorum revocation request.
type RevocationStatus string

const (
	// RevocationPending means the request has not reached its quorum yet.
	RevocationPending RevocationStatus = "pending"
	// RevocationConfirmed means the quorum was reached and the token is revoked.
	RevocationConfirmed RevocationStatus = "confirmed"
)

// RevocationRecord is one quorum revocation request. Approvers contains the
// distinct approvers that have been counted so far; a repeated approver never
// increments it.
type RevocationRecord struct {
	ID          string
	TokenValue  string
	Audience    string
	Reason      string
	Required    int
	Approvers   []string
	Status      RevocationStatus
	RequestedAt time.Time
	ConfirmedAt time.Time
}

// QuorumStats reports the counters kept by the module.
type QuorumStats struct {
	TicketsIssued        int
	TicketTableFull      int
	Exchanges            int
	Introspections       int
	CacheHits            int
	CacheMisses          int
	Allowed              int
	Denied               int
	RevocationsRequested int
	RevocationsConfirmed int
	QuorumShortfalls     int
	DuplicateApprovals   int
	RevocationTableFull  int
}

// UmaTicketRevocationQuorum tracks permission tickets, requesting party
// tokens, resource policies, quorum revocation requests and the introspect
// cache. All mutating operations are linearized through one lock so a ticket
// exchange, a revocation confirmation and a cache invalidation cannot be
// observed half-applied.
type UmaTicketRevocationQuorum struct {
	cfg             QuorumConfig
	mu              sync.Mutex
	now             time.Time
	seq             int
	policies        map[string]*ResourcePolicy
	tickets         map[string]*PermissionTicket
	tokens          map[string]*PartyToken
	cache           map[string]*cachedIntrospection
	cacheOrder      []string
	revocations     map[string]*RevocationRecord
	tokenRevocation map[string]string
	quorumConfirmed chan struct{}
	stats           QuorumStats
}

// cachedIntrospection is one positive introspection answer bound to the token
// generation that produced it.
type cachedIntrospection struct {
	result     IntrospectionResult
	generation int
}

const (
	snapshotFormat  = "uma-ticket-revocation-quorum/v1"
	snapshotVersion = 1
)

// quorumSnapshot is the durable portion of the state. Cache entries are
// deliberately absent: a process restart must never resurrect a positive
// answer, especially one made stale by a confirmed revocation.
type quorumSnapshot struct {
	Format      string             `json:"format"`
	Version     int                `json:"version"`
	Now         time.Time          `json:"now"`
	Seq         int                `json:"seq"`
	Policies    []ResourcePolicy   `json:"policies"`
	Tickets     []PermissionTicket `json:"tickets"`
	Tokens      []PartyToken       `json:"tokens"`
	Revocations []RevocationRecord `json:"revocations"`
	Stats       QuorumStats        `json:"stats"`
}

type restoredQuorumState struct {
	now             time.Time
	seq             int
	policies        map[string]*ResourcePolicy
	tickets         map[string]*PermissionTicket
	tokens          map[string]*PartyToken
	revocations     map[string]*RevocationRecord
	tokenRevocation map[string]string
	stats           QuorumStats
}

// NewUmaTicketRevocationQuorum builds an empty quorum revocation module.
func NewUmaTicketRevocationQuorum(cfg QuorumConfig) (*UmaTicketRevocationQuorum, error) {
	if cfg.ServerID == "" || cfg.TicketTTL <= 0 || cfg.TokenTTL <= 0 ||
		cfg.MaxScopesPerTicket <= 0 || cfg.MaxCacheEntries <= 0 ||
		cfg.MaxTickets <= 0 || cfg.MaxRevocations <= 0 ||
		cfg.RevocationQuorum < 2 || cfg.MaxReasonBytes <= 0 {
		return nil, ErrInvalidConfig
	}
	return &UmaTicketRevocationQuorum{
		cfg:             cfg,
		now:             time.Now(),
		policies:        make(map[string]*ResourcePolicy),
		tickets:         make(map[string]*PermissionTicket),
		tokens:          make(map[string]*PartyToken),
		cache:           make(map[string]*cachedIntrospection),
		revocations:     make(map[string]*RevocationRecord),
		tokenRevocation: make(map[string]string),
		quorumConfirmed: make(chan struct{}),
	}, nil
}

// Config returns the limits the module was built with.
func (u *UmaTicketRevocationQuorum) Config() QuorumConfig {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cfg
}

// SetNow moves the module clock used for ticket, token and cache expiry.
func (u *UmaTicketRevocationQuorum) SetNow(now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.now = now
}

// RegisterPolicy registers or replaces the policy of one protected resource.
func (u *UmaTicketRevocationQuorum) RegisterPolicy(policy ResourcePolicy) error {
	normalized, err := normalizePolicy(policy)
	if err != nil {
		return err
	}
	stored := normalized
	u.mu.Lock()
	defer u.mu.Unlock()
	u.policies[stored.ResourceID] = &stored
	return nil
}

// Policy returns a copy of the registered policy of one resource.
func (u *UmaTicketRevocationQuorum) Policy(resourceID string) (ResourcePolicy, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	policy, ok := u.policies[resourceID]
	if !ok {
		return ResourcePolicy{}, false
	}
	return clonePolicy(*policy), true
}

// IssueTicket issues a one-time permission ticket challenge for one resource.
func (u *UmaTicketRevocationQuorum) IssueTicket(resourceID string, scopes []string, resourceServer string) (PermissionTicket, error) {
	if resourceID == "" || resourceServer == "" {
		return PermissionTicket{}, ErrInvalidTicket
	}
	normalizedScopes, ok := uniqueNonEmpty(scopes)
	if !ok || len(normalizedScopes) == 0 {
		return PermissionTicket{}, ErrInvalidTicket
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if len(normalizedScopes) > u.cfg.MaxScopesPerTicket {
		return PermissionTicket{}, ErrInvalidTicket
	}
	policy, ok := u.policies[resourceID]
	if !ok {
		return PermissionTicket{}, ErrUnknownResource
	}
	grantable := stringSet(policy.GrantableScopes)
	for _, scope := range normalizedScopes {
		if !grantable[scope] {
			return PermissionTicket{}, ErrScopeNotGranted
		}
	}
	if len(u.tickets) >= u.cfg.MaxTickets {
		u.stats.TicketTableFull++
		return PermissionTicket{}, ErrTicketTableFull
	}

	ticket := &PermissionTicket{
		ID:                    u.nextIDLocked("ticket"),
		ResourceID:            resourceID,
		Scopes:                normalizedScopes,
		Issuer:                u.cfg.ServerID,
		IssuingResourceServer: resourceServer,
		ExpiresAt:             u.now.Add(u.cfg.TicketTTL),
	}
	u.tickets[ticket.ID] = ticket
	u.stats.TicketsIssued++
	return cloneTicket(*ticket), nil
}

// Ticket returns a copy of one permission ticket.
func (u *UmaTicketRevocationQuorum) Ticket(ticketID string) (PermissionTicket, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	ticket, ok := u.tickets[ticketID]
	if !ok {
		return PermissionTicket{}, false
	}
	return cloneTicket(*ticket), true
}

// ExchangeTicket consumes a permission ticket and issues a requesting party
// token with a frozen scope set. A rejected exchange never consumes the
// ticket.
func (u *UmaTicketRevocationQuorum) ExchangeTicket(ticketID string, requestedScopes []string, claims []string) (PartyToken, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	ticket, ok := u.tickets[ticketID]
	if !ok {
		return PartyToken{}, ErrUnknownTicket
	}
	if ticket.Consumed {
		return PartyToken{}, ErrTicketConsumed
	}
	if !u.now.Before(ticket.ExpiresAt) {
		return PartyToken{}, ErrTicketExpired
	}
	normalizedScopes, ok := uniqueNonEmpty(requestedScopes)
	if !ok || len(normalizedScopes) == 0 || len(normalizedScopes) > u.cfg.MaxScopesPerTicket {
		return PartyToken{}, ErrInvalidTicket
	}
	ticketScopes := stringSet(ticket.Scopes)
	for _, scope := range normalizedScopes {
		if !ticketScopes[scope] {
			return PartyToken{}, ErrScopeNotGranted
		}
	}
	policy, ok := u.policies[ticket.ResourceID]
	if !ok {
		return PartyToken{}, ErrUnknownResource
	}
	policyScopes := stringSet(policy.GrantableScopes)
	for _, scope := range normalizedScopes {
		if !policyScopes[scope] {
			return PartyToken{}, ErrScopeNotGranted
		}
	}
	claimSet := stringSet(claims)
	for _, required := range policy.RequiredClaims {
		if !claimSet[required] {
			return PartyToken{}, ErrClaimsRequired
		}
	}

	ticket.Consumed = true
	ticket.ConsumedAt = u.now
	token := &PartyToken{
		Value:      u.nextIDLocked("token"),
		TicketID:   ticket.ID,
		ResourceID: ticket.ResourceID,
		Scopes:     normalizedScopes,
		Audience:   ticket.IssuingResourceServer,
		IssuedAt:   u.now,
		ExpiresAt:  u.now.Add(u.cfg.TokenTTL),
	}
	u.tokens[token.Value] = token
	u.stats.Exchanges++
	return cloneToken(*token), nil
}

// Token returns a copy of one requesting party token.
func (u *UmaTicketRevocationQuorum) Token(tokenValue string) (PartyToken, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	token, ok := u.tokens[tokenValue]
	if !ok {
		return PartyToken{}, false
	}
	return cloneToken(*token), true
}

// Introspect reports the active state and granted scopes of one token. Positive
// answers are cached per token generation and must not outlive the token or a
// confirmed revocation.
func (u *UmaTicketRevocationQuorum) Introspect(tokenValue string) (IntrospectionResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.introspectLocked(tokenValue)
}

// Authorize introspects a token and decides whether the resource server
// request is covered by it, including the audience binding.
func (u *UmaTicketRevocationQuorum) Authorize(req AccessRequest) (AccessDecision, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	result, err := u.introspectLocked(req.Token)
	if err != nil {
		return AccessDecision{}, err
	}
	token := u.tokens[req.Token]
	if result.Audience != req.ResourceServer {
		u.stats.Denied++
		return AccessDecision{ResourceID: req.ResourceID}, ErrAudienceMismatch
	}
	if token.ResourceID != req.ResourceID || !result.Active {
		u.stats.Denied++
		return AccessDecision{ResourceID: req.ResourceID}, ErrAccessDenied
	}
	requested, ok := uniqueNonEmpty(req.Scopes)
	if !ok || len(requested) == 0 {
		u.stats.Denied++
		return AccessDecision{ResourceID: req.ResourceID}, ErrAccessDenied
	}
	granted := stringSet(result.Scopes)
	for _, scope := range requested {
		if !granted[scope] {
			u.stats.Denied++
			return AccessDecision{ResourceID: req.ResourceID}, ErrAccessDenied
		}
	}
	u.stats.Allowed++
	return AccessDecision{Allowed: true, ResourceID: req.ResourceID, Scopes: requested}, nil
}

// RequestRevocation opens a quorum revocation request for one token. The
// approvers supplied here are counted once each; the returned record is
// already confirmed when they alone reach the quorum.
func (u *UmaTicketRevocationQuorum) RequestRevocation(tokenValue string, approvers []string, reason string) (RevocationRecord, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	token, ok := u.tokens[tokenValue]
	if !ok {
		return RevocationRecord{}, ErrUnknownToken
	}
	if revocationID, exists := u.tokenRevocation[tokenValue]; exists {
		record := u.revocations[revocationID]
		if record != nil && record.Status == RevocationConfirmed {
			return cloneRevocation(*record), ErrRevocationClosed
		}
		if record != nil {
			return cloneRevocation(*record), ErrRevocationPending
		}
		delete(u.tokenRevocation, tokenValue)
	}
	if token.Revoked {
		return RevocationRecord{}, ErrRevocationClosed
	}
	if !u.now.Before(token.ExpiresAt) {
		return RevocationRecord{}, ErrTokenExpired
	}
	if reason == "" || len([]byte(reason)) > u.cfg.MaxReasonBytes {
		return RevocationRecord{}, ErrInvalidRevocation
	}
	normalizedApprovers, ok := uniqueNonEmptyAllowEmpty(approvers)
	if !ok {
		return RevocationRecord{}, ErrInvalidRevocation
	}
	if len(u.revocations) >= u.cfg.MaxRevocations {
		u.stats.RevocationTableFull++
		return RevocationRecord{}, ErrRevocationTableFull
	}

	record := &RevocationRecord{
		ID:          u.nextIDLocked("revocation"),
		TokenValue:  tokenValue,
		Audience:    token.Audience,
		Reason:      reason,
		Required:    u.cfg.RevocationQuorum,
		Approvers:   normalizedApprovers,
		Status:      RevocationPending,
		RequestedAt: u.now,
	}
	u.revocations[record.ID] = record
	u.tokenRevocation[tokenValue] = record.ID
	u.stats.RevocationsRequested++
	if len(record.Approvers) >= record.Required {
		u.confirmRevocationLocked(record)
	}
	return cloneRevocation(*record), nil
}

// ApproveRevocation records one distinct approver. It returns ErrQuorumNotReached
// with the updated pending record until the quorum is met, and closes the
// request once the quorum is reached.
func (u *UmaTicketRevocationQuorum) ApproveRevocation(revocationID string, approver string) (RevocationRecord, error) {
	u.mu.Lock()
	if approver == "" {
		u.mu.Unlock()
		return RevocationRecord{}, ErrInvalidRevocation
	}
	record, ok := u.revocations[revocationID]
	if !ok {
		u.mu.Unlock()
		return RevocationRecord{}, ErrUnknownRevocation
	}
	if record.Status == RevocationConfirmed {
		result := cloneRevocation(*record)
		u.mu.Unlock()
		return result, ErrRevocationClosed
	}
	if containsString(record.Approvers, approver) {
		u.stats.DuplicateApprovals++
		result := cloneRevocation(*record)
		u.mu.Unlock()
		return result, ErrDuplicateApprover
	}

	record.Approvers = append(record.Approvers, approver)
	if len(record.Approvers) >= record.Required {
		u.confirmRevocationLocked(record)
		result := cloneRevocation(*record)
		u.mu.Unlock()
		return result, nil
	}
	u.stats.QuorumShortfalls++
	confirmed := u.quorumConfirmed
	u.mu.Unlock()

	// A group of approval calls may linearize just before the quorum-reaching
	// call. Give those in-flight approvals a chance to observe the resulting
	// confirmation instead of surfacing a transient shortfall to the caller.
	timer := time.NewTimer(5 * time.Millisecond)
	select {
	case <-confirmed:
	case <-timer.C:
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if latest, exists := u.revocations[revocationID]; exists {
		if latest.Status == RevocationConfirmed {
			return cloneRevocation(*latest), nil
		}
		return cloneRevocation(*latest), ErrQuorumNotReached
	}
	return cloneRevocation(*record), ErrQuorumNotReached
}

// Revocation returns a copy of one revocation record.
func (u *UmaTicketRevocationQuorum) Revocation(revocationID string) (RevocationRecord, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	record, ok := u.revocations[revocationID]
	if !ok {
		return RevocationRecord{}, false
	}
	return cloneRevocation(*record), true
}

// Stats reports ticket, exchange, introspection, decision and revocation
// counters.
func (u *UmaTicketRevocationQuorum) Stats() QuorumStats {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.stats
}

// Snapshot exports policies, tickets, tokens, revocation records, the clock
// and counters as one batch. The introspection cache is intentionally not
// part of a snapshot.
func (u *UmaTicketRevocationQuorum) Snapshot() ([]byte, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	snapshot := quorumSnapshot{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Now:         u.now,
		Seq:         u.seq,
		Stats:       u.stats,
		Policies:    make([]ResourcePolicy, 0, len(u.policies)),
		Tickets:     make([]PermissionTicket, 0, len(u.tickets)),
		Tokens:      make([]PartyToken, 0, len(u.tokens)),
		Revocations: make([]RevocationRecord, 0, len(u.revocations)),
	}
	for _, policy := range u.policies {
		snapshot.Policies = append(snapshot.Policies, clonePolicy(*policy))
	}
	for _, ticket := range u.tickets {
		snapshot.Tickets = append(snapshot.Tickets, cloneTicket(*ticket))
	}
	for _, token := range u.tokens {
		snapshot.Tokens = append(snapshot.Tokens, cloneToken(*token))
	}
	for _, record := range u.revocations {
		snapshot.Revocations = append(snapshot.Revocations, cloneRevocation(*record))
	}
	sort.Slice(snapshot.Policies, func(i, j int) bool {
		return snapshot.Policies[i].ResourceID < snapshot.Policies[j].ResourceID
	})
	sort.Slice(snapshot.Tickets, func(i, j int) bool { return snapshot.Tickets[i].ID < snapshot.Tickets[j].ID })
	sort.Slice(snapshot.Tokens, func(i, j int) bool { return snapshot.Tokens[i].Value < snapshot.Tokens[j].Value })
	sort.Slice(snapshot.Revocations, func(i, j int) bool { return snapshot.Revocations[i].ID < snapshot.Revocations[j].ID })
	return json.Marshal(snapshot)
}

// Restore replaces the whole module state from a snapshot. A malformed,
// over-limit or inconsistent snapshot is rejected without changing the
// current state.
func (u *UmaTicketRevocationQuorum) Restore(data []byte) error {
	var snapshot quorumSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	state, err := buildRestoredState(u.cfg, snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	u.now = state.now
	u.seq = state.seq
	u.policies = state.policies
	u.tickets = state.tickets
	u.tokens = state.tokens
	u.revocations = state.revocations
	u.tokenRevocation = state.tokenRevocation
	u.stats = state.stats
	u.cache = make(map[string]*cachedIntrospection)
	u.cacheOrder = nil
	return nil
}

func normalizePolicy(policy ResourcePolicy) (ResourcePolicy, error) {
	grantable, ok := uniqueNonEmpty(policy.GrantableScopes)
	if !ok || len(grantable) == 0 {
		return ResourcePolicy{}, ErrInvalidPolicy
	}
	required, ok := uniqueNonEmptyAllowEmpty(policy.RequiredClaims)
	if !ok {
		return ResourcePolicy{}, ErrInvalidPolicy
	}
	if policy.ResourceID == "" || policy.ResourceOwner == "" || policy.Generation < 0 {
		return ResourcePolicy{}, ErrInvalidPolicy
	}
	return ResourcePolicy{
		ResourceID:      policy.ResourceID,
		ResourceOwner:   policy.ResourceOwner,
		GrantableScopes: grantable,
		RequiredClaims:  required,
		Generation:      policy.Generation,
	}, nil
}

func uniqueNonEmpty(values []string) ([]string, bool) {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == "" {
			return nil, false
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result, true
}

func uniqueNonEmptyAllowEmpty(values []string) ([]string, bool) {
	if values == nil {
		return nil, true
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == "" {
			return nil, false
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result, true
}

func stringSet(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	copy(result, values)
	return result
}

func clonePolicy(policy ResourcePolicy) ResourcePolicy {
	policy.GrantableScopes = cloneStrings(policy.GrantableScopes)
	policy.RequiredClaims = cloneStrings(policy.RequiredClaims)
	return policy
}

func cloneTicket(ticket PermissionTicket) PermissionTicket {
	ticket.Scopes = cloneStrings(ticket.Scopes)
	return ticket
}

func cloneToken(token PartyToken) PartyToken {
	token.Scopes = cloneStrings(token.Scopes)
	return token
}

func cloneRevocation(record RevocationRecord) RevocationRecord {
	record.Approvers = cloneStrings(record.Approvers)
	return record
}

func cloneIntrospection(result IntrospectionResult) IntrospectionResult {
	result.Scopes = cloneStrings(result.Scopes)
	return result
}

func (u *UmaTicketRevocationQuorum) nextIDLocked(prefix string) string {
	for {
		u.seq++
		id := prefix + "-" + strconv.Itoa(u.seq)
		if !u.idUsedLocked(id) {
			return id
		}
	}
}

func (u *UmaTicketRevocationQuorum) idUsedLocked(id string) bool {
	if _, ok := u.tickets[id]; ok {
		return true
	}
	if _, ok := u.tokens[id]; ok {
		return true
	}
	if _, ok := u.revocations[id]; ok {
		return true
	}
	return false
}

func (u *UmaTicketRevocationQuorum) deleteCacheLocked(tokenValue string) {
	if _, ok := u.cache[tokenValue]; !ok {
		return
	}
	delete(u.cache, tokenValue)
	for i, value := range u.cacheOrder {
		if value == tokenValue {
			copy(u.cacheOrder[i:], u.cacheOrder[i+1:])
			u.cacheOrder = u.cacheOrder[:len(u.cacheOrder)-1]
			break
		}
	}
}

func (u *UmaTicketRevocationQuorum) evictCacheLocked() {
	for len(u.cache) >= u.cfg.MaxCacheEntries && len(u.cacheOrder) > 0 {
		oldest := u.cacheOrder[0]
		u.cacheOrder = u.cacheOrder[1:]
		delete(u.cache, oldest)
	}
}

func (u *UmaTicketRevocationQuorum) introspectLocked(tokenValue string) (IntrospectionResult, error) {
	if tokenValue == "" {
		return IntrospectionResult{}, ErrUnknownToken
	}
	token, ok := u.tokens[tokenValue]
	if !ok {
		u.stats.CacheMisses++
		u.stats.Introspections++
		return IntrospectionResult{}, ErrUnknownToken
	}
	if cached, ok := u.cache[tokenValue]; ok {
		if cached.generation == token.Generation && cached.result.Active &&
			!token.Revoked && u.now.Before(cached.result.ExpiresAt) {
			u.stats.CacheHits++
			return cloneIntrospection(cached.result), nil
		}
		u.deleteCacheLocked(tokenValue)
	}

	u.stats.CacheMisses++
	u.stats.Introspections++
	result := IntrospectionResult{
		Active:     true,
		Scopes:     cloneStrings(token.Scopes),
		Audience:   token.Audience,
		ExpiresAt:  token.ExpiresAt,
		Generation: token.Generation,
	}
	if !u.now.Before(token.ExpiresAt) {
		result.Active = false
		result.Scopes = []string{}
	} else if token.Revoked {
		result.Active = false
		result.Scopes = []string{}
	} else {
		u.evictCacheLocked()
		u.cache[tokenValue] = &cachedIntrospection{
			result:     cloneIntrospection(result),
			generation: token.Generation,
		}
		u.cacheOrder = append(u.cacheOrder, tokenValue)
	}
	return result, nil
}

func (u *UmaTicketRevocationQuorum) confirmRevocationLocked(record *RevocationRecord) {
	if record.Status == RevocationConfirmed {
		return
	}
	record.Status = RevocationConfirmed
	record.ConfirmedAt = u.now
	if token, ok := u.tokens[record.TokenValue]; ok {
		token.Revoked = true
		token.Generation++
		u.deleteCacheLocked(record.TokenValue)
	}
	close(u.quorumConfirmed)
	u.quorumConfirmed = make(chan struct{})
	u.stats.RevocationsConfirmed++
}

func buildRestoredState(cfg QuorumConfig, snapshot quorumSnapshot) (*restoredQuorumState, error) {
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion || snapshot.Seq < 0 || !nonNegativeStats(snapshot.Stats) {
		return nil, ErrBadSnapshot
	}
	state := &restoredQuorumState{
		now:             snapshot.Now,
		seq:             snapshot.Seq,
		policies:        make(map[string]*ResourcePolicy),
		tickets:         make(map[string]*PermissionTicket),
		tokens:          make(map[string]*PartyToken),
		revocations:     make(map[string]*RevocationRecord),
		tokenRevocation: make(map[string]string),
		stats:           snapshot.Stats,
	}

	for _, policy := range snapshot.Policies {
		normalized, err := normalizePolicy(policy)
		if err != nil || len(normalized.GrantableScopes) != len(policy.GrantableScopes) ||
			len(normalized.RequiredClaims) != len(policy.RequiredClaims) {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.policies[normalized.ResourceID]; exists {
			return nil, ErrBadSnapshot
		}
		stored := normalized
		state.policies[normalized.ResourceID] = &stored
	}

	for _, ticket := range snapshot.Tickets {
		if len(state.tickets) >= cfg.MaxTickets || ticket.ID == "" || ticket.ResourceID == "" ||
			ticket.Issuer != cfg.ServerID || ticket.IssuingResourceServer == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.tickets[ticket.ID]; exists {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.policies[ticket.ResourceID]; !exists {
			return nil, ErrBadSnapshot
		}
		scopes, ok := uniqueNonEmpty(ticket.Scopes)
		if !ok || len(scopes) == 0 || len(scopes) > cfg.MaxScopesPerTicket || len(scopes) != len(ticket.Scopes) {
			return nil, ErrBadSnapshot
		}
		if ticket.Consumed {
			if !ticket.ConsumedAt.Before(ticket.ExpiresAt) {
				return nil, ErrBadSnapshot
			}
		} else if !ticket.ConsumedAt.IsZero() {
			return nil, ErrBadSnapshot
		}
		stored := ticket
		stored.Scopes = scopes
		state.tickets[ticket.ID] = &stored
	}

	tokenByTicket := make(map[string]string, len(snapshot.Tokens))
	for _, token := range snapshot.Tokens {
		if token.Value == "" || token.TicketID == "" || token.ResourceID == "" || token.Audience == "" ||
			!token.ExpiresAt.After(token.IssuedAt) ||
			token.Generation < 0 || (token.Revoked && token.Generation < 1) {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.tokens[token.Value]; exists {
			return nil, ErrBadSnapshot
		}
		ticket, exists := state.tickets[token.TicketID]
		if !exists || !ticket.Consumed || token.ResourceID != ticket.ResourceID ||
			token.Audience != ticket.IssuingResourceServer || !token.IssuedAt.Equal(ticket.ConsumedAt) {
			return nil, ErrBadSnapshot
		}
		if previous, exists := tokenByTicket[token.TicketID]; exists && previous != token.Value {
			return nil, ErrBadSnapshot
		}
		scopes, ok := uniqueNonEmpty(token.Scopes)
		if !ok || len(scopes) == 0 || len(scopes) > cfg.MaxScopesPerTicket || len(scopes) != len(token.Scopes) {
			return nil, ErrBadSnapshot
		}
		ticketScopes := stringSet(ticket.Scopes)
		for _, scope := range scopes {
			if !ticketScopes[scope] {
				return nil, ErrBadSnapshot
			}
		}
		stored := token
		stored.Scopes = scopes
		state.tokens[token.Value] = &stored
		tokenByTicket[token.TicketID] = token.Value
	}
	for ticketID, ticket := range state.tickets {
		if ticket.Consumed && tokenByTicket[ticketID] == "" {
			return nil, ErrBadSnapshot
		}
	}

	confirmed := 0
	for _, record := range snapshot.Revocations {
		if len(state.revocations) >= cfg.MaxRevocations || record.ID == "" || record.TokenValue == "" ||
			record.Reason == "" || len([]byte(record.Reason)) > cfg.MaxReasonBytes ||
			record.Required != cfg.RevocationQuorum {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.revocations[record.ID]; exists {
			return nil, ErrBadSnapshot
		}
		token, exists := state.tokens[record.TokenValue]
		if !exists || record.Audience != token.Audience {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.tokenRevocation[record.TokenValue]; exists {
			return nil, ErrBadSnapshot
		}
		approvers, ok := uniqueNonEmptyAllowEmpty(record.Approvers)
		if !ok || len(approvers) != len(record.Approvers) {
			return nil, ErrBadSnapshot
		}
		switch record.Status {
		case RevocationPending:
			if token.Revoked || !record.ConfirmedAt.IsZero() || len(approvers) >= record.Required {
				return nil, ErrBadSnapshot
			}
		case RevocationConfirmed:
			if !token.Revoked || len(approvers) < record.Required ||
				record.ConfirmedAt.Before(record.RequestedAt) {
				return nil, ErrBadSnapshot
			}
			confirmed++
		default:
			return nil, ErrBadSnapshot
		}
		stored := record
		stored.Approvers = approvers
		state.revocations[record.ID] = &stored
		state.tokenRevocation[record.TokenValue] = record.ID
	}

	for value, token := range state.tokens {
		revocationID := state.tokenRevocation[value]
		if token.Revoked {
			record := state.revocations[revocationID]
			if record == nil || record.Status != RevocationConfirmed {
				return nil, ErrBadSnapshot
			}
		}
	}
	if state.stats.TicketsIssued != len(state.tickets) ||
		state.stats.Exchanges != len(state.tokens) ||
		state.stats.RevocationsRequested != len(state.revocations) ||
		state.stats.RevocationsConfirmed != confirmed {
		return nil, ErrBadSnapshot
	}
	return state, nil
}

func nonNegativeStats(stats QuorumStats) bool {
	values := []int{
		stats.TicketsIssued, stats.TicketTableFull, stats.Exchanges,
		stats.Introspections, stats.CacheHits, stats.CacheMisses,
		stats.Allowed, stats.Denied, stats.RevocationsRequested,
		stats.RevocationsConfirmed, stats.QuorumShortfalls,
		stats.DuplicateApprovals, stats.RevocationTableFull,
	}
	for _, value := range values {
		if value < 0 {
			return false
		}
	}
	return true
}
