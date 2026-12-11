package task

import (
	"errors"
	"sync"
)

// errNotImplemented is retained for reference; every operation now has a
// concrete implementation.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the slice splice scheduler.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrSliceExists       = errors.New("slice already registered")
	ErrSliceMissing      = errors.New("slice not registered")
	ErrStretchOutOfRange = errors.New("stretch ratio outside the allowed band")
	ErrWindowTooLong     = errors.New("overlap window exceeds the slice span")
	ErrSpliceOutsideSpan = errors.New("splice position outside the slice span")
	ErrStretchBudget     = errors.New("stretch budget exhausted")
	ErrSpliceNotArmed    = errors.New("no splice is armed for the slice")
	ErrStaleSeam         = errors.New("splice seam generation is stale")
	ErrSliceCap          = errors.New("slice capacity exhausted")
	ErrBadLedger         = errors.New("malformed ledger")
)

// StretchConfig bounds one scheduler.
type StretchConfig struct {
	MaxSlices          int
	MaxSourceFrames    int
	MaxOverlapFrames   int
	MinStretchPermille int
	MaxStretchPermille int
	StretchBudget      int64
	MaxScanPerSplice   int
}

// SliceView is the externally visible state of one registered sample slice.
type SliceView struct {
	SliceID         string
	Generation      uint64
	SourceStart     int
	SourceEnd       int
	StretchPermille int
	OverlapFrames   int
	WindowOpen      bool
	SeamGeneration  uint64
}

// SpliceView is the outcome of one splice operation.
type SpliceView struct {
	SliceID         string
	SeamGeneration  uint64
	From            int
	To              int
	StretchedFrames int
	Armed           bool
}

// SpliceStats counts the activity of one scheduler.
type SpliceStats struct {
	Slices      int
	Registers   int
	Drops       int
	Stretches   int64
	Windows     int64
	Schedules   int64
	Advances    int64
	Commits     int64
	Aborts      int64
	BudgetSpent int64
	Rejected    int64
	Scans       int64
}

// SliceSpliceScheduler keeps the source span, stretch ratio, overlap window
// and seam generation of every registered sample slice.
type SliceSpliceScheduler struct {
	limits StretchConfig
	mu     sync.Mutex
	seq    uint64
	slices map[string]*spliceEntry
	spent  int64
	stats  SpliceStats
	scans  int64
}

// spliceEntry keeps the state of one slice that is not part of its public
// view.
type spliceEntry struct {
	view    SliceView
	pending SpliceView
	budget  int64
}

// validStretchConfig reports whether the limits are usable.
func validStretchConfig(cfg StretchConfig) bool {
	return cfg.MaxSlices > 0 &&
		cfg.MaxSourceFrames > 0 &&
		cfg.MaxOverlapFrames > 0 &&
		cfg.MinStretchPermille > 0 &&
		cfg.MaxStretchPermille >= cfg.MinStretchPermille &&
		cfg.StretchBudget > 0 &&
		cfg.MaxScanPerSplice > 0
}

// NewSliceSpliceScheduler builds an empty scheduler with the given limits.
func NewSliceSpliceScheduler(cfg StretchConfig) *SliceSpliceScheduler {
	return &SliceSpliceScheduler{
		limits: cfg,
		seq:    1,
		slices: make(map[string]*spliceEntry),
	}
}

// ApplyLimits replaces the limits of the scheduler.
func (s *SliceSpliceScheduler) ApplyLimits(cfg StretchConfig) error {
	if !validStretchConfig(cfg) {
		return ErrInvalidArgument
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limits = cfg
	return nil
}

// Limits returns the limits the scheduler was built with.
func (s *SliceSpliceScheduler) Limits() StretchConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limits
}

// reject records one refused request. Callers must hold mu.
func (s *SliceSpliceScheduler) reject() {
	s.stats.Rejected++
}

// bumpGeneration advances both the per-slice generation and the scheduler-wide
// event sequence. Callers must hold mu.
func (s *SliceSpliceScheduler) bumpGeneration(entry *spliceEntry) {
	s.seq++
	entry.view.Generation++
}

// RegisterSlice records a new sample slice spanning [start, end).
func (s *SliceSpliceScheduler) RegisterSlice(id string, start, end int) (SliceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" || start < 0 || end <= start || end-start > s.limits.MaxSourceFrames {
		s.reject()
		return SliceView{}, ErrInvalidArgument
	}
	if _, ok := s.slices[id]; ok {
		s.reject()
		return SliceView{}, ErrSliceExists
	}
	if len(s.slices) >= s.limits.MaxSlices {
		s.reject()
		return SliceView{}, ErrSliceCap
	}
	view := SliceView{
		SliceID:         id,
		Generation:      1,
		SourceStart:     start,
		SourceEnd:       end,
		StretchPermille: 1000,
	}
	s.slices[id] = &spliceEntry{view: view}
	s.seq++
	s.stats.Slices++
	s.stats.Registers++
	return view, nil
}

// DropSlice removes one slice and its splice state.
func (s *SliceSpliceScheduler) DropSlice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.slices[id]; ok {
		delete(s.slices, id)
		s.stats.Slices--
		s.stats.Drops++
		return nil
	}
	s.reject()
	return ErrSliceMissing
}

// SliceInfo returns the public view of one slice.
func (s *SliceSpliceScheduler) SliceInfo(id string) (SliceView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		return SliceView{}, false
	}
	return entry.view, true
}

// ListSlices returns the public view of every slice, ordered by id.
func (s *SliceSpliceScheduler) ListSlices() []SliceView {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.slices))
	for id := range s.slices {
		ids = append(ids, id)
	}
	sortStrings(ids)
	views := make([]SliceView, 0, len(ids))
	for _, id := range ids {
		views = append(views, s.slices[id].view)
	}
	return views
}

// SetStretch replaces the time stretch ratio of one slice in per-mille.
// Changing the ratio invalidates the open window and any armed splice so the
// old ratio can never drive a later commit.
func (s *SliceSpliceScheduler) SetStretch(id string, permille int) (SliceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		s.reject()
		return SliceView{}, ErrSliceMissing
	}
	if permille < s.limits.MinStretchPermille || permille > s.limits.MaxStretchPermille {
		s.reject()
		return SliceView{}, ErrStretchOutOfRange
	}
	entry.view.StretchPermille = permille
	s.bumpGeneration(entry)
	entry.closeWindow()
	s.stats.Stretches++
	return entry.view, nil
}

// StretchOf reports the stretch ratio of one slice.
func (s *SliceSpliceScheduler) StretchOf(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		return 0, false
	}
	return entry.view.StretchPermille, true
}

// closeWindow shuts the window, clears its margin and drops any armed splice.
// Callers must hold mu.
func (e *spliceEntry) closeWindow() {
	e.view.WindowOpen = false
	e.view.OverlapFrames = 0
	e.pending = SpliceView{}
	e.budget = 0
}
