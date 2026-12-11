// Package task reconciles object manifests published by several replicas.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the reconciler. The order in which they are raised is
// part of the contract: a retired replica outranks any manifest check, an
// entry ahead of the replica watermark outranks a duplicate, a duplicate
// outranks a regression, and capacities are checked last.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrReplicaExists       = errors.New("replica already registered")
	ErrReplicaNotFound     = errors.New("replica not registered")
	ErrReplicaRetired      = errors.New("replica already retired")
	ErrWatermarkStale      = errors.New("replica watermark does not advance")
	ErrEntryExists         = errors.New("manifest entry already present")
	ErrEntryAhead          = errors.New("manifest entry is ahead of the replica watermark")
	ErrEntryRegression     = errors.New("manifest entry does not dominate the stored entry")
	ErrReplicaCap          = errors.New("replica capacity exhausted")
	ErrEntryCap            = errors.New("manifest entry capacity exhausted")
	ErrSweepNotFound       = errors.New("sweep not found")
	ErrSweepOpen           = errors.New("another sweep is still collecting")
	ErrSweepSealed         = errors.New("sweep is already sealed")
	ErrReplicaNotCollected = errors.New("replica was not collected by this sweep")
	ErrQuorumIncomplete    = errors.New("sweep quorum is incomplete")
	ErrTicketCap           = errors.New("repair ticket capacity exhausted")
	ErrTicketNotFound      = errors.New("repair ticket not found")
	ErrTicketState         = errors.New("repair ticket is not dispatchable")
	ErrCompareBudget       = errors.New("sweep comparison budget exhausted")
	ErrBadState            = errors.New("malformed reconciler state")
)

// Sweep states kept by the reconciler.
const (
	SweepCollecting  = "collecting"
	SweepQuorum      = "quorum"
	SweepAdjudicated = "adjudicated"
	SweepArchived    = "archived"
)

// Repair ticket kinds and states kept by the reconciler.
const (
	TicketMissing  = "missing"
	TicketConflict = "conflict"

	TicketDrafted    = "drafted"
	TicketDispatched = "dispatched"
	TicketApplied    = "applied"
	TicketVoided     = "voided"
)

// Version relations reported for one ordered pair of manifest versions.
const (
	VersionEqual      = "equal"
	VersionDominates  = "dominates"
	VersionDominated  = "dominated"
	VersionConcurrent = "concurrent"
)

// ReconcileLimits bounds one reconciler. MaxEntries is the per-replica
// manifest size, MaxTickets the per-sweep repair ticket budget and MaxCompare
// the number of version pairs one adjudication may inspect.
type ReconcileLimits struct {
	MaxReplicas int
	MaxEntries  int
	MaxTickets  int
	MaxCompare  int
}

// VersionVector is the monotonic position one replica published for an object.
type VersionVector struct {
	Epoch    uint64
	Revision uint64
}

// Replica is the externally visible state of one replica.
type Replica struct {
	ReplicaID  string
	Region     string
	Watermark  uint64
	Entries    int
	Retired    bool
	Generation uint64
}

// ManifestEntry is one object as published by one replica.
type ManifestEntry struct {
	ReplicaID  string
	ObjectID   string
	Digest     string
	Size       int64
	Vector     VersionVector
	Generation uint64
}

// Sweep is one reconciliation pass over the collected replicas.
type Sweep struct {
	SweepID    string
	Epoch      uint64
	State      string
	Collected  int
	Replicas   int
	Objects    int
	Dominant   int
	Conflicts  int
	Missing    int
	Tickets    int
	Generation uint64
}

// RepairTicket is one unit of repair work drafted by a sealed sweep.
type RepairTicket struct {
	TicketID  string
	SweepID   string
	ObjectID  string
	ReplicaID string
	Kind      string
	State     string
	Vector    VersionVector
	Sequence  uint64
}

// ReconcileStats counts the activity of one reconciler.
type ReconcileStats struct {
	Replicas    int
	Entries     int
	Sweeps      int
	Tickets     int
	Conflicts   int
	Missing     int
	Dispatched  int
	Rejected    int
	Comparisons int64
}

// ReplicaManifestReconciler reconciles the object manifests published by
// several replicas at their frozen watermarks and drafts repair tickets for
// the objects that do not have a single dominant version.
type ReplicaManifestReconciler struct {
	limits   ReconcileLimits
	mu       sync.Mutex
	seq      uint64
	replicas map[string]*replicaState
	sweeps   map[string]*sweepState
	tickets  map[string]*RepairTicket
	stats    ReconcileStats
}

// replicaState is one replica and the manifest entries it published.
type replicaState struct {
	replica Replica
	entries map[string]*ManifestEntry
	order   []string
}

// sweepState is one sweep and the manifests frozen when its replicas were
// collected.
type sweepState struct {
	sweep      Sweep
	watermarks map[string]uint64
	manifests  map[string][]ManifestEntry
}

// NewReplicaManifestReconciler builds an empty reconciler with the given
// limits.
func NewReplicaManifestReconciler(limits ReconcileLimits) *ReplicaManifestReconciler {
	return &ReplicaManifestReconciler{
		limits:   limits,
		seq:      1,
		replicas: make(map[string]*replicaState),
		sweeps:   make(map[string]*sweepState),
		tickets:  make(map[string]*RepairTicket),
	}
}

// ApplyLimits replaces the limits of the reconciler.
func (r *ReplicaManifestReconciler) ApplyLimits(limits ReconcileLimits) error {
	return errNotImplemented
}

// Limits returns the limits the reconciler was built with.
func (r *ReplicaManifestReconciler) Limits() ReconcileLimits {
	return ReconcileLimits{}
}

// Stats reports the counters of the reconciler.
func (r *ReplicaManifestReconciler) Stats() ReconcileStats {
	return ReconcileStats{}
}

// validReconcileLimits reports whether the limits are usable.
func validReconcileLimits(limits ReconcileLimits) bool {
	return limits.MaxReplicas > 0 && limits.MaxEntries > 0 &&
		limits.MaxTickets > 0 && limits.MaxCompare > 0
}
