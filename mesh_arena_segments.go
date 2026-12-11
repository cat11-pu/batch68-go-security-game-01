package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the mesh index arena.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrNoOpenSegment   = errors.New("no segment is open")
	ErrSegmentOpen     = errors.New("a segment is already open")
	ErrSegmentMissing  = errors.New("segment not found")
	ErrSegmentSealed   = errors.New("segment is not open")
	ErrSegmentPinned   = errors.New("segment is pinned")
	ErrSegmentCap      = errors.New("segment capacity exhausted")
	ErrSpanExists      = errors.New("mesh already has a span in this segment")
	ErrSpanMissing     = errors.New("mesh span not found")
	ErrSpanCap         = errors.New("segment span capacity exhausted")
	ErrSpanOutsideSlot = errors.New("span lies outside the segment slots")
	ErrSpanOverlap     = errors.New("span overlaps an admitted span")
	ErrStaleGeneration = errors.New("span generation is stale")
	ErrAdmitBudget     = errors.New("admission budget exhausted")
	ErrBadLedger       = errors.New("malformed arena ledger")
)

// ArenaLimits bounds one mesh index arena.
type ArenaLimits struct {
	MaxSegments        int
	MaxSpansPerSegment int
	SegmentSlots       int
	AdmitBudget        int64
	MaxProbePerLookup  int
}

// SegmentView is the externally visible state of one index segment.
type SegmentView struct {
	Generation uint64
	Open       bool
	Sealed     bool
	Retired    bool
	Pinned     bool
	Spans      int
	Slots      int
	Bytes      int64
}

// SpanView is one admitted mesh index span.
type SpanView struct {
	MeshID     string
	Generation uint64
	Offset     int
	Length     int
	Slot       int
	Retired    bool
}

// ArenaStats counts the activity of one mesh index arena.
type ArenaStats struct {
	Segments    int
	Spans       int
	Opens       int64
	Seals       int64
	Flips       int64
	Admits      int64
	Moves       int64
	Retires     int64
	Compacts    int64
	Lookups     int64
	Hits        int64
	Misses      int64
	Rejected    int64
	Probes      int64
	BudgetSpent int64
}

// spanEntry keeps one admitted span inside a segment.
type spanEntry struct {
	view SpanView
}

// liveInterval is used for overlap checks when a slot bitmap would be too
// large. Intervals are kept sorted by start offset.
type liveInterval struct {
	start int
	end   int
}

const maxBitmapSlots = 8 * 1024 * 1024

// segmentEntry keeps the spans and slot allocation of one generation.
type segmentEntry struct {
	view     SegmentView
	spans    map[string]*spanEntry
	nextSlot int

	useBitmap bool
	occupied  []uint64
	intervals []liveInterval
}

// MeshIndexArena keeps mesh index spans in segments that are opened, sealed
// and flipped into generations.
type MeshIndexArena struct {
	limits ArenaLimits

	mu       sync.Mutex
	segments []*segmentEntry
	byGen    map[uint64]*segmentEntry
	active   uint64
	open     uint64
	nextGen  uint64
	lastScan int64
	spent    int64
	stats    ArenaStats
}

// NewMeshIndexArena builds an empty arena with the given bounds.
func NewMeshIndexArena(cfg ArenaLimits) *MeshIndexArena {
	return &MeshIndexArena{
		limits:  cfg,
		byGen:   make(map[uint64]*segmentEntry),
		nextGen: 1,
	}
}

func validLimits(cfg ArenaLimits) bool {
	return cfg.MaxSegments > 0 &&
		cfg.MaxSpansPerSegment > 0 &&
		cfg.SegmentSlots > 0 &&
		cfg.AdmitBudget > 0 &&
		cfg.MaxProbePerLookup > 0
}

func (a *MeshIndexArena) rejectLocked(err error) error {
	a.stats.Rejected++
	return err
}

func (a *MeshIndexArena) findSegmentLocked(generation uint64) *segmentEntry {
	if generation == 0 {
		return nil
	}
	return a.byGen[generation]
}

func (a *MeshIndexArena) activeSegmentLocked() *segmentEntry {
	seg := a.findSegmentLocked(a.active)
	if seg == nil || seg.view.Retired || !seg.view.Sealed {
		return nil
	}
	return seg
}

