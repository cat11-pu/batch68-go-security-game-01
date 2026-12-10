package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-runbook-execution-lease"
)

func testRunbookConfig() impl.Config {
	return impl.Config{
		MaxRunbooks: 8,
		MaxSteps:    8,
		MaxLeases:   8,
		MaxScan:     32,
	}
}

func newRunbookTable(t *testing.T) *impl.RunbookExecutionLease {
	t.Helper()
	return impl.NewRunbookExecutionLease(testRunbookConfig())
}

func mustRunbook(t *testing.T, table *impl.RunbookExecutionLease, id string) impl.RunbookView {
	t.Helper()
	view, err := table.DeclareRunbook(id)
	if err != nil {
		t.Fatalf("DeclareRunbook(%s): %v", id, err)
	}
	return view
}

func mustStep(t *testing.T, table *impl.RunbookExecutionLease, runbook string, step string) impl.StepView {
	t.Helper()
	view, err := table.DeclareStep(runbook, step)
	if err != nil {
		t.Fatalf("DeclareStep(%s, %s): %v", runbook, step, err)
	}
	return view
}

func mustAcquire(t *testing.T, table *impl.RunbookExecutionLease, runbook string, executor string) impl.LeaseView {
	t.Helper()
	view, err := table.Acquire(runbook, executor)
	if err != nil {
		t.Fatalf("Acquire(%s, %s): %v", runbook, executor, err)
	}
	return view
}

