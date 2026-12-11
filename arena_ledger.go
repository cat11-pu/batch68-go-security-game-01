package task

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
)

const maxInt = int(^uint(0) >> 1)

// PinSegment pins one segment so compaction cannot drop it.
func (a *MeshIndexArena) PinSegment(generation uint64) (SegmentView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seg := a.findSegmentLocked(generation)
	if seg == nil {
		return SegmentView{}, a.rejectLocked(ErrSegmentMissing)
	}
	seg.view.Pinned = true
	return seg.view, nil
}

// UnpinSegment unpins one segment.
func (a *MeshIndexArena) UnpinSegment(generation uint64) (SegmentView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seg := a.findSegmentLocked(generation)
	if seg == nil {
		return SegmentView{}, a.rejectLocked(ErrSegmentMissing)
	}
	seg.view.Pinned = false
	return seg.view, nil
}

// Compact drops every retired unpinned segment.
func (a *MeshIndexArena) Compact() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, seg := range a.segments {
		if seg.view.Retired && seg.view.Pinned {
			return 0, a.rejectLocked(ErrSegmentPinned)
		}
	}

	kept := make([]*segmentEntry, 0, len(a.segments))
	removed := 0
	for _, seg := range a.segments {
		if seg.view.Retired {
			for _, entry := range seg.spans {
				if !entry.view.Retired {
					a.stats.Spans--
				}
			}
			delete(a.byGen, seg.view.Generation)
			if a.stats.Spans < 0 {
				a.stats.Spans = 0
			}
			removed++
			continue
		}
		kept = append(kept, seg)
	}
	a.segments = kept
	a.stats.Segments = len(a.segments)
	a.stats.Compacts++
	return removed, nil
}

// ExportArena exports the segments, spans, budgets and counters.
func (a *MeshIndexArena) ExportArena() ([]byte, error) {
	a.mu.Lock()

	ledger := arenaLedger{
		Limits:   a.limits,
		NextGen:  a.nextGen,
		Active:   a.active,
		Open:     a.open,
		Spent:    a.spent,
		Stats:    a.stats,
		LastScan: a.lastScan,
	}
	ledger.Segments = make([]SegmentView, 0, len(a.segments))
	ledger.NextSlots = make([]int, 0, len(a.segments))
	for _, seg := range a.segments {
		ledger.Segments = append(ledger.Segments, seg.view)
		ledger.NextSlots = append(ledger.NextSlots, seg.nextSlot)

		entries := make([]*spanEntry, 0, len(seg.spans))
		for _, entry := range seg.spans {
			entries = append(entries, entry)
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].view.Slot != entries[j].view.Slot {
				return entries[i].view.Slot < entries[j].view.Slot
			}
			return entries[i].view.MeshID < entries[j].view.MeshID
		})
		for _, entry := range entries {
			ledger.Spans = append(ledger.Spans, entry.view)
		}
	}
	a.mu.Unlock()

	return json.Marshal(ledger)
}

// LoadArena replaces the whole arena state with a ledger.
func (a *MeshIndexArena) LoadArena(data []byte) error {
	loaded, err := decodeArena(data)
	if err != nil {
		return ErrBadLedger
	}

	a.mu.Lock()
	a.limits = loaded.limits
	a.segments = loaded.segments
	a.byGen = loaded.byGen
	a.active = loaded.active
	a.open = loaded.open
	a.nextGen = loaded.nextGen
	a.lastScan = loaded.lastScan
	a.spent = loaded.spent
	a.stats = loaded.stats
	a.mu.Unlock()
	return nil
}

