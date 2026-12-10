package task

import (
	"errors"
	"strings"
	"sync"
)

// errNotImplemented is returned by every operation whose behaviour is
// described by its comment but is not supplied yet. Pure getters return the
// current recorded value instead.
var errNotImplemented = errors.New("not implemented")

// Errors reported while registering documents, registering, revoking and
// moving watermarks, sweeping revoked watermarks and restoring a snapshot.
var (
	ErrInvalidDocumentID    = errors.New("dlp watermark ledger: invalid document identifier")
	ErrInvalidOwner         = errors.New("dlp watermark ledger: invalid owner")
	ErrInvalidCapacity      = errors.New("dlp watermark ledger: invalid document capacity")
	ErrInvalidWatermarkID   = errors.New("dlp watermark ledger: invalid watermark identifier")
	ErrInvalidLabel         = errors.New("dlp watermark ledger: invalid watermark label")
	ErrDocumentExists       = errors.New("dlp watermark ledger: document already registered")
	ErrDocumentUnknown      = errors.New("dlp watermark ledger: document unknown")
	ErrDocumentNotEmpty     = errors.New("dlp watermark ledger: document still carries watermarks")
	ErrDocumentBudget       = errors.New("dlp watermark ledger: document table is full")
	ErrWatermarkExists      = errors.New("dlp watermark ledger: watermark already registered")
	ErrWatermarkUnknown     = errors.New("dlp watermark ledger: watermark unknown")
	ErrWatermarkRevoked     = errors.New("dlp watermark ledger: watermark already revoked")
	ErrDocumentFull         = errors.New("dlp watermark ledger: document capacity exhausted")
	ErrWatermarkBudget      = errors.New("dlp watermark ledger: watermark budget exhausted")
	ErrClockBackwards       = errors.New("dlp watermark ledger: observation time before creation")
	ErrDocumentsBelowUsage  = errors.New("dlp watermark ledger: document ceiling below current documents")
	ErrWatermarksBelowUsage = errors.New("dlp watermark ledger: watermark ceiling below current watermarks")
	ErrBadConfig            = errors.New("dlp watermark ledger: invalid configuration")
	ErrBadSnapshot          = errors.New("dlp watermark ledger: malformed snapshot")
	ErrInconsistent         = errors.New("dlp watermark ledger: internal accounting inconsistent")
)

// Identifier and hard configuration bounds of one ledger.
const (
	// MaxDocumentIDBytes bounds a document identifier. A document identifier
	// is non-empty, at most this many bytes and contains no whitespace or
	// control bytes.
	MaxDocumentIDBytes = 64

	// MaxOwnerBytes bounds the owner of a document. An owner is non-empty, at
	// most this many bytes and contains no whitespace or control bytes.
	MaxOwnerBytes = 64

	// MaxWatermarkIDBytes bounds a watermark identifier. A watermark
	// identifier is non-empty, at most this many bytes and contains no
	// whitespace or control bytes.
	MaxWatermarkIDBytes = 96

	// MaxLabelBytes bounds a watermark label. A label is non-empty, at most
	// this many bytes and contains no control bytes.
	MaxLabelBytes = 128

	// MaxDocumentCapacity is the largest number of watermarks one document
	// may carry at the same time.
	MaxDocumentCapacity = 10000

	// MaxDocumentsLimit is the largest document ceiling one ledger may carry.
	MaxDocumentsLimit = 1000000

	// MaxWatermarksLimit is the largest watermark ceiling one ledger may
	// carry.
	MaxWatermarksLimit = 5000000

	// MaxSweepBatch is the largest number of revoked watermarks one sweep may
	// remove.
	MaxSweepBatch = 65536

	DefaultDocumentCapacity = 64
	DefaultMaxDocuments     = 100000
	DefaultMaxWatermarks    = 1000000
	DefaultSweepBatch       = 4096
)

// Config bounds one ledger. DocumentCapacity is the number of watermarks a
// document registered with a zero capacity may carry. MaxDocuments is the
// ledger-wide ceiling on registered documents; MaxWatermarks is the ledger-wide
// ceiling on watermarks that are still attached to a document, revoked ones
// included. SweepBatch bounds how many revoked watermarks one Sweep removes. A
// zero or negative value is replaced by the documented default by the
// constructor; the constructor clips a value above its hard bound, while
// Configure rejects such a value.
type Config struct {
	DocumentCapacity int64
	MaxDocuments     int
	MaxWatermarks    int
	SweepBatch       int
}

