package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while appending events, moving cursors, exporting pages
// and restoring a snapshot.
var (
	ErrInvalidEvent     = errors.New("audit export cursor: invalid event")
	ErrEventUnknown     = errors.New("audit export cursor: event not searchable")
	ErrInvalidCursor    = errors.New("audit export cursor: invalid cursor")
	ErrCursorExists     = errors.New("audit export cursor: cursor already exists")
	ErrCursorUnknown    = errors.New("audit export cursor: cursor not found")
	ErrCursorConflict   = errors.New("audit export cursor: cursor position conflict")
	ErrCursorStale      = errors.New("audit export cursor: cursor fell behind retained events")
	ErrPositionAhead    = errors.New("audit export cursor: cursor advance beyond the latest event")
	ErrInvalidAdvance   = errors.New("audit export cursor: invalid advance")
	ErrInvalidExport    = errors.New("audit export cursor: invalid export")
	ErrExportUnknown    = errors.New("audit export cursor: export session not found")
	ErrExportClosed     = errors.New("audit export cursor: export session already closed")
	ErrExportActive     = errors.New("audit export cursor: cursor has an active export")
	ErrQuotaExceeded    = errors.New("audit export cursor: quota exceeded")
	ErrBudgetBelowUsage = errors.New("audit export cursor: ceiling below current usage")
	ErrBadConfig        = errors.New("audit export cursor: invalid configuration")
	ErrBadSnapshot      = errors.New("audit export cursor: malformed snapshot")
	ErrInconsistent     = errors.New("audit export cursor: internal accounting inconsistent")
)

// Event, cursor, export and retention bounds.
const (
	MaxPayloadLength    = 4096
	MaxCursorNameLength = 128

	DefaultSegmentSpan      = 1024
	MaxSegmentSpan          = 65536
	DefaultRetainSegments   = 16
	MinRetainSegments       = 2
	MaxRetainSegments       = 1024
	DefaultMaxEvents        = 200000
	MaxEventCeiling         = 1000000
	DefaultMaxCursors       = 4096
	MaxCursorCeiling        = 65536
	DefaultMaxActiveExports = 1024
	MaxActiveExportCeiling  = 65536
	DefaultMaxPageSize      = 500
	MaxPageSizeCeiling      = 10000
	DefaultExportPageSize   = 100
)

// Config bounds one audit export ledger. SegmentSpan is the number of events
// that fills one segment and seals it. RetainSegments is the number of sealed
// segments that stay searchable; older sealed segments are retired as whole
// units. MaxEvents is the hard ceiling on searchable events and is raised to
// at least SegmentSpan. MaxCursors bounds the number of named cursors.
// MaxActiveExports bounds the number of export sessions that are open at the
// same time. MaxPageSize is the largest accepted page size. A zero value is
// replaced by the documented default; the constructor clips a value outside
// the hard bounds, while Configure rejects it.
type Config struct {
	SegmentSpan      int
	RetainSegments   int
	MaxEvents        int
	MaxCursors       int
	MaxActiveExports int
	MaxPageSize      int
}

// Event is one retained audit event. Sequence is the ledger-wide append order
// starting at one.
type Event struct {
	Sequence uint64
	Payload  string
}

// EventStamp is returned by Append. Segment is the segment that holds the
// new event and Retired is the number of events that stopped being searchable
// while recording it.
type EventStamp struct {
	Sequence uint64
	Segment  uint64
	Retired  int
}

// BatchStamp summarizes one AppendBatch call. Retired is the total number of
// events that stopped being searchable while applying the batch.
type BatchStamp struct {
	Applied       int
	Retired       int
	FirstSequence uint64
	LastSequence  uint64
}

// CursorStamp is the externally visible state of one named cursor. Position
// is the last exported or advanced sequence; Pages and Exported count the
// pages and events this cursor has exported; Resets counts successful resets;
// ActiveExports is the number of open export sessions on this cursor.
type CursorStamp struct {
	Name          string
	Position      uint64
	Pages         uint64
	Exported      uint64
	Resets        uint64
	ActiveExports int
}

// CursorAdvance is returned by AdvanceCursor. From and To are the positions
// before and after the move, Advanced is To-From.
type CursorAdvance struct {
	Name     string
	From     uint64
	To       uint64
	Advanced int
}

// CursorPage is a read-only view of the events that follow one cursor.
// Position is the cursor position at the time of the call; Done reports that
// no event after the cursor is currently available.
type CursorPage struct {
	Name     string
	Position uint64
	Events   []Event
	Done     bool
}

// ExportSummary describes one export session. PageSize is the requested page
// size, Pages and Exported count completed pages and events, Active reports
// whether the session still accepts NextPage calls and StartedAt is the
// latest event sequence when the session was opened.
type ExportSummary struct {
	ID        string
	Cursor    string
	PageSize  int
	Pages     int
	Exported  int
	Active    bool
	StartedAt uint64
}

