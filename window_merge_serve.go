package task

// StageRange adds one byte extent to the current staging window of a store.
// The extent must sit inside the store capacity, must match the current store
// generation, must not duplicate another staged extent and must not exceed the
// per-window range quota.
func (s *ExtentMergeService) StageRange(storeID string, start, end int64, generation uint64) (ExtentView, error) {
	return ExtentView{}, errNotImplemented
}

// SealWindow freezes the current staging window so that no new extent can
// enter it.
func (s *ExtentMergeService) SealWindow(storeID string) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// MergeWindow folds the sealed extents of the current window into one segment,
// merging adjacent or overlapping ranges inside the configured gap.
func (s *ExtentMergeService) MergeWindow(storeID string) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// ServeSegment hands out one built segment for serving. A segment can be
// served only once.
func (s *ExtentMergeService) ServeSegment(segmentID string) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// ReleaseSegment retires one serving segment and reports its reclaimed bytes.
func (s *ExtentMergeService) ReleaseSegment(segmentID string) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// SegmentOf returns the public view of one merged segment.
func (s *ExtentMergeService) SegmentOf(segmentID string) (SegmentView, bool) {
	return SegmentView{}, false
}

// SegmentsOf lists every segment produced for one store.
func (s *ExtentMergeService) SegmentsOf(storeID string) []SegmentView {
	return nil
}

// PendingExtents reports how many extents are still staged or sealed in the
// current window of one store.
func (s *ExtentMergeService) PendingExtents(storeID string) int {
	return 0
}

// RangesOf lists the merged ranges of one segment.
func (s *ExtentMergeService) RangesOf(segmentID string) []Range {
	return nil
}

// Stats reports the counters of the service.
func (s *ExtentMergeService) Stats() MergeStats {
	return MergeStats{}
}

// ExportMergeManifest exports stores, staging windows, segments and counters
// as an opaque byte string.
func (s *ExtentMergeService) ExportMergeManifest() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadMergeManifest replaces the whole service state with an exported manifest
// after validating the complete payload.
func (s *ExtentMergeService) LoadMergeManifest(data []byte) error {
	return errNotImplemented
}
