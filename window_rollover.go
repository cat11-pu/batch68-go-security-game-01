package task

// SubmitFrame places one frame at a target vsync on one lane. The submission
// must carry the lane's current display mode and target a vsync ahead of the
// lane's committed position.
func (c *FrameCadence) SubmitFrame(id string, frame uint64, targetVsync int64, nowMicros int64, mode uint64) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// AdvanceVsync commits every window up to the given vsync, presenting filled
// windows and repeating the last presented frame for missed ones.
func (c *FrameCadence) AdvanceVsync(id string, vsync int64) ([]WindowView, error) {
	return nil, errNotImplemented
}

// RepeatWindow repeats one pending window without presenting its frame.
func (c *FrameCadence) RepeatWindow(id string, index int) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// HoldWindow extends one filled window by extraVsyncs, bounded by the lane's
// hold budget.
func (c *FrameCadence) HoldWindow(id string, index int, extraVsyncs int) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// MoveWindow moves one pending window to another target vsync.
func (c *FrameCadence) MoveWindow(id string, index int, targetVsync int64) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// Windows reports every window of one lane ordered by target vsync.
func (c *FrameCadence) Windows(id string) ([]WindowView, error) {
	return nil, errNotImplemented
}

// FrameSlot reports the window holding one frame.
func (c *FrameCadence) FrameSlot(id string, frame uint64) (WindowView, bool) {
	return WindowView{}, false
}

// SetHoldBudget changes the explicit hold allowance of one lane.
func (c *FrameCadence) SetHoldBudget(id string, vsyncs int) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// DrainLane voids every pending window of one lane and reports how many were
// dropped.
func (c *FrameCadence) DrainLane(id string) (int, error) {
	return 0, errNotImplemented
}
