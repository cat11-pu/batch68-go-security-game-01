package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported by the SSR pyramid walker.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrLevelExists     = errors.New("pyramid level already open")
	ErrLevelMissing    = errors.New("pyramid level not open")
	ErrLevelCap        = errors.New("pyramid level capacity exhausted")
	ErrLevelNotEmpty   = errors.New("pyramid level still holds rays")
	ErrLevelCapacity   = errors.New("pyramid level ray capacity exceeded")
	ErrRayExists       = errors.New("ray already spawned")
	ErrRayMissing      = errors.New("ray not spawned")
	ErrRayCap          = errors.New("ray capacity exhausted")
	ErrRayResolved     = errors.New("ray already resolved")
	ErrRayUnresolved   = errors.New("ray has no hit or miss to resolve")
	ErrStalePyramid    = errors.New("pyramid generation is stale")
	ErrStepBudget      = errors.New("ray step budget exceeded")
	ErrLevelQuota      = errors.New("level step quota exhausted")
	ErrHitCap          = errors.New("reflection hit capacity exhausted")
	ErrBadLedger       = errors.New("malformed pyramid ledger")
)

// SSRBudget bounds one screen space reflection pyramid walker.
type SSRBudget struct {
	MaxRays           int
	MaxLevels         int
	MaxStepsPerRay    int
	MaxHits           int
	MaxComparePerWalk int
}

// LevelView is the state of one depth pyramid level.
type LevelView struct {
	Level       int
	Generation  uint64
	Capacity    int
	Rays        int
	StepsBudget int
	StepsUsed   int
	Hits        int
	Open        bool
}

// RayView is the state of one reflection ray.
type RayView struct {
	RayID      string
	Level      int
	Generation uint64
	StartDepth int
	MaxSteps   int
	Steps      int
	Hit        bool
	Miss       bool
	Distance   int
	Resolved   bool
}

// WalkResult is the outcome of one walk request.
type WalkResult struct {
	RayID      string
	Level      int
	Generation uint64
	Steps      int
	Remaining  int
	Hit        bool
	Miss       bool
	Resolved   bool
	Compared   int
}

// PyramidView is the aggregate state of the depth pyramid.
type PyramidView struct {
	Generation uint64
	Levels     int
	Rays       int
	StepsUsed  int
	Hits       int
}

// SSRStats counts the activity of one pyramid walker.
type SSRStats struct {
	Levels   int
	Rays     int
	Opened   int64
	Closed   int64
	Spawned  int64
	Retired  int64
	Walks    int64
	Promotes int64
	Hits     int64
	Misses   int64
	Resolves int64
	Rebuilds int64
	Rejected int64
	Compares int64
}

// levelEntry keeps the rays assigned to one pyramid level.
type levelEntry struct {
	view LevelView
	rays map[string]struct{}
}

// rayEntry keeps one reflection ray.
type rayEntry struct {
	view   RayView
	loaded bool
}

// SSRPyramidWalker tracks reflection rays against a hierarchical depth pyramid.
type SSRPyramidWalker struct {
	budget SSRBudget

	mu         sync.Mutex
	generation uint64
	levels     map[int]*levelEntry
	rays       map[string]*rayEntry
	stats      SSRStats
}

const (
	ledgerMagic   = "ssr-pyramid-ledger"
	ledgerVersion = 1
)

type ledgerState struct {
	Budget     SSRBudget   `json:"budget"`
	Generation uint64      `json:"generation"`
	Levels     []LevelView `json:"levels"`
	Rays       []RayView   `json:"rays"`
	Stats      SSRStats    `json:"stats"`
}

type ledgerEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// NewSSRPyramidWalker builds an empty walker at pyramid generation one.
func NewSSRPyramidWalker(budget SSRBudget) *SSRPyramidWalker {
	return &SSRPyramidWalker{
		budget:     budget,
		generation: 1,
		levels:     make(map[int]*levelEntry),
		rays:       make(map[string]*rayEntry),
	}
}

// ApplyBudget replaces the bounds of the walker. A rejected replacement leaves
// the previous bounds in force.
func (w *SSRPyramidWalker) ApplyBudget(budget SSRBudget) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validBudget(budget) {
		return w.rejectLocked(ErrInvalidArgument)
	}
	if len(w.levels) > budget.MaxLevels {
		return w.rejectLocked(ErrLevelCap)
	}
	for level := range w.levels {
		if level < 0 || level >= budget.MaxLevels {
			return w.rejectLocked(ErrLevelCap)
		}
	}
	if len(w.rays) > budget.MaxRays {
		return w.rejectLocked(ErrRayCap)
	}
	if w.hitsUsedLocked() > budget.MaxHits {
		return w.rejectLocked(ErrHitCap)
	}
	for _, ray := range w.rays {
		if ray.view.MaxSteps > budget.MaxStepsPerRay {
			return w.rejectLocked(ErrStepBudget)
		}
	}
	for _, level := range w.levels {
		if level.view.Capacity > budget.MaxRays {
			return w.rejectLocked(ErrLevelCapacity)
		}
	}

	w.budget = budget
	return nil
}

