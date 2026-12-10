package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-canary-rollout-quota"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxInstances: 40,
		BatchLimit:   10,
		MaxWeight:    100,
		MaxBatches:   4,
		MaxScan:      32,
	}
}

func newLedger(t *testing.T) *impl.CanaryRolloutQuota {
	t.Helper()
	return impl.NewCanaryRolloutQuota(testConfig())
}

func mustInstance(t *testing.T, ledger *impl.CanaryRolloutQuota, instance string) impl.InstanceView {
	t.Helper()
	view, err := ledger.RegisterInstance(instance)
	if err != nil {
		t.Fatalf("RegisterInstance(%s): %v", instance, err)
	}
	return view
}

func mustRelease(t *testing.T, ledger *impl.CanaryRolloutQuota, instances []string, weight int, epoch uint64) impl.RolloutReport {
	t.Helper()
	report, err := ledger.Release(instances, weight, epoch)
	if err != nil {
		t.Fatalf("Release(%v, %d, %d): %v", instances, weight, epoch, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mustBegin(t *testing.T, ledger *impl.CanaryRolloutQuota, instances []string, weight int, epoch uint64) impl.RolloutPlan {
	t.Helper()
	plan, err := ledger.BeginBatch(instances, weight, epoch)
	if err != nil {
		t.Fatalf("BeginBatch(%v, %d, %d): %v", instances, weight, epoch, err)
	}
	return plan
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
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

func sortedTraffic(in []impl.TrafficView) []impl.TrafficView {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b impl.TrafficView) int {
		if a.Instance < b.Instance {
			return -1
		}
		if a.Instance > b.Instance {
			return 1
		}
		return 0
	})
	return out
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewCanaryRolloutQuota(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if got := ledger.Epoch(); got != 1 {
		t.Fatalf("Epoch() = %d, want 1", got)
	}
	if got := ledger.InstanceCount(); got != 0 {
		t.Fatalf("InstanceCount() = %d, want 0", got)
	}
	if got := ledger.Instances(); len(got) != 0 {
		t.Fatalf("Instances() = %v, want none", got)
	}
	if got := ledger.Released(); len(got) != 0 {
		t.Fatalf("Released() = %v, want none", got)
	}
	if got := ledger.ReleasedCount(); got != 0 {
		t.Fatalf("ReleasedCount() = %d, want 0", got)
	}
	if got := ledger.Pending(); len(got) != 0 {
		t.Fatalf("Pending() = %v, want none", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if got := ledger.TotalWeight(); got != 0 {
		t.Fatalf("TotalWeight() = %d, want 0", got)
	}
	if got := ledger.Traffic(); len(got) != 0 {
		t.Fatalf("Traffic() = %v, want none", got)
	}
	if got := ledger.OverLimit(); got != 0 {
		t.Fatalf("OverLimit() = %d, want 0", got)
	}
	if view, ok := ledger.Instance("i1"); ok || view.Instance != "" {
		t.Fatalf("Instance(i1) = %+v/%v, want an unknown instance", view, ok)
	}
	if got, ok := ledger.Weight("i1"); ok || got != 0 {
		t.Fatalf("Weight(i1) = %d/%v, want a miss", got, ok)
	}
	if got := ledger.BatchCount(); got != 0 {
		t.Fatalf("BatchCount() = %d, want 0", got)
	}
	if got := ledger.Batches(); len(got) != 0 {
		t.Fatalf("Batches() = %v, want none", got)
	}
	if got := ledger.CommittedBatches(); len(got) != 0 {
		t.Fatalf("CommittedBatches() = %v, want none", got)
	}
	if plan, ok := ledger.Batch(1); ok || plan.ID != 0 {
		t.Fatalf("Batch(1) = %+v/%v, want no batch", plan, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Instances: 0, Released: 0, Pending: 0, Batches: 0, Over: 0, Epoch: 1, Revision: 0}) {
		t.Fatalf("Summary() = %+v, want an empty ledger at epoch 1", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastRollout(); got != (impl.RolloutReport{}) {
		t.Fatalf("LastRollout() = %+v, want zero", got)
	}
	if got := ledger.LastRollback(); got != (impl.RollbackReport{}) {
		t.Fatalf("LastRollback() = %+v, want zero", got)
	}
	if got := ledger.LastEpoch(); got != (impl.EpochView{}) {
		t.Fatalf("LastEpoch() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	mustInstance(t, ledger, "i1")
	mustRelease(t, ledger, []string{"i1"}, 10, 1)
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want 2", got)
	}
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxInstances = 0 },
		func(c *impl.Config) { c.BatchLimit = 0 },
		func(c *impl.Config) { c.MaxWeight = 0 },
		func(c *impl.Config) { c.MaxBatches = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() after rejected bounds = %d, want 2", got)
	}
	if got := ledger.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureShrinksBatchLimit(t *testing.T) {
	ledger := newLedger(t)
	instances := []string{"i1", "i2", "i3", "i4", "i5", "i6", "i7", "i8"}
	for _, instance := range instances {
		mustInstance(t, ledger, instance)
	}
	report := mustRelease(t, ledger, instances, 10, 1)
	report.Scanned = 0
	if report != (impl.RolloutReport{ID: 1, Instances: 8, Weight: 10, Epoch: 1, Released: 8, Total: 8, Revision: 9}) {
		t.Fatalf("Release(eight instances) = %+v, want eight released at revision 9", report)
	}
	tight := testConfig()
	tight.BatchLimit = 5
	if err := ledger.Configure(tight); err != nil {
		t.Fatalf("Configure(%+v): %v", tight, err)
	}
	if got := ledger.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := ledger.ReleasedCount(); got != 8 {
		t.Fatalf("ReleasedCount() after the shrink = %d, want 8", got)
	}
	if got := ledger.OverLimit(); got != 8 {
		t.Fatalf("OverLimit() after the shrink = %d, want 8", got)
	}
	if got := ledger.TotalWeight(); got != 80 {
		t.Fatalf("TotalWeight() after the shrink = %d, want 80", got)
	}
	mustInstance(t, ledger, "i9")
	mustInstance(t, ledger, "i10")
	second := mustRelease(t, ledger, []string{"i9", "i10"}, 10, 1)
	second.Scanned = 0
	if second != (impl.RolloutReport{ID: 2, Instances: 2, Weight: 10, Epoch: 1, Released: 10, Total: 10, Revision: 12}) {
		t.Fatalf("Release(i9, i10) = %+v, want the small batch accepted at revision 12", second)
	}
	if got := ledger.OverLimit(); got != 8 {
		t.Fatalf("OverLimit() after the second batch = %d, want 8", got)
	}
	wide := testConfig()
	wide.BatchLimit = 20
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.OverLimit(); got != 0 {
		t.Fatalf("OverLimit() after widening = %d, want 0", got)
	}
	if got := ledger.Revision(); got != 12 {
		t.Fatalf("Revision() = %d, want configures to leave it at 12", got)
	}
	if got := ledger.Stats().Released; got != 10 {
		t.Fatalf("Stats().Released = %d, want 10", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseSetsTraffic(t *testing.T) {
	ledger := newLedger(t)
	for _, instance := range []string{"i1", "i2", "i3", "i4"} {
		mustInstance(t, ledger, instance)
	}
	report := mustRelease(t, ledger, []string{"i1", "i2"}, 25, 1)
	report.Scanned = 0
	if report != (impl.RolloutReport{ID: 1, Instances: 2, Weight: 25, Epoch: 1, Released: 2, Total: 4, Revision: 5}) {
		t.Fatalf("Release(i1, i2) = %+v, want two instances at revision 5", report)
	}
	if got, ok := ledger.Instance("i1"); !ok || got != (impl.InstanceView{Instance: "i1", Released: true, Weight: 25, Epoch: 1, Revision: 5}) {
		t.Fatalf("Instance(i1) = %+v/%v, want the released view", got, ok)
	}
	if got, ok := ledger.Weight("i1"); !ok || got != 25 {
		t.Fatalf("Weight(i1) = %d/%v, want 25", got, ok)
	}
	wantIDs(t, "Released()", ledger.Released(), []string{"i1", "i2"})
	wantIDs(t, "Pending()", ledger.Pending(), []string{"i3", "i4"})
	if got := ledger.ReleasedCount(); got != 2 {
		t.Fatalf("ReleasedCount() = %d, want 2", got)
	}
	if got := ledger.PendingCount(); got != 2 {
		t.Fatalf("PendingCount() = %d, want 2", got)
	}
	if got := ledger.TotalWeight(); got != 50 {
		t.Fatalf("TotalWeight() = %d, want 50", got)
	}
	wantTraffic := []impl.TrafficView{{Instance: "i1", Weight: 25, Epoch: 1}, {Instance: "i2", Weight: 25, Epoch: 1}}
	if got := sortedTraffic(ledger.Traffic()); !slices.Equal(got, wantTraffic) {
		t.Fatalf("Traffic() = %+v, want %+v", got, wantTraffic)
	}
	if got := ledger.Summary(); got != (impl.Summary{Instances: 4, Released: 2, Pending: 2, Batches: 0, Over: 0, Epoch: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two released over four instances", got)
	}
	stats := ledger.Stats()
	if stats.Registered != 4 || stats.Released != 2 || stats.Instances != 4 || stats.ReleasedCount != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four registrations and two releases", stats)
	}
	lastRollout := ledger.LastRollout()
	lastRollout.Scanned = 0
	if lastRollout != report {
		t.Fatalf("LastRollout() = %+v, want %+v", lastRollout, report)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceEpochAndRelease(t *testing.T) {
	ledger := newLedger(t)
	mustInstance(t, ledger, "i1")
	mustInstance(t, ledger, "i2")
	mustRelease(t, ledger, []string{"i1"}, 20, 1)
	view, err := ledger.AdvanceEpoch(2)
	if err != nil {
		t.Fatalf("AdvanceEpoch(2): %v", err)
	}
	if view != (impl.EpochView{Epoch: 2, Revision: 4}) {
		t.Fatalf("AdvanceEpoch(2) = %+v, want epoch 2 at revision 4", view)
	}
	if got := ledger.Epoch(); got != 2 {
		t.Fatalf("Epoch() = %d, want 2", got)
	}
	report := mustRelease(t, ledger, []string{"i2"}, 30, 2)
	report.Scanned = 0
	if report != (impl.RolloutReport{ID: 2, Instances: 1, Weight: 30, Epoch: 2, Released: 2, Total: 2, Revision: 5}) {
		t.Fatalf("Release(i2) at epoch 2 = %+v, want the second instance at revision 5", report)
	}
	if got, ok := ledger.Instance("i2"); !ok || got.Weight != 30 || got.Epoch != 2 {
		t.Fatalf("Instance(i2) = %+v/%v, want weight 30 at epoch 2", got, ok)
	}
	if got := ledger.TotalWeight(); got != 50 {
		t.Fatalf("TotalWeight() = %d, want 50", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Instances: 2, Released: 2, Pending: 0, Batches: 0, Over: 0, Epoch: 2, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want the second epoch", got)
	}
	stats := ledger.Stats()
	if stats.Epochs != 1 || stats.Released != 2 || stats.Epoch != 2 {
		t.Fatalf("Stats() = %+v, want one epoch advance and two releases", stats)
	}
	lastEpoch := ledger.LastEpoch()
	if lastEpoch != view {
		t.Fatalf("LastEpoch() = %+v, want %+v", lastEpoch, view)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseRolloutCommit(t *testing.T) {
	ledger := newLedger(t)
	mustInstance(t, ledger, "i1")
	mustInstance(t, ledger, "i2")
	plan := mustBegin(t, ledger, []string{"i1"}, 10, 1)
	wantPlan := impl.RolloutPlan{ID: 1, Instances: []string{"i1"}, Weight: 10, Epoch: 1, Committed: false, Revision: 2}
	if plan.ID != wantPlan.ID || plan.Weight != wantPlan.Weight || plan.Epoch != wantPlan.Epoch || plan.Committed || plan.Revision != wantPlan.Revision || !slices.Equal(plan.Instances, wantPlan.Instances) {
		t.Fatalf("BeginBatch = %+v, want %+v", plan, wantPlan)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() after Begin = %d, want 2", got)
	}
	if got := ledger.BatchCount(); got != 1 {
		t.Fatalf("BatchCount() = %d, want 1", got)
	}
	if got := ledger.Batches(); len(got) != 1 || got[0].ID != plan.ID {
		t.Fatalf("Batches() = %+v, want the open plan", got)
	}
	if got, ok := ledger.Batch(plan.ID); !ok || got.Committed || got.Weight != 10 {
		t.Fatalf("Batch(1) = %+v/%v, want the open plan", got, ok)
	}
	report, err := ledger.CommitBatch(plan.ID, 1)
	if err != nil {
		t.Fatalf("CommitBatch(%d, 1): %v", plan.ID, err)
	}
	checkScanned(t, report.Scanned, testConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.RolloutReport{ID: 1, Instances: 1, Weight: 10, Epoch: 1, Released: 1, Total: 2, Revision: 3}) {
		t.Fatalf("CommitBatch(1, 1) = %+v, want one release at revision 3", report)
	}
	if got := ledger.BatchCount(); got != 0 {
		t.Fatalf("BatchCount() after Commit = %d, want 0", got)
	}
	committed := ledger.CommittedBatches()
	if len(committed) != 1 || !committed[0].Committed || committed[0].Revision != 3 {
		t.Fatalf("CommittedBatches() = %+v, want one committed batch at revision 3", committed)
	}
	second := mustBegin(t, ledger, []string{"i2"}, 20, 1)
	if second.ID != 2 {
		t.Fatalf("BeginBatch again = %+v, want batch 2", second)
	}
	if err := ledger.AbortBatch(second.ID); err != nil {
		t.Fatalf("AbortBatch(%d): %v", second.ID, err)
	}
	if got := ledger.BatchCount(); got != 0 {
		t.Fatalf("BatchCount() after Abort = %d, want 0", got)
	}
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() after Abort = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRollbackClearsTraffic(t *testing.T) {
	ledger := newLedger(t)
	mustInstance(t, ledger, "i1")
	mustInstance(t, ledger, "i2")
	mustRelease(t, ledger, []string{"i1", "i2"}, 20, 1)
	report, err := ledger.Rollback("i1", 1)
	if err != nil {
		t.Fatalf("Rollback(i1, 1): %v", err)
	}
	checkScanned(t, report.Scanned, testConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.RollbackReport{Instance: "i1", Epoch: 1, Released: 1, Weight: 0, Revision: 4}) {
		t.Fatalf("Rollback(i1, 1) = %+v, want one instance released at revision 4", report)
	}
	if got, ok := ledger.Instance("i1"); !ok || got.Released || got.Weight != 0 || got.Epoch != 0 || got.Revision != 4 {
		t.Fatalf("Instance(i1) after Rollback = %+v/%v, want it cleared", got, ok)
	}
	if got, ok := ledger.Weight("i1"); ok || got != 0 {
		t.Fatalf("Weight(i1) after Rollback = %d/%v, want a miss", got, ok)
	}
	if got := ledger.TotalWeight(); got != 20 {
		t.Fatalf("TotalWeight() = %d, want 20", got)
	}
	if got := ledger.ReleasedCount(); got != 1 {
		t.Fatalf("ReleasedCount() = %d, want 1", got)
	}
	wantIDs(t, "Pending()", ledger.Pending(), []string{"i1"})
	if _, err := ledger.Rollback("i1", 1); !errors.Is(err, impl.ErrNotReleased) {
		t.Fatalf("repeated Rollback = %v, want ErrNotReleased", err)
	}
	if got := ledger.Stats().RolledBack; got != 1 {
		t.Fatalf("Stats().RolledBack = %d, want 1", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownInstances(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.RegisterInstance(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterInstance with an empty instance = %v, want ErrArgument", err)
	}
	mustInstance(t, ledger, "i1")
	if _, err := ledger.Release(nil, 10, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Release without instances = %v, want ErrArgument", err)
	}
	if _, err := ledger.Release([]string{"i9"}, 10, 1); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("Release of a missing instance = %v, want ErrInstanceNotFound", err)
	}
	if _, err := ledger.Release([]string{"i1"}, 0, 1); !errors.Is(err, impl.ErrWeight) {
		t.Fatalf("Release with a zero weight = %v, want ErrWeight", err)
	}
	if _, err := ledger.Release([]string{"i1"}, 101, 1); !errors.Is(err, impl.ErrWeight) {
		t.Fatalf("Release above the weight budget = %v, want ErrWeight", err)
	}
	if _, err := ledger.BeginBatch([]string{"i1"}, 10, 9); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("BeginBatch under a future epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := ledger.CommitBatch(99, 1); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("CommitBatch(99) = %v, want ErrPlanNotFound", err)
	}
	if err := ledger.AbortBatch(99); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("AbortBatch(99) = %v, want ErrPlanNotFound", err)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := ledger.Revision(); got != 1 {
		t.Fatalf("Revision() = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateAndReleasedInstances(t *testing.T) {
	ledger := newLedger(t)
	mustInstance(t, ledger, "i1")
	if _, err := ledger.RegisterInstance("i1"); !errors.Is(err, impl.ErrInstanceExists) {
		t.Fatalf("RegisterInstance twice = %v, want ErrInstanceExists", err)
	}
	mustInstance(t, ledger, "i2")
	mustRelease(t, ledger, []string{"i1"}, 10, 1)
	if _, err := ledger.Release([]string{"i1"}, 10, 1); !errors.Is(err, impl.ErrAlreadyReleased) {
		t.Fatalf("repeated Release = %v, want ErrAlreadyReleased", err)
	}
	if _, err := ledger.Rollback("i2", 1); !errors.Is(err, impl.ErrNotReleased) {
		t.Fatalf("Rollback of an unreleased instance = %v, want ErrNotReleased", err)
	}
	if _, err := ledger.BeginBatch([]string{"i1", "i2"}, 10, 1); !errors.Is(err, impl.ErrAlreadyReleased) {
		t.Fatalf("BeginBatch with a released instance = %v, want ErrAlreadyReleased", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBatchAboveLimit(t *testing.T) {
	cfg := testConfig()
	cfg.BatchLimit = 2
	ledger := impl.NewCanaryRolloutQuota(cfg)
	for _, instance := range []string{"i1", "i2", "i3"} {
		mustInstance(t, ledger, instance)
	}
	if _, err := ledger.Release([]string{"i1", "i2", "i3"}, 10, 1); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("Release above the batch limit = %v, want ErrBatchLimit", err)
	}
	if _, err := ledger.BeginBatch([]string{"i1", "i2", "i3"}, 10, 1); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("BeginBatch above the batch limit = %v, want ErrBatchLimit", err)
	}
	if got := ledger.ReleasedCount(); got != 0 {
		t.Fatalf("ReleasedCount() = %d, want 0", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInstanceQuotaRejectsExtra(t *testing.T) {
	cfg := testConfig()
	cfg.MaxInstances = 3
	ledger := impl.NewCanaryRolloutQuota(cfg)
	for _, instance := range []string{"i1", "i2", "i3"} {
		mustInstance(t, ledger, instance)
	}
	if _, err := ledger.RegisterInstance("i4"); !errors.Is(err, impl.ErrInstanceLimit) {
		t.Fatalf("RegisterInstance past the budget = %v, want ErrInstanceLimit", err)
	}
	if got := ledger.InstanceCount(); got != 3 {
		t.Fatalf("InstanceCount() = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlanQuotaRejectsExtra(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBatches = 2
	ledger := impl.NewCanaryRolloutQuota(cfg)
	for _, instance := range []string{"i1", "i2", "i3"} {
		mustInstance(t, ledger, instance)
	}
	first := mustBegin(t, ledger, []string{"i1"}, 10, 1)
	mustBegin(t, ledger, []string{"i2"}, 10, 1)
	if _, err := ledger.BeginBatch([]string{"i3"}, 10, 1); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginBatch past the plan budget = %v, want ErrPlanLimit", err)
	}
	if err := ledger.AbortBatch(first.ID); err != nil {
		t.Fatalf("AbortBatch(%d): %v", first.ID, err)
	}
	mustBegin(t, ledger, []string{"i3"}, 10, 1)
	if got := ledger.BatchCount(); got != 2 {
		t.Fatalf("BatchCount() = %d, want 2", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	mustInstance(t, source, "a")
	mustInstance(t, source, "b")
	mustInstance(t, source, "c")
	mustRelease(t, source, []string{"a"}, 10, 1)
	if _, err := source.AdvanceEpoch(2); err != nil {
		t.Fatalf("AdvanceEpoch(2): %v", err)
	}
	mustBegin(t, source, []string{"b", "c"}, 20, 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewCanaryRolloutQuota(impl.Config{
		MaxInstances: 80,
		BatchLimit:   20,
		MaxWeight:    100,
		MaxBatches:   8,
		MaxScan:      48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Revision(); got != 5 {
		t.Fatalf("Revision() after restore = %d, want 5", got)
	}
	if got := fresh.Epoch(); got != 2 {
		t.Fatalf("Epoch() after restore = %d, want 2", got)
	}
	if got := fresh.InstanceCount(); got != 3 {
		t.Fatalf("InstanceCount() after restore = %d, want 3", got)
	}
	if got := fresh.ReleasedCount(); got != 1 {
		t.Fatalf("ReleasedCount() after restore = %d, want 1", got)
	}
	if got, ok := fresh.Weight("a"); !ok || got != 10 {
		t.Fatalf("Weight(a) after restore = %d/%v, want 10", got, ok)
	}
	if got := fresh.BatchCount(); got != 1 {
		t.Fatalf("BatchCount() after restore = %d, want 1", got)
	}
	plan, ok := fresh.Batch(2)
	if !ok || plan.Weight != 20 || plan.Epoch != 2 || plan.Committed || plan.Revision != 5 || !slices.Equal(plan.Instances, []string{"b", "c"}) {
		t.Fatalf("Batch(2) after restore = %+v/%v, want the open plan", plan, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Instances: 3, Released: 1, Pending: 2, Batches: 1, Over: 0, Epoch: 2, Revision: 5}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	report, err := fresh.CommitBatch(plan.ID, 2)
	if err != nil {
		t.Fatalf("CommitBatch(%d, 2) after restore: %v", plan.ID, err)
	}
	checkScanned(t, report.Scanned, testConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.RolloutReport{ID: 2, Instances: 2, Weight: 20, Epoch: 2, Released: 3, Total: 3, Revision: 6}) {
		t.Fatalf("CommitBatch after restore = %+v, want three released at revision 6", report)
	}
	if got := fresh.TotalWeight(); got != 50 {
		t.Fatalf("TotalWeight() after restore and commit = %d, want 50", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newLedger(t)
	mustInstance(t, ledger, "i1")
	mustRelease(t, ledger, []string{"i1"}, 10, 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-rollout-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Revision(); got != 2 {
			t.Fatalf("Revision() after rejected payload %d = %d, want 2", i, got)
		}
		if got := ledger.ReleasedCount(); got != 1 {
			t.Fatalf("ReleasedCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got, ok := ledger.Weight("i1"); !ok || got != 10 {
			t.Fatalf("Weight(i1) after rejected payload %d = %d/%v, want 10", i, got, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelReleasesOnDistinctInstances(t *testing.T) {
	ledger := newLedger(t)
	const instances = 20
	for i := 0; i < instances; i++ {
		mustInstance(t, ledger, fmt.Sprintf("i%02d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, instances)
	for i := 0; i < instances; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := ledger.Release([]string{fmt.Sprintf("i%02d", id)}, 5, 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Release: %v", err)
	}
	if got := ledger.ReleasedCount(); got != instances {
		t.Fatalf("ReleasedCount() = %d, want %d", got, instances)
	}
	if got := ledger.TotalWeight(); got != 100 {
		t.Fatalf("TotalWeight() = %d, want 100", got)
	}
	if got := ledger.Revision(); got != 40 {
		t.Fatalf("Revision() = %d, want 40", got)
	}
	if got := len(ledger.CommittedBatches()); got != instances {
		t.Fatalf("CommittedBatches() has %d entries, want %d", got, instances)
	}
	for i := 0; i < instances; i++ {
		instance := fmt.Sprintf("i%02d", i)
		if got, ok := ledger.Weight(instance); !ok || got != 5 {
			t.Fatalf("Weight(%s) = %d/%v, want 5", instance, got, ok)
		}
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
