package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-game-audio-bus-ducking"
)

func testDuckLimits() impl.DuckLimits {
	return impl.DuckLimits{
		MaxTargets:        8,
		MaxLanes:          8,
		MaxDepthDB:        24,
		MaxHoldBlocks:     4,
		MaxReleaseBlocks:  4,
		MaxComparePerTick: 32,
	}
}

func registerTarget(t *testing.T, g *impl.DuckGraph, bus string) impl.TargetView {
	t.Helper()
	view, err := g.RegisterTarget(bus)
	if err != nil {
		t.Fatalf("RegisterTarget(%q) failed: %v", bus, err)
	}
	return view
}

func addDuckLane(t *testing.T, g *impl.DuckGraph, laneID, source, target string, depthDB, hold, release int) impl.LaneView {
	t.Helper()
	view, err := g.AddLane(laneID, source, target, depthDB, hold, release)
	if err != nil {
		t.Fatalf("AddLane(%q,%q,%q,%d,%d,%d) failed: %v", laneID, source, target, depthDB, hold, release, err)
	}
	return view
}

func armDuckLane(t *testing.T, g *impl.DuckGraph, laneID string) impl.LaneView {
	t.Helper()
	view, err := g.ArmLane(laneID)
	if err != nil {
		t.Fatalf("ArmLane(%q) failed: %v", laneID, err)
	}
	return view
}

func triggerSource(t *testing.T, g *impl.DuckGraph, source string, block int) int {
	t.Helper()
	triggered, err := g.Trigger(source, block)
	if err != nil {
		t.Fatalf("Trigger(%q,%d) failed: %v", source, block, err)
	}
	return triggered
}

func effectiveDuck(t *testing.T, g *impl.DuckGraph, target string) impl.DuckView {
	t.Helper()
	view, err := g.Effective(target)
	if err != nil {
		t.Fatalf("Effective(%q) failed: %v", target, err)
	}
	return view
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	want := impl.DuckLimits{
		MaxTargets:        10,
		MaxLanes:          12,
		MaxDepthDB:        30,
		MaxHoldBlocks:     6,
		MaxReleaseBlocks:  6,
		MaxComparePerTick: 48,
	}
	if err := g.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := g.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	invalid := want
	invalid.MaxLanes = 0
	if err := g.ApplyLimits(invalid); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("ApplyLimits with zero lanes = %v, want ErrInvalidLimits", err)
	}
	if got := g.Limits(); got != want {
		t.Fatalf("Limits() after a rejected update = %+v, want %+v", got, want)
	}
	if stats := g.Stats(); stats.Targets != 0 || stats.Lanes != 0 || stats.Triggers != 0 {
		t.Fatalf("Stats() = %+v, want an empty graph", stats)
	}
}

func TestRegisterTargetReportsEmptyDuck(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	view := registerTarget(t, g, "dialogue")
	if view.BusID != "dialogue" || view.Lanes != 0 || view.Armed != 0 || view.DuckDB != 0 {
		t.Fatalf("RegisterTarget = %+v, want an empty dialogue bus", view)
	}
	if view.UpdatedBlock != 0 || view.GraphEpoch != 1 {
		t.Fatalf("RegisterTarget = %+v, want block 0 epoch 1", view)
	}
	stored, ok := g.TargetInfo("dialogue")
	if !ok || stored != view {
		t.Fatalf("TargetInfo = %+v/%v, want the registered bus", stored, ok)
	}
	if stats := g.Stats(); stats.Targets != 1 || stats.Lanes != 0 {
		t.Fatalf("Stats() = %+v, want one target", stats)
	}
	if _, err := g.RegisterTarget("dialogue"); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate RegisterTarget = %v, want ErrTargetExists", err)
	}
	if _, err := g.RegisterTarget(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterTarget with an empty id = %v, want ErrInvalidArgument", err)
	}
}

