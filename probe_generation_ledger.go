package task

import "encoding/json"

// AdvanceGeneration moves one probe to a new generation. Chunk coefficients
// from the previous generation are dropped and every chunk is re-armed at the
// new generation, so stale contributions can no longer be accumulated.
func (f *ProbeField) AdvanceGeneration(id string, generation uint64) (ProbeView, error) {
	return ProbeView{}, errNotImplemented
}

// ResetChunk clears the coefficients and seal of one chunk without unbinding
// it.
func (f *ProbeField) ResetChunk(id string, chunk int) (ChunkView, error) {
	return ChunkView{}, errNotImplemented
}

// TruncateBands drops every coefficient above the given band from all chunks
// of one probe.
func (f *ProbeField) TruncateBands(id string, band int) (ProbeView, error) {
	return ProbeView{}, errNotImplemented
}

// MergeChunks folds the coefficients of one chunk into another chunk of the
// same probe and clears the source chunk.
func (f *ProbeField) MergeChunks(id string, from, to int) (ChunkView, error) {
	return ChunkView{}, errNotImplemented
}

// CoefficientAt reports one accumulated coefficient of one chunk and band.
func (f *ProbeField) CoefficientAt(id string, chunk, band int) (float64, bool) {
	return 0, false
}

// OverflowPending reports how many coefficients of one probe are waiting to be
// trimmed.
func (f *ProbeField) OverflowPending(id string) (int, bool) {
	return 0, false
}

// BudgetUsage reports the live coefficient total and the committed budget
// total across all probes.
func (f *ProbeField) BudgetUsage() (int, int) {
	return 0, 0
}

// ExportState serializes the probes, chunks, coefficient budgets and counters.
func (f *ProbeField) ExportState() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadState replaces the whole field state with an exported payload after
// validating all of it. A malformed payload leaves the field untouched.
func (f *ProbeField) LoadState(data []byte) error {
	return errNotImplemented
}

// fieldState is the serialized form sealed inside an export payload.
type fieldState struct {
	Config FieldConfig
	Seq    uint64
	Probes []probeState
	Stats  FieldStats
}

// probeState is the serialized state of one probe.
type probeState struct {
	View     ProbeView
	Overflow int
	Sealed   int
	Chunks   []chunkState
}

// chunkState is the serialized state of one basis-function chunk.
type chunkState struct {
	Index      int
	Band       int
	Generation uint64
	Coeffs     []float64
	Energy     float64
	Trimmed    int
	Sealed     bool
}

// marshalFieldState encodes the payload that ExportState seals.
func marshalFieldState(state fieldState) ([]byte, error) {
	return json.Marshal(state)
}
