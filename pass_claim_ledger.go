package task

// OpenPass opens the next chroma pass of one plane. Pass numbers increase
// monotonically per plane and a plane never has two open passes at once.
func (l *ChromaTileLedger) OpenPass(id string) (PlaneView, error) {
	return PlaneView{}, errNotImplemented
}

// AbandonPass drops every tile claimed by the open pass and closes it without
// sealing. It reports how many claims were dropped.
func (l *ChromaTileLedger) AbandonPass(id string) (int, error) {
	return 0, errNotImplemented
}

// ClaimTile claims one tile for the open pass. The tile must lie inside the
// plane grid and must not already be claimed by the same pass. An exhausted
// claim capacity rejects the claim without recording it.
func (l *ChromaTileLedger) ClaimTile(id string, col, row int) (ClaimView, error) {
	return ClaimView{}, errNotImplemented
}

// ClaimRun claims an inclusive horizontal run of tiles for the open pass and
// reports how many claims were added. A run that is invalid, out of bounds,
// duplicated or over the claim capacity is rejected without recording any of
// its tiles.
func (l *ChromaTileLedger) ClaimRun(id string, row, startCol, endCol int) (int, error) {
	return 0, errNotImplemented
}

// SealPass closes the open pass and folds its claims into horizontal row
// spans. A pass without claims, a seal that would inspect more than
// MaxScanPerSeal records or one that would exceed MaxSpansPerPlane is rejected
// without changing the plane.
func (l *ChromaTileLedger) SealPass(id string) (SealView, error) {
	return SealView{}, errNotImplemented
}

// ClaimAt reports the claim at one position in the open pass claim buffer.
func (l *ChromaTileLedger) ClaimAt(id string, index int) (ClaimView, bool) {
	return ClaimView{}, false
}

// ClaimCount reports how many tiles the open pass has claimed.
func (l *ChromaTileLedger) ClaimCount(id string) int {
	return 0
}

// Scans reports how many claim records the last seal inspected.
func (l *ChromaTileLedger) Scans() int64 {
	return 0
}
