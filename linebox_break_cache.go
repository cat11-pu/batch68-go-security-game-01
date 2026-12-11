package task

import (
	"errors"
	"sync"
)

// Errors reported by the line-box break cache.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrRunExists         = errors.New("text run already registered")
	ErrRunMissing        = errors.New("text run not registered")
	ErrRunCap            = errors.New("text run capacity exhausted")
	ErrBreakpointExists  = errors.New("breakpoint already indexed")
	ErrBreakpointMissing = errors.New("breakpoint not indexed")
	ErrBreakpointRange   = errors.New("breakpoint outside the run")
	ErrBreakpointCap     = errors.New("breakpoint capacity exhausted")
	ErrStaleGeneration   = errors.New("stale layout generation")
	ErrWidthBudget       = errors.New("width budget outside the configured range")
	ErrBadState          = errors.New("malformed state payload")
)

// CacheConfig bounds one line-box break cache. MaxBreakpoints is the
// per-run candidate capacity and MaxWidth the largest wrap width a run may
// adopt.
type CacheConfig struct {
	MaxRuns             int
	MaxBreakpoints      int
	MaxWidth            int
	MaxComparePerLayout int
}

// RunView is the externally visible state of one text run. Generation labels
// the cached line boxes; WidthBudget is zero until a wrap width is adopted.
type RunView struct {
	RunID       string
	Generation  uint64
	Runes       int
	WidthBudget int
	Breakpoints int
	Boxes       int
}

// BreakView is one cached breakpoint candidate of one text run.
type BreakView struct {
	RunID      string
	Offset     int
	Penalty    int
	Generation uint64
}

// BoxView is one cached line box of one text run.
type BoxView struct {
	RunID      string
	Ordinal    int
	Start      int
	End        int
	Width      int
	Generation uint64
	Reused     bool
}

// LayoutView is the outcome of one cache layout pass. Compared is the number
// of breakpoint candidates inspected and never exceeds MaxComparePerLayout.
type LayoutView struct {
	RunID      string
	Width      int
	Boxes      int
	Reused     int
	Generation uint64
	Compared   int
}

// CacheStats counts the activity of one break cache.
type CacheStats struct {
	Runs          int
	Inserts       int64
	Edits         int64
	Drops         int64
	Breakpoints   int
	Layouts       int64
	Invalidations int64
	Reuses        int64
	Rejected      int64
	Compares      int64
	Boxes         int
}

type editKey struct {
	runID string
	runes int
}

type editFlight struct {
	done chan struct{}
	view RunView
	err  error
}

// runEntry keeps one text run and the state that is not public.
type runEntry struct {
	view          RunView
	breakpoints   map[int]*breakEntry
	order         []int
	segment       []int
	segmentSize   int
	indexReady    bool
	boxes         []BoxView
	boxesVerified bool
	lastReused    int
	lastRebuilt   int
}

// breakEntry keeps one breakpoint candidate and its registration generation.
type breakEntry struct {
	offset     int
	penalty    int
	generation uint64
}

// BreakCache caches line boxes and breakpoint candidates for text runs whose
// wrap width changes over time. Line boxes belong to one cache generation and
// are only reused while the width and generation still match.
type BreakCache struct {
	cfg   CacheConfig
	mu    sync.Mutex
	seq   uint64
	runs  map[string]*runEntry
	stats CacheStats

	lastReused  int
	lastRebuilt int

	flightMu    sync.Mutex
	editFlights map[editKey]*editFlight
}

// NewBreakCache builds an empty cache with the given bounds.
func NewBreakCache(cfg CacheConfig) *BreakCache {
	return &BreakCache{
		cfg:         cfg,
		runs:        make(map[string]*runEntry),
		editFlights: make(map[editKey]*editFlight),
	}
}

// validCacheConfig reports whether the bounds are usable.
func validCacheConfig(cfg CacheConfig) bool {
	return cfg.MaxRuns > 0 &&
		cfg.MaxBreakpoints > 0 &&
		cfg.MaxWidth > 0 &&
		cfg.MaxComparePerLayout > 0
}