func TestAddLaneReportsWindow(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	view := addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 3)
	if view.LaneID != "combat" || view.Source != "gun" || view.Target != "dialogue" {
		t.Fatalf("AddLane = %+v, want combat gun->dialogue", view)
	}
	if view.DepthDB != 18 || view.HoldBlocks != 2 || view.ReleaseBlocks != 3 {
		t.Fatalf("AddLane = %+v, want depth 18 hold 2 release 3", view)
	}
	if view.Armed || view.Phase != impl.PhaseIdle || view.Remaining != 0 {
		t.Fatalf("AddLane = %+v, want an idle unarmed lane", view)
	}
	stored, ok := g.LaneInfo("combat")
	if !ok || stored != view {
		t.Fatalf("LaneInfo = %+v/%v, want the registered lane", stored, ok)
	}
	if lanes := g.LanesFor("dialogue"); len(lanes) != 1 || lanes[0].LaneID != "combat" {
		t.Fatalf("LanesFor = %+v, want the combat lane", lanes)
	}
	target, _ := g.TargetInfo("dialogue")
	if target.Lanes != 1 {
		t.Fatalf("TargetInfo = %+v, want one lane", target)
	}
	if _, err := g.AddLane("combat", "gun", "dialogue", 0, 1, 1); !errors.Is(err, impl.ErrLaneExists) {
		t.Fatalf("duplicate AddLane = %v, want ErrLaneExists", err)
	}
	if stats := g.Stats(); stats.Lanes != 1 || stats.Added != 1 {
		t.Fatalf("Stats() = %+v, want one added lane", stats)
	}
}

func TestArmLaneAndTriggerAppliesDepth(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 3)
	armed := armDuckLane(t, g, "combat")
	if !armed.Armed || armed.Phase != impl.PhaseArmed {
		t.Fatalf("ArmLane = %+v, want an armed lane", armed)
	}
	if triggered := triggerSource(t, g, "gun", 10); triggered != 1 {
		t.Fatalf("Trigger = %d, want 1", triggered)
	}
	lane, _ := g.LaneInfo("combat")
	if lane.Phase != impl.PhaseHeld || lane.Remaining != 2 || !lane.Armed {
		t.Fatalf("LaneInfo = %+v, want a held lane with 2 blocks left", lane)
	}
	view := effectiveDuck(t, g, "dialogue")
	if view.DuckDB != 18 || view.Triggered != 1 || view.Block != 10 || view.Lanes != 1 {
		t.Fatalf("Effective = %+v, want 18 dB at block 10", view)
	}
	if triggered := triggerSource(t, g, "gun", 10); triggered != 0 {
		t.Fatalf("second Trigger in the same block = %d, want 0", triggered)
	}
	if view := effectiveDuck(t, g, "dialogue"); view.DuckDB != 18 {
		t.Fatalf("Effective after a repeated trigger = %+v, want 18 dB", view)
	}
	if stats := g.Stats(); stats.Triggers != 1 || stats.Arms != 1 {
		t.Fatalf("Stats() = %+v, want one arm and one trigger", stats)
	}
}

func TestTickBlockHoldsThenReleases(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 2)
	armDuckLane(t, g, "combat")
	triggerSource(t, g, "gun", 10)
	views, err := g.TickBlock(11)
	if err != nil {
		t.Fatalf("TickBlock(11) failed: %v", err)
	}
	if len(views) != 1 || views[0].DuckDB != 18 {
		t.Fatalf("TickBlock(11) = %+v, want one view at 18 dB", views)
	}
	lane, _ := g.LaneInfo("combat")
	if lane.Phase != impl.PhaseHeld || lane.Remaining != 1 {
		t.Fatalf("LaneInfo at block 11 = %+v, want held with 1 block left", lane)
	}
	if _, err := g.TickBlock(13); err != nil {
		t.Fatalf("TickBlock(13) failed: %v", err)
	}
	lane, _ = g.LaneInfo("combat")
	if lane.Phase != impl.PhaseReleasing || lane.Remaining != 1 {
		t.Fatalf("LaneInfo at block 13 = %+v, want releasing with 1 block left", lane)
	}
	if view := effectiveDuck(t, g, "dialogue"); view.DuckDB != 9 {
		t.Fatalf("Effective at block 13 = %+v, want 9 dB", view)
	}
	if _, err := g.TickBlock(14); err != nil {
		t.Fatalf("TickBlock(14) failed: %v", err)
	}
	lane, _ = g.LaneInfo("combat")
	if lane.Phase != impl.PhaseIdle || lane.Remaining != 0 {
		t.Fatalf("LaneInfo at block 14 = %+v, want an idle lane", lane)
	}
	if view := effectiveDuck(t, g, "dialogue"); view.DuckDB != 0 {
		t.Fatalf("Effective at block 14 = %+v, want no duck", view)
	}
}

