package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

var errNotImplemented = errors.New("not implemented")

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

// RadiusCoaSession applies dynamic authorization and disconnect requests to
// access sessions with authenticator checks, unique binding and generation
// guarded updates.
type RadiusCoaSession struct {
	cfg CoaConfig
}

// NewRadiusCoaSession builds a server with the given limits.
func NewRadiusCoaSession(cfg CoaConfig) *RadiusCoaSession {
	return &RadiusCoaSession{cfg: cfg}
}

// Config returns the configured limits.
func (s *RadiusCoaSession) Config() CoaConfig {
	return s.cfg
}

// RegisterClient registers one allowed network access server.
func (s *RadiusCoaSession) RegisterClient(client ClientConfig) error {
	return errNotImplemented
}

// RegisterSession registers one active access session.
func (s *RadiusCoaSession) RegisterSession(binding SessionBinding) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Receive verifies and applies one dynamic authorization request.
func (s *RadiusCoaSession) Receive(req CoaRequest) (CoaResponse, error) {
	return CoaResponse{}, errNotImplemented
}

// VerifyAuthenticator checks the request authenticator against the shared
// secret of the source client.
func (s *RadiusCoaSession) VerifyAuthenticator(req CoaRequest) (bool, error) {
	return false, errNotImplemented
}

// MatchSession resolves the unique session addressed by the binding attributes.
func (s *RadiusCoaSession) MatchSession(req CoaRequest) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Session returns one session.
func (s *RadiusCoaSession) Session(sessionID string) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// ApplyAttributes atomically replaces the authorization attributes of one
// session at the expected generation.
func (s *RadiusCoaSession) ApplyAttributes(sessionID string, generation uint64, attrs []Attribute) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Terminate ends one session at the expected generation.
func (s *RadiusCoaSession) Terminate(sessionID string, generation uint64) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Replay returns the cached answer for one request identifier.
func (s *RadiusCoaSession) Replay(identifier string) (CoaResponse, bool, error) {
	return CoaResponse{}, false, errNotImplemented
}

// Stats returns the accumulated counters.
func (s *RadiusCoaSession) Stats() CoaStats {
	return CoaStats{}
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
