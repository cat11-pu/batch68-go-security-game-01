package task

import "sort"

// OpenPass opens the next chroma pass of one plane. Pass numbers increase
// monotonically per plane and a plane never has two open passes at once.
func (l *ChromaTileLedger) OpenPass(id string) (PlaneView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return PlaneView{}, ErrPlaneMissing
	}
	if plane.openPass != 0 {
		l.stats.Rejected++
		return PlaneView{}, ErrPassOpen
	}
	plane.nextPass++
	plane.openPass = plane.nextPass
	plane.claims = plane.claims[:0]
	plane.claimed = make(map[int]struct{})
	l.stats.Opens++
	return plane.snapshot(), nil
}

// AbandonPass drops every tile claimed by the open pass and closes it without
// sealing. It reports how many claims were dropped.
func (l *ChromaTileLedger) AbandonPass(id string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return 0, ErrPlaneMissing
	}
	if plane.openPass == 0 {
		l.stats.Rejected++
		return 0, ErrPassClosed
	}
	dropped := len(plane.claims)
	for i := range plane.claims {
		plane.claims[i] = ClaimView{}
	}
	plane.claims = plane.claims[:0]
	plane.claimed = make(map[int]struct{})
	plane.openPass = 0
	l.stats.Abandons++
	return dropped, nil
}

// ClaimTile claims one tile for the open pass. The tile must lie inside the
// plane grid and must not already be claimed by the same pass. An exhausted
// claim capacity rejects the claim without recording it.
func (l *ChromaTileLedger) ClaimTile(id string, col, row int) (ClaimView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return ClaimView{}, ErrPlaneMissing
	}
	if plane.openPass == 0 {
		l.stats.Rejected++
		return ClaimView{}, ErrPassClosed
	}
	if col < 0 || col >= plane.cols || row < 0 || row >= plane.rows {
		l.stats.Rejected++
		return ClaimView{}, ErrTileOutside
	}
	key := plane.tileKey(col, row)
	if _, dup := plane.claimed[key]; dup {
		l.stats.Rejected++
		return ClaimView{}, ErrTileClaimed
	}
	if len(plane.claims) >= l.limits.MaxClaimsPerPass {
		l.stats.Rejected++
		return ClaimView{}, ErrClaimLimit
	}
	seq := len(plane.claims)
	claim := ClaimView{PlaneID: id, Pass: plane.openPass, Col: col, Row: row, Seq: seq}
	plane.claims = append(plane.claims, claim)
	plane.claimed[key] = struct{}{}
	l.stats.Claims++
	return claim, nil
}

// ClaimRun claims an inclusive horizontal run of tiles for the open pass and
// reports how many claims were added. A run that is invalid, out of bounds,
// duplicated or over the claim capacity is rejected without recording any of
// its tiles.
func (l *ChromaTileLedger) ClaimRun(id string, row, startCol, endCol int) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return 0, ErrPlaneMissing
	}
	if plane.openPass == 0 {
		l.stats.Rejected++
		return 0, ErrPassClosed
	}
	if startCol > endCol {
		l.stats.Rejected++
		return 0, ErrInvalidArgument
	}
	if row < 0 || row >= plane.rows || startCol < 0 || endCol >= plane.cols {
		l.stats.Rejected++
		return 0, ErrTileOutside
	}
	width := endCol - startCol + 1
	for col := startCol; col <= endCol; col++ {
		if _, dup := plane.claimed[plane.tileKey(col, row)]; dup {
			l.stats.Rejected++
			return 0, ErrTileClaimed
		}
	}
	if len(plane.claims)+width > l.limits.MaxClaimsPerPass {
		l.stats.Rejected++
		return 0, ErrClaimLimit
	}
	seq := len(plane.claims)
	for col := startCol; col <= endCol; col++ {
		claim := ClaimView{PlaneID: id, Pass: plane.openPass, Col: col, Row: row, Seq: seq}
		plane.claims = append(plane.claims, claim)
		plane.claimed[plane.tileKey(col, row)] = struct{}{}
		seq++
	}
	l.stats.Claims += int64(width)
	return width, nil
}

// SealPass closes the open pass and folds its claims into horizontal row
// spans. A pass without claims, a seal that would inspect more than
// MaxScanPerSeal records or one that would exceed MaxSpansPerPlane is rejected
// without changing the plane.
func (l *ChromaTileLedger) SealPass(id string) (SealView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		l.stats.Rejected++
		return SealView{}, ErrPlaneMissing
	}
	if plane.openPass == 0 {
		l.stats.Rejected++
		return SealView{}, ErrPassClosed
	}
	scanned := len(plane.claims)
	if scanned == 0 {
		l.stats.Rejected++
		return SealView{}, ErrPassEmpty
	}
	if scanned > l.limits.MaxScanPerSeal {
		l.stats.Rejected++
		l.stats.Scanned = int64(scanned)
		return SealView{}, ErrScanBudget
	}

	ordered := make([]ClaimView, scanned)
	copy(ordered, plane.claims)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Row != ordered[j].Row {
			return ordered[i].Row < ordered[j].Row
		}
		return ordered[i].Col < ordered[j].Col
	})

	built := make([]SpanView, 0, scanned)
	var tiles int64
	row := ordered[0].Row
	start := ordered[0].Col
	end := ordered[0].Col
	for i := 1; i < scanned; i++ {
		claim := ordered[i]
		if claim.Row == row && claim.Col == end+1 {
			end = claim.Col
			continue
		}
		built = append(built, SpanView{
			PlaneID:  id,
			Pass:     plane.openPass,
			Row:      row,
			StartCol: start,
			EndCol:   end,
			Tiles:    end - start + 1,
		})
		tiles += int64(end - start + 1)
		row, start, end = claim.Row, claim.Col, claim.Col
	}
	built = append(built, SpanView{
		PlaneID:  id,
		Pass:     plane.openPass,
		Row:      row,
		StartCol: start,
		EndCol:   end,
		Tiles:    end - start + 1,
	})
	tiles += int64(end - start + 1)

	if len(plane.spans)+len(built) > l.limits.MaxSpansPerPlane {
		l.stats.Rejected++
		l.stats.Scanned = int64(scanned)
		return SealView{}, ErrSpanLimit
	}

	pass := plane.openPass
	plane.spans = append(plane.spans, built...)
	plane.tiles += tiles
	plane.sealed = pass
	plane.openPass = 0
	for i := range plane.claims {
		plane.claims[i] = ClaimView{}
	}
	plane.claims = plane.claims[:0]
	plane.claimed = make(map[int]struct{})

	l.stats.Seals++
	l.stats.Spans += len(built)
	l.stats.Tiles += tiles
	l.stats.Scanned = int64(scanned)
	return SealView{
		PlaneID: id,
		Pass:    pass,
		Claims:  scanned,
		Spans:   len(built),
		Tiles:   tiles,
		Scanned: scanned,
	}, nil
}

// ClaimAt reports the claim at one position in the open pass claim buffer.
func (l *ChromaTileLedger) ClaimAt(id string, index int) (ClaimView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok || index < 0 || index >= len(plane.claims) {
		return ClaimView{}, false
	}
	return plane.claims[index], true
}

// ClaimCount reports how many tiles the open pass has claimed.
func (l *ChromaTileLedger) ClaimCount(id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	plane, ok := l.planes[id]
	if !ok {
		return 0
	}
	return len(plane.claims)
}

// Scans reports how many claim records the last seal inspected.
func (l *ChromaTileLedger) Scans() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.Scanned
}