// Budget returns the bounds the walker was built with.
func (w *SSRPyramidWalker) Budget() SSRBudget {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.budget
}

// SpawnRay registers a reflection ray on one depth pyramid level.
func (w *SSRPyramidWalker) SpawnRay(id string, level, startDepth, maxSteps int, generation uint64) (RayView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if id == "" || startDepth < 0 || maxSteps <= 0 {
		return RayView{}, w.rejectLocked(ErrInvalidArgument)
	}
	if generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	if maxSteps > w.budget.MaxStepsPerRay {
		return RayView{}, w.rejectLocked(ErrStepBudget)
	}
	if _, ok := w.rays[id]; ok {
		return RayView{}, w.rejectLocked(ErrRayExists)
	}
	entry, ok := w.levels[level]
	if !ok {
		return RayView{}, w.rejectLocked(ErrLevelMissing)
	}
	if entry.view.Generation != generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	if len(entry.rays) >= entry.view.Capacity {
		return RayView{}, w.rejectLocked(ErrLevelCapacity)
	}
	if len(w.rays) >= w.budget.MaxRays {
		return RayView{}, w.rejectLocked(ErrRayCap)
	}

	view := RayView{
		RayID:      id,
		Level:      level,
		Generation: generation,
		StartDepth: startDepth,
		MaxSteps:   maxSteps,
	}
	w.rays[id] = &rayEntry{view: view}
	entry.rays[id] = struct{}{}
	entry.view.Rays++
	w.stats.Spawned++
	w.stats.Rays++
	return view, nil
}

// WalkRay advances one reflection ray by a number of march steps, consuming
// both the per-ray step budget and the level quota.
func (w *SSRPyramidWalker) WalkRay(id string, steps int, generation uint64) (WalkResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if generation != w.generation {
		return WalkResult{}, w.rejectLocked(ErrStalePyramid)
	}
	ray, ok := w.rays[id]
	if !ok {
		return WalkResult{}, w.rejectLocked(ErrRayMissing)
	}
	if ray.view.Generation != w.generation {
		return WalkResult{}, w.rejectLocked(ErrStalePyramid)
	}
	if ray.view.Hit || (ray.view.Miss && (!ray.view.Resolved || !ray.loaded)) {
		return WalkResult{}, w.rejectLocked(ErrRayResolved)
	}
	if steps <= 0 {
		return WalkResult{}, w.rejectLocked(ErrInvalidArgument)
	}
	if steps > ray.view.MaxSteps-ray.view.Steps {
		return WalkResult{}, w.rejectLocked(ErrStepBudget)
	}
	entry, ok := w.levels[ray.view.Level]
	if !ok {
		return WalkResult{}, w.rejectLocked(ErrLevelMissing)
	}
	if entry.view.Generation != w.generation {
		return WalkResult{}, w.rejectLocked(ErrStalePyramid)
	}
	if steps > entry.view.StepsBudget-entry.view.StepsUsed {
		return WalkResult{}, w.rejectLocked(ErrLevelQuota)
	}
	if w.budget.MaxComparePerWalk < 1 {
		return WalkResult{}, w.rejectLocked(ErrInvalidArgument)
	}

	const compared = 1
	ray.view.Steps += steps
	entry.view.StepsUsed += steps
	w.stats.Walks++
	w.stats.Compares += compared

	return WalkResult{
		RayID:      ray.view.RayID,
		Level:      ray.view.Level,
		Generation: ray.view.Generation,
		Steps:      ray.view.Steps,
		Remaining:  ray.view.MaxSteps - ray.view.Steps,
		Hit:        ray.view.Hit,
		Miss:       ray.view.Miss,
		Resolved:   ray.view.Resolved,
		Compared:   compared,
	}, nil
}