// DocumentRecord is the visible view of one registered document. Active counts
// the watermarks on the document that are not revoked, Watermarks counts every
// watermark still attached to it (revoked ones included), Revision starts at
// one and advances with every membership or capacity change, and Sequence is
// the registration order. The counters report the registrations, revocations,
// moves and sweeps the document has seen.
type DocumentRecord struct {
	ID         string
	Owner      string
	Capacity   int64
	Active     int
	Watermarks int
	Revision   uint64
	Sequence   uint64
	CreatedAt  int64
	Registered uint64
	Revoked    uint64
	Moves      uint64
	Swept      uint64
}

// WatermarkRecord is the visible view of one watermark. DocumentRevision is the
// document revision the watermark was registered under (the revision before the
// registration advanced it), Sequence is the registration order and Moves
// counts how often the watermark changed document.
type WatermarkRecord struct {
	ID               string
	Document         string
	Label            string
	Sequence         uint64
	DocumentRevision uint64
	RegisteredAt     int64
	Revoked          bool
	RevokedAt        int64
	Moves            uint64
}

// Stats is a point-in-time counter and gauge view of one ledger. Invalid counts
// structural rejections only: a malformed document identifier, owner, capacity,
// watermark identifier or label, and a configuration outside its hard limits.
// Unknown documents, duplicate registrations, exhausted document capacity,
// exhausted budgets, revoked watermarks and observation times before the
// document creation are not counted as structural rejections.
type Stats struct {
	Registered        uint64
	Revoked           uint64
	Moved             uint64
	Swept             uint64
	RemovedDocuments  uint64
	Invalid           uint64
	Restores          uint64
	Documents         int
	Watermarks        int
	Active            int
	DocumentCapacity  int
	Capacity          int
	Sequence          uint64
	WatermarkSequence uint64
}

// SweepResult summarizes one Sweep. Removed counts the revoked watermarks
// released by this call, Remaining counts the revoked watermarks left for a
// later call and the gauges describe the ledger afterwards.
type SweepResult struct {
	Removed    int
	Remaining  int
	Documents  int
	Watermarks int
}

// documentNode retains one document and the watermarks attached to it.
type documentNode struct {
	record DocumentRecord
	marks  map[string]*watermarkNode
}

// watermarkNode retains one watermark and the label the document index groups
// it under.
type watermarkNode struct {
	record WatermarkRecord
}

// DLPWatermarkLedger owns one document table and the watermark ledger over that
// table. Every document is indexed by its identifier and by its owner; every
// watermark is indexed by its identifier and attached to its document. The
// document table, the owner index and the watermark budget share one document
// sequence and one watermark sequence, and every membership change advances the
// revision of the affected document.
type DLPWatermarkLedger struct {
	mu                sync.Mutex
	cfg               Config
	docSequence       uint64
	watermarkSequence uint64
	documents         map[string]*documentNode
	owners            map[string][]*documentNode
	watermarks        map[string]*watermarkNode
	order             []*watermarkNode
	stats             Stats
}

// NewDLPWatermarkLedger returns a ready ledger. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewDLPWatermarkLedger(cfg Config) *DLPWatermarkLedger {
	cfg = normalizeWatermarkConfig(cfg)
	return &DLPWatermarkLedger{
		cfg:        cfg,
		documents:  make(map[string]*documentNode),
		owners:     make(map[string][]*documentNode),
		watermarks: make(map[string]*watermarkNode),
	}
}

