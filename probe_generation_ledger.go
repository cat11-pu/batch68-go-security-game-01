package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"sort"
)

// AdvanceGeneration moves one probe to a new generation. Chunk coefficients
// from the previous generation are dropped and every chunk is re-armed at the
// new generation, so stale contributions can no longer be accumulated.
func (f *ProbeField) AdvanceGeneration(id string, generation uint64) (ProbeView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ProbeView{}, f.rejectLocked(ErrProbeMissing)
	}
	if generation <= p.generation {
		return ProbeView{}, f.rejectLocked(ErrStaleGeneration)
	}

	f.stats.Coefficients -= p.view.Coefficients
	for _, chunk := range p.chunks {
		if chunk == nil {
			continue
		}
		chunk.coeffs = nil
		chunk.energy = 0
		chunk.sealed = false
		chunk.generation = generation
	}
	p.generation = generation
	p.view.Generation = generation
	p.view.Coefficients = 0
	p.view.Overflowed = 0
	p.view.Sealed = 0
	p.overflow = 0
	p.sealed = 0
	return p.view, nil
}

// ResetChunk clears the coefficients and seal of one chunk without unbinding
// it.
func (f *ProbeField) ResetChunk(id string, chunk int) (ChunkView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ChunkView{}, f.rejectLocked(ErrProbeMissing)
	}
	if chunk < 0 || chunk >= len(p.chunks) || p.chunks[chunk] == nil {
		return ChunkView{}, f.rejectLocked(ErrChunkMissing)
	}
	entry := p.chunks[chunk]
	held := len(entry.coeffs)
	if entry.sealed {
		p.sealed--
	}
	entry.coeffs = nil
	entry.energy = 0
	entry.sealed = false
	f.stats.Coefficients -= held
	f.recountProbeLocked(p)
	return chunkView(id, entry), nil
}

// TruncateBands drops every coefficient above the given band from all chunks
// of one probe.
func (f *ProbeField) TruncateBands(id string, band int) (ProbeView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ProbeView{}, f.rejectLocked(ErrProbeMissing)
	}
	if band < 0 || band > p.view.Band || band > f.cfg.MaxBand {
		return ProbeView{}, f.rejectLocked(ErrBandOutOfRange)
	}
	removed := 0
	for _, chunk := range p.chunks {
		if chunk == nil {
			continue
		}
		removed += dropRecordsAboveBand(chunk, band)
	}
	f.stats.Coefficients -= removed
	f.recountProbeLocked(p)
	return p.view, nil
}

// MergeChunks folds the coefficients of one chunk into another chunk of the
// same probe and clears the source chunk.
func (f *ProbeField) MergeChunks(id string, from, to int) (ChunkView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ChunkView{}, f.rejectLocked(ErrProbeMissing)
	}
	if from == to {
		return ChunkView{}, f.rejectLocked(ErrInvalidArgument)
	}
	if from < 0 || from >= len(p.chunks) || p.chunks[from] == nil {
		return ChunkView{}, f.rejectLocked(ErrChunkMissing)
	}
	if to < 0 || to >= len(p.chunks) || p.chunks[to] == nil {
		return ChunkView{}, f.rejectLocked(ErrChunkMissing)
	}
	source := p.chunks[from]
	target := p.chunks[to]
	if source.generation != p.generation || target.generation != p.generation {
		return ChunkView{}, f.rejectLocked(ErrStaleGeneration)
	}

	target.coeffs = append(target.coeffs, source.coeffs...)
	target.energy += source.energy
	target.trimmed += source.trimmed
	if source.band > target.band {
		target.band = source.band
	}
	if source.sealed {
		p.sealed--
	}
	source.coeffs = nil
	source.energy = 0
	source.trimmed = 0
	source.sealed = false
	f.recountProbeLocked(p)
	return chunkView(id, target), nil
}

// CoefficientAt reports one accumulated coefficient of one chunk and band.
func (f *ProbeField) CoefficientAt(id string, chunk, band int) (float64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok || chunk < 0 || chunk >= len(p.chunks) || p.chunks[chunk] == nil || band < 0 {
		return 0, false
	}
	sum := 0.0
	found := false
	for _, record := range p.chunks[chunk].coeffs {
		if record.band == band {
			sum += record.value
			found = true
		}
	}
	return sum, found
}

