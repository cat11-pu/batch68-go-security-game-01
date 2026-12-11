package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented is retained as the scaffold marker for helpers that are
// not part of the implemented surface.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the sealed field ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSubjectUnknown  = errors.New("subject not registered")
	ErrSubjectExists   = errors.New("subject already registered")
	ErrSubjectFrozen   = errors.New("subject frozen")
	ErrSubjectCap      = errors.New("subject capacity exhausted")
	ErrFieldMissing    = errors.New("sealed field not found")
	ErrValueMismatch   = errors.New("sealed value does not match")
	ErrRecordCap       = errors.New("sealed record capacity exhausted")
	ErrEpochUnknown    = errors.New("key epoch not found")
	ErrEpochCurrent    = errors.New("key epoch is still current")
	ErrEpochRetired    = errors.New("key epoch retired")
	ErrEpochHeld       = errors.New("key epoch still holds live handles")
	ErrEpochCap        = errors.New("key epoch capacity exhausted")
	ErrHandleUnknown   = errors.New("handle not found")
	ErrHandleForeign   = errors.New("handle belongs to another subject")
	ErrHandleExpired   = errors.New("handle lease expired")
	ErrHandleRetired   = errors.New("handle shredded")
	ErrHandleCap       = errors.New("handle capacity exhausted")
	ErrLeaseInvalid    = errors.New("invalid handle lease")
	ErrFieldTooLarge   = errors.New("field value exceeds the size limit")
	ErrBadLedger       = errors.New("malformed ledger")
)

// Subject, key epoch and handle states kept by the ledger.
const (
	SubjectActive  = "active"
	SubjectFrozen  = "frozen"
	EpochActive    = "active"
	EpochRetiring  = "retiring"
	EpochRetired   = "retired"
	RecordSealed   = "sealed"
	HandleLive     = "live"
	HandleShredded = "shredded"
	handleIDWidth  = 12
)

// VaultLimits bounds one sealed field ledger. MaxHandlesPerSubject is a
// per-subject cap, MaxHandles a ledger-wide one; MaxEpochs counts retained key
// epochs and MaxLeaseTicks the longest handle lease.
type VaultLimits struct {
	MaxSubjects          int
	MaxRecords           int
	MaxHandles           int
	MaxHandlesPerSubject int
	MaxEpochs            int
	MaxFieldBytes        int
	MaxLeaseTicks        int
}

// SubjectView is the externally visible state of one subject.
type SubjectView struct {
	Subject string
	Records int
	Handles int
	State   string
}

// EpochView is the externally visible state of one key epoch. Records and
// Handles count the sealed records and live handles still bound to the epoch.
type EpochView struct {
	Epoch   uint64
	State   string
	Records int
	Handles int
}

// FieldRecord is one sealed field. There is at most one record per subject and
// field, and Bytes is the stored value size.
type FieldRecord struct {
	Subject string
	Field   string
	Epoch   uint64
	Bytes   int
	State   string
}

// Handle is one lease over a sealed field. A handle is issued against the
// current key epoch and stops opening the field once its lease ticks run out
// or the epoch is retired.
type Handle struct {
	ID         string
	Subject    string
	Field      string
	Epoch      uint64
	LeaseUntil int
	State      string
}

// OpenResult is the value returned by one successful field opening.
type OpenResult struct {
	Handle  string
	Subject string
	Field   string
	Value   string
}

// LedgerStats counts the activity of one ledger.
type LedgerStats struct {
	Subjects    int
	Records     int
	Handles     int
	LiveHandles int
	Seals       int
	Opens       int
	Rebinds     int
	Shreds      int
	Rotations   int
	Retirements int
	DedupHits   int
	Rejects     int
}

// fieldKey identifies one record inside an epoch index.
type fieldKey struct {
	subject string
	field   string
}

// subjectEntry is one subject together with the records and handles it owns.
type subjectEntry struct {
	view    SubjectView
	records map[string]*recordEntry
	handles map[string]bool
}

// recordEntry is one sealed record and the value that is not part of its
// public view.
type recordEntry struct {
	record FieldRecord
	value  string
}

// epochEntry is one key epoch and the records and live handles bound to it.
type epochEntry struct {
	view    EpochView
	records map[fieldKey]bool
	handles map[string]bool
}

// handleEntry is one handle and the sealed value it opens.
type handleEntry struct {
	handle Handle
	value  string
}

