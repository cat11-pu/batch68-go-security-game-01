package task

import "sort"

// MoveCue shifts one cue by a frame delta at the cue revision it was read at.
// The revision check, window validation and overlap check happen under the
// composer lock as one atomic decision, so two concurrent edits at the same
// revision can only apply once and the revision advances exactly once.
func (c *SubtitleTimelineComposer) MoveCue(trackID, cueID string, deltaFrames int, revision uint64) (CueView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[trackID]
	if !ok {
		return CueView{}, c.rejectLocked(ErrTrackMissing)
	}
	cue, ok := c.cues[cueID]
	if !ok || cue.view.TrackID != trackID {
		return CueView{}, c.rejectLocked(ErrCueMissing)
	}
	if cue.view.Revision != revision {
		return CueView{}, c.rejectLocked(ErrStaleRevision)
	}

	startFrame := cue.view.StartFrame + deltaFrames
	endFrame := cue.view.EndFrame + deltaFrames
	if startFrame < 0 || endFrame > c.limits.MaxFrames || endFrame <= startFrame {
		return CueView{}, c.rejectLocked(ErrFrameOutOfRange)
	}
	if trackOverlapsLocked(track, startFrame, endFrame, cueID) {
		return CueView{}, c.rejectLocked(ErrCueOverlap)
	}

	cue.view.StartFrame = startFrame
	cue.view.EndFrame = endFrame
	cue.view.Revision++
	sortCueOrder(track)
	c.stats.Moved++
	return cue.view, nil
}

// TrimCue replaces the frame window of one cue at the cue revision it was
// read at.
func (c *SubtitleTimelineComposer) TrimCue(trackID, cueID string, startFrame, endFrame int, revision uint64) (CueView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	track, ok := c.tracks[trackID]
	if !ok {
		return CueView{}, c.rejectLocked(ErrTrackMissing)
	}
	cue, ok := c.cues[cueID]
	if !ok || cue.view.TrackID != trackID {
		return CueView{}, c.rejectLocked(ErrCueMissing)
	}
	if cue.view.Revision != revision {
		return CueView{}, c.rejectLocked(ErrStaleRevision)
	}
	if startFrame < 0 || endFrame > c.limits.MaxFrames || startFrame >= endFrame {
		return CueView{}, c.rejectLocked(ErrFrameOutOfRange)
	}
	if trackOverlapsLocked(track, startFrame, endFrame, cueID) {
		return CueView{}, c.rejectLocked(ErrCueOverlap)
	}

	cue.view.StartFrame = startFrame
	cue.view.EndFrame = endFrame
	cue.view.Revision++
	sortCueOrder(track)
	c.stats.Trimmed++
	return cue.view, nil
}

// composeLocked rebuilds the visible set of one frame from the sorted indexes.
// Window membership is the half-open interval [StartFrame, EndFrame): a cue
// whose end equals the frame has already left the screen. The track index is
// ordered by (layer, priority descending, track id), so within each layer the
// first unmuted track that actually covers the frame is the winner; later
// tracks of the same layer need no cue inspection. Each track needs at most
// one binary search and one window check, keeping the records examined per
// frame bounded by the track count rather than the total cue count. The
// caller must hold c.mu.
func composeLocked(layerTracks []*trackEntry, limits TimelineLimits, frame int, previous []CueView) (FrameView, int, error) {
	visible := make([]CueView, 0, len(layerTracks))
	compared := 0

	currentLayer := -1
	layerSettled := false
	for _, track := range layerTracks {
		trackView := track.view
		if trackView.Layer != currentLayer {
			currentLayer = trackView.Layer
			layerSettled = false
		}
		if layerSettled || trackView.Muted || len(track.order) == 0 {
			continue
		}

		// First cue whose start is strictly after the frame; its predecessor
		// is the latest cue starting at or before the frame.
		pos := sort.Search(len(track.order), func(i int) bool {
			return track.order[i].view.StartFrame > frame
		})
		if pos == 0 {
			continue
		}
		candidate := track.order[pos-1].view
		compared++
		if candidate.EndFrame <= frame {
			continue
		}
		visible = append(visible, candidate)
		layerSettled = true
	}

	if len(visible) > limits.MaxVisible {
		return FrameView{}, compared, ErrVisibleCap
	}

	return FrameView{
		Frame:    frame,
		Visible:  visible,
		Count:    len(visible),
		Changed:  countCueChanges(previous, visible),
		Compared: compared,
	}, compared, nil
}

// countCueChanges counts cue identities present in exactly one of the previous
// and current compositions (added plus removed entries).
func countCueChanges(previous, current []CueView) int {
	oldCounts := make(map[string]int, len(previous))
	for _, cue := range previous {
		oldCounts[cue.CueID]++
	}
	changed := 0
	for _, cue := range current {
		if oldCounts[cue.CueID] > 0 {
			oldCounts[cue.CueID]--
		} else {
			changed++
		}
	}
	for _, count := range oldCounts {
		changed += count
	}
	return changed
}

func frameInTimeline(frame int, limits TimelineLimits) bool {
	return frame >= 0 && frame <= limits.MaxFrames
}

// ComposeFrame composes the visible cues of one frame. Each layer shows the
// highest priority cue among its unmuted tracks. A failed composition keeps
// the previous visible set untouched.
func (c *SubtitleTimelineComposer) ComposeFrame(frame int) (FrameView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.stats.Composes++
	if !frameInTimeline(frame, c.limits) {
		return FrameView{}, c.rejectLocked(ErrFrameOutOfRange)
	}

	view, compared, err := composeLocked(c.layerOrder, c.limits, frame, c.visible)
	c.stats.Compares += int64(compared)
	if err != nil {
		return FrameView{}, err
	}
	c.visible = append([]CueView(nil), view.Visible...)
	return view, nil
}

// Seek moves the playhead to a frame and recomposes the visible cues. The
// playhead and the cached composition are only committed after the frame is
// composed successfully.
func (c *SubtitleTimelineComposer) Seek(frame int) (FrameView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.stats.Seeks++
	if !frameInTimeline(frame, c.limits) {
		return FrameView{}, c.rejectLocked(ErrFrameOutOfRange)
	}

	view, compared, err := composeLocked(c.layerOrder, c.limits, frame, c.visible)
	c.stats.Compares += int64(compared)
	if err != nil {
		return FrameView{}, err
	}
	c.playhead = frame
	c.visible = append([]CueView(nil), view.Visible...)
	return view, nil
}

// Playhead reports the current playhead frame.
func (c *SubtitleTimelineComposer) Playhead() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.playhead
}

// VisibleCues returns a copy of the cues composed at the last successful
// synthesis (the current playhead after a Seek).
func (c *SubtitleTimelineComposer) VisibleCues() []CueView {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]CueView(nil), c.visible...)
}

// ActiveCount reports how many cues are visible in the last successful
// composition.
func (c *SubtitleTimelineComposer) ActiveCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.visible)
}
