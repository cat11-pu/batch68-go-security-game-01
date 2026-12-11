// Package task arbitrates object retention against deletion intents.
package task

import (
	"errors"
	"sync"
)

// Errors reported by the retention arbiter. The rejection order is part of the
// contract: an unknown version outranks every retention check, a rewind
// outranks a capacity check, a duplicate intent outranks a full pending queue,
// and an out-of-order intent outranks a closed grace window.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrVersionExists   = errors.New("object version already exists")
	ErrVersionNotFound = errors.New("object version not found")
	ErrVersionDeleted  = errors.New("object version already has a delete marker")
	ErrGuardMissing    = errors.New("retention guard not present")
	ErrRetentionRewind = errors.New("retention deadline does not advance")
	ErrRetentionActive = errors.New("retention is still active")
	ErrIntentExists    = errors.New("a pending deletion intent already exists")
	ErrIntentNotFound  = errors.New("deletion intent not found")
	ErrIntentState     = errors.New("deletion intent is not in the required state")
	ErrIntentOrder     = errors.New("an older deletion intent for the object is still pending")
	ErrGraceOpen       = errors.New("deletion intent grace window is still open")
	ErrIntentPending   = errors.New("a deletion intent is still pending")
	ErrVersionCap      = errors.New("object version capacity exhausted")
	ErrIntentCap       = errors.New("pending deletion intent capacity exhausted")
	ErrClockBackward   = errors.New("retention clock does not advance")
	ErrBadTimeline     = errors.New("malformed retention timeline")
)

// Retention guard states and deletion intent states.
const (
	GuardArmed   = "armed"
	GuardExpired = "expired"

	IntentFiled     = "filed"
	IntentGranted   = "granted"
	IntentCommitted = "committed"
	IntentDismissed = "dismissed"
)

// RetentionBounds bounds one arbiter. MaxPending is the number of filed or
// granted deletion intents, MaxRetentionSeconds the longest retention period
// and MaxGraceSeconds the quiet window between filing and arbitration.
type RetentionBounds struct {
	MaxVersions         int
	MaxPending          int
	MaxRetentionSeconds int64
	MaxGraceSeconds     int64
}

// Version is one object version tracked by the arbiter.
type Version struct {
	ObjectID   string
	VersionID  string
	Digest     string
	Size       int64
	Generation uint64
	Deleted    bool
	Marker     uint64
}

// Guard is the retention generation currently kept for one object version.
type Guard struct {
	ObjectID   string
	VersionID  string
	Until      int64
	Generation uint64
	Armed      bool
	Expired    bool
}

// Intent is one deletion request waiting for arbitration.
type Intent struct {
	IntentID  string
	ObjectID  string
	VersionID string
	Requester string
	Sequence  uint64
	State     string
	FiledAt   int64
	NotBefore int64
	Reason    string

	// guardGen is the retention generation captured when the intent was
	// granted. Zero means the grant was made while the version had no guard.
	guardGen uint64
}

// RetentionStats counts the activity of one arbiter.
type RetentionStats struct {
	Versions   int
	Objects    int
	Armed      int
	Pending    int
	Granted    int
	Committed  int
	Dismissed  int
	Expired    int
	Rejected   int
	TotalBytes int64
}

type versionKey struct {
	ObjectID  string
	VersionID string
}

// versionState is one version and its current retention generation.
type versionState struct {
	version   Version
	guard     *Guard
	pendingID string
}

// objectIndex keeps registration order for GuardsOf and the active FIFO queue
// for every object. Queue entries are intent IDs ordered by sequence.
type objectIndex struct {
	versions []string
	queue    []string
}

// RetentionArbiter keeps object versions, retention generations and deletion
// intents on one shared timeline. Deletion intents only mature after their
// grace window and only commit against the exact retention generation that
// was active when arbitration granted them.
type RetentionArbiter struct {
	bounds       RetentionBounds
	mu           sync.Mutex
	clock        int64
	seq          uint64
	versions     map[versionKey]*versionState
	intents      map[string]*Intent
	objects      map[string]*objectIndex
	stats        RetentionStats
	pendingTotal int
	grantedTotal int
	armedTotal   int
}

// NewRetentionArbiter builds an empty arbiter with the given bounds.
func NewRetentionArbiter(bounds RetentionBounds) *RetentionArbiter {
	return &RetentionArbiter{
		bounds:   bounds,
		seq:      1,
		versions: make(map[versionKey]*versionState),
		intents:  make(map[string]*Intent),
		objects:  make(map[string]*objectIndex),
	}
}

// ApplyPolicy replaces the bounds of the arbiter.
func (r *RetentionArbiter) ApplyPolicy(bounds RetentionBounds) error {
	if !validRetentionBounds(bounds) {
		return ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bounds = bounds
	return nil
}

// Bounds returns the bounds the arbiter was built with.
func (r *RetentionArbiter) Bounds() RetentionBounds {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bounds
}

// RegisterVersion records one object version at generation one.
func (r *RetentionArbiter) RegisterVersion(objectID, versionID, digest string, size int64) (Version, error) {
	if objectID == "" || versionID == "" || size < 0 {
		return Version{}, ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	key := versionKey{ObjectID: objectID, VersionID: versionID}
	if _, exists := r.versions[key]; exists {
		return Version{}, r.rejectLocked(ErrVersionExists)
	}
	if len(r.versions) >= r.bounds.MaxVersions {
		return Version{}, r.rejectLocked(ErrVersionCap)
	}

	version := Version{
		ObjectID:   objectID,
		VersionID:  versionID,
		Digest:     digest,
		Size:       size,
		Generation: 1,
	}
	r.versions[key] = &versionState{version: version}

	object := r.objects[objectID]
	if object == nil {
		object = &objectIndex{}
		r.objects[objectID] = object
	}
	object.versions = append(object.versions, versionID)
	r.stats.TotalBytes += size
	return version, nil
}

// VersionOf returns the public view of one object version.
func (r *RetentionArbiter) VersionOf(objectID, versionID string) (Version, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.versions[versionKey{ObjectID: objectID, VersionID: versionID}]
	if !ok {
		return Version{}, false
	}
	return state.version, true
}

// VersionCount reports how many object versions the arbiter tracks.
func (r *RetentionArbiter) VersionCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.versions)
}

// ObjectCount reports how many distinct objects the arbiter tracks.
func (r *RetentionArbiter) ObjectCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.objects)
}

// Stats reports the counters of the arbiter.
func (r *RetentionArbiter) Stats() RetentionStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statsSnapshotLocked()
}

func (r *RetentionArbiter) statsSnapshotLocked() RetentionStats {
	stats := r.stats
	stats.Versions = len(r.versions)
	stats.Objects = len(r.objects)
	stats.Armed = r.armedTotal
	stats.Pending = r.pendingTotal
	stats.Granted = r.grantedTotal
	return stats
}

func (r *RetentionArbiter) rejectLocked(err error) error {
	r.stats.Rejected++
	return err
}

func (r *RetentionArbiter) versionStateLocked(objectID, versionID string) (*versionState, bool) {
	state, ok := r.versions[versionKey{ObjectID: objectID, VersionID: versionID}]
	return state, ok
}

// validRetentionBounds reports whether the bounds are usable.
func validRetentionBounds(bounds RetentionBounds) bool {
	return bounds.MaxVersions > 0 && bounds.MaxPending > 0 &&
		bounds.MaxRetentionSeconds > 0 && bounds.MaxGraceSeconds > 0
}
