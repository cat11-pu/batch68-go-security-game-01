package task

// AddGOP indexes one group of pictures under the current source generation.
// The frame and time ranges must fall inside the source, must not overlap an
// indexed GOP, and must not exceed MaxSpanMs.
func (s *SeekIndex) AddGOP(id string, generation uint64, startFrame, endFrame, startMs, endMs int) (GOPView, error) {
	return GOPView{}, errNotImplemented
}

// RemoveGOP drops one GOP selected by its start frame and rebuilds the cursor.
func (s *SeekIndex) RemoveGOP(id string, startFrame int) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// GOPAt returns the indexed GOP whose start frame is the given frame.
func (s *SeekIndex) GOPAt(id string, startFrame int) (GOPView, bool) {
	return GOPView{}, false
}

// GOPs returns every live GOP of one source in timestamp order, including GOPs
// inherited from older generations.
func (s *SeekIndex) GOPs(id string) ([]GOPView, error) {
	return nil, errNotImplemented
}

// SetTolerance sets the coverage slack of one source. The slack extends a GOP
// coverage window but never widens the source duration.
func (s *SeekIndex) SetTolerance(id string, toleranceMs int) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// Tolerance reports the coverage slack of one source.
func (s *SeekIndex) Tolerance(id string) (int, bool) {
	return 0, false
}

// Span reports the frame span and time span covered by the merged GOP table.
func (s *SeekIndex) Span(id string) (int, int, bool) {
	return 0, 0, false
}

// Rebuild reorders one source's merged GOP table and its seek cursor.
func (s *SeekIndex) Rebuild(id string) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// SetGeneration advances one source to a new generation. Existing GOPs remain
// seekable as an inherited segment and writes under older generations become
// stale.
func (s *SeekIndex) SetGeneration(id string, generation uint64) (SourceView, error) {
	return SourceView{}, errNotImplemented
}
