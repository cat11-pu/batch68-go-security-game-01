package task

import (
	"encoding/json"
	"sort"
)

// Propose turns one frame time sample into a tier proposal. Under pressure the
// proposal moves to the next lower tier; with enough headroom it moves to the
// next higher tier. Every proposal issues a new ticket and replaces any
// previous pending proposal.
func (l *ResolutionLadder) Propose(id string, frameMicros int) (ProposalView, error) {
	if frameMicros < 0 {
		return ProposalView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return ProposalView{}, ErrCameraMissing
	}
	if !camera.view.Armed {
		l.stats.Rejected++
		return ProposalView{}, ErrCameraDisarmed
	}

	direction := 0
	if frameMicros > camera.budgetMicros {
		direction = -1
	} else if frameMicros < camera.budgetMicros*3/4 {
		direction = 1
	}

	fromPPM := camera.view.ScalePPM
	toPPM := fromPPM
	compared := int64(0)
	if direction != 0 {
		target, inspected, err := adjacentTier(camera.ordered, fromPPM, direction, l.limits)
		compared = inspected
		l.lastCompares = compared
		l.stats.Compares += compared
		if err != nil {
			l.stats.Rejected++
			return ProposalView{}, err
		}
		toPPM = target
	} else {
		l.lastCompares = 0
	}

	camera.ticketSeq++
	ticket := camera.ticketSeq
	camera.pendingTicket = ticket
	camera.pendingPPM = toPPM
	l.stats.Proposals++

	return ProposalView{
		CameraID: id,
		Ticket:   ticket,
		FromPPM:  fromPPM,
		ToPPM:    toPPM,
		Frame:    camera.view.Frame,
		DeltaPPM: toPPM - fromPPM,
	}, nil
}

// adjacentTier returns the nearest registered in-range tier on the requested
// side of currentPPM. Binary search keeps proposal work independent of the
// total camera count and the full ladder scan budget.
func adjacentTier(tiers []int, currentPPM int, direction int, limits LadderLimits) (int, int64, error) {
	lo, hi := 0, len(tiers)
	compared := int64(0)
	for lo < hi {
		mid := lo + (hi-lo)/2
		compared++
		if tiers[mid] < currentPPM {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	position := lo

	if direction < 0 {
		for index := position - 1; index >= 0; index-- {
			compared++
			scalePPM := tiers[index]
			if scalePPM >= limits.MinScalePPM && scalePPM <= limits.MaxScalePPM {
				return scalePPM, compared, nil
			}
		}
		return 0, compared, ErrTierMissing
	}

	index := position
	if index < len(tiers) && tiers[index] == currentPPM {
		index++
	}
	for ; index < len(tiers); index++ {
		compared++
		scalePPM := tiers[index]
		if scalePPM >= limits.MinScalePPM && scalePPM <= limits.MaxScalePPM {
			return scalePPM, compared, nil
		}
	}
	return 0, compared, ErrTierMissing
}

// Settle applies one pending proposal after checking its ticket, the armed
// state, the dwell requirement and the frame watermark.
func (l *ResolutionLadder) Settle(id string, ticket, frame uint64) (SettleView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return SettleView{}, ErrCameraMissing
	}
	if camera.pendingTicket == 0 || ticket != camera.pendingTicket {
		l.stats.Rejected++
		return SettleView{}, ErrStaleProposal
	}
	if !camera.view.Armed {
		l.stats.Rejected++
		return SettleView{}, ErrCameraDisarmed
	}
	if frame <= camera.view.Frame {
		l.stats.Rejected++
		return SettleView{}, ErrStaleFrame
	}
	if camera.settled && frame-camera.lastSettleFrame < uint64(camera.view.DwellFrames) {
		l.stats.Rejected++
		return SettleView{}, ErrDwellPending
	}

	targetPPM := camera.pendingPPM
	if targetPPM != camera.view.ScalePPM {
		if targetPPM < l.limits.MinScalePPM || targetPPM > l.limits.MaxScalePPM {
			l.stats.Rejected++
			return SettleView{}, ErrTierRange
		}
		if !containsScale(camera.ordered, targetPPM) {
			l.stats.Rejected++
			return SettleView{}, ErrTierMissing
		}
	}

	width, height := scaleDimensions(camera.view.NativeWidth, camera.view.NativeHeight, targetPPM)
	camera.view.ScalePPM = targetPPM
	camera.view.Width = width
	camera.view.Height = height
	camera.view.Frame = frame
	camera.lastSettleFrame = frame
	camera.settled = true
	camera.pendingTicket = 0
	camera.pendingPPM = 0
	l.stats.Settles++

	return SettleView{
		CameraID: id,
		Ticket:   ticket,
		Frame:    frame,
		ScalePPM: targetPPM,
		Width:    width,
		Height:   height,
	}, nil
}

// Dimensions reports the actual width and height of one camera.
func (l *ResolutionLadder) Dimensions(id string) (int, int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	camera, ok := l.cameras[id]
	if !ok {
		return 0, 0, false
	}
	return camera.view.Width, camera.view.Height, true
}

// Reset returns one camera to its native tier, discards any pending proposal
// and advances the camera generation.
func (l *ResolutionLadder) Reset(id string) (CameraView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	camera, ok := l.cameras[id]
	if !ok {
		return CameraView{}, ErrCameraMissing
	}

	camera.view.Generation++
	camera.view.ScalePPM = nativeScalePPM
	camera.view.Width = camera.view.NativeWidth
	camera.view.Height = camera.view.NativeHeight
	camera.pendingTicket = 0
	camera.pendingPPM = 0
	l.stats.Resets++
	return camera.view, nil
}

// Stats reports the counters of the ladder.
func (l *ResolutionLadder) Stats() LadderStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// Compares reports how many tier records the last proposal compared.
func (l *ResolutionLadder) Compares() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastCompares
}

