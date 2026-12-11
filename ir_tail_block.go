package task

// The operations in this file drive the impulse response tail in fixed-size
// blocks and keep the tail length budget.

// SetTailFrames sets the tail length budget of one space. The budget must not
// exceed the configured tail limit. Shrinking the budget trims the stored tail
// frames and the per-band energy to the new budget.
func (r *ReverbRack) SetTailFrames(id string, frames int) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// TailFrames reports the configured tail length budget of one space.
func (r *ReverbRack) TailFrames(id string) (int, bool) {
	return 0, false
}

// BeginCrossfade prepares a crossfade towards the next impulse response. The
// next generation must be exactly one more than the current response
// generation. The current response and its tail stay active; the next
// response only occupies the pending slot until CommitIR.
func (r *ReverbRack) BeginCrossfade(id, nextIR string, nextGeneration uint64) (TailView, error) {
	return TailView{}, errNotImplemented
}

// CancelCrossfade abandons a pending impulse response change.
func (r *ReverbRack) CancelCrossfade(id string) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// CommitIR applies the pending impulse response, advances the space and
// response generations and clears the tail ledger because it belongs to the
// previous response generation.
func (r *ReverbRack) CommitIR(id string) (SpaceView, error) {
	return SpaceView{}, errNotImplemented
}

// ProcessBlock convolves the impulse response tail of one space for the given
// frame count. The request is split into segments of at most BlockFrames
// frames. Only frames that fit into the tail length budget are retained; the
// rest are dropped and produce no energy. Every retained frame adds band+1
// energy to band b. The convolution generation must equal the current
// response generation.
func (r *ReverbRack) ProcessBlock(id string, irGeneration uint64, frames int) (TailView, error) {
	return TailView{}, errNotImplemented
}

// TailLevel reports how many tail frames one space currently holds.
func (r *ReverbRack) TailLevel(id string) int {
	return 0
}

// BandEnergy reports the accumulated energy of one frequency band.
func (r *ReverbRack) BandEnergy(id string, band int) (int64, bool) {
	return 0, false
}

// Flush drops the tail of one space.
func (r *ReverbRack) Flush(id string) (TailView, error) {
	return TailView{}, errNotImplemented
}

// Compares reports how many space records the most recent block operation
// inspected. A block inspects only the target space.
func (r *ReverbRack) Compares() int64 {
	return 0
}
