package task

// BindChunk binds one basis-function chunk to a probe at the probe's current
// generation. Every chunk declares the highest band it will accept.
func (f *ProbeField) BindChunk(id string, chunk, band int) (ChunkView, error) {
	return ChunkView{}, errNotImplemented
}

// ReleaseChunk drops one chunk and returns the coefficients it held.
func (f *ProbeField) ReleaseChunk(id string, chunk int) (int, error) {
	return 0, errNotImplemented
}

// AccumulateBasis adds one spherical harmonics coefficient of the given band
// to one chunk. The contribution must carry the probe's current generation,
// must fall inside the chunk band and must stay within the probe budget.
func (f *ProbeField) AccumulateBasis(id string, chunk int, generation uint64, band int, value float64) (ChunkView, error) {
	return ChunkView{}, errNotImplemented
}

// TrimOverflow clips the highest bands of one chunk until the probe fits its
// coefficient budget and reports how many rows were clipped.
func (f *ProbeField) TrimOverflow(id string, chunk int) (TrimView, error) {
	return TrimView{}, errNotImplemented
}

// SealChunk freezes one chunk at the given generation. Later accumulation
// against a sealed chunk is rejected until the probe changes generation.
func (f *ProbeField) SealChunk(id string, chunk int, generation uint64) (ChunkView, error) {
	return ChunkView{}, errNotImplemented
}

// ChunkInfo reports one chunk of one probe.
func (f *ProbeField) ChunkInfo(id string, chunk int) (ChunkView, bool) {
	return ChunkView{}, false
}

// Chunks reports every bound chunk of one probe in chunk order.
func (f *ProbeField) Chunks(id string) ([]ChunkView, error) {
	return nil, errNotImplemented
}

// SetCoefficientBudget lowers or raises the coefficient budget of one probe.
// Lowering it below the live coefficient total leaves the excess pending until
// the next trim.
func (f *ProbeField) SetCoefficientBudget(id string, budget int) (ProbeView, error) {
	return ProbeView{}, errNotImplemented
}