// SealedFieldLedger stores subject fields under rotating key epochs and opens
// them only through unexpired, unshredded handles owned by the same subject.
type SealedFieldLedger struct {
	limits   VaultLimits
	mu       sync.Mutex
	now      int
	current  uint64
	seq      uint64
	subjects map[string]*subjectEntry
	epochs   map[uint64]*epochEntry
	handles  map[string]*handleEntry
	stats    LedgerStats
}

// NewSealedFieldLedger builds an empty ledger whose first key epoch is active.
func NewSealedFieldLedger(limits VaultLimits) *SealedFieldLedger {
	return &SealedFieldLedger{
		limits:   limits,
		current:  1,
		subjects: make(map[string]*subjectEntry),
		epochs: map[uint64]*epochEntry{
			1: {
				view:    EpochView{Epoch: 1, State: EpochActive},
				records: make(map[fieldKey]bool),
				handles: make(map[string]bool),
			},
		},
		handles: make(map[string]*handleEntry),
	}
}

// ApplyLimits replaces the bounds of the ledger. An unusable bounds set is
// rejected and the previous bounds stay in effect.
func (l *SealedFieldLedger) ApplyLimits(limits VaultLimits) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validVaultLimits(limits) {
		l.stats.Rejects++
		return ErrInvalidArgument
	}
	l.limits = limits
	return nil
}

// Limits returns the bounds the ledger was built with.
func (l *SealedFieldLedger) Limits() VaultLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// AddSubject registers one subject that may seal fields.
func (l *SealedFieldLedger) AddSubject(subject string) (SubjectView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if subject == "" {
		l.stats.Rejects++
		return SubjectView{}, ErrInvalidArgument
	}
	if _, exists := l.subjects[subject]; exists {
		l.stats.Rejects++
		return SubjectView{}, ErrSubjectExists
	}
	if l.limits.MaxSubjects <= 0 || len(l.subjects) >= l.limits.MaxSubjects {
		l.stats.Rejects++
		return SubjectView{}, ErrSubjectCap
	}
	entry := &subjectEntry{
		view:    SubjectView{Subject: subject, State: SubjectActive},
		records: make(map[string]*recordEntry),
		handles: make(map[string]bool),
	}
	l.subjects[subject] = entry
	l.stats.Subjects++
	return entry.view, nil
}

// SubjectAt returns the public view of one subject.
func (l *SealedFieldLedger) SubjectAt(subject string) (SubjectView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.subjects[subject]
	if !ok {
		return SubjectView{}, false
	}
	return entry.view, true
}

// SubjectCount reports how many subjects are registered.
func (l *SealedFieldLedger) SubjectCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.subjects)
}

// AdvanceClock moves the logical clock forward. The clock never moves back.
func (l *SealedFieldLedger) AdvanceClock(ticks int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ticks < 0 {
		l.stats.Rejects++
		return ErrInvalidArgument
	}
	l.now += ticks
	return nil
}

// Now reports the current logical tick.
func (l *SealedFieldLedger) Now() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now
}

// Stats reports the counters of the ledger.
func (l *SealedFieldLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// ledgerPayload is the serialized form written by ExportSealed.
type ledgerPayload struct {
	Limits   VaultLimits
	Now      int
	Seq      uint64
	Current  uint64
	Subjects []SubjectView
	Epochs   []EpochView
	Records  []sealedRecordPayload
	Handles  []Handle
	Stats    LedgerStats
	// Integrity is the lowercase hex SHA-256 of the canonical payload JSON
	// with this field left empty. It makes byte-level or semantic tampering
	// of a custody artifact detectable before installation.
	Integrity string
}

// sealedRecordPayload is one sealed record together with its stored value
// inside a ledger payload.
type sealedRecordPayload struct {
	Record FieldRecord
	Value  string
}

// marshalLedgerPayload encodes one ledger payload.
func marshalLedgerPayload(payload ledgerPayload) ([]byte, error) {
	return json.Marshal(payload)
}

// validVaultLimits reports whether the bounds are usable.
func validVaultLimits(limits VaultLimits) bool {
	return limits.MaxSubjects > 0 &&
		limits.MaxRecords > 0 &&
		limits.MaxHandles > 0 &&
		limits.MaxHandlesPerSubject > 0 &&
		limits.MaxEpochs > 0 &&
		limits.MaxFieldBytes > 0 &&
		limits.MaxLeaseTicks > 0
}
