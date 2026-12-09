package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Errors reported while tracking post-handshake client authentication.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrConnectionUnknown = errors.New("connection unknown")
	ErrConnectionClosed  = errors.New("connection closed")
	ErrRequestPending    = errors.New("certificate request already pending")
	ErrRequestLimit      = errors.New("certificate request limit reached")
	ErrContextMismatch   = errors.New("certificate request context mismatch")
	ErrSignatureInvalid  = errors.New("certificate verify signature invalid")
	ErrChainTooDeep      = errors.New("certificate chain too deep")
	ErrCertTooLarge      = errors.New("certificate chain too large")
	ErrRequestExpired    = errors.New("certificate request deadline passed")
	ErrAuthRequired      = errors.New("client authentication required")
	ErrAuthCommitted     = errors.New("authentication already committed")
)

// AuthStatus is the authentication state of one connection.
type AuthStatus string

const (
	// AuthNone marks a connection that completed the handshake without client
	// authentication.
	AuthNone AuthStatus = "unauthenticated"
	// AuthRequested marks a connection with an outstanding certificate request.
	AuthRequested AuthStatus = "requested"
	// AuthVerified marks a connection whose certificate chain and verify
	// signature already passed verification.
	AuthVerified AuthStatus = "verified"
	// AuthAuthenticated marks a connection whose client authentication was
	// committed.
	AuthAuthenticated AuthStatus = "authenticated"
	// AuthClosed marks a connection that will accept no further messages.
	AuthClosed AuthStatus = "closed"
)

// AuthConfig bounds the request count, the chain depth and the certificate
// bytes accepted on one connection.
type AuthConfig struct {
	MaxRequestsPerConn int
	MaxChainDepth      int
	MaxCertBytes       int
}

// Certificate is one certificate of the chain sent by the client.
type Certificate struct {
	Subject string
	Issuer  string
	Bytes   int
}

// RequestView is the public view of one post-handshake certificate request.
type RequestView struct {
	ConnectionID string
	ContextID    string
	Issuers      []string
	RequestedAt  int64
	Deadline     int64
	Transcript   string
	Pending      bool
}

// TranscriptSnapshot is the handshake transcript digest captured when the
// certificate request was emitted.
type TranscriptSnapshot struct {
	ConnectionID string
	ContextID    string
	Digest       string
	CapturedAt   int64
}

// ConnState is the public view of one connection.
type ConnState struct {
	ConnectionID string
	Status       AuthStatus
	Resumed      bool
	Requests     int
	Failures     int
	CloseReason  string
}

// VerifyResult reports the outcome of one certificate delivery.
type VerifyResult struct {
	ConnectionID string
	ContextID    string
	Verified     bool
	Subject      string
}

// AuthStats reports per-server counters.
type AuthStats struct {
	Connections   int
	Authenticated int
	Requests      int
	Failures      int
	Expired       int
	Closed        int
}

// TlsPostHandshakeAuth tracks the post-handshake authentication transaction of
// every connection: the outstanding request, the transcript snapshot taken when
// the request was emitted and the single authentication commit.
type TlsPostHandshakeAuth struct {
	cfg AuthConfig

	mu    sync.RWMutex
	conns map[string]*authConnection
	stats authStats
}

type authStats struct {
	connections   atomic.Int64
	authenticated atomic.Int64
	requests      atomic.Int64
	failures      atomic.Int64
	expired       atomic.Int64
	closed        atomic.Int64
}

type authConnection struct {
	mu sync.Mutex

	id            string
	status        AuthStatus
	resumed       bool
	requests      int
	failures      int
	closeReason   string
	pending       *pendingAuthRequest
	transcript    TranscriptSnapshot
	hasTranscript bool
}

type pendingAuthRequest struct {
	contextID   string
	issuers     []string
	requestedAt int64
	deadline    int64
	transcript  string
}

// NewTlsPostHandshakeAuth builds an authenticator with the given limits.
func NewTlsPostHandshakeAuth(cfg AuthConfig) *TlsPostHandshakeAuth {
	return &TlsPostHandshakeAuth{
		cfg:   cfg,
		conns: make(map[string]*authConnection),
	}
}

// Config returns the configured limits.
func (a *TlsPostHandshakeAuth) Config() AuthConfig {
	return a.cfg
}

