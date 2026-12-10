package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the archive recall table.
var (
	ErrConfig           = errors.New("invalid archive config")
	ErrArgument         = errors.New("invalid archive argument")
	ErrUnknownSegment   = errors.New("unknown segment")
	ErrDuplicateSegment = errors.New("segment already written")
	ErrSegmentLimit     = errors.New("segment table full")
	ErrArchiveOrder     = errors.New("archive day must move forward")
	ErrNothingToArchive = errors.New("no segment can be archived")
	ErrAlreadyLocal     = errors.New("segment is already local")
	ErrNotArchived      = errors.New("segment is not archived")
	ErrNothingToRecall  = errors.New("no cold segment can be recalled")
	ErrStaleGeneration  = errors.New("stale archive generation")
	ErrRecallLimit      = errors.New("recall batch above the batch budget")
	ErrSnapshot         = errors.New("malformed archive snapshot")
	ErrInvariant        = errors.New("archive table invariant violated")
)

// The two places a segment may live in.
const (
	PlaceLocal = "local"
	PlaceCold  = "cold"
)

// Config bounds one archive recall table.
type Config struct {
	MaxSegments    int // segments the table may hold
	MaxIndex       int // entries the archive index may hold
	MaxRecallBatch int // segments one batch recall may move
	MaxScan        int // entries one operation may inspect
}

// SegmentView reports one segment and the place it currently lives in.
type SegmentView struct {
	ID         string
	Day        uint64
	Bytes      int
	Place      string
	Generation uint64
	Revision   uint64
}

// IndexView reports one entry of the cold archive index.
type IndexView struct {
	ID         string
	Day        uint64
	Generation uint64
}

// QueryReceipt is the outcome of one accepted segment query.
type QueryReceipt struct {
	ID        string
	Day       uint64
	Served    string
	Recalled  bool
	Watermark uint64
	Scanned   int
	Revision  uint64
}

// RecallReceipt is the outcome of one accepted single segment recall.
type RecallReceipt struct {
	ID        string
	Day       uint64
	Place     string
	Watermark uint64
	Local     int
	Cold      int
	Scanned   int
	Revision  uint64
}

// BatchReport describes one accepted batch recall.
type BatchReport struct {
	Recalled   []string
	Generation uint64
	Watermark  uint64
	Local      int
	Cold       int
	Scanned    int
	Revision   uint64
}

// ArchiveReport describes one accepted archive pass.
type ArchiveReport struct {
	Day        uint64
	Moved      int
	Generation uint64
	Local      int
	Cold       int
	Scanned    int
	Revision   uint64
}

// Summary reports the shape of the table.
type Summary struct {
	Segments   int
	Local      int
	Cold       int
	Recalled   int
	Watermark  uint64
	ArchiveDay uint64
	Index      int
	Revision   uint64
}

// Stats counts the activity of one table.
type Stats struct {
	Writes     int64
	Archives   int64
	Queries    int64
	Recalls    int64
	Batches    int64
	Rejected   int64
	Restores   int64
	Segments   int
	Local      int
	Cold       int
	Index      int
	Watermark  uint64
	ArchiveDay uint64
	Scanned    int
	Revision   uint64
}

// segmentRow is one written segment and its current place.
type segmentRow struct {
	id         string
	day        uint64
	bytes      int
	place      string
	generation uint64
	recalled   bool
	revision   uint64
}

// indexRow is one cold copy recorded in the archive index.
type indexRow struct {
	id         string
	day        uint64
	generation uint64
}

// LogArchiveRecall arbitrates the segment table and the archive index. The
// segment table keeps one place, size and generation per segment; the archive
// index keeps the segments that still live only in cold storage, the local
// manifest, the recall watermark and the archive generation. Both sides share
// one segment budget, one index budget, one recall batch budget, one archive
// generation and one set of counters.
type LogArchiveRecall struct {
	cfg Config

	mu                sync.Mutex
	generation        uint64
	archiveGeneration uint64
	archiveDay        uint64
	recallWatermark   uint64
	segments          map[string]*segmentRow
	index             map[string]*indexRow
	stats             Stats
	lastWrite         SegmentView
	lastArchive       ArchiveReport
	lastRecall        RecallReceipt
	lastQuery         QueryReceipt
}

// NewLogArchiveRecall builds a usable, empty table with the given bounds. The
// table starts at generation 0 with an empty archive and a zero watermark.
func NewLogArchiveRecall(cfg Config) *LogArchiveRecall {
	return &LogArchiveRecall{
		cfg:      cfg,
		segments: make(map[string]*segmentRow),
		index:    make(map[string]*indexRow),
	}
}

