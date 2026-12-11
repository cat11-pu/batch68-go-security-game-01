package task

import "sort"

// AttachSlice records one slice of a frame. The slice index must fall inside
// the frame plan, may be attached at most once and must carry the current
// assembler generation; a sealed, queued or presented frame accepts no more
// slices.
func (a *SliceFrameAssembler) AttachSlice(frame uint64, index, ptsMs int, generation uint64) (SliceView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if generation != a.generation {
		a.stats.Rejected++
		return SliceView{}, ErrStaleSlice
	}

	a.stats.Compares++
	rec, ok := a.frames[frame]
	if !ok {
		a.stats.Rejected++
		if a.isRetiredLocked(frame) {
			return SliceView{}, ErrFrameRetired
		}
		return SliceView{}, ErrFrameMissing
	}
	if a.isRetiredLocked(frame) {
		a.stats.Rejected++
		return SliceView{}, ErrFrameRetired
	}
	if rec.view.Stage != FrameCollecting {
		a.stats.Rejected++
		return SliceView{}, ErrFrameState
	}
	if index < 0 || index >= rec.view.Slices {
		a.stats.Rejected++
		return SliceView{}, ErrSliceIndex
	}

	at := sort.Search(len(rec.slices), func(i int) bool {
		return rec.slices[i].Index >= index
	})
	if at < len(rec.slices) && rec.slices[at].Index == index {
		a.stats.Rejected++
		return SliceView{}, ErrSliceRepeated
	}

	view := SliceView{
		Frame:      frame,
		Index:      index,
		PTSms:      ptsMs,
		Generation: generation,
		Compared:   1,
	}
	rec.slices = append(rec.slices, SliceView{})
	copy(rec.slices[at+1:], rec.slices[at:])
	rec.slices[at] = view
	rec.view.Attached++
	a.stats.Slices++
	return view, nil
}

// SealFrame closes collection of one frame once every planned slice is present
// and places the frame at the end of the pending queue.
func (a *SliceFrameAssembler) SealFrame(frame uint64) (FrameView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.frames[frame]
	if !ok {
		a.stats.Rejected++
		if a.isRetiredLocked(frame) {
			return FrameView{}, ErrFrameRetired
		}
		return FrameView{}, ErrFrameMissing
	}
	if a.isRetiredLocked(frame) {
		a.stats.Rejected++
		return FrameView{}, ErrFrameRetired
	}
	if rec.view.Stage != FrameCollecting {
		a.stats.Rejected++
		return FrameView{}, ErrFrameState
	}
	if rec.view.Attached != rec.view.Slices {
		a.stats.Rejected++
		return FrameView{}, ErrFrameIncomplete
	}
	if a.pendingN >= a.limits.MaxPendingFrames {
		a.stats.Rejected++
		return FrameView{}, ErrPendingCap
	}

	rec.view.Stage = FrameSealed
	a.pushSealedLocked(frame)
	a.stats.Seals++
	return rec.view, nil
}

// AbandonFrame discards one buffered frame and its slices without
// presenting it.
func (a *SliceFrameAssembler) AbandonFrame(frame uint64) (FrameView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.frames[frame]
	if !ok {
		a.stats.Rejected++
		if a.isRetiredLocked(frame) {
			return FrameView{}, ErrFrameRetired
		}
		return FrameView{}, ErrFrameMissing
	}
	if rec.view.Stage == FrameSealed || rec.view.Stage == FrameQueued {
		a.pendingN--
	}
	delete(a.frames, frame)
	a.stats.Frames--
	a.stats.Abandons++
	a.compactPendingLocked()
	view := rec.view
	view.Stage = FrameAbandoned
	return view, nil
}

// SlicesOf returns every attached slice of one frame ordered by slice index.
func (a *SliceFrameAssembler) SlicesOf(frame uint64) ([]SliceView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.frames[frame]
	if !ok {
		if a.isRetiredLocked(frame) {
			return nil, ErrFrameRetired
		}
		return nil, ErrFrameMissing
	}
	slices := make([]SliceView, len(rec.slices))
	copy(slices, rec.slices)
	return slices, nil
}

// MissingSlices returns the slice indexes still missing from a collecting frame.
func (a *SliceFrameAssembler) MissingSlices(frame uint64) ([]int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.frames[frame]
	if !ok {
		if a.isRetiredLocked(frame) {
			return nil, ErrFrameRetired
		}
		return nil, ErrFrameMissing
	}
	if rec.view.Stage != FrameCollecting {
		return nil, ErrFrameState
	}
	missing := make([]int, 0, rec.view.Slices-rec.view.Attached)
	next := 0
	for index := 0; index < rec.view.Slices; index++ {
		if next < len(rec.slices) && rec.slices[next].Index == index {
			next++
			continue
		}
		missing = append(missing, index)
	}
	return missing, nil
}

// PresentFrame marks one sealed or queued frame as presented, advances the
// presentation watermark and retires the frame.
func (a *SliceFrameAssembler) PresentFrame(frame uint64) (FrameView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.frames[frame]
	if !ok {
		a.stats.Rejected++
		if a.isRetiredLocked(frame) {
			return FrameView{}, ErrFrameRetired
		}
		return FrameView{}, ErrFrameMissing
	}
	if a.isRetiredLocked(frame) {
		a.stats.Rejected++
		return FrameView{}, ErrFrameRetired
	}
	if rec.view.Stage != FrameSealed && rec.view.Stage != FrameQueued {
		a.stats.Rejected++
		return FrameView{}, ErrFrameState
	}

	if rec.view.Stage == FrameSealed || rec.view.Stage == FrameQueued {
		a.pendingN--
	}
	delete(a.frames, frame)
	a.watermark = frame
	a.hasWater = true
	a.stats.Frames--
	a.stats.Presents++
	for id, other := range a.frames {
		if id > frame {
			continue
		}
		if other.view.Stage != FrameSealed && other.view.Stage != FrameQueued {
			continue
		}
		a.pendingN--
		delete(a.frames, id)
		a.stats.Frames--
		a.stats.Abandons++
	}
	a.compactPendingLocked()

	view := rec.view
	view.Stage = FramePresented
	return view, nil
}