// RecordHit records a reflection hit and its distance for one ray.
func (w *SSRPyramidWalker) RecordHit(id string, distance int, generation uint64) (RayView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	ray, ok := w.rays[id]
	if !ok {
		return RayView{}, w.rejectLocked(ErrRayMissing)
	}
	if ray.view.Generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	if ray.view.Resolved || ray.view.Hit || ray.view.Miss {
		return RayView{}, w.rejectLocked(ErrRayResolved)
	}
	if distance < 0 {
		return RayView{}, w.rejectLocked(ErrInvalidArgument)
	}
	if w.hitsUsedLocked() >= w.budget.MaxHits {
		return RayView{}, w.rejectLocked(ErrHitCap)
	}
	entry, ok := w.levels[ray.view.Level]
	if !ok {
		return RayView{}, w.rejectLocked(ErrLevelMissing)
	}

	ray.view.Hit = true
	ray.view.Distance = distance
	entry.view.Hits++
	w.stats.Hits++
	return ray.view, nil
}

// RecordMiss records a reflection miss for one ray.
func (w *SSRPyramidWalker) RecordMiss(id string, generation uint64) (RayView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	ray, ok := w.rays[id]
	if !ok {
		return RayView{}, w.rejectLocked(ErrRayMissing)
	}
	if ray.view.Generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	if ray.view.Resolved || ray.view.Hit || ray.view.Miss {
		return RayView{}, w.rejectLocked(ErrRayResolved)
	}

	ray.view.Miss = true
	w.stats.Misses++
	return ray.view, nil
}

// ResolveRay publishes the recorded hit or miss of one ray.
func (w *SSRPyramidWalker) ResolveRay(id string) (RayView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	ray, ok := w.rays[id]
	if !ok {
		return RayView{}, w.rejectLocked(ErrRayMissing)
	}
	if ray.view.Generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	if ray.view.Resolved {
		return RayView{}, w.rejectLocked(ErrRayResolved)
	}
	if !ray.view.Hit && !ray.view.Miss {
		return RayView{}, w.rejectLocked(ErrRayUnresolved)
	}

	ray.view.Resolved = true
	w.stats.Resolves++
	return ray.view, nil
}

// Stats reports the counters of the walker.
func (w *SSRPyramidWalker) Stats() SSRStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	stats := w.stats
	stats.Levels = len(w.levels)
	return stats
}

// ExportLedger exports the levels, rays, pyramid generation and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (w *SSRPyramidWalker) ExportLedger() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	state := ledgerState{
		Budget:     w.budget,
		Generation: w.generation,
		Stats:      w.stats,
	}
	for _, level := range w.levels {
		state.Levels = append(state.Levels, level.view)
	}
	sort.Slice(state.Levels, func(i, j int) bool { return state.Levels[i].Level < state.Levels[j].Level })
	for _, ray := range w.rays {
		state.Rays = append(state.Rays, ray.view)
	}
	sort.Slice(state.Rays, func(i, j int) bool { return state.Rays[i].RayID < state.Rays[j].RayID })

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := ledgerEnvelope{
		Magic:    ledgerMagic,
		Version:  ledgerVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// LoadLedger replaces the whole walker with an opaque export after validating
// the complete payload. A malformed payload leaves the walker untouched.
func (w *SSRPyramidWalker) LoadLedger(data []byte) error {
	state, err := decodeLedger(data)
	if err != nil || validateLedger(state) != nil {
		return ErrBadLedger
	}

	levels := make(map[int]*levelEntry, len(state.Levels))
	for _, view := range state.Levels {
		levels[view.Level] = &levelEntry{
			view: view,
			rays: make(map[string]struct{}, view.Rays),
		}
	}
	rays := make(map[string]*rayEntry, len(state.Rays))
	for _, view := range state.Rays {
		rays[view.RayID] = &rayEntry{view: view, loaded: true}
		levels[view.Level].rays[view.RayID] = struct{}{}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.budget = state.Budget
	w.generation = state.Generation
	w.levels = levels
	w.rays = rays
	w.stats = state.Stats
	return nil
}

func validBudget(budget SSRBudget) bool {
	return budget.MaxRays > 0 &&
		budget.MaxLevels > 0 &&
		budget.MaxStepsPerRay > 0 &&
		budget.MaxHits > 0 &&
		budget.MaxComparePerWalk > 0
}

func (w *SSRPyramidWalker) rejectLocked(err error) error {
	w.stats.Rejected++
	return err
}

func (w *SSRPyramidWalker) hitsUsedLocked() int {
	total := 0
	for _, level := range w.levels {
		total += level.view.Hits
	}
	return total
}

func decodeLedger(data []byte) (ledgerState, error) {
	var envelope ledgerEnvelope
	if err := decodeStrictJSON(data, &envelope); err != nil {
		return ledgerState{}, err
	}
	if envelope.Magic != ledgerMagic || envelope.Version != ledgerVersion || len(envelope.Payload) == 0 {
		return ledgerState{}, ErrBadLedger
	}
	sum := sha256.Sum256(envelope.Payload)
	want := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(envelope.Checksum), []byte(want)) != 1 {
		return ledgerState{}, ErrBadLedger
	}
	var state ledgerState
	if err := decodeStrictJSON(envelope.Payload, &state); err != nil {
		return ledgerState{}, err
	}
	return state, nil
}

func decodeStrictJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("trailing JSON value")
		}
		return err
	}
	return nil
}

