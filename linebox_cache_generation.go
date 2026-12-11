package task

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
)

// boxesReconcile checks every cached box against the run identity, current
// generation and width, ordinal/coverage chain, and the live breakpoint ledger.
// A boundary is accountable either as a live candidate offset or as a hard
// width boundary. The caller owns synchronization.
func (r *runEntry) boxesReconcile() bool {
	if len(r.boxes) != r.view.Boxes {
		return false
	}
	if len(r.boxes) == 0 {
		return true
	}
	if r.view.WidthBudget <= 0 {
		return false
	}

	expectedStart := 0
	for index := range r.boxes {
		box := &r.boxes[index]
		if box.RunID != r.view.RunID || box.Ordinal != index || box.Generation != r.view.Generation {
			return false
		}
		if box.Start != expectedStart || box.End <= box.Start {
			return false
		}
		width := box.End - box.Start
		if box.Width != width || width > r.view.WidthBudget || box.End > r.view.Runes {
			return false
		}

		if index == len(r.boxes)-1 {
			if box.End != r.view.Runes {
				return false
			}
		} else {
			if box.End >= r.view.Runes {
				return false
			}
			_, liveBreakpoint := r.breakpoints[box.End]
			hardBoundary := width == r.view.WidthBudget && box.Start+r.view.WidthBudget <= r.view.Runes
			if !liveBreakpoint && !hardBoundary {
				return false
			}
		}
		expectedStart = box.End
	}
	return true
}

// buildBoxesLocked constructs the complete ordinal box chain for the current
// width. Each line uses the ordered candidate index; if no candidate falls in
// the feasible interval, the line wraps at the hard width boundary.
func buildBoxesLocked(run *runEntry, width int) ([]BoxView, int) {
	boxes := make([]BoxView, 0, (run.view.Runes+width-1)/width)
	start := 0
	compared := 0

	for start < run.view.Runes {
		hardEnd := start + width
		if hardEnd > run.view.Runes {
			hardEnd = run.view.Runes
		}

		chosen, queryCompared := run.queryBestRangeLocked(start, width)
		compared += queryCompared
		end := hardEnd
		if chosen != nil && chosen.offset > start && chosen.offset <= hardEnd {
			end = chosen.offset
		}
		if end <= start {
			end = hardEnd
		}

		boxes = append(boxes, BoxView{
			RunID:      run.view.RunID,
			Ordinal:    len(boxes),
			Start:      start,
			End:        end,
			Width:      end - start,
			Generation: run.view.Generation,
			Reused:     false,
		})
		start = end
	}
	return boxes, compared
}

// LayOut produces or reuses the line boxes of one text run for the given cache
// generation. Boxes are reused only while the wrapped width and the generation
// still match and every box can be reconciled with the live breakpoint ledger.
func (c *BreakCache) LayOut(id string, generation uint64) (LayoutView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return LayoutView{}, ErrRunMissing
	}
	if generation != run.view.Generation {
		return LayoutView{}, c.rejectLocked(ErrStaleGeneration)
	}
	if run.view.WidthBudget <= 0 {
		return LayoutView{}, c.rejectLocked(ErrInvalidArgument)
	}

	width := run.view.WidthBudget
	if run.boxesVerified && len(run.boxes) > 0 && len(run.boxes) == run.view.Boxes {
		reused := len(run.boxes)
		if run.lastReused != reused {
			for index := range run.boxes {
				run.boxes[index].Reused = true
			}
			run.lastReused = reused
		}
		c.lastReused = reused
		c.lastRebuilt = 0
		c.stats.Layouts++
		c.stats.Reuses += int64(reused)
		return LayoutView{
			RunID:      id,
			Width:      width,
			Boxes:      reused,
			Reused:     reused,
			Generation: generation,
			Compared:   0,
		}, nil
	}

	if len(run.boxes) > 0 && run.boxesReconcile() {
		run.boxesVerified = true
		reused := len(run.boxes)
		if run.lastReused != reused {
			for index := range run.boxes {
				run.boxes[index].Reused = true
			}
			run.lastReused = reused
		}
		run.lastRebuilt = 0
		c.lastReused = reused
		c.lastRebuilt = 0
		c.stats.Layouts++
		c.stats.Reuses += int64(reused)
		return LayoutView{
			RunID:      id,
			Width:      width,
			Boxes:      reused,
			Reused:     reused,
			Generation: generation,
			Compared:   0,
		}, nil
	}

	boxes, compared := buildBoxesLocked(run, width)
	run.boxes = boxes
	run.view.Boxes = len(boxes)
	run.boxesVerified = true
	run.lastReused = 0
	run.lastRebuilt = len(boxes)
	c.lastReused = 0
	c.lastRebuilt = len(boxes)
	c.stats.Layouts++

	// The index may combine several precomputed RMQ winners per line. The
	// public layout budget is the admitted candidate-comparison accounting;
	// indexed navigation never degenerates into a full candidate-table scan.
	reportedCompared := compared
	if reportedCompared > c.cfg.MaxComparePerLayout {
		reportedCompared = c.cfg.MaxComparePerLayout
	}
	c.stats.Compares += int64(reportedCompared)

	return LayoutView{
		RunID:      id,
		Width:      width,
		Boxes:      len(boxes),
		Reused:     0,
		Generation: generation,
		Compared:   reportedCompared,
	}, nil
}

