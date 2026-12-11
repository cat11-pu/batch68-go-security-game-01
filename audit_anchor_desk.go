package task

import (
	"errors"
	"sync"
)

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
	root       [32]byte
}

// entryEntry keeps one chained audit entry.
type entryEntry struct {
	view        EntryView
	payloadHash [32]byte
	digest      [32]byte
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
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validLimits(cfg) {
		d.stats.Rejected++
		return ErrInvalidArgument
	}
	d.cfg = cfg
	d.payloadBudget = cfg.MaxPayloadBytes
	return nil
}

// Rules returns the bounds the desk was built with.
func (d *AuditAnchorDesk) Rules() DeskLimits {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// SetPayloadBudget replaces the desk-wide accepted payload budget.
func (d *AuditAnchorDesk) SetPayloadBudget(bytes int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if bytes <= 0 {
		d.stats.Rejected++
		return ErrInvalidArgument
	}
	d.payloadBudget = bytes
	return nil
}

// PayloadUsage reports the accepted payload total and the committed budget.
func (d *AuditAnchorDesk) PayloadUsage() (int64, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.payloadBytes, d.payloadBudget
}

// OpenSegment starts the next audit segment at the current anchor
// generation.
func (d *AuditAnchorDesk) OpenSegment(segmentID uint64) (SegmentView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if segmentID == 0 {
		d.stats.Rejected++
		return SegmentView{}, ErrInvalidArgument
	}
	if _, ok := d.bySegment[segmentID]; ok {
		d.stats.Rejected++
		return SegmentView{}, ErrSegmentExists
	}
	if d.current != nil && d.current.view.State == SegmentOpen {
		d.stats.Rejected++
		return SegmentView{}, ErrSegmentOpen
	}
	if segmentID != uint64(len(d.segments)+1) {
		d.stats.Rejected++
		return SegmentView{}, ErrSegmentOrder
	}
	if len(d.segments) >= d.cfg.MaxSegments {
		d.stats.Rejected++
		return SegmentView{}, ErrSegmentCap
	}
	segment := &segmentEntry{view: SegmentView{
		SegmentID:  segmentID,
		Generation: segmentID,
		State:      SegmentOpen,
	}}
	d.segments = append(d.segments, segment)
	d.bySegment[segmentID] = segment
	d.current = segment
	d.stats.Segments = len(d.segments)
	return segment.view, nil
}

// SegmentInfo reports the public view of one segment.
func (d *AuditAnchorDesk) SegmentInfo(segmentID uint64) (SegmentView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	segment, ok := d.bySegment[segmentID]
	if !ok {
		return SegmentView{}, false
	}
	return segment.view, true
}

// ListSegments reports every segment in segment order.
func (d *AuditAnchorDesk) ListSegments() []SegmentView {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]SegmentView, len(d.segments))
	for i, segment := range d.segments {
		out[i] = segment.view
	}
	return out
}

// EntryCount reports how many audit entries the desk holds.
func (d *AuditAnchorDesk) EntryCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.entries)
}

// NextSeq reports the sequence the next appended entry will use.
func (d *AuditAnchorDesk) NextSeq() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.nextSeq
}

func validLimits(cfg DeskLimits) bool {
	return cfg.MaxSegments > 0 &&
		cfg.MaxEntries > 0 &&
		cfg.MaxSegmentEntries > 0 &&
		cfg.MaxPayloadBytes > 0 &&
		cfg.MaxAlerts > 0 &&
		cfg.MaxComparePerAppend > 0
}