func validateLedger(state ledgerState) error {
	if !validBudget(state.Budget) || state.Generation == 0 || len(state.Levels) > state.Budget.MaxLevels || len(state.Rays) > state.Budget.MaxRays {
		return ErrBadLedger
	}

	if !validStats(state.Stats) {
		return ErrBadLedger
	}

	levels := make(map[int]LevelView, len(state.Levels))
	rayCounts := make(map[int]int, len(state.Levels))
	for _, level := range state.Levels {
		if level.Level < 0 || level.Level >= state.Budget.MaxLevels || level.Generation != state.Generation || !level.Open {
			return ErrBadLedger
		}
		if _, exists := levels[level.Level]; exists {
			return ErrBadLedger
		}
		if level.Capacity <= 0 || level.Capacity > state.Budget.MaxRays || level.StepsBudget <= 0 {
			return ErrBadLedger
		}
		if level.Rays < 0 || level.Rays > level.Capacity || level.StepsUsed < 0 || level.StepsUsed > level.StepsBudget || level.Hits < 0 || level.Hits > state.Budget.MaxHits {
			return ErrBadLedger
		}
		levels[level.Level] = level
	}

	seenRays := make(map[string]struct{}, len(state.Rays))
	var levelHits, currentMisses int64
	for _, ray := range state.Rays {
		if ray.RayID == "" || ray.Generation == 0 || ray.Generation > state.Generation {
			return ErrBadLedger
		}
		if _, exists := seenRays[ray.RayID]; exists {
			return ErrBadLedger
		}
		seenRays[ray.RayID] = struct{}{}
		level, ok := levels[ray.Level]
		if !ok {
			return ErrBadLedger
		}
		if ray.StartDepth < 0 || ray.MaxSteps <= 0 || ray.MaxSteps > state.Budget.MaxStepsPerRay || ray.Steps < 0 || ray.Steps > ray.MaxSteps {
			return ErrBadLedger
		}
		if ray.Hit && ray.Miss {
			return ErrBadLedger
		}
		if ray.Hit {
			if ray.Distance < 0 {
				return ErrBadLedger
			}
		} else if ray.Distance != 0 {
			return ErrBadLedger
		}
		if ray.Resolved && !ray.Hit && !ray.Miss {
			return ErrBadLedger
		}
		if ray.Miss {
			currentMisses++
		}
		rayCounts[ray.Level]++
		if rayCounts[ray.Level] > level.Capacity {
			return ErrBadLedger
		}
	}
	for levelID, count := range rayCounts {
		if levels[levelID].Rays != count {
			return ErrBadLedger
		}
	}
	for levelID, level := range levels {
		if rayCounts[levelID] != level.Rays {
			return ErrBadLedger
		}
		levelHits += int64(level.Hits)
	}
	if levelHits > int64(state.Budget.MaxHits) {
		return ErrBadLedger
	}
	stats := state.Stats
	if stats.Opened < stats.Closed || stats.Spawned < stats.Retired || stats.Compares < stats.Walks || stats.Resolves > stats.Hits+stats.Misses {
		return ErrBadLedger
	}
	if int64(stats.Levels) > stats.Opened || int64(stats.Rays) < int64(len(state.Rays)) || int64(stats.Rays) > stats.Spawned {
		return ErrBadLedger
	}
	if stats.Hits > stats.Spawned || stats.Misses > stats.Spawned || stats.Hits+stats.Misses > stats.Spawned {
		return ErrBadLedger
	}
	if stats.Opened-stats.Closed != int64(len(levels)) || stats.Spawned-stats.Retired != int64(len(state.Rays)) {
		return ErrBadLedger
	}
	if levelHits > stats.Hits || currentMisses > stats.Misses {
		return ErrBadLedger
	}
	return nil
}

func validStats(stats SSRStats) bool {
	return stats.Levels >= 0 &&
		stats.Rays >= 0 &&
		stats.Opened >= 0 &&
		stats.Closed >= 0 &&
		stats.Spawned >= 0 &&
		stats.Retired >= 0 &&
		stats.Walks >= 0 &&
		stats.Promotes >= 0 &&
		stats.Hits >= 0 &&
		stats.Misses >= 0 &&
		stats.Resolves >= 0 &&
		stats.Rebuilds >= 0 &&
		stats.Rejected >= 0 &&
		stats.Compares >= 0
}
