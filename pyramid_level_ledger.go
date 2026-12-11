package task

import "sort"

// OpenLevel opens one depth pyramid level with a ray capacity and a per-level
// march step budget at the current pyramid generation.
func (w *SSRPyramidWalker) OpenLevel(level, capacity, stepsBudget int, generation uint64) (LevelView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if level < 0 || capacity <= 0 || stepsBudget <= 0 {
		return LevelView{}, w.rejectLocked(ErrInvalidArgument)
	}
	if generation != w.generation {
		return LevelView{}, w.rejectLocked(ErrStalePyramid)
	}
	if _, ok := w.levels[level]; ok {
		return LevelView{}, w.rejectLocked(ErrLevelExists)
	}
	if level >= w.budget.MaxLevels || len(w.levels) >= w.budget.MaxLevels {
		return LevelView{}, w.rejectLocked(ErrLevelCap)
	}
	if capacity > w.budget.MaxRays {
		return LevelView{}, w.rejectLocked(ErrLevelCapacity)
	}

	view := LevelView{
		Level:       level,
		Generation:  generation,
		Capacity:    capacity,
		StepsBudget: stepsBudget,
		Open:        true,
	}
	w.levels[level] = &levelEntry{view: view, rays: make(map[string]struct{}, capacity)}
	w.stats.Opened++
	return view, nil
}

// CloseLevel closes one empty pyramid level.
func (w *SSRPyramidWalker) CloseLevel(level int, generation uint64) (LevelView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if generation != w.generation {
		return LevelView{}, w.rejectLocked(ErrStalePyramid)
	}
	entry, ok := w.levels[level]
	if !ok {
		return LevelView{}, w.rejectLocked(ErrLevelMissing)
	}
	if len(entry.rays) != 0 {
		return LevelView{}, w.rejectLocked(ErrLevelNotEmpty)
	}
	view := entry.view
	view.Open = false
	delete(w.levels, level)
	w.stats.Closed++
	return view, nil
}

// LevelInfo returns the public view of one pyramid level.
func (w *SSRPyramidWalker) LevelInfo(level int) (LevelView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.levels[level]
	if !ok {
		return LevelView{}, false
	}
	return entry.view, true
}

// ListLevels returns every open pyramid level in level order.
func (w *SSRPyramidWalker) ListLevels() []LevelView {
	w.mu.Lock()
	defer w.mu.Unlock()
	levels := make([]LevelView, 0, len(w.levels))
	for _, entry := range w.levels {
		levels = append(levels, entry.view)
	}
	sort.Slice(levels, func(i, j int) bool { return levels[i].Level < levels[j].Level })
	return levels
}

// RebuildPyramid advances the pyramid generation. Open levels are relabelled to
// the new generation with their step and hit counters cleared; rays spawned
// under older generations stay visible but accept no more writes.
func (w *SSRPyramidWalker) RebuildPyramid(generation uint64) (PyramidView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if generation <= w.generation {
		return PyramidView{}, w.rejectLocked(ErrInvalidArgument)
	}
	for _, level := range w.levels {
		level.view.Generation = generation
		level.view.StepsUsed = 0
		level.view.Hits = 0
	}
	w.generation = generation
	w.stats.Rebuilds++
	return PyramidView{
		Generation: generation,
		Levels:     len(w.levels),
		Rays:       len(w.rays),
	}, nil
}

// CurrentPyramid reports the pyramid generation.
func (w *SSRPyramidWalker) CurrentPyramid() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

// RaysOnLevel returns every ray assigned to one pyramid level in identifier
// order.
func (w *SSRPyramidWalker) RaysOnLevel(level int) ([]RayView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.levels[level]
	if !ok {
		return nil, w.rejectLocked(ErrLevelMissing)
	}
	rays := make([]RayView, 0, len(entry.rays))
	for id := range entry.rays {
		ray, ok := w.rays[id]
		if ok {
			rays = append(rays, ray.view)
		}
	}
	sort.Slice(rays, func(i, j int) bool { return rays[i].RayID < rays[j].RayID })
	return rays, nil
}

// LevelUsed reports how many march steps one pyramid level has consumed.
func (w *SSRPyramidWalker) LevelUsed(level int) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.levels[level]
	if !ok {
		return 0, false
	}
	return entry.view.StepsUsed, true
}
