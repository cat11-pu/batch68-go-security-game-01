package task

// AddLane registers one sidechain lane from a source bus to a target bus. The
// lane starts idle and unarmed, and the source-to-target graph must stay
// acyclic.
func (g *DuckGraph) AddLane(laneID, source, target string, depthDB, holdBlocks, releaseBlocks int) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// RemoveLane drops one duck lane and its membership on the target bus.
func (g *DuckGraph) RemoveLane(laneID string) error {
	return errNotImplemented
}

// LaneInfo reports the public view of one duck lane.
func (g *DuckGraph) LaneInfo(laneID string) (LaneView, bool) {
	return LaneView{}, false
}

// LanesFor reports every lane that attenuates one target bus in identifier
// order.
func (g *DuckGraph) LanesFor(target string) []LaneView {
	return nil
}

// ArmLane makes one lane eligible for the next trigger of its source.
func (g *DuckGraph) ArmLane(laneID string) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// DisarmLane makes one lane ineligible for trigger and clears its phase.
func (g *DuckGraph) DisarmLane(laneID string) (LaneView, error) {
	return LaneView{}, errNotImplemented
}