// FreezeState exports the cameras, tiers, pending proposals, dwell state and
// counters as an opaque byte string.
func (l *ResolutionLadder) FreezeState() ([]byte, error) {
	l.mu.Lock()
	state := ladderState{
		Limits:  l.limits,
		Seq:     l.seq,
		Stats:   l.stats,
		Cameras: make([]cameraState, 0, len(l.cameras)),
	}
	for _, id := range sortedCameraIDs(l.cameras) {
		camera := l.cameras[id]
		state.Cameras = append(state.Cameras, cameraState{
			View:        camera.view,
			BudgetMS:    camera.budgetMicros,
			DwellFrames: camera.dwellFrames,
			TierSeq:     camera.ticketSeq,
			Pending:     camera.pendingTicket,
			PendingPPM:  camera.pendingPPM,
			LastSettle:  camera.lastSettleFrame,
			Settled:     camera.settled,
			Tiers:       append([]int(nil), camera.ordered...),
		})
	}
	l.mu.Unlock()
	return marshalLadderState(state)
}

// ThawState replaces the whole ladder state with a frozen payload after
// validating it completely. A malformed payload leaves the ladder untouched.
func (l *ResolutionLadder) ThawState(data []byte) error {
	var state ladderState
	if len(data) == 0 {
		return ErrBadState
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadState
	}
	if err := validateLadderState(state); err != nil {
		return ErrBadState
	}

	cameras := make(map[string]*cameraEntry, len(state.Cameras))
	for _, saved := range state.Cameras {
		cameras[saved.View.CameraID] = &cameraEntry{
			view:            saved.View,
			budgetMicros:    saved.BudgetMS,
			dwellFrames:     saved.DwellFrames,
			ticketSeq:       saved.TierSeq,
			pendingTicket:   saved.Pending,
			pendingPPM:      saved.PendingPPM,
			lastSettleFrame: saved.LastSettle,
			settled:         saved.Settled,
			ordered:         append([]int(nil), saved.Tiers...),
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = state.Limits
	l.seq = state.Seq
	l.cameras = cameras
	l.stats = state.Stats
	l.lastCompares = 0
	return nil
}

func validateLadderState(state ladderState) error {
	if !validLadderLimits(state.Limits) {
		return ErrBadState
	}
	if len(state.Cameras) > state.Limits.MaxCameras || state.Stats.Cameras != len(state.Cameras) {
		return ErrBadState
	}

	seen := make(map[string]struct{}, len(state.Cameras))
	for _, saved := range state.Cameras {
		view := saved.View
		if view.CameraID == "" {
			return ErrBadState
		}
		if _, duplicate := seen[view.CameraID]; duplicate {
			return ErrBadState
		}
		seen[view.CameraID] = struct{}{}

		if view.Generation == 0 || view.NativeWidth <= 0 || view.NativeHeight <= 0 {
			return ErrBadState
		}
		if saved.BudgetMS <= 0 || saved.DwellFrames < 0 || view.DwellFrames != saved.DwellFrames {
			return ErrBadState
		}
		if view.Tiers != len(saved.Tiers) || len(saved.Tiers) > state.Limits.MaxTiers {
			return ErrBadState
		}
		if !sort.IntsAreSorted(saved.Tiers) {
			return ErrBadState
		}
		for index, scalePPM := range saved.Tiers {
			if scalePPM < state.Limits.MinScalePPM || scalePPM > state.Limits.MaxScalePPM {
				return ErrBadState
			}
			if index > 0 && saved.Tiers[index-1] >= scalePPM {
				return ErrBadState
			}
		}

		if view.ScalePPM <= 0 {
			return ErrBadState
		}
		width, height := scaleDimensions(view.NativeWidth, view.NativeHeight, view.ScalePPM)
		if view.Width != width || view.Height != height {
			return ErrBadState
		}
		if view.Frame != saved.LastSettle || saved.Settled != (saved.LastSettle != 0) {
			return ErrBadState
		}
		if saved.TierSeq < saved.Pending {
			return ErrBadState
		}
		if saved.Pending != 0 {
			if saved.Pending < 1 || saved.Pending != saved.TierSeq || !view.Armed {
				return ErrBadState
			}
			if saved.PendingPPM != view.ScalePPM && !containsScale(saved.Tiers, saved.PendingPPM) {
				return ErrBadState
			}
		} else if saved.PendingPPM != 0 || !view.Armed && saved.Pending != 0 {
			return ErrBadState
		}
	}
	return nil
}

// ladderState is the serialized form sealed inside the opaque frozen payload.
type ladderState struct {
	Limits  LadderLimits
	Seq     uint64
	Cameras []cameraState
	Stats   LadderStats
}

// cameraState is the serialized state of one camera.
type cameraState struct {
	View        CameraView
	BudgetMS    int
	DwellFrames int
	TierSeq     uint64
	Pending     uint64
	PendingPPM  int
	LastSettle  uint64
	Settled     bool
	Tiers       []int
}

// marshalLadderState encodes the payload the frozen envelope carries.
func marshalLadderState(state ladderState) ([]byte, error) {
	return json.Marshal(state)
}
