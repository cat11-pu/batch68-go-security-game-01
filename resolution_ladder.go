package task

import "sort"

// AddTier registers one resolution tier on a camera. Tiers stay in ascending
// order and the ordinal of every tier follows that order.
func (l *ResolutionLadder) AddTier(id string, scalePPM int) (TierView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return TierView{}, ErrCameraMissing
	}

	if scalePPM < l.limits.MinScalePPM || scalePPM > l.limits.MaxScalePPM {
		return TierView{}, ErrTierRange
	}

	index := sort.SearchInts(camera.ordered, scalePPM)
	if index < len(camera.ordered) && camera.ordered[index] == scalePPM {
		return TierView{}, ErrTierDuplicate
	}
	if l.limits.MaxTiers > 0 && len(camera.ordered) >= l.limits.MaxTiers {
		return TierView{}, ErrTierCap
	}

	camera.ordered = append(camera.ordered, 0)
	copy(camera.ordered[index+1:], camera.ordered[index:len(camera.ordered)-1])
	camera.ordered[index] = scalePPM
	camera.view.Tiers = len(camera.ordered)
	l.stats.Adds++

	width, height := scaleDimensions(camera.view.NativeWidth, camera.view.NativeHeight, scalePPM)
	return TierView{
		CameraID: id,
		ScalePPM: scalePPM,
		Ordinal:  index,
		Width:    width,
		Height:   height,
	}, nil
}

// RemoveTier drops one resolution tier and closes the ordinal gap.
func (l *ResolutionLadder) RemoveTier(id string, scalePPM int) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return ErrCameraMissing
	}

	index := sort.SearchInts(camera.ordered, scalePPM)
	if index == len(camera.ordered) || camera.ordered[index] != scalePPM {
		return ErrTierMissing
	}

	camera.ordered = append(camera.ordered[:index], camera.ordered[index+1:]...)
	camera.view.Tiers = len(camera.ordered)
	if camera.pendingPPM == scalePPM {
		camera.pendingTicket = 0
		camera.pendingPPM = 0
	}
	l.stats.Removes++
	return nil
}

// TierCount reports how many tiers one camera registers.
func (l *ResolutionLadder) TierCount(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	camera, ok := l.cameras[id]
	if !ok {
		return 0, false
	}
	return len(camera.ordered), true
}

// ArmCamera lets one camera accept proposals.
func (l *ResolutionLadder) ArmCamera(id string) (CameraView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return CameraView{}, ErrCameraMissing
	}
	camera.view.Armed = true
	l.stats.Arms++
	return camera.view, nil
}

// DisarmCamera stops one camera from accepting proposals and discards any
// pending one.
func (l *ResolutionLadder) DisarmCamera(id string) (CameraView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return CameraView{}, ErrCameraMissing
	}
	camera.view.Armed = false
	camera.pendingTicket = 0
	camera.pendingPPM = 0
	l.stats.Disarms++
	return camera.view, nil
}

// SetDwell sets the minimum number of advanced frames between two settled
// proposals.
func (l *ResolutionLadder) SetDwell(id string, frames int) (CameraView, error) {
	if frames < 0 {
		return CameraView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return CameraView{}, ErrCameraMissing
	}
	camera.dwellFrames = frames
	camera.view.DwellFrames = frames
	return camera.view, nil
}

// Dwell reports the dwell requirement of one camera.
func (l *ResolutionLadder) Dwell(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	camera, ok := l.cameras[id]
	if !ok {
		return 0, false
	}
	return camera.view.DwellFrames, true
}

// SetBudget sets the frame time budget of one camera in microseconds.
func (l *ResolutionLadder) SetBudget(id string, budgetMicros int) (CameraView, error) {
	if budgetMicros <= 0 {
		return CameraView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return CameraView{}, ErrCameraMissing
	}
	camera.budgetMicros = budgetMicros
	return camera.view, nil
}

// Budget reports the frame time budget of one camera in microseconds.
func (l *ResolutionLadder) Budget(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	camera, ok := l.cameras[id]
	if !ok {
		return 0, false
	}
	return camera.budgetMicros, true
}
