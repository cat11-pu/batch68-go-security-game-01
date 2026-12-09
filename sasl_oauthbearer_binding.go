package task

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Errors reported while binding an OAUTHBEARER identity to a connection.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrConnUnknown      = errors.New("connection unknown")
	ErrConnExists       = errors.New("connection already registered")
	ErrConnTerminated   = errors.New("connection terminated")
	ErrAlreadyBound     = errors.New("connection already bound")
	ErrTokenTooLarge    = errors.New("bearer token exceeds the byte budget")
	ErrHostTooLong      = errors.New("host field exceeds the byte budget")
	ErrIssuerNotAllowed = errors.New("issuer not allowed")
	ErrTokenExpired     = errors.New("token expired")
	ErrScopeMissing     = errors.New("required scope missing")
	ErrAudienceMismatch = errors.New("token audience does not cover the connection")
	ErrMappingRequired  = errors.New("authorization identity mapping required")
	ErrMappingConflict  = errors.New("authorization identity already mapped")
	ErrMappingScope     = errors.New("mapping scope exceeds the token scope")
	ErrChallengeBudget  = errors.New("error challenge budget exhausted")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

const negativeCacheTTL = 10 * time.Second

// OauthConfig carries the accepted issuers, the default ports per scheme and
// the hard limits of the binding service.
type OauthConfig struct {
	AllowedIssuers  []string
	MaxTokenBytes   int
	MaxHostBytes    int
	MaxCacheEntries int
	MaxChallenges   int
	MaxClockSkew    time.Duration
	DefaultPorts    map[string]int
}

// InitialResponse is the single client message of the exchange: authorization
// identity, connection host and port, scheme and the bearer token.
type InitialResponse struct {
	AuthzID string
	Host    string
	Port    int
	Scheme  string
	Token   string
	Scopes  []string
}

// TokenFacts is the introspection result of one bearer token.
type TokenFacts struct {
	Issuer    string
	Subject   string
	Audience  []string
	Scopes    []string
	ExpiresAt time.Time
}

// TokenResolver introspects a bearer token. Implementations are supplied by
// the caller and must not be called with a cached token.
type TokenResolver interface {
	Resolve(token string) (TokenFacts, error)
}

// AuthState is the progress of one connection.
type AuthState int

const (
	// AuthUnauthenticated means the connection is open but no identity is bound.
	AuthUnauthenticated AuthState = iota
	// AuthChallenged means an error challenge was issued.
	AuthChallenged
	// AuthBound means the authorization identity is bound to the connection.
	AuthBound
	// AuthTerminated means the connection fails closed.
	AuthTerminated
)

// AuthOutcome is the public view of one connection.
type AuthOutcome struct {
	ConnID  string
	AuthzID string
	Subject string
	State   AuthState
}

// CacheStats reports introspection cache counters.
type CacheStats struct {
	Positive int
	Negative int
	Hits     int
	Misses   int
}

// OauthStats reports connection and challenge counters.
type OauthStats struct {
	Begun      int
	Accepted   int
	Rejected   int
	Challenges int
	Terminated int
}

type oauthConnection struct {
	id         string
	state      AuthState
	authzID    string
	subject    string
	audience   string
	scheme     string
	host       string
	port       int
	challenges int
}

type oauthMapping struct {
	authzID string
	subject string
	scopes  []string
}

type oauthCacheEntry struct {
	key       string
	facts     TokenFacts
	positive  bool
	expiresAt time.Time
}

var uniformChallenge = []byte(`{"status":"invalid_token","error":"invalid_token","error_description":"OAUTHBEARER authentication failed"}`)

// SaslOauthbearerBinding owns the per connection exchange state, the identity
// mappings and the introspection cache generations.
type SaslOauthbearerBinding struct {
	cfg      OauthConfig
	resolver TokenResolver
	now      time.Time
	mu       sync.Mutex

	connections map[string]*oauthConnection
	mappings    map[string]*oauthMapping
	cache       map[string]*list.Element
	lru         *list.List
	generation  uint64
	stats       OauthStats
	cacheStats  CacheStats
}

// NewSaslOauthbearerBinding builds a binding service around the given resolver.
func NewSaslOauthbearerBinding(cfg OauthConfig, resolver TokenResolver) *SaslOauthbearerBinding {
	return &SaslOauthbearerBinding{
		cfg:         cfg,
		resolver:    resolver,
		connections: make(map[string]*oauthConnection),
		mappings:    make(map[string]*oauthMapping),
		cache:       make(map[string]*list.Element),
		lru:         list.New(),
	}
}

