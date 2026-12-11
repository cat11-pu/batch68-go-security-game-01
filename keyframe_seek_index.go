package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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

// sourceEntry keeps the merged GOP index of one source.
type sourceEntry struct {
	view      SourceView
	gops      map[int]*GOPView
	ordered   []int
	starts    []int
	buckets   []cursorBucket
	tolerance int
}

// cursorBucket is one sampled cursor position inside the ordered GOP table.
type cursorBucket struct {
	startMs int
	index   int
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
	return errNotImplemented
}

// Config returns the bounds the index was built with.
func (s *SeekIndex) Config() SeekConfig {
	return s.cfg
}

// RegisterSource records a new media source at generation one.
func (s *SeekIndex) RegisterSource(id string, frames, durationMs int) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// RemoveSource drops one source, its merged GOPs and its cursor.
func (s *SeekIndex) RemoveSource(id string) error {
	return errNotImplemented
}

// SourceInfo returns the public view of one source.
func (s *SeekIndex) SourceInfo(id string) (SourceView, bool) {
	return SourceView{}, false
}

// ListSources returns the public view of every source in identifier order.
func (s *SeekIndex) ListSources() []SourceView {
	return nil
}

// validSeekConfig reports whether the bounds are usable.
func validSeekConfig(cfg SeekConfig) bool {
	return cfg.MaxSources > 0 &&
		cfg.MaxGOPs > 0 &&
		cfg.MaxSpanMs > 0 &&
		cfg.MaxComparePerSeek > 0
}
