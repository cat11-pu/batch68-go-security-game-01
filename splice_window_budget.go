package task

// OpenWindow sets the overlap window length in frames for one slice. Any
// previously armed splice is discarded and the margin is reset so a shorter
// window can never start from a negative remainder.
func (s *SliceSpliceScheduler) OpenWindow(id string, frames int) (SliceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		s.reject()
		return SliceView{}, ErrSliceMissing
	}
	if frames <= 0 {
		s.reject()
		return SliceView{}, ErrInvalidArgument
	}
	if frames > s.limits.MaxOverlapFrames || frames > entry.view.SourceEnd-entry.view.SourceStart {
		s.reject()
		return SliceView{}, ErrWindowTooLong
	}
	entry.view.OverlapFrames = frames
	entry.view.WindowOpen = true
	entry.pending = SpliceView{}
	entry.budget = 0
	s.stats.Windows++
	return entry.view, nil
}

// WindowFrames reports the overlap window length of one slice.
func (s *SliceSpliceScheduler) WindowFrames(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		return 0, false
	}
	return entry.view.OverlapFrames, true
}

// spliceCost converts an overlap window into the stretched frames it spends.
// Callers must hold mu.
func spliceCost(overlap, permille int) int64 {
	return int64(overlap) * int64(permille) / 1000
}

// ScheduleSplice arms a splice at the given source position. The budget is
// charged once, up front, so an exhausted budget rejects the whole request
// without queueing anything.
func (s *SliceSpliceScheduler) ScheduleSplice(id string, at int) (SpliceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		s.reject()
		return SpliceView{}, ErrSliceMissing
	}
	if !entry.view.WindowOpen {
		s.reject()
		return SpliceView{}, ErrSpliceNotArmed
	}
	if entry.pending.Armed {
		s.reject()
		return SpliceView{}, ErrInvalidArgument
	}
	if at < entry.view.SourceStart || at >= entry.view.SourceEnd {
		s.reject()
		return SpliceView{}, ErrSpliceOutsideSpan
	}
	cost := spliceCost(entry.view.OverlapFrames, entry.view.StretchPermille)
	if cost > s.limits.StretchBudget-s.spent {
		s.reject()
		return SpliceView{}, ErrStretchBudget
	}
	splice := SpliceView{
		SliceID:         id,
		SeamGeneration:  entry.view.SeamGeneration + 1,
		From:            at,
		To:              at + 2*entry.view.OverlapFrames,
		StretchedFrames: int(cost),
		Armed:           true,
	}
	entry.pending = splice
	entry.budget = cost
	s.spent += cost
	s.stats.BudgetSpent = s.spent
	s.stats.Schedules++
	return splice, nil
}

// AdvanceStretch consumes frames from the armed splice. Over-advancing past
// the remaining margin is refused before any state changes, so the margin can
// never go negative.
func (s *SliceSpliceScheduler) AdvanceStretch(id string, frames int) (SpliceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		s.reject()
		return SpliceView{}, ErrSliceMissing
	}
	if !entry.pending.Armed {
		s.reject()
		return SpliceView{}, ErrSpliceNotArmed
	}
	if frames <= 0 || frames > entry.pending.StretchedFrames {
		s.reject()
		return SpliceView{}, ErrInvalidArgument
	}
	entry.pending.From += frames
	entry.pending.StretchedFrames -= frames
	s.stats.Advances++
	return entry.pending, nil
}

// SpliceState reports the armed splice of one slice.
func (s *SliceSpliceScheduler) SpliceState(id string) (SpliceView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok || !entry.pending.Armed {
		return SpliceView{}, false
	}
	return entry.pending, true
}

// CommitSplice finishes the armed splice and advances the seam generation.
// The whole check-and-settle runs under the scheduler lock, so two threads
// committing the same slice can only succeed once: the second call finds no
// armed splice. A commit touches exactly one slice record.
func (s *SliceSpliceScheduler) CommitSplice(id string) (SliceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	s.scans = 1
	s.stats.Scans = 1
	if !ok || !entry.pending.Armed {
		return SliceView{}, ErrSpliceNotArmed
	}
	entry.pending = SpliceView{}
	entry.budget = 0
	entry.view.SeamGeneration++
	s.bumpGeneration(entry)
	entry.closeWindowAfterCommit()
	s.stats.Commits++
	return entry.view, nil
}

// closeWindowAfterCommit settles the window part of a commit while keeping
// the freshly advanced seam generation. Callers must hold mu.
func (e *spliceEntry) closeWindowAfterCommit() {
	e.view.WindowOpen = false
	e.view.OverlapFrames = 0
}

// AbortSplice abandons the armed splice without advancing the seam
// generation. The window and its length stay open for the next attempt.
func (s *SliceSpliceScheduler) AbortSplice(id string) (SliceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok || !entry.pending.Armed {
		return SliceView{}, ErrSpliceNotArmed
	}
	entry.pending = SpliceView{}
	entry.budget = 0
	s.stats.Aborts++
	return entry.view, nil
}

// BudgetLeft reports how many stretched frames the scheduler may still spend.
func (s *SliceSpliceScheduler) BudgetLeft() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limits.StretchBudget - s.spent
}

// ResolvePosition maps a source position into the stretched timeline. The
// source span start is the origin; the offset grows by the current stretch
// ratio of the slice.
func (s *SliceSpliceScheduler) ResolvePosition(id string, position int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.slices[id]
	if !ok {
		s.reject()
		return 0, ErrSliceMissing
	}
	if position < entry.view.SourceStart || position >= entry.view.SourceEnd {
		s.reject()
		return 0, ErrSpliceOutsideSpan
	}
	offset := int64(position-entry.view.SourceStart) * int64(entry.view.StretchPermille) / 1000
	return int(offset), nil
}
