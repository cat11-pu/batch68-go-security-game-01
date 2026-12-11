package task

// AddGOP indexes one group of pictures under the current source generation.
// The frame and time ranges must fall inside the source, must not overlap an
// indexed GOP, and must not exceed MaxSpanMs.
func (s *SeekIndex) AddGOP(id string, generation uint64, startFrame, endFrame, startMs, endMs int) (GOPView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (GOPView, error) {
		s.stats.Rejected++
		return GOPView{}, err
	}
	entry, ok := s.sources[id]
	if !ok {
		return reject(ErrSourceMissing)
	}
	if generation != entry.view.Generation {
		return reject(ErrStaleGeneration)
	}
	if startFrame < 0 || endFrame < startFrame || endFrame >= entry.view.Frames ||
		startMs < 0 || endMs < startMs {
		return reject(ErrInvalidArgument)
	}
	if endMs-startMs > s.cfg.MaxSpanMs {
		return reject(ErrInvalidArgument)
	}
	if len(entry.byTime) >= s.cfg.MaxGOPs {
		return reject(ErrGOPLimit)
	}
	timePos := entry.timePos(startMs)
	if timePos < len(entry.byTime) && entry.byTime[timePos].startMs <= endMs {
		return reject(ErrGOPOverlap)
	}
	if timePos > 0 && entry.byTime[timePos-1].endMs >= startMs {
		return reject(ErrGOPOverlap)
	}
	framePos := entry.framePos(startFrame)
	if framePos < len(entry.byFrame) && entry.byFrame[framePos].startFrame <= endFrame {
		return reject(ErrGOPOverlap)
	}
	if framePos > 0 && entry.byFrame[framePos-1].endFrame >= startFrame {
		return reject(ErrGOPOverlap)
	}
	rec := &gopRecord{
		generation: generation,
		startFrame: startFrame,
		endFrame:   endFrame,
		startMs:    startMs,
		endMs:      endMs,
	}
	entry.insertRecord(rec, timePos, framePos)
	entry.view.GOPs++
	s.seq++
	s.stats.GOPs++
	return entry.gopView(rec, timePos), nil
}

// RemoveGOP drops one GOP selected by its start frame and rebuilds the cursor.
func (s *SeekIndex) RemoveGOP(id string, startFrame int) (SourceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (SourceView, error) {
		s.stats.Rejected++
		return SourceView{}, err
	}
	entry, ok := s.sources[id]
	if !ok {
		return reject(ErrSourceMissing)
	}
	framePos := entry.framePos(startFrame)
	if framePos >= len(entry.byFrame) || entry.byFrame[framePos].startFrame != startFrame {
		return reject(ErrGOPMissing)
	}
	rec := entry.byFrame[framePos]
	timePos := entry.timePos(rec.startMs)
	entry.removeRecord(timePos, framePos)
	if rec.generation < entry.view.Generation {
		entry.view.InheritedGOPs--
	}
	entry.view.GOPs--
	s.stats.GOPs--
	return entry.view, nil
}

// GOPAt returns the indexed GOP whose start frame is the given frame.
func (s *SeekIndex) GOPAt(id string, startFrame int) (GOPView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sources[id]
	if !ok {
		return GOPView{}, false
	}
	framePos := entry.framePos(startFrame)
	if framePos >= len(entry.byFrame) || entry.byFrame[framePos].startFrame != startFrame {
		return GOPView{}, false
	}
	rec := entry.byFrame[framePos]
	return entry.gopView(rec, entry.timePos(rec.startMs)), true
}

// GOPs returns every live GOP of one source in timestamp order, including GOPs
// inherited from older generations.
func (s *SeekIndex) GOPs(id string) ([]GOPView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sources[id]
	if !ok {
		s.stats.Rejected++
		return nil, ErrSourceMissing
	}
	views := make([]GOPView, 0, len(entry.byTime))
	for i, rec := range entry.byTime {
		views = append(views, entry.gopView(rec, i))
	}
	return views, nil
}

// SetTolerance sets the coverage slack of one source. The slack extends a GOP
// coverage window but never widens the source duration.
func (s *SeekIndex) SetTolerance(id string, toleranceMs int) (SourceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (SourceView, error) {
		s.stats.Rejected++
		return SourceView{}, err
	}
	entry, ok := s.sources[id]
	if !ok {
		return reject(ErrSourceMissing)
	}
	if toleranceMs < 0 {
		return reject(ErrInvalidArgument)
	}
	entry.view.ToleranceMs = toleranceMs
	return entry.view, nil
}

// Tolerance reports the coverage slack of one source.
func (s *SeekIndex) Tolerance(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sources[id]
	if !ok {
		return 0, false
	}
	return entry.view.ToleranceMs, true
}

// Span reports the frame span and time span covered by the merged GOP table.
func (s *SeekIndex) Span(id string) (int, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sources[id]
	if !ok || len(entry.byTime) == 0 {
		return 0, 0, false
	}
	frames := entry.byFrame[len(entry.byFrame)-1].endFrame - entry.byFrame[0].startFrame
	ms := entry.byTime[len(entry.byTime)-1].endMs - entry.byTime[0].startMs
	return frames, ms, true
}

// Rebuild reorders one source's merged GOP table and its seek cursor.
func (s *SeekIndex) Rebuild(id string) (SourceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sources[id]
	if !ok {
		s.stats.Rejected++
		return SourceView{}, ErrSourceMissing
	}
	sortRecordsByTime(entry.byTime)
	sortRecordsByFrame(entry.byFrame)
	s.stats.Rebuilds++
	return entry.view, nil
}

// SetGeneration advances one source to a new generation. Existing GOPs remain
// seekable as an inherited segment and writes under older generations become
// stale.
func (s *SeekIndex) SetGeneration(id string, generation uint64) (SourceView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (SourceView, error) {
		s.stats.Rejected++
		return SourceView{}, err
	}
	entry, ok := s.sources[id]
	if !ok {
		return reject(ErrSourceMissing)
	}
	if generation <= entry.view.Generation {
		return reject(ErrInvalidArgument)
	}
	entry.view.Generation = generation
	entry.view.InheritedGOPs = len(entry.byTime)
	s.stats.Merges++
	return entry.view, nil
}
