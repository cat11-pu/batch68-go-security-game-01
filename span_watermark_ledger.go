package task

// Spans reports every retained span of one plane in append order.
func (l *ChromaTileLedger) Spans(id string) []SpanView {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		return nil
	}
	out := make([]SpanView, len(plane.spans))
	copy(out, plane.spans)
	return out
}

// SpanAt reports the retained span at one position of the plane span table.
func (l *ChromaTileLedger) SpanAt(id string, index int) (SpanView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok || index < 0 || index >= len(plane.spans) {
		return SpanView{}, false
	}
	return plane.spans[index], true
}

// SpanCount reports how many spans one plane retains.
func (l *ChromaTileLedger) SpanCount(id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		return 0
	}
	return len(plane.spans)
}

// CoveredTiles reports how many tiles the retained spans of one plane cover.
func (l *ChromaTileLedger) CoveredTiles(id string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		return 0
	}
	return plane.tiles
}

// DropSpan removes the retained span that starts at the given row and column.
func (l *ChromaTileLedger) DropSpan(id string, row, startCol int) (SpanView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return SpanView{}, ErrPlaneMissing
	}
	index := -1
	for i, span := range plane.spans {
		if span.Row == row && span.StartCol == startCol {
			index = i
			break
		}
	}
	if index < 0 {
		l.stats.Rejected++
		return SpanView{}, ErrSpanMissing
	}
	dropped := plane.spans[index]
	plane.spans = append(plane.spans[:index], plane.spans[index+1:]...)
	plane.tiles -= int64(dropped.Tiles)
	l.stats.Spans--
	l.stats.Tiles -= int64(dropped.Tiles)
	return dropped, nil
}

// ResetPlane clears the claims, spans, pass state and watermark of one plane
// while keeping the plane bound to its grid.
func (l *ChromaTileLedger) ResetPlane(id string) (PlaneView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneMissing
	}
	l.stats.Spans -= len(plane.spans)
	l.stats.Tiles -= plane.tiles
	plane.openPass = 0
	plane.nextPass = 0
	plane.sealed = 0
	plane.watermark = 0
	plane.claims = nil
	plane.spans = nil
	plane.claimed = make(map[int]struct{})
	plane.tiles = 0
	return plane.snapshot(), nil
}

// AdvanceWatermark raises the eviction watermark of one plane and removes every
// span whose pass is not newer than the new watermark. The watermark must be
// newer than the current one and may not pass the last sealed pass.
func (l *ChromaTileLedger) AdvanceWatermark(id string, through uint64) (EvictView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return EvictView{}, ErrPlaneMissing
	}
	if through <= plane.watermark {
		l.stats.Rejected++
		l.stats.Stale++
		return EvictView{}, ErrWatermarkStale
	}
	if through > plane.sealed {
		l.stats.Rejected++
		l.stats.Stale++
		return EvictView{}, ErrWatermarkAhead
	}

	kept := plane.spans[:0]
	removedSpans := 0
	var removedTiles int64
	for _, span := range plane.spans {
		if span.Pass <= through {
			removedSpans++
			removedTiles += int64(span.Tiles)
			continue
		}
		kept = append(kept, span)
	}
	plane.spans = kept
	plane.tiles -= removedTiles
	plane.watermark = through

	l.stats.Evictions++
	l.stats.Spans -= removedSpans
	l.stats.Tiles -= removedTiles
	return EvictView{
		PlaneID: id,
		Through: through,
		Spans:   removedSpans,
		Tiles:   removedTiles,
	}, nil
}

// Watermark reports the eviction watermark of one plane.
func (l *ChromaTileLedger) Watermark(id string) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		return 0, false
	}
	return plane.watermark, true
}

// SealedPass reports the last sealed pass number of one plane.
func (l *ChromaTileLedger) SealedPass(id string) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		return 0, false
	}
	return plane.sealed, true
}

// Stats reports the counters of the ledger.
func (l *ChromaTileLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}
