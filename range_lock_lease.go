package task

import (
	"errors"
	"sync"
)

// Errors reported by the range lease broker.
var (
	ErrInvalidLimit       = errors.New("invalid lease limit")
	ErrInvalidRange       = errors.New("invalid lease range")
	ErrInvalidHolderState = errors.New("invalid holder state")
	ErrLeaseMissing       = errors.New("range lease not found")
	ErrLeasePhase         = errors.New("range lease is not in the expected phase")
	ErrLeaseExpired       = errors.New("range lease has expired")
	ErrRangeOverlap       = errors.New("range overlaps an offered or active lease")
	ErrStaleGeneration    = errors.New("lease generation is stale")
	ErrHolderRetired      = errors.New("holder is retired")
	ErrSpanExceeded       = errors.New("range span exceeds the limit")
	ErrLeaseQuota         = errors.New("range lease capacity exhausted")
	ErrHoldQuota          = errors.New("holder range capacity exhausted")
	ErrBadManifest        = errors.New("malformed lease manifest")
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
	mu             sync.Mutex
	limits         LeaseLimits
	nextGeneration uint64
	nextLeaseID    uint64
	reservingCount int
	activeCount    int
	pendingCount   int
	leases         map[string]*leaseEntry
	stores         map[string]*storeIndex
	holders        map[string]*HolderView
	stats          LeaseStats
}

// leaseEntry is one lease record and the state kept behind its public view.
type leaseEntry struct {
	view         LeaseView
	supersededBy string
}

// storeIndex keeps the complete record chain and the spatial index for one
// store. segments contains only ranges that currently reserve bytes.
type storeIndex struct {
	records  []*leaseEntry
	segments []*leaseEntry
	runs     []coverageRun
}

type coverageRun struct {
	start int64
	end   int64
}

// NewRangeLeaseBroker builds an empty broker with the given bounds.
func NewRangeLeaseBroker(limits LeaseLimits) *RangeLeaseBroker {
	return &RangeLeaseBroker{
		limits:         limits,
		nextGeneration: 1,
		nextLeaseID:    1,
		leases:         make(map[string]*leaseEntry),
		stores:         make(map[string]*storeIndex),
		holders:        make(map[string]*HolderView),
	}
}

// ApplyLimits replaces the bounds of the broker after validating them.
func (b *RangeLeaseBroker) ApplyLimits(limits LeaseLimits) error {
	if !validLeaseLimits(limits) {
		return ErrInvalidLimit
	}
	b.mu.Lock()
	b.limits = limits
	b.mu.Unlock()
	return nil
}

// Limits returns the bounds the broker was built with.
func (b *RangeLeaseBroker) Limits() LeaseLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limits
}

// Generation reports the next lease generation.
func (b *RangeLeaseBroker) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.nextGeneration
}

// LeaseCount reports how many lease records the broker tracks.
func (b *RangeLeaseBroker) LeaseCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.leases)
}

// ActiveLeases reports how many leases are in the active phase.
func (b *RangeLeaseBroker) ActiveLeases() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeCount
}

// HolderCount reports how many holders the broker tracks.
func (b *RangeLeaseBroker) HolderCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.holders)
}

// HolderOf returns the public accounting state of one holder.
func (b *RangeLeaseBroker) HolderOf(holder string) (HolderView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	view, ok := b.holders[holder]
	if !ok {
		return HolderView{}, false
	}
	return *view, true
}

// validLeaseLimits reports whether the bounds are usable.
func validLeaseLimits(limits LeaseLimits) bool {
	return limits.MaxLeases > 0 && limits.MaxHoldsPerHolder > 0 &&
		limits.MaxSpanBytes > 0 && limits.LeaseTTL > 0
}

func validHolderState(state string) bool {
	switch state {
	case HolderCandidate, HolderHolder, HolderRetired:
		return true
	default:
		return false
	}
}

func isReservingPhase(phase string) bool {
	switch phase {
	case LeaseOffered, LeaseActive, LeaseDraining:
		return true
	default:
		return false
	}
}

func validRange(start, end int64) bool {
	return start >= 0 && end > start
}
