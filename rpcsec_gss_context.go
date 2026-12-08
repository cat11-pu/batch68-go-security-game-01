package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Service levels accepted by the context.
const (
	GssIntegrity = "integrity"
	GssPrivacy   = "privacy"
)

// Errors reported while establishing contexts and admitting remote calls.
var (
	ErrBadConfig            = errors.New("invalid gss configuration")
	ErrUnknownPrincipal     = errors.New("principal missing from identity table")
	ErrBadServiceLevel      = errors.New("unsupported service level")
	ErrBadLifetime          = errors.New("context lifetime outside allowed range")
	ErrUnknownContext       = errors.New("context handle not known")
	ErrContextExpired       = errors.New("context lifetime exhausted")
	ErrServiceLevelMismatch = errors.New("call service level differs from context")
	ErrRequestTooLarge      = errors.New("call exceeds request byte budget")
	ErrCallBudget           = errors.New("concurrent call budget exhausted")
	ErrBadChecksum          = errors.New("call checksum mismatch")
	ErrReplay               = errors.New("sequence not above accepted high water")
	ErrSeqOutsideWindow     = errors.New("sequence outside acceptance window")
	ErrBadCiphertext        = errors.New("privacy body cannot be opened")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

// GssConfig carries the principal to local identity table and the hard limits
// applied to sequences, context lifetime, request bytes and concurrent calls.
type GssConfig struct {
	Principals         map[string]string
	MaxWindow          uint64
	MaxLifetime        int64
	MaxRequestBytes    int
	MaxConcurrentCalls int
}

// GssContext is one established security context. The handle is only valid for
// the lifetime of the serving process.
type GssContext struct {
	Handle        string
	Principal     string
	LocalIdentity string
	ServiceLevel  string
	HighWater     uint64
	ExpiresAt     int64
	State         string
}

// GssCall is one remote procedure call protected by a context.
type GssCall struct {
	Handle       string
	Seq          uint64
	ServiceLevel string
	Checksum     string
	Body         string
}

// GssOutcome reports whether the procedure ran and what arguments it saw.
type GssOutcome struct {
	Executed bool
	Identity string
	Args     string
}

// GssStats reports context and call counters.
type GssStats struct {
	Established  int
	Executed     int
	Rejected     int
	Replays      int
	Expired      int
	BadChecksums int
}

// RpcsecGssContext models the server side of an RPC security context: it
// establishes contexts, verifies call credentials and admits procedures only
// after every check succeeds.
type RpcsecGssContext struct {
	cfg GssConfig
	now int64
	mu  sync.Mutex
}

// NewRpcsecGssContext builds a context table with the supplied identity map
// and limits.
func NewRpcsecGssContext(cfg GssConfig) (*RpcsecGssContext, error) {
	return nil, errNotImplemented
}

// SetNow moves the logical clock used for context expiry.
func (r *RpcsecGssContext) SetNow(now int64) {
}

// Establish creates a context for a mapped principal and returns its handle.
func (r *RpcsecGssContext) Establish(principal, serviceLevel string, lifetime int64) (GssContext, error) {
	return GssContext{}, errNotImplemented
}

// Context returns the current view of one context handle.
func (r *RpcsecGssContext) Context(handle string) (GssContext, bool) {
	return GssContext{}, false
}

// ChecksumFor derives the checksum the server expects over the call header and
// the carried body.
func (r *RpcsecGssContext) ChecksumFor(handle string, seq uint64, body string) (string, error) {
	return "", errNotImplemented
}

// SealArgs protects procedure arguments under the context key for a privacy
// call.
func (r *RpcsecGssContext) SealArgs(handle string, seq uint64, args string) (string, error) {
	return "", errNotImplemented
}

// Execute verifies a call in full before running the procedure, admitting one
// sequence number at most once.
func (r *RpcsecGssContext) Execute(call GssCall) (GssOutcome, error) {
	return GssOutcome{}, errNotImplemented
}

// State returns the state of one context handle.
func (r *RpcsecGssContext) State(handle string) string {
	return ""
}

// HighWater returns the highest accepted sequence of one context.
func (r *RpcsecGssContext) HighWater(handle string) (uint64, bool) {
	return 0, false
}

// Revoke drops a context and its key material.
func (r *RpcsecGssContext) Revoke(handle string) error {
	return errNotImplemented
}

// Snapshot serialises counters that outlive a process restart.
func (r *RpcsecGssContext) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads counters from a snapshot and leaves the context table empty.
func (r *RpcsecGssContext) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns context and call counters.
func (r *RpcsecGssContext) Stats() GssStats {
	return GssStats{}
}
