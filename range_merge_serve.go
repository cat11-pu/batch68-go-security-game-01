package task

import (
	"errors"
	"sync"
)

// Errors reported by the extent merge service.
var (
	ErrInvalidLimit    = errors.New("invalid merge limit")
	ErrStoreExists     = errors.New("store already registered")
	ErrStoreMissing    = errors.New("store not registered")
	ErrStoreRetired    = errors.New("store has been retired")
	ErrGenerationStale = errors.New("extent generation is stale")
	ErrExtentRange     = errors.New("extent range is invalid")
	ErrExtentDuplicate = errors.New("extent already staged in this window")
	ErrStageQuota      = errors.New("staging area capacity exhausted")
	ErrMergeBudget     = errors.New("merge compare budget exhausted")
	ErrWindowPhase     = errors.New("window is not in the expected phase")
	ErrSegmentMissing  = errors.New("merged segment not found")
	ErrSegmentPhase    = errors.New("segment is not in the expected phase")
	ErrBadManifest     = errors.New("malformed merge manifest")
)

// Store phases kept by the service.
const (
	StoreOpen     = "open"
	StoreDraining = "draining"
	StoreRetired  = "retired"
)

// Extent phases kept by the service.
const (
	ExtentStaged = "staged"
	ExtentSealed = "sealed"
	ExtentMerged = "merged"
)

// Segment phases kept by the service.
const (
	SegmentBuilt   = "built"
	SegmentServing = "serving"
	SegmentRetired = "retired"
)

// MergeLimits bounds one extent merge service. MaxStores caps registered
// stores, MaxStageRanges the staged extents of one window, MaxExtentBytes the
// byte span of one extent, MergeGapBytes the allowed gap folded into one
// segment, and MaxComparePerMerge the extent records one merge may inspect.
type MergeLimits struct {
	MaxStores          int
	MaxStageRanges     int
	MaxExtentBytes     int64
	MergeGapBytes      int64
	MaxComparePerMerge int
}

// Range is one byte interval.
type Range struct {
	Start int64
	End   int64
}

// StoreView is the externally visible state of one registered store.
type StoreView struct {
	StoreID    string
	Capacity   int64
	Phase      string
	Generation uint64
	Staged     int
	Segments   int
}

// ExtentView is one staged or merged extent.
type ExtentView struct {
	ExtentID   string
	StoreID    string
	Start      int64
	End        int64
	Phase      string
	Generation uint64
	Window     uint64
}

// WindowView is the outcome of sealing one staging window.
type WindowView struct {
	StoreID    string
	Generation uint64
	Window     uint64
	Staged     int
	Sealed     int
	Merged     int
}

// SegmentView is one merged segment ready to serve.
type SegmentView struct {
	SegmentID  string
	StoreID    string
	Window     uint64
	Generation uint64
	Ranges     []Range
	Bytes      int64
	Phase      string
}

// MergeStats counts the activity of one service.
type MergeStats struct {
	Stores    int
	Open      int
	Staged    int
	Sealed    int
	Merged    int
	Segments  int
	Served    int
	Retired   int
	Rejected  int
	Duplicate int
	Compared  int64
}

// ExtentMergeService stages byte extents per store, seals them into windows,
// merges adjacent or overlapping extents into segments and serves each segment
// exactly once.
type ExtentMergeService struct {
	limits   MergeLimits
	mu       sync.Mutex
	seq      uint64
	idSeq    uint64
	stores   map[string]*storeEntry
	segments map[string]*SegmentView
	stats    MergeStats
}

// storeEntry is one store and the staging state behind its public view.
type storeEntry struct {
	view        StoreView
	window      uint64
	generation  uint64
	sealed      bool
	stagedNow   int
	stagedTotal int
	sealedTotal int
	mergedTotal int
	extents     map[Range]*ExtentView
	segmentIDs  []string
}

// NewExtentMergeService builds an empty service with the given bounds.
func NewExtentMergeService(limits MergeLimits) *ExtentMergeService {
	return &ExtentMergeService{
		limits:   limits,
		seq:      1,
		stores:   make(map[string]*storeEntry),
		segments: make(map[string]*SegmentView),
	}
}

// ApplyLimits replaces the bounds of the service after validating them.
func (s *ExtentMergeService) ApplyLimits(limits MergeLimits) error {
	if !validMergeLimits(limits) {
		return ErrInvalidLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limits = limits
	return nil
}

// Limits returns the bounds the service was built with.
func (s *ExtentMergeService) Limits() MergeLimits {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limits
}

// Generation reports the next store generation.
func (s *ExtentMergeService) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// StoreCount reports how many stores are registered.
func (s *ExtentMergeService) StoreCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.stores)
}

// SegmentCount reports how many merged segments the service holds.
func (s *ExtentMergeService) SegmentCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.segments)
}

// RegisterStore registers one store that can receive extents.
func (s *ExtentMergeService) RegisterStore(id string, capacity int64) (StoreView, error) {
	if id == "" || capacity <= 0 {
		return StoreView{}, ErrInvalidLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.stores[id]; ok {
		return StoreView{}, ErrStoreExists
	}
	if len(s.stores) >= s.limits.MaxStores {
		return StoreView{}, ErrStageQuota
	}
	entry := &storeEntry{
		view: StoreView{
			StoreID:    id,
			Capacity:   capacity,
			Phase:      StoreOpen,
			Generation: 1,
		},
		window:     1,
		generation: 1,
		extents:    make(map[Range]*ExtentView),
	}
	s.stores[id] = entry
	s.seq++
	s.stats.Stores++
	s.stats.Open++
	return entry.view, nil
}

// RetireStore retires one store and releases its staging window.
func (s *ExtentMergeService) RetireStore(id string) (StoreView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.stores[id]
	if !ok {
		return StoreView{}, ErrStoreMissing
	}
	if entry.view.Phase == StoreRetired {
		return StoreView{}, ErrStoreRetired
	}
	entry.view.Phase = StoreRetired
	entry.view.Staged = 0
	entry.stagedNow = 0
	entry.sealed = false
	entry.extents = make(map[Range]*ExtentView)
	s.stats.Open--
	return entry.view, nil
}

// StoreOf returns the public view of one store.
func (s *ExtentMergeService) StoreOf(id string) (StoreView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.stores[id]
	if !ok {
		return StoreView{}, false
	}
	return entry.view, true
}

// validMergeLimits reports whether the bounds are usable.
func validMergeLimits(limits MergeLimits) bool {
	return limits.MaxStores > 0 && limits.MaxStageRanges > 0 &&
		limits.MaxExtentBytes > 0 && limits.MergeGapBytes >= 0 &&
		limits.MaxComparePerMerge > 0
}