// ExportPage is one page returned by NextPage. Page is the one-based page
// number, Position is the cursor position after the page was exported and
// Done reports that no further event is currently available.
type ExportPage struct {
	ID       string
	Cursor   string
	Events   []Event
	Page     int
	Position uint64
	Done     bool
}

// Stats is a point-in-time counter and gauge view of one ledger.
type Stats struct {
	Appended       uint64
	Rejected       uint64
	Retired        uint64
	CursorsCreated uint64
	CursorsRetired uint64
	ExportsStarted uint64
	ExportsClosed  uint64
	Pages          uint64
	Exported       uint64
	Advances       uint64
	Resets         uint64
	Reads          uint64
	LatestSequence uint64
	Live           int
	Cursors        int
	Exports        int
	ActiveExports  int
	Capacity       int
}

// storedEvent is one retained event with the segment that owns it.
type storedEvent struct {
	sequence uint64
	segment  uint64
	payload  string
}

// cursorState is the mutable state behind one named cursor.
type cursorState struct {
	name          string
	position      uint64
	pages         uint64
	exported      uint64
	resets        uint64
	activeExports int
}

// exportState is one export session.
type exportState struct {
	id        string
	cursor    string
	pageSize  int
	pages     int
	exported  int
	active    bool
	startedAt uint64
}

// AuditExportLedger owns the retained audit events, the segment index over
// them, the named cursors and the export sessions. Events, cursors and
// sessions share one event sequence, one event ceiling, one cursor ceiling
// and one active-export ceiling. An export page reads from the segment index
// and advances its cursor in the same step, so a page that was returned is
// never returned again by that cursor.
type AuditExportLedger struct {
	mu         sync.Mutex
	cfg        Config
	events     []storedEvent
	oldest     uint64
	latest     uint64
	cursors    map[string]*cursorState
	exports    map[string]*exportState
	exportIDs  []string
	nextExport uint64
	stats      Stats
}

// NewAuditExportLedger returns a ready ledger. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewAuditExportLedger(cfg Config) *AuditExportLedger {
	cfg = normalizeExportConfig(cfg)
	return &AuditExportLedger{
		cfg:     cfg,
		cursors: make(map[string]*cursorState),
		exports: make(map[string]*exportState),
	}
}

