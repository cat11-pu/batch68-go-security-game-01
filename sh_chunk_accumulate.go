package task

import "sort"

// BindChunk binds one basis-function chunk to a probe at the probe's current
// generation. Every chunk declares the highest band it will accept.
func (f *ProbeField) BindChunk(id string, chunk, band int) (ChunkView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ChunkView{}, f.rejectLocked(ErrProbeMissing)
	}
	if chunk < 0 || chunk >= len(p.chunks) {
		return ChunkView{}, f.rejectLocked(ErrInvalidArgument)
	}
	if band < 0 || band > p.view.Band || band > f.cfg.MaxBand {
		return ChunkView{}, f.rejectLocked(ErrBandOutOfRange)
	}
	if p.chunks[chunk] != nil {
		return ChunkView{}, f.rejectLocked(ErrChunkExists)
	}
	entry := &chunkEntry{
		index:      chunk,
		band:       band,
		generation: p.generation,
	}
	p.chunks[chunk] = entry
	f.stats.Binds++
	f.stats.Chunks++
	return chunkView(id, entry), nil
}

// ReleaseChunk drops one chunk and returns the coefficients it held.
func (f *ProbeField) ReleaseChunk(id string, chunk int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return 0, f.rejectLocked(ErrProbeMissing)
	}
	if chunk < 0 || chunk >= len(p.chunks) || p.chunks[chunk] == nil {
		return 0, f.rejectLocked(ErrChunkMissing)
	}
	entry := p.chunks[chunk]
	held := len(entry.coeffs)
	p.chunks[chunk] = nil
	f.stats.Chunks--
	f.stats.Coefficients -= held
	if entry.sealed {
		p.sealed--
	}
	f.recountProbeLocked(p)
	return held, nil
}

// AccumulateBasis adds one spherical harmonics coefficient of the given band
// to one chunk. The contribution must carry the probe's current generation,
// must fall inside the chunk band and must stay within the probe budget.
func (f *ProbeField) AccumulateBasis(id string, chunk int, generation uint64, band int, value float64) (ChunkView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ChunkView{}, f.rejectLocked(ErrProbeMissing)
	}
	if generation != p.generation {
		return ChunkView{}, f.rejectLocked(ErrStaleGeneration)
	}
	if chunk < 0 || chunk >= len(p.chunks) || p.chunks[chunk] == nil {
		return ChunkView{}, f.rejectLocked(ErrChunkMissing)
	}
	entry := p.chunks[chunk]
	if entry.generation != p.generation {
		return ChunkView{}, f.rejectLocked(ErrStaleGeneration)
	}
	if band < 0 || band > p.view.Band || band > entry.band || band > f.cfg.MaxBand {
		return ChunkView{}, f.rejectLocked(ErrBandOutOfRange)
	}
	if !finite(value) {
		return ChunkView{}, f.rejectLocked(ErrInvalidArgument)
	}
	if entry.sealed {
		return ChunkView{}, f.rejectLocked(ErrStaleGeneration)
	}
	if p.overflow > 0 {
		return ChunkView{}, f.rejectLocked(ErrOverflowPending)
	}
	if p.view.Coefficients >= p.view.Budget {
		return ChunkView{}, f.rejectLocked(ErrCoeffBudget)
	}

	entry.coeffs = append(entry.coeffs, coefficientRecord{band: band, value: value})
	entry.energy += value
	p.view.Coefficients++
	f.stats.Coefficients++
	f.stats.Accumulates++
	f.stats.Compared++
	return chunkView(id, entry), nil
}

// TrimOverflow clips the highest bands of one chunk until the probe fits its
// coefficient budget and reports how many rows were clipped.
func (f *ProbeField) TrimOverflow(id string, chunk int) (TrimView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return TrimView{}, f.rejectLocked(ErrProbeMissing)
	}
	if chunk < 0 || chunk >= len(p.chunks) || p.chunks[chunk] == nil {
		return TrimView{}, f.rejectLocked(ErrChunkMissing)
	}
	entry := p.chunks[chunk]
	view := TrimView{ProbeID: id, Chunk: chunk, Remaining: p.view.Coefficients, Budget: p.view.Budget}
	if p.overflow <= 0 || len(entry.coeffs) == 0 {
		return view, nil
	}

	sort.SliceStable(entry.coeffs, func(i, j int) bool {
		return entry.coeffs[i].band < entry.coeffs[j].band
	})
	remove := p.overflow
	if remove > len(entry.coeffs) {
		remove = len(entry.coeffs)
	}
	cut := len(entry.coeffs) - remove
	for _, record := range entry.coeffs[cut:] {
		entry.energy -= record.value
	}
	entry.coeffs = entry.coeffs[:cut]
	entry.trimmed += remove
	p.view.Coefficients -= remove
	f.stats.Coefficients -= remove
	f.stats.Trims++
	f.recountProbeLocked(p)
	view.Trimmed = remove
	view.Remaining = p.view.Coefficients
	view.Budget = p.view.Budget
	return view, nil
}

// SealChunk freezes one chunk at the given generation. Later accumulation
// against a sealed chunk is rejected until the probe changes generation.
func (f *ProbeField) SealChunk(id string, chunk int, generation uint64) (ChunkView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ChunkView{}, f.rejectLocked(ErrProbeMissing)
	}
	if generation != p.generation {
		return ChunkView{}, f.rejectLocked(ErrStaleGeneration)
	}
	if chunk < 0 || chunk >= len(p.chunks) || p.chunks[chunk] == nil {
		return ChunkView{}, f.rejectLocked(ErrChunkMissing)
	}
	entry := p.chunks[chunk]
	if entry.generation != p.generation {
		return ChunkView{}, f.rejectLocked(ErrStaleGeneration)
	}
	if !entry.sealed {
		entry.sealed = true
		p.sealed++
		p.view.Sealed = p.sealed
		f.stats.Seals++
	}
	return chunkView(id, entry), nil
}

// ChunkInfo reports one chunk of one probe.
func (f *ProbeField) ChunkInfo(id string, chunk int) (ChunkView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok || chunk < 0 || chunk >= len(p.chunks) || p.chunks[chunk] == nil {
		return ChunkView{}, false
	}
	return chunkView(id, p.chunks[chunk]), true
}

// Chunks reports every bound chunk of one probe in chunk order.
func (f *ProbeField) Chunks(id string) ([]ChunkView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return nil, f.rejectLocked(ErrProbeMissing)
	}
	out := make([]ChunkView, 0, len(p.chunks))
	for _, chunk := range p.chunks {
		if chunk != nil {
			out = append(out, chunkView(id, chunk))
		}
	}
	return out, nil
}

// SetCoefficientBudget lowers or raises the coefficient budget of one probe.
// Lowering it below the live coefficient total leaves the excess pending until
// the next trim.
func (f *ProbeField) SetCoefficientBudget(id string, budget int) (ProbeView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ProbeView{}, f.rejectLocked(ErrProbeMissing)
	}
	if budget <= 0 {
		return ProbeView{}, f.rejectLocked(ErrInvalidArgument)
	}
	if budget > f.cfg.MaxCoeffBudget {
		return ProbeView{}, f.rejectLocked(ErrCoeffBudget)
	}
	f.stats.CoeffBudget += budget - p.view.Budget
	p.view.Budget = budget
	if p.view.Coefficients > budget {
		p.overflow = p.view.Coefficients - budget
	} else {
		p.overflow = 0
	}
	p.view.Overflowed = p.overflow
	return p.view, nil
}
