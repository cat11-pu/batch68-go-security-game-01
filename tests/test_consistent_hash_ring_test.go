package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-consistent-hash-ring"
)

func testRingConfig() impl.Config {
	return impl.Config{
		VNodesPerWeight: 8,
		MaxNodes:        6,
		MaxKeys:         64,
		MaxPlans:        3,
		MaxCheckpoints:  2,
		MaxScan:         200,
	}
}

func newRing(t *testing.T) *impl.ConsistentHashRing {
	t.Helper()
	return impl.NewConsistentHashRing(testRingConfig())
}

func addNode(t *testing.T, ring *impl.ConsistentHashRing, id string, weight int32) impl.NodeView {
	t.Helper()
	view, err := ring.AddNode(id, weight)
	if err != nil {
		t.Fatalf("AddNode(%s, %d): %v", id, weight, err)
	}
	return view
}

func ownerOf(t *testing.T, ring *impl.ConsistentHashRing, key string) impl.OwnerView {
	t.Helper()
	view, err := ring.Owner(key)
	if err != nil {
		t.Fatalf("Owner(%s): %v", key, err)
	}
	checkScanned(t, view.Scanned, ring.Config().MaxScan)
	if view.Key != key {
		t.Fatalf("Owner(%s) reports key %q", key, view.Key)
	}
	return view
}

func bindKeys(t *testing.T, ring *impl.ConsistentHashRing, keys []string) impl.BindReport {
	t.Helper()
	report, err := ring.Bind(keys)
	if err != nil {
		t.Fatalf("Bind(%v): %v", keys, err)
	}
	checkScanned(t, report.Scanned, ring.Config().MaxScan)
	return report
}

func stageRebind(t *testing.T, ring *impl.ConsistentHashRing, keys []string) impl.RemapPlan {
	t.Helper()
	plan, err := ring.BeginRebind(keys)
	if err != nil {
		t.Fatalf("BeginRebind(%v): %v", keys, err)
	}
	checkScanned(t, plan.Scanned, ring.Config().MaxScan)
	if plan.ID == 0 {
		t.Fatalf("BeginRebind(%v) returned plan identifier zero", keys)
	}
	return plan
}

func commitRebind(t *testing.T, ring *impl.ConsistentHashRing, plan impl.RemapPlan) impl.RemapReport {
	t.Helper()
	report, err := ring.CommitRebind(plan.ID, plan.RingGeneration)
	if err != nil {
		t.Fatalf("CommitRebind(%d, %d): %v", plan.ID, plan.RingGeneration, err)
	}
	checkScanned(t, report.Scanned, ring.Config().MaxScan)
	if got := ring.LastRemap(); got != report {
		t.Fatalf("LastRemap() = %+v, want the report just returned %+v", got, report)
	}
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d virtual nodes, want between 1 and %d", scanned, max)
	}
}

func checkVNodeOrder(t *testing.T, ring []impl.VNodeView, weights map[string]int32, perWeight int) {
	t.Helper()
	for position := 1; position < len(ring); position++ {
		if ring[position-1].Hash > ring[position].Hash {
			t.Fatalf("ring position %d holds hash %d after hash %d", position, ring[position].Hash, ring[position-1].Hash)
		}
	}
	for position, node := range ring {
		weight, ok := weights[node.Node]
		if !ok {
			t.Fatalf("ring position %d belongs to unknown node %q", position, node.Node)
		}
		if node.Ordinal < 0 || int(node.Ordinal) >= int(weight)*perWeight {
			t.Fatalf("ring position %d holds ordinal %d outside the node window", position, node.Ordinal)
		}
		if node.Index != position {
			t.Fatalf("ring position %d reports index %d", position, node.Index)
		}
	}
}

