package task

// OpenLevel opens one depth pyramid level with a ray capacity and a per-level
// march step budget at the current pyramid generation.
func (w *SSRPyramidWalker) OpenLevel(level, capacity, stepsBudget int, generation uint64) (LevelView, error) {
	return LevelView{}, errNotImplemented
}

// CloseLevel closes one empty pyramid level.
func (w *SSRPyramidWalker) CloseLevel(level int, generation uint64) (LevelView, error) {
	return LevelView{}, errNotImplemented
}

// LevelInfo returns the public view of one pyramid level.
func (w *SSRPyramidWalker) LevelInfo(level int) (LevelView, bool) {
	return LevelView{}, false
}

// ListLevels returns every open pyramid level in level order.
func (w *SSRPyramidWalker) ListLevels() []LevelView {
	return nil
}

// RebuildPyramid advances the pyramid generation. Open levels are relabelled to
// the new generation with their step and hit counters cleared; rays spawned
// under older generations stay visible but accept no more writes.
func (w *SSRPyramidWalker) RebuildPyramid(generation uint64) (PyramidView, error) {
	return PyramidView{}, errNotImplemented
}

// CurrentPyramid reports the pyramid generation.
func (w *SSRPyramidWalker) CurrentPyramid() uint64 {
	return w.generation
}

// RaysOnLevel returns every ray assigned to one pyramid level in identifier
// order.
func (w *SSRPyramidWalker) RaysOnLevel(level int) ([]RayView, error) {
	return nil, errNotImplemented
}

// LevelUsed reports how many march steps one pyramid level has consumed.
func (w *SSRPyramidWalker) LevelUsed(level int) (int, bool) {
	return 0, false
}