// Config returns the limits the service was built with.
func (s *SaslOauthbearerBinding) Config() OauthConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the module clock used for token expiry and cache expiry.
func (s *SaslOauthbearerBinding) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

func (s *SaslOauthbearerBinding) nowLocked() time.Time {
	if !s.now.IsZero() {
		return s.now
	}
	return time.Now()
}

func (s *SaslOauthbearerBinding) ensureLocked() {
	if s.connections == nil {
		s.connections = make(map[string]*oauthConnection)
	}
	if s.mappings == nil {
		s.mappings = make(map[string]*oauthMapping)
	}
	if s.cache == nil {
		s.cache = make(map[string]*list.Element)
	}
	if s.lru == nil {
		s.lru = list.New()
	}
}

func connectionOutcome(conn *oauthConnection) AuthOutcome {
	return AuthOutcome{ConnID: conn.id, AuthzID: conn.authzID, Subject: conn.subject, State: conn.state}
}

// Begin registers a new unauthenticated connection.
func (s *SaslOauthbearerBinding) Begin(connID string) error {
	if strings.TrimSpace(connID) == "" {
		return ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()
	if _, exists := s.connections[connID]; exists {
		return ErrConnExists
	}
	s.connections[connID] = &oauthConnection{id: connID, state: AuthUnauthenticated}
	s.stats.Begun++
	return nil
}

// Challenge issues the uniform error challenge on an open connection and
// counts it against the per-connection challenge budget.
func (s *SaslOauthbearerBinding) Challenge(connID string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()

	conn, ok := s.connections[connID]
	if !ok {
		return nil, ErrConnUnknown
	}
	switch conn.state {
	case AuthTerminated:
		return nil, ErrConnTerminated
	case AuthBound:
		return nil, ErrAlreadyBound
	}

	if s.cfg.MaxChallenges <= 0 || conn.challenges >= s.cfg.MaxChallenges {
		return nil, ErrChallengeBudget
	}

	conn.challenges++
	conn.state = AuthChallenged
	s.stats.Challenges++
	return append([]byte(nil), uniformChallenge...), nil
}

// EmptyResponse terminates a connection after a challenge.
func (s *SaslOauthbearerBinding) EmptyResponse(connID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()

	conn, ok := s.connections[connID]
	if !ok {
		return ErrConnUnknown
	}
	if conn.state == AuthTerminated {
		return ErrConnTerminated
	}
	conn.state = AuthTerminated
	s.stats.Terminated++
	return nil
}

// RegisterMapping records the authorization identity to token subject mapping
// and the scopes the mapping may use.
func (s *SaslOauthbearerBinding) RegisterMapping(authzID string, subject string, scopes []string) error {
	if strings.TrimSpace(authzID) == "" || strings.TrimSpace(subject) == "" {
		return ErrInvalidRequest
	}
	normalizedScopes, err := normalizeScopeList(scopes)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()

	if existing, ok := s.mappings[authzID]; ok {
		if existing.subject != subject || !sameScopeSet(existing.scopes, normalizedScopes) {
			return ErrMappingConflict
		}
		existing.scopes = append([]string(nil), normalizedScopes...)
		return nil
	}

	s.mappings[authzID] = &oauthMapping{authzID: authzID, subject: subject, scopes: normalizedScopes}
	return nil
}

// NormalizeAudience returns the canonical scheme, host and port form of the
// connection, filling the default port of the scheme when it is missing.
func (s *SaslOauthbearerBinding) NormalizeAudience(scheme string, host string, port int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	canonical, _, err := canonicalConnectionAudience(scheme, host, port, s.cfg)
	return canonical, err
}

// Outcome returns the public view of one connection.
func (s *SaslOauthbearerBinding) Outcome(connID string) (AuthOutcome, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.connections[connID]
	if !ok {
		return AuthOutcome{}, false
	}
	return connectionOutcome(conn), true
}

// InvalidateCache advances the introspection cache generation.
func (s *SaslOauthbearerBinding) InvalidateCache() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()
	s.generation++
	s.lru.Init()
	s.cache = make(map[string]*list.Element)
	s.lru = list.New()
	return nil
}