func (c *BreakCache) rejectLocked(err error) error {
	c.stats.Rejected++
	return err
}

func (c *BreakCache) snapshotStatsLocked() CacheStats {
	stats := c.stats
	stats.Runs = len(c.runs)
	breakpointCount := 0
	boxCount := 0
	for _, run := range c.runs {
		breakpointCount += len(run.breakpoints)
		boxCount += len(run.boxes)
	}
	stats.Breakpoints = breakpointCount
	stats.Boxes = boxCount
	return stats
}

func (r *runEntry) clearBoxesLocked() {
	r.boxes = nil
	r.view.Boxes = 0
	r.boxesVerified = false
	r.lastReused = 0
	r.lastRebuilt = 0
}

// ApplyLimits replaces the bounds without discarding registered runs.
func (c *BreakCache) ApplyLimits(cfg CacheConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validCacheConfig(cfg) {
		return c.rejectLocked(ErrInvalidArgument)
	}
	c.cfg = cfg
	return nil
}

// Limits returns the bounds the cache was built with.
func (c *BreakCache) Limits() CacheConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// RegisterRun records one text run at generation one with its rune count.
func (c *BreakCache) RegisterRun(id string, runes int) (RunView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if id == "" || runes <= 0 {
		return RunView{}, c.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := c.runs[id]; exists {
		return RunView{}, c.rejectLocked(ErrRunExists)
	}
	if len(c.runs) >= c.cfg.MaxRuns {
		return RunView{}, c.rejectLocked(ErrRunCap)
	}

	run := &runEntry{
		view: RunView{
			RunID:      id,
			Generation: 1,
			Runes:      runes,
		},
		breakpoints: make(map[int]*breakEntry),
	}
	c.runs[id] = run
	c.seq++
	c.stats.Inserts++
	return run.view, nil
}

// EditRun replaces the rune count of one text run and drops cached line boxes
// together with breakpoints that fall outside the new length. Concurrent calls
// carrying the same identical edit share one in-flight ledger transition.
func (c *BreakCache) EditRun(id string, runes int) (RunView, error) {
	key := editKey{runID: id, runes: runes}

	c.flightMu.Lock()
	if flight, ok := c.editFlights[key]; ok {
		c.flightMu.Unlock()
		<-flight.done
		return flight.view, flight.err
	}
	flight := &editFlight{done: make(chan struct{})}
	c.editFlights[key] = flight
	c.flightMu.Unlock()

	c.mu.Lock()
	view, err := c.editRunLocked(id, runes)
	c.mu.Unlock()

	c.flightMu.Lock()
	delete(c.editFlights, key)
	flight.view = view
	flight.err = err
	close(flight.done)
	c.flightMu.Unlock()

	return view, err
}

func (c *BreakCache) editRunLocked(id string, runes int) (RunView, error) {
	run, ok := c.runs[id]
	if !ok {
		return RunView{}, c.rejectLocked(ErrRunMissing)
	}
	if runes <= 0 {
		return RunView{}, c.rejectLocked(ErrInvalidArgument)
	}

	run.clearBoxesLocked()
	for offset := range run.breakpoints {
		if offset >= runes {
			delete(run.breakpoints, offset)
		}
	}
	run.invalidateIndexLocked()

	run.view.Runes = runes
	run.view.Generation++
	run.view.Breakpoints = len(run.breakpoints)
	c.seq++
	c.stats.Edits++
	return run.view, nil
}

// DropRun removes one text run with its breakpoints and line boxes.
func (c *BreakCache) DropRun(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.runs[id]; !ok {
		return c.rejectLocked(ErrRunMissing)
	}
	delete(c.runs, id)
	c.seq++
	c.stats.Drops++
	return nil
}

// RunInfo reports the public view of one text run.
func (c *BreakCache) RunInfo(id string) (RunView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	run, ok := c.runs[id]
	if !ok {
		return RunView{}, false
	}
	return run.view, true
}

// Stats reports the counters of the cache.
func (c *BreakCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotStatsLocked()
}
