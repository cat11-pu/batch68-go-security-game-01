package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported by the probe coefficient field.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrProbeExists     = errors.New("probe already registered")
	ErrProbeMissing    = errors.New("probe not registered")
	ErrProbeCap        = errors.New("probe capacity exhausted")
	ErrChunkExists     = errors.New("basis chunk already bound")
	ErrChunkMissing    = errors.New("basis chunk not bound")
	ErrBandOutOfRange  = errors.New("sh band outside the configured range")
	ErrStaleGeneration = errors.New("stale probe generation")
	ErrCoeffBudget     = errors.New("coefficient budget exhausted")
	ErrOverflowPending = errors.New("chunk still carries untrimmed overflow")
	ErrBadState        = errors.New("malformed state payload")
)

// FieldConfig bounds one probe coefficient field. MaxCoeffBudget is the
// per-probe coefficient ceiling, MaxChunks the per-probe chunk count and
// MaxBand the highest spherical harmonics band a chunk may declare.
type FieldConfig struct {
	MaxProbes         int
	MaxChunks         int
	MaxCoeffBudget    int
	MaxBand           int
	MaxComparePerPass int
}

// ProbeView is the externally visible state of one light probe. Overflowed
// counts coefficients clipped away since the last trim, Sealed the number of
// sealed chunks.
type ProbeView struct {
	ProbeID      string
	Generation   uint64
	Chunks       int
	Band         int
	Budget       int
	Coefficients int
	Overflowed   int
	Sealed       int
}

// ChunkView is the public state of one basis-function chunk of one probe.
type ChunkView struct {
	ProbeID      string
	Index        int
	Band         int
	Generation   uint64
	Coefficients int
	Energy       float64
	Trimmed      int
	Sealed       bool
}

// TrimView is the outcome of one overflow trim on one chunk.
type TrimView struct {
	ProbeID   string
	Chunk     int
	Trimmed   int
	Remaining int
	Budget    int
}

// FieldStats counts the activity of one probe field. Coefficients and
// CoeffBudget are the live coefficient total and the committed budget total
// across all probes.
type FieldStats struct {
	Probes       int
	Chunks       int
	Registers    int64
	Retires      int64
	Binds        int64
	Accumulates  int64
	Trims        int64
	Seals        int64
	Rejected     int64
	Compared     int64
	Coefficients int
	CoeffBudget  int
}

// probeEntry keeps one probe and the state that is not public.
type probeEntry struct {
	view       ProbeView
	chunks     []*chunkEntry
	overflow   int
	sealed     int
	generation uint64
}

// coefficientRecord is one accepted basis-function contribution. Keeping each
// contribution makes budget trimming and state round-trips lossless.
type coefficientRecord struct {
	band  int
	value float64
}

// chunkEntry keeps one basis-function chunk and its coefficient records.
type chunkEntry struct {
	index      int
	band       int
	generation uint64
	coeffs     []coefficientRecord
	energy     float64
	trimmed    int
	sealed     bool
}

// ProbeField accumulates spherical harmonics coefficients of light probes in
// chunks and clips them against a per-probe coefficient budget. Contributions
// from older probe generations stay addressable but accept no new writes.
type ProbeField struct {
	cfg    FieldConfig
	mu     sync.Mutex
	seq    uint64
	probes map[string]*probeEntry
	stats  FieldStats
}

// NewProbeField builds an empty coefficient field with the given bounds.
func NewProbeField(cfg FieldConfig) *ProbeField {
	return &ProbeField{
		cfg:    cfg,
		probes: make(map[string]*probeEntry),
	}
}

// ApplyLimits replaces the bounds without discarding registered probes.
func (f *ProbeField) ApplyLimits(cfg FieldConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !validFieldConfig(cfg) {
		return f.rejectLocked(ErrInvalidArgument)
	}
	f.cfg = cfg
	return nil
}

// Limits returns the bounds the field was built with.
func (f *ProbeField) Limits() FieldConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// RegisterProbe records one light probe at generation one with its chunk count
// and highest spherical harmonics band.
func (f *ProbeField) RegisterProbe(id string, chunks, band int) (ProbeView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == "" || chunks <= 0 || band < 0 || !validFieldConfig(f.cfg) {
		return ProbeView{}, f.rejectLocked(ErrInvalidArgument)
	}
	if chunks > f.cfg.MaxChunks || band > f.cfg.MaxBand {
		return ProbeView{}, f.rejectLocked(ErrInvalidArgument)
	}
	if _, ok := f.probes[id]; ok {
		return ProbeView{}, f.rejectLocked(ErrProbeExists)
	}
	if len(f.probes) >= f.cfg.MaxProbes {
		return ProbeView{}, f.rejectLocked(ErrProbeCap)
	}

	p := &probeEntry{
		view: ProbeView{
			ProbeID:    id,
			Generation: 1,
			Chunks:     chunks,
			Band:       band,
			Budget:     f.cfg.MaxCoeffBudget,
		},
		chunks:     make([]*chunkEntry, chunks),
		generation: 1,
	}
	f.probes[id] = p
	f.stats.Probes = len(f.probes)
	f.stats.Registers++
	f.stats.CoeffBudget += p.view.Budget
	return p.view, nil
}

