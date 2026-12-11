package task

import "encoding/json"

// LayOut produces or reuses the line boxes of one text run for the given cache
// generation. Boxes are reused only while the wrapped width and the generation
// still match; layout must inspect at most MaxComparePerLayout candidates.
func (c *BreakCache) LayOut(id string, generation uint64) (LayoutView, error) {
	return LayoutView{}, errNotImplemented
}

// Invalidate advances the cache generation of one text run and drops its line
// boxes, returning how many boxes were evicted. A generation that does not
// move forward is rejected.
func (c *BreakCache) Invalidate(id string, generation uint64) (int, error) {
	return 0, errNotImplemented
}

// LineBoxAt reports one cached line box of one text run by ordinal.
func (c *BreakCache) LineBoxAt(id string, ordinal int) (BoxView, bool) {
	return BoxView{}, false
}

// LineBoxes reports every cached line box of one text run in ordinal order.
func (c *BreakCache) LineBoxes(id string) ([]BoxView, error) {
	return nil, errNotImplemented
}

// CacheReuse reports how many line boxes the last layout reused and how many
// it rebuilt. Both counters are zero before the first layout.
func (c *BreakCache) CacheReuse() (int, int) {
	return 0, 0
}

// ExportCache serializes the runs, breakpoint candidates, line boxes and
// counters.
func (c *BreakCache) ExportCache() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadCache replaces the whole cache state with an exported payload after
// validating all of it. A malformed payload leaves the cache untouched.
func (c *BreakCache) LoadCache(data []byte) error {
	return errNotImplemented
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