// OpenConnection registers a connection as unauthenticated; a resumed
// connection starts unauthenticated as well.
func (a *TlsPostHandshakeAuth) OpenConnection(connID string, resumed bool) (ConnState, error) {
	if connID == "" {
		return ConnState{}, ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.conns[connID]; exists {
		return ConnState{}, ErrInvalidRequest
	}
	conn := &authConnection{
		id:      connID,
		status:  AuthNone,
		resumed: resumed,
	}
	a.conns[connID] = conn
	a.stats.connections.Add(1)
	return conn.snapshot(), nil
}

// RequestCertificate emits one certificate request and captures the transcript
// digest used later for verification.
func (a *TlsPostHandshakeAuth) RequestCertificate(connID, contextID string, issuers []string, at, deadline int64) (RequestView, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return RequestView{}, err
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if conn.status == AuthClosed {
		return RequestView{}, ErrConnectionClosed
	}
	if conn.status == AuthAuthenticated {
		return RequestView{}, ErrAuthCommitted
	}
	if contextID == "" {
		return RequestView{}, ErrInvalidRequest
	}
	if pending := conn.pending; pending != nil {
		if pending.contextID == contextID {
			return conn.requestViewLocked(), nil
		}
		a.closeConnectionLocked(conn, "certificate request context changed while pending")
		return RequestView{}, ErrRequestPending
	}
	if conn.requests >= a.cfg.MaxRequestsPerConn {
		a.closeConnectionLocked(conn, "certificate request limit reached")
		return RequestView{}, ErrRequestLimit
	}
	if deadline <= at {
		a.closeConnectionLocked(conn, "certificate request deadline already passed")
		return RequestView{}, ErrRequestExpired
	}

	conn.requests++
	digest := transcriptDigest(conn.id, contextID, conn.requests, at)
	conn.pending = &pendingAuthRequest{
		contextID:   contextID,
		issuers:     cloneStrings(issuers),
		requestedAt: at,
		deadline:    deadline,
		transcript:  digest,
	}
	conn.transcript = TranscriptSnapshot{
		ConnectionID: conn.id,
		ContextID:    contextID,
		Digest:       digest,
		CapturedAt:   at,
	}
	conn.hasTranscript = true
	conn.status = AuthRequested
	a.stats.requests.Add(1)

	return conn.requestViewLocked(), nil
}

// DeliverCertificate feeds the certificate chain, the verify signature and the
// finished flag back into the pending request.
func (a *TlsPostHandshakeAuth) DeliverCertificate(connID, contextID string, chain []Certificate, verifySig []byte, finished bool, at int64) (VerifyResult, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return VerifyResult{}, err
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if conn.status == AuthClosed {
		return VerifyResult{}, ErrConnectionClosed
	}
	if conn.status == AuthAuthenticated {
		return VerifyResult{}, ErrAuthCommitted
	}
	pending := conn.pending
	if pending == nil {
		if conn.status == AuthVerified {
			return VerifyResult{}, ErrInvalidRequest
		}
		a.failConnectionLocked(conn, "certificate delivered without request")
		return VerifyResult{}, ErrInvalidRequest
	}
	if pending.contextID != contextID {
		a.failConnectionLocked(conn, "certificate request context mismatch")
		return VerifyResult{}, ErrContextMismatch
	}
	if at >= pending.deadline {
		a.failConnectionLocked(conn, "certificate request deadline passed")
		a.stats.expired.Add(1)
		return VerifyResult{}, ErrRequestExpired
	}
	if !finished {
		a.failConnectionLocked(conn, "certificate response incomplete")
		return VerifyResult{}, ErrInvalidRequest
	}
	if err := validateChain(a.cfg, chain); err != nil {
		a.failConnectionLocked(conn, err.Error())
		return VerifyResult{}, err
	}
	expected := SignTranscript(pending.transcript, pending.contextID)
	if subtle.ConstantTimeCompare(verifySig, expected) != 1 {
		a.failConnectionLocked(conn, "certificate verify signature invalid")
		return VerifyResult{}, ErrSignatureInvalid
	}

	conn.pending = nil
	conn.status = AuthVerified
	return VerifyResult{
		ConnectionID: conn.id,
		ContextID:    contextID,
		Verified:     true,
		Subject:      chain[0].Subject,
	}, nil
}

// CommitAuthentication commits the verified client identity exactly once.
func (a *TlsPostHandshakeAuth) CommitAuthentication(connID string) (ConnState, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return ConnState{}, err
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()
	switch conn.status {
	case AuthClosed:
		return ConnState{}, ErrConnectionClosed
	case AuthAuthenticated:
		return ConnState{}, ErrAuthCommitted
	case AuthVerified:
		conn.status = AuthAuthenticated
		a.stats.authenticated.Add(1)
		return conn.snapshot(), nil
	default:
		return ConnState{}, ErrAuthRequired
	}
}

// ConnectionState returns the current state of one connection.
func (a *TlsPostHandshakeAuth) ConnectionState(connID string) (ConnState, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return ConnState{}, err
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	return conn.snapshot(), nil
}

// PendingRequest returns the outstanding request of one connection.
func (a *TlsPostHandshakeAuth) PendingRequest(connID string) (RequestView, bool, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return RequestView{}, false, err
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if conn.pending == nil {
		return RequestView{ConnectionID: conn.id}, false, nil
	}
	return conn.requestViewLocked(), true, nil
}

// Transcript returns the transcript snapshot captured for the last request.
func (a *TlsPostHandshakeAuth) Transcript(connID string) (TranscriptSnapshot, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return TranscriptSnapshot{}, err
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if !conn.hasTranscript {
		return TranscriptSnapshot{}, ErrInvalidRequest
	}
	return conn.transcript, nil
}

// RouteAllowed decides whether a route may be served on the connection; a
// protected route on an unauthenticated connection closes it.
func (a *TlsPostHandshakeAuth) RouteAllowed(connID, route string) (bool, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return false, err
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if conn.status == AuthClosed {
		return false, ErrConnectionClosed
	}
	if route == "" {
		return false, ErrInvalidRequest
	}
	if strings.HasPrefix(route, "public:") {
		return true, nil
	}
	if conn.status == AuthAuthenticated {
		return true, nil
	}

	a.closeConnectionLocked(conn, "protected route requires authentication")
	return false, ErrAuthRequired
}

// CloseConnection closes one connection; repeated closes return the first
// reason.
func (a *TlsPostHandshakeAuth) CloseConnection(connID, reason string) (ConnState, error) {
	conn, err := a.lookup(connID)
	if err != nil {
		return ConnState{}, err
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	a.closeConnectionLocked(conn, reason)
	return conn.snapshot(), nil
}

// ExpireRequests closes every connection whose pending request deadline has
// passed and returns the connection identifiers in ascending order.
func (a *TlsPostHandshakeAuth) ExpireRequests(now int64) []string {
	a.mu.RLock()
	conns := make([]*authConnection, 0, len(a.conns))
	for _, conn := range a.conns {
		conns = append(conns, conn)
	}
	a.mu.RUnlock()

	var expired []string
	for _, conn := range conns {
		conn.mu.Lock()
		if conn.status == AuthRequested && conn.pending != nil && now >= conn.pending.deadline {
			a.closeConnectionLocked(conn, "certificate request expired")
			a.stats.expired.Add(1)
			expired = append(expired, conn.id)
		}
		conn.mu.Unlock()
	}
	sort.Strings(expired)
	return expired
}

// Stats returns the accumulated counters.
func (a *TlsPostHandshakeAuth) Stats() AuthStats {
	return AuthStats{
		Connections:   int(a.stats.connections.Load()),
		Authenticated: int(a.stats.authenticated.Load()),
		Requests:      int(a.stats.requests.Load()),
		Failures:      int(a.stats.failures.Load()),
		Expired:       int(a.stats.expired.Load()),
		Closed:        int(a.stats.closed.Load()),
	}
}

func (a *TlsPostHandshakeAuth) lookup(connID string) (*authConnection, error) {
	if connID == "" {
		return nil, ErrConnectionUnknown
	}
	a.mu.RLock()
	conn := a.conns[connID]
	a.mu.RUnlock()
	if conn == nil {
		return nil, ErrConnectionUnknown
	}
	return conn, nil
}

func (a *TlsPostHandshakeAuth) failConnectionLocked(conn *authConnection, reason string) {
	conn.failures++
	a.stats.failures.Add(1)
	a.closeConnectionLocked(conn, reason)
}

func (a *TlsPostHandshakeAuth) closeConnectionLocked(conn *authConnection, reason string) {
	if conn.status == AuthClosed {
		return
	}
	conn.status = AuthClosed
	conn.closeReason = reason
	conn.pending = nil
	a.stats.closed.Add(1)
}

func (conn *authConnection) snapshot() ConnState {
	return ConnState{
		ConnectionID: conn.id,
		Status:       conn.status,
		Resumed:      conn.resumed,
		Requests:     conn.requests,
		Failures:     conn.failures,
		CloseReason:  conn.closeReason,
	}
}

func (conn *authConnection) requestViewLocked() RequestView {
	if conn.pending == nil {
		return RequestView{ConnectionID: conn.id}
	}
	return RequestView{
		ConnectionID: conn.id,
		ContextID:    conn.pending.contextID,
		Issuers:      cloneStrings(conn.pending.issuers),
		RequestedAt:  conn.pending.requestedAt,
		Deadline:     conn.pending.deadline,
		Transcript:   conn.pending.transcript,
		Pending:      true,
	}
}

func validateChain(cfg AuthConfig, chain []Certificate) error {
	if len(chain) == 0 {
		return ErrInvalidRequest
	}
	if len(chain) > cfg.MaxChainDepth {
		return ErrChainTooDeep
	}
	total := int64(0)
	maxBytes := int64(cfg.MaxCertBytes)
	for _, cert := range chain {
		if cert.Subject == "" || cert.Bytes <= 0 {
			return ErrInvalidRequest
		}
		if total > maxBytes-int64(cert.Bytes) {
			return ErrCertTooLarge
		}
		total += int64(cert.Bytes)
	}
	return nil
}

func transcriptDigest(connID, contextID string, sequence int, at int64) string {
	sum := sha256.Sum256([]byte(connID + "\x00" + contextID + "\x00" + strconv.Itoa(sequence) + "\x00" + strconv.FormatInt(at, 10)))
	return hex.EncodeToString(sum[:])
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append([]string(nil), values...)
}

// SignTranscript derives the certificate verify signature over one transcript
// digest and request context.
func SignTranscript(digest, contextID string) []byte {
	sum := sha256.Sum256([]byte(digest + "|" + contextID))
	return []byte(hex.EncodeToString(sum[:]))
}