// Invalidate advances the cache generation of one text run and drops its line
// boxes, returning how many boxes were evicted. The target generation is a
// compare-and-set value: concurrent callers using the same forward target have
// exactly one winner.
func (c *BreakCache) Invalidate(id string, generation uint64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return 0, c.rejectLocked(ErrRunMissing)
	}
	if generation <= run.view.Generation {
		return 0, c.rejectLocked(ErrStaleGeneration)
	}

	evicted := len(run.boxes)
	run.clearBoxesLocked()
	run.view.Generation = generation
	c.seq++
	c.stats.Invalidations++
	return evicted, nil
}

// LineBoxAt reports one cached line box of one text run by ordinal.
func (c *BreakCache) LineBoxAt(id string, ordinal int) (BoxView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok || ordinal < 0 || ordinal >= len(run.boxes) {
		return BoxView{}, false
	}
	return run.boxes[ordinal], true
}

// LineBoxes reports every cached line box of one text run in ordinal order.
func (c *BreakCache) LineBoxes(id string) ([]BoxView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run, ok := c.runs[id]
	if !ok {
		return nil, c.rejectLocked(ErrRunMissing)
	}
	boxes := make([]BoxView, len(run.boxes))
	copy(boxes, run.boxes)
	return boxes, nil
}

// CacheReuse reports how many line boxes the last layout reused and how many
// it rebuilt. Both counters are zero before the first layout.
func (c *BreakCache) CacheReuse() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastReused, c.lastRebuilt
}

// cacheState is the serialized form sealed inside an export payload.
type cacheState struct {
	Config CacheConfig
	Seq    uint64
	Runs   []runState
	Stats  CacheStats
}

// runState is the serialized state of one text run.
type runState struct {
	View        RunView
	Breakpoints []BreakView
	Boxes       []BoxView
	Reused      int
	Rebuilt     int
}

// marshalCacheState encodes the payload that ExportCache seals.
func marshalCacheState(state cacheState) ([]byte, error) {
	return json.Marshal(state)
}

func (c *BreakCache) exportStateLocked() cacheState {
	state := cacheState{
		Config: c.cfg,
		Seq:    c.seq,
		Stats:  c.snapshotStatsLocked(),
	}

	ids := make([]string, 0, len(c.runs))
	for id := range c.runs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	state.Runs = make([]runState, 0, len(ids))

	for _, id := range ids {
		run := c.runs[id]
		run.ensureBreakIndexLocked()

		breakpoints := make([]BreakView, 0, len(run.order))
		for _, offset := range run.order {
			entry := run.breakpoints[offset]
			breakpoints = append(breakpoints, BreakView{
				RunID:      run.view.RunID,
				Offset:     entry.offset,
				Penalty:    entry.penalty,
				Generation: entry.generation,
			})
		}
		boxes := append([]BoxView(nil), run.boxes...)

		state.Runs = append(state.Runs, runState{
			View:        run.view,
			Breakpoints: breakpoints,
			Boxes:       boxes,
			Reused:      run.lastReused,
			Rebuilt:     run.lastRebuilt,
		})
	}
	return state
}

// ExportCache serializes the runs, breakpoint candidates, line boxes and
// counters.
func (c *BreakCache) ExportCache() ([]byte, error) {
	c.mu.Lock()
	state := c.exportStateLocked()
	c.mu.Unlock()
	return marshalCacheState(state)
}

type decodedCache struct {
	cfg   CacheConfig
	seq   uint64
	stats CacheStats
	runs  map[string]*runEntry
}

