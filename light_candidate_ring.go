package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the light candidate ring.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrLightExists     = errors.New("light already enrolled")
	ErrLightMissing    = errors.New("light not enrolled")
	ErrLightCap        = errors.New("light capacity exhausted")
	ErrNoCut           = errors.New("no camera cut is open")
	ErrClusterMissing  = errors.New("cluster outside the ring table")
	ErrTicketExists    = errors.New("light already holds a ticket for this cluster and cut")
	ErrRingFull        = errors.New("cluster ring depth exhausted")
	ErrTicketMissing   = errors.New("candidate ticket not found")
	ErrStaleCut        = errors.New("drain cut is not the current cut")
	ErrScanBudget      = errors.New("drain scan budget exceeded")
	ErrBadLedger       = errors.New("malformed ledger")
)

// RingConfig bounds one candidate ring. MaxLights is the number of enrolled
// lights, ClusterCount the number of cluster rings, RingDepth the candidate
// capacity of one ring, and MaxScanPerDrain the candidate records one drain may
// inspect.
type RingConfig struct {
	MaxLights       int
	ClusterCount    int
	RingDepth       int
	MaxScanPerDrain int
}

// LightView is the externally visible state of one enrolled light. Tickets is
// the number of its candidates still queued and Publishes the number of tickets
// it has ever issued.
type LightView struct {
	LightID   string
	Radius    int
	Priority  int
	Tickets   int
	Publishes int64
}

// CandidateView is one queued light ticket. Ticket numbers are unique across
// the whole ring and Priority is copied from the light when the ticket is
// published.
type CandidateView struct {
	ClusterID int
	LightID   string
	Cut       uint64
	Ticket    uint64
	Priority  int
}

// CutView is the outcome of opening a camera cut. Dropped counts the candidates
// of earlier cuts that were discarded by the switch.
type CutView struct {
	Cut     uint64
	Dropped int
}

// DrainView is the outcome of one drain. Scanned is the number of candidate
// records inspected by that drain and never exceeds MaxScanPerDrain.
type DrainView struct {
	ClusterID int
	Cut       uint64
	Drained   int
	Remaining int
	Scanned   int
}

// RingStats counts the activity of one ring. Outstanding is the number of
// queued candidates across every cluster.
type RingStats struct {
	Lights      int
	Enrolls     int
	Retires     int
	Cuts        int64
	Publishes   int64
	Drains      int64
	Purged      int64
	Dropped     int64
	Rejected    int64
	Stale       int64
	Issued      int64
	Outstanding int
	Scanned     int64
}

// lightEntry keeps the queue bookkeeping of one enrolled light.
type lightEntry struct {
	view        LightView
	outstanding int
}

// candidateBucket keeps the FIFO candidates of one cluster ring.
type candidateBucket struct {
	cut   uint64
	items []CandidateView
}

// LightCandidateRing hands lights to cluster consumers as numbered candidate
// tickets. A light may hold at most one ticket per cluster per camera cut;
// switching cuts discards tickets from the previous cut before the new cut can
// be drained.
type LightCandidateRing struct {
	cfg RingConfig

	mu     sync.Mutex
	seq    uint64
	cut    uint64
	lights map[string]*lightEntry
	rings  map[int]*candidateBucket
	stats  RingStats
}

// NewLightCandidateRing builds an empty ring with the given bounds.
func NewLightCandidateRing(cfg RingConfig) *LightCandidateRing {
	return &LightCandidateRing{
		cfg:    cfg,
		lights: make(map[string]*lightEntry),
		rings:  make(map[int]*candidateBucket),
	}
}

// ApplyLimits replaces the bounds of the ring. Invalid bounds are rejected with
// ErrInvalidArgument and the previous bounds are kept.
func (r *LightCandidateRing) ApplyLimits(cfg RingConfig) error {
	return errNotImplemented
}

// Limits returns the bounds the ring was built with.
func (r *LightCandidateRing) Limits() RingConfig {
	return r.cfg
}

// EnrollLight records a light with a positive radius and a non-negative
// priority. The identifier must be non-empty, unused and within the light
// capacity.
func (r *LightCandidateRing) EnrollLight(id string, radius, priority int) (LightView, error) {
	return LightView{}, errNotImplemented
}

// RetireLight drops one light together with every candidate ticket it still
// holds.
func (r *LightCandidateRing) RetireLight(id string) error {
	return errNotImplemented
}

// SetPriority replaces the priority of one light. Negative priorities are
// rejected and the previous priority is kept.
func (r *LightCandidateRing) SetPriority(id string, priority int) (LightView, error) {
	return LightView{}, errNotImplemented
}

// LightInfo reports the public view of one light.
func (r *LightCandidateRing) LightInfo(id string) (LightView, bool) {
	return LightView{}, false
}

// ListLights reports every enrolled light ordered by identifier.
func (r *LightCandidateRing) ListLights() []LightView {
	return nil
}
