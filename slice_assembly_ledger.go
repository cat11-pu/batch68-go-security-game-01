package task

// AttachSlice records one slice of a frame. The slice index must fall inside
// the frame plan, may be attached at most once and must carry the current
// assembler generation; a sealed, queued or presented frame accepts no more
// slices.
func (a *SliceFrameAssembler) AttachSlice(frame uint64, index, ptsMs int, generation uint64) (SliceView, error) {
	return SliceView{}, errNotImplemented
}

// SealFrame closes collection of one frame once every planned slice is present
// and places the frame at the end of the pending queue.
func (a *SliceFrameAssembler) SealFrame(frame uint64) (FrameView, error) {
	return FrameView{}, errNotImplemented
}

// AbandonFrame discards one buffered frame and its slices without
// presenting it.
func (a *SliceFrameAssembler) AbandonFrame(frame uint64) (FrameView, error) {
	return FrameView{}, errNotImplemented
}

// SlicesOf returns every attached slice of one frame ordered by slice index.
func (a *SliceFrameAssembler) SlicesOf(frame uint64) ([]SliceView, error) {
	return nil, errNotImplemented
}

// MissingSlices returns the slice indexes still missing from a collecting frame.
func (a *SliceFrameAssembler) MissingSlices(frame uint64) ([]int, error) {
	return nil, errNotImplemented
}

// PresentFrame marks one sealed or queued frame as presented, advances the
// presentation watermark and retires the frame.
func (a *SliceFrameAssembler) PresentFrame(frame uint64) (FrameView, error) {
	return FrameView{}, errNotImplemented
}
