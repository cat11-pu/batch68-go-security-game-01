package task

// AttachReader registers one reader at the given start page. The reader begins
// in the idle phase with the minimum readahead window and the full lease
// credit.
func (l *WindowResidencyLedger) AttachReader(readerID string, startPage int64) (ReaderView, error) {
	return ReaderView{}, errNotImplemented
}

// AdvanceCursor moves one reader cursor to the given page. A page directly
// after the cursor warms the window and doubles it up to the maximum; a
// backward or distant page cools the reader, shrinks the window and expires
// the leases that were granted under the previous direction.
func (l *WindowResidencyLedger) AdvanceCursor(readerID string, pageNo int64) (ReaderView, error) {
	return ReaderView{}, errNotImplemented
}

// PlanWindow reports the window a reader may lease next, clamped by the
// current ahead span, the lease limit and the reader credit.
func (l *WindowResidencyLedger) PlanWindow(readerID string, maxPages int) (WindowPlan, error) {
	return WindowPlan{}, errNotImplemented
}

// TrimReader drops the unpinned pages of one reader, expires its open leases
// and advances the reader epoch. Pinned pages survive the trim.
func (l *WindowResidencyLedger) TrimReader(readerID string) (ReaderView, error) {
	return ReaderView{}, errNotImplemented
}

// DetachReader forgets one reader after dropping its pages. A reader that
// still has pinned pages is refused.
func (l *WindowResidencyLedger) DetachReader(readerID string) (ReaderView, error) {
	return ReaderView{}, errNotImplemented
}

// ReaderOf returns the public view of one reader.
func (l *WindowResidencyLedger) ReaderOf(readerID string) (ReaderView, bool) {
	return ReaderView{}, false
}
