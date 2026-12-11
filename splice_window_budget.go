package task

// OpenWindow sets the overlap window length in frames for one slice.
func (s *SliceSpliceScheduler) OpenWindow(id string, frames int) (SliceView, error) {
	return SliceView{}, errNotImplemented
}

// WindowFrames reports the overlap window length of one slice.
func (s *SliceSpliceScheduler) WindowFrames(id string) (int, bool) {
	return 0, false
}

// ScheduleSplice arms a splice at the given source position.
func (s *SliceSpliceScheduler) ScheduleSplice(id string, at int) (SpliceView, error) {
	return SpliceView{}, errNotImplemented
}

// AdvanceStretch consumes frames from the armed splice.
func (s *SliceSpliceScheduler) AdvanceStretch(id string, frames int) (SpliceView, error) {
	return SpliceView{}, errNotImplemented
}

// SpliceState reports the armed splice of one slice.
func (s *SliceSpliceScheduler) SpliceState(id string) (SpliceView, bool) {
	return SpliceView{}, false
}

// CommitSplice finishes the armed splice and advances the seam generation.
func (s *SliceSpliceScheduler) CommitSplice(id string) (SliceView, error) {
	return SliceView{}, errNotImplemented
}

// AbortSplice abandons the armed splice without advancing the seam generation.
func (s *SliceSpliceScheduler) AbortSplice(id string) (SliceView, error) {
	return SliceView{}, errNotImplemented
}

// BudgetLeft reports how many stretched frames the scheduler may still spend.
func (s *SliceSpliceScheduler) BudgetLeft() int64 {
	return 0
}

// ResolvePosition maps a source position into the stretched timeline.
func (s *SliceSpliceScheduler) ResolvePosition(id string, position int) (int, error) {
	return 0, errNotImplemented
}