// Config returns the effective configuration of the ledger.
func (l *DLPWatermarkLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard bounds
// with ErrBadConfig. A document ceiling below the current number of documents is
// rejected with ErrDocumentsBelowUsage and a watermark ceiling below the current
// number of attached watermarks with ErrWatermarksBelowUsage. Documents,
// watermarks, revisions, the sequences and the counters are kept on success.
func (l *DLPWatermarkLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// RegisterDocument registers one document with the next registration sequence
// and revision one. A zero capacity selects the configured default; a negative
// or oversized capacity is rejected with ErrInvalidCapacity. A duplicate
// identifier is rejected with ErrDocumentExists; a full document table with
// ErrDocumentBudget; a malformed identifier or owner with ErrInvalidDocumentID
// or ErrInvalidOwner.
func (l *DLPWatermarkLedger) RegisterDocument(id, owner string, capacity int64, at int64) (DocumentRecord, error) {
	return DocumentRecord{}, errNotImplemented
}

// RemoveDocument removes one document that carries no watermark at all, active
// or revoked. A document that still carries watermarks is rejected with
// ErrDocumentNotEmpty; an unknown document with ErrDocumentUnknown.
func (l *DLPWatermarkLedger) RemoveDocument(id string) error {
	return errNotImplemented
}

// DocumentReport returns the retained view of one document. An unknown document
// is rejected with ErrDocumentUnknown.
func (l *DLPWatermarkLedger) DocumentReport(id string) (DocumentRecord, error) {
	return DocumentRecord{}, errNotImplemented
}

// DocumentsByOwner lists the documents of one owner newest registration
// sequence first. A limit below one returns an empty list; an owner that never
// registered a document returns an empty list without an error.
func (l *DLPWatermarkLedger) DocumentsByOwner(owner string, limit int) ([]DocumentRecord, error) {
	return nil, errNotImplemented
}

// RecentDocuments lists document summaries newest registration sequence first.
// A limit below one returns an empty list.
func (l *DLPWatermarkLedger) RecentDocuments(limit int) ([]DocumentRecord, error) {
	return nil, errNotImplemented
}

// RegisterWatermark attaches one watermark to one document. Duplicate-checking,
// capacity-checking and the attachment happen in one critical section, so
// concurrent registrations of the same identifier cannot both succeed and
// cannot both count. A duplicate identifier is rejected with
// ErrWatermarkExists; an exhausted document capacity with ErrDocumentFull; an
// exhausted ledger budget with ErrWatermarkBudget; an unknown document with
// ErrDocumentUnknown; a malformed identifier, label or document identifier with
// ErrInvalidWatermarkID, ErrInvalidLabel or ErrInvalidDocumentID; an
// observation time before the document creation with ErrClockBackwards.
func (l *DLPWatermarkLedger) RegisterWatermark(id, documentID, label string, at int64) (WatermarkRecord, error) {
	return WatermarkRecord{}, errNotImplemented
}

// RevokeWatermark revokes one attached watermark and returns its capacity to the
// document. A revoked watermark stays attached until a sweep releases it. An
// unknown watermark is rejected with ErrWatermarkUnknown; an already revoked one
// with ErrWatermarkRevoked; an observation time before its registration with
// ErrClockBackwards.
func (l *DLPWatermarkLedger) RevokeWatermark(id string, at int64) (WatermarkRecord, error) {
	return WatermarkRecord{}, errNotImplemented
}

// MoveWatermark moves one attached watermark to another document. The move
// checks the target capacity and both document revisions in one critical
// section. Moving to the same document is a no-op that leaves the record and
// the counters unchanged. An unknown watermark is rejected with
// ErrWatermarkUnknown; a revoked one with ErrWatermarkRevoked; an unknown target
// with ErrDocumentUnknown; an exhausted target with ErrDocumentFull; an
// observation time before the registration with ErrClockBackwards.
func (l *DLPWatermarkLedger) MoveWatermark(id, documentID string, at int64) (WatermarkRecord, error) {
	return WatermarkRecord{}, errNotImplemented
}

// WatermarkReport returns the retained view of one watermark. An unknown
// watermark is rejected with ErrWatermarkUnknown.
func (l *DLPWatermarkLedger) WatermarkReport(id string) (WatermarkRecord, error) {
	return WatermarkRecord{}, errNotImplemented
}

// WatermarksByDocument lists the watermarks still attached to one document
// newest registration sequence first, revoked ones included. An unknown document
// is rejected with ErrDocumentUnknown; a limit below one returns an empty list.
func (l *DLPWatermarkLedger) WatermarksByDocument(documentID string, limit int) ([]WatermarkRecord, error) {
	return nil, errNotImplemented
}

// RecentWatermarks lists watermark summaries newest registration sequence first.
// A limit below one returns an empty list.
func (l *DLPWatermarkLedger) RecentWatermarks(limit int) ([]WatermarkRecord, error) {
	return nil, errNotImplemented
}

// ActiveWatermarks returns the number of watermarks attached to one document
// that are not revoked and reports whether the document is known.
func (l *DLPWatermarkLedger) ActiveWatermarks(documentID string) (int, bool) {
	return 0, false
}

// DocumentCount returns the number of registered documents.
func (l *DLPWatermarkLedger) DocumentCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.documents)
}

// WatermarkCount returns the number of watermarks still attached to a document.
func (l *DLPWatermarkLedger) WatermarkCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.watermarks)
}