// Config returns the bounds the table was built with.
func (t *LogArchiveRecall) Config() Config {
	return t.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the segments or index entries already held.
// Configure does not advance the revision.
func (t *LogArchiveRecall) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (t *LogArchiveRecall) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// ArchiveGeneration reports the generation of the archive index. It moves
// forward whenever a segment changes place.
func (t *LogArchiveRecall) ArchiveGeneration() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.archiveGeneration
}

// ArchiveWatermark reports the highest day an archive pass has covered.
func (t *LogArchiveRecall) ArchiveWatermark() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.archiveDay
}

// WriteSegment stores one fresh segment locally. The identifier must be unique,
// the day and the size must be positive and the segment budget must have room.
func (t *LogArchiveRecall) WriteSegment(id string, day uint64, bytes int) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// Segment reports one segment.
func (t *LogArchiveRecall) Segment(id string) (SegmentView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return SegmentView{}, false
}

// Segments lists every segment in ascending identifier order.
func (t *LogArchiveRecall) Segments() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// LocalSegments lists, in ascending day then identifier order, the segments
// that currently live locally.
func (t *LogArchiveRecall) LocalSegments() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ArchivedSegments lists, in ascending day then identifier order, the segments
// that currently live only in cold storage.
func (t *LogArchiveRecall) ArchivedSegments() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ArchiveIndex reports the cold archive index in ascending day then identifier
// order.
func (t *LogArchiveRecall) ArchiveIndex() []IndexView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// ArchivePoint reports one entry of the cold archive index.
func (t *LogArchiveRecall) ArchivePoint(id string) (IndexView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return IndexView{}, false
}

// ArrangeArchive moves every local segment whose day is not later than the
// given day into cold storage and advances the archive generation once. The day
// must move strictly past the archive watermark.
func (t *LogArchiveRecall) ArrangeArchive(day uint64) (ArchiveReport, error) {
	return ArchiveReport{}, errNotImplemented
}

// Query serves one segment. A query carries the archive generation the caller
// observed; a stale generation is rejected. A local segment is served from the
// local manifest; a cold segment is recalled first and then served locally.
func (t *LogArchiveRecall) Query(id string, generation uint64) (QueryReceipt, error) {
	return QueryReceipt{}, errNotImplemented
}

// Recall moves one cold segment back to local storage, records it in the local
// manifest and advances the archive generation. A segment that is already local
// cannot be recalled again.
func (t *LogArchiveRecall) Recall(id string, generation uint64) (RecallReceipt, error) {
	return RecallReceipt{}, errNotImplemented
}

// RecallBatch recalls up to the given number of cold segments, oldest day first
// and identifier ascending inside one day. The batch must stay inside the
// configured batch budget.
func (t *LogArchiveRecall) RecallBatch(limit int, generation uint64) (BatchReport, error) {
	return BatchReport{}, errNotImplemented
}

// Recallable lists, in ascending day then identifier order, the cold segments a
// recall could still take.
func (t *LogArchiveRecall) Recallable() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return nil
}

// RecallWatermark reports the highest day the recall path has brought back. The
// watermark must cover every segment that was recalled.
func (t *LogArchiveRecall) RecallWatermark() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// SegmentCount reports how many segments the table holds.
func (t *LogArchiveRecall) SegmentCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// LocalCount reports how many segments currently live locally.
func (t *LogArchiveRecall) LocalCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// ColdCount reports how many segments currently live only in cold storage.
func (t *LogArchiveRecall) ColdCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// IndexCount reports how many entries the archive index holds.
func (t *LogArchiveRecall) IndexCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return 0
}

// Snapshot exports the table as opaque bytes.
func (t *LogArchiveRecall) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with one exported earlier. The bounds,
// segment table, archive index, local manifest, watermark, archive generation
// and counters of the snapshot are restored together; a malformed payload is
// rejected atomically.
func (t *LogArchiveRecall) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the table.
func (t *LogArchiveRecall) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the table.
func (t *LogArchiveRecall) Summary() Summary {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the table.
func (t *LogArchiveRecall) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Stats{}
}

// LastWrite reports the most recent accepted segment write.
func (t *LogArchiveRecall) LastWrite() SegmentView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return SegmentView{}
}

// LastArchive reports the most recent accepted archive pass.
func (t *LogArchiveRecall) LastArchive() ArchiveReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ArchiveReport{}
}

// LastRecall reports the most recent accepted single recall.
func (t *LogArchiveRecall) LastRecall() RecallReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return RecallReceipt{}
}

// LastQuery reports the most recent accepted query.
func (t *LogArchiveRecall) LastQuery() QueryReceipt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return QueryReceipt{}
}