// OverflowPending reports how many coefficients of one probe are waiting to be
// trimmed.
func (f *ProbeField) OverflowPending(id string) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return 0, false
	}
	return p.overflow, true
}

// BudgetUsage reports the live coefficient total and the committed budget
// total across all probes.
func (f *ProbeField) BudgetUsage() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats.Coefficients, f.stats.CoeffBudget
}

// ExportState serializes the probes, chunks, coefficient budgets and counters.
func (f *ProbeField) ExportState() ([]byte, error) {
	f.mu.Lock()
	state := fieldState{
		Config: f.cfg,
		Seq:    f.seq,
		Stats:  f.stats,
	}
	ids := make([]string, 0, len(f.probes))
	for id := range f.probes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	state.Probes = make([]probeState, 0, len(ids))
	for _, id := range ids {
		p := f.probes[id]
		ps := probeState{View: p.view, Overflow: p.overflow, Sealed: p.sealed}
		ps.Chunks = make([]chunkState, 0, len(p.chunks))
		for _, chunk := range p.chunks {
			if chunk == nil {
				continue
			}
			cs := chunkState{
				Index:      chunk.index,
				Band:       chunk.band,
				Generation: chunk.generation,
				Energy:     chunk.energy,
				Trimmed:    chunk.trimmed,
				Sealed:     chunk.sealed,
			}
			if len(chunk.coeffs) > 0 {
				cs.Coeffs = make([]float64, len(chunk.coeffs))
				cs.Bands = make([]int, len(chunk.coeffs))
				for i, record := range chunk.coeffs {
					cs.Coeffs[i] = record.value
					cs.Bands[i] = record.band
				}
			}
			ps.Chunks = append(ps.Chunks, cs)
		}
		state.Probes = append(state.Probes, ps)
	}
	f.mu.Unlock()
	return marshalFieldState(state)
}

// LoadState replaces the whole field state with an exported payload after
// validating all of it. A malformed payload leaves the field untouched.
func (f *ProbeField) LoadState(data []byte) error {
	state, err := decodeFieldState(data)
	if err != nil {
		return ErrBadState
	}
	probes, stats, err := validateFieldState(state)
	if err != nil {
		return ErrBadState
	}
	f.mu.Lock()
	f.cfg = state.Config
	f.seq = state.Seq
	f.probes = probes
	f.stats = stats
	f.mu.Unlock()
	return nil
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
	Bands      []int
	Energy     float64
	Trimmed    int
	Sealed     bool
}

// exportEnvelope protects an opaque state payload with a version and digest.
// The digest makes accidental corruption fail even when the mutated bytes still
// happen to form valid JSON.
type exportEnvelope struct {
	Version  int             `json:"version"`
	Digest   string          `json:"digest"`
	Snapshot json.RawMessage `json:"snapshot"`
}

// marshalFieldState encodes the payload that ExportState seals.
func marshalFieldState(state fieldState) ([]byte, error) {
	snapshot, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(snapshot)
	return json.Marshal(exportEnvelope{
		Version:  1,
		Digest:   hex.EncodeToString(digest[:]),
		Snapshot: snapshot,
	})
}

func decodeFieldState(data []byte) (fieldState, error) {
	var state fieldState
	if len(data) == 0 {
		return state, ErrBadState
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var envelope exportEnvelope
	if err := dec.Decode(&envelope); err != nil {
		return state, ErrBadState
	}
	if err := requireEOF(dec); err != nil || envelope.Version != 1 || len(envelope.Snapshot) == 0 {
		return state, ErrBadState
	}
	digest, err := hex.DecodeString(envelope.Digest)
	if err != nil || len(digest) != sha256.Size {
		return state, ErrBadState
	}
	want := sha256.Sum256(envelope.Snapshot)
	if !bytes.Equal(digest, want[:]) {
		return state, ErrBadState
	}

	inner := json.NewDecoder(bytes.NewReader(envelope.Snapshot))
	inner.DisallowUnknownFields()
	if err := inner.Decode(&state); err != nil {
		return state, ErrBadState
	}
	if err := requireEOF(inner); err != nil {
		return state, ErrBadState
	}
	return state, nil
}

func requireEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return ErrBadState
		}
		return err
	}
	return nil
}

