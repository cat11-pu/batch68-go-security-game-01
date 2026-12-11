package task

// AddTier registers one resolution tier on a camera. Tiers stay in ascending
// order and the ordinal of every tier follows that order.
func (l *ResolutionLadder) AddTier(id string, scalePPM int) (TierView, error) {
	return TierView{}, errNotImplemented
}

// RemoveTier drops one resolution tier and closes the ordinal gap.
func (l *ResolutionLadder) RemoveTier(id string, scalePPM int) error {
	return errNotImplemented
}

// TierCount reports how many tiers one camera registers.
func (l *ResolutionLadder) TierCount(id string) (int, bool) {
	return 0, false
}

// ArmCamera lets one camera accept proposals.
func (l *ResolutionLadder) ArmCamera(id string) (CameraView, error) {
	return CameraView{}, errNotImplemented
}

// DisarmCamera stops one camera from accepting proposals and discards any
// pending one.
func (l *ResolutionLadder) DisarmCamera(id string) (CameraView, error) {
	return CameraView{}, errNotImplemented
}

// SetDwell sets the minimum number of advanced frames between two settled
// proposals.
func (l *ResolutionLadder) SetDwell(id string, frames int) (CameraView, error) {
	return CameraView{}, errNotImplemented
}

// Dwell reports the dwell requirement of one camera.
func (l *ResolutionLadder) Dwell(id string) (int, bool) {
	return 0, false
}

// SetBudget sets the frame time budget of one camera in microseconds.
func (l *ResolutionLadder) SetBudget(id string, budgetMicros int) (CameraView, error) {
	return CameraView{}, errNotImplemented
}

// Budget reports the frame time budget of one camera in microseconds.
func (l *ResolutionLadder) Budget(id string) (int, bool) {
	return 0, false
}