// CacheStats reports introspection cache counters.
func (s *SaslOauthbearerBinding) CacheStats() CacheStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()
	now := s.nowLocked()
	s.pruneExpiredCacheLocked(now)

	result := s.cacheStats
	for _, element := range s.cache {
		entry := element.Value.(*oauthCacheEntry)
		if entry.positive {
			result.Positive++
		} else {
			result.Negative++
		}
	}
	return result
}

// Stats reports connection and challenge counters.
func (s *SaslOauthbearerBinding) Stats() OauthStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// SubmitInitial consumes the single initial response of a connection and binds
// the authorization identity when the token and the audience validate.
func (s *SaslOauthbearerBinding) SubmitInitial(connID string, resp InitialResponse) (AuthOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()

	conn, ok := s.connections[connID]
	if !ok {
		return AuthOutcome{}, ErrConnUnknown
	}

	switch conn.state {
	case AuthBound:
		s.stats.Rejected++
		return connectionOutcome(conn), ErrAlreadyBound
	case AuthTerminated:
		s.stats.Rejected++
		return connectionOutcome(conn), ErrConnTerminated
	}

	if err := validateInitialResponse(resp, s.cfg); err != nil {
		return s.rejectConnectionLocked(conn, err)
	}
	expectedAudience, effectivePort, err := canonicalConnectionAudience(resp.Scheme, resp.Host, resp.Port, s.cfg)
	if err != nil {
		return s.rejectConnectionLocked(conn, err)
	}

	now := s.nowLocked()
	cacheKey := tokenCacheKey(resp.Token)
	facts, cacheHit := s.lookupCacheLocked(cacheKey, now)
	if cacheHit {
		s.cacheStats.Hits++
	} else {
		s.cacheStats.Misses++
		if s.resolver == nil {
			return s.rejectConnectionLocked(conn, errors.New("token resolver is unavailable"))
		}
		resolved, resolveErr := s.resolver.Resolve(resp.Token)
		if resolveErr != nil {
			s.storeCacheLocked(&oauthCacheEntry{key: cacheKey, positive: false, expiresAt: now.Add(negativeCacheTTL)})
			return s.rejectConnectionLocked(conn, fmt.Errorf("resolve bearer token: %w", resolveErr))
		}
		facts = resolved
		s.storeCacheLocked(&oauthCacheEntry{
			key:       cacheKey,
			facts:     facts,
			positive:  true,
			expiresAt: cacheExpiry(facts, now, s.cfg.MaxClockSkew),
		})
	}

	if !allowedIssuer(facts.Issuer, s.cfg.AllowedIssuers) {
		return s.rejectConnectionLocked(conn, ErrIssuerNotAllowed)
	}
	if tokenExpired(facts.ExpiresAt, now, s.cfg.MaxClockSkew) {
		return s.rejectConnectionLocked(conn, ErrTokenExpired)
	}
	if !audienceCovers(facts.Audience, expectedAudience, s.cfg.DefaultPorts) {
		return s.rejectConnectionLocked(conn, ErrAudienceMismatch)
	}
	if !hasAllScopes(resp.Scopes, facts.Scopes) {
		return s.rejectConnectionLocked(conn, ErrScopeMissing)
	}

	authzID := resp.AuthzID
	if strings.TrimSpace(authzID) == "" {
		authzID = facts.Subject
	}

	if mapping, mapped := s.mappings[authzID]; mapped {
		if mapping.subject != facts.Subject {
			return s.rejectConnectionLocked(conn, ErrMappingConflict)
		}
		if !hasAllScopes(mapping.scopes, facts.Scopes) {
			return s.rejectConnectionLocked(conn, ErrMappingScope)
		}
		if !hasAllScopes(resp.Scopes, mapping.scopes) {
			return s.rejectConnectionLocked(conn, ErrMappingScope)
		}
	} else if authzID != facts.Subject {
		return s.rejectConnectionLocked(conn, ErrMappingRequired)
	}

	conn.state = AuthBound
	conn.authzID = authzID
	conn.subject = facts.Subject
	conn.audience = expectedAudience
	conn.scheme = strings.ToLower(strings.TrimSpace(resp.Scheme))
	conn.host = canonicalHostName(resp.Host)
	conn.port = effectivePort
	s.stats.Accepted++
	return connectionOutcome(conn), nil
}

