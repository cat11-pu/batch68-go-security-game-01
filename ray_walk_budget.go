package task

// RetireRay drops one reflection ray. A ray from an older pyramid generation
// may still be retired so its level capacity is released.
func (w *SSRPyramidWalker) RetireRay(id string, generation uint64) (RayView, error) {
	return RayView{}, errNotImplemented
}

// RayInfo returns the public view of one reflection ray.
func (w *SSRPyramidWalker) RayInfo(id string) (RayView, bool) {
	return RayView{}, false
}

// ListRays returns every spawned ray in identifier order.
func (w *SSRPyramidWalker) ListRays() []RayView {
	return nil
}

// PromoteRay moves one unresolved ray to another pyramid level.
func (w *SSRPyramidWalker) PromoteRay(id string, level int, generation uint64) (RayView, error) {
	return RayView{}, errNotImplemented
}

// StepsUsed reports the march steps consumed across every level.
func (w *SSRPyramidWalker) StepsUsed() int {
	return 0
}

// HitsUsed reports the reflection hits recorded across every level.
func (w *SSRPyramidWalker) HitsUsed() int {
	return 0
}
