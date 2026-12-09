package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
)

// Errors reported while applying dynamic authorization requests.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrClientUnknown     = errors.New("client unknown")
	ErrSessionUnknown    = errors.New("session unknown")
	ErrSessionConflict   = errors.New("session binding conflict")
	ErrSessionTerminated = errors.New("session terminated")
	ErrGenerationStale   = errors.New("session generation stale")
	ErrAttributeInvalid  = errors.New("attribute invalid")
	ErrBudgetExceeded    = errors.New("budget exceeded")
)

const (
	defaultMaxPendingPerClient = 10
	defaultMaxAttributesBytes  = 256
	defaultMaxCandidates       = 8
	replayCacheLimit           = 128
	activeState                = "active"
	terminatedState            = "terminated"
)

// CoaConfig bounds per-client request pressure, attributes and candidate
// sessions.
type CoaConfig struct {
	MaxPendingPerClient int
	MaxAttributesBytes  int
	MaxCandidates       int
	ReplayWindow        int64
}

// ClientConfig is one network access server allowed to send dynamic
// authorization requests.
type ClientConfig struct {
	Address string
	Secret  string
}

// Attribute is one RAS attribute of a session.
type Attribute struct {
	Name  string
	Value string
}

// SessionBinding is the registration form of one access session.
type SessionBinding struct {
	SessionID  string
	User       string
	NasAddress string
	NasPort    int
	Attributes []Attribute
}

// SessionView is the public view of one access session.
type SessionView struct {
	SessionID  string
	User       string
	NasAddress string
	NasPort    int
	Attributes []Attribute
	Generation uint64
	State      string
}

// CoaRequest is one change-authorization or disconnect request.
type CoaRequest struct {
	Code          string
	Identifier    string
	ClientAddress string
	UserName      string
	SessionID     string
	NasAddress    string
	NasPort       int
	Attributes    []Attribute
	Authenticator []byte
	Generation    uint64
	ReceivedAt    int64
}

// CoaResponse is the answer returned to the network access server.
type CoaResponse struct {
	Code       string
	Identifier string
	SessionID  string
	Generation uint64
	Reason     string
	Replayed   bool
}

// CoaStats reports server counters.
type CoaStats struct {
	Clients    int
	Sessions   int
	Acked      int
	Nacked     int
	Replays    int
	Terminated int
}

type sessionState struct {
	id         string
	user       string
	nasAddress string
	nasPort    int
	attributes []Attribute
	generation uint64
	state      string
}

type replayEntry struct {
	idDigest [32]byte
	response CoaResponse
	sequence uint64
}

// RadiusCoaSession applies dynamic authorization and disconnect requests to
// access sessions with authenticator checks, unique binding and generation
// guarded updates.
type RadiusCoaSession struct {
	cfg CoaConfig

	mu           sync.RWMutex
	clients      map[string]ClientConfig
	sessions     map[string]*sessionState
	replayCache  map[[32]byte]*replayEntry
	replayByName map[[32]byte]map[[32]byte]struct{}
	replaySeq    uint64
	acked        int
	nacked       int
	replays      int
	terminated   int

	pendingMu   sync.Mutex
	pendingCond *sync.Cond
	pending     map[string]int
}

// NewRadiusCoaSession builds a server with the given limits.
func NewRadiusCoaSession(cfg CoaConfig) *RadiusCoaSession {
	s := &RadiusCoaSession{
		cfg:          cfg,
		clients:      make(map[string]ClientConfig),
		sessions:     make(map[string]*sessionState),
		replayCache:  make(map[[32]byte]*replayEntry),
		replayByName: make(map[[32]byte]map[[32]byte]struct{}),
		pending:      make(map[string]int),
	}
	s.pendingCond = sync.NewCond(&s.pendingMu)
	return s
}

// Config returns the configured limits.
func (s *RadiusCoaSession) Config() CoaConfig {
	if s == nil {
		return CoaConfig{}
	}
	return s.cfg
}

