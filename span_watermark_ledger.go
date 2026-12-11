package task

// Spans reports every retained span of one plane in append order.
func (l *ChromaTileLedger) Spans(id string) []SpanView {
	return nil
}

// SpanAt reports the retained span at one position of the plane span table.
func (l *ChromaTileLedger) SpanAt(id string, index int) (SpanView, bool) {
	return SpanView{}, false
}

// SpanCount reports how many spans one plane retains.
func (l *ChromaTileLedger) SpanCount(id string) int {
	return 0
}

// CoveredTiles reports how many tiles the retained spans of one plane cover.
func (l *ChromaTileLedger) CoveredTiles(id string) int64 {
	return 0
}

// DropSpan removes the retained span that starts at the given row and column.
func (l *ChromaTileLedger) DropSpan(id string, row, startCol int) (SpanView, error) {
	return SpanView{}, errNotImplemented
}

// ResetPlane clears the claims, spans, pass state and watermark of one plane
// while keeping the plane bound to its grid.
func (l *ChromaTileLedger) ResetPlane(id string) (PlaneView, error) {
	return PlaneView{}, errNotImplemented
}

// AdvanceWatermark raises the eviction watermark of one plane and removes every
// span whose pass is not newer than the new watermark. The watermark must be
// newer than the current one and may not pass the last sealed pass.
func (l *ChromaTileLedger) AdvanceWatermark(id string, through uint64) (EvictView, error) {
	return EvictView{}, errNotImplemented
}

// Watermark reports the eviction watermark of one plane.
func (l *ChromaTileLedger) Watermark(id string) (uint64, bool) {
	return 0, false
}

// SealedPass reports the last sealed pass number of one plane.
func (l *ChromaTileLedger) SealedPass(id string) (uint64, bool) {
	return 0, false
}

// Stats reports the counters of the ledger.
func (l *ChromaTileLedger) Stats() LedgerStats {
	return l.stats
}

// ExportLedger exports the planes, claims, spans, watermarks and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (l *ChromaTileLedger) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole ledger state with an exported byte string after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (l *ChromaTileLedger) LoadLedger(data []byte) error {
	return errNotImplemented
}
