package task

import "sort"

// AddLane registers one sidechain lane from a source bus to a target bus. The
// lane starts idle and unarmed, and the source-to-target graph must stay
// acyclic.
func (g *DuckGraph) AddLane(laneID, source, target string, depthDB, holdBlocks, releaseBlocks int) (LaneView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(laneID) || blankIdentifier(source) || blankIdentifier(target) {
		g.stats.Rejected++
		return LaneView{}, ErrInvalidArgument
	}
	if _, exists := g.lanes[laneID]; exists {
		g.stats.Rejected++
		return LaneView{}, ErrLaneExists
	}
	if depthDB <= 0 || depthDB > g.limits.MaxDepthDB {
		g.stats.Rejected++
		return LaneView{}, ErrDepthInvalid
	}
	if holdBlocks < 0 || holdBlocks > g.limits.MaxHoldBlocks ||
		releaseBlocks < 0 || releaseBlocks > g.limits.MaxReleaseBlocks {
		g.stats.Rejected++
		return LaneView{}, ErrWindowInvalid
	}

	sourceRow, sourceExists := g.targets[source]
	targetRow, targetExists := g.targets[target]
	if !sourceExists || !targetExists {
		g.stats.Rejected++
		return LaneView{}, ErrTargetMissing
	}
	if source == target || g.reachesBusLocked(target, source) {
		g.stats.Rejected++
		return LaneView{}, ErrTriggerCycle
	}
	if len(g.lanes) >= g.limits.MaxLanes {
		g.stats.Rejected++
		return LaneView{}, ErrLaneCapacity
	}

	lane := &laneState{
		view: LaneView{
			LaneID:        laneID,
			Source:        source,
			Target:        target,
			DepthDB:       depthDB,
			HoldBlocks:    holdBlocks,
			ReleaseBlocks: releaseBlocks,
			Armed:         false,
			Phase:         PhaseIdle,
			Remaining:     0,
		},
	}
	g.lanes[laneID] = lane
	targetRow.incoming = append(targetRow.incoming, laneID)
	sourceRow.outgoing = append(sourceRow.outgoing, laneID)
	syncTargetViewLocked(g, targetRow, -1)

	g.stats.Added++
	return lane.view, nil
}

// RemoveLane drops one duck lane and its membership on the target bus.
func (g *DuckGraph) RemoveLane(laneID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	lane, exists := g.lanes[laneID]
	if !exists {
		g.stats.Rejected++
		return ErrLaneMissing
	}

	view := &lane.view
	targetRow := g.targets[view.Target]
	sourceRow := g.targets[view.Source]

	if view.Phase == PhaseHeld || view.Phase == PhaseReleasing {
		if targetRow != nil {
			targetRow.removeContribution(lane.duck)
		}
		delete(g.active, laneID)
	}
	if view.Armed && targetRow != nil {
		targetRow.armed--
	}

	if targetRow != nil {
		targetRow.incoming = removeStringID(targetRow.incoming, laneID)
		syncTargetViewLocked(g, targetRow, -1)
	}
	if sourceRow != nil {
		sourceRow.outgoing = removeStringID(sourceRow.outgoing, laneID)
	}

	delete(g.lanes, laneID)
	return nil
}

// LaneInfo reports the public view of one duck lane.
func (g *DuckGraph) LaneInfo(laneID string) (LaneView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	lane, exists := g.lanes[laneID]
	if !exists {
		return LaneView{}, false
	}
	return lane.view, true
}

// LanesFor reports every lane that attenuates one target bus in identifier
// order.
func (g *DuckGraph) LanesFor(target string) []LaneView {
	g.mu.Lock()
	defer g.mu.Unlock()

	row, exists := g.targets[target]
	if !exists {
		return []LaneView{}
	}

	views := make([]LaneView, 0, len(row.incoming))
	for _, laneID := range row.incoming {
		if lane, ok := g.lanes[laneID]; ok {
			views = append(views, lane.view)
		}
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].LaneID < views[j].LaneID
	})
	return views
}

// ArmLane makes one lane eligible for the next trigger of its source.
func (g *DuckGraph) ArmLane(laneID string) (LaneView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	lane, exists := g.lanes[laneID]
	if !exists {
		g.stats.Rejected++
		return LaneView{}, ErrLaneMissing
	}

	view := &lane.view
	if !view.Armed {
		view.Armed = true
		if row := g.targets[view.Target]; row != nil {
			row.armed++
			syncTargetViewLocked(g, row, -1)
		}
	}
	if view.Phase == PhaseIdle || view.Phase == PhaseArmed {
		view.Phase = PhaseArmed
	}

	g.stats.Arms++
	return *view, nil
}

// DisarmLane makes one lane ineligible for trigger and clears its phase.
func (g *DuckGraph) DisarmLane(laneID string) (LaneView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	lane, exists := g.lanes[laneID]
	if !exists {
		g.stats.Rejected++
		return LaneView{}, ErrLaneMissing
	}

	view := &lane.view
	row := g.targets[view.Target]
	if view.Armed && row != nil {
		row.armed--
	}
	if view.Phase == PhaseHeld || view.Phase == PhaseReleasing {
		if row != nil {
			row.removeContribution(lane.duck)
		}
		delete(g.active, laneID)
	}

	view.Armed = false
	view.Phase = PhaseIdle
	view.Remaining = 0
	lane.duck = 0
	if row != nil {
		syncTargetViewLocked(g, row, -1)
	}

	g.stats.Disarms++
	return *view, nil
}
