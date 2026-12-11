package task

import "encoding/json"

// Propose turns one frame time sample into a tier proposal. Under pressure the
// proposal moves to the next lower tier; with enough headroom it moves to the
// next higher tier. Every proposal issues a new ticket and replaces any
// previous pending proposal.
func (l *ResolutionLadder) Propose(id string, frameMicros int) (ProposalView, error) {
	return ProposalView{}, errNotImplemented
}

// Settle applies one pending proposal after checking its ticket, the armed
// state, the dwell requirement and the frame watermark.
func (l *ResolutionLadder) Settle(id string, ticket, frame uint64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Dimensions reports the actual width and height of one camera.
func (l *ResolutionLadder) Dimensions(id string) (int, int, bool) {
	return 0, 0, false
}

// Reset returns one camera to its native tier, discards any pending proposal
// and advances the camera generation.
func (l *ResolutionLadder) Reset(id string) (CameraView, error) {
	return CameraView{}, errNotImplemented
}

// Stats reports the counters of the ladder.
func (l *ResolutionLadder) Stats() LadderStats {
	return LadderStats{}
}

// Compares reports how many tier records the last proposal compared.
func (l *ResolutionLadder) Compares() int64 {
	return 0
}

// FreezeState exports the cameras, tiers, pending proposals, dwell state and
// counters as an opaque byte string.
func (l *ResolutionLadder) FreezeState() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawState replaces the whole ladder state with a frozen payload after
// validating it completely. A malformed payload leaves the ladder untouched.
func (l *ResolutionLadder) ThawState(data []byte) error {
	return errNotImplemented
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