// Config returns the effective configuration of the ledger.
func (l *AuditExportLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. An event ceiling below the current searchable
// count, a cursor ceiling below the current cursor count or an active-export
// ceiling below the current open session count is rejected with
// ErrBudgetBelowUsage; the existing events, cursors and sessions are kept on
// success.
func (l *AuditExportLedger) Configure(cfg Config) error {
	if err := validateExportConfig(cfg); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if cfg.MaxEvents < len(l.events) {
		return ErrBudgetBelowUsage
	}
	if cfg.MaxCursors < len(l.cursors) {
		return ErrBudgetBelowUsage
	}
	active := 0
	for _, session := range l.exports {
		if session.active {
			active++
		}
	}
	if cfg.MaxActiveExports < active {
		return ErrBudgetBelowUsage
	}
	l.cfg = cfg
	return nil
}

// Append validates and records one audit event. A payload that is empty or
// longer than MaxPayloadLength is rejected with ErrInvalidEvent. The new
// event takes the next sequence, lands in the segment that covers that
// sequence and seals the segment when it becomes full. Sealing the
// RetainSegments+1-th sealed segment, or recording above MaxEvents, retires
// the oldest sealed segment as a whole; its events stop being searchable.
// When the live ceiling can no longer be respected the call is rejected with
// ErrQuotaExceeded and nothing is recorded.
func (l *AuditExportLedger) Append(payload string) (EventStamp, error) {
	if len(payload) == 0 || len(payload) > MaxPayloadLength {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return EventStamp{}, ErrInvalidEvent
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	sequence := l.latest + 1
	segment := segmentOf(sequence, l.cfg.SegmentSpan)
	l.events = append(l.events, storedEvent{sequence: sequence, segment: segment, payload: payload})
	l.latest = sequence
	l.stats.Appended++

	retired, err := l.applyRetentionLocked()
	if err != nil {
		l.events = l.events[:len(l.events)-1]
		l.latest = sequence - 1
		l.stats.Appended--
		l.stats.Rejected++
		return EventStamp{}, err
	}
	if len(l.events) > 0 {
		l.oldest = l.events[0].sequence
	} else {
		l.oldest = 0
	}
	return EventStamp{Sequence: sequence, Segment: segment, Retired: retired}, nil
}

// AppendBatch validates the whole batch before recording anything. A payload
// that is empty or too long, or an empty batch, rejects the entire batch with
// ErrInvalidEvent and leaves the ledger unchanged. Otherwise the payloads are
// recorded in order and the returned stamp reports the applied count, the
// number of retired events and the first and last sequence.
func (l *AuditExportLedger) AppendBatch(payloads []string) (BatchStamp, error) {
	if len(payloads) == 0 {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return BatchStamp{}, ErrInvalidEvent
	}
	for _, payload := range payloads {
		if len(payload) == 0 || len(payload) > MaxPayloadLength {
			l.mu.Lock()
			l.stats.Rejected++
			l.mu.Unlock()
			return BatchStamp{}, ErrInvalidEvent
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	checkpoint := l.checkpointLocked()
	first := l.latest + 1
	totalRetired := 0
	for _, payload := range payloads {
		sequence := l.latest + 1
		segment := segmentOf(sequence, l.cfg.SegmentSpan)
		l.events = append(l.events, storedEvent{sequence: sequence, segment: segment, payload: payload})
		l.latest = sequence
		l.stats.Appended++
		retired, err := l.applyRetentionLocked()
		if err != nil {
			l.restoreCheckpointLocked(checkpoint)
			l.stats.Rejected++
			return BatchStamp{}, err
		}
		totalRetired += retired
	}
	if len(l.events) > 0 {
		l.oldest = l.events[0].sequence
	} else {
		l.oldest = 0
	}
	return BatchStamp{
		Applied:       len(payloads),
		Retired:       totalRetired,
		FirstSequence: first,
		LastSequence:  l.latest,
	}, nil
}

// Event returns one searchable event by sequence after exactly one index
// lookup. A sequence that was never issued or was already retired is rejected
// with ErrEventUnknown.
func (l *AuditExportLedger) Event(sequence uint64) (Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if sequence == 0 || sequence < l.oldest || sequence > l.latest {
		return Event{}, ErrEventUnknown
	}
	index := int(sequence - l.oldest)
	if index >= len(l.events) || l.events[index].sequence != sequence {
		return Event{}, ErrEventUnknown
	}
	stored := l.events[index]
	return Event{Sequence: stored.sequence, Payload: stored.payload}, nil
}

// OldestSequence returns the sequence of the oldest searchable event, or zero
// when no event is searchable.
func (l *AuditExportLedger) OldestSequence() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.oldest
}

// LatestSequence returns the sequence of the last appended event, or zero when
// no event was appended.
func (l *AuditExportLedger) LatestSequence() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.latest
}

// CreateCursor creates one named cursor at the current end of the event
// stream. A name that is empty or longer than MaxCursorNameLength is rejected
// with ErrInvalidCursor; a repeated name with ErrCursorExists; creation above
// the cursor ceiling with ErrQuotaExceeded.
func (l *AuditExportLedger) CreateCursor(name string) (CursorStamp, error) {
	if len(name) == 0 || len(name) > MaxCursorNameLength {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return CursorStamp{}, ErrInvalidCursor
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.cursors[name]; exists {
		l.stats.Rejected++
		return CursorStamp{}, ErrCursorExists
	}
	if len(l.cursors) >= l.cfg.MaxCursors {
		l.stats.Rejected++
		return CursorStamp{}, ErrQuotaExceeded
	}
	cursor := &cursorState{name: name, position: l.latest}
	l.cursors[name] = cursor
	l.stats.CursorsCreated++
	return l.stampLocked(cursor), nil
}

// AdvanceCursor moves one cursor forward by count events. The caller's
// expected position must equal the current position, otherwise the call is
// rejected with ErrCursorConflict; count must be positive
// (ErrInvalidAdvance) and may not move past the latest event
// (ErrPositionAhead). The position check and the write happen in one step.
func (l *AuditExportLedger) AdvanceCursor(name string, expectedPosition uint64, count int) (CursorAdvance, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cursor, ok := l.cursors[name]
	if !ok {
		return CursorAdvance{}, ErrCursorUnknown
	}
	if cursor.position != expectedPosition {
		return CursorAdvance{}, ErrCursorConflict
	}
	if count <= 0 {
		return CursorAdvance{}, ErrInvalidAdvance
	}
	target := cursor.position + uint64(count)
	if target > l.latest {
		return CursorAdvance{}, ErrPositionAhead
	}
	from := cursor.position
	cursor.position = target
	l.stats.Advances++
	return CursorAdvance{Name: name, From: from, To: target, Advanced: count}, nil
}

// PeekEvents reads up to limit events after one cursor without moving it. A
// limit below one returns an empty page. A cursor that fell behind the oldest
// searchable event is rejected with ErrCursorStale. The page is served from
// the segment index without scanning or sorting the whole event stream.
func (l *AuditExportLedger) PeekEvents(name string, limit int) (CursorPage, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cursor, ok := l.cursors[name]
	if !ok {
		return CursorPage{}, ErrCursorUnknown
	}
	if len(l.events) > 0 && cursor.position < l.oldest-1 {
		return CursorPage{}, ErrCursorStale
	}
	page := CursorPage{Name: name, Position: cursor.position, Events: []Event{}, Done: true}
	if limit <= 0 {
		return page, nil
	}
	start := int(cursor.position + 1 - l.oldest)
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > len(l.events) {
		end = len(l.events)
	}
	if start < end {
		page.Events = make([]Event, 0, end-start)
		for i := start; i < end; i++ {
			page.Events = append(page.Events, Event{Sequence: l.events[i].sequence, Payload: l.events[i].payload})
		}
	}
	page.Done = end >= len(l.events)
	l.stats.Reads++
	return page, nil
}

// CursorReport returns the current stamp of one named cursor.
func (l *AuditExportLedger) CursorReport(name string) (CursorStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cursor, ok := l.cursors[name]
	if !ok {
		return CursorStamp{}, ErrCursorUnknown
	}
	return l.stampLocked(cursor), nil
}

// ListCursors lists cursor stamps ordered by name ascending, up to limit
// entries. A limit below one returns an empty list.
func (l *AuditExportLedger) ListCursors(limit int) ([]CursorStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	stamps := make([]CursorStamp, 0, len(l.cursors))
	if limit <= 0 {
		return stamps, nil
	}
	for _, name := range l.cursorNames() {
		if len(stamps) >= limit {
			break
		}
		stamps = append(stamps, l.stampLocked(l.cursors[name]))
	}
	return stamps, nil
}

// ResetCursor moves one cursor back to the position just before the oldest
// searchable event after checking the expected position (ErrCursorConflict).
// A cursor with an active export session is rejected with ErrExportActive. The
// reset counter advances by one; the cursor position and the counter change
// together.
func (l *AuditExportLedger) ResetCursor(name string, expectedPosition uint64) (CursorStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cursor, ok := l.cursors[name]
	if !ok {
		return CursorStamp{}, ErrCursorUnknown
	}
	if cursor.position != expectedPosition {
		return CursorStamp{}, ErrCursorConflict
	}
	if cursor.activeExports > 0 {
		return CursorStamp{}, ErrExportActive
	}
	target := l.oldest - 1
	if l.oldest == 0 {
		target = 0
	}
	cursor.position = target
	cursor.resets++
	l.stats.Resets++
	return l.stampLocked(cursor), nil
}

// RetireCursor removes one named cursor after checking the expected position
// and rejects a cursor with an active export session with ErrExportActive.
// The return value is the number of events after the cursor that remain
// unexported; the cursor and its counters are removed in the same step.
func (l *AuditExportLedger) RetireCursor(name string, expectedPosition uint64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cursor, ok := l.cursors[name]
	if !ok {
		return 0, ErrCursorUnknown
	}
	if cursor.position != expectedPosition {
		return 0, ErrCursorConflict
	}
	if cursor.activeExports > 0 {
		return 0, ErrExportActive
	}
	remaining := 0
	if cursor.position < l.latest {
		remaining = int(l.latest - cursor.position)
	}
	delete(l.cursors, name)
	l.stats.CursorsRetired++
	return remaining, nil
}

// BeginExport opens one export session pinned to a cursor and a page size. An
// unknown cursor is rejected with ErrCursorUnknown, a second session on the
// same cursor with ErrExportActive, a page size outside one to MaxPageSize
// with ErrInvalidExport and a session above the active-export ceiling with
// ErrQuotaExceeded. The session starts at the cursor's current position.
func (l *AuditExportLedger) BeginExport(cursorName string, pageSize int) (ExportSummary, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cursor, ok := l.cursors[cursorName]
	if !ok {
		return ExportSummary{}, ErrCursorUnknown
	}
	if pageSize < 1 || pageSize > l.cfg.MaxPageSize {
		l.stats.Rejected++
		return ExportSummary{}, ErrInvalidExport
	}
	if cursor.activeExports > 0 {
		l.stats.Rejected++
		return ExportSummary{}, ErrExportActive
	}
	if l.activeExportsLocked() >= l.cfg.MaxActiveExports {
		l.stats.Rejected++
		return ExportSummary{}, ErrQuotaExceeded
	}
	l.nextExport++
	session := &exportState{
		id:        exportID(l.nextExport),
		cursor:    cursorName,
		pageSize:  pageSize,
		active:    true,
		startedAt: l.latest,
	}
	l.exports[session.id] = session
	l.exportIDs = append(l.exportIDs, session.id)
	cursor.activeExports++
	l.stats.ExportsStarted++
	return l.summaryLocked(session), nil
}

// NextPage exports the next page of one session. The events after the cursor
// are read from the segment index and the cursor position, the session page
// count and the exported count advance in the same step, so the same page is
// never returned twice by one cursor. An unknown session is rejected with
// ErrExportUnknown and a closed session with ErrExportClosed. A cursor that
// fell behind the oldest searchable event is rejected with ErrCursorStale.
func (l *AuditExportLedger) NextPage(sessionID string) (ExportPage, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	session, ok := l.exports[sessionID]
	if !ok {
		return ExportPage{}, ErrExportUnknown
	}
	if !session.active {
		return ExportPage{}, ErrExportClosed
	}
	cursor, ok := l.cursors[session.cursor]
	if !ok {
		return ExportPage{}, ErrCursorUnknown
	}
	if len(l.events) > 0 && cursor.position < l.oldest-1 {
		return ExportPage{}, ErrCursorStale
	}

	start := int(cursor.position + 1 - l.oldest)
	if start < 0 {
		start = 0
	}
	end := start + session.pageSize
	if end > len(l.events) {
		end = len(l.events)
	}
	events := make([]Event, 0)
	if start < end {
		events = make([]Event, 0, end-start)
		for i := start; i < end; i++ {
			events = append(events, Event{Sequence: l.events[i].sequence, Payload: l.events[i].payload})
		}
		cursor.position = l.events[end-1].sequence
		cursor.pages++
		cursor.exported += uint64(len(events))
		session.pages++
		session.exported += len(events)
		l.stats.Pages++
		l.stats.Exported += uint64(len(events))
	}
	l.stats.Reads++
	return ExportPage{
		ID:       session.id,
		Cursor:   session.cursor,
		Events:   events,
		Page:     session.pages,
		Position: cursor.position,
		Done:     end >= len(l.events),
	}, nil
}

// CloseExport closes one open session and returns its final summary. An
// unknown session is rejected with ErrExportUnknown and an already closed
// session with ErrExportClosed. The session becomes inactive and the cursor's
// active-export count falls in the same step.
func (l *AuditExportLedger) CloseExport(sessionID string) (ExportSummary, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	session, ok := l.exports[sessionID]
	if !ok {
		return ExportSummary{}, ErrExportUnknown
	}
	if !session.active {
		return ExportSummary{}, ErrExportClosed
	}
	session.active = false
	if cursor, ok := l.cursors[session.cursor]; ok {
		cursor.activeExports--
	}
	l.stats.ExportsClosed++
	return l.summaryLocked(session), nil
}

// ExportReport returns the summary of one open or closed session.
func (l *AuditExportLedger) ExportReport(sessionID string) (ExportSummary, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	session, ok := l.exports[sessionID]
	if !ok {
		return ExportSummary{}, ErrExportUnknown
	}
	return l.summaryLocked(session), nil
}

// RecentExports lists session summaries newest first, up to limit entries. A
// limit below one returns an empty list.
func (l *AuditExportLedger) RecentExports(limit int) ([]ExportSummary, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	summaries := make([]ExportSummary, 0, len(l.exportIDs))
	if limit <= 0 {
		return summaries, nil
	}
	for i := len(l.exportIDs) - 1; i >= 0 && len(summaries) < limit; i-- {
		summaries = append(summaries, l.summaryLocked(l.exports[l.exportIDs[i]]))
	}
	return summaries, nil
}

// EventCount returns the number of searchable events.
func (l *AuditExportLedger) EventCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.events)
}

// CursorCount returns the number of named cursors.
func (l *AuditExportLedger) CursorCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.cursors)
}

