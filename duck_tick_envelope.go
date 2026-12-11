package task

// Trigger fires every armed lane whose source is the given bus in one block.
// A source counts at most once per block, so repeating the trigger in the same
// block does not deepen the duck.
func (g *DuckGraph) Trigger(source string, block int) (int, error) {
	return 0, errNotImplemented
}

// TickBlock advances every active lane to the given block. Hold windows keep
// full attenuation and release windows lower it block by block.
func (g *DuckGraph) TickBlock(block int) ([]DuckView, error) {
	return nil, errNotImplemented
}

// Effective reports the attenuation one target bus receives right now.
func (g *DuckGraph) Effective(target string) (DuckView, error) {
	return DuckView{}, errNotImplemented
}

// ClearTriggers returns every active lane to idle and reports how many lanes
// were cleared.
func (g *DuckGraph) ClearTriggers() (int, error) {
	return 0, errNotImplemented
}

// SetGraphEpoch advances the graph epoch, clears every active duck and reports
// how many lanes were cleared.
func (g *DuckGraph) SetGraphEpoch(epoch uint64) (int, error) {
	return 0, errNotImplemented
}

// Stats reports the counters of the duck graph.
func (g *DuckGraph) Stats() DuckStats {
	return DuckStats{}
}

// SealGraph serializes the targets, lanes, phases, hold remainders, graph epoch
// and counters as an opaque byte string.
func (g *DuckGraph) SealGraph() ([]byte, error) {
	return nil, errNotImplemented
}

// OpenGraph replaces the whole graph with a sealed payload after validating it.
// A malformed payload leaves the graph untouched.
func (g *DuckGraph) OpenGraph(data []byte) error {
	return errNotImplemented
}

// Reset returns the graph to an empty state with the current bounds.
func (g *DuckGraph) Reset() error {
	return errNotImplemented
}
