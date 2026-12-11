package task

import "sort"

func (a *MeshIndexArena) latestSpanLocked(meshID string) (*segmentEntry, *spanEntry) {
	for i := len(a.segments) - 1; i >= 0; i-- {
		seg := a.segments[i]
		if entry, ok := seg.spans[meshID]; ok {
			return seg, entry
		}
	}
	return nil, nil
}

func validSpanGeometry(seg *segmentEntry, offset, length int) error {
	if offset < 0 || length <= 0 {
		return ErrInvalidArgument
	}
	if offset > seg.view.Slots || length > seg.view.Slots-offset {
		return ErrSpanOutsideSlot
	}
	return nil
}

// admitNewLocked performs the common admission checks and commits the new
// record only after every bound has been checked.
func (a *MeshIndexArena) admitNewLocked(meshID string, offset, length int) (*spanEntry, error) {
	seg := a.findSegmentLocked(a.open)
	if seg == nil || !seg.view.Open || seg.view.Retired {
		return nil, ErrNoOpenSegment
	}
	if meshID == "" {
		return nil, ErrInvalidArgument
	}
	if err := validSpanGeometry(seg, offset, length); err != nil {
		return nil, err
	}
	if _, exists := seg.spans[meshID]; exists {
		return nil, ErrSpanExists
	}
	if a.spent >= a.limits.AdmitBudget {
		return nil, ErrAdmitBudget
	}
	if seg.view.Spans >= a.limits.MaxSpansPerSegment {
		return nil, ErrSpanCap
	}
	if !seg.rangeFree(offset, offset+length) {
		return nil, ErrSpanOverlap
	}

	entry := &spanEntry{view: SpanView{
		MeshID:     meshID,
		Generation: seg.view.Generation,
		Offset:     offset,
		Length:     length,
		Slot:       seg.nextSlot,
	}}
	seg.nextSlot++
	seg.spans[meshID] = entry
	seg.addLiveLocked(entry)
	a.spent++
	a.stats.Admits++
	a.stats.BudgetSpent = a.spent
	a.stats.Spans++
	return entry, nil
}

// AdmitSpan places one mesh index span into the open segment.
func (a *MeshIndexArena) AdmitSpan(meshID string, offset, length int) (SpanView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, err := a.admitNewLocked(meshID, offset, length)
	if err != nil {
		return SpanView{}, a.rejectLocked(err)
	}
	return entry.view, nil
}

func (a *MeshIndexArena) moveWithinSegmentLocked(seg *segmentEntry, source *spanEntry, offset, length int) (SpanView, error) {
	if a.spent >= a.limits.AdmitBudget {
		return SpanView{}, ErrAdmitBudget
	}
	wasLive := !source.view.Retired && !seg.view.Retired
	if !wasLive && seg.view.Spans >= a.limits.MaxSpansPerSegment {
		return SpanView{}, ErrSpanCap
	}

	// The old extent is not an admitted target for this move, so temporarily
	// take it out of the overlap directory and restore it if validation fails.
	if wasLive {
		seg.release(source.view.Offset, source.view.Offset+source.view.Length)
	}
	if !seg.rangeFree(offset, offset+length) {
		if wasLive {
			seg.occupy(source.view.Offset, source.view.Offset+source.view.Length)
		}
		return SpanView{}, ErrSpanOverlap
	}

	if wasLive {
		seg.view.Spans--
		seg.view.Bytes -= spanBytes(source.view.Length)
		if seg.view.Bytes < 0 {
			seg.view.Bytes = 0
		}
		a.stats.Spans--
		a.stats.Retires++
	}
	source.view.Retired = true

	entry := &spanEntry{view: SpanView{
		MeshID:     source.view.MeshID,
		Generation: seg.view.Generation,
		Offset:     offset,
		Length:     length,
		Slot:       seg.nextSlot,
	}}
	seg.nextSlot++
	seg.spans[entry.view.MeshID] = entry
	seg.addLiveLocked(entry)
	a.spent++
	a.stats.Admits++
	a.stats.BudgetSpent = a.spent
	a.stats.Spans++
	a.stats.Moves++
	return entry.view, nil
}