// ExportCount returns the number of export sessions, open and closed.
func (l *AuditExportLedger) ExportCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.exports)
}

// Capacity returns the effective event ceiling of the ledger.
func (l *AuditExportLedger) Capacity() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.MaxEvents
}

// Stats returns the counters and current gauges of the ledger. Reads counts
// the cursor reads and exported pages served from the segment index.
func (l *AuditExportLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.LatestSequence = l.latest
	stats.Live = len(l.events)
	stats.Cursors = len(l.cursors)
	stats.Exports = len(l.exports)
	stats.ActiveExports = 0
	for _, session := range l.exports {
		if session.active {
			stats.ActiveExports++
		}
	}
	stats.Capacity = l.cfg.MaxEvents
	return stats
}

// Verify checks that the event stream, the segment retention boundary, the
// cursor table and the export sessions agree with each other: sequences are
// contiguous inside the retained range, every cursor position lies between
// the oldest searchable sequence minus one and the latest sequence, every
// session references an existing cursor and its page arithmetic equals its
// exported count, and the gauges match the stored state. Any disagreement is
// reported as ErrInconsistent.
func (l *AuditExportLedger) Verify() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.verifyLocked()
}

// Snapshot returns one opaque, self-contained image of the ledger: the
// effective configuration, the retained events, the oldest and latest
// sequences, every cursor with its counters, every export session and the
// counters. A ledger restored from the image answers every read and continues
// every cursor and export exactly like the source ledger.
func (l *AuditExportLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	image := snapshotImage{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Config:     l.cfg,
		Oldest:     l.oldest,
		Latest:     l.latest,
		NextExport: l.nextExport,
		Stats:      l.stats,
	}
	image.Events = make([]snapshotEvent, len(l.events))
	for i, stored := range l.events {
		image.Events[i] = snapshotEvent{Sequence: stored.sequence, Segment: stored.segment, Payload: stored.payload}
	}
	for _, name := range l.cursorNames() {
		cursor := l.cursors[name]
		image.Cursors = append(image.Cursors, snapshotCursor{
			Name:          cursor.name,
			Position:      cursor.position,
			Pages:         cursor.pages,
			Exported:      cursor.exported,
			Resets:        cursor.resets,
			ActiveExports: cursor.activeExports,
		})
	}
	for _, id := range l.exportIDs {
		session := l.exports[id]
		image.Exports = append(image.Exports, snapshotExport{
			ID:        session.id,
			Cursor:    session.cursor,
			PageSize:  session.pageSize,
			Pages:     session.pages,
			Exported:  session.exported,
			Active:    session.active,
			StartedAt: session.startedAt,
		})
	}
	return json.Marshal(&image)
}

