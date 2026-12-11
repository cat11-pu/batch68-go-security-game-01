package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-audio-bus-ducking"
)

func TestTriggerRejectsUnknownSourceAndRewind(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	if _, err := g.Trigger("ghost", 5); !errors.Is(err, impl.ErrTargetMissing) {
		t.Fatalf("Trigger on an unknown source = %v, want ErrTargetMissing", err)
	}
	if triggered := triggerSource(t, g, "gun", 5); triggered != 0 {
		t.Fatalf("Trigger on a source without lanes = %d, want 0", triggered)
	}
	if _, err := g.Trigger("gun", 4); !errors.Is(err, impl.ErrBlockRewind) {
		t.Fatalf("Trigger with a rewound block = %v, want ErrBlockRewind", err)
	}
	if stats := g.Stats(); stats.Triggers != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections without triggers", stats)
	}
}

func TestRemoveTargetRejectsAttachedLanes(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 2)
	if err := g.RemoveTarget("dialogue"); !errors.Is(err, impl.ErrTargetBusy) {
		t.Fatalf("RemoveTarget of a ducked bus = %v, want ErrTargetBusy", err)
	}
	if err := g.RemoveTarget("gun"); !errors.Is(err, impl.ErrTargetBusy) {
		t.Fatalf("RemoveTarget of a source bus = %v, want ErrTargetBusy", err)
	}
	if err := g.RemoveLane("combat"); err != nil {
		t.Fatalf("RemoveLane failed: %v", err)
	}
	if err := g.RemoveTarget("dialogue"); err != nil {
		t.Fatalf("RemoveTarget after lane removal failed: %v", err)
	}
	if err := g.RemoveTarget("gun"); err != nil {
		t.Fatalf("RemoveTarget of the source failed: %v", err)
	}
	if err := g.RemoveTarget("ghost"); !errors.Is(err, impl.ErrTargetMissing) {
		t.Fatalf("RemoveTarget on an unknown bus = %v, want ErrTargetMissing", err)
	}
	if stats := g.Stats(); stats.Targets != 0 || stats.Lanes != 0 || stats.Removed != 2 {
		t.Fatalf("Stats() = %+v, want two removed buses and no lanes", stats)
	}
}

func TestWindowLimitsQuota(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "edge", "gun", "dialogue", testDuckLimits().MaxDepthDB, testDuckLimits().MaxHoldBlocks, testDuckLimits().MaxReleaseBlocks)
	if _, err := g.AddLane("hold", "gun", "dialogue", 6, testDuckLimits().MaxHoldBlocks+1, 1); !errors.Is(err, impl.ErrWindowInvalid) {
		t.Fatalf("hold over the ceiling = %v, want ErrWindowInvalid", err)
	}
	if _, err := g.AddLane("release", "gun", "dialogue", 6, 1, testDuckLimits().MaxReleaseBlocks+1); !errors.Is(err, impl.ErrWindowInvalid) {
		t.Fatalf("release over the ceiling = %v, want ErrWindowInvalid", err)
	}
	if stats := g.Stats(); stats.Lanes != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one edge lane and two rejections", stats)
	}
}

func TestSealOpenGraphRestoresHold(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 2)
	armDuckLane(t, g, "combat")
	triggerSource(t, g, "gun", 10)
	if _, err := g.TickBlock(11); err != nil {
		t.Fatalf("TickBlock(11) failed: %v", err)
	}
	data, err := g.SealGraph()
	if err != nil {
		t.Fatalf("SealGraph failed: %v", err)
	}
	restored := impl.NewDuckGraph(testDuckLimits())
	if err := restored.OpenGraph(data); err != nil {
		t.Fatalf("OpenGraph failed: %v", err)
	}
	lane, ok := restored.LaneInfo("combat")
	if !ok || lane.Phase != impl.PhaseHeld || lane.Remaining != 1 || !lane.Armed {
		t.Fatalf("restored lane = %+v/%v, want held with 1 block left", lane, ok)
	}
	if view := effectiveDuck(t, restored, "dialogue"); view.DuckDB != 18 || view.GraphEpoch != 1 {
		t.Fatalf("Effective after open = %+v, want 18 dB at epoch 1", view)
	}
	if _, err := restored.TickBlock(13); err != nil {
		t.Fatalf("TickBlock(13) after open failed: %v", err)
	}
	lane, _ = restored.LaneInfo("combat")
	if lane.Phase != impl.PhaseReleasing || lane.Remaining != 1 {
		t.Fatalf("LaneInfo after open = %+v, want releasing with 1 block left", lane)
	}
	if stats := restored.Stats(); stats.Targets != 2 || stats.Lanes != 1 || stats.Triggers != 1 {
		t.Fatalf("Stats() after open = %+v, want the sealed activity", stats)
	}
}

func TestOpenGraphRejectsMalformed(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "dialogue")
	bad := [][]byte{nil, {}, []byte("{"), []byte(`{"lanes":`)}
	for i, payload := range bad {
		if err := g.OpenGraph(payload); !errors.Is(err, impl.ErrBadGraph) {
			t.Fatalf("OpenGraph(payload %d) = %v, want ErrBadGraph", i, err)
		}
	}
	view, ok := g.TargetInfo("dialogue")
	if !ok || view.BusID != "dialogue" || view.GraphEpoch != 1 {
		t.Fatalf("TargetInfo after rejected opens = %+v/%v, want the original target", view, ok)
	}
	if stats := g.Stats(); stats.Targets != 1 || stats.Lanes != 0 {
		t.Fatalf("Stats() = %+v, want the original graph untouched", stats)
	}
}

