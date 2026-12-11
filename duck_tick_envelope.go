package task

import "sort"

// Trigger fires every armed lane whose source is the given bus in one block.
// A source counts at most once per block, so repeating the trigger in the same
// block does not deepen the duck.
func (g *DuckGraph) Trigger(source string, block int) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.targets[source]; !exists {
		g.stats.Rejected++
		return 0, ErrTargetMissing
	}
	if block < g.block {
		g.stats.Rejected++
		return 0, ErrBlockRewind
	}
	g.block = block

	if previousBlock, seen := g.sourceBlocks[source]; seen && previousBlock == block {
		return 0, nil
	}
	g.sourceBlocks[source] = block

	sourceRow := g.targets[source]
	triggered := 0
	affected := make(map[string]struct{})
	for _, laneID := range sourceRow.outgoing {
		lane := g.lanes[laneID]
		if lane == nil {
			continue
		}
		g.stats.Compares++
		if !lane.view.Armed {
			continue
		}
		activateLaneLocked(g, lane)
		triggered++
		affected[lane.view.Target] = struct{}{}
	}

	for target := range affected {
		if row := g.targets[target]; row != nil {
			syncTargetViewLocked(g, row, block)
		}
	}

	g.stats.Triggers += int64(triggered)
	return triggered, nil
}

// TickBlock advances every active lane to the given block. Hold windows keep
// full attenuation and release windows lower it block by block.
func (g *DuckGraph) TickBlock(block int) ([]DuckView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if block < g.block {
		g.stats.Rejected++
		return nil, ErrBlockRewind
	}
	g.block = block
	g.stats.Ticks++

	affected := make(map[string]struct{})
	expired := make([]string, 0)
	for laneID := range g.active {
		lane := g.lanes[laneID]
		if lane == nil {
			delete(g.active, laneID)
			continue
		}

		g.stats.Compares++
		oldDuck := lane.duck
		becameIdle := advanceLaneOneTick(lane)
		row := g.targets[lane.view.Target]
		if row == nil {
			expired = append(expired, laneID)
			continue
		}
		if becameIdle {
			row.removeContribution(oldDuck)
			expired = append(expired, laneID)
		} else {
			row.replaceContribution(oldDuck, lane.duck)
		}
		affected[lane.view.Target] = struct{}{}
	}
	for _, laneID := range expired {
		delete(g.active, laneID)
	}

	views := make([]DuckView, 0, len(affected))
	for target := range affected {
		row := g.targets[target]
		if row == nil {
			continue
		}
		syncTargetViewLocked(g, row, block)
		views = append(views, duckViewLocked(g, target))
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].Target < views[j].Target
	})
	return views, nil
}

// Effective reports the attenuation one target bus receives right now.
func (g *DuckGraph) Effective(target string) (DuckView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	row, exists := g.targets[target]
	if !exists {
		g.stats.Rejected++
		return DuckView{}, ErrTargetMissing
	}
	syncTargetViewLocked(g, row, -1)
	return duckViewLocked(g, target), nil
}

// ClearTriggers returns every active lane to idle and reports how many lanes
// were cleared. Armed lanes remain armed for the next block.
func (g *DuckGraph) ClearTriggers() (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	cleared := 0
	for laneID := range g.active {
		lane := g.lanes[laneID]
		if lane == nil {
			continue
		}
		if row := g.targets[lane.view.Target]; row != nil {
			row.removeContribution(lane.duck)
		}
		lane.view.Phase = PhaseIdle
		lane.view.Remaining = 0
		lane.view.Armed = true
		lane.duck = 0
		cleared++
	}
	g.active = make(map[string]struct{})
	g.stats.Cleared += int64(cleared)
	return cleared, nil
}

// SetGraphEpoch advances the graph epoch, clears every active duck and reports
// how many active lanes were cleared. All lanes are disarmed until explicitly
// armed again.
func (g *DuckGraph) SetGraphEpoch(epoch uint64) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if epoch <= g.epoch {
		g.stats.Rejected++
		return 0, ErrEpochStale
	}
	g.epoch = epoch

	cleared := 0
	for _, lane := range g.lanes {
		if lane.view.Phase == PhaseHeld || lane.view.Phase == PhaseReleasing {
			if row := g.targets[lane.view.Target]; row != nil {
				row.removeContribution(lane.duck)
			}
			cleared++
		}
		lane.view.Phase = PhaseIdle
		lane.view.Remaining = 0
		lane.view.Armed = false
		lane.duck = 0
	}

	g.active = make(map[string]struct{})
	g.sourceBlocks = make(map[string]int)
	for _, row := range g.targets {
		row.armed = 0
		row.active = 0
		row.duck = 0
		row.contributions = nil
		syncTargetViewLocked(g, row, -1)
	}

	g.stats.Epochs++
	g.stats.Cleared += int64(cleared)
	return cleared, nil
}

// Stats reports the counters and current gauges of the duck graph.
func (g *DuckGraph) Stats() DuckStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsSnapshotLocked()
}

func (g *DuckGraph) statsSnapshotLocked() DuckStats {
	stats := g.stats
	stats.Targets = len(g.targets)
	stats.Lanes = len(g.lanes)
	stats.Active = len(g.active)
	stats.Ducking = 0
	for _, row := range g.targets {
		if row.duck > 0 {
			stats.Ducking++
		}
	}
	return stats
}

// Reset returns the graph to an empty state with the current bounds.
func (g *DuckGraph) Reset() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.epoch = 1
	g.block = 0
	g.targets = make(map[string]*targetRow)
	g.lanes = make(map[string]*laneState)
	g.active = make(map[string]struct{})
	g.sourceBlocks = make(map[string]int)
	g.stats = DuckStats{}
	return nil
}