func TestNewRingReportsEmptyState(t *testing.T) {
	ring := impl.NewConsistentHashRing(testRingConfig())
	if got := ring.Config(); got != testRingConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRingConfig())
	}
	if got := ring.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ring.RingGeneration(); got != 0 {
		t.Fatalf("RingGeneration() = %d, want 0", got)
	}
	if got := ring.NodeCount(); got != 0 {
		t.Fatalf("NodeCount() = %d, want 0", got)
	}
	if got := ring.VNodeCount(); got != 0 {
		t.Fatalf("VNodeCount() = %d, want 0", got)
	}
	if got := ring.Nodes(); len(got) != 0 {
		t.Fatalf("Nodes() = %+v, want none", got)
	}
	if got := ring.Ring(); len(got) != 0 {
		t.Fatalf("Ring() = %+v, want none", got)
	}
	if view, ok := ring.VNodeAt(0); ok || view.Node != "" {
		t.Fatalf("VNodeAt(0) = %+v/%v, want no virtual node", view, ok)
	}
	if got := ring.VNodes("alpha"); got != 0 {
		t.Fatalf("VNodes(alpha) = %d, want 0", got)
	}
	if view, ok := ring.Node("alpha"); ok || view.ID != "" {
		t.Fatalf("Node(alpha) = %+v/%v, want no node", view, ok)
	}
	if got := ring.Keys(); got != 0 {
		t.Fatalf("Keys() = %d, want 0", got)
	}
	if _, err := ring.Owner("key"); !errors.Is(err, impl.ErrNoNodes) {
		t.Fatalf("Owner on an empty ring = %v, want ErrNoNodes", err)
	}
	if got := ring.PendingRebinds(); len(got) != 0 {
		t.Fatalf("PendingRebinds() = %+v, want none", got)
	}
	if got := ring.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints() = %+v, want none", got)
	}
	if got := ring.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ring.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ring.LastRemap(); got != (impl.RemapReport{}) {
		t.Fatalf("LastRemap() = %+v, want zero", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ring: %v", err)
	}
}

