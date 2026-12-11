package task

// AppendEntry chains one audit entry under the next sequence. The entry must
// carry a non-empty operator and verb, must fit the segment, entry and payload
// budgets, and must not target an anchored or closed segment.
func (d *AuditAnchorDesk) AppendEntry(operator, verb string, payload []byte) (EntryView, error) {
	return EntryView{}, errNotImplemented
}

// CloseSegment seals the open segment at the given anchor generation. Closing
// an empty segment or a segment of another generation is rejected.
func (d *AuditAnchorDesk) CloseSegment(generation uint64) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// AnchorSegment produces the anchor checkpoint of the closed segment at the
// given generation. The anchor records the segment root and links the previous
// anchor digest.
func (d *AuditAnchorDesk) AnchorSegment(generation uint64) (AnchorView, error) {
	return AnchorView{}, errNotImplemented
}

// EntryOf reports the public view of one entry by sequence.
func (d *AuditAnchorDesk) EntryOf(seq uint64) (EntryView, bool) {
	return EntryView{}, false
}

// HeadAnchor reports the most recent anchor checkpoint.
func (d *AuditAnchorDesk) HeadAnchor() (AnchorView, bool) {
	return AnchorView{}, false
}

// AnchorOf reports one anchor checkpoint by generation.
func (d *AuditAnchorDesk) AnchorOf(generation uint64) (AnchorView, bool) {
	return AnchorView{}, false
}

// AnchorCount reports how many anchor checkpoints the desk holds.
func (d *AuditAnchorDesk) AnchorCount() int {
	return 0
}

// Stats reports the counters of the desk.
func (d *AuditAnchorDesk) Stats() DeskStats {
	return DeskStats{}
}