// MoveSpan admits one mesh span into the open segment and retires its previous
// span.
func (a *MeshIndexArena) MoveSpan(meshID string, offset, length int) (SpanView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	seg := a.findSegmentLocked(a.open)
	if seg == nil || !seg.view.Open || seg.view.Retired {
		return SpanView{}, a.rejectLocked(ErrNoOpenSegment)
	}
	if meshID == "" {
		return SpanView{}, a.rejectLocked(ErrInvalidArgument)
	}
	if err := validSpanGeometry(seg, offset, length); err != nil {
		return SpanView{}, a.rejectLocked(err)
	}

	sourceSeg, source := a.latestSpanLocked(meshID)
	if source == nil {
		return SpanView{}, a.rejectLocked(ErrSpanMissing)
	}
	if sourceSeg == seg {
		view, err := a.moveWithinSegmentLocked(seg, source, offset, length)
		if err != nil {
			return SpanView{}, a.rejectLocked(err)
		}
		return view, nil
	}

	entry, err := a.admitNewLocked(meshID, offset, length)
	if err != nil {
		return SpanView{}, a.rejectLocked(err)
	}

	wasLive := !source.view.Retired
	if wasLive {
		sourceSeg.release(source.view.Offset, source.view.Offset+source.view.Length)
		sourceSeg.view.Spans--
		sourceSeg.view.Bytes -= spanBytes(source.view.Length)
		if sourceSeg.view.Bytes < 0 {
			sourceSeg.view.Bytes = 0
		}
		a.stats.Spans--
		a.stats.Retires++
	}
	source.view.Retired = true
	a.stats.Moves++
	return entry.view, nil
}

// RetireSpan removes one span from the segment of the given generation.
func (a *MeshIndexArena) RetireSpan(meshID string, generation uint64) (SpanView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if meshID == "" {
		return SpanView{}, a.rejectLocked(ErrInvalidArgument)
	}
	seg := a.findSegmentLocked(generation)
	var entry *spanEntry
	if seg != nil {
		entry = seg.spans[meshID]
	}
	if entry == nil {
		actualSeg, actual := a.latestSpanLocked(meshID)
		if actual == nil {
			return SpanView{}, a.rejectLocked(ErrSpanMissing)
		}
		if actual.view.Generation != generation {
			return SpanView{}, a.rejectLocked(ErrStaleGeneration)
		}
		seg, entry = actualSeg, actual
	}
	if entry == nil {
		return SpanView{}, a.rejectLocked(ErrSpanMissing)
	}
	if entry.view.Generation != generation {
		return SpanView{}, a.rejectLocked(ErrStaleGeneration)
	}
	if entry.view.Retired {
		return SpanView{}, a.rejectLocked(ErrSpanMissing)
	}

	wasLive := !entry.view.Retired
	seg.release(entry.view.Offset, entry.view.Offset+entry.view.Length)
	if wasLive {
		if seg.view.Spans > 0 {
			seg.view.Spans--
		}
		seg.view.Bytes -= spanBytes(entry.view.Length)
		if seg.view.Bytes < 0 {
			seg.view.Bytes = 0
		}
		a.stats.Spans--
		a.stats.Retires++
	}
	entry.view.Retired = true
	view := entry.view
	delete(seg.spans, meshID)
	return view, nil
}

// SpanOf reports one span of a specific segment generation.
func (a *MeshIndexArena) SpanOf(meshID string, generation uint64) (SpanView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seg := a.findSegmentLocked(generation)
	if seg == nil {
		return SpanView{}, false
	}
	entry, ok := seg.spans[meshID]
	if !ok {
		return SpanView{}, false
	}
	view := entry.view
	view.Retired = view.Retired || seg.view.Retired
	return view, true
}

// ListSpans reports the live spans of one segment generation ordered by slot.
func (a *MeshIndexArena) ListSpans(generation uint64) []SpanView {
	a.mu.Lock()
	defer a.mu.Unlock()
	seg := a.findSegmentLocked(generation)
	if seg == nil {
		return nil
	}
	out := make([]SpanView, 0, seg.view.Spans)
	for _, entry := range seg.spans {
		if !entry.view.Retired {
			view := entry.view
			view.Retired = seg.view.Retired
			out = append(out, view)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	return out
}

// Lookup resolves one mesh through the active segment generation.
func (a *MeshIndexArena) Lookup(meshID string) (SpanView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stats.Lookups++
	seg := a.activeSegmentLocked()
	if seg == nil {
		a.lastScan = 0
		a.stats.Misses++
		return SpanView{}, false
	}

	// A hash-keyed directory inspects one span record. The bound is kept for
	// callers that size lookup batches from MaxProbePerLookup.
	a.lastScan = 1
	a.stats.Probes++
	entry, ok := seg.spans[meshID]
	if !ok || entry.view.Retired {
		a.stats.Misses++
		return SpanView{}, false
	}
	a.stats.Hits++
	return entry.view, true
}

// OpenGeneration reports the generation of the open segment.
func (a *MeshIndexArena) OpenGeneration() (uint64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seg := a.findSegmentLocked(a.open)
	if seg == nil || !seg.view.Open || seg.view.Retired {
		return 0, false
	}
	return seg.view.Generation, true
}
