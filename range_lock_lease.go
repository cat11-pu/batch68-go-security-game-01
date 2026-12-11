package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the range lease broker.
var (
	ErrInvalidLimit    = errors.New("invalid lease limit")
	ErrLeaseMissing    = errors.New("range lease not found")
	ErrLeasePhase      = errors.New("range lease is not in the expected phase")
	ErrLeaseExpired    = errors.New("range lease has expired")
	ErrRangeOverlap    = errors.New("range overlaps an offered or active lease")
	ErrStaleGeneration = errors.New("lease generation is stale")
	ErrHolderRetired   = errors.New("holder is retired")
	ErrSpanExceeded    = errors.New("range span exceeds the limit")
	ErrLeaseQuota      = errors.New("range lease capacity exhausted")
	ErrHoldQuota       = errors.New("holder range capacity exhausted")
	ErrBadManifest     = errors.New("malformed lease manifest")
)

// Lease phases kept by the broker.
const (
	LeaseOffered  = "offered"
	LeaseActive   = "active"
	LeaseDraining = "draining"
	LeaseMerged   = "merged"
	LeaseRevoked  = "revoked"
	LeaseExpired  = "expired"
)

// Holder states kept by the broker.
const (
	HolderCandidate = "candidate"
	HolderHolder    = "holder"
	HolderRetired   = "retired"
)

// LeaseLimits bounds one range lease broker. MaxLeases caps the live lease
// records, MaxHoldsPerHolder the ranges one holder may hold, MaxSpanBytes the
// byte span of one lease, and LeaseTTL the lifetime of an activation.
type LeaseLimits struct {
	MaxLeases         int
	MaxHoldsPerHolder int
	MaxSpanBytes      int64
	LeaseTTL          int64
}

// LeaseOffer describes one range lease application against a store.
type LeaseOffer struct {
	StoreID string
	Holder  string
	Start   int64
	End     int64
}

// LeaseView is the externally visible state of one range lease.
type LeaseView struct {
	LeaseID    string
	StoreID    string
	Holder     string
	Start      int64
	End        int64
	Phase      string
	Generation uint64
	ExpiresAt  int64
}

// HolderView is the externally visible state of one lease holder.
type HolderView struct {
	HolderID string
	State    string
	Holds    int
	Bytes    int64
}

// LeaseStats counts the activity of one broker.
type LeaseStats struct {
	Leases      int
	Offers      int
	Activations int
	Handoffs    int
	Merges      int
	Renewals    int
	Drains      int
	Revocations int
	Expired     int
	Overlaps    int
	Rejected    int
	Holders     int
	Active      int
	Compared    int64
}

// RangeLeaseBroker hands out storage range leases, moves them between holders
// and folds adjacent leases of one holder into a single range.
type RangeLeaseBroker struct {
	limits  LeaseLimits
	mu      sync.Mutex
	seq     uint64
	leases  map[string]*leaseEntry
	stores  map[string][]string
	holders map[string]*HolderView
	stats   LeaseStats
}

// leaseEntry is one lease record and the state kept behind its public view.
type leaseEntry struct {
	view LeaseView
}

// NewRangeLeaseBroker builds an empty broker with the given bounds.
func NewRangeLeaseBroker(limits LeaseLimits) *RangeLeaseBroker {
	return &RangeLeaseBroker{
		limits:  limits,
		seq:     1,
		leases:  make(map[string]*leaseEntry),
		stores:  make(map[string][]string),
		holders: make(map[string]*HolderView),
	}
}

// ApplyLimits replaces the bounds of the broker after validating them.
func (b *RangeLeaseBroker) ApplyLimits(limits LeaseLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the broker was built with.
func (b *RangeLeaseBroker) Limits() LeaseLimits {
	return LeaseLimits{}
}

// Generation reports the next lease generation.
func (b *RangeLeaseBroker) Generation() uint64 {
	return 0
}

// LeaseCount reports how many lease records the broker tracks.
func (b *RangeLeaseBroker) LeaseCount() int {
	return 0
}

// ActiveLeases reports how many leases currently hold their range.
func (b *RangeLeaseBroker) ActiveLeases() int {
	return 0
}

// HolderCount reports how many holders the broker tracks.
func (b *RangeLeaseBroker) HolderCount() int {
	return 0
}

// validLeaseLimits reports whether the bounds are usable.
func validLeaseLimits(limits LeaseLimits) bool {
	return limits.MaxLeases > 0 && limits.MaxHoldsPerHolder > 0 &&
		limits.MaxSpanBytes > 0 && limits.LeaseTTL > 0
}