func usesBitmap(slots int) bool {
	return slots > 0 && slots <= maxBitmapSlots
}

func (s *segmentEntry) ensureOccupancy() {
	if !s.useBitmap || s.occupied != nil {
		return
	}
	s.occupied = make([]uint64, (s.view.Slots+63)/64)
}

func rangeMask(start, end, word int) uint64 {
	mask := ^uint64(0)
	if word == start>>6 {
		mask &= ^uint64(0) << uint(start&63)
	}
	if word == (end-1)>>6 {
		mask &= ^uint64(0) >> uint(63-((end-1)&63))
	}
	return mask
}

func (s *segmentEntry) rangeFree(start, end int) bool {
	if start >= end {
		return true
	}
	if s.useBitmap {
		s.ensureOccupancy()
		first := start >> 6
		last := (end - 1) >> 6
		for word := first; word <= last; word++ {
			if s.occupied[word]&rangeMask(start, end, word) != 0 {
				return false
			}
		}
		return true
	}

	i := sort.Search(len(s.intervals), func(i int) bool {
		return s.intervals[i].start >= start
	})
	if i > 0 && s.intervals[i-1].end > start {
		return false
	}
	return i == len(s.intervals) || s.intervals[i].start >= end
}

func (s *segmentEntry) occupy(start, end int) {
	if s.useBitmap {
		s.ensureOccupancy()
		first := start >> 6
		last := (end - 1) >> 6
		for word := first; word <= last; word++ {
			s.occupied[word] |= rangeMask(start, end, word)
		}
		return
	}

	i := sort.Search(len(s.intervals), func(i int) bool {
		return s.intervals[i].start >= start
	})
	s.intervals = append(s.intervals, liveInterval{})
	copy(s.intervals[i+1:], s.intervals[i:])
	s.intervals[i] = liveInterval{start: start, end: end}
}

func (s *segmentEntry) release(start, end int) {
	if start >= end {
		return
	}
	if s.useBitmap {
		if s.occupied == nil {
			return
		}
		first := start >> 6
		last := (end - 1) >> 6
		for word := first; word <= last; word++ {
			s.occupied[word] &^= rangeMask(start, end, word)
		}
		return
	}

	i := sort.Search(len(s.intervals), func(i int) bool {
		return s.intervals[i].start >= start
	})
	if i < len(s.intervals) && s.intervals[i].start == start && s.intervals[i].end == end {
		copy(s.intervals[i:], s.intervals[i+1:])
		s.intervals[len(s.intervals)-1] = liveInterval{}
		s.intervals = s.intervals[:len(s.intervals)-1]
	}
}

func spanBytes(length int) int64 {
	return int64(length) * 4
}

func (s *segmentEntry) addLiveLocked(entry *spanEntry) {
	s.view.Spans++
	s.view.Bytes += spanBytes(entry.view.Length)
	s.occupy(entry.view.Offset, entry.view.Offset+entry.view.Length)
}

// retireSegmentLocked retires a whole generation. Its records stay retained
// for reconciliation and export until compaction; callers derive Retired on
// the returned SpanView from the segment state.
func (a *MeshIndexArena) retireSegmentLocked(seg *segmentEntry) {
	if seg == nil || seg.view.Retired {
		return
	}
	seg.view.Open = false
	seg.view.Retired = true
	seg.occupied = nil
	seg.intervals = nil
}

func (a *MeshIndexArena) appendSegmentLocked(seg *segmentEntry) {
	if a.byGen == nil {
		a.byGen = make(map[uint64]*segmentEntry)
	}
	a.segments = append(a.segments, seg)
	a.byGen[seg.view.Generation] = seg
	a.stats.Segments = len(a.segments)
}

func (a *MeshIndexArena) newOpenSegmentLocked() (*segmentEntry, error) {
	if len(a.segments) >= a.limits.MaxSegments || a.nextGen == 0 {
		return nil, ErrSegmentCap
	}
	seg := &segmentEntry{
		view: SegmentView{
			Generation: a.nextGen,
			Open:       true,
			Slots:      a.limits.SegmentSlots,
		},
		spans:     make(map[string]*spanEntry),
		useBitmap: usesBitmap(a.limits.SegmentSlots),
	}
	a.nextGen++
	a.appendSegmentLocked(seg)
	a.open = seg.view.Generation
	a.stats.Opens++
	return seg, nil
}

