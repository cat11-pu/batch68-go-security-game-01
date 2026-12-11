package task

import (
	"container/heap"
	"sort"
)

// PromoteFrame hands the lowest sealed frame to the presenter and marks it
// queued. It reports false when no sealed frame waits.
func (a *SliceFrameAssembler) PromoteFrame() (FrameView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	frame, ok := a.popSealedLocked()
	if !ok {
		return FrameView{}, false
	}
	rec := a.frames[frame]
	rec.view.Stage = FrameQueued
	a.stats.Promotes++
	return rec.view, true
}

// SweepOrphans abandons every collecting frame that fell at or below the
// presentation watermark and reports how many frames were swept.
func (a *SliceFrameAssembler) SweepOrphans() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	swept := 0
	for frame, rec := range a.frames {
		if !a.hasWater || frame > a.watermark || rec.view.Stage != FrameCollecting {
			continue
		}
		delete(a.frames, frame)
		swept++
	}
	if swept > 0 {
		a.stats.Frames -= swept
		a.stats.Abandons += swept
		a.stats.Sweeps += int64(swept)
	}
	return swept, nil
}

// FreezeLedger exports the frames, slices, generation, watermark and
// counters as an opaque payload.
func (a *SliceFrameAssembler) FreezeLedger() ([]byte, error) {
	a.mu.Lock()
	frames := make([]frameSnapshot, 0, len(a.frames))
	for _, rec := range a.frames {
		slices := make([]SliceView, len(rec.slices))
		copy(slices, rec.slices)
		frames = append(frames, frameSnapshot{View: rec.view, Slices: slices})
	}
	pending := make([]uint64, 0, a.pendingN)
	for _, frame := range a.pending {
		rec, ok := a.frames[frame]
		if ok && (rec.view.Stage == FrameSealed || rec.view.Stage == FrameQueued) {
			pending = append(pending, frame)
		}
	}
	snap := ledgerSnapshot{
		Limits:     a.limits,
		Generation: a.generation,
		Watermark:  a.watermark,
		HasWater:   a.hasWater,
		Frames:     frames,
		Pending:    pending,
		Stats:      a.stats,
	}
	a.mu.Unlock()

	sort.Slice(snap.Frames, func(i, j int) bool {
		return snap.Frames[i].View.Frame < snap.Frames[j].View.Frame
	})
	return marshalFrameLedger(snap)
}

// ThawLedger replaces the whole assembler state with a frozen payload after
// validating it completely. A malformed payload leaves the assembler untouched.
func (a *SliceFrameAssembler) ThawLedger(data []byte) error {
	snap, err := unmarshalFrameLedger(data)
	if err != nil {
		return ErrBadLedger
	}
	frames, pending, sealed, err := rebuildLedger(snap)
	if err != nil {
		return ErrBadLedger
	}

	a.mu.Lock()
	a.limits = snap.Limits
	a.generation = snap.Generation
	a.watermark = snap.Watermark
	a.hasWater = snap.HasWater
	a.frames = frames
	a.pending = pending
	a.pendingN = len(pending)
	a.sealed = sealed
	a.stats = snap.Stats
	a.mu.Unlock()
	return nil
}

