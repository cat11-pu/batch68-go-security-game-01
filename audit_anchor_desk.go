package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the audit anchor desk.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrSegmentOrder     = errors.New("segment number is not the next one")
	ErrSegmentExists    = errors.New("segment already opened")
	ErrSegmentMissing   = errors.New("segment not opened")
	ErrSegmentOpen      = errors.New("a segment is still open")
	ErrSegmentCap       = errors.New("segment capacity exhausted")
	ErrSegmentFull      = errors.New("segment already holds its maximum entries")
	ErrSegmentEmpty     = errors.New("segment holds no entries")
	ErrSegmentNotClosed = errors.New("segment is not closed")
	ErrSegmentSealed    = errors.New("segment no longer accepts entries")
	ErrEntryCap         = errors.New("entry capacity exhausted")
	ErrPayloadCap       = errors.New("payload exceeds the per-entry cap")
	ErrPayloadBudget    = errors.New("payload budget exhausted")
	ErrStaleGeneration  = errors.New("stale anchor generation")
	ErrAlertExists      = errors.New("an open alert already covers this drift")
	ErrAlertMissing     = errors.New("alert not opened")
	ErrAlertState       = errors.New("alert is not in a usable state")
	ErrAlertKind        = errors.New("unknown alert kind")
	ErrAlertCap         = errors.New("alert capacity exhausted")
	ErrBadDesk          = errors.New("malformed desk payload")
)

// Segment states kept by the desk.
const (
	SegmentOpen     = "open"
	SegmentSealed   = "sealed"
	SegmentAnchored = "anchored"
)

// Alert states kept by the desk.
const (
	AlertOpen         = "open"
	AlertAcknowledged = "acknowledged"
	AlertClosed       = "closed"
)

// Alert kinds recorded by the desk.
const (
	AlertDrift     = "drift"
	AlertRetention = "retention"
	AlertGap       = "gap"
)

// DeskLimits bounds one audit anchor desk. MaxSegments bounds the segment
// count, MaxSegmentEntries the entries of one segment, MaxEntries the entries
// of the whole desk, MaxPayloadBytes one payload and MaxAlerts the alert
// tickets.
type DeskLimits struct {
	MaxSegments         int
	MaxEntries          int
	MaxSegmentEntries   int
	MaxPayloadBytes     int
	MaxAlerts           int
	MaxComparePerAppend int
}

// SegmentView is the externally visible state of one audit segment.
type SegmentView struct {
	SegmentID  uint64
	Generation uint64
	Entries    int
	FirstSeq   uint64
	LastSeq    uint64
	State      string
}

// EntryView is the externally visible state of one audit entry.
type EntryView struct {
	Seq          uint64
	Segment      uint64
	Generation   uint64
	Operator     string
	Verb         string
	PayloadBytes int
	Digest       string
}

// AnchorView is the externally visible state of one anchor checkpoint.
type AnchorView struct {
	Generation     uint64
	SegmentID      uint64
	Entries        int
	RootDigest     string
	PreviousDigest string
	LastSeq        uint64
}

// AlertView is the externally visible state of one drift alert ticket.
type AlertView struct {
	AlertID        uint64
	Kind           string
	SegmentID      uint64
	AnchorGen      uint64
	State          string
	EvidenceDigest string
	Operator       string
}

// DeskStats counts the activity of one desk. HeadSeq is the sequence of the
// last accepted entry and PayloadBytes the accepted payload total.
type DeskStats struct {
	Segments     int
	Entries      int
	Anchors      int
	Alerts       int
	Appends      int64
	Rejected     int64
	Drifts       int64
	Acknowledged int64
	Closed       int64
	PayloadBytes int64
	HeadSeq      uint64
}

// segmentEntry keeps one audit segment.
type segmentEntry struct {
	view       SegmentView
	rootDigest string
}

// entryEntry keeps one chained audit entry.
type entryEntry struct {
	view EntryView
}

// anchorEntry keeps one anchor checkpoint.
type anchorEntry struct {
	view AnchorView
}

// alertEntry keeps one drift alert ticket.
type alertEntry struct {
	view AlertView
}

// AuditAnchorDesk chains audit entries into segments, seals each closed
// segment with an anchor checkpoint and raises alert tickets when anchored
// segments receive late writes.
type AuditAnchorDesk struct {
	cfg DeskLimits

	mu            sync.Mutex
	anchorGen     uint64
	payloadBudget int
	payloadBytes  int64
	nextSeq       uint64
	segments      []*segmentEntry
	bySegment     map[uint64]*segmentEntry
	entries       []*entryEntry
	bySeq         map[uint64]*entryEntry
	anchors       []*anchorEntry
	byAnchor      map[uint64]*anchorEntry
	current       *segmentEntry
	alerts        []*alertEntry
	byAlert       map[uint64]*alertEntry
	openAlertKey  map[string]uint64
	stats         DeskStats
}

// NewAuditAnchorDesk builds an empty desk with the given bounds.
func NewAuditAnchorDesk(cfg DeskLimits) *AuditAnchorDesk {
	return &AuditAnchorDesk{
		cfg:           cfg,
		anchorGen:     0,
		payloadBudget: cfg.MaxPayloadBytes,
		nextSeq:       1,
		bySegment:     make(map[uint64]*segmentEntry),
		bySeq:         make(map[uint64]*entryEntry),
		byAnchor:      make(map[uint64]*anchorEntry),
		byAlert:       make(map[uint64]*alertEntry),
		openAlertKey:  make(map[string]uint64),
	}
}

// ApplyRules replaces the bounds of the desk.
func (d *AuditAnchorDesk) ApplyRules(cfg DeskLimits) error {
	return errNotImplemented
}

// Rules returns the bounds the desk was built with.
func (d *AuditAnchorDesk) Rules() DeskLimits {
	return d.cfg
}

// SetPayloadBudget replaces the desk-wide accepted payload budget.
func (d *AuditAnchorDesk) SetPayloadBudget(bytes int) error {
	return errNotImplemented
}

// PayloadUsage reports the accepted payload total and the committed budget.
func (d *AuditAnchorDesk) PayloadUsage() (int64, int) {
	return 0, 0
}

// OpenSegment starts the next audit segment at the current anchor
// generation.
func (d *AuditAnchorDesk) OpenSegment(segmentID uint64) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// SegmentInfo reports the public view of one segment.
func (d *AuditAnchorDesk) SegmentInfo(segmentID uint64) (SegmentView, bool) {
	return SegmentView{}, false
}

// ListSegments reports every segment in segment order.
func (d *AuditAnchorDesk) ListSegments() []SegmentView {
	return nil
}

// EntryCount reports how many audit entries the desk holds.
func (d *AuditAnchorDesk) EntryCount() int {
	return 0
}

// NextSeq reports the sequence the next appended entry will use.
func (d *AuditAnchorDesk) NextSeq() uint64 {
	return 0
}
