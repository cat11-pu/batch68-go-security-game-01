package task

import "strings"

// laneState is the mutable internal record behind one public LaneView.
type laneState struct {
	view LaneView
	duck int
}

func validDuckLimits(limits DuckLimits) bool {
	return limits.MaxTargets > 0 &&
		limits.MaxLanes > 0 &&
		limits.MaxDepthDB > 0 &&
		limits.MaxHoldBlocks >= 0 &&
		limits.MaxReleaseBlocks >= 0 &&
		limits.MaxComparePerTick > 0
}

func blankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

// laneDuckAt returns the integer attenuation represented by the stored phase.
// Release attenuation is proportional to the blocks still remaining.
func laneDuckAt(view LaneView) int {
	switch view.Phase {
	case PhaseHeld:
		return view.DepthDB
	case PhaseReleasing:
		if view.ReleaseBlocks <= 0 {
			return 0
		}
		return view.DepthDB * view.Remaining / view.ReleaseBlocks
	default:
		return 0
	}
}

func syncTargetViewLocked(g *DuckGraph, row *targetRow, block int) {
	row.view.Lanes = len(row.incoming)
	row.view.Armed = row.armed
	row.view.DuckDB = row.duck
	row.view.GraphEpoch = g.epoch
	if block >= 0 {
		row.view.UpdatedBlock = block
	}
}

func duckViewLocked(g *DuckGraph, target string) DuckView {
	row := g.targets[target]
	return DuckView{
		Target:     target,
		DuckDB:     row.duck,
		Lanes:      len(row.incoming),
		Triggered:  row.active,
		Block:      g.block,
		GraphEpoch: g.epoch,
	}
}

func removeStringID(values []string, id string) []string {
	for index, value := range values {
		if value == id {
			return append(values[:index], values[index+1:]...)
		}
	}
	return values
}

func nextMaxContribution(counts map[int]int, current int) int {
	for depth := current; depth >= 0; depth-- {
		if counts[depth] > 0 {
			return depth
		}
	}
	return 0
}

func (row *targetRow) addContribution(value int) {
	row.active++
	if row.active == 1 {
		row.duck = value
		return
	}
	if row.contributions == nil {
		row.contributions = make(map[int]int)
		row.contributions[row.duck]++
	}
	row.contributions[value]++
	if value > row.duck {
		row.duck = value
	}
}

func (row *targetRow) replaceContribution(oldValue, newValue int) {
	if row.active <= 1 {
		row.duck = newValue
		if row.contributions != nil {
			row.removeContributionCount(oldValue)
			row.contributions[newValue]++
		}
		return
	}
	row.removeContributionCount(oldValue)
	if row.contributions == nil {
		row.contributions = make(map[int]int)
	}
	row.contributions[newValue]++
	if newValue > row.duck {
		row.duck = newValue
	}
	if oldValue == row.duck {
		if _, exists := row.contributions[oldValue]; !exists {
			row.duck = nextMaxContribution(row.contributions, oldValue)
		}
	}
}

func (row *targetRow) removeContribution(value int) {
	if row.active > 0 {
		row.active--
	}
	if row.active == 0 {
		row.duck = 0
		row.contributions = nil
		return
	}
	row.removeContributionCount(value)
	if row.active == 1 {
		row.duck = nextMaxContribution(row.contributions, row.duck)
		row.contributions = nil
		return
	}
	if value == row.duck {
		if _, exists := row.contributions[value]; !exists {
			row.duck = nextMaxContribution(row.contributions, value)
		}
	}
}

func (row *targetRow) removeContributionCount(value int) {
	if row.contributions == nil {
		return
	}
	if count := row.contributions[value]; count <= 1 {
		delete(row.contributions, value)
	} else {
		row.contributions[value] = count - 1
	}
}

// reachesBusLocked reports whether following registered sidechain edges from
// source reaches destination. The caller holds the graph mutex.
func (g *DuckGraph) reachesBusLocked(source, destination string) bool {
	if source == destination {
		return true
	}

	visited := map[string]struct{}{source: {}}
	stack := []string{source}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		row := g.targets[current]
		if row == nil {
			continue
		}
		for _, laneID := range row.outgoing {
			lane := g.lanes[laneID]
			if lane == nil {
				continue
			}
			next := lane.view.Target
			if next == destination {
				return true
			}
			if _, seen := visited[next]; !seen {
				visited[next] = struct{}{}
				stack = append(stack, next)
			}
		}
	}
	return false
}

// advanceLaneOneTick moves one lane through exactly one block step. The
// handoff from hold to release consumes the first release step in the same
// tick, matching the public block accounting.
func advanceLaneOneTick(lane *laneState) bool {
	view := &lane.view
	becameIdle := false

	switch view.Phase {
	case PhaseHeld:
		if view.Remaining > 0 {
			view.Remaining--
		}
		if view.Remaining != 0 {
			break
		}
		if view.ReleaseBlocks <= 0 {
			view.Phase = PhaseIdle
			view.Remaining = 0
			becameIdle = true
			break
		}
		view.Phase = PhaseReleasing
		view.Remaining = view.ReleaseBlocks
		if view.Remaining > 0 {
			view.Remaining--
		}
		if view.Remaining == 0 {
			view.Phase = PhaseIdle
			view.Remaining = 0
			becameIdle = true
		}

	case PhaseReleasing:
		if view.Remaining > 0 {
			view.Remaining--
		}
		if view.Remaining == 0 {
			view.Phase = PhaseIdle
			view.Remaining = 0
			becameIdle = true
		}
	}

	lane.duck = laneDuckAt(*view)
	return becameIdle
}

func activateLaneLocked(g *DuckGraph, lane *laneState) {
	view := &lane.view
	oldDuck := lane.duck
	wasActive := view.Phase == PhaseHeld || view.Phase == PhaseReleasing

	view.Armed = true
	view.Phase = PhaseHeld
	view.Remaining = view.HoldBlocks
	lane.duck = view.DepthDB

	row := g.targets[view.Target]
	if wasActive {
		row.replaceContribution(oldDuck, lane.duck)
	} else {
		row.addContribution(lane.duck)
		g.active[view.LaneID] = struct{}{}
	}
}
