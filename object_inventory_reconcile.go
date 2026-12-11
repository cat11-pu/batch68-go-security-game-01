// Package task reconciles object manifests published by several replicas.
package task

import (
	"errors"
	"sort"
	"sync"
)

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
	limits ReconcileLimits
	mu     sync.Mutex

	// seq is the next repair-ticket sequence number.
	seq uint64
	// nextSweep is the next sweep sequence number.
	nextSweep uint64
	// lastEpoch is the greatest epoch ever opened.
	lastEpoch uint64
	// nextIncarnation is the next replica incarnation identifier. Incarnations
	// distinguish a freshly registered replica from the retired record that
	// used to carry the same identifier.
	nextIncarnation uint64

	// manifestVersion advances whenever the set of published manifests or the
	// set of active replica incarnations changes. An unchanged sweep can then
	// trust the incremental aggregate instead of rescanning all manifests.
	manifestVersion uint64

	// The aggregate index keeps the current arbitration facts incrementally.
	// Publishing one object updates only that object's aggregate, so a sweep
	// over an unchanged working set does not have to rescan every manifest.
	aggregateValid     bool
	aggregateVersion   uint64
	activeIDs          []string
	activeIndex        map[string]int
	activeIncarnations map[string]uint64
	objectAggregates   map[string]*objectAggregate
	objectsTotal       int
	dominantTotal      int
	conflictTotal      int
	missingTotal       int
	conflictIssues     map[string]VersionVector
	missingIssues      map[missingIssueKey]VersionVector
	scratchEntries     []*ManifestEntry
	scratchPresent     []bool

	replicas map[string]*replicaState
	sweeps   map[string]*sweepState
	tickets  map[string]*RepairTicket
	stats    ReconcileStats
}

// ticketTemplate is the immutable part of a repair ticket. Sequences and
// ticket identifiers are assigned afresh for every sweep.
type ticketTemplate struct {
	objectID  string
	replicaID string
	kind      string
	vector    VersionVector
}

// objectAggregate is the incremental arbitration view of one object across
// the active replicas. winner may be set even when the object is missing from
// some replica; dominant is only true when every active replica published it.
type objectAggregate struct {
	winner   *ManifestEntry
	missing  []string
	dominant bool
	conflict bool
}

type missingIssueKey struct {
	objectID  string
	replicaID string
}

// replicaState is one replica and the manifest entries it published.
type replicaState struct {
	replica     Replica
	incarnation uint64
	entries     map[string]*ManifestEntry
	order       []string

	// entriesVersion changes whenever an entry is installed. snapshot is the
	// immutable publication-order view shared by every sweep that collected
	// this exact version.
	entriesVersion  uint64
	snapshotVersion uint64
	snapshot        []*ManifestEntry
}

// sweepState is one sweep and the manifests frozen when its replicas were
// collected.
type sweepState struct {
	sweep       Sweep
	expected    map[string]uint64
	watermarks  map[string]uint64
	manifests   map[string][]*ManifestEntry
	ticketIDs   []string
	openVersion uint64
}

// NewReplicaManifestReconciler builds an empty reconciler with the given
// limits.
func NewReplicaManifestReconciler(limits ReconcileLimits) *ReplicaManifestReconciler {
	return &ReplicaManifestReconciler{
		limits:             limits,
		seq:                1,
		nextSweep:          1,
		nextIncarnation:    1,
		aggregateValid:     true,
		activeIndex:        make(map[string]int),
		activeIncarnations: make(map[string]uint64),
		objectAggregates:   make(map[string]*objectAggregate),
		conflictIssues:     make(map[string]VersionVector),
		missingIssues:      make(map[missingIssueKey]VersionVector),
		replicas:           make(map[string]*replicaState),
		sweeps:             make(map[string]*sweepState),
		tickets:            make(map[string]*RepairTicket),
	}
}

