package task

// AdjustSpan moves one group to a new depth span at the given frame. The
// frame must still be the current one and must not be frozen.
func (b *BlendGroupBoard) AdjustSpan(id string, near, far float64, frame uint64) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// SetAlpha replaces the opacity of one group at the given frame.
func (b *BlendGroupBoard) SetAlpha(id string, alpha float64, frame uint64) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// ListGroups reports every group of the current frame ordered by near depth
// and then by identifier.
func (b *BlendGroupBoard) ListGroups() []GroupView {
	return nil
}

// GroupCount reports how many groups the current frame holds.
func (b *BlendGroupBoard) GroupCount() int {
	return 0
}

// SpanOverlap reports how much depth the spans of two groups share. Disjoint
// spans report zero.
func (b *BlendGroupBoard) SpanOverlap(first, second string) (float64, error) {
	return 0, errNotImplemented
}

// AlphaSum reports the accumulated opacity of every group in the current
// frame.
func (b *BlendGroupBoard) AlphaSum() float64 {
	return 0
}

// FragmentsOf reports the fragment count of one group.
func (b *BlendGroupBoard) FragmentsOf(id string) (int, bool) {
	return 0, false
}

// FrameGroups reports the groups of the current frame in submission order.
func (b *BlendGroupBoard) FrameGroups() []GroupView {
	return nil
}
