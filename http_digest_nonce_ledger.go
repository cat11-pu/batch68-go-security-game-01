package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while issuing challenges and checking digest answers.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrCredentialExists    = errors.New("credential already registered")
	ErrCredentialMissing   = errors.New("credential not found")
	ErrNonceUnknown        = errors.New("nonce unknown")
	ErrNonceExpired        = errors.New("nonce expired")
	ErrRealmMismatch       = errors.New("realm mismatch")
	ErrTargetMismatch      = errors.New("request target mismatch")
	ErrOpaqueMismatch      = errors.New("opaque mismatch")
	ErrQopNotAllowed       = errors.New("quality of protection not allowed")
	ErrAlgorithmNotAllowed = errors.New("algorithm not allowed")
	ErrCounterReplay       = errors.New("nonce count not increasing")
	ErrCounterBudget       = errors.New("nonce count over budget")
	ErrDigestMismatch      = errors.New("digest mismatch")
	ErrDigestBudget        = errors.New("digest over budget")
	ErrTooManyFailures     = errors.New("too many failures")
	ErrGenerationOrder     = errors.New("generation order violated")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// DigestConfig bounds one digest realm.
type DigestConfig struct {
	Realm          string
	Algorithms     []string
	NonceTTL       int64
	MaxCounter     uint64
	MaxFailures    int
	MaxDigestBytes int
}

// DigestChallenge is the challenge issued to a client.
type DigestChallenge struct {
	Realm      string
	Nonce      string
	Algorithms []string
	Qop        string
	Opaque     string
	IssuedAt   int64
	ExpiresAt  int64
	Expired    bool
	Generation uint64
}

// DigestHeader is the parsed answer sent by a client.
type DigestHeader struct {
	Username  string
	Realm     string
	Nonce     string
	Opaque    string
	Method    string
	URI       string
	Algorithm string
	Qop       string
	Count     uint64
	CNonce    string
	Response  string
}

// DigestResult reports one authorization attempt.
type DigestResult struct {
	Username   string
	Nonce      string
	Count      uint64
	Remaining  int64
	Failures   int
	Authorized bool
	Challenge  DigestChallenge
}

// CounterState is the per user and nonce count high water mark.
type CounterState struct {
	Username   string
	Nonce      string
	HighWater  uint64
	LastCNonce string
	Failures   int
}

// DigestStats reports challenge and authorization counters.
type DigestStats struct {
	Issued     int
	Authorized int
	Rejected   int
	Expired    int
	Failed     int
	Locked     int
	Generation uint64
}

// HttpDigestNonceLedger owns nonces, client counters and replay state.
type HttpDigestNonceLedger struct {
	cfg DigestConfig
}

// NewHttpDigestNonceLedger builds an empty ledger for one realm.
func NewHttpDigestNonceLedger(cfg DigestConfig) *HttpDigestNonceLedger {
	return &HttpDigestNonceLedger{cfg: cfg}
}

// Config returns the realm configuration.
func (l *HttpDigestNonceLedger) Config() DigestConfig {
	return l.cfg
}

// SetTick moves the logical clock forward; backwards moves are rejected.
func (l *HttpDigestNonceLedger) SetTick(tick int64) error {
	return errNotImplemented
}

// Tick returns the current logical clock.
func (l *HttpDigestNonceLedger) Tick() int64 {
	return 0
}

// Generation returns the current nonce key generation.
func (l *HttpDigestNonceLedger) Generation() uint64 {
	return 0
}

// RotateGeneration opens a new signing generation; old nonces stay valid
// until their own expiry instant.
func (l *HttpDigestNonceLedger) RotateGeneration(secret string) error {
	return errNotImplemented
}

// RegisterSecret stores the per algorithm digest material of one user.
func (l *HttpDigestNonceLedger) RegisterSecret(username, password string) error {
	return errNotImplemented
}

// IssueChallenge issues a fresh challenge bound to one request target.
func (l *HttpDigestNonceLedger) IssueChallenge(username, target string) (DigestChallenge, error) {
	return DigestChallenge{}, errNotImplemented
}

// Authorize checks one digest answer and advances the counter atomically.
func (l *HttpDigestNonceLedger) Authorize(header DigestHeader) (DigestResult, error) {
	return DigestResult{}, errNotImplemented
}

// CounterState returns the counter high water mark of one nonce.
func (l *HttpDigestNonceLedger) CounterState(username, nonce string) (CounterState, error) {
	return CounterState{}, errNotImplemented
}

// FailureCount returns the consecutive failure count of one user.
func (l *HttpDigestNonceLedger) FailureCount(username string) int {
	return 0
}

// ResetFailures clears the failure count of one registered user.
func (l *HttpDigestNonceLedger) ResetFailures(username string) error {
	return errNotImplemented
}

// Stats reports challenge and authorization counters.
func (l *HttpDigestNonceLedger) Stats() DigestStats {
	return DigestStats{}
}

// Snapshot exports keys, nonces, counters and stats.
func (l *HttpDigestNonceLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *HttpDigestNonceLedger) Restore(data []byte) error {
	return errNotImplemented
}