// ApplyLimits replaces the limits of the reconciler.
func (r *ReplicaManifestReconciler) ApplyLimits(limits ReconcileLimits) error {
	if !validReconcileLimits(limits) {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.limits = limits
	return nil
}

// Limits returns the limits the reconciler was built with.
func (r *ReplicaManifestReconciler) Limits() ReconcileLimits {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.limits
}

// Stats reports the counters of the reconciler.
func (r *ReplicaManifestReconciler) Stats() ReconcileStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// validReconcileLimits reports whether the limits are usable.
func validReconcileLimits(limits ReconcileLimits) bool {
	return limits.MaxReplicas > 0 && limits.MaxEntries > 0 &&
		limits.MaxTickets > 0 && limits.MaxCompare > 0
}

// vectorDominates reports whether a strictly dominates b in the product order.
func vectorDominates(a, b VersionVector) bool {
	return a.Epoch >= b.Epoch && a.Revision >= b.Revision &&
		(a.Epoch > b.Epoch || a.Revision > b.Revision)
}

// sameIncarnations reports whether both maps describe the same active replica
// identities and incarnations.
func sameIncarnations(a, b map[string]uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for replicaID, incarnation := range a {
		if b[replicaID] != incarnation {
			return false
		}
	}
	return true
}

// frozenSnapshot returns the immutable publication-order manifest for the
// replica's current entry version, rebuilding it only when entries changed.
func (s *replicaState) frozenSnapshot() []*ManifestEntry {
	if s.snapshot != nil && s.snapshotVersion == s.entriesVersion {
		return s.snapshot
	}
	snapshot := make([]*ManifestEntry, 0, len(s.order))
	for _, objectID := range s.order {
		if entry, ok := s.entries[objectID]; ok {
			snapshot = append(snapshot, entry)
		}
	}
	s.snapshot = snapshot
	s.snapshotVersion = s.entriesVersion
	return snapshot
}

// gatherEntriesLocked returns the active replicas' current entries for one
// object, in active-replica order. The returned slice is scratch storage.
func (r *ReplicaManifestReconciler) gatherEntriesLocked(objectID string) []*ManifestEntry {
	entries := r.scratchEntries[:0]
	for _, replicaID := range r.activeIDs {
		if entry, ok := r.replicas[replicaID].entries[objectID]; ok {
			entries = append(entries, entry)
		}
	}
	r.scratchEntries = entries
	return entries
}

// classifyObjectLocked computes the single winner, conflict and missing
// replica facts for the gathered entries.
func (r *ReplicaManifestReconciler) classifyObjectLocked(entries []*ManifestEntry) *objectAggregate {
	if len(r.scratchPresent) < len(r.activeIDs) {
		r.scratchPresent = make([]bool, len(r.activeIDs))
	}
	present := r.scratchPresent[:len(r.activeIDs)]
	for index := range present {
		present[index] = false
	}
	for _, entry := range entries {
		if index, ok := r.activeIndex[entry.ReplicaID]; ok {
			present[index] = true
		}
	}
	var missing []string
	for index, replicaID := range r.activeIDs {
		if !present[index] {
			missing = append(missing, replicaID)
		}
	}

	aggregate := &objectAggregate{missing: missing}
	if len(entries) == 0 {
		return aggregate
	}

	if len(entries) == 1 {
		aggregate.winner = entries[0]
		aggregate.dominant = len(missing) == 0
		return aggregate
	}

	maxEpoch := entries[0].Vector.Epoch
	maxRevision := entries[0].Vector.Revision
	for _, entry := range entries[1:] {
		if entry.Vector.Epoch > maxEpoch {
			maxEpoch = entry.Vector.Epoch
		}
		if entry.Vector.Revision > maxRevision {
			maxRevision = entry.Vector.Revision
		}
	}

	var candidate *ManifestEntry
	foundMaximum := false
	sameDigest := true
	for _, entry := range entries {
		if entry.Vector.Epoch != maxEpoch || entry.Vector.Revision != maxRevision {
			continue
		}
		if !foundMaximum {
			candidate = entry
			foundMaximum = true
			continue
		}
		if entry.Digest != candidate.Digest {
			sameDigest = false
		}
	}

	if foundMaximum && sameDigest {
		aggregate.winner = candidate
		aggregate.dominant = len(missing) == 0
		return aggregate
	}
	aggregate.conflict = true
	if foundMaximum {
		aggregate.winner = candidate
	}
	return aggregate
}

func (r *ReplicaManifestReconciler) removeAggregateLocked(objectID string, aggregate *objectAggregate) {
	if aggregate == nil {
		return
	}
	if aggregate.dominant {
		r.dominantTotal--
	}
	if aggregate.conflict {
		r.conflictTotal--
		delete(r.conflictIssues, objectID)
	}
	for _, replicaID := range aggregate.missing {
		r.missingTotal--
		delete(r.missingIssues, missingIssueKey{objectID: objectID, replicaID: replicaID})
	}
}

func (r *ReplicaManifestReconciler) addAggregateLocked(objectID string, aggregate *objectAggregate) {
	if aggregate.dominant {
		r.dominantTotal++
	}
	if aggregate.conflict {
		r.conflictTotal++
		var vector VersionVector
		if aggregate.winner != nil {
			vector = aggregate.winner.Vector
		}
		r.conflictIssues[objectID] = vector
	}
	for _, replicaID := range aggregate.missing {
		r.missingTotal++
		var vector VersionVector
		if aggregate.winner != nil {
			vector = aggregate.winner.Vector
		}
		r.missingIssues[missingIssueKey{objectID: objectID, replicaID: replicaID}] = vector
	}
}

// updateObjectAggregateLocked refreshes exactly one object after a publish.
func (r *ReplicaManifestReconciler) updateObjectAggregateLocked(objectID string) {
	old := r.objectAggregates[objectID]
	entries := r.gatherEntriesLocked(objectID)
	aggregate := r.classifyObjectLocked(entries)
	r.removeAggregateLocked(objectID, old)
	if len(entries) == 0 {
		delete(r.objectAggregates, objectID)
		if old != nil {
			r.objectsTotal--
		}
	} else {
		r.objectAggregates[objectID] = aggregate
		if old == nil {
			r.objectsTotal++
		}
		r.addAggregateLocked(objectID, aggregate)
	}
	r.aggregateVersion = r.manifestVersion
	r.aggregateValid = true
}

// rebuildAggregateLocked recomputes the incremental index after the active
// replica set changes (registration, retirement, reincarnation or load).
func (r *ReplicaManifestReconciler) rebuildAggregateLocked() {
	activeIDs := make([]string, 0, len(r.replicas))
	for replicaID, state := range r.replicas {
		if !state.replica.Retired {
			activeIDs = append(activeIDs, replicaID)
		}
	}
	sort.Strings(activeIDs)
	r.activeIDs = activeIDs
	r.activeIndex = make(map[string]int, len(activeIDs))
	r.activeIncarnations = make(map[string]uint64, len(activeIDs))
	for index, replicaID := range activeIDs {
		r.activeIndex[replicaID] = index
		r.activeIncarnations[replicaID] = r.replicas[replicaID].incarnation
	}
	r.objectAggregates = make(map[string]*objectAggregate)
	r.conflictIssues = make(map[string]VersionVector)
	r.missingIssues = make(map[missingIssueKey]VersionVector)
	r.objectsTotal = 0
	r.dominantTotal = 0
	r.conflictTotal = 0
	r.missingTotal = 0
	r.scratchEntries = nil
	r.scratchPresent = make([]bool, len(activeIDs))

	objectIDs := make([]string, 0)
	for _, replicaID := range activeIDs {
		for _, objectID := range r.replicas[replicaID].order {
			if _, seen := r.objectAggregates[objectID]; !seen {
				r.objectAggregates[objectID] = &objectAggregate{}
				objectIDs = append(objectIDs, objectID)
			}
		}
	}
	for _, objectID := range objectIDs {
		entries := r.gatherEntriesLocked(objectID)
		aggregate := r.classifyObjectLocked(entries)
		r.objectAggregates[objectID] = aggregate
		r.addAggregateLocked(objectID, aggregate)
	}
	r.objectsTotal = len(objectIDs)
	r.aggregateVersion = r.manifestVersion
	r.aggregateValid = true
}
