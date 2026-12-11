package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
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
	return errNotImplemented
}

// Limits returns the limits the scheduler was built with.
func (s *SliceSpliceScheduler) Limits() StretchConfig {
	return StretchConfig{}
}

// RegisterSlice records a new sample slice spanning [start, end).
func (s *SliceSpliceScheduler) RegisterSlice(id string, start, end int) (SliceView, error) {
	return SliceView{}, errNotImplemented
}

// DropSlice removes one slice and its splice state.
func (s *SliceSpliceScheduler) DropSlice(id string) error {
	return errNotImplemented
}

// SliceInfo returns the public view of one slice.
func (s *SliceSpliceScheduler) SliceInfo(id string) (SliceView, bool) {
	return SliceView{}, false
}

// ListSlices returns the public view of every slice.
func (s *SliceSpliceScheduler) ListSlices() []SliceView {
	return nil
}

// SetStretch replaces the time stretch ratio of one slice in per-mille.
func (s *SliceSpliceScheduler) SetStretch(id string, permille int) (SliceView, error) {
	return SliceView{}, errNotImplemented
}

// StretchOf reports the stretch ratio of one slice.
func (s *SliceSpliceScheduler) StretchOf(id string) (int, bool) {
	return 0, false
}

// validStretchConfig reports whether the limits are usable.
func validStretchConfig(cfg StretchConfig) bool {
	return false
}