func TestMultipleLanesTakeMaxDepth(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "rifle")
	registerTarget(t, g, "cannon")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "rifle-duck", "rifle", "dialogue", 12, 2, 2)
	addDuckLane(t, g, "cannon-duck", "cannon", "dialogue", 20, 2, 2)
	armDuckLane(t, g, "rifle-duck")
	armDuckLane(t, g, "cannon-duck")
	triggerSource(t, g, "rifle", 10)
	if view := effectiveDuck(t, g, "dialogue"); view.DuckDB != 12 {
		t.Fatalf("Effective after the rifle = %+v, want 12 dB", view)
	}
	triggerSource(t, g, "cannon", 11)
	view := effectiveDuck(t, g, "dialogue")
	if view.DuckDB != 20 || view.Lanes != 2 {
		t.Fatalf("Effective after the cannon = %+v, want 20 dB across two lanes", view)
	}
}

func TestTargetCapacityQuota(t *testing.T) {
	limits := testDuckLimits()
	limits.MaxTargets = 2
	g := impl.NewDuckGraph(limits)
	registerTarget(t, g, "a")
	registerTarget(t, g, "b")
	if _, err := g.RegisterTarget("a"); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate RegisterTarget = %v, want ErrTargetExists", err)
	}
	if _, err := g.RegisterTarget("c"); !errors.Is(err, impl.ErrTargetCapacity) {
		t.Fatalf("RegisterTarget over capacity = %v, want ErrTargetCapacity", err)
	}
	targets := g.ListTargets()
	if len(targets) != 2 || targets[0].BusID != "a" || targets[1].BusID != "b" {
		t.Fatalf("ListTargets() = %+v, want a then b", targets)
	}
	if stats := g.Stats(); stats.Targets != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two targets and two rejections", stats)
	}
}

func TestLaneCapacityQuota(t *testing.T) {
	limits := testDuckLimits()
	limits.MaxLanes = 2
	g := impl.NewDuckGraph(limits)
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "one", "gun", "dialogue", 6, 1, 1)
	addDuckLane(t, g, "two", "gun", "dialogue", 12, 1, 1)
	if _, err := g.AddLane("three", "gun", "dialogue", 18, 1, 1); !errors.Is(err, impl.ErrLaneCapacity) {
		t.Fatalf("AddLane over capacity = %v, want ErrLaneCapacity", err)
	}
	if stats := g.Stats(); stats.Lanes != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two lanes and one rejection", stats)
	}
	target, _ := g.TargetInfo("dialogue")
	if target.Lanes != 2 {
		t.Fatalf("TargetInfo = %+v, want two lanes", target)
	}
}

func TestAddLaneRejectsCycleAndBadDepth(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "a")
	registerTarget(t, g, "b")
	if _, err := g.AddLane("self", "a", "a", 6, 1, 1); !errors.Is(err, impl.ErrTriggerCycle) {
		t.Fatalf("self lane = %v, want ErrTriggerCycle", err)
	}
	addDuckLane(t, g, "ab", "a", "b", 6, 1, 1)
	if _, err := g.AddLane("ba", "b", "a", 6, 1, 1); !errors.Is(err, impl.ErrTriggerCycle) {
		t.Fatalf("back edge = %v, want ErrTriggerCycle", err)
	}
	if _, err := g.AddLane("low", "a", "b", 0, 1, 1); !errors.Is(err, impl.ErrDepthInvalid) {
		t.Fatalf("zero depth = %v, want ErrDepthInvalid", err)
	}
	if _, err := g.AddLane("deep", "a", "b", testDuckLimits().MaxDepthDB+1, 1, 1); !errors.Is(err, impl.ErrDepthInvalid) {
		t.Fatalf("depth over the ceiling = %v, want ErrDepthInvalid", err)
	}
	if _, err := g.AddLane("hold", "a", "b", 6, testDuckLimits().MaxHoldBlocks+1, 1); !errors.Is(err, impl.ErrWindowInvalid) {
		t.Fatalf("hold over the ceiling = %v, want ErrWindowInvalid", err)
	}
	if _, err := g.AddLane("release", "a", "b", 6, 1, -1); !errors.Is(err, impl.ErrWindowInvalid) {
		t.Fatalf("negative release = %v, want ErrWindowInvalid", err)
	}
	if stats := g.Stats(); stats.Lanes != 1 {
		t.Fatalf("Stats() = %+v, want only the ab lane", stats)
	}
}