func validateFieldState(state fieldState) (map[string]*probeEntry, FieldStats, error) {
	if !validFieldConfig(state.Config) || len(state.Probes) > state.Config.MaxProbes {
		return nil, FieldStats{}, ErrBadState
	}
	probes := make(map[string]*probeEntry, len(state.Probes))
	stats := state.Stats
	if stats.Probes != len(state.Probes) || stats.Chunks < 0 || stats.Registers < 0 ||
		stats.Retires < 0 || stats.Binds < 0 || stats.Accumulates < 0 || stats.Trims < 0 ||
		stats.Seals < 0 || stats.Rejected < 0 || stats.Compared < 0 ||
		stats.Coefficients < 0 || stats.CoeffBudget < 0 {
		return nil, FieldStats{}, ErrBadState
	}

	totalCoefficients := 0
	totalBudget := 0
	totalChunks := 0
	for _, ps := range state.Probes {
		view := ps.View
		if view.ProbeID == "" {
			return nil, FieldStats{}, ErrBadState
		}
		if _, exists := probes[view.ProbeID]; exists {
			return nil, FieldStats{}, ErrBadState
		}
		if view.Generation == 0 || view.Chunks <= 0 || view.Chunks > state.Config.MaxChunks ||
			view.Band < 0 || view.Band > state.Config.MaxBand || view.Budget <= 0 ||
			view.Budget > state.Config.MaxCoeffBudget || ps.Overflow < 0 || ps.Sealed < 0 ||
			len(ps.Chunks) > view.Chunks {
			return nil, FieldStats{}, ErrBadState
		}

		p := &probeEntry{view: view, chunks: make([]*chunkEntry, view.Chunks), generation: view.Generation}
		probeCoefficients := 0
		probeSealed := 0
		for _, cs := range ps.Chunks {
			if cs.Index < 0 || cs.Index >= view.Chunks || p.chunks[cs.Index] != nil ||
				cs.Band < 0 || cs.Band > view.Band || cs.Band > state.Config.MaxBand ||
				cs.Generation == 0 || cs.Generation != view.Generation ||
				cs.Trimmed < 0 || len(cs.Coeffs) != len(cs.Bands) {
				return nil, FieldStats{}, ErrBadState
			}
			entry := &chunkEntry{
				index:      cs.Index,
				band:       cs.Band,
				generation: cs.Generation,
				trimmed:    cs.Trimmed,
				sealed:     cs.Sealed,
			}
			if len(cs.Coeffs) > 0 {
				entry.coeffs = make([]coefficientRecord, len(cs.Coeffs))
			}
			energy := 0.0
			for i, value := range cs.Coeffs {
				band := cs.Bands[i]
				if band < 0 || band > cs.Band || !finite(value) {
					return nil, FieldStats{}, ErrBadState
				}
				entry.coeffs[i] = coefficientRecord{band: band, value: value}
				energy += value
			}
			if !closeFloat(energy, cs.Energy) {
				return nil, FieldStats{}, ErrBadState
			}
			entry.energy = cs.Energy
			if entry.sealed {
				probeSealed++
			}
			probeCoefficients += len(entry.coeffs)
			p.chunks[cs.Index] = entry
			totalChunks++
		}
		overflow := 0
		if probeCoefficients > view.Budget {
			overflow = probeCoefficients - view.Budget
		}
		if view.Coefficients != probeCoefficients || view.Overflowed != overflow ||
			ps.Overflow != overflow || view.Sealed != probeSealed || ps.Sealed != probeSealed {
			return nil, FieldStats{}, ErrBadState
		}
		p.overflow = overflow
		p.sealed = probeSealed
		probes[view.ProbeID] = p
		totalCoefficients += probeCoefficients
		totalBudget += view.Budget
	}
	if stats.Chunks != totalChunks || stats.Coefficients != totalCoefficients || stats.CoeffBudget != totalBudget {
		return nil, FieldStats{}, ErrBadState
	}
	return probes, stats, nil
}

func closeFloat(a, b float64) bool {
	scale := math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
	return math.Abs(a-b) <= 1e-9*scale
}
