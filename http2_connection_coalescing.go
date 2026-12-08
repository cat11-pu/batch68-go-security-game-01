package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Reasons reported for a routing decision.
const (
	ReasonSelected     = "selected"
	ReasonNoConnection = "no_connection"
	ReasonCertificate  = "certificate_mismatch"
	ReasonAddress      = "address_mismatch"
	ReasonOriginClaim  = "origin_not_claimed"
	ReasonNegative     = "negative_cache"
	ReasonOriginBudget = "origin_budget"
	ReasonStreamBudget = "stream_budget"
	ReasonNoEligible   = "no_eligible_connection"
)

// Errors reported while registering connections and deciding reuse.
var (
	ErrBadConfig         = errors.New("invalid coalescing configuration")
	ErrBadConnection     = errors.New("invalid connection registration")
	ErrConnectionExists  = errors.New("connection already registered")
	ErrUnknownConnection = errors.New("connection not registered")
	ErrBadOrigin         = errors.New("invalid origin")
	ErrUnresolvedOrigin  = errors.New("origin has no resolved address")
	ErrNoStreams         = errors.New("connection has no open streams")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// CoalesceConfig carries the hard limits for origins per connection, negative
// cache entries, negative cache lifetime and concurrent streams.
type CoalesceConfig struct {
	MaxOriginsPerConn    int
	MaxNegativeEntries   int
	NegativeTTL          int64
	MaxConcurrentStreams int
}

// H2Connection is the coalescing view of one established HTTP/2 connection.
type H2Connection struct {
	ID               string
	Address          string
	CertOrigins      []string
	Claims           []string
	HasClaims        bool
	CoalescedOrigins []string
	OpenStreams      int
	State            string
}

// CoalesceDecision is the route chosen for one origin.
type CoalesceDecision struct {
	Origin        string
	Authority     string
	ConnectionID  string
	Coalesced     bool
	NewConnection bool
	Reason        string
}

// CoalesceStats reports routing, negative cache and connection counters.
type CoalesceStats struct {
	Decisions       int
	Coalesced       int
	NewConnections  int
	Misdirected     int
	NegativeHits    int
	NegativeEntries int
	Closed          int
}

// Http2ConnectionCoalescing decides whether a request for a new origin may
// reuse an existing HTTP/2 connection.
type Http2ConnectionCoalescing struct {
	cfg CoalesceConfig
	now int64
	mu  sync.Mutex
}

// NewHttp2ConnectionCoalescing builds an empty connection table with the
// supplied limits.
func NewHttp2ConnectionCoalescing(cfg CoalesceConfig) (*Http2ConnectionCoalescing, error) {
	return nil, errNotImplemented
}

// SetNow moves the logical clock used by the negative cache.
func (h *Http2ConnectionCoalescing) SetNow(now int64) {
}

// AddConnection registers an established connection, its current peer address
// and the origins covered by its certificate.
func (h *Http2ConnectionCoalescing) AddConnection(id, address string, certOrigins []string) error {
	return errNotImplemented
}

// SetResolution records the address currently resolved for one origin.
func (h *Http2ConnectionCoalescing) SetResolution(origin, address string) error {
	return errNotImplemented
}

// SetOriginClaims records the origin set announced by a server ORIGIN frame.
func (h *Http2ConnectionCoalescing) SetOriginClaims(connID string, claims []string) error {
	return errNotImplemented
}

// UpdateCertificate replaces the certificate origin set of one connection.
func (h *Http2ConnectionCoalescing) UpdateCertificate(connID string, certOrigins []string) error {
	return errNotImplemented
}

// Select reports whether one origin may reuse an existing connection without
// reserving a stream.
func (h *Http2ConnectionCoalescing) Select(origin string) (CoalesceDecision, error) {
	return CoalesceDecision{}, errNotImplemented
}

// Acquire makes the reuse decision and opens a stream on the selected
// connection in one step.
func (h *Http2ConnectionCoalescing) Acquire(origin string) (CoalesceDecision, error) {
	return CoalesceDecision{}, errNotImplemented
}

// Release closes one stream of a connection.
func (h *Http2ConnectionCoalescing) Release(connID string) error {
	return errNotImplemented
}

// ReportMisdirected records that a server answered a misdirected request for
// one origin on one connection.
func (h *Http2ConnectionCoalescing) ReportMisdirected(connID, origin string) error {
	return errNotImplemented
}

// CloseConnection removes a connection and its negative cache entries from the
// coalescing table.
func (h *Http2ConnectionCoalescing) CloseConnection(connID string) error {
	return errNotImplemented
}

// Connection returns the current view of one registered connection.
func (h *Http2ConnectionCoalescing) Connection(connID string) (H2Connection, bool) {
	return H2Connection{}, false
}

// Snapshot serialises connections, resolutions, the negative cache and the
// counters.
func (h *Http2ConnectionCoalescing) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the coalescing table from a snapshot.
func (h *Http2ConnectionCoalescing) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns routing and negative cache counters.
func (h *Http2ConnectionCoalescing) Stats() CoalesceStats {
	return CoalesceStats{}
}
