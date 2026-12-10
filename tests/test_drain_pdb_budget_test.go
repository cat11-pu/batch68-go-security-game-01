package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-drain-pdb-budget"
)

func testDrainConfig() impl.Config {
	return impl.Config{
		MinAvailable: 4,
		MaxNodes:     8,
		MaxReplicas:  8,
		MaxBatch:     2,
		MaxPlans:     4,
		MaxScan:      32,
	}
}

func newDrainTable(t *testing.T) *impl.DrainPDBBudget {
	t.Helper()
	return impl.NewDrainPDBBudget(testDrainConfig())
}

func mustRegister(t *testing.T, table *impl.DrainPDBBudget, id string, replicas int) impl.NodeView {
	t.Helper()
	view, err := table.RegisterNode(id, replicas)
	if err != nil {
		t.Fatalf("RegisterNode(%s, %d): %v", id, replicas, err)
	}
	return view
}

func mustDrain(t *testing.T, table *impl.DrainPDBBudget, id string, batch int) impl.DrainReceipt {
	t.Helper()
	receipt, err := table.DrainNode(id, batch)
	if err != nil {
		t.Fatalf("DrainNode(%s, %d): %v", id, batch, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustPlan(t *testing.T, table *impl.DrainPDBBudget, node string) impl.EvictionPlan {
	t.Helper()
	plan, err := table.PlanEviction(node)
	if err != nil {
		t.Fatalf("PlanEviction(%s): %v", node, err)
	}
	return plan
}

func mustApply(t *testing.T, table *impl.DrainPDBBudget, plan impl.EvictionPlan) impl.EvictReceipt {
	t.Helper()
	receipt, err := table.ApplyEviction(plan.ID, plan.Generation)
	if err != nil {
		t.Fatalf("ApplyEviction(%d, %d): %v", plan.ID, plan.Generation, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustSchedule(t *testing.T, table *impl.DrainPDBBudget, node string, replica string) impl.ScheduleReceipt {
	t.Helper()
	receipt, err := table.ScheduleReplica(node, replica)
	if err != nil {
		t.Fatalf("ScheduleReplica(%s, %s): %v", node, replica, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewDrainTableReportsEmptyState(t *testing.T) {
	table := impl.NewDrainPDBBudget(testDrainConfig())
	if got := table.Config(); got != testDrainConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDrainConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.MinAvailable(); got != 4 {
		t.Fatalf("MinAvailable() = %d, want 4", got)
	}
	if got := table.NodeCount(); got != 0 {
		t.Fatalf("NodeCount() = %d, want 0", got)
	}
	if got := table.Nodes(); len(got) != 0 {
		t.Fatalf("Nodes() = %v, want none", got)
	}
	if got := table.ReadyNodes(); len(got) != 0 {
		t.Fatalf("ReadyNodes() = %v, want none", got)
	}
	if got := table.DrainingNodes(); len(got) != 0 {
		t.Fatalf("DrainingNodes() = %v, want none", got)
	}
	if got := table.BudgetIndex(); len(got) != 0 {
		t.Fatalf("BudgetIndex() = %+v, want none", got)
	}
	if got := table.TotalAvailable(); got != 0 {
		t.Fatalf("TotalAvailable() = %d, want 0", got)
	}
	if got := table.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := table.Evicted(); len(got) != 0 {
		t.Fatalf("Evicted() = %v, want none", got)
	}
	if view, ok := table.Node("n1"); ok || view.ID != "" {
		t.Fatalf("Node(n1) = %+v/%v, want an unknown node", view, ok)
	}
	if view, ok := table.BudgetFor("n1"); ok || view.Node != "" {
		t.Fatalf("BudgetFor(n1) = %+v/%v, want no budget entry", view, ok)
	}
	if view, ok := table.Plan(1); ok || view.ID != 0 {
		t.Fatalf("Plan(1) = %+v/%v, want an unknown plan", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{MinAvailable: 4}) {
		t.Fatalf("Summary() = %+v, want the minimum bound only", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastDrain(); got.Node != "" || len(got.Evicted) != 0 || got.Revision != 0 {
		t.Fatalf("LastDrain() = %+v, want zero", got)
	}
	if got := table.LastEvict(); got.Node != "" || len(got.Evicted) != 0 || got.Revision != 0 {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if got := table.LastRejoin(); got != (impl.RejoinReport{}) {
		t.Fatalf("LastRejoin() = %+v, want zero", got)
	}
	if got := table.LastSchedule(); got != (impl.ScheduleReceipt{}) {
		t.Fatalf("LastSchedule() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newDrainTable(t)
	mustRegister(t, table, "n1", 3)
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MinAvailable = 0 },
		func(c *impl.Config) { c.MaxNodes = 0 },
		func(c *impl.Config) { c.MaxReplicas = 0 },
		func(c *impl.Config) { c.MaxBatch = 0 },
		func(c *impl.Config) { c.MaxPlans = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		cfg := testDrainConfig()
		patch(&cfg)
		if err := table.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	tight := testDrainConfig()
	tight.MaxReplicas = 2
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the replica count = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testDrainConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	stats := table.Stats()
	if stats.Registered != 1 || stats.Rejected != 7 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one node and seven rejections", stats)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newDrainTable(t)
	first := mustRegister(t, table, "n1", 3)
	wide := impl.Config{
		MinAvailable: 6,
		MaxNodes:     12,
		MaxReplicas:  12,
		MaxBatch:     4,
		MaxPlans:     8,
		MaxScan:      48,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := table.MinAvailable(); got != 6 {
		t.Fatalf("MinAvailable() = %d, want 6", got)
	}
	if view, ok := table.Node("n1"); !ok || view != first {
		t.Fatalf("Node(n1) = %+v/%v, want the registered node kept", view, ok)
	}
	mustRegister(t, table, "n2", 4)
	if got := table.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want configured bounds to leave the revision alone", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterNodesAndBudgetIndex(t *testing.T) {
	table := newDrainTable(t)
	first := mustRegister(t, table, "n1", 3)
	if first != (impl.NodeView{ID: "n1", Replicas: 3, Evicted: 0, State: impl.NodeReady, Epoch: 1, Revision: 1}) {
		t.Fatalf("RegisterNode(n1) = %+v, want three ready replicas at epoch 1", first)
	}
	second := mustRegister(t, table, "n2", 3)
	if second.ID != "n2" || second.Revision != 2 {
		t.Fatalf("RegisterNode(n2) = %+v, want the second node at revision 2", second)
	}
	wantStrings(t, "Nodes()", table.Nodes(), []string{"n1", "n2"})
	if got := table.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() = %d, want 2", got)
	}
	if got := table.ReplicaCount("n1"); got != 3 {
		t.Fatalf("ReplicaCount(n1) = %d, want 3", got)
	}
	if view, ok := table.BudgetFor("n1"); !ok || view != (impl.BudgetView{Node: "n1", Replicas: 3, Evicted: 0, Available: 3, Blocked: false, Epoch: 1}) {
		t.Fatalf("BudgetFor(n1) = %+v/%v, want the fresh budget entry", view, ok)
	}
	if got := table.BudgetIndex(); len(got) != 2 {
		t.Fatalf("BudgetIndex() = %+v, want two entries", got)
	}
	if got := table.TotalAvailable(); got != 6 {
		t.Fatalf("TotalAvailable() = %d, want 6", got)
	}
	wantStrings(t, "ReadyNodes()", table.ReadyNodes(), []string{"n1", "n2"})
	wantStrings(t, "DrainingNodes()", table.DrainingNodes(), nil)
	if got := table.Summary(); got != (impl.Summary{Nodes: 2, Replicas: 6, Evicted: 0, Available: 6, MinAvailable: 4, Draining: 0, Plans: 0, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two ready nodes", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDrainNodeKeepsMinimumAvailable(t *testing.T) {
	table := newDrainTable(t)
	mustRegister(t, table, "n1", 3)
	mustRegister(t, table, "n2", 3)
	first := mustDrain(t, table, "n1", 2)
	first.Scanned = 0
	if len(first.Evicted) != 2 || first.Available != 4 || first.Batch != 2 || first.Revision != 3 {
		t.Fatalf("DrainNode(n1, 2) = %+v, want two replicas evicted at revision 3", first)
	}
	if got := table.LastDrain(); got.Node != "n1" || got.Available != 4 {
		t.Fatalf("LastDrain() = %+v, want the accepted pass", got)
	}
	if view, ok := table.Node("n1"); !ok || view != (impl.NodeView{ID: "n1", Replicas: 3, Evicted: 2, State: impl.NodeDraining, Epoch: 2, Revision: 3}) {
		t.Fatalf("Node(n1) = %+v/%v, want two replicas evicted", view, ok)
	}
	if view, ok := table.BudgetFor("n1"); !ok || view != (impl.BudgetView{Node: "n1", Replicas: 3, Evicted: 2, Available: 1, Blocked: true, Epoch: 2}) {
		t.Fatalf("BudgetFor(n1) = %+v/%v, want the blocked entry", view, ok)
	}
	if got := table.TotalAvailable(); got != 4 {
		t.Fatalf("TotalAvailable() = %d, want the minimum bound", got)
	}
	wantStrings(t, "DrainingNodes()", table.DrainingNodes(), []string{"n1"})
	wantStrings(t, "ReadyNodes()", table.ReadyNodes(), []string{"n2"})
	if got := len(table.Evicted()); got != 2 {
		t.Fatalf("Evicted() = %v, want two replicas", table.Evicted())
	}
	if _, err := table.DrainNode("n2", 1); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("DrainNode at the minimum bound = %v, want ErrBudgetExhausted", err)
	}
	mustSchedule(t, table, "n2", "extra")
	if got := table.TotalAvailable(); got != 5 {
		t.Fatalf("TotalAvailable() after a schedule = %d, want 5", got)
	}
	second := mustDrain(t, table, "n2", 2)
	if len(second.Evicted) != 1 || second.Available != 4 {
		t.Fatalf("DrainNode(n2, 2) = %+v, want a single replica evicted", second)
	}
	stats := table.Stats()
	if stats.Registered != 2 || stats.Drained != 2 || stats.Scheduled != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two drain passes and one rejection", stats)
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlanAndApplyEviction(t *testing.T) {
	table := newDrainTable(t)
	mustRegister(t, table, "n1", 4)
	mustRegister(t, table, "n2", 4)
	aborted := mustPlan(t, table, "n1")
	if aborted != (impl.EvictionPlan{ID: 1, Node: "n1", Targets: 2, Generation: 1}) {
		t.Fatalf("PlanEviction(n1) = %+v, want two targets at generation 1", aborted)
	}
	if got := table.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() after planning = %d, want the plan not to move it", got)
	}
	if err := table.AbortEviction(aborted.ID); err != nil {
		t.Fatalf("AbortEviction(%d): %v", aborted.ID, err)
	}
	if got := table.TotalAvailable(); got != 8 {
		t.Fatalf("TotalAvailable() after abort = %d, want 8", got)
	}
	first := mustPlan(t, table, "n1")
	receipt := mustApply(t, table, first)
	receipt.Scanned = 0
	if receipt.Plan != first.ID || receipt.Node != "n1" || receipt.Available != 6 || receipt.Revision != 4 {
		t.Fatalf("ApplyEviction(%d) = %+v, want two replicas evicted at revision 4", first.ID, receipt)
	}
	if len(receipt.Evicted) != 2 {
		t.Fatalf("ApplyEviction evicted %v, want two replicas", receipt.Evicted)
	}
	if _, err := table.ApplyEviction(first.ID, first.Generation); !errors.Is(err, impl.ErrPlanClosed) {
		t.Fatalf("repeated ApplyEviction = %v, want ErrPlanClosed", err)
	}
	second := mustPlan(t, table, "n2")
	last := mustApply(t, table, second)
	if last.Available != 4 {
		t.Fatalf("ApplyEviction on n2 = %+v, want the minimum bound reached", last)
	}
	stats := table.Stats()
	if stats.Planned != 3 || stats.Applied != 2 || stats.Aborted != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three plans with two applied and one aborted", stats)
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScheduleReplicasOnReadyNodes(t *testing.T) {
	table := newDrainTable(t)
	mustRegister(t, table, "n1", 2)
	mustRegister(t, table, "n2", 2)
	first := mustSchedule(t, table, "n1", "r1")
	first.Scanned = 0
	if first != (impl.ScheduleReceipt{Node: "n1", Replica: "r1", Replicas: 3, Total: 5, Revision: 3}) {
		t.Fatalf("ScheduleReplica(n1, r1) = %+v, want three replicas at revision 3", first)
	}
	if got := table.LastSchedule(); got.Replica != "r1" || got.Total != 5 {
		t.Fatalf("LastSchedule() = %+v, want the accepted replica", got)
	}
	second := mustSchedule(t, table, "n2", "r2")
	if second.Replicas != 3 || second.Total != 6 {
		t.Fatalf("ScheduleReplica(n2, r2) = %+v, want the cluster at 6 replicas", second)
	}
	if got := table.ReplicaCount("n1"); got != 3 {
		t.Fatalf("ReplicaCount(n1) = %d, want 3", got)
	}
	if _, err := table.ScheduleReplica("n1", "r1"); !errors.Is(err, impl.ErrDuplicateReplica) {
		t.Fatalf("repeated replica identifier = %v, want ErrDuplicateReplica", err)
	}
	if _, err := table.ScheduleReplica("n1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("empty replica identifier = %v, want ErrArgument", err)
	}
	if _, err := table.ScheduleReplica("ghost", "r3"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("schedule on an unknown node = %v, want ErrUnknownNode", err)
	}
	stats := table.Stats()
	if stats.Scheduled != 2 || stats.Rejected != 3 || stats.Registered != 2 {
		t.Fatalf("Stats() = %+v, want two schedules and three rejections", stats)
	}
	if got := table.TotalAvailable(); got != 6 {
		t.Fatalf("TotalAvailable() = %d, want 6", got)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadNodesAndArguments(t *testing.T) {
	table := newDrainTable(t)
	if _, err := table.RegisterNode("", 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNode with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterNode("n1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNode with a negative replica count = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterNode("n1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNode with no replicas = %v, want ErrArgument", err)
	}
	mustRegister(t, table, "n1", 3)
	if _, err := table.RegisterNode("n1", 3); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("repeated RegisterNode = %v, want ErrDuplicateNode", err)
	}
	if _, err := table.ScheduleReplica("", "r1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ScheduleReplica with an empty node = %v, want ErrArgument", err)
	}
	if _, err := table.ScheduleReplica("ghost", "r1"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("ScheduleReplica on an unknown node = %v, want ErrUnknownNode", err)
	}
	if _, err := table.ScheduleReplica("n1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ScheduleReplica with an empty replica = %v, want ErrArgument", err)
	}
	if _, err := table.DrainNode("", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DrainNode with an empty node = %v, want ErrArgument", err)
	}
	if _, err := table.DrainNode("ghost", 2); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("DrainNode on an unknown node = %v, want ErrUnknownNode", err)
	}
	if _, err := table.DrainNode("n1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DrainNode with a zero batch = %v, want ErrArgument", err)
	}
	if _, err := table.PlanEviction(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PlanEviction with an empty node = %v, want ErrArgument", err)
	}
	if _, err := table.PlanEviction("ghost"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("PlanEviction on an unknown node = %v, want ErrUnknownNode", err)
	}
	if _, err := table.ApplyEviction(99, 1); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("ApplyEviction of an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if err := table.AbortEviction(99); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortEviction of an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if _, ok := table.Plan(99); ok {
		t.Fatalf("Plan(99) reported an unknown plan")
	}
	stats := table.Stats()
	if stats.Registered != 1 || stats.Rejected != 14 {
		t.Fatalf("Stats() = %+v, want one node and fourteen rejections", stats)
	}
	if got := table.TotalAvailable(); got != 3 {
		t.Fatalf("TotalAvailable() = %d, want the registered replicas only", got)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDrainAndPlanBoundaries(t *testing.T) {
	table := newDrainTable(t)
	mustRegister(t, table, "n1", 3)
	mustRegister(t, table, "n2", 3)
	mustDrain(t, table, "n1", 2)
	if _, err := table.DrainNode("n2", 1); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("DrainNode at the minimum bound = %v, want ErrBudgetExhausted", err)
	}
	if _, err := table.PlanEviction("n2"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("PlanEviction at the minimum bound = %v, want ErrBudgetExhausted", err)
	}
	if _, err := table.PlanEviction("n1"); !errors.Is(err, impl.ErrNodeState) {
		t.Fatalf("PlanEviction on a draining node = %v, want ErrNodeState", err)
	}
	if _, err := table.RejoinNode("ghost", 3); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("RejoinNode on an unknown node = %v, want ErrUnknownNode", err)
	}
	if _, err := table.RejoinNode("n2", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RejoinNode with a negative replica count = %v, want ErrArgument", err)
	}
	stats := table.Stats()
	if stats.Drained != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one drain and five rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPlanAndRejoinStates(t *testing.T) {
	table := newDrainTable(t)
	mustRegister(t, table, "n1", 3)
	mustRegister(t, table, "n2", 3)
	plan := mustPlan(t, table, "n1")
	if err := table.AbortEviction(plan.ID); err != nil {
		t.Fatalf("AbortEviction(%d): %v", plan.ID, err)
	}
	if _, err := table.ApplyEviction(plan.ID, plan.Generation); !errors.Is(err, impl.ErrPlanClosed) {
		t.Fatalf("ApplyEviction after abort = %v, want ErrPlanClosed", err)
	}
	if err := table.AbortEviction(plan.ID); !errors.Is(err, impl.ErrPlanClosed) {
		t.Fatalf("repeated AbortEviction = %v, want ErrPlanClosed", err)
	}
	if _, err := table.RejoinNode("n2", 3); !errors.Is(err, impl.ErrNodeState) {
		t.Fatalf("RejoinNode on a ready node = %v, want ErrNodeState", err)
	}
	if _, err := table.RejoinNode("n1", 3); !errors.Is(err, impl.ErrNodeState) {
		t.Fatalf("RejoinNode on a ready node = %v, want ErrNodeState", err)
	}
	stats := table.Stats()
	if stats.Planned != 1 || stats.Aborted != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one aborted plan and five rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestNodeReplicaAndPlanQuotas(t *testing.T) {
	cfg := impl.Config{
		MinAvailable: 4,
		MaxNodes:     2,
		MaxReplicas:  3,
		MaxBatch:     2,
		MaxPlans:     2,
		MaxScan:      32,
	}
	table := impl.NewDrainPDBBudget(cfg)
	mustRegister(t, table, "n1", 3)
	mustRegister(t, table, "n2", 3)
	if _, err := table.RegisterNode("n3", 3); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("RegisterNode past the node budget = %v, want ErrNodeLimit", err)
	}
	if _, err := table.ScheduleReplica("n1", "extra"); !errors.Is(err, impl.ErrReplicaLimit) {
		t.Fatalf("ScheduleReplica past the node replica budget = %v, want ErrReplicaLimit", err)
	}
	first := mustPlan(t, table, "n1")
	mustPlan(t, table, "n2")
	if _, err := table.PlanEviction("n1"); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("PlanEviction past the plan budget = %v, want ErrPlanLimit", err)
	}
	if err := table.AbortEviction(first.ID); err != nil {
		t.Fatalf("AbortEviction(%d): %v", first.ID, err)
	}
	third := mustPlan(t, table, "n1")
	if third.ID != 3 {
		t.Fatalf("PlanEviction after abort = %+v, want identifier 3", third)
	}
	if got := table.PlanCount(); got != 2 {
		t.Fatalf("PlanCount() = %d, want 2", got)
	}
	stats := table.Stats()
	if stats.Planned != 3 || stats.Aborted != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three plans and three rejections", stats)
	}
	if got := table.TotalAvailable(); got != 6 {
		t.Fatalf("TotalAvailable() = %d, want the plans not to evict anything", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBudgetAndScanBudget(t *testing.T) {
	table := newDrainTable(t)
	mustRegister(t, table, "n1", 3)
	mustRegister(t, table, "n2", 3)
	mustRegister(t, table, "n3", 3)
	first := mustDrain(t, table, "n1", 2)
	second := mustDrain(t, table, "n2", 2)
	third := mustDrain(t, table, "n3", 2)
	if len(first.Evicted) != 2 || len(second.Evicted) != 2 || len(third.Evicted) != 1 {
		t.Fatalf("drain passes evicted %d/%d/%d replicas, want 2/2/1", len(first.Evicted), len(second.Evicted), len(third.Evicted))
	}
	if first.Available != 7 || second.Available != 5 || third.Available != 4 {
		t.Fatalf("drain passes left %d/%d/%d available, want 7/5/4", first.Available, second.Available, third.Available)
	}
	if _, err := table.DrainNode("n1", 2); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("DrainNode with no slack = %v, want ErrBudgetExhausted", err)
	}
	if got := table.TotalAvailable(); got != 4 {
		t.Fatalf("TotalAvailable() = %d, want the minimum bound", got)
	}
	if got := len(table.Evicted()); got != 5 {
		t.Fatalf("Evicted() = %v, want five replicas", table.Evicted())
	}
	wantStrings(t, "DrainingNodes()", table.DrainingNodes(), []string{"n1", "n2", "n3"})
	wantStrings(t, "ReadyNodes()", table.ReadyNodes(), nil)
	index := table.BudgetIndex()
	if len(index) != 3 {
		t.Fatalf("BudgetIndex() = %+v, want three entries", index)
	}
	total := 0
	for _, entry := range index {
		total += entry.Available
	}
	if total != 4 {
		t.Fatalf("BudgetIndex() available sum = %d, want 4", total)
	}
	stats := table.Stats()
	if stats.Drained != 3 || stats.Rejected != 1 || stats.Evicted != 5 || stats.Available != 4 {
		t.Fatalf("Stats() = %+v, want three drain passes", stats)
	}
	if got := table.Summary(); got != (impl.Summary{Nodes: 3, Replicas: 9, Evicted: 5, Available: 4, MinAvailable: 4, Draining: 3, Plans: 0, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want three partly drained nodes", got)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsDrain(t *testing.T) {
	source := newDrainTable(t)
	mustRegister(t, source, "n1", 3)
	mustRegister(t, source, "n2", 3)
	mustDrain(t, source, "n1", 1)
	plan := mustPlan(t, source, "n2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDrainPDBBudget(impl.Config{
		MinAvailable: 4,
		MaxNodes:     12,
		MaxReplicas:  12,
		MaxBatch:     4,
		MaxPlans:     8,
		MaxScan:      48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDrainConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.NodeCount(); got != 2 {
		t.Fatalf("NodeCount() after restore = %d, want 2", got)
	}
	if got := fresh.TotalAvailable(); got != 5 {
		t.Fatalf("TotalAvailable() after restore = %d, want 5", got)
	}
	if view, ok := fresh.BudgetFor("n1"); !ok || view != (impl.BudgetView{Node: "n1", Replicas: 3, Evicted: 1, Available: 2, Blocked: true, Epoch: 2}) {
		t.Fatalf("BudgetFor(n1) after restore = %+v/%v, want the blocked entry", view, ok)
	}
	if view, ok := fresh.BudgetFor("n2"); !ok || view != (impl.BudgetView{Node: "n2", Replicas: 3, Evicted: 0, Available: 3, Blocked: false, Epoch: 1}) {
		t.Fatalf("BudgetFor(n2) after restore = %+v/%v, want the ready entry", view, ok)
	}
	wantStrings(t, "DrainingNodes() after restore", fresh.DrainingNodes(), []string{"n1"})
	if got := fresh.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() after restore = %d, want the open plan", got)
	}
	if view, ok := fresh.Plan(plan.ID); !ok || view != plan {
		t.Fatalf("Plan(%d) after restore = %+v/%v, want %+v", plan.ID, view, ok, plan)
	}
	receipt := mustApply(t, fresh, plan)
	if receipt.Available != 4 || receipt.Revision != 4 {
		t.Fatalf("ApplyEviction after restore = %+v, want the plan applied at revision 4", receipt)
	}
	if got := fresh.TotalAvailable(); got != 4 {
		t.Fatalf("TotalAvailable() after the restored plan = %d, want 4", got)
	}
	stats := fresh.Stats()
	if stats.Registered != 2 || stats.Drained != 1 || stats.Planned != 1 || stats.Applied != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	source := newDrainTable(t)
	mustRegister(t, source, "n1", 3)
	mustDrain(t, source, "n1", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewDrainPDBBudget(testDrainConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-drain-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.TotalAvailable(); got != 2 {
			t.Fatalf("TotalAvailable() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Node("n1"); !ok || view.Evicted != 1 || view.State != impl.NodeDraining {
			t.Fatalf("Node(n1) after rejected payload %d = %+v/%v, want the drained node", i, view, ok)
		}
		if got := fresh.PlanCount(); got != 0 {
			t.Fatalf("PlanCount() after rejected payload %d = %d, want 0", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelDrainsOnDistinctNodes(t *testing.T) {
	table := newDrainTable(t)
	nodes := []string{"n1", "n2", "n3"}
	for _, node := range nodes {
		mustRegister(t, table, node, 3)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(nodes))
	for _, node := range nodes {
		wg.Add(1)
		go func(node string) {
			defer wg.Done()
			if _, err := table.DrainNode(node, 1); err != nil {
				failures <- err
			}
		}(node)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("DrainNode: %v", err)
	}
	if got := table.TotalAvailable(); got != 6 {
		t.Fatalf("TotalAvailable() = %d, want 6", got)
	}
	wantStrings(t, "DrainingNodes()", table.DrainingNodes(), nodes)
	if got := len(table.Evicted()); got != 3 {
		t.Fatalf("Evicted() = %v, want three replicas", table.Evicted())
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	stats := table.Stats()
	if stats.Registered != 3 || stats.Drained != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three distinct drains", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