func TestConfigureWidensRingBudget(t *testing.T) {
	ring := newRing(t)
	wide := impl.Config{
		VNodesPerWeight: 4,
		MaxNodes:        8,
		MaxKeys:         128,
		MaxPlans:        4,
		MaxCheckpoints:  3,
		MaxScan:         400,
	}
	if err := ring.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ring.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := ring.Generation(); got != 0 {
		t.Fatalf("Generation() after a configure = %d, want 0", got)
	}
	if got := addNode(t, ring, "n1", 2); got != (impl.NodeView{ID: "n1", Weight: 2, VNodes: 8, Revision: 1}) {
		t.Fatalf("AddNode(n1, 2) = %+v, want eight virtual nodes at revision 1", got)
	}
	if got := addNode(t, ring, "n2", 3); got.VNodes != 12 || got.Revision != 2 {
		t.Fatalf("AddNode(n2, 3) = %+v, want twelve virtual nodes at revision 2", got)
	}
	if got := ring.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2", got)
	}
	if got := ring.VNodeCount(); got != 20 {
		t.Fatalf("VNodeCount() = %d, want 20", got)
	}
	if got := ring.VNodes("n1"); got != 8 {
		t.Fatalf("VNodes(n1) = %d, want 8", got)
	}
	want := []impl.NodeView{
		{ID: "n1", Weight: 2, VNodes: 8, Revision: 1},
		{ID: "n2", Weight: 3, VNodes: 12, Revision: 2},
	}
	if got := ring.Nodes(); !slices.Equal(got, want) {
		t.Fatalf("Nodes() = %+v, want %+v", got, want)
	}
	if _, ok := ring.VNodeAt(20); ok {
		t.Fatalf("VNodeAt(20) reports a virtual node past the ring, want none")
	}
	if view, ok := ring.VNodeAt(0); !ok || view.Index != 0 {
		t.Fatalf("VNodeAt(0) = %+v/%v, want the first virtual node", view, ok)
	}
	entries := ring.Ring()
	if len(entries) != 20 {
		t.Fatalf("Ring() holds %d virtual nodes, want 20", len(entries))
	}
	checkVNodeOrder(t, entries, map[string]int32{"n1": 2, "n2": 3}, 4)
	stats := ring.Stats()
	if stats.Adds != 2 || stats.Nodes != 2 || stats.VNodes != 20 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two nodes over twenty virtual nodes", stats)
	}
	if got := ring.RingGeneration(); got != 2 {
		t.Fatalf("RingGeneration() = %d, want 2", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsBoundsBelowUsage(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	addNode(t, ring, "c", 5)
	for index := 0; index < 4; index++ {
		ownerOf(t, ring, fmt.Sprintf("cached-%d", index))
	}
	belowWeight := testRingConfig()
	belowWeight.VNodesPerWeight = 0
	if err := ring.Configure(belowWeight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without virtual nodes per weight = %v, want ErrConfig", err)
	}
	belowNodes := testRingConfig()
	belowNodes.MaxNodes = 2
	if err := ring.Configure(belowNodes); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the joined nodes = %v, want ErrConfig", err)
	}
	belowKeys := testRingConfig()
	belowKeys.MaxKeys = 3
	if err := ring.Configure(belowKeys); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the cached bindings = %v, want ErrConfig", err)
	}
	belowPlans := testRingConfig()
	belowPlans.MaxPlans = 0
	if err := ring.Configure(belowPlans); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a staging budget = %v, want ErrConfig", err)
	}
	negativeScan := testRingConfig()
	negativeScan.MaxScan = -1
	if err := ring.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := ring.Config(); got != testRingConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testRingConfig())
	}
	if got := ring.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 3", got)
	}
	if got := ring.RingGeneration(); got != 3 {
		t.Fatalf("RingGeneration() = %d, want it untouched", got)
	}
	if got := ring.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() = %d, want 3", got)
	}
	if got := ring.Keys(); got != 4 {
		t.Fatalf("Keys() = %d, want 4", got)
	}
	if got := ring.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddRemoveWeightRebuildsRing(t *testing.T) {
	ring := newRing(t)
	if got := addNode(t, ring, "a", 2); got != (impl.NodeView{ID: "a", Weight: 2, VNodes: 16, Revision: 1}) {
		t.Fatalf("AddNode(a, 2) = %+v, want sixteen virtual nodes", got)
	}
	if got := addNode(t, ring, "b", 3); got.VNodes != 24 || got.Revision != 2 {
		t.Fatalf("AddNode(b, 3) = %+v, want twenty-four virtual nodes", got)
	}
	if got := addNode(t, ring, "c", 5); got.VNodes != 40 || got.Revision != 3 {
		t.Fatalf("AddNode(c, 5) = %+v, want forty virtual nodes", got)
	}
	if got := ring.VNodeCount(); got != 80 {
		t.Fatalf("VNodeCount() = %d, want 80", got)
	}
	rewidened, err := ring.SetWeight("b", 4)
	if err != nil {
		t.Fatalf("SetWeight(b, 4): %v", err)
	}
	if rewidened != (impl.NodeView{ID: "b", Weight: 4, VNodes: 32, Revision: 4}) {
		t.Fatalf("SetWeight(b, 4) = %+v, want thirty-two virtual nodes at revision 4", rewidened)
	}
	if got := ring.VNodeCount(); got != 88 {
		t.Fatalf("VNodeCount() after the reweight = %d, want 88", got)
	}
	removed, err := ring.RemoveNode("c")
	if err != nil {
		t.Fatalf("RemoveNode(c): %v", err)
	}
	if removed != (impl.NodeView{ID: "c", Weight: 5, VNodes: 40, Revision: 5}) {
		t.Fatalf("RemoveNode(c) = %+v, want the dropped node at revision 5", removed)
	}
	if got := ring.VNodeCount(); got != 48 {
		t.Fatalf("VNodeCount() after the removal = %d, want 48", got)
	}
	if got := ring.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2", got)
	}
	want := []impl.NodeView{
		{ID: "a", Weight: 2, VNodes: 16, Revision: 1},
		{ID: "b", Weight: 4, VNodes: 32, Revision: 4},
	}
	if got := ring.Nodes(); !slices.Equal(got, want) {
		t.Fatalf("Nodes() = %+v, want %+v", got, want)
	}
	checkVNodeOrder(t, ring.Ring(), map[string]int32{"a": 2, "b": 4}, 8)
	stats := ring.Stats()
	if stats.Adds != 3 || stats.Removes != 1 || stats.Reweights != 1 || stats.Nodes != 2 || stats.VNodes != 48 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three joins, one reweight and one removal", stats)
	}
	if got := ring.RingGeneration(); got != 5 {
		t.Fatalf("RingGeneration() = %d, want 5", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOwnerIsDeterministicAndStable(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	addNode(t, ring, "c", 5)
	keys := make([]string, 0, 32)
	for index := 0; index < 32; index++ {
		keys = append(keys, fmt.Sprintf("key-%03d", index))
	}
	first := make([]impl.OwnerView, 0, len(keys))
	for _, key := range keys {
		view := ownerOf(t, ring, key)
		switch view.Node {
		case "a", "b", "c":
		default:
			t.Fatalf("Owner(%s) = %+v, want a joined node", key, view)
		}
		if view.RingGeneration != 3 {
			t.Fatalf("Owner(%s) reports ring generation %d, want 3", key, view.RingGeneration)
		}
		first = append(first, view)
	}
	second := make([]impl.OwnerView, 0, len(keys))
	for _, key := range keys {
		second = append(second, ownerOf(t, ring, key))
	}
	for position := range keys {
		if first[position].Node != second[position].Node || first[position].Hash != second[position].Hash {
			t.Fatalf("Owner(%s) changed between two lookups: %+v then %+v", keys[position], first[position], second[position])
		}
	}
	if got := ring.Keys(); got != len(keys) {
		t.Fatalf("Keys() = %d, want %d", got, len(keys))
	}
	stats := ring.Stats()
	if stats.Lookups != 64 || stats.Keys != len(keys) || stats.Rejected != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want 64 lookups over 32 bindings", stats)
	}
	if got := ring.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want lookups to leave it at 3", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBindAndRebindKeepBindings(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	addNode(t, ring, "c", 5)
	first := bindKeys(t, ring, []string{"alpha", "beta", "gamma"})
	if first.Bound != 3 || first.Moved != 0 || first.Keys != 3 || first.Revision != 4 {
		t.Fatalf("Bind = %+v, want three fresh bindings at revision 4", first)
	}
	if got := ring.Keys(); got != 3 {
		t.Fatalf("Keys() = %d, want 3", got)
	}
	again := bindKeys(t, ring, []string{"alpha", "beta"})
	if again.Bound != 2 || again.Moved != 0 || again.Keys != 3 || again.Revision != 5 {
		t.Fatalf("Bind again = %+v, want the same owners at revision 5", again)
	}
	plan := stageRebind(t, ring, []string{"delta", "epsilon"})
	if plan != (impl.RemapPlan{ID: 1, RingGeneration: 3, Keys: 2, Scanned: plan.Scanned}) {
		t.Fatalf("BeginRebind = %+v, want a scan taken at ring generation 3", plan)
	}
	if got := ring.PendingRebinds(); !slices.Equal(got, []impl.RemapPlan{plan}) {
		t.Fatalf("PendingRebinds() = %+v, want the staged scan", got)
	}
	if got := ring.Generation(); got != 5 {
		t.Fatalf("Generation() after staging = %d, want 5", got)
	}
	committed := commitRebind(t, ring, plan)
	if committed.ID != plan.ID || committed.Bound != 2 || committed.Moved != 0 || committed.Keys != 5 || committed.Revision != 6 {
		t.Fatalf("CommitRebind = %+v, want two more bindings at revision 6", committed)
	}
	if got := ring.Keys(); got != 5 {
		t.Fatalf("Keys() = %d, want 5", got)
	}
	stats := ring.Stats()
	if stats.Binds != 2 || stats.Commits != 1 || stats.Keys != 5 || stats.Rejected != 0 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two batch binds and one rebind", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRingCheckpointRewindsRing(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	bindKeys(t, ring, []string{"k1", "k2"})
	first, err := ring.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if first != (impl.CheckpointView{ID: 1, Nodes: 2, VNodes: 40, Keys: 2, RingGeneration: 2, Revision: 3}) {
		t.Fatalf("Checkpoint() = %+v, want the two-node ring at ring generation 2", first)
	}
	if got := ring.Checkpoints(); len(got) != 1 || got[0] != first {
		t.Fatalf("Checkpoints() = %+v, want the retained checkpoint", got)
	}
	addNode(t, ring, "c", 5)
	bindKeys(t, ring, []string{"k3"})
	if got := ring.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() = %d, want 3 before the rewind", got)
	}
	rewound, err := ring.RestoreCheckpoint(first.ID)
	if err != nil {
		t.Fatalf("RestoreCheckpoint(%d): %v", first.ID, err)
	}
	if rewound != (impl.CheckpointView{ID: 1, Nodes: 2, VNodes: 40, Keys: 3, RingGeneration: 4, Revision: 6}) {
		t.Fatalf("RestoreCheckpoint() = %+v, want the node table rewound at a new ring generation", rewound)
	}
	if got := ring.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() after the rewind = %d, want 2", got)
	}
	if got := ring.VNodeCount(); got != 40 {
		t.Fatalf("VNodeCount() after the rewind = %d, want 40", got)
	}
	if _, ok := ring.Node("c"); ok {
		t.Fatalf("Node(c) after the rewind reports a joined node, want none")
	}
	if got := ring.VNodes("c"); got != 0 {
		t.Fatalf("VNodes(c) after the rewind = %d, want 0", got)
	}
	if got := ring.Keys(); got != 3 {
		t.Fatalf("Keys() after the rewind = %d, want the bindings kept", got)
	}
	if got := ring.RingGeneration(); got != 4 {
		t.Fatalf("RingGeneration() after the rewind = %d, want 4", got)
	}
	if got := ring.Summary(); got != (impl.Summary{Nodes: 2, VNodes: 40, Keys: 3, Checkpoints: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want the rewound shape", got)
	}
	stats := ring.Stats()
	if stats.Rewinds != 1 || stats.Adds != 3 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one rewind over three joins", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownNodesAndWeights(t *testing.T) {
	ring := newRing(t)
	if _, err := ring.AddNode("", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddNode without an identifier = %v, want ErrArgument", err)
	}
	if _, err := ring.AddNode("a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddNode without a weight = %v, want ErrArgument", err)
	}
	if _, err := ring.AddNode("a", -2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddNode with a negative weight = %v, want ErrArgument", err)
	}
	addNode(t, ring, "a", 2)
	if _, err := ring.AddNode("a", 2); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("AddNode for a joined node = %v, want ErrDuplicateNode", err)
	}
	if _, err := ring.RemoveNode("b"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("RemoveNode for an unknown node = %v, want ErrUnknownNode", err)
	}
	if _, err := ring.SetWeight("b", 3); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("SetWeight for an unknown node = %v, want ErrUnknownNode", err)
	}
	if _, err := ring.SetWeight("a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetWeight to zero = %v, want ErrArgument", err)
	}
	if _, ok := ring.Node("b"); ok {
		t.Fatalf("Node(b) reports a joined node, want none")
	}
	if got := ring.VNodes("b"); got != 0 {
		t.Fatalf("VNodes(b) = %d, want 0", got)
	}
	if got := ring.NodeCount(); got != 1 {
		t.Fatalf("NodeCount() = %d, want 1", got)
	}
	if got := ring.VNodeCount(); got != 16 {
		t.Fatalf("VNodeCount() = %d, want 16", got)
	}
	if got := ring.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the rejections to leave it at 1", got)
	}
	if got := ring.RingGeneration(); got != 1 {
		t.Fatalf("RingGeneration() = %d, want the rejections to leave it at 1", got)
	}
	if got := ring.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRebindPlans(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	plan := stageRebind(t, ring, []string{"k1"})
	if _, err := ring.CommitRebind(plan.ID+40, plan.RingGeneration); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitRebind of an unknown scan = %v, want ErrUnknownPlan", err)
	}
	if _, err := ring.CommitRebind(plan.ID, plan.RingGeneration-1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitRebind with an older ring generation = %v, want ErrStaleGeneration", err)
	}
	committed := commitRebind(t, ring, plan)
	if committed.Bound != 1 || committed.Keys != 1 || committed.Revision != 3 {
		t.Fatalf("CommitRebind = %+v, want the single key bound at revision 3", committed)
	}
	if _, err := ring.CommitRebind(plan.ID, plan.RingGeneration); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("second CommitRebind of the same scan = %v, want ErrUnknownPlan", err)
	}
	if err := ring.AbortRebind(plan.ID); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortRebind of a committed scan = %v, want ErrUnknownPlan", err)
	}
	second := stageRebind(t, ring, []string{"k2"})
	if err := ring.AbortRebind(second.ID); err != nil {
		t.Fatalf("AbortRebind(%d): %v", second.ID, err)
	}
	if _, err := ring.CommitRebind(second.ID, second.RingGeneration); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitRebind after the abort = %v, want ErrUnknownPlan", err)
	}
	if got := ring.Keys(); got != 1 {
		t.Fatalf("Keys() = %d, want the aborted scan to bind nothing", got)
	}
	if got := ring.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected commits to leave it at 3", got)
	}
	if got := ring.PendingRebinds(); len(got) != 0 {
		t.Fatalf("PendingRebinds() = %+v, want none", got)
	}
	stats := ring.Stats()
	if stats.Rejected != 5 || stats.Aborts != 1 || stats.Commits != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one abort and five rejections", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRebindAfterRingChange(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	plan := stageRebind(t, ring, []string{"k1", "k2"})
	rewidened, err := ring.SetWeight("a", 4)
	if err != nil {
		t.Fatalf("SetWeight(a, 4): %v", err)
	}
	if rewidened.Revision != 3 || rewidened.VNodes != 32 {
		t.Fatalf("SetWeight(a, 4) = %+v, want thirty-two virtual nodes at revision 3", rewidened)
	}
	if got := ring.RingGeneration(); got != 3 {
		t.Fatalf("RingGeneration() = %d, want the reweight to advance it", got)
	}
	if _, err := ring.CommitRebind(plan.ID, plan.RingGeneration); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitRebind after the reweight = %v, want ErrStaleGeneration", err)
	}
	if got := ring.PendingRebinds(); len(got) != 1 {
		t.Fatalf("PendingRebinds() = %+v, want the rejected scan kept", got)
	}
	if err := ring.AbortRebind(plan.ID); err != nil {
		t.Fatalf("AbortRebind(%d): %v", plan.ID, err)
	}
	replay := stageRebind(t, ring, []string{"k1", "k2"})
	if replay.RingGeneration != 3 {
		t.Fatalf("BeginRebind() = %+v, want the scan taken at ring generation 3", replay)
	}
	committed := commitRebind(t, ring, replay)
	if committed.Bound != 2 || committed.Moved != 0 || committed.Keys != 2 || committed.Revision != 4 {
		t.Fatalf("CommitRebind = %+v, want both keys bound at revision 4", committed)
	}
	for _, key := range []string{"k1", "k2"} {
		view := ownerOf(t, ring, key)
		if view.Node != "a" && view.Node != "b" {
			t.Fatalf("Owner(%s) = %+v, want a joined node", key, view)
		}
		if view.RingGeneration != 3 {
			t.Fatalf("Owner(%s) reports ring generation %d, want 3", key, view.RingGeneration)
		}
	}
	stats := ring.Stats()
	if stats.Commits != 1 || stats.Reweights != 1 || stats.Rejected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one reweight and one rejection", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestNodeAndKeyQuota(t *testing.T) {
	ring := impl.NewConsistentHashRing(impl.Config{
		VNodesPerWeight: 4,
		MaxNodes:        2,
		MaxKeys:         3,
		MaxPlans:        2,
		MaxCheckpoints:  1,
		MaxScan:         64,
	})
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 2)
	if _, err := ring.AddNode("c", 2); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("AddNode past the node budget = %v, want ErrNodeLimit", err)
	}
	ownerOf(t, ring, "k1")
	ownerOf(t, ring, "k2")
	ownerOf(t, ring, "k3")
	if _, err := ring.Owner("k4"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("Owner past the binding budget = %v, want ErrKeyLimit", err)
	}
	if got := ring.Keys(); got != 3 {
		t.Fatalf("Keys() = %d, want 3", got)
	}
	if _, err := ring.RemoveNode("b"); err != nil {
		t.Fatalf("RemoveNode(b): %v", err)
	}
	if got := addNode(t, ring, "c", 2); got.VNodes != 8 || got.Revision != 4 {
		t.Fatalf("AddNode(c, 2) = %+v, want the node budget reopened at revision 4", got)
	}
	if _, err := ring.Owner("k4"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("Owner with a full binding budget = %v, want ErrKeyLimit", err)
	}
	stats := ring.Stats()
	if stats.Rejected != 3 || stats.Nodes != 2 || stats.Keys != 3 {
		t.Fatalf("Stats() = %+v, want three rejections over two nodes", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRebindStagingQuota(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	addNode(t, ring, "c", 5)
	first := stageRebind(t, ring, []string{"x1"})
	second := stageRebind(t, ring, []string{"x2"})
	stageRebind(t, ring, []string{"x3"})
	if _, err := ring.BeginRebind([]string{"x4"}); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginRebind past the staging budget = %v, want ErrPlanLimit", err)
	}
	if got := len(ring.PendingRebinds()); got != 3 {
		t.Fatalf("PendingRebinds() holds %d scans, want 3", got)
	}
	if err := ring.AbortRebind(first.ID); err != nil {
		t.Fatalf("AbortRebind(%d): %v", first.ID, err)
	}
	fourth := stageRebind(t, ring, []string{"x4"})
	if fourth.RingGeneration != 3 {
		t.Fatalf("BeginRebind() = %+v, want the scan taken at ring generation 3", fourth)
	}
	committed := commitRebind(t, ring, second)
	if committed.Bound != 1 || committed.Keys != 1 || committed.Revision != 4 {
		t.Fatalf("CommitRebind = %+v, want one binding at revision 4", committed)
	}
	if got := len(ring.PendingRebinds()); got != 2 {
		t.Fatalf("PendingRebinds() holds %d scans, want 2", got)
	}
	stats := ring.Stats()
	if stats.Aborts != 1 || stats.Commits != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one abort and one commit", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsRing(t *testing.T) {
	source := newRing(t)
	addNode(t, source, "a", 2)
	addNode(t, source, "b", 3)
	addNode(t, source, "c", 5)
	bindKeys(t, source, []string{"k1", "k2", "k3"})
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	owners := make(map[string]string, 3)
	for _, key := range []string{"k1", "k2", "k3"} {
		owners[key] = ownerOf(t, source, key).Node
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewConsistentHashRing(impl.Config{
		VNodesPerWeight: 2,
		MaxNodes:        2,
		MaxKeys:         2,
		MaxPlans:        1,
		MaxCheckpoints:  1,
		MaxScan:         16,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRingConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testRingConfig())
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.RingGeneration(); got != 3 {
		t.Fatalf("RingGeneration() after restore = %d, want 3", got)
	}
	if got := fresh.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() after restore = %d, want 3", got)
	}
	if got := fresh.VNodeCount(); got != 80 {
		t.Fatalf("VNodeCount() after restore = %d, want 80", got)
	}
	if got, want := fresh.Nodes(), source.Nodes(); !slices.Equal(got, want) {
		t.Fatalf("Nodes() after restore = %+v, want %+v", got, want)
	}
	if got, want := fresh.Ring(), source.Ring(); !slices.Equal(got, want) {
		t.Fatalf("Ring() after restore holds %d virtual nodes, want the snapshot order", len(got))
	}
	if got := fresh.Keys(); got != 3 {
		t.Fatalf("Keys() after restore = %d, want 3", got)
	}
	for key, want := range owners {
		if got := ownerOf(t, fresh, key); got.Node != want || got.RingGeneration != 3 {
			t.Fatalf("Owner(%s) after restore = %+v, want node %s at ring generation 3", key, got, want)
		}
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the snapshot checkpoint", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Adds != 3 || stats.Binds != 1 || stats.Keys != 3 || stats.Revision != 4 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := addNode(t, fresh, "d", 1); got.VNodes != 8 || got.Revision != 5 {
		t.Fatalf("AddNode(d, 1) after restore = %+v, want the ring usable again at revision 5", got)
	}
	for position, payload := range [][]byte{nil, []byte("not-a-ring"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", position, len(payload), err)
		}
		if got := fresh.NodeCount(); got != 4 {
			t.Fatalf("NodeCount() after rejected payload %d = %d, want 4", position, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 5", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreDropsStagedRebinds(t *testing.T) {
	source := newRing(t)
	addNode(t, source, "a", 2)
	addNode(t, source, "b", 3)
	plan := stageRebind(t, source, []string{"k1", "k2"})
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newRing(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.PendingRebinds(); len(got) != 0 {
		t.Fatalf("PendingRebinds() after restore = %+v, want the staged scan dropped", got)
	}
	if _, err := fresh.CommitRebind(plan.ID, plan.RingGeneration); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitRebind of a scan staged before the snapshot = %v, want ErrUnknownPlan", err)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the retained checkpoint", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if got := fresh.Keys(); got != 0 {
		t.Fatalf("Keys() after restore = %d, want the unpublished scan to bind nothing", got)
	}
	again := stageRebind(t, fresh, []string{"k1"})
	if got := commitRebind(t, fresh, again); got.Bound != 1 || got.Revision != 3 {
		t.Fatalf("CommitRebind after restore = %+v, want the key bound at revision 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelOwnersOnDistinctKeys(t *testing.T) {
	ring := newRing(t)
	addNode(t, ring, "a", 2)
	addNode(t, ring, "b", 3)
	addNode(t, ring, "c", 5)
	var wg sync.WaitGroup
	failures := make(chan error, 32)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			for round := 0; round < 4; round++ {
				key := fmt.Sprintf("parallel-%d-%d", index, round)
				view, err := ring.Owner(key)
				if err != nil {
					failures <- err
					return
				}
				switch view.Node {
				case "a", "b", "c":
				default:
					failures <- fmt.Errorf("Owner(%s) returned node %q", key, view.Node)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel lookup: %v", err)
	}
	if got := ring.Keys(); got != 32 {
		t.Fatalf("Keys() = %d, want 32", got)
	}
	if got := ring.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want lookups to leave it at 3", got)
	}
	stats := ring.Stats()
	if stats.Lookups != 32 || stats.Rejected != 0 || stats.Scanned > testRingConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want 32 lookups inside the scan budget", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
