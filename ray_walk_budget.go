package task

import "sort"

// RetireRay drops one reflection ray. A ray from an older pyramid generation
// may still be retired so its level capacity is released.
func (w *SSRPyramidWalker) RetireRay(id string, generation uint64) (RayView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	ray, ok := w.rays[id]
	if !ok {
		return RayView{}, w.rejectLocked(ErrRayMissing)
	}
	if level, ok := w.levels[ray.view.Level]; ok {
		delete(level.rays, id)
		level.view.Rays--
	}
	delete(w.rays, id)
	w.stats.Retired++
	if ray.view.Generation == w.generation {
		w.stats.Rays--
	}
	return ray.view, nil
}

// RayInfo returns the public view of one reflection ray.
func (w *SSRPyramidWalker) RayInfo(id string) (RayView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ray, ok := w.rays[id]
	if !ok {
		return RayView{}, false
	}
	return ray.view, true
}

// ListRays returns every spawned ray in identifier order.
func (w *SSRPyramidWalker) ListRays() []RayView {
	w.mu.Lock()
	defer w.mu.Unlock()
	rays := make([]RayView, 0, len(w.rays))
	for _, ray := range w.rays {
		rays = append(rays, ray.view)
	}
	sort.Slice(rays, func(i, j int) bool { return rays[i].RayID < rays[j].RayID })
	return rays
}

// PromoteRay moves one unresolved ray to another pyramid level.
func (w *SSRPyramidWalker) PromoteRay(id string, level int, generation uint64) (RayView, error) {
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
	if ray.view.Resolved {
		return RayView{}, w.rejectLocked(ErrRayResolved)
	}
	if level == ray.view.Level {
		return RayView{}, w.rejectLocked(ErrInvalidArgument)
	}
	target, ok := w.levels[level]
	if !ok {
		return RayView{}, w.rejectLocked(ErrLevelMissing)
	}
	if target.view.Generation != w.generation {
		return RayView{}, w.rejectLocked(ErrStalePyramid)
	}
	if len(target.rays) >= target.view.Capacity {
		return RayView{}, w.rejectLocked(ErrLevelCapacity)
	}
	source, ok := w.levels[ray.view.Level]
	if !ok {
		return RayView{}, w.rejectLocked(ErrLevelMissing)
	}

	delete(source.rays, id)
	target.rays[id] = struct{}{}
	source.view.Rays--
	target.view.Rays++
	if ray.view.Hit {
		source.view.Hits--
		target.view.Hits++
	}
	ray.view.Level = level
	w.stats.Promotes++
	return ray.view, nil
}

// StepsUsed reports the march steps consumed across every level.
func (w *SSRPyramidWalker) StepsUsed() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stepsUsedLocked()
}

// HitsUsed reports the reflection hits recorded across every level.
func (w *SSRPyramidWalker) HitsUsed() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hitsUsedLocked()
}

func (w *SSRPyramidWalker) stepsUsedLocked() int {
	total := 0
	for _, level := range w.levels {
		total += level.view.StepsUsed
	}
	return total
}