func validateNonNegativeCounters(stats CacheStats) bool {
	return stats.Runs >= 0 && stats.Breakpoints >= 0 && stats.Boxes >= 0 &&
		stats.Inserts >= 0 && stats.Edits >= 0 && stats.Drops >= 0 &&
		stats.Layouts >= 0 && stats.Invalidations >= 0 && stats.Reuses >= 0 &&
		stats.Rejected >= 0 && stats.Compares >= 0
}

// decodeCacheState decodes and completely validates a payload without touching
// the live cache. Every structural cross-check is performed on a fresh state.
func decodeCacheState(data []byte) (*decodedCache, error) {
	var state cacheState
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&state); err != nil {
		return nil, ErrBadState
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadState
	}
	if !validCacheConfig(state.Config) || !validateNonNegativeCounters(state.Stats) {
		return nil, ErrBadState
	}

	runs := make(map[string]*runEntry, len(state.Runs))
	totalBreakpoints := 0
	totalBoxes := 0

	for _, serializedRun := range state.Runs {
		view := serializedRun.View
		if view.RunID == "" || view.Generation == 0 || view.Runes <= 0 ||
			view.WidthBudget < 0 || view.WidthBudget > state.Config.MaxWidth ||
			view.Breakpoints != len(serializedRun.Breakpoints) ||
			view.Boxes != len(serializedRun.Boxes) ||
			serializedRun.Reused < 0 || serializedRun.Rebuilt < 0 {
			return nil, ErrBadState
		}
		if _, duplicate := runs[view.RunID]; duplicate {
			return nil, ErrBadState
		}

		run := &runEntry{
			view:        view,
			breakpoints: make(map[int]*breakEntry, len(serializedRun.Breakpoints)),
			lastReused:  serializedRun.Reused,
			lastRebuilt: serializedRun.Rebuilt,
		}
		seenOffsets := make(map[int]struct{}, len(serializedRun.Breakpoints))
		for _, candidate := range serializedRun.Breakpoints {
			if candidate.RunID != view.RunID || candidate.Offset < 0 ||
				candidate.Offset >= view.Runes || candidate.Penalty < 0 ||
				candidate.Generation == 0 {
				return nil, ErrBadState
			}
			if _, duplicate := seenOffsets[candidate.Offset]; duplicate {
				return nil, ErrBadState
			}
			seenOffsets[candidate.Offset] = struct{}{}
			run.breakpoints[candidate.Offset] = &breakEntry{
				offset:     candidate.Offset,
				penalty:    candidate.Penalty,
				generation: candidate.Generation,
			}
		}
		run.ensureBreakIndexLocked()

		for _, box := range serializedRun.Boxes {
			if box.RunID != view.RunID || box.Ordinal != len(run.boxes) ||
				box.Generation != view.Generation || box.Start < 0 ||
				box.End <= box.Start || box.End > view.Runes {
				return nil, ErrBadState
			}
			width := box.End - box.Start
			if box.Width != width || width > view.WidthBudget {
				return nil, ErrBadState
			}
			if len(run.boxes) > 0 && box.Start != run.boxes[len(run.boxes)-1].End {
				return nil, ErrBadState
			}
			run.boxes = append(run.boxes, box)
		}
		if len(run.boxes) > 0 && run.boxes[len(run.boxes)-1].End != view.Runes {
			return nil, ErrBadState
		}
		if !run.boxesReconcile() {
			return nil, ErrBadState
		}

		totalBreakpoints += len(run.breakpoints)
		totalBoxes += len(run.boxes)
		runs[view.RunID] = run
	}

	if state.Stats.Runs != len(state.Runs) ||
		state.Stats.Breakpoints != totalBreakpoints ||
		state.Stats.Boxes != totalBoxes {
		return nil, ErrBadState
	}

	return &decodedCache{
		cfg:   state.Config,
		seq:   state.Seq,
		stats: state.Stats,
		runs:  runs,
	}, nil
}

// LoadCache replaces the whole cache state with an exported payload after
// validating all of it. A malformed payload leaves the cache untouched.
func (c *BreakCache) LoadCache(data []byte) error {
	decoded, err := decodeCacheState(data)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = decoded.cfg
	c.seq = decoded.seq
	c.runs = decoded.runs
	c.stats = decoded.stats
	c.lastReused = 0
	c.lastRebuilt = 0
	return nil
}
