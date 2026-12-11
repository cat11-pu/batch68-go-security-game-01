package task

// MoveCue shifts one cue by a frame delta at the cue revision it was read at.
func (c *SubtitleTimelineComposer) MoveCue(trackID, cueID string, deltaFrames int, revision uint64) (CueView, error) {
	return CueView{}, errNotImplemented
}

// TrimCue replaces the frame window of one cue at the cue revision it was read
// at.
func (c *SubtitleTimelineComposer) TrimCue(trackID, cueID string, startFrame, endFrame int, revision uint64) (CueView, error) {
	return CueView{}, errNotImplemented
}

// ComposeFrame composes the visible cues of one frame. Each layer shows the
// highest priority cue among its unmuted tracks.
func (c *SubtitleTimelineComposer) ComposeFrame(frame int) (FrameView, error) {
	return FrameView{}, errNotImplemented
}

// Seek moves the playhead to a frame and recomposes the visible cues.
func (c *SubtitleTimelineComposer) Seek(frame int) (FrameView, error) {
	return FrameView{}, errNotImplemented
}

// Playhead reports the current playhead frame.
func (c *SubtitleTimelineComposer) Playhead() int {
	return c.playhead
}

// VisibleCues returns the cues composed at the current playhead.
func (c *SubtitleTimelineComposer) VisibleCues() []CueView {
	return nil
}

// ActiveCount reports how many cues are visible at the current playhead.
func (c *SubtitleTimelineComposer) ActiveCount() int {
	return 0
}

// MuteTrack mutes or unmutes one track so it is skipped by composition.
func (c *SubtitleTimelineComposer) MuteTrack(trackID string, muted bool) (TrackView, error) {
	return TrackView{}, errNotImplemented
}