// Restore validates a snapshot in full and only then replaces the ledger
// state. A nil, truncated, corrupted or internally inconsistent image is
// rejected with ErrBadSnapshot and leaves the ledger unchanged.
func (l *AuditExportLedger) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var image snapshotImage
	if err := json.Unmarshal(data, &image); err != nil {
		return ErrBadSnapshot
	}
	if image.Magic != snapshotMagic || image.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateExportConfig(image.Config); err != nil {
		return ErrBadSnapshot
	}

	events := make([]storedEvent, len(image.Events))
	for i, snap := range image.Events {
		if len(snap.Payload) == 0 || len(snap.Payload) > MaxPayloadLength {
			return ErrBadSnapshot
		}
		events[i] = storedEvent{sequence: snap.Sequence, segment: snap.Segment, payload: snap.Payload}
	}
	var oldest, latest uint64
	if len(events) > 0 {
		oldest = events[0].sequence
		for i, stored := range events {
			want := oldest + uint64(i)
			if stored.sequence != want {
				return ErrBadSnapshot
			}
			if stored.segment != segmentOf(stored.sequence, image.Config.SegmentSpan) {
				return ErrBadSnapshot
			}
		}
		latest = events[len(events)-1].sequence
	}
	if oldest != image.Oldest || latest != image.Latest {
		return ErrBadSnapshot
	}

	cursors := make(map[string]*cursorState, len(image.Cursors))
	for _, snap := range image.Cursors {
		if len(snap.Name) == 0 || len(snap.Name) > MaxCursorNameLength {
			return ErrBadSnapshot
		}
		if _, exists := cursors[snap.Name]; exists {
			return ErrBadSnapshot
		}
		if snap.Position > latest {
			return ErrBadSnapshot
		}
		if snap.ActiveExports < 0 {
			return ErrBadSnapshot
		}
		cursors[snap.Name] = &cursorState{
			name:          snap.Name,
			position:      snap.Position,
			pages:         snap.Pages,
			exported:      snap.Exported,
			resets:        snap.Resets,
			activeExports: snap.ActiveExports,
		}
	}
	if len(cursors) > image.Config.MaxCursors {
		return ErrBadSnapshot
	}

	exports := make(map[string]*exportState, len(image.Exports))
	exportIDs := make([]string, 0, len(image.Exports))
	active := 0
	for i, snap := range image.Exports {
		if snap.ID != exportID(uint64(i)+1) {
			return ErrBadSnapshot
		}
		if _, exists := exports[snap.ID]; exists {
			return ErrBadSnapshot
		}
		_, ok := cursors[snap.Cursor]
		if !ok {
			return ErrBadSnapshot
		}
		if snap.PageSize < 1 || snap.PageSize > image.Config.MaxPageSize {
			return ErrBadSnapshot
		}
		if snap.Pages < 0 || snap.Exported < 0 {
			return ErrBadSnapshot
		}
		if snap.Active {
			active++
		}
		exports[snap.ID] = &exportState{
			id:        snap.ID,
			cursor:    snap.Cursor,
			pageSize:  snap.PageSize,
			pages:     snap.Pages,
			exported:  snap.Exported,
			active:    snap.Active,
			startedAt: snap.StartedAt,
		}
		exportIDs = append(exportIDs, snap.ID)
	}
	if active > image.Config.MaxActiveExports || len(exports) > 0 && image.NextExport != uint64(len(exports)) {
		return ErrBadSnapshot
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = image.Config
	l.events = events
	l.oldest = oldest
	l.latest = latest
	l.cursors = cursors
	l.exports = exports
	l.exportIDs = exportIDs
	l.nextExport = image.NextExport
	l.stats = image.Stats
	return nil
}