func mustSubmit(t *testing.T, table *impl.RunbookExecutionLease, id uint64, epoch uint64, step string) impl.StepReceipt {
	t.Helper()
	receipt, err := table.SubmitStep(id, epoch, step)
	if err != nil {
		t.Fatalf("SubmitStep(%d, %d, %s): %v", id, epoch, step, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustComplete(t *testing.T, table *impl.RunbookExecutionLease, id uint64, epoch uint64) impl.CompleteReport {
	t.Helper()
	report, err := table.CompleteRunbook(id, epoch)
	if err != nil {
		t.Fatalf("CompleteRunbook(%d, %d): %v", id, epoch, err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	return report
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

func TestNewRunbookTableReportsEmptyState(t *testing.T) {
	table := impl.NewRunbookExecutionLease(testRunbookConfig())
	if got := table.Config(); got != testRunbookConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRunbookConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.RunbookCount(); got != 0 {
		t.Fatalf("RunbookCount() = %d, want 0", got)
	}
	if got := table.Runbooks(); len(got) != 0 {
		t.Fatalf("Runbooks() = %v, want none", got)
	}
	if got := table.Leases(); len(got) != 0 {
		t.Fatalf("Leases() = %v, want none", got)
	}
	if got := table.ActiveLeases(); len(got) != 0 {
		t.Fatalf("ActiveLeases() = %v, want none", got)
	}
	if view, ok := table.Runbook("r1"); ok || view.ID != "" {
		t.Fatalf("Runbook(r1) = %+v/%v, want an unknown runbook", view, ok)
	}
	if got := table.Steps("r1"); len(got) != 0 {
		t.Fatalf("Steps(r1) = %v, want none", got)
	}
	if view, ok := table.Step("r1", "s1"); ok || view.Step != "" {
		t.Fatalf("Step(r1, s1) = %+v/%v, want an unknown step", view, ok)
	}
	if got := table.PendingSteps("r1"); len(got) != 0 {
		t.Fatalf("PendingSteps(r1) = %v, want none", got)
	}
	if got := table.DoneSteps("r1"); len(got) != 0 {
		t.Fatalf("DoneSteps(r1) = %v, want none", got)
	}
	if got, ok := table.ExecutionGeneration("r1"); ok || got != 0 {
		t.Fatalf("ExecutionGeneration(r1) = %d/%v, want an unknown runbook", got, ok)
	}
	if view, ok := table.Lease("r1"); ok || view.ID != 0 {
		t.Fatalf("Lease(r1) = %+v/%v, want no active lease", view, ok)
	}
	if view, ok := table.LeaseByID(1); ok || view.ID != 0 {
		t.Fatalf("LeaseByID(1) = %+v/%v, want an unknown lease", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastLease(); got != (impl.LeaseView{}) {
		t.Fatalf("LastLease() = %+v, want zero", got)
	}
	if got := table.LastSubmit(); got != (impl.StepReceipt{}) {
		t.Fatalf("LastSubmit() = %+v, want zero", got)
	}
	if got := table.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newRunbookTable(t)
	mustRunbook(t, table, "r1")
	mustStep(t, table, "r1", "s1")
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxRunbooks = 0 },
		func(c *impl.Config) { c.MaxSteps = 0 },
		func(c *impl.Config) { c.MaxLeases = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		cfg := testRunbookConfig()
		patch(&cfg)
		if err := table.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	tight := testRunbookConfig()
	tight.MaxRunbooks = 0
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the runbook count = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testRunbookConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	stats := table.Stats()
	if stats.Declared != 1 || stats.Steps != 1 || stats.Rejected != 5 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one runbook and five rejections", stats)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newRunbookTable(t)
	first := mustRunbook(t, table, "r1")
	wide := impl.Config{
		MaxRunbooks: 12,
		MaxSteps:    12,
		MaxLeases:   12,
		MaxScan:     48,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view, ok := table.Runbook("r1"); !ok || view != first {
		t.Fatalf("Runbook(r1) = %+v/%v, want the declared runbook kept", view, ok)
	}
	mustRunbook(t, table, "r2")
	if got := table.RunbookCount(); got != 2 {
		t.Fatalf("RunbookCount() = %d, want 2", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want configured bounds to leave the revision alone", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeclareRunbookAndSteps(t *testing.T) {
	table := newRunbookTable(t)
	first := mustRunbook(t, table, "r1")
	if first != (impl.RunbookView{ID: "r1", Steps: 0, Done: 0, Pending: 0, Executor: "", Epoch: 0, Revision: 1}) {
		t.Fatalf("DeclareRunbook(r1) = %+v, want an empty runbook at revision 1", first)
	}
	step := mustStep(t, table, "r1", "s1")
	if step != (impl.StepView{Runbook: "r1", Step: "s1", Ordinal: 1, Done: false, Executor: "", Epoch: 0, Revision: 2}) {
		t.Fatalf("DeclareStep(r1, s1) = %+v, want the first pending step", step)
	}
	second := mustStep(t, table, "r1", "s2")
	if second.Ordinal != 2 || second.Revision != 3 {
		t.Fatalf("DeclareStep(r1, s2) = %+v, want ordinal 2 at revision 3", second)
	}
	mustStep(t, table, "r1", "s3")
	view, ok := table.Runbook("r1")
	if !ok || view != (impl.RunbookView{ID: "r1", Steps: 3, Done: 0, Pending: 3, Executor: "", Epoch: 0, Revision: 4}) {
		t.Fatalf("Runbook(r1) = %+v/%v, want three pending steps", view, ok)
	}
	wantStrings(t, "Steps(r1)", table.Steps("r1"), []string{"s1", "s2", "s3"})
	wantStrings(t, "PendingSteps(r1)", table.PendingSteps("r1"), []string{"s1", "s2", "s3"})
	wantStrings(t, "DoneSteps(r1)", table.DoneSteps("r1"), nil)
	if view, ok := table.Step("r1", "s2"); !ok || view != (impl.StepView{Runbook: "r1", Step: "s2", Ordinal: 2, Done: false, Executor: "", Epoch: 0, Revision: 3}) {
		t.Fatalf("Step(r1, s2) = %+v/%v, want the second pending step", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{Runbooks: 1, Steps: 3, Done: 0, Pending: 3, ActiveLeases: 0, Leases: 0, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one runbook with three pending steps", got)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAcquireSubmitAndComplete(t *testing.T) {
	table := newRunbookTable(t)
	mustRunbook(t, table, "r1")
	mustStep(t, table, "r1", "s1")
	mustStep(t, table, "r1", "s2")
	mustStep(t, table, "r1", "s3")
	lease := mustAcquire(t, table, "r1", "alice")
	if lease != (impl.LeaseView{ID: 1, Runbook: "r1", Executor: "alice", State: impl.LeaseActive, Epoch: 1, Steps: 0, Revision: 5}) {
		t.Fatalf("Acquire(r1, alice) = %+v, want the first lease at revision 5", lease)
	}
	if got := table.LastLease(); got != lease {
		t.Fatalf("LastLease() = %+v, want %+v", got, lease)
	}
	first := mustSubmit(t, table, 1, 1, "s1")
	first.Scanned = 0
	if first != (impl.StepReceipt{Lease: 1, Runbook: "r1", Step: "s1", Executor: "alice", Epoch: 1, Done: 1, Pending: 2, Revision: 6}) {
		t.Fatalf("SubmitStep(s1) = %+v, want one done step at revision 6", first)
	}
	mustSubmit(t, table, 1, 1, "s2")
	third := mustSubmit(t, table, 1, 1, "s3")
	third.Scanned = 0
	if third.Done != 3 || third.Pending != 0 || third.Revision != 8 {
		t.Fatalf("SubmitStep(s3) = %+v, want all three steps done at revision 8", third)
	}
	if got := table.LastSubmit(); got.Step != "s3" || got.Done != 3 {
		t.Fatalf("LastSubmit() = %+v, want the last accepted step", got)
	}
	if view, ok := table.Runbook("r1"); !ok || view != (impl.RunbookView{ID: "r1", Steps: 3, Done: 3, Pending: 0, Executor: "alice", Epoch: 1, Revision: 8}) {
		t.Fatalf("Runbook(r1) = %+v/%v, want all steps done", view, ok)
	}
	report := mustComplete(t, table, 1, 1)
	report.Scanned = 0
	if report != (impl.CompleteReport{Lease: 1, Runbook: "r1", Executor: "alice", Epoch: 1, Steps: 3, State: impl.LeaseCompleted, Revision: 9}) {
		t.Fatalf("CompleteRunbook(1) = %+v, want the lease completed at revision 9", report)
	}
	if view, ok := table.Lease("r1"); ok || view.ID != 0 {
		t.Fatalf("Lease(r1) after completion = %+v/%v, want no active lease", view, ok)
	}
	if view, ok := table.LeaseByID(1); !ok || view.State != impl.LeaseCompleted || view.Steps != 3 {
		t.Fatalf("LeaseByID(1) = %+v/%v, want the completed lease", view, ok)
	}
	if view, ok := table.Runbook("r1"); !ok || view.Executor != "" || view.Epoch != 1 {
		t.Fatalf("Runbook(r1) after completion = %+v/%v, want the epoch kept", view, ok)
	}
	stats := table.Stats()
	if stats.Declared != 1 || stats.Steps != 3 || stats.Acquires != 1 || stats.Submits != 3 || stats.Completes != 1 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want one lease and three submissions", stats)
	}
	if got := table.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseAndReacquireMovesTheEpoch(t *testing.T) {
	table := newRunbookTable(t)
	mustRunbook(t, table, "r1")
	mustStep(t, table, "r1", "s1")
	mustStep(t, table, "r1", "s2")
	first := mustAcquire(t, table, "r1", "alice")
	mustSubmit(t, table, first.ID, first.Epoch, "s1")
	if err := table.ReleaseLease(first.ID, first.Epoch); err != nil {
		t.Fatalf("ReleaseLease(%d): %v", first.ID, err)
	}
	if view, ok := table.Lease("r1"); ok || view.ID != 0 {
		t.Fatalf("Lease(r1) after release = %+v/%v, want no active lease", view, ok)
	}
	if view, ok := table.LeaseByID(first.ID); !ok || view.State != impl.LeaseReleased || view.Steps != 1 {
		t.Fatalf("LeaseByID(%d) = %+v/%v, want the released lease", first.ID, view, ok)
	}
	second := mustAcquire(t, table, "r1", "bob")
	if second.ID != 2 || second.Epoch != 2 {
		t.Fatalf("Acquire after release = %+v, want lease 2 at epoch 2", second)
	}
	mustSubmit(t, table, second.ID, second.Epoch, "s2")
	if view, ok := table.Step("r1", "s1"); !ok || view != (impl.StepView{Runbook: "r1", Step: "s1", Ordinal: 1, Done: true, Executor: "alice", Epoch: 1, Revision: 5}) {
		t.Fatalf("Step(r1, s1) = %+v/%v, want the first executor's record", view, ok)
	}
	if view, ok := table.Step("r1", "s2"); !ok || view != (impl.StepView{Runbook: "r1", Step: "s2", Ordinal: 2, Done: true, Executor: "bob", Epoch: 2, Revision: 8}) {
		t.Fatalf("Step(r1, s2) = %+v/%v, want the second executor's record", view, ok)
	}
	wantStrings(t, "DoneSteps(r1)", table.DoneSteps("r1"), []string{"s1", "s2"})
	wantStrings(t, "PendingSteps(r1)", table.PendingSteps("r1"), nil)
	stats := table.Stats()
	if stats.Acquires != 2 || stats.Releases != 1 || stats.Submits != 2 {
		t.Fatalf("Stats() = %+v, want two acquisitions and one release", stats)
	}
	if got := table.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRenewExtendsTheCurrentLease(t *testing.T) {
	table := newRunbookTable(t)
	mustRunbook(t, table, "r1")
	mustStep(t, table, "r1", "s1")
	lease := mustAcquire(t, table, "r1", "alice")
	renewed, err := table.Renew(lease.ID, lease.Epoch)
	if err != nil {
		t.Fatalf("Renew(%d, %d): %v", lease.ID, lease.Epoch, err)
	}
	if renewed != (impl.LeaseView{ID: 1, Runbook: "r1", Executor: "alice", State: impl.LeaseActive, Epoch: 1, Steps: 0, Revision: 4}) {
		t.Fatalf("Renew(1, 1) = %+v, want the same lease at revision 4", renewed)
	}
	if _, err := table.Renew(lease.ID, 2); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("Renew with a wrong epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := table.Renew(99, 1); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("Renew of an unknown lease = %v, want ErrUnknownLease", err)
	}
	mustSubmit(t, table, lease.ID, lease.Epoch, "s1")
	if err := table.ReleaseLease(lease.ID, lease.Epoch); err != nil {
		t.Fatalf("ReleaseLease(%d): %v", lease.ID, err)
	}
	if _, err := table.Renew(lease.ID, lease.Epoch); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("Renew after release = %v, want ErrLeaseClosed", err)
	}
	stats := table.Stats()
	if stats.Renews != 1 || stats.Rejected != 3 || stats.Submits != 1 {
		t.Fatalf("Stats() = %+v, want one renewal and three rejections", stats)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadRunbookAndStepDeclarations(t *testing.T) {
	table := newRunbookTable(t)
	if _, err := table.DeclareRunbook(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareRunbook with an empty identifier = %v, want ErrArgument", err)
	}
	mustRunbook(t, table, "r1")
	if _, err := table.DeclareRunbook("r1"); !errors.Is(err, impl.ErrDuplicateRunbook) {
		t.Fatalf("repeated DeclareRunbook = %v, want ErrDuplicateRunbook", err)
	}
	if _, err := table.DeclareStep("", "s1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareStep with an empty runbook = %v, want ErrArgument", err)
	}
	if _, err := table.DeclareStep("ghost", "s1"); !errors.Is(err, impl.ErrUnknownRunbook) {
		t.Fatalf("DeclareStep on an unknown runbook = %v, want ErrUnknownRunbook", err)
	}
	if _, err := table.DeclareStep("r1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DeclareStep with an empty step = %v, want ErrArgument", err)
	}
	mustStep(t, table, "r1", "s1")
	if _, err := table.DeclareStep("r1", "s1"); !errors.Is(err, impl.ErrDuplicateStep) {
		t.Fatalf("repeated DeclareStep = %v, want ErrDuplicateStep", err)
	}
	stats := table.Stats()
	if stats.Declared != 1 || stats.Steps != 1 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want one runbook and six rejections", stats)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectOutOfOrderAndRepeatedSteps(t *testing.T) {
	table := newRunbookTable(t)
	mustRunbook(t, table, "r1")
	mustStep(t, table, "r1", "s1")
	mustStep(t, table, "r1", "s2")
	mustStep(t, table, "r1", "s3")
	lease := mustAcquire(t, table, "r1", "alice")
	if _, err := table.SubmitStep(lease.ID, lease.Epoch, "s2"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("SubmitStep before the head = %v, want ErrStepOrder", err)
	}
	if _, err := table.SubmitStep(lease.ID, lease.Epoch, "s9"); !errors.Is(err, impl.ErrUnknownStep) {
		t.Fatalf("SubmitStep of an unknown step = %v, want ErrUnknownStep", err)
	}
	mustSubmit(t, table, lease.ID, lease.Epoch, "s1")
	if _, err := table.SubmitStep(lease.ID, lease.Epoch, "s1"); !errors.Is(err, impl.ErrStepDone) {
		t.Fatalf("repeated SubmitStep = %v, want ErrStepDone", err)
	}
	if _, err := table.SubmitStep(lease.ID, lease.Epoch, "s3"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("SubmitStep skipping the head = %v, want ErrStepOrder", err)
	}
	mustSubmit(t, table, lease.ID, lease.Epoch, "s2")
	wantStrings(t, "PendingSteps(r1)", table.PendingSteps("r1"), []string{"s3"})
	wantStrings(t, "DoneSteps(r1)", table.DoneSteps("r1"), []string{"s1", "s2"})
	stats := table.Stats()
	if stats.Submits != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two submissions and three rejections", stats)
	}
	if got := table.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectLeaseLifecycleViolations(t *testing.T) {
	table := newRunbookTable(t)
	mustRunbook(t, table, "r1")
	mustStep(t, table, "r1", "s1")
	mustStep(t, table, "r1", "s2")
	lease := mustAcquire(t, table, "r1", "alice")
	if _, err := table.Acquire("r1", "bob"); !errors.Is(err, impl.ErrLeaseHeld) {
		t.Fatalf("Acquire while the lease is held = %v, want ErrLeaseHeld", err)
	}
	if _, err := table.SubmitStep(lease.ID, 2, "s1"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("SubmitStep with a stale epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := table.SubmitStep(99, lease.Epoch, "s1"); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("SubmitStep under an unknown lease = %v, want ErrUnknownLease", err)
	}
	if err := table.ReleaseLease(lease.ID, 2); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("ReleaseLease with a stale epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := table.CompleteRunbook(lease.ID, lease.Epoch); !errors.Is(err, impl.ErrRunbookIncomplete) {
		t.Fatalf("CompleteRunbook with pending steps = %v, want ErrRunbookIncomplete", err)
	}
	if _, err := table.CompleteRunbook(99, lease.Epoch); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("CompleteRunbook under an unknown lease = %v, want ErrUnknownLease", err)
	}
	if err := table.ReleaseLease(lease.ID, lease.Epoch); err != nil {
		t.Fatalf("ReleaseLease(%d): %v", lease.ID, err)
	}
	if _, err := table.SubmitStep(lease.ID, lease.Epoch, "s1"); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("SubmitStep under a released lease = %v, want ErrLeaseClosed", err)
	}
	second := mustAcquire(t, table, "r1", "bob")
	if second.ID != 2 || second.Epoch != 2 {
		t.Fatalf("Acquire after release = %+v, want lease 2 at epoch 2", second)
	}
	stats := table.Stats()
	if stats.Acquires != 2 || stats.Releases != 1 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two acquisitions and seven rejections", stats)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRunbookStepAndLeaseQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxRunbooks: 2,
		MaxSteps:    3,
		MaxLeases:   2,
		MaxScan:     32,
	}
	table := impl.NewRunbookExecutionLease(cfg)
	mustRunbook(t, table, "r1")
	mustRunbook(t, table, "r2")
	if _, err := table.DeclareRunbook("r3"); !errors.Is(err, impl.ErrRunbookLimit) {
		t.Fatalf("DeclareRunbook past the runbook budget = %v, want ErrRunbookLimit", err)
	}
	for _, step := range []string{"s1", "s2", "s3"} {
		mustStep(t, table, "r1", step)
	}
	if _, err := table.DeclareStep("r1", "s4"); !errors.Is(err, impl.ErrStepLimit) {
		t.Fatalf("DeclareStep past the step budget = %v, want ErrStepLimit", err)
	}
	first := mustAcquire(t, table, "r1", "alice")
	if err := table.ReleaseLease(first.ID, first.Epoch); err != nil {
		t.Fatalf("ReleaseLease(%d): %v", first.ID, err)
	}
	second := mustAcquire(t, table, "r1", "bob")
	if err := table.ReleaseLease(second.ID, second.Epoch); err != nil {
		t.Fatalf("ReleaseLease(%d): %v", second.ID, err)
	}
	if _, err := table.Acquire("r1", "carol"); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("Acquire past the lease budget = %v, want ErrLeaseLimit", err)
	}
	tight := cfg
	tight.MaxRunbooks = 1
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the runbook count = %v, want ErrConfig", err)
	}
	stats := table.Stats()
	if stats.Rejected != 4 || stats.Renews != 0 {
		t.Fatalf("Stats() = %+v, want four rejections", stats)
	}
	if got := table.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStepBudgetAndScanBudget(t *testing.T) {
	table := newRunbookTable(t)
	mustRunbook(t, table, "r1")
	for _, step := range []string{"s1", "s2", "s3", "s4"} {
		mustStep(t, table, "r1", step)
	}
	lease := mustAcquire(t, table, "r1", "alice")
	first := mustSubmit(t, table, lease.ID, lease.Epoch, "s1")
	second := mustSubmit(t, table, lease.ID, lease.Epoch, "s2")
	if first.Scanned < 1 || second.Scanned < 1 {
		t.Fatalf("step receipts scanned %d/%d, want at least one entry", first.Scanned, second.Scanned)
	}
	if got, found := table.Lease("r1"); !found || got.Steps != 2 {
		t.Fatalf("Lease(r1) = %+v/%v, want two executed steps", got, found)
	}
	wantStrings(t, "PendingSteps(r1)", table.PendingSteps("r1"), []string{"s3", "s4"})
	stats := table.Stats()
	if stats.Submits != 2 || stats.Steps != 4 || stats.DoneCount != 2 || stats.Active != 1 || stats.Scanned < 1 {
		t.Fatalf("Stats() = %+v, want four steps with two done", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsExecution(t *testing.T) {
	source := newRunbookTable(t)
	mustRunbook(t, source, "r1")
	mustStep(t, source, "r1", "s1")
	mustStep(t, source, "r1", "s2")
	mustStep(t, source, "r1", "s3")
	lease := mustAcquire(t, source, "r1", "alice")
	mustSubmit(t, source, lease.ID, lease.Epoch, "s1")
	mustSubmit(t, source, lease.ID, lease.Epoch, "s2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRunbookExecutionLease(impl.Config{
		MaxRunbooks: 12,
		MaxSteps:    12,
		MaxLeases:   12,
		MaxScan:     48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRunbookConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	if view, found := fresh.Runbook("r1"); !found || view != (impl.RunbookView{ID: "r1", Steps: 3, Done: 2, Pending: 1, Executor: "alice", Epoch: 1, Revision: 7}) {
		t.Fatalf("Runbook(r1) after restore = %+v/%v, want two done steps", view, found)
	}
	if view, found := fresh.Lease("r1"); !found || view != (impl.LeaseView{ID: 1, Runbook: "r1", Executor: "alice", State: impl.LeaseActive, Epoch: 1, Steps: 2, Revision: 7}) {
		t.Fatalf("Lease(r1) after restore = %+v/%v, want the active lease", view, found)
	}
	if view, found := fresh.Step("r1", "s1"); !found || view != (impl.StepView{Runbook: "r1", Step: "s1", Ordinal: 1, Done: true, Executor: "alice", Epoch: 1, Revision: 6}) {
		t.Fatalf("Step(r1, s1) after restore = %+v/%v, want the execution record", view, found)
	}
	wantStrings(t, "PendingSteps(r1) after restore", fresh.PendingSteps("r1"), []string{"s3"})
	wantStrings(t, "DoneSteps(r1) after restore", fresh.DoneSteps("r1"), []string{"s1", "s2"})
	stats := fresh.Stats()
	if stats.Declared != 1 || stats.Steps != 3 || stats.Acquires != 1 || stats.Submits != 2 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	mustSubmit(t, fresh, 1, 1, "s3")
	report := mustComplete(t, fresh, 1, 1)
	if report.State != impl.LeaseCompleted || report.Steps != 3 || report.Revision != 9 {
		t.Fatalf("CompleteRunbook after restore = %+v, want the runbook completed at revision 9", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	source := newRunbookTable(t)
	mustRunbook(t, source, "r1")
	mustStep(t, source, "r1", "s1")
	mustAcquire(t, source, "r1", "alice")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewRunbookExecutionLease(testRunbookConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-runbook-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 3 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 3", i, got)
		}
		if got := fresh.RunbookCount(); got != 1 {
			t.Fatalf("RunbookCount() after rejected payload %d = %d, want 1", i, got)
		}
		if view, found := fresh.Lease("r1"); !found || view.Executor != "alice" {
			t.Fatalf("Lease(r1) after rejected payload %d = %+v/%v, want the active lease", i, view, found)
		}
		if view, found := fresh.Step("r1", "s1"); !found || view.Done {
			t.Fatalf("Step(r1, s1) after rejected payload %d = %+v/%v, want it pending", i, view, found)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSubmissionsOnDistinctRunbooks(t *testing.T) {
	table := newRunbookTable(t)
	runbooks := []string{"r1", "r2", "r3"}
	leases := make([]impl.LeaseView, 0, len(runbooks))
	for _, runbook := range runbooks {
		mustRunbook(t, table, runbook)
		mustStep(t, table, runbook, "s1")
		leases = append(leases, mustAcquire(t, table, runbook, "runner-"+runbook))
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(leases))
	for _, lease := range leases {
		wg.Add(1)
		go func(lease impl.LeaseView) {
			defer wg.Done()
			if _, err := table.SubmitStep(lease.ID, lease.Epoch, "s1"); err != nil {
				failures <- err
			}
		}(lease)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("SubmitStep: %v", err)
	}
	for _, runbook := range runbooks {
		if view, found := table.Runbook(runbook); !found || view.Done != 1 || view.Pending != 0 {
			t.Fatalf("Runbook(%s) = %+v/%v, want its single step done", runbook, view, found)
		}
	}
	if got := table.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	stats := table.Stats()
	if stats.Acquires != 3 || stats.Submits != 3 || stats.Rejected != 0 || stats.Active != 3 {
		t.Fatalf("Stats() = %+v, want three leases each with one submission", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