// RegisterClient registers one allowed network access server.
func (s *RadiusCoaSession) RegisterClient(client ClientConfig) error {
	if s == nil {
		return ErrInvalidRequest
	}
	if client.Address == "" || client.Secret == "" {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.clients[client.Address]; exists {
		return ErrInvalidRequest
	}
	s.clients[client.Address] = client
	return nil
}

// RegisterSession registers one active access session.
func (s *RadiusCoaSession) RegisterSession(binding SessionBinding) (SessionView, error) {
	if s == nil {
		return SessionView{}, ErrInvalidRequest
	}
	if binding.SessionID == "" || binding.User == "" || binding.NasAddress == "" || binding.NasPort <= 0 {
		return SessionView{}, ErrInvalidRequest
	}
	if err := s.validateAttributes(binding.Attributes); err != nil {
		return SessionView{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.sessions[binding.SessionID]; exists {
		return SessionView{}, ErrSessionConflict
	}
	st := &sessionState{
		id:         binding.SessionID,
		user:       binding.User,
		nasAddress: binding.NasAddress,
		nasPort:    binding.NasPort,
		attributes: cloneAttributes(binding.Attributes),
		generation: 1,
		state:      activeState,
	}
	s.sessions[st.id] = st
	return sessionView(st), nil
}

// Receive verifies and applies one dynamic authorization request.
func (s *RadiusCoaSession) Receive(req CoaRequest) (CoaResponse, error) {
	if s == nil {
		return CoaResponse{Code: "nack", Identifier: req.Identifier, Reason: "invalid-request"}, ErrInvalidRequest
	}

	client, ok := s.findClient(req.ClientAddress)
	if !ok {
		s.recordNack()
		return nackResponse(req, "", 0, "client-unknown"), nil
	}
	verified, err := verifyAuthenticator(client.Secret, req)
	if err != nil {
		s.recordNack()
		return nackResponse(req, "", 0, "authenticator"), nil
	}
	if !verified {
		s.recordNack()
		return nackResponse(req, "", 0, "authenticator"), nil
	}
	if err := validateRequest(req); err != nil {
		s.recordNack()
		return nackResponse(req, "", 0, "invalid-request"), nil
	}
	s.acquirePending(req.ClientAddress)
	defer s.releasePending(req.ClientAddress)

	s.mu.Lock()
	defer s.mu.Unlock()

	key := replayKey(req.ClientAddress, req.Identifier)
	if entry, exists := s.replayCache[key]; exists {
		s.replays++
		s.nacked++
		generation := entry.response.Generation
		sessionID := entry.response.SessionID
		if st, ok := s.sessions[sessionID]; ok {
			generation = st.generation
		}
		return CoaResponse{
			Code:       "nack",
			Identifier: req.Identifier,
			SessionID:  sessionID,
			Generation: generation,
			Reason:     "replay",
			Replayed:   true,
		}, nil
	}

	if req.Code == "change-authorization" {
		if err := s.validateAttributes(req.Attributes); err != nil {
			response := nackResponse(req, req.SessionID, 0, "attributes")
			s.cacheResponseLocked(req, response)
			s.nacked++
			return response, nil
		}
	}

	st, matchErr := s.matchSessionLocked(req)
	if matchErr != nil {
		response := nackResponse(req, req.SessionID, 0, matchReason(matchErr))
		s.cacheResponseLocked(req, response)
		s.nacked++
		return response, nil
	}
	if st.state == terminatedState {
		response := nackResponse(req, st.id, st.generation, "terminated")
		s.cacheResponseLocked(req, response)
		s.nacked++
		return response, nil
	}
	if req.Generation != st.generation {
		response := nackResponse(req, st.id, st.generation, "generation")
		s.cacheResponseLocked(req, response)
		s.nacked++
		return response, nil
	}

	var response CoaResponse
	switch req.Code {
	case "change-authorization":
		st.attributes = cloneAttributes(req.Attributes)
		st.generation++
		response = CoaResponse{
			Code:       "ack",
			Identifier: req.Identifier,
			SessionID:  st.id,
			Generation: st.generation,
			Reason:     "applied",
		}
		s.acked++
	case "disconnect":
		st.state = terminatedState
		st.generation++
		response = CoaResponse{
			Code:       "ack",
			Identifier: req.Identifier,
			SessionID:  st.id,
			Generation: st.generation,
			Reason:     "terminated",
		}
		s.acked++
		s.terminated++
	default:
		response = nackResponse(req, st.id, st.generation, "invalid-request")
		s.nacked++
	}
	s.cacheResponseLocked(req, response)
	return response, nil
}

// VerifyAuthenticator checks the request authenticator against the shared
// secret of the source client.
func (s *RadiusCoaSession) VerifyAuthenticator(req CoaRequest) (bool, error) {
	client, ok := s.findClient(req.ClientAddress)
	if !ok {
		return false, ErrClientUnknown
	}
	return verifyAuthenticator(client.Secret, req)
}

// MatchSession resolves the unique session addressed by the binding attributes.
func (s *RadiusCoaSession) MatchSession(req CoaRequest) (SessionView, error) {
	if s == nil {
		return SessionView{}, ErrInvalidRequest
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, err := s.matchSessionLocked(req)
	if err != nil {
		return SessionView{}, err
	}
	if st.state == terminatedState {
		return sessionView(st), ErrSessionTerminated
	}
	return sessionView(st), nil
}

// Session returns one session.
func (s *RadiusCoaSession) Session(sessionID string) (SessionView, error) {
	if s == nil {
		return SessionView{}, ErrSessionUnknown
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.sessions[sessionID]
	if !ok {
		return SessionView{}, ErrSessionUnknown
	}
	return sessionView(st), nil
}

// ApplyAttributes atomically replaces the authorization attributes of one
// session at the expected generation.
func (s *RadiusCoaSession) ApplyAttributes(sessionID string, generation uint64, attrs []Attribute) (SessionView, error) {
	if s == nil {
		return SessionView{}, ErrSessionUnknown
	}
	if err := s.validateAttributes(attrs); err != nil {
		return SessionView{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.sessions[sessionID]
	if !ok {
		return SessionView{}, ErrSessionUnknown
	}
	if st.state == terminatedState {
		return SessionView{}, ErrSessionTerminated
	}
	if generation != st.generation {
		return SessionView{}, ErrGenerationStale
	}
	st.attributes = cloneAttributes(attrs)
	st.generation++
	return sessionView(st), nil
}

// Terminate ends one session at the expected generation.
func (s *RadiusCoaSession) Terminate(sessionID string, generation uint64) (SessionView, error) {
	if s == nil {
		return SessionView{}, ErrSessionUnknown
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.sessions[sessionID]
	if !ok {
		return SessionView{}, ErrSessionUnknown
	}
	if st.state == terminatedState {
		return SessionView{}, ErrSessionTerminated
	}
	if generation != st.generation {
		return SessionView{}, ErrGenerationStale
	}
	st.state = terminatedState
	st.generation++
	s.terminated++
	return sessionView(st), nil
}

// Replay returns the cached answer for one request identifier.
func (s *RadiusCoaSession) Replay(identifier string) (CoaResponse, bool, error) {
	if s == nil {
		return CoaResponse{}, false, nil
	}
	idDigest := identifierDigest(identifier)
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := s.replayByName[idDigest]
	var selected *replayEntry
	for key := range keys {
		entry := s.replayCache[key]
		if entry == nil {
			continue
		}
		if selected == nil || entry.sequence > selected.sequence {
			selected = entry
		}
	}
	if selected == nil {
		return CoaResponse{}, false, nil
	}
	return selected.response, true, nil
}

// Stats returns the accumulated counters.
func (s *RadiusCoaSession) Stats() CoaStats {
	if s == nil {
		return CoaStats{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return CoaStats{
		Clients:    len(s.clients),
		Sessions:   len(s.sessions),
		Acked:      s.acked,
		Nacked:     s.nacked,
		Replays:    s.replays,
		Terminated: s.terminated,
	}
}

// RequestAuthenticator derives the authenticator of one request from the
// shared secret.
func RequestAuthenticator(secret string, req CoaRequest) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%d|%d",
		req.Code,
		req.Identifier,
		req.ClientAddress,
		req.UserName,
		req.SessionID,
		req.NasAddress,
		req.NasPort,
		req.Generation,
	)
	for _, attr := range req.Attributes {
		fmt.Fprintf(h, "|%s=%s", attr.Name, attr.Value)
	}
	fmt.Fprintf(h, "|%s", secret)
	return []byte(hex.EncodeToString(h.Sum(nil)))
}

func (s *RadiusCoaSession) findClient(address string) (ClientConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	client, ok := s.clients[address]
	return client, ok
}

func verifyAuthenticator(secret string, req CoaRequest) (bool, error) {
	want := RequestAuthenticator(secret, req)
	if len(want) != len(req.Authenticator) {
		return false, nil
	}
	return subtle.ConstantTimeCompare(want, req.Authenticator) == 1, nil
}

func validateRequest(req CoaRequest) error {
	if req.Identifier == "" || req.NasPort < 0 {
		return ErrInvalidRequest
	}
	switch req.Code {
	case "change-authorization", "disconnect":
		return nil
	default:
		return ErrInvalidRequest
	}
}

func (s *RadiusCoaSession) validateAttributes(attrs []Attribute) error {
	limit := s.cfg.MaxAttributesBytes
	if limit <= 0 {
		limit = defaultMaxAttributesBytes
	}
	total := 0
	for _, attr := range attrs {
		if attr.Name == "" || attr.Value == "" {
			return ErrAttributeInvalid
		}
		size := len(attr.Name) + len(attr.Value)
		if size > limit-total {
			return ErrBudgetExceeded
		}
		total += size
	}
	return nil
}

func (s *RadiusCoaSession) matchSessionLocked(req CoaRequest) (*sessionState, error) {
	if req.SessionID != "" {
		st, ok := s.sessions[req.SessionID]
		if !ok || !matchesBinding(st, req) {
			return nil, ErrSessionUnknown
		}
		return st, nil
	}
	if req.UserName == "" {
		return nil, ErrSessionUnknown
	}
	limit := s.cfg.MaxCandidates
	if limit <= 0 {
		limit = defaultMaxCandidates
	}
	var candidate *sessionState
	count := 0
	for _, st := range s.sessions {
		if !matchesBinding(st, req) {
			continue
		}
		count++
		if count > limit {
			return nil, ErrSessionConflict
		}
		if candidate != nil {
			return nil, ErrSessionConflict
		}
		candidate = st
	}
	if candidate == nil {
		return nil, ErrSessionUnknown
	}
	return candidate, nil
}

func matchesBinding(st *sessionState, req CoaRequest) bool {
	if req.ClientAddress != "" && st.nasAddress != req.ClientAddress {
		return false
	}
	if req.UserName != "" && st.user != req.UserName {
		return false
	}
	if req.NasAddress != "" && st.nasAddress != req.NasAddress {
		return false
	}
	if req.NasPort != 0 && st.nasPort != req.NasPort {
		return false
	}
	return true
}

func matchReason(err error) string {
	switch {
	case errors.Is(err, ErrSessionTerminated):
		return "terminated"
	case errors.Is(err, ErrGenerationStale):
		return "generation"
	default:
		return "no-match"
	}
}

func nackResponse(req CoaRequest, sessionID string, generation uint64, reason string) CoaResponse {
	return CoaResponse{
		Code:       "nack",
		Identifier: req.Identifier,
		SessionID:  sessionID,
		Generation: generation,
		Reason:     reason,
	}
}

func sessionView(st *sessionState) SessionView {
	return SessionView{
		SessionID:  st.id,
		User:       st.user,
		NasAddress: st.nasAddress,
		NasPort:    st.nasPort,
		Attributes: cloneAttributes(st.attributes),
		Generation: st.generation,
		State:      st.state,
	}
}

func cloneAttributes(attrs []Attribute) []Attribute {
	if len(attrs) == 0 {
		return nil
	}
	out := make([]Attribute, len(attrs))
	copy(out, attrs)
	return out
}

func (s *RadiusCoaSession) recordNack() {
	s.mu.Lock()
	s.nacked++
	s.mu.Unlock()
}

func (s *RadiusCoaSession) acquirePending(client string) {
	limit := s.cfg.MaxPendingPerClient
	if limit <= 0 {
		limit = defaultMaxPendingPerClient
	}
	s.pendingMu.Lock()
	for s.pending[client] >= limit {
		s.pendingCond.Wait()
	}
	s.pending[client]++
	s.pendingMu.Unlock()
}

func (s *RadiusCoaSession) releasePending(client string) {
	s.pendingMu.Lock()
	s.pending[client]--
	if s.pending[client] <= 0 {
		delete(s.pending, client)
	}
	s.pendingCond.Broadcast()
	s.pendingMu.Unlock()
}

func (s *RadiusCoaSession) cacheResponseLocked(req CoaRequest, response CoaResponse) {
	key := replayKey(req.ClientAddress, req.Identifier)
	if _, exists := s.replayCache[key]; exists {
		return
	}
	if len(s.replayCache) >= replayCacheLimit {
		var oldestKey [32]byte
		var oldestSequence uint64
		found := false
		for candidateKey, entry := range s.replayCache {
			if !found || entry.sequence < oldestSequence {
				oldestKey = candidateKey
				oldestSequence = entry.sequence
				found = true
			}
		}
		if found {
			s.removeReplayLocked(oldestKey)
		}
	}
	idDigest := identifierDigest(req.Identifier)
	s.replaySeq++
	entry := &replayEntry{
		idDigest: idDigest,
		response: response,
		sequence: s.replaySeq,
	}
	s.replayCache[key] = entry
	keys := s.replayByName[idDigest]
	if keys == nil {
		keys = make(map[[32]byte]struct{})
		s.replayByName[idDigest] = keys
	}
	keys[key] = struct{}{}
}

func (s *RadiusCoaSession) removeReplayLocked(key [32]byte) {
	entry, ok := s.replayCache[key]
	if !ok {
		return
	}
	delete(s.replayCache, key)
	keys := s.replayByName[entry.idDigest]
	delete(keys, key)
	if len(keys) == 0 {
		delete(s.replayByName, entry.idDigest)
	}
}

func replayKey(clientAddress, identifier string) [32]byte {
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s|%s", len(clientAddress), clientAddress, identifier)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func identifierDigest(identifier string) [32]byte {
	return sha256.Sum256([]byte(identifier))
}