// ApplyLimits replaces the bounds and resets the admission budget.
func (a *MeshIndexArena) ApplyLimits(cfg ArenaLimits) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validLimits(cfg) {
		return ErrInvalidArgument
	}
	a.limits = cfg
	a.spent = 0
	a.stats.BudgetSpent = 0
	return nil
}

// Limits returns the bounds the arena was built with.
func (a *MeshIndexArena) Limits() ArenaLimits {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.limits
}

// OpenSegment opens a fresh segment generation.
func (a *MeshIndexArena) OpenSegment() (SegmentView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.open != 0 {
		return SegmentView{}, a.rejectLocked(ErrSegmentOpen)
	}
	seg, err := a.newOpenSegmentLocked()
	if err != nil {
		return SegmentView{}, a.rejectLocked(err)
	}
	return seg.view, nil
}

// SealSegment seals the open segment and publishes it as the active
// generation.
func (a *MeshIndexArena) SealSegment() (SegmentView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	seg := a.findSegmentLocked(a.open)
	if seg == nil || seg.view.Retired {
		return SegmentView{}, a.rejectLocked(ErrNoOpenSegment)
	}
	if !seg.view.Open || seg.view.Sealed {
		return SegmentView{}, a.rejectLocked(ErrSegmentSealed)
	}

	oldActive := a.active
	seg.view.Open = false
	seg.view.Sealed = true
	a.open = 0
	if oldActive != 0 && oldActive != seg.view.Generation {
		a.retireSegmentLocked(a.findSegmentLocked(oldActive))
	}
	a.active = seg.view.Generation
	a.stats.Seals++
	return seg.view, nil
}

// FlipSegment seals the open segment, retires the previous active generation
// and opens the next one.
func (a *MeshIndexArena) FlipSegment() (SegmentView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	// A failed flip must leave the current generation untouched.
	if len(a.segments) >= a.limits.MaxSegments || a.nextGen == 0 {
		return SegmentView{}, a.rejectLocked(ErrSegmentCap)
	}

	oldActive := a.active
	if a.open != 0 {
		seg := a.findSegmentLocked(a.open)
		if seg == nil || seg.view.Retired {
			return SegmentView{}, a.rejectLocked(ErrNoOpenSegment)
		}
		seg.view.Open = false
		seg.view.Sealed = true
		a.open = 0
		a.stats.Seals++
		if oldActive != 0 && oldActive != seg.view.Generation {
			a.retireSegmentLocked(a.findSegmentLocked(oldActive))
		}
		a.active = seg.view.Generation
	} else {
		if oldActive != 0 {
			a.retireSegmentLocked(a.findSegmentLocked(oldActive))
		}
		a.active = 0
	}

	seg, err := a.newOpenSegmentLocked()
	if err != nil {
		return SegmentView{}, a.rejectLocked(err)
	}
	a.stats.Flips++
	return seg.view, nil
}

// SegmentInfo reports one segment generation.
func (a *MeshIndexArena) SegmentInfo(generation uint64) (SegmentView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seg := a.findSegmentLocked(generation)
	if seg == nil {
		return SegmentView{}, false
	}
	return seg.view, true
}

// ListSegments reports every retained segment ordered by generation.
func (a *MeshIndexArena) ListSegments() []SegmentView {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]SegmentView, len(a.segments))
	for i, seg := range a.segments {
		out[i] = seg.view
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Generation < out[j].Generation })
	return out
}

// ActiveSegment reports the segment generation used by lookups.
func (a *MeshIndexArena) ActiveSegment() (SegmentView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seg := a.activeSegmentLocked()
	if seg == nil {
		return SegmentView{}, false
	}
	return seg.view, true
}

// Stats reports the counters of the arena.
func (a *MeshIndexArena) Stats() ArenaStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Probes reports how many span records the most recent lookup inspected.
func (a *MeshIndexArena) Probes() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastScan
}

// AdmitBudgetLeft reports how many span admissions the arena may still accept.
func (a *MeshIndexArena) AdmitBudgetLeft() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	left := a.limits.AdmitBudget - a.spent
	if left < 0 {
		return 0
	}
	return left
}