func TestSetGraphEpochClearsDucking(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 2)
	armDuckLane(t, g, "combat")
	triggerSource(t, g, "gun", 10)
	if _, err := g.SetGraphEpoch(1); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("SetGraphEpoch to the current epoch = %v, want ErrEpochStale", err)
	}
	cleared, err := g.SetGraphEpoch(2)
	if err != nil {
		t.Fatalf("SetGraphEpoch failed: %v", err)
	}
	if cleared != 1 {
		t.Fatalf("SetGraphEpoch cleared %d lanes, want 1", cleared)
	}
	if view := effectiveDuck(t, g, "dialogue"); view.DuckDB != 0 || view.GraphEpoch != 2 {
		t.Fatalf("Effective after the epoch change = %+v, want no duck at epoch 2", view)
	}
	lane, _ := g.LaneInfo("combat")
	if lane.Armed || lane.Phase != impl.PhaseIdle || lane.Remaining != 0 {
		t.Fatalf("LaneInfo after the epoch change = %+v, want an idle disarmed lane", lane)
	}
	if stats := g.Stats(); stats.Epochs != 1 {
		t.Fatalf("Stats() = %+v, want one epoch change", stats)
	}
}

func TestEffectiveReportsTargetDuck(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "dialogue")
	view := effectiveDuck(t, g, "dialogue")
	if view.DuckDB != 0 || view.Lanes != 0 || view.GraphEpoch != 1 {
		t.Fatalf("Effective = %+v, want a clean target at epoch 1", view)
	}
	if _, err := g.Effective("ghost"); !errors.Is(err, impl.ErrTargetMissing) {
		t.Fatalf("Effective on an unknown target = %v, want ErrTargetMissing", err)
	}
	registerTarget(t, g, "gun")
	addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 2)
	if view := effectiveDuck(t, g, "dialogue"); view.DuckDB != 0 || view.Lanes != 1 {
		t.Fatalf("Effective before a trigger = %+v, want one idle lane", view)
	}
}

func TestClearTriggersResetsDepth(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "gun")
	registerTarget(t, g, "dialogue")
	addDuckLane(t, g, "combat", "gun", "dialogue", 18, 2, 2)
	armDuckLane(t, g, "combat")
	triggerSource(t, g, "gun", 10)
	cleared, err := g.ClearTriggers()
	if err != nil {
		t.Fatalf("ClearTriggers failed: %v", err)
	}
	if cleared != 1 {
		t.Fatalf("ClearTriggers = %d, want 1", cleared)
	}
	if view := effectiveDuck(t, g, "dialogue"); view.DuckDB != 0 {
		t.Fatalf("Effective after ClearTriggers = %+v, want no duck", view)
	}
	lane, _ := g.LaneInfo("combat")
	if lane.Phase != impl.PhaseIdle || !lane.Armed {
		t.Fatalf("LaneInfo after ClearTriggers = %+v, want an idle armed lane", lane)
	}
	if cleared, err := g.ClearTriggers(); err != nil || cleared != 0 {
		t.Fatalf("second ClearTriggers = %d/%v, want 0/nil", cleared, err)
	}
	if stats := g.Stats(); stats.Cleared != 1 {
		t.Fatalf("Stats() = %+v, want one clear", stats)
	}
}

func TestConcurrentTriggersOnDistinctSources(t *testing.T) {
	g := impl.NewDuckGraph(testDuckLimits())
	registerTarget(t, g, "dialogue")
	sources := []string{"s1", "s2", "s3", "s4"}
	for i, source := range sources {
		registerTarget(t, g, source)
		addDuckLane(t, g, "lane-"+source, source, "dialogue", 12+i, 2, 2)
		armDuckLane(t, g, "lane-"+source)
	}
	counts := make([]int, len(sources))
	errs := make([]error, len(sources))
	var wg sync.WaitGroup
	for i, source := range sources {
		wg.Add(1)
		go func(index int, bus string) {
			defer wg.Done()
			counts[index], errs[index] = g.Trigger(bus, 5)
		}(i, source)
	}
	wg.Wait()
	total := 0
	for i, source := range sources {
		if errs[i] != nil {
			t.Fatalf("Trigger(%q) failed: %v", source, errs[i])
		}
		if counts[i] != 1 {
			t.Fatalf("Trigger(%q) = %d, want 1", source, counts[i])
		}
		total += counts[i]
	}
	if total != len(sources) {
		t.Fatalf("triggered %d lanes, want %d", total, len(sources))
	}
	view := effectiveDuck(t, g, "dialogue")
	if view.DuckDB != 15 || view.Triggered != len(sources) {
		t.Fatalf("Effective after concurrent triggers = %+v, want 15 dB from four lanes", view)
	}
	if stats := g.Stats(); stats.Triggers != int64(len(sources)) {
		t.Fatalf("Stats() = %+v, want %d triggers", stats, len(sources))
	}
}