// RetireProbe removes one probe together with its chunks and coefficients.
func (f *ProbeField) RetireProbe(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return f.rejectLocked(ErrProbeMissing)
	}
	for _, chunk := range p.chunks {
		if chunk != nil {
			f.stats.Chunks--
		}
	}
	f.stats.Coefficients -= p.view.Coefficients
	f.stats.CoeffBudget -= p.view.Budget
	delete(f.probes, id)
	f.stats.Probes = len(f.probes)
	f.stats.Retires++
	return nil
}

// RebindProbe changes the chunk count and band of one registered probe and
// drops coefficients that no longer fit the new bounds.
func (f *ProbeField) RebindProbe(id string, chunks, band int) (ProbeView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ProbeView{}, f.rejectLocked(ErrProbeMissing)
	}
	if chunks <= 0 || band < 0 || chunks > f.cfg.MaxChunks || band > f.cfg.MaxBand {
		return ProbeView{}, f.rejectLocked(ErrInvalidArgument)
	}

	if chunks < len(p.chunks) {
		for index := chunks; index < len(p.chunks); index++ {
			chunk := p.chunks[index]
			if chunk == nil {
				continue
			}
			f.stats.Chunks--
			f.stats.Coefficients -= len(chunk.coeffs)
			if chunk.sealed {
				p.sealed--
			}
		}
		p.chunks = p.chunks[:chunks]
	} else if chunks > len(p.chunks) {
		grown := make([]*chunkEntry, chunks)
		copy(grown, p.chunks)
		p.chunks = grown
	}

	if band < p.view.Band {
		for _, chunk := range p.chunks {
			if chunk == nil {
				continue
			}
			if chunk.band > band {
				chunk.band = band
			}
			removed := dropRecordsAboveBand(chunk, band)
			if removed > 0 {
				f.stats.Coefficients -= removed
			}
		}
	}

	p.view.Chunks = chunks
	p.view.Band = band
	if p.view.Budget > f.cfg.MaxCoeffBudget {
		f.stats.CoeffBudget -= p.view.Budget - f.cfg.MaxCoeffBudget
		p.view.Budget = f.cfg.MaxCoeffBudget
	}
	f.recountProbeLocked(p)
	return p.view, nil
}

// ProbeInfo reports the public view of one probe.
func (f *ProbeField) ProbeInfo(id string) (ProbeView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.probes[id]
	if !ok {
		return ProbeView{}, false
	}
	return p.view, true
}

// ListProbes reports every registered probe ordered by identifier.
func (f *ProbeField) ListProbes() []ProbeView {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, 0, len(f.probes))
	for id := range f.probes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]ProbeView, 0, len(ids))
	for _, id := range ids {
		out = append(out, f.probes[id].view)
	}
	return out
}

// Stats reports the counters of the field.
func (f *ProbeField) Stats() FieldStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats
}

// validFieldConfig reports whether the bounds are usable.
func validFieldConfig(cfg FieldConfig) bool {
	return cfg.MaxProbes > 0 &&
		cfg.MaxChunks > 0 &&
		cfg.MaxCoeffBudget > 0 &&
		cfg.MaxBand > 0 &&
		cfg.MaxComparePerPass > 0
}

func (f *ProbeField) rejectLocked(err error) error {
	f.stats.Rejected++
	return err
}

// recountProbeLocked recomputes only the probe totals. It is used when the
// field coefficient total has already been adjusted incrementally.
func (f *ProbeField) recountProbeLocked(p *probeEntry) {
	total := 0
	sealed := 0
	for _, chunk := range p.chunks {
		if chunk == nil {
			continue
		}
		total += len(chunk.coeffs)
		if chunk.sealed {
			sealed++
		}
	}
	p.view.Coefficients = total
	p.sealed = sealed
	p.view.Sealed = sealed
	if total > p.view.Budget {
		p.overflow = total - p.view.Budget
	} else {
		p.overflow = 0
	}
	p.view.Overflowed = p.overflow
}

func chunkView(id string, chunk *chunkEntry) ChunkView {
	return ChunkView{
		ProbeID:      id,
		Index:        chunk.index,
		Band:         chunk.band,
		Generation:   chunk.generation,
		Coefficients: len(chunk.coeffs),
		Energy:       chunk.energy,
		Trimmed:      chunk.trimmed,
		Sealed:       chunk.sealed,
	}
}

// dropRecordsAboveBand removes records outside a chunk's band ceiling and
// returns how many records were removed.
func dropRecordsAboveBand(chunk *chunkEntry, band int) int {
	if len(chunk.coeffs) == 0 {
		return 0
	}
	oldLen := len(chunk.coeffs)
	write := 0
	for _, record := range chunk.coeffs {
		if record.band <= band {
			chunk.coeffs[write] = record
			write++
		} else {
			chunk.energy -= record.value
		}
	}
	chunk.coeffs = chunk.coeffs[:write]
	removed := oldLen - write
	chunk.trimmed += removed
	return removed
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