// normalizeExportConfig clips a configuration into the documented bounds.
func normalizeExportConfig(cfg Config) Config {
	if cfg.SegmentSpan <= 0 {
		cfg.SegmentSpan = DefaultSegmentSpan
	}
	if cfg.SegmentSpan > MaxSegmentSpan {
		cfg.SegmentSpan = MaxSegmentSpan
	}
	if cfg.RetainSegments <= 0 {
		cfg.RetainSegments = DefaultRetainSegments
	}
	if cfg.RetainSegments < MinRetainSegments {
		cfg.RetainSegments = MinRetainSegments
	}
	if cfg.RetainSegments > MaxRetainSegments {
		cfg.RetainSegments = MaxRetainSegments
	}
	if cfg.MaxEvents <= 0 {
		cfg.MaxEvents = DefaultMaxEvents
	}
	if cfg.MaxEvents > MaxEventCeiling {
		cfg.MaxEvents = MaxEventCeiling
	}
	if cfg.MaxEvents < cfg.SegmentSpan {
		cfg.MaxEvents = cfg.SegmentSpan
	}
	if cfg.MaxCursors <= 0 {
		cfg.MaxCursors = DefaultMaxCursors
	}
	if cfg.MaxCursors > MaxCursorCeiling {
		cfg.MaxCursors = MaxCursorCeiling
	}
	if cfg.MaxActiveExports <= 0 {
		cfg.MaxActiveExports = DefaultMaxActiveExports
	}
	if cfg.MaxActiveExports > MaxActiveExportCeiling {
		cfg.MaxActiveExports = MaxActiveExportCeiling
	}
	if cfg.MaxPageSize <= 0 {
		cfg.MaxPageSize = DefaultMaxPageSize
	}
	if cfg.MaxPageSize > MaxPageSizeCeiling {
		cfg.MaxPageSize = MaxPageSizeCeiling
	}
	return cfg
}

