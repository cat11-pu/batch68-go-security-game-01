package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the GOP seek index.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrSourceExists        = errors.New("source already registered")
	ErrSourceMissing       = errors.New("source not registered")
	ErrTimestampOutOfRange = errors.New("timestamp outside the source duration")
	ErrStaleGeneration     = errors.New("source generation is stale")
	ErrGOPOverlap          = errors.New("gop overlaps an indexed gop")
	ErrGOPLimit            = errors.New("gop capacity exhausted")
	ErrGOPMissing          = errors.New("gop not indexed")
	ErrSourceCap           = errors.New("source capacity exhausted")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// SeekConfig bounds one GOP seek index. MaxGOPs is the per-source GOP
// capacity, MaxSpanMs the largest start-to-end time span of one GOP, and
// MaxComparePerSeek the number of GOP records one seek may inspect.
type SeekConfig struct {
	MaxSources        int
	MaxGOPs           int
	MaxSpanMs         int
	MaxComparePerSeek int
}

// SourceView is the externally visible state of one media source. InheritedGOPs
// counts the GOPs folded in from generations older than Generation.
type SourceView struct {
	SourceID      string
	Generation    uint64
	Frames        int
	DurationMs    int
	GOPs          int
	InheritedGOPs int
	ToleranceMs   int
}

// GOPView is one indexed group of pictures. Ordinal is the position of the GOP
// in the source's time-ordered merged table.
type GOPView struct {
	SourceID   string
	Generation uint64
	Ordinal    int
	StartFrame int
	EndFrame   int
	StartMs    int
	EndMs      int
}

// SeekView is the outcome of one cursor seek. Compared is the number of GOP
// records inspected by that seek and never exceeds MaxComparePerSeek.
type SeekView struct {
	SourceID   string
	TargetMs   int
	Generation uint64
	Ordinal    int
	StartFrame int
	StartMs    int
	EndMs      int
	Exact      bool
	Crossed    bool
	Compared   int
}

// SeekStats counts the activity of one index. GOPs is the number of live GOPs
// across all sources.
type SeekStats struct {
	Sources   int
	Registers int
	Removes   int
	GOPs      int
	Merges    int64
	Seeks     int64
	Rebuilds  int64
	Rejected  int64
	Compares  int64
}

// SeekIndex maps time onto GOP start frames for every registered source. GOPs
// from older generations stay seekable after a merge but accept no new writes.
type SeekIndex struct {
	cfg     SeekConfig
	mu      sync.Mutex
	seq     uint64
	sources map[string]*sourceEntry
	stats   SeekStats
}

// gopRecord is the stored form of one indexed GOP. Its ordinal is the record's
// position in the source's time-ordered table and is derived on read.
type gopRecord struct {
	generation uint64
	startFrame int
	endFrame   int
	startMs    int
	endMs      int
}

// sourceEntry keeps the merged GOP index of one source. byTime orders every
// live GOP by start timestamp, byFrame orders the same records by start
// frame, so overlap checks and lookups both stay logarithmic.
type sourceEntry struct {
	view    SourceView
	byTime  []*gopRecord
	byFrame []*gopRecord
}

// timePos returns the insertion point of startMs inside the time-ordered
// table.
func (e *sourceEntry) timePos(startMs int) int {
	return sort.Search(len(e.byTime), func(i int) bool {
		return e.byTime[i].startMs >= startMs
	})
}

// framePos returns the insertion point of startFrame inside the frame-ordered
// table.
func (e *sourceEntry) framePos(startFrame int) int {
	return sort.Search(len(e.byFrame), func(i int) bool {
		return e.byFrame[i].startFrame >= startFrame
	})
}

// gopView exposes one stored record with its ordinal in the time-ordered
// table.
func (e *sourceEntry) gopView(rec *gopRecord, ordinal int) GOPView {
	return GOPView{
		SourceID:   e.view.SourceID,
		Generation: rec.generation,
		Ordinal:    ordinal,
		StartFrame: rec.startFrame,
		EndFrame:   rec.endFrame,
		StartMs:    rec.startMs,
		EndMs:      rec.endMs,
	}
}

