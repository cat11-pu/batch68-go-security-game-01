package task

// The operations in this file drive the impulse response tail in fixed-size
// blocks and keep the tail length budget.

// SetTailFrames sets the tail length budget of one space. The budget must not
// exceed the configured tail limit. Shrinking the budget trims the stored tail
// frames and the per-band energy to the new budget.
func (r *ReverbRack) SetTailFrames(id string, frames int) (SpaceView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if frames < 0 {
		r.stats.Rejected++
		return SpaceView{}, ErrInvalidArgument
	}
	if frames > r.cfg.MaxTailFrames {
		r.stats.Rejected++
		return SpaceView{}, ErrTailLimit
	}

	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return SpaceView{}, ErrSpaceMissing
	}

	if entry.tailLevel > frames {
		trimmed := entry.tailLevel - frames
		for band, energy := range entry.energy {
			entry.energy[band] = energy - int64(trimmed)*int64(band+1)
		}
		entry.tailLevel = frames
	}
	entry.view.TailFrames = frames
	return entry.view, nil
}

// TailFrames reports the configured tail length budget of one space.
func (r *ReverbRack) TailFrames(id string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		return 0, false
	}
	return entry.view.TailFrames, true
}

// BeginCrossfade prepares a crossfade towards the next impulse response. The
// next generation must be exactly one more than the current response
// generation. The current response and its tail stay active; the next response
// only occupies the pending slot until CommitIR.
func (r *ReverbRack) BeginCrossfade(id, nextIR string, nextGeneration uint64) (TailView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return TailView{}, ErrSpaceMissing
	}
	if entry.view.IRGeneration == 0 || entry.view.IRID == "" {
		r.stats.Rejected++
		return TailView{}, ErrIRInvalid
	}
	if nextIR == "" {
		r.stats.Rejected++
		return TailView{}, ErrIRInvalid
	}
	if nextGeneration != entry.view.IRGeneration+1 {
		r.stats.Rejected++
		return TailView{}, ErrStaleIR
	}
	if entry.view.Crossfading || entry.pendingIR != "" || entry.pendingGen != 0 {
		r.stats.Rejected++
		return TailView{}, ErrInvalidArgument
	}

	entry.pendingIR = nextIR
	entry.pendingGen = nextGeneration
	entry.view.PendingIR = nextIR
	entry.view.Crossfading = true
	r.stats.Crossfades++

	return r.currentTailViewLocked(entry, true), nil
}

// CancelCrossfade abandons a pending impulse response change.
func (r *ReverbRack) CancelCrossfade(id string) (SpaceView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return SpaceView{}, ErrSpaceMissing
	}
	if !entry.view.Crossfading || entry.pendingIR == "" || entry.pendingGen == 0 {
		r.stats.Rejected++
		return SpaceView{}, ErrInvalidArgument
	}

	entry.pendingIR = ""
	entry.pendingGen = 0
	entry.view.PendingIR = ""
	entry.view.Crossfading = false
	r.stats.Cancels++
	return entry.view, nil
}

// CommitIR applies the pending impulse response, advances the space and
// response generations and clears the tail ledger because it belongs to the
// previous response generation.
func (r *ReverbRack) CommitIR(id string) (SpaceView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return SpaceView{}, ErrSpaceMissing
	}
	if !entry.view.Crossfading || entry.pendingIR == "" || entry.pendingGen == 0 {
		r.stats.Rejected++
		return SpaceView{}, ErrInvalidArgument
	}
	if entry.pendingGen != entry.view.IRGeneration+1 {
		r.stats.Rejected++
		return SpaceView{}, ErrInvalidArgument
	}

	entry.view.Generation++
	entry.view.IRID = entry.pendingIR
	entry.view.IRGeneration = entry.pendingGen
	entry.pendingIR = ""
	entry.pendingGen = 0
	entry.view.PendingIR = ""
	entry.view.Crossfading = false
	entry.tailLevel = 0
	for band := range entry.energy {
		entry.energy[band] = 0
	}

	r.stats.Commits++
	return entry.view, nil
}

// ProcessBlock convolves the impulse response tail of one space for the given
// frame count. The request is split into segments of at most BlockFrames
// frames. Only frames that fit into the tail length budget are retained; the
// rest are dropped and produce no energy. Every retained frame adds band+1
// energy to band b. The convolution generation must equal the current
// response generation.
func (r *ReverbRack) ProcessBlock(id string, irGeneration uint64, frames int) (TailView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if frames <= 0 {
		r.stats.Rejected++
		return TailView{}, ErrInvalidArgument
	}

	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return TailView{}, ErrSpaceMissing
	}
	if entry.view.IRGeneration == 0 || entry.view.IRID == "" ||
		irGeneration != entry.view.IRGeneration {
		r.stats.Rejected++
		return TailView{}, ErrStaleIR
	}
	if entry.view.BlockFrames <= 0 || len(entry.energy) != entry.view.Bands {
		r.stats.Rejected++
		return TailView{}, ErrIRInvalid
	}

	available := entry.view.TailFrames - entry.tailLevel
	if available < 0 {
		available = 0
	}

	retained := frames
	if retained > available {
		retained = available
	}
	dropped := frames - retained
	segments := 0
	if retained > 0 {
		segments = (retained + entry.view.BlockFrames - 1) / entry.view.BlockFrames
	}

	var energyAdded int64
	for band, energy := range entry.energy {
		added := int64(retained) * int64(band+1)
		entry.energy[band] = energy + added
		energyAdded += added
	}
	entry.tailLevel += retained

	r.stats.Blocks++
	r.stats.Segments += int64(segments)
	r.stats.Tails += int64(retained)
	r.stats.Dropped += int64(dropped)
	r.stats.Compares++
	r.last = 1

	return TailView{
		SpaceID:   id,
		IRID:      entry.view.IRID,
		Frames:    retained,
		Dropped:   dropped,
		Segments:  segments,
		Energy:    energyAdded,
		Crossfade: entry.view.Crossfading,
	}, nil
}

// TailLevel reports how many tail frames one space currently holds.
func (r *ReverbRack) TailLevel(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		return 0
	}
	return entry.tailLevel
}

// BandEnergy reports the accumulated energy of one frequency band.
func (r *ReverbRack) BandEnergy(id string, band int) (int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok || band < 0 || band >= len(entry.energy) {
		return 0, false
	}
	return entry.energy[band], true
}

// Flush drops the tail of one space.
func (r *ReverbRack) Flush(id string) (TailView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.spaces[id]
	if !ok {
		r.stats.Rejected++
		return TailView{}, ErrSpaceMissing
	}

	entry.tailLevel = 0
	for band := range entry.energy {
		entry.energy[band] = 0
	}
	r.stats.Flushes++
	return TailView{
		SpaceID:   id,
		IRID:      entry.view.IRID,
		Crossfade: entry.view.Crossfading,
	}, nil
}

// Compares reports how many space records the most recent block operation
// inspected. A block inspects only the target space.
func (r *ReverbRack) Compares() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// currentTailViewLocked builds the externally visible ledger outcome while the
// rack mutex is held.
func (r *ReverbRack) currentTailViewLocked(entry *spaceEntry, crossfade bool) TailView {
	var energy int64
	for _, bandEnergy := range entry.energy {
		energy += bandEnergy
	}
	return TailView{
		SpaceID:   entry.view.SpaceID,
		IRID:      entry.view.IRID,
		Frames:    entry.tailLevel,
		Energy:    energy,
		Crossfade: crossfade,
	}
}
