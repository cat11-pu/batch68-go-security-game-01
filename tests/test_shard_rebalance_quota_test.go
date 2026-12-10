package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-shard-rebalance-quota"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxShards:    100,
		MaxNodes:     5,
		MaxPerNode:   6,
		MigrateBatch: 1,
		MaxScan:      32,
	}
}

func newRing(t *testing.T) *impl.ShardRebalanceQuota {
	t.Helper()
	return impl.NewShardRebalanceQuota(testConfig())
}

func mustAddNode(t *testing.T, ring *impl.ShardRebalanceQuota, node string) impl.NodeView {
	t.Helper()
	view, err := ring.AddNode(node)
	if err != nil {
		t.Fatalf("AddNode(%s): %v", node, err)
	}
	return view
}

func mustPlace(t *testing.T, ring *impl.ShardRebalanceQuota, shard, node string) impl.PlaceReceipt {
	t.Helper()
	receipt, err := ring.Place(shard, node)
	if err != nil {
		t.Fatalf("Place(%s, %s): %v", shard, node, err)
	}
	checkScanned(t, receipt.Scanned, ring.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("route inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func sortedIDs(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(sortedIDs(got), sortedIDs(want)) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewRingReportsEmptyState(t *testing.T) {
	ring := impl.NewShardRebalanceQuota(testConfig())
	if got := ring.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ring.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ring.NodeCount(); got != 0 {
		t.Fatalf("NodeCount() = %d, want 0", got)
	}
	if got := ring.Nodes(); len(got) != 0 {
		t.Fatalf("Nodes() = %v, want none", got)
	}
	if got := ring.Shards(); len(got) != 0 {
		t.Fatalf("Shards() = %v, want none", got)
	}
	if got := ring.ShardCount(); got != 0 {
		t.Fatalf("ShardCount() = %d, want 0", got)
	}
	if got := ring.RouteTable(); len(got) != 0 {
		t.Fatalf("RouteTable() = %v, want none", got)
	}
	if got := ring.Overloaded(); len(got) != 0 {
		t.Fatalf("Overloaded() = %v, want none", got)
	}
	if got := ring.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0", got)
	}
	if got := ring.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if view, ok := ring.Node("n1"); ok || view.Node != "" {
		t.Fatalf("Node(n1) = %+v/%v, want an unknown node", view, ok)
	}
	if view, ok := ring.Route("s1"); ok || view.Found {
		t.Fatalf("Route(s1) = %+v/%v, want a miss", view, ok)
	}
	if got := ring.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ring.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ring.LastMigration(); got != (impl.MigrationReport{}) {
		t.Fatalf("LastMigration() = %+v, want zero", got)
	}
	if got := ring.LastRebalance(); got != (impl.RebalanceReport{}) {
		t.Fatalf("LastRebalance() = %+v, want zero", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ring: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ring := newRing(t)
	mustAddNode(t, ring, "n1")
	mustPlace(t, ring, "s1", "n1")
	mustPlace(t, ring, "s2", "n1")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxShards = 0 },
		func(c *impl.Config) { c.MaxNodes = 0 },
		func(c *impl.Config) { c.MaxPerNode = 0 },
		func(c *impl.Config) { c.MigrateBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -2 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := ring.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ring.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := ring.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 3", got)
	}
	if got := ring.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	ring := newRing(t)
	wide := impl.Config{
		MaxShards:    200,
		MaxNodes:     8,
		MaxPerNode:   10,
		MigrateBatch: 3,
		MaxScan:      48,
	}
	if err := ring.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ring.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	mustAddNode(t, ring, "n1")
	for i := 1; i <= 50; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n1")
	}
	if got := ring.ShardCount(); got != 50 {
		t.Fatalf("ShardCount() = %d, want 50", got)
	}
	if got := ring.Generation(); got != 51 {
		t.Fatalf("Generation() = %d, want 51", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddNodeAndPlaceShards(t *testing.T) {
	ring := newRing(t)
	first := mustAddNode(t, ring, "n1")
	if first != (impl.NodeView{Node: "n1", Shards: 0, Over: false, Revision: 1}) {
		t.Fatalf("AddNode(n1) = %+v, want an empty node at revision 1", first)
	}
	second := mustAddNode(t, ring, "n2")
	if second.Revision != 2 {
		t.Fatalf("AddNode(n2) = %+v, want revision 2", second)
	}
	placed := mustPlace(t, ring, "s1", "n1")
	if placed.Shard != "s1" || placed.Node != "n1" || placed.Shards != 1 || placed.Revision != 3 {
		t.Fatalf("Place(s1, n1) = %+v, want the first shard at revision 3", placed)
	}
	if got := mustPlace(t, ring, "s2", "n1"); got.Shards != 2 {
		t.Fatalf("Place(s2, n1) = %+v, want two shards on the node", got)
	}
	if got := mustPlace(t, ring, "s3", "n2"); got.Shards != 1 {
		t.Fatalf("Place(s3, n2) = %+v, want one shard on the node", got)
	}
	view, ok := ring.Route("s1")
	if !ok || view != (impl.RouteView{Shard: "s1", Node: "n1", Found: true}) {
		t.Fatalf("Route(s1) = %+v/%v, want the first node", view, ok)
	}
	node, ok := ring.Node("n1")
	if !ok || node.Shards != 2 || node.Over || node.Revision != 4 {
		t.Fatalf("Node(n1) = %+v/%v, want two shards at revision 4", node, ok)
	}
	wantIDs(t, "Shards()", ring.Shards(), []string{"s1", "s2", "s3"})
	if got := ring.ShardCount(); got != 3 {
		t.Fatalf("ShardCount() = %d, want 3", got)
	}
	stats := ring.Stats()
	if stats.Placed != 3 || stats.Shards != 3 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three placements at revision 5", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRouteTableTracksShards(t *testing.T) {
	ring := newRing(t)
	mustAddNode(t, ring, "n1")
	mustAddNode(t, ring, "n2")
	mustPlace(t, ring, "s1", "n1")
	mustPlace(t, ring, "s2", "n1")
	mustPlace(t, ring, "s3", "n2")
	table := slices.Clone(ring.RouteTable())
	slices.SortFunc(table, func(a, b impl.RouteView) int {
		if a.Shard < b.Shard {
			return -1
		}
		if a.Shard > b.Shard {
			return 1
		}
		return 0
	})
	want := []impl.RouteView{
		{Shard: "s1", Node: "n1", Found: true},
		{Shard: "s2", Node: "n1", Found: true},
		{Shard: "s3", Node: "n2", Found: true},
	}
	if !slices.Equal(table, want) {
		t.Fatalf("RouteTable() = %+v, want %+v", table, want)
	}
	wantIDs(t, "NodeShards(n1)", ring.NodeShards("n1"), []string{"s1", "s2"})
	wantIDs(t, "NodeShards(n2)", ring.NodeShards("n2"), []string{"s3"})
	wantIDs(t, "Nodes()", ring.Nodes(), []string{"n1", "n2"})
	if got := ring.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2", got)
	}
	if _, ok := ring.Route("s9"); ok {
		t.Fatalf("Route(s9) reported a shard that was never placed")
	}
	if _, ok := ring.Node("n9"); ok {
		t.Fatalf("Node(n9) reported a node that was never added")
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOverloadedAndPendingReportExcess(t *testing.T) {
	ring := newRing(t)
	mustAddNode(t, ring, "n1")
	mustAddNode(t, ring, "n2")
	mustAddNode(t, ring, "n3")
	for i := 0; i < 8; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n1")
	}
	for i := 8; i < 10; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n2")
	}
	for i := 10; i < 12; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n3")
	}
	if got := ring.Overloaded(); !slices.Equal(got, []string{"n1"}) {
		t.Fatalf("Overloaded() = %v, want the first node", got)
	}
	if got := ring.Pending(); got != 2 {
		t.Fatalf("Pending() = %d, want 2", got)
	}
	summary := ring.Summary()
	if summary.Nodes != 3 || summary.Shards != 12 || summary.Overloaded != 1 || summary.Pending != 2 {
		t.Fatalf("Summary() = %+v, want three nodes, twelve shards and two pending moves", summary)
	}
	report, err := ring.Migrate("s00", "n2", ring.Generation())
	if err != nil {
		t.Fatalf("Migrate(s00, n2): %v", err)
	}
	if report.Shard != "s00" || report.From != "n1" || report.To != "n2" || report.Migrated != 1 || report.Remaining != 1 {
		t.Fatalf("Migrate(s00, n2) = %+v, want one moved shard and one pending move", report)
	}
	if view, ok := ring.Route("s00"); !ok || view.Node != "n2" {
		t.Fatalf("Route(s00) = %+v/%v, want the second node", view, ok)
	}
	if got, ok := ring.Node("n1"); !ok || got.Shards != 7 {
		t.Fatalf("Node(n1) after the move = %+v/%v, want seven shards", got, ok)
	}
	if got := ring.Stats().Migrated; got != 1 {
		t.Fatalf("Stats().Migrated = %d, want 1", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRebalanceMovesWithinBatch(t *testing.T) {
	ring := newRing(t)
	mustAddNode(t, ring, "n1")
	mustAddNode(t, ring, "n2")
	mustAddNode(t, ring, "n3")
	for i := 0; i < 8; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n1")
	}
	for i := 8; i < 10; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n2")
	}
	for i := 10; i < 12; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n3")
	}
	first, err := ring.Rebalance(ring.Generation())
	if err != nil {
		t.Fatalf("Rebalance: %v", err)
	}
	if first.Migrated != 1 || first.Rounds != 1 || first.Remaining != 1 {
		t.Fatalf("Rebalance() = %+v, want one move within the batch and one pending move", first)
	}
	if got := ring.ShardCount(); got != 12 {
		t.Fatalf("ShardCount() after the move = %d, want 12", got)
	}
	if got := ring.Overloaded(); !slices.Equal(got, []string{"n1"}) {
		t.Fatalf("Overloaded() = %v, want the first node still over its quota", got)
	}
	second, err := ring.Rebalance(ring.Generation())
	if err != nil {
		t.Fatalf("Rebalance again: %v", err)
	}
	if second.Migrated != 1 || second.Remaining != 0 {
		t.Fatalf("second Rebalance = %+v, want the excess cleared", second)
	}
	if got := ring.Overloaded(); len(got) != 0 {
		t.Fatalf("Overloaded() = %v, want no node over its quota", got)
	}
	if got := ring.ShardCount(); got != 12 {
		t.Fatalf("ShardCount() = %d, want 12", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMigrationPlanIsTwoPhase(t *testing.T) {
	ring := newRing(t)
	mustAddNode(t, ring, "n1")
	mustAddNode(t, ring, "n2")
	mustPlace(t, ring, "s1", "n1")
	mustPlace(t, ring, "s2", "n1")
	mustPlace(t, ring, "s3", "n1")
	generation := ring.Generation()
	plan, err := ring.BeginMigration("s2", "n2", generation)
	if err != nil {
		t.Fatalf("BeginMigration(s2, n2): %v", err)
	}
	if plan.Shard != "s2" || plan.From != "n1" || plan.To != "n2" || plan.Generation != generation {
		t.Fatalf("BeginMigration(s2, n2) = %+v, want a move from the first to the second node", plan)
	}
	if got := ring.Generation(); got != generation {
		t.Fatalf("Generation() after Begin = %d, want %d", got, generation)
	}
	mustPlace(t, ring, "s9", "n1")
	if _, err := ring.CommitMigration(plan.ID, ring.Generation()); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitMigration after a placement = %v, want ErrStaleGeneration", err)
	}
	if got := ring.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() after a rejected commit = %d, want the plan to stay open", got)
	}
	if err := ring.AbortMigration(plan.ID); err != nil {
		t.Fatalf("AbortMigration(%d): %v", plan.ID, err)
	}
	if got := ring.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after Abort = %d, want 0", got)
	}
	if _, err := ring.BeginMigration("s2", "n2", generation); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("BeginMigration with an old generation = %v, want ErrStaleGeneration", err)
	}
	fresh, err := ring.BeginMigration("s2", "n2", ring.Generation())
	if err != nil {
		t.Fatalf("BeginMigration on the current generation: %v", err)
	}
	report, err := ring.CommitMigration(fresh.ID, ring.Generation())
	if err != nil {
		t.Fatalf("CommitMigration(%d): %v", fresh.ID, err)
	}
	if report.Migrated != 1 || report.Remaining != 0 {
		t.Fatalf("CommitMigration = %+v, want one moved shard and no pending move", report)
	}
	if view, ok := ring.Route("s2"); !ok || view.Node != "n2" {
		t.Fatalf("Route(s2) = %+v/%v, want the second node", view, ok)
	}
	if got, ok := ring.Node("n1"); !ok || got.Shards != 3 {
		t.Fatalf("Node(n1) after the move = %+v/%v, want three shards", got, ok)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyIdentifiersAndUnknownNodes(t *testing.T) {
	ring := newRing(t)
	if _, err := ring.AddNode(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddNode with an empty name = %v, want ErrArgument", err)
	}
	mustAddNode(t, ring, "n1")
	if _, err := ring.Place("", "n1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Place with an empty shard = %v, want ErrArgument", err)
	}
	if _, err := ring.Place("s1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Place with an empty node = %v, want ErrArgument", err)
	}
	if _, err := ring.Migrate("s9", "n1", ring.Generation()); !errors.Is(err, impl.ErrShardNotFound) {
		t.Fatalf("Migrate of a missing shard = %v, want ErrShardNotFound", err)
	}
	mustPlace(t, ring, "s1", "n1")
	if _, err := ring.Migrate("s1", "n9", ring.Generation()); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Migrate to a missing node = %v, want ErrNodeNotFound", err)
	}
	if got := ring.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadMigrationTargets(t *testing.T) {
	ring := newRing(t)
	mustAddNode(t, ring, "n1")
	mustAddNode(t, ring, "n2")
	mustAddNode(t, ring, "n3")
	for i := 0; i < 6; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n1")
	}
	for i := 6; i < 9; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n2")
	}
	generation := ring.Generation()
	if _, err := ring.BeginMigration("s00", "n9", generation); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("BeginMigration to a missing node = %v, want ErrNodeNotFound", err)
	}
	if _, err := ring.BeginMigration("s99", "n3", generation); !errors.Is(err, impl.ErrShardNotFound) {
		t.Fatalf("BeginMigration of a missing shard = %v, want ErrShardNotFound", err)
	}
	if _, err := ring.BeginMigration("s06", "n2", generation); !errors.Is(err, impl.ErrSameNode) {
		t.Fatalf("BeginMigration to the same node = %v, want ErrSameNode", err)
	}
	if _, err := ring.BeginMigration("s06", "n1", generation); !errors.Is(err, impl.ErrNodeQuota) {
		t.Fatalf("BeginMigration to a full node = %v, want ErrNodeQuota", err)
	}
	if _, err := ring.BeginMigration("s06", "n3", generation+5); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("BeginMigration with a foreign generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := ring.CommitMigration(99, generation); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("CommitMigration(99) = %v, want ErrNoPlan", err)
	}
	if err := ring.AbortMigration(99); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("AbortMigration(99) = %v, want ErrNoPlan", err)
	}
	if got := ring.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := ring.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateNodesAndShards(t *testing.T) {
	ring := newRing(t)
	mustAddNode(t, ring, "n1")
	if _, err := ring.AddNode("n1"); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("AddNode twice = %v, want ErrNodeExists", err)
	}
	mustPlace(t, ring, "s1", "n1")
	if _, err := ring.Place("s1", "n1"); !errors.Is(err, impl.ErrShardExists) {
		t.Fatalf("Place twice = %v, want ErrShardExists", err)
	}
	if _, err := ring.Place("s2", "n9"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Place on a missing node = %v, want ErrNodeNotFound", err)
	}
	if got := ring.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestShardQuotaRejectsExtraPlacements(t *testing.T) {
	cfg := testConfig()
	cfg.MaxShards = 20
	ring := impl.NewShardRebalanceQuota(cfg)
	mustAddNode(t, ring, "n1")
	for i := 0; i < 20; i++ {
		mustPlace(t, ring, fmt.Sprintf("s%02d", i), "n1")
	}
	if _, err := ring.Place("s20", "n1"); !errors.Is(err, impl.ErrFull) {
		t.Fatalf("Place past the shard budget = %v, want ErrFull", err)
	}
	if got := ring.ShardCount(); got != 20 {
		t.Fatalf("ShardCount() = %d, want 20", got)
	}
	if got := ring.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestNodeQuotaRejectsExtraNodes(t *testing.T) {
	cfg := testConfig()
	cfg.MaxNodes = 3
	ring := impl.NewShardRebalanceQuota(cfg)
	for i := 1; i <= 3; i++ {
		mustAddNode(t, ring, fmt.Sprintf("n%d", i))
	}
	if _, err := ring.AddNode("n4"); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("AddNode past the node budget = %v, want ErrNodeLimit", err)
	}
	if got := ring.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() = %d, want 3", got)
	}
	if got := ring.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsRing(t *testing.T) {
	source := newRing(t)
	for i := 1; i <= 3; i++ {
		mustAddNode(t, source, fmt.Sprintf("n%d", i))
	}
	for i := 0; i < 12; i++ {
		mustPlace(t, source, fmt.Sprintf("s%02d", i), fmt.Sprintf("n%d", i%3+1))
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewShardRebalanceQuota(impl.Config{
		MaxShards:    200,
		MaxNodes:     8,
		MaxPerNode:   10,
		MigrateBatch: 3,
		MaxScan:      48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.NodeCount(); got != 3 {
		t.Fatalf("NodeCount() after restore = %d, want 3", got)
	}
	if got := fresh.ShardCount(); got != 12 {
		t.Fatalf("ShardCount() after restore = %d, want 12", got)
	}
	table := slices.Clone(fresh.RouteTable())
	slices.SortFunc(table, func(a, b impl.RouteView) int {
		if a.Shard < b.Shard {
			return -1
		}
		if a.Shard > b.Shard {
			return 1
		}
		return 0
	})
	if len(table) != 12 {
		t.Fatalf("RouteTable() after restore has %d entries, want 12", len(table))
	}
	for i, entry := range table {
		if want := fmt.Sprintf("s%02d", i); entry.Shard != want || entry.Node != fmt.Sprintf("n%d", i%3+1) || !entry.Found {
			t.Fatalf("RouteTable()[%d] = %+v, want %s on n%d", i, entry, want, i%3+1)
		}
	}
	wantIDs(t, "NodeShards(n1) after restore", fresh.NodeShards("n1"), []string{"s00", "s03", "s06", "s09"})
	summary := fresh.Summary()
	if summary.Nodes != 3 || summary.Shards != 12 || summary.Overloaded != 0 || summary.Pending != 0 {
		t.Fatalf("Summary() after restore = %+v, want a balanced ring", summary)
	}
	before := fresh.Generation()
	mustPlace(t, fresh, "s99", "n1")
	if view, ok := fresh.Route("s99"); !ok || view.Node != "n1" {
		t.Fatalf("Route(s99) after restore = %+v/%v, want the first node", view, ok)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-ring-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before+1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before+1)
		}
		if got := fresh.ShardCount(); got != 13 {
			t.Fatalf("ShardCount() after rejected payload %d = %d, want 13", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPlacementsOnDistinctShards(t *testing.T) {
	ring := newRing(t)
	nodes := []string{"n1", "n2", "n3"}
	for _, node := range nodes {
		mustAddNode(t, ring, node)
	}
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := ring.Place(fmt.Sprintf("p%02d", id), nodes[id%len(nodes)]); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Place: %v", err)
	}
	if got := ring.ShardCount(); got != workers {
		t.Fatalf("ShardCount() = %d, want %d", got, workers)
	}
	if got := ring.Stats().Placed; got != workers {
		t.Fatalf("Stats().Placed = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		shard := fmt.Sprintf("p%02d", i)
		if view, ok := ring.Route(shard); !ok || view.Node != nodes[i%len(nodes)] {
			t.Fatalf("Route(%s) = %+v/%v, want %s", shard, view, ok, nodes[i%len(nodes)])
		}
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