// insertRecord links one record into both orderings at the given positions.
func (e *sourceEntry) insertRecord(rec *gopRecord, timePos, framePos int) {
	e.byTime = append(e.byTime, nil)
	copy(e.byTime[timePos+1:], e.byTime[timePos:])
	e.byTime[timePos] = rec
	e.byFrame = append(e.byFrame, nil)
	copy(e.byFrame[framePos+1:], e.byFrame[framePos:])
	e.byFrame[framePos] = rec
}

// removeRecord unlinks one record from both orderings.
func (e *sourceEntry) removeRecord(timePos, framePos int) {
	copy(e.byTime[timePos:], e.byTime[timePos+1:])
	e.byTime[len(e.byTime)-1] = nil
	e.byTime = e.byTime[:len(e.byTime)-1]
	copy(e.byFrame[framePos:], e.byFrame[framePos+1:])
	e.byFrame[len(e.byFrame)-1] = nil
	e.byFrame = e.byFrame[:len(e.byFrame)-1]
}

// sortRecordsByTime restores timestamp order over one record table.
func sortRecordsByTime(records []*gopRecord) {
	sort.Slice(records, func(i, j int) bool {
		return records[i].startMs < records[j].startMs
	})
}

// sortRecordsByFrame restores frame order over one record table.
func sortRecordsByFrame(records []*gopRecord) {
	sort.Slice(records, func(i, j int) bool {
		return records[i].startFrame < records[j].startFrame
	})
}

// NewSeekIndex builds an empty index with the given bounds.
func NewSeekIndex(cfg SeekConfig) *SeekIndex {
	return &SeekIndex{
		cfg:     cfg,
		sources: make(map[string]*sourceEntry),
	}
}

// Configure replaces the bounds of the index.
func (s *SeekIndex) Configure(cfg SeekConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validSeekConfig(cfg) {
		s.stats.Rejected++
		return ErrInvalidArgument
	}
	s.cfg = cfg
	return nil
}

// Config returns the bounds the index was built with.
func (s *SeekIndex) Config() SeekConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// RegisterSource records a new media source at generation one.
func (s *SeekIndex) RegisterSource(id string, frames, durationMs int) (SourceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (SourceView, error) {
		s.stats.Rejected++
		return SourceView{}, err
	}
	if id == "" || frames <= 0 || durationMs <= 0 {
		return reject(ErrInvalidArgument)
	}
	if _, ok := s.sources[id]; ok {
		return reject(ErrSourceExists)
	}
	if len(s.sources) >= s.cfg.MaxSources {
		return reject(ErrSourceCap)
	}
	entry := &sourceEntry{
		view: SourceView{
			SourceID:   id,
			Generation: 1,
			Frames:     frames,
			DurationMs: durationMs,
		},
	}
	s.sources[id] = entry
	s.stats.Sources++
	s.stats.Registers++
	return entry.view, nil
}

// RemoveSource drops one source, its merged GOPs and its cursor.
func (s *SeekIndex) RemoveSource(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sources[id]
	if !ok {
		s.stats.Rejected++
		return ErrSourceMissing
	}
	s.stats.GOPs -= len(entry.byTime)
	s.stats.Sources--
	s.stats.Removes++
	delete(s.sources, id)
	return nil
}

// SourceInfo returns the public view of one source.
func (s *SeekIndex) SourceInfo(id string) (SourceView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sources[id]
	if !ok {
		return SourceView{}, false
	}
	return entry.view, true
}

// ListSources returns the public view of every source in identifier order.
func (s *SeekIndex) ListSources() []SourceView {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.sources))
	for id := range s.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]SourceView, 0, len(ids))
	for _, id := range ids {
		views = append(views, s.sources[id].view)
	}
	return views
}

// validSeekConfig reports whether the bounds are usable.
func validSeekConfig(cfg SeekConfig) bool {
	return cfg.MaxSources > 0 &&
		cfg.MaxGOPs > 0 &&
		cfg.MaxSpanMs > 0 &&
		cfg.MaxComparePerSeek > 0
}