func (s *SaslOauthbearerBinding) rejectConnectionLocked(conn *oauthConnection, err error) (AuthOutcome, error) {
	conn.state = AuthTerminated
	s.stats.Rejected++
	s.stats.Terminated++
	return connectionOutcome(conn), err
}

func validateInitialResponse(resp InitialResponse, cfg OauthConfig) error {
	if strings.TrimSpace(resp.Token) == "" {
		return ErrInvalidRequest
	}
	if cfg.MaxTokenBytes > 0 && len(resp.Token) > cfg.MaxTokenBytes {
		return ErrTokenTooLarge
	}
	if strings.TrimSpace(resp.Host) == "" {
		return ErrInvalidRequest
	}
	if cfg.MaxHostBytes > 0 && len(resp.Host) > cfg.MaxHostBytes {
		return ErrHostTooLong
	}
	if strings.TrimSpace(resp.Scheme) == "" {
		return ErrInvalidRequest
	}
	if resp.Port < 0 || resp.Port > 65535 {
		return ErrInvalidRequest
	}
	for _, scope := range resp.Scopes {
		if strings.TrimSpace(scope) == "" {
			return ErrInvalidRequest
		}
	}
	return nil
}

func tokenCacheKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func cacheExpiry(facts TokenFacts, now time.Time, skew time.Duration) time.Time {
	if !facts.ExpiresAt.IsZero() {
		return facts.ExpiresAt.Add(skew)
	}
	return now.Add(60 * time.Second)
}

func tokenExpired(expiresAt time.Time, now time.Time, skew time.Duration) bool {
	if expiresAt.IsZero() {
		return true
	}
	if skew < 0 {
		skew = 0
	}
	return now.After(expiresAt.Add(skew))
}

func allowedIssuer(issuer string, allowed []string) bool {
	for _, candidate := range allowed {
		if candidate != "" && candidate == issuer {
			return true
		}
	}
	return false
}

func hasAllScopes(required []string, granted []string) bool {
	grantedSet := make(map[string]struct{}, len(granted))
	for _, scope := range granted {
		grantedSet[scope] = struct{}{}
	}
	for _, scope := range required {
		if _, ok := grantedSet[scope]; !ok {
			return false
		}
	}
	return true
}

func normalizeScopeList(scopes []string) ([]string, error) {
	normalized := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		if strings.TrimSpace(scope) == "" {
			return nil, ErrInvalidRequest
		}
		if _, ok := seen[scope]; ok {
			continue
		}
		seen[scope] = struct{}{}
		normalized = append(normalized, scope)
	}
	return normalized, nil
}

func sameScopeSet(left []string, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	leftSet := make(map[string]struct{}, len(left))
	for _, scope := range left {
		leftSet[scope] = struct{}{}
	}
	for _, scope := range right {
		if _, ok := leftSet[scope]; !ok {
			return false
		}
	}
	return true
}

func (s *SaslOauthbearerBinding) lookupCacheLocked(key string, now time.Time) (TokenFacts, bool) {
	element, ok := s.cache[key]
	if !ok {
		return TokenFacts{}, false
	}
	entry := element.Value.(*oauthCacheEntry)
	if now.After(entry.expiresAt) {
		s.removeCacheElementLocked(key, element)
		return TokenFacts{}, false
	}
	s.lru.MoveToBack(element)
	return entry.facts, true
}

func (s *SaslOauthbearerBinding) storeCacheLocked(entry *oauthCacheEntry) {
	limit := s.cfg.MaxCacheEntries
	if limit <= 0 {
		return
	}
	if existing, ok := s.cache[entry.key]; ok {
		s.lru.Remove(existing)
		delete(s.cache, entry.key)
	}
	for s.lru.Len() >= limit {
		oldest := s.lru.Front()
		if oldest == nil {
			break
		}
		oldEntry := oldest.Value.(*oauthCacheEntry)
		s.lru.Remove(oldest)
		delete(s.cache, oldEntry.key)
	}
	element := s.lru.PushBack(entry)
	s.cache[entry.key] = element
}

func (s *SaslOauthbearerBinding) removeCacheElementLocked(key string, element *list.Element) {
	s.lru.Remove(element)
	delete(s.cache, key)
}

func (s *SaslOauthbearerBinding) pruneExpiredCacheLocked(now time.Time) {
	for key, element := range s.cache {
		entry := element.Value.(*oauthCacheEntry)
		if now.After(entry.expiresAt) {
			s.removeCacheElementLocked(key, element)
		}
	}
}