func decodeArena(data []byte) (*MeshIndexArena, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, ErrBadLedger
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var ledger arenaLedger
	if err := dec.Decode(&ledger); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, ErrBadLedger
	}
	if !validLimits(ledger.Limits) {
		return nil, ErrBadLedger
	}

	type segmentPair struct {
		view     SegmentView
		nextSlot int
	}
	pairs := make([]segmentPair, 0, len(ledger.Segments))
	if len(ledger.Segments) > ledger.Limits.MaxSegments {
		return nil, ErrBadLedger
	}
	for i, view := range ledger.Segments {
		pair := segmentPair{view: view}
		if i < len(ledger.NextSlots) {
			pair.nextSlot = ledger.NextSlots[i]
		}
		pairs = append(pairs, pair)
	}
	if len(ledger.NextSlots) > 0 && len(ledger.NextSlots) != len(ledger.Segments) {
		return nil, ErrBadLedger
	}
	sort.Slice(pairs, func(i, j int) bool {
		return pairs[i].view.Generation < pairs[j].view.Generation
	})

	maxGen := uint64(0)
	openSeen := uint64(0)
	activeSeen := false
	for i, pair := range pairs {
		view := pair.view
		if view.Generation == 0 || (i > 0 && pairs[i-1].view.Generation == view.Generation) {
			return nil, ErrBadLedger
		}
		if view.Generation > maxGen {
			maxGen = view.Generation
		}
		if view.Slots <= 0 || view.Spans < 0 || view.Bytes < 0 {
			return nil, ErrBadLedger
		}
		if view.Open && (view.Sealed || view.Retired) {
			return nil, ErrBadLedger
		}
		if !view.Open && !view.Sealed && !view.Retired {
			return nil, ErrBadLedger
		}
		if view.Retired && !view.Sealed {
			return nil, ErrBadLedger
		}
		if view.Open {
			openSeen++
			if ledger.Open != view.Generation {
				return nil, ErrBadLedger
			}
		}
		if view.Sealed && !view.Retired {
			if ledger.Active != view.Generation {
				return nil, ErrBadLedger
			}
			activeSeen = true
		}
	}
	if ledger.Open != 0 && openSeen != 1 {
		return nil, ErrBadLedger
	}
	if ledger.Open == 0 && openSeen != 0 {
		return nil, ErrBadLedger
	}
	if ledger.Active != 0 && !activeSeen {
		return nil, ErrBadLedger
	}
	if ledger.Active == 0 && activeSeen {
		return nil, ErrBadLedger
	}
	if ledger.Active != 0 && ledger.Active == ledger.Open {
		return nil, ErrBadLedger
	}
	if ledger.NextGen == 0 || ledger.NextGen <= maxGen {
		return nil, ErrBadLedger
	}
	if ledger.Spent < 0 || ledger.Spent > ledger.Limits.AdmitBudget {
		return nil, ErrBadLedger
	}

	segments := make([]*segmentEntry, 0, len(pairs))
	byGen := make(map[uint64]*segmentEntry, len(pairs))
	spansByGen := make(map[uint64][]SpanView)
	for _, span := range ledger.Spans {
		if span.Generation == 0 {
			return nil, ErrBadLedger
		}
		spansByGen[span.Generation] = append(spansByGen[span.Generation], span)
	}
	knownGens := make(map[uint64]struct{}, len(pairs))
	for _, pair := range pairs {
		knownGens[pair.view.Generation] = struct{}{}
	}
	for generation := range spansByGen {
		if _, ok := knownGens[generation]; !ok {
			return nil, ErrBadLedger
		}
	}

	totalLive := 0
	for _, pair := range pairs {
		view := pair.view
		if _, exists := byGen[view.Generation]; exists {
			return nil, ErrBadLedger
		}
		seg := &segmentEntry{
			view:      view,
			spans:     make(map[string]*spanEntry),
			nextSlot:  pair.nextSlot,
			useBitmap: usesBitmap(view.Slots),
		}
		if seg.nextSlot < 0 {
			return nil, ErrBadLedger
		}

		raw := spansByGen[view.Generation]
		slots := make(map[int]struct{}, len(raw))
		intervals := make([]liveInterval, 0, len(raw))
		maxSlot := -1
		for _, span := range raw {
			if span.MeshID == "" || span.Offset < 0 || span.Length <= 0 || span.Slot < 0 {
				return nil, ErrBadLedger
			}
			if span.Offset > view.Slots || span.Length > view.Slots-span.Offset {
				return nil, ErrBadLedger
			}
			if _, exists := slots[span.Slot]; exists {
				return nil, ErrBadLedger
			}
			slots[span.Slot] = struct{}{}
			if _, exists := seg.spans[span.MeshID]; exists {
				return nil, ErrBadLedger
			}
			entry := &spanEntry{view: span}
			seg.spans[span.MeshID] = entry
			intervals = append(intervals, liveInterval{
				start: span.Offset,
				end:   span.Offset + span.Length,
			})
			if span.Slot > maxSlot {
				maxSlot = span.Slot
			}
		}

		sort.Slice(intervals, func(i, j int) bool {
			return intervals[i].start < intervals[j].start
		})
		for i := 1; i < len(intervals); i++ {
			if intervals[i].start < intervals[i-1].end {
				return nil, ErrBadLedger
			}
		}

		if maxSlot == maxInt {
			return nil, ErrBadLedger
		}
		wantNext := maxSlot + 1
		if len(ledger.NextSlots) == 0 {
			seg.nextSlot = wantNext
		} else if seg.nextSlot < wantNext {
			return nil, ErrBadLedger
		}

		live := 0
		var bytes int64
		for _, entry := range seg.spans {
			if entry.view.Retired {
				continue
			}
			live++
			bytes += spanBytes(entry.view.Length)
			if !view.Retired {
				seg.occupy(entry.view.Offset, entry.view.Offset+entry.view.Length)
			}
		}
		if view.Spans != live || view.Bytes != bytes {
			return nil, ErrBadLedger
		}
		seg.view.Spans = live
		seg.view.Bytes = bytes
		totalLive += live

		segments = append(segments, seg)
		byGen[view.Generation] = seg
	}

	if ledger.Stats.Segments != len(segments) || ledger.Stats.Spans != totalLive {
		return nil, ErrBadLedger
	}
	if ledger.Stats.BudgetSpent != ledger.Spent {
		return nil, ErrBadLedger
	}
	if ledger.Stats.Opens < 0 || ledger.Stats.Seals < 0 || ledger.Stats.Flips < 0 ||
		ledger.Stats.Admits < 0 || ledger.Stats.Moves < 0 || ledger.Stats.Retires < 0 ||
		ledger.Stats.Compacts < 0 || ledger.Stats.Lookups < 0 || ledger.Stats.Hits < 0 ||
		ledger.Stats.Misses < 0 || ledger.Stats.Rejected < 0 || ledger.Stats.Probes < 0 ||
		ledger.Stats.BudgetSpent < 0 {
		return nil, ErrBadLedger
	}
	if ledger.Stats.Hits+ledger.Stats.Misses != ledger.Stats.Lookups {
		return nil, ErrBadLedger
	}
	if ledger.LastScan < 0 || ledger.LastScan > int64(ledger.Limits.MaxProbePerLookup) {
		return nil, ErrBadLedger
	}

	return &MeshIndexArena{
		limits:   ledger.Limits,
		segments: segments,
		byGen:    byGen,
		active:   ledger.Active,
		open:     ledger.Open,
		nextGen:  ledger.NextGen,
		lastScan: ledger.LastScan,
		spent:    ledger.Spent,
		stats:    ledger.Stats,
	}, nil
}

// arenaLedger is the serialized form written by ExportArena.
type arenaLedger struct {
	Limits    ArenaLimits
	NextGen   uint64
	Active    uint64
	Open      uint64
	Segments  []SegmentView
	Spans     []SpanView
	Spent     int64
	Stats     ArenaStats
	NextSlots []int
	LastScan  int64
}