// Sequence returns the registration sequence of the most recently registered
// document, zero when no document was ever registered.
func (l *DLPWatermarkLedger) Sequence() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.docSequence
}

// WatermarkSequence returns the registration sequence of the most recently
// registered watermark, zero when no watermark was ever registered.
func (l *DLPWatermarkLedger) WatermarkSequence() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.watermarkSequence
}

// Stats returns the counters and current gauges of the ledger.
func (l *DLPWatermarkLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.Documents = len(l.documents)
	stats.Watermarks = len(l.watermarks)
	stats.DocumentCapacity = int(l.cfg.DocumentCapacity)
	stats.Capacity = l.cfg.MaxWatermarks
	stats.Sequence = l.docSequence
	stats.WatermarkSequence = l.watermarkSequence
	return stats
}

// Verify checks that the document table, the owner index, the watermark table,
// the per-document attachments, the revisions, the sequences and the counters
// agree with each other. Any disagreement is reported as ErrInconsistent.
func (l *DLPWatermarkLedger) Verify() error {
	return errNotImplemented
}

// Snapshot returns one opaque, self-contained image of the ledger: the effective
// configuration, both sequences, every document with its capacity, revision,
// owner and counters, every watermark with its label, registration revision,
// revocation and move count, and the counters of the ledger. A ledger restored
// from the image answers every check and continues every registration,
// revocation, move and sweep exactly like the source ledger.
func (l *DLPWatermarkLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot in full and only then replaces the ledger state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the ledger unchanged.
func (l *DLPWatermarkLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Sweep releases up to SweepBatch revoked watermarks oldest registration
// sequence first whose revocation is at or before the observation time, and
// reports how many were released, how many remain and the gauges afterwards.
// Releasing a watermark advances the revision of its document. An observation
// time before zero is rejected with ErrClockBackwards.
func (l *DLPWatermarkLedger) Sweep(at int64) (SweepResult, error) {
	return SweepResult{}, errNotImplemented
}

// normalizeWatermarkConfig clips a configuration into the documented bounds.
func normalizeWatermarkConfig(cfg Config) Config {
	if cfg.DocumentCapacity <= 0 {
		cfg.DocumentCapacity = DefaultDocumentCapacity
	}
	if cfg.DocumentCapacity > MaxDocumentCapacity {
		cfg.DocumentCapacity = MaxDocumentCapacity
	}
	if cfg.MaxDocuments <= 0 {
		cfg.MaxDocuments = DefaultMaxDocuments
	}
	if cfg.MaxDocuments > MaxDocumentsLimit {
		cfg.MaxDocuments = MaxDocumentsLimit
	}
	if cfg.MaxWatermarks <= 0 {
		cfg.MaxWatermarks = DefaultMaxWatermarks
	}
	if cfg.MaxWatermarks > MaxWatermarksLimit {
		cfg.MaxWatermarks = MaxWatermarksLimit
	}
	if cfg.SweepBatch <= 0 {
		cfg.SweepBatch = DefaultSweepBatch
	}
	if cfg.SweepBatch > MaxSweepBatch {
		cfg.SweepBatch = MaxSweepBatch
	}
	return cfg
}

// validateWatermarkConfig reports whether a configuration is inside the hard
// bounds.
func validateWatermarkConfig(cfg Config) error {
	if cfg.DocumentCapacity < 1 || cfg.DocumentCapacity > MaxDocumentCapacity {
		return ErrBadConfig
	}
	if cfg.MaxDocuments < 1 || cfg.MaxDocuments > MaxDocumentsLimit {
		return ErrBadConfig
	}
	if cfg.MaxWatermarks < 1 || cfg.MaxWatermarks > MaxWatermarksLimit {
		return ErrBadConfig
	}
	if cfg.SweepBatch < 1 || cfg.SweepBatch > MaxSweepBatch {
		return ErrBadConfig
	}
	return nil
}

// validName reports whether value is a non-empty identifier without whitespace
// or control bytes and no longer than limit bytes.
func validName(value string, limit int) bool {
	if value == "" || len(value) > limit {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool {
		return r <= ' ' || r == 0x7f
	})
}

// validLabel reports whether value is a non-empty label without control bytes
// and no longer than the label bound.
func validLabel(value string) bool {
	if value == "" || len(value) > MaxLabelBytes {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool {
		return r < ' ' || r == 0x7f
	})
}