// validateExportConfig reports whether a configuration is inside the hard
// bounds.
func validateExportConfig(cfg Config) error {
	if cfg.SegmentSpan < 1 || cfg.SegmentSpan > MaxSegmentSpan {
		return ErrBadConfig
	}
	if cfg.RetainSegments < MinRetainSegments || cfg.RetainSegments > MaxRetainSegments {
		return ErrBadConfig
	}
	if cfg.MaxEvents < cfg.SegmentSpan || cfg.MaxEvents > MaxEventCeiling {
		return ErrBadConfig
	}
	if cfg.MaxCursors < 1 || cfg.MaxCursors > MaxCursorCeiling {
		return ErrBadConfig
	}
	if cfg.MaxActiveExports < 1 || cfg.MaxActiveExports > MaxActiveExportCeiling {
		return ErrBadConfig
	}
	if cfg.MaxPageSize < 1 || cfg.MaxPageSize > MaxPageSizeCeiling {
		return ErrBadConfig
	}
	return nil
}

// exportID formats the next session identifier. It is kept in one place so
// the identifier sequence is easy to preserve across a snapshot.
func exportID(sequence uint64) string {
	return fmt.Sprintf("export-%d", sequence)
}

// cursorNames returns the known cursor names in ascending order.
func (l *AuditExportLedger) cursorNames() []string {
	names := make([]string, 0, len(l.cursors))
	for name := range l.cursors {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

const (
	snapshotMagic   = "audit-export-ledger"
	snapshotVersion = 1
)

// segmentOf returns the one-based segment that owns a sequence under span.
func segmentOf(sequence uint64, span int) uint64 {
	return (sequence-1)/uint64(span) + 1
}

// applyRetentionLocked retires whole sealed segments while the retained
// window holds more than RetainSegments sealed segments or more than
// MaxEvents searchable events. It returns the number of retired events. The
// event ceiling can only be respected by dropping a sealed segment; if no
// sealed segment is available it reports ErrQuotaExceeded without changing
// the retained slice.
func (l *AuditExportLedger) applyRetentionLocked() (int, error) {
	retired := 0
	for len(l.events) > 0 {
		overCapacity := len(l.events) > l.cfg.MaxEvents
		oldestSegment := l.events[0].segment
		currentSegment := segmentOf(l.latest, l.cfg.SegmentSpan)
		// The oldest retained segment is sealed when a later segment has
		// started, or when its own segment has just been completed.
		oldestIsSealed := oldestSegment < currentSegment ||
			(oldestSegment == currentSegment && l.latest%uint64(l.cfg.SegmentSpan) == 0)
		// Total sealed segments that still occupy the retained window: all
		// globally sealed segments (latest/span) minus the ones already
		// retired (oldestSegment-1, since segments are one-based).
		totalSealed := int(l.latest / uint64(l.cfg.SegmentSpan))
		sealedInWindow := totalSealed - int(oldestSegment-1)
		overRetain := oldestIsSealed && sealedInWindow > l.cfg.RetainSegments
		if !overCapacity && !overRetain {
			break
		}
		if !oldestIsSealed {
			return retired, ErrQuotaExceeded
		}
		drop := 0
		for drop < len(l.events) && l.events[drop].segment == oldestSegment {
			drop++
		}
		remaining := copy(l.events, l.events[drop:])
		for i := remaining; i < len(l.events); i++ {
			l.events[i] = storedEvent{}
		}
		l.events = l.events[:remaining]
		retired += drop
		l.stats.Retired += uint64(drop)
	}
	return retired, nil
}

// eventCheckpoint captures the fields that AppendBatch has to roll back to
// when a late quota failure aborts the whole batch.
type eventCheckpoint struct {
	events   []storedEvent
	oldest   uint64
	latest   uint64
	appended uint64
	retired  uint64
}

func (l *AuditExportLedger) checkpointLocked() eventCheckpoint {
	events := make([]storedEvent, len(l.events))
	copy(events, l.events)
	return eventCheckpoint{
		events:   events,
		oldest:   l.oldest,
		latest:   l.latest,
		appended: l.stats.Appended,
		retired:  l.stats.Retired,
	}
}

func (l *AuditExportLedger) restoreCheckpointLocked(checkpoint eventCheckpoint) {
	l.events = checkpoint.events
	l.oldest = checkpoint.oldest
	l.latest = checkpoint.latest
	l.stats.Appended = checkpoint.appended
	l.stats.Retired = checkpoint.retired
}

func (l *AuditExportLedger) stampLocked(cursor *cursorState) CursorStamp {
	return CursorStamp{
		Name:          cursor.name,
		Position:      cursor.position,
		Pages:         cursor.pages,
		Exported:      cursor.exported,
		Resets:        cursor.resets,
		ActiveExports: cursor.activeExports,
	}
}

func (l *AuditExportLedger) summaryLocked(session *exportState) ExportSummary {
	return ExportSummary{
		ID:        session.id,
		Cursor:    session.cursor,
		PageSize:  session.pageSize,
		Pages:     session.pages,
		Exported:  session.exported,
		Active:    session.active,
		StartedAt: session.startedAt,
	}
}

func (l *AuditExportLedger) activeExportsLocked() int {
	active := 0
	for _, session := range l.exports {
		if session.active {
			active++
		}
	}
	return active
}

// verifyLocked is the shared internal consistency check used by Verify and as
// a guard for restored state.
func (l *AuditExportLedger) verifyLocked() error {
	if len(l.events) > 0 {
		oldest := l.events[0].sequence
		for i, stored := range l.events {
			if stored.sequence != oldest+uint64(i) {
				return ErrInconsistent
			}
			if stored.segment != segmentOf(stored.sequence, l.cfg.SegmentSpan) {
				return ErrInconsistent
			}
		}
		if oldest != l.oldest || l.events[len(l.events)-1].sequence != l.latest {
			return ErrInconsistent
		}
	} else if l.oldest != 0 || l.latest != 0 {
		return ErrInconsistent
	}
	for _, cursor := range l.cursors {
		if cursor.position > l.latest {
			return ErrInconsistent
		}
		if cursor.activeExports < 0 {
			return ErrInconsistent
		}
	}
	active := 0
	for i, id := range l.exportIDs {
		session, ok := l.exports[id]
		if !ok || session.id != exportID(uint64(i)+1) {
			return ErrInconsistent
		}
		if _, ok := l.cursors[session.cursor]; !ok {
			return ErrInconsistent
		}
		if session.active {
			active++
		}
	}
	if active > l.cfg.MaxActiveExports || len(l.cursors) > l.cfg.MaxCursors {
		return ErrInconsistent
	}
	return nil
}

// snapshotImage and its nested DTOs are the on-disk representation of one
// ledger. Every field is exported so encoding/json can round-trip it.
type snapshotImage struct {
	Magic      string           `json:"magic"`
	Version    int              `json:"version"`
	Config     Config           `json:"config"`
	Events     []snapshotEvent  `json:"events"`
	Oldest     uint64           `json:"oldest"`
	Latest     uint64           `json:"latest"`
	Cursors    []snapshotCursor `json:"cursors"`
	Exports    []snapshotExport `json:"exports"`
	NextExport uint64           `json:"next_export"`
	Stats      Stats            `json:"stats"`
}

type snapshotEvent struct {
	Sequence uint64 `json:"sequence"`
	Segment  uint64 `json:"segment"`
	Payload  string `json:"payload"`
}

type snapshotCursor struct {
	Name          string `json:"name"`
	Position      uint64 `json:"position"`
	Pages         uint64 `json:"pages"`
	Exported      uint64 `json:"exported"`
	Resets        uint64 `json:"resets"`
	ActiveExports int    `json:"active_exports"`
}

type snapshotExport struct {
	ID        string `json:"id"`
	Cursor    string `json:"cursor"`
	PageSize  int    `json:"page_size"`
	Pages     int    `json:"pages"`
	Exported  int    `json:"exported"`
	Active    bool   `json:"active"`
	StartedAt uint64 `json:"started_at"`
}