func rebuildLedger(snap ledgerSnapshot) (map[uint64]*frameRecord, []uint64, frameIDHeap, error) {
	if !validFrameLimits(snap.Limits) || snap.Generation == 0 {
		return nil, nil, nil, ErrBadLedger
	}
	if !snap.HasWater && snap.Watermark != 0 {
		return nil, nil, nil, ErrBadLedger
	}
	if !validStats(snap.Stats) || snap.Stats.Frames != len(snap.Frames) {
		return nil, nil, nil, ErrBadLedger
	}
	if len(snap.Frames) > snap.Limits.MaxFrames {
		return nil, nil, nil, ErrBadLedger
	}

	frames := make(map[uint64]*frameRecord, len(snap.Frames))
	for _, frozen := range snap.Frames {
		view := frozen.View
		if view.Generation != snap.Generation || view.Slices <= 0 || view.Slices > snap.Limits.MaxSlicesPerFrame {
			return nil, nil, nil, ErrBadLedger
		}
		if view.Attached < 0 || view.Attached > view.Slices || view.Attached != len(frozen.Slices) {
			return nil, nil, nil, ErrBadLedger
		}
		if view.Stage != FrameCollecting && view.Stage != FrameSealed && view.Stage != FrameQueued {
			return nil, nil, nil, ErrBadLedger
		}
		if (view.Stage == FrameSealed || view.Stage == FrameQueued) && view.Attached != view.Slices {
			return nil, nil, nil, ErrBadLedger
		}
		if _, ok := frames[view.Frame]; ok {
			return nil, nil, nil, ErrBadLedger
		}

		slices := make([]SliceView, len(frozen.Slices))
		copy(slices, frozen.Slices)
		sort.Slice(slices, func(i, j int) bool { return slices[i].Index < slices[j].Index })
		for i, slice := range slices {
			if slice.Frame != view.Frame || slice.Generation != snap.Generation {
				return nil, nil, nil, ErrBadLedger
			}
			if slice.Index < 0 || slice.Index >= view.Slices {
				return nil, nil, nil, ErrBadLedger
			}
			if i > 0 && slices[i-1].Index == slice.Index {
				return nil, nil, nil, ErrBadLedger
			}
			if slice.Compared < 0 {
				return nil, nil, nil, ErrBadLedger
			}
		}
		frames[view.Frame] = &frameRecord{view: view, slices: slices}
	}

	if len(snap.Pending) > snap.Limits.MaxPendingFrames {
		return nil, nil, nil, ErrBadLedger
	}
	pendingSet := make(map[uint64]struct{}, len(snap.Pending))
	pending := make([]uint64, 0, len(snap.Pending))
	for _, frame := range snap.Pending {
		rec, ok := frames[frame]
		if !ok || (rec.view.Stage != FrameSealed && rec.view.Stage != FrameQueued) {
			return nil, nil, nil, ErrBadLedger
		}
		if _, ok := pendingSet[frame]; ok {
			return nil, nil, nil, ErrBadLedger
		}
		pendingSet[frame] = struct{}{}
		pending = append(pending, frame)
	}
	for frame, rec := range frames {
		if rec.view.Stage == FrameSealed || rec.view.Stage == FrameQueued {
			if _, ok := pendingSet[frame]; !ok {
				return nil, nil, nil, ErrBadLedger
			}
		}
	}

	var attached, sealedOrQueued, queued int64
	for _, rec := range frames {
		attached += int64(rec.view.Attached)
		if rec.view.Stage == FrameSealed || rec.view.Stage == FrameQueued {
			sealedOrQueued++
		}
		if rec.view.Stage == FrameQueued {
			queued++
		}
	}
	if snap.Stats.Slices < attached ||
		snap.Stats.Opens < len(frames) ||
		snap.Stats.Seals < int(sealedOrQueued) ||
		snap.Stats.Promotes < queued ||
		snap.Stats.Compares < snap.Stats.Slices {
		return nil, nil, nil, ErrBadLedger
	}

	sealed := make(frameIDHeap, 0, len(pending))
	for _, frame := range pending {
		if frames[frame].view.Stage == FrameSealed {
			sealed = append(sealed, frame)
		}
	}
	heap.Init(&sealed)
	return frames, pending, sealed, nil
}

func validStats(stats AssembleStats) bool {
	return stats.Frames >= 0 &&
		stats.Opens >= 0 &&
		stats.Seals >= 0 &&
		stats.Abandons >= 0 &&
		stats.Presents >= 0 &&
		stats.Slices >= 0 &&
		stats.Promotes >= 0 &&
		stats.Sweeps >= 0 &&
		stats.Rejected >= 0 &&
		stats.Compares >= 0
}
