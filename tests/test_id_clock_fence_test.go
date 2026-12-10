package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-id-clock-fence"
)

func testFenceConfig() impl.Config {
	return impl.Config{
		Span:             10,
		MaxOwners:        4,
		MaxTicksPerOwner: 20,
		MaxBatch:         200,
		MaxCompensations: 4,
		MaxPlans:         2,
		MaxScan:          32,
	}
}

func newFence(t *testing.T) *impl.IdClockFence {
	t.Helper()
	return impl.NewIdClockFence(testFenceConfig())
}

func mustRegister(t *testing.T, fence *impl.IdClockFence, owner string) impl.OwnerView {
	t.Helper()
	view, err := fence.RegisterOwner(owner)
	if err != nil {
		t.Fatalf("RegisterOwner(%s): %v", owner, err)
	}
	return view
}

func mustReserve(t *testing.T, fence *impl.IdClockFence, owner string, ticks int) impl.ReserveReceipt {
	t.Helper()
	receipt, err := fence.Reserve(owner, ticks)
	if err != nil {
		t.Fatalf("Reserve(%s, %d): %v", owner, ticks, err)
	}
	checkScanned(t, receipt.Scanned, fence.Config().MaxScan)
	return receipt
}

func mustIssue(t *testing.T, fence *impl.IdClockFence, owner string, count int) impl.IssueReceipt {
	t.Helper()
	receipt, err := fence.Issue(owner, count)
	if err != nil {
		t.Fatalf("Issue(%s, %d): %v", owner, count, err)
	}
	checkScanned(t, receipt.Scanned, fence.Config().MaxScan)
	return receipt
}

func mustObserve(t *testing.T, fence *impl.IdClockFence, reading uint64) impl.ClockReport {
	t.Helper()
	report, err := fence.Observe(reading)
	if err != nil {
		t.Fatalf("Observe(%d): %v", reading, err)
	}
	return report
}

func mustCompensate(t *testing.T, fence *impl.IdClockFence) impl.CompensationReceipt {
	t.Helper()
	receipt, err := fence.Compensate()
	if err != nil {
		t.Fatalf("Compensate: %v", err)
	}
	checkScanned(t, receipt.Scanned, fence.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantOwners(t *testing.T, what string, got, want []string) {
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

func TestNewFenceReportsEmptyState(t *testing.T) {
	fence := impl.NewIdClockFence(testFenceConfig())
	if got := fence.Config(); got != testFenceConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFenceConfig())
	}
	if got := fence.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := fence.Reading(); got != 1 {
		t.Fatalf("Reading() = %d, want the initial reading 1", got)
	}
	if got := fence.PendingRollback(); got != 0 {
		t.Fatalf("PendingRollback() = %d, want 0", got)
	}
	if got := fence.CompensationCount(); got != 0 {
		t.Fatalf("CompensationCount() = %d, want 0", got)
	}
	if got := fence.Coverage(); got != 0 {
		t.Fatalf("Coverage() = %d, want 0", got)
	}
	if got := fence.Compensations(); len(got) != 0 {
		t.Fatalf("Compensations() = %v, want none", got)
	}
	if got := fence.Owners(); len(got) != 0 {
		t.Fatalf("Owners() = %v, want none", got)
	}
	if got := fence.OwnerCount(); got != 0 {
		t.Fatalf("OwnerCount() = %d, want 0", got)
	}
	if view, ok := fence.Owner("order"); ok || view.Owner != "" {
		t.Fatalf("Owner(order) = %+v/%v, want an unknown owner", view, ok)
	}
	if got, ok := fence.Watermark("order"); ok || got != 0 {
		t.Fatalf("Watermark(order) = %d/%v, want no watermark", got, ok)
	}
	if got, ok := fence.Sealed("order"); ok || got != 0 {
		t.Fatalf("Sealed(order) = %d/%v, want no seal", got, ok)
	}
	if got := fence.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := fence.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := fence.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := fence.LastIssue(); got != (impl.IssueReceipt{}) {
		t.Fatalf("LastIssue() = %+v, want zero", got)
	}
	if got := fence.LastCompensation(); got != (impl.CompensationReceipt{}) {
		t.Fatalf("LastCompensation() = %+v, want zero", got)
	}
	if got := fence.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate() on an empty fence: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.Span = 0 },
		func(c *impl.Config) { c.MaxOwners = 0 },
		func(c *impl.Config) { c.MaxTicksPerOwner = 0 },
		func(c *impl.Config) { c.MaxBatch = 0 },
		func(c *impl.Config) { c.MaxCompensations = 0 },
		func(c *impl.Config) { c.MaxScan = -2 },
	} {
		bad := testFenceConfig()
		patch(&bad)
		if err := fence.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := fence.Config(); got != testFenceConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := fence.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 1", got)
	}
	if got := fence.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	fence := newFence(t)
	wide := impl.Config{
		Span:             10,
		MaxOwners:        6,
		MaxTicksPerOwner: 30,
		MaxBatch:         128,
		MaxCompensations: 6,
		MaxPlans:         4,
		MaxScan:          64,
	}
	if err := fence.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := fence.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := fence.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want a wider bound set to leave the revision at 0", got)
	}
	view := mustRegister(t, fence, "order")
	if view != (impl.OwnerView{Owner: "order", Revision: 1}) {
		t.Fatalf("RegisterOwner(order) = %+v, want an empty owner at revision 1", view)
	}
	reserved := mustReserve(t, fence, "order", 30)
	if reserved != (impl.ReserveReceipt{Owner: "order", Ticks: 30, Capacity: 300, Scanned: 1, Revision: 2}) {
		t.Fatalf("Reserve(order, 30) = %+v, want thirty ticks at revision 2", reserved)
	}
	issued := mustIssue(t, fence, "order", 100)
	if issued.First != 1 || issued.Last != 100 || issued.Count != 100 || issued.Watermark != 100 || issued.Revision != 3 {
		t.Fatalf("Issue(order, 100) = %+v, want numbers one to one hundred at revision 3", issued)
	}
	if got := fence.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterOwnerAndReserveTicks(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	mustRegister(t, fence, "ticket")
	if view, ok := fence.Owner("order"); !ok || view != (impl.OwnerView{Owner: "order", Revision: 1}) {
		t.Fatalf("Owner(order) = %+v/%v, want an owner without ticks", view, ok)
	}
	if got := fence.OwnerCount(); got != 2 {
		t.Fatalf("OwnerCount() = %d, want 2", got)
	}
	wantOwners(t, "Owners()", fence.Owners(), []string{"order", "ticket"})
	reserved := mustReserve(t, fence, "order", 15)
	if reserved != (impl.ReserveReceipt{Owner: "order", Ticks: 15, Capacity: 150, Scanned: 1, Revision: 3}) {
		t.Fatalf("Reserve(order, 15) = %+v, want fifteen ticks at revision 3", reserved)
	}
	if view, ok := fence.Owner("order"); !ok || view != (impl.OwnerView{Owner: "order", Ticks: 15, Capacity: 150, Revision: 3}) {
		t.Fatalf("Owner(order) = %+v/%v, want the reserved ticks", view, ok)
	}
	if _, err := fence.Reserve("order", 6); !errors.Is(err, impl.ErrTickBudget) {
		t.Fatalf("Reserve past the tick budget = %v, want ErrTickBudget", err)
	}
	second := mustReserve(t, fence, "ticket", 2)
	if second.Ticks != 2 || second.Capacity != 20 || second.Revision != 4 {
		t.Fatalf("Reserve(ticket, 2) = %+v, want two ticks at revision 4", second)
	}
	stats := fence.Stats()
	if stats.Reserved != 2 || stats.Owners != 2 || stats.Ticks != 17 || stats.Rejected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two reservations over seventeen ticks and one rejection", stats)
	}
	if got := fence.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssueAdvancesWatermark(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	mustReserve(t, fence, "order", 10)
	issued := mustIssue(t, fence, "order", 100)
	if issued != (impl.IssueReceipt{Owner: "order", First: 1, Last: 100, Count: 100, Watermark: 100, Scanned: 1, Revision: 3}) {
		t.Fatalf("Issue(order, 100) = %+v, want one hundred numbers at revision 3", issued)
	}
	if view, ok := fence.Owner("order"); !ok || view != (impl.OwnerView{Owner: "order", Ticks: 10, Capacity: 100, Watermark: 100, Revision: 3}) {
		t.Fatalf("Owner(order) = %+v/%v, want the watermark at the tick ceiling", view, ok)
	}
	if got, ok := fence.Watermark("order"); !ok || got != 100 {
		t.Fatalf("Watermark(order) = %d/%v, want 100", got, ok)
	}
	if _, err := fence.Issue("order", 1); !errors.Is(err, impl.ErrExhausted) {
		t.Fatalf("Issue past the reserved ticks = %v, want ErrExhausted", err)
	}
	if got, _ := fence.Watermark("order"); got != 100 {
		t.Fatalf("Watermark(order) after a rejected issue = %d, want 100", got)
	}
	stats := fence.Stats()
	if stats.Issued != 100 || stats.Rejected != 1 || stats.Owners != 1 || stats.Ticks != 10 {
		t.Fatalf("Stats() = %+v, want one hundred issued over ten ticks", stats)
	}
	if got := fence.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClockRollbackBlocksIssuing(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	mustReserve(t, fence, "order", 10)
	mustIssue(t, fence, "order", 100)
	forward := mustObserve(t, fence, 20)
	if forward != (impl.ClockReport{Advanced: 19, Revision: 4}) {
		t.Fatalf("Observe(20) = %+v, want nineteen advanced ticks at revision 4", forward)
	}
	rollback := mustObserve(t, fence, 15)
	if rollback != (impl.ClockReport{RolledBack: true, Depth: 5, Pending: 5, Floor: 15, Ceiling: 20, Revision: 5}) {
		t.Fatalf("Observe(15) = %+v, want a five tick rollback at revision 5", rollback)
	}
	if got := fence.PendingRollback(); got != 5 {
		t.Fatalf("PendingRollback() = %d, want 5", got)
	}
	if _, err := fence.Issue("order", 5); !errors.Is(err, impl.ErrBelowWatermark) {
		t.Fatalf("Issue during a rollback = %v, want ErrBelowWatermark", err)
	}
	if got, _ := fence.Watermark("order"); got != 100 {
		t.Fatalf("Watermark(order) during a rollback = %d, want 100", got)
	}
	partial := mustObserve(t, fence, 16)
	if partial.RolledBack || partial.Advanced != 1 || partial.Pending != 5 || partial.Revision != 6 {
		t.Fatalf("Observe(16) = %+v, want one advanced tick with the rollback still pending", partial)
	}
	if _, err := fence.Issue("order", 1); !errors.Is(err, impl.ErrBelowWatermark) {
		t.Fatalf("Issue with a pending rollback = %v, want ErrBelowWatermark", err)
	}
	stats := fence.Stats()
	if stats.Observed != 3 || stats.RolledBack != 1 || stats.Pending != 5 || stats.Rejected != 2 || stats.Issued != 100 {
		t.Fatalf("Stats() = %+v, want three observations, one rollback and two rejections", stats)
	}
	if got := fence.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompensateRestoresIssuingAndSeals(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	mustReserve(t, fence, "order", 10)
	mustIssue(t, fence, "order", 100)
	mustObserve(t, fence, 10)
	mustObserve(t, fence, 6)
	receipt := mustCompensate(t, fence)
	if receipt != (impl.CompensationReceipt{ID: 1, Ticks: 4, Floor: 6, Ceiling: 10, Coverage: 4, Owners: 1, Scanned: 1, Revision: 6}) {
		t.Fatalf("Compensate() = %+v, want a four tick compensation at revision 6", receipt)
	}
	if got := fence.Coverage(); got != 4 {
		t.Fatalf("Coverage() = %d, want 4", got)
	}
	if got := fence.PendingRollback(); got != 0 {
		t.Fatalf("PendingRollback() = %d, want the compensation to clear it", got)
	}
	ledger := fence.Compensations()
	if len(ledger) != 1 || ledger[0] != (impl.CompensationView{ID: 1, Ticks: 4, Floor: 6, Ceiling: 10, Owners: 1, Generation: 6}) {
		t.Fatalf("Compensations() = %+v, want one covered interval", ledger)
	}
	if view, ok := fence.Owner("order"); !ok || view.Capacity != 140 || view.Ticks != 10 {
		t.Fatalf("Owner(order) = %+v/%v, want the compensating ticks after the reserved ones", view, ok)
	}
	issued := mustIssue(t, fence, "order", 10)
	if issued.First != 101 || issued.Last != 110 || issued.Revision != 7 {
		t.Fatalf("Issue(order, 10) = %+v, want numbers above the watermark at revision 7", issued)
	}
	plan, err := fence.BeginSeal("order", 110, 7)
	if err != nil {
		t.Fatalf("BeginSeal(order, 110): %v", err)
	}
	if plan != (impl.SealPlan{ID: 1, Owner: "order", UpTo: 110, Generation: 7}) {
		t.Fatalf("BeginSeal = %+v, want an open plan at revision 7", plan)
	}
	if got := fence.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want preparing a seal to leave the revision alone", got)
	}
	if got := fence.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	report, err := fence.CommitSeal(plan.ID, 7)
	if err != nil {
		t.Fatalf("CommitSeal(1): %v", err)
	}
	if report != (impl.SealReport{ID: 1, Owner: "order", UpTo: 110, Sealed: 110, Scanned: 1, Revision: 8}) {
		t.Fatalf("CommitSeal(1) = %+v, want the fence frozen at 110", report)
	}
	if got, ok := fence.Sealed("order"); !ok || got != 110 {
		t.Fatalf("Sealed(order) = %d/%v, want 110", got, ok)
	}
	if got := fence.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want the commit to close the plan", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownOwners(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	if _, err := fence.RegisterOwner(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterOwner with an empty name = %v, want ErrArgument", err)
	}
	if _, err := fence.RegisterOwner("order"); !errors.Is(err, impl.ErrOwnerExists) {
		t.Fatalf("repeated RegisterOwner = %v, want ErrOwnerExists", err)
	}
	if _, err := fence.Reserve("ghost", 1); !errors.Is(err, impl.ErrUnknownOwner) {
		t.Fatalf("Reserve for an unknown owner = %v, want ErrUnknownOwner", err)
	}
	if _, err := fence.Issue("ghost", 1); !errors.Is(err, impl.ErrUnknownOwner) {
		t.Fatalf("Issue for an unknown owner = %v, want ErrUnknownOwner", err)
	}
	if _, err := fence.BeginSeal("ghost", 1, 1); !errors.Is(err, impl.ErrUnknownOwner) {
		t.Fatalf("BeginSeal for an unknown owner = %v, want ErrUnknownOwner", err)
	}
	if got := fence.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := fence.OwnerCount(); got != 1 {
		t.Fatalf("OwnerCount() = %d, want the rejected registrations to change nothing", got)
	}
	if got := fence.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidIssueArguments(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	mustReserve(t, fence, "order", 10)
	if _, err := fence.Issue("order", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Issue with a zero count = %v, want ErrArgument", err)
	}
	if _, err := fence.Issue("order", -3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Issue with a negative count = %v, want ErrArgument", err)
	}
	if _, err := fence.Issue("order", 201); !errors.Is(err, impl.ErrBatch) {
		t.Fatalf("Issue above the batch budget = %v, want ErrBatch", err)
	}
	if _, err := fence.Issue("order", 101); !errors.Is(err, impl.ErrExhausted) {
		t.Fatalf("Issue above the reserved ticks = %v, want ErrExhausted", err)
	}
	if got, _ := fence.Watermark("order"); got != 0 {
		t.Fatalf("Watermark(order) after rejected issues = %d, want 0", got)
	}
	if got := fence.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := fence.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRollbackWithoutCompensation(t *testing.T) {
	fence := newFence(t)
	mustRegister(t, fence, "order")
	mustReserve(t, fence, "order", 10)
	mustIssue(t, fence, "order", 10)
	if _, err := fence.Compensate(); !errors.Is(err, impl.ErrNoRollback) {
		t.Fatalf("Compensate without a rollback = %v, want ErrNoRollback", err)
	}
	mustObserve(t, fence, 8)
	mustObserve(t, fence, 6)
	if _, err := fence.Issue("order", 1); !errors.Is(err, impl.ErrBelowWatermark) {
		t.Fatalf("Issue below the watermark = %v, want ErrBelowWatermark", err)
	}
	receipt := mustCompensate(t, fence)
	if receipt.Ticks != 2 || receipt.Floor != 6 || receipt.Ceiling != 8 || receipt.Coverage != 2 || receipt.Revision != 6 {
		t.Fatalf("Compensate() = %+v, want the two tick interval covered at revision 6", receipt)
	}
	if _, err := fence.Compensate(); !errors.Is(err, impl.ErrNoRollback) {
		t.Fatalf("repeated Compensate = %v, want ErrNoRollback", err)
	}
	issued := mustIssue(t, fence, "order", 1)
	if issued.First != 11 || issued.Last != 11 || issued.Revision != 7 {
		t.Fatalf("Issue(order, 1) = %+v, want the first number above the watermark", issued)
	}
	stats := fence.Stats()
	if stats.Compensated != 1 || stats.Rejected != 2 || stats.RolledBack != 1 {
		t.Fatalf("Stats() = %+v, want one compensation and two rejections", stats)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOwnerQuotaRejectsExtraOwners(t *testing.T) {
	cfg := impl.Config{
		Span:             10,
		MaxOwners:        2,
		MaxTicksPerOwner: 20,
		MaxBatch:         200,
		MaxCompensations: 4,
		MaxPlans:         2,
		MaxScan:          32,
	}
	fence := impl.NewIdClockFence(cfg)
	mustRegister(t, fence, "order")
	mustRegister(t, fence, "ticket")
	if _, err := fence.RegisterOwner("refund"); !errors.Is(err, impl.ErrOwnerLimit) {
		t.Fatalf("RegisterOwner past the owner budget = %v, want ErrOwnerLimit", err)
	}
	wider := cfg
	wider.MaxOwners = 3
	if err := fence.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	view := mustRegister(t, fence, "refund")
	if view != (impl.OwnerView{Owner: "refund", Revision: 3}) {
		t.Fatalf("RegisterOwner(refund) = %+v, want the third owner at revision 3", view)
	}
	if got := fence.OwnerCount(); got != 3 {
		t.Fatalf("OwnerCount() = %d, want 3", got)
	}
	stats := fence.Stats()
	if stats.Owners != 3 || stats.Rejected != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three owners and one rejection", stats)
	}
	if got := fence.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTickAndCompensationBudgets(t *testing.T) {
	cfg := impl.Config{
		Span:             10,
		MaxOwners:        2,
		MaxTicksPerOwner: 20,
		MaxBatch:         50,
		MaxCompensations: 1,
		MaxPlans:         1,
		MaxScan:          16,
	}
	fence := impl.NewIdClockFence(cfg)
	mustRegister(t, fence, "order")
	mustReserve(t, fence, "order", 4)
	mustObserve(t, fence, 10)
	mustObserve(t, fence, 6)
	first := mustCompensate(t, fence)
	if first.Ticks != 4 || first.Coverage != 4 || first.Revision != 5 {
		t.Fatalf("Compensate() = %+v, want four covered ticks at revision 5", first)
	}
	mustObserve(t, fence, 4)
	if _, err := fence.Compensate(); !errors.Is(err, impl.ErrCompensationLimit) {
		t.Fatalf("Compensate past the ledger budget = %v, want ErrCompensationLimit", err)
	}
	mustReserve(t, fence, "order", 12)
	if _, err := fence.Reserve("order", 5); !errors.Is(err, impl.ErrTickBudget) {
		t.Fatalf("Reserve past the tick budget = %v, want ErrTickBudget", err)
	}
	wider := cfg
	wider.MaxCompensations = 3
	if err := fence.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	second := mustCompensate(t, fence)
	if second.ID != 2 || second.Ticks != 2 || second.Coverage != 6 || second.Revision != 8 {
		t.Fatalf("Compensate() = %+v, want the second interval covered at revision 8", second)
	}
	if view, ok := fence.Owner("order"); !ok || view.Ticks != 16 || view.Capacity != 220 {
		t.Fatalf("Owner(order) = %+v/%v, want sixteen reserved and six compensating ticks", view, ok)
	}
	stats := fence.Stats()
	if stats.Rejected != 2 || stats.Compensated != 2 || stats.Ticks != 16 {
		t.Fatalf("Stats() = %+v, want two compensations and two rejections", stats)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsFence(t *testing.T) {
	source := newFence(t)
	mustRegister(t, source, "order")
	mustRegister(t, source, "ticket")
	mustReserve(t, source, "order", 12)
	mustIssue(t, source, "order", 100)
	mustReserve(t, source, "ticket", 2)
	mustIssue(t, source, "ticket", 20)
	sealed, err := source.SealUpTo("order", 100, 6)
	if err != nil {
		t.Fatalf("SealUpTo(order, 100): %v", err)
	}
	if sealed != (impl.SealReport{ID: 1, Owner: "order", UpTo: 100, Sealed: 100, Scanned: 1, Revision: 7}) {
		t.Fatalf("SealUpTo(order, 100) = %+v, want the fence frozen at 100", sealed)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewIdClockFence(impl.Config{
		Span:             5,
		MaxOwners:        2,
		MaxTicksPerOwner: 6,
		MaxBatch:         10,
		MaxCompensations: 2,
		MaxPlans:         1,
		MaxScan:          8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testFenceConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testFenceConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	if got := fresh.Reading(); got != 1 {
		t.Fatalf("Reading() after restore = %d, want the snapshot reading 1", got)
	}
	if got := fresh.OwnerCount(); got != 2 {
		t.Fatalf("OwnerCount() after restore = %d, want 2", got)
	}
	if got, ok := fresh.Watermark("order"); !ok || got != 100 {
		t.Fatalf("Watermark(order) after restore = %d/%v, want 100", got, ok)
	}
	if got, ok := fresh.Watermark("ticket"); !ok || got != 20 {
		t.Fatalf("Watermark(ticket) after restore = %d/%v, want 20", got, ok)
	}
	if got, ok := fresh.Sealed("order"); !ok || got != 100 {
		t.Fatalf("Sealed(order) after restore = %d/%v, want 100", got, ok)
	}
	if got := fresh.CompensationCount(); got != 0 {
		t.Fatalf("CompensationCount() after restore = %d, want the snapshot ledger", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	order := mustIssue(t, fresh, "order", 5)
	if order.First != 101 || order.Last != 105 || order.Revision != 8 {
		t.Fatalf("Issue(order, 5) after restore = %+v, want numbers above the restored watermark", order)
	}
	ticket := mustIssue(t, fresh, "ticket", 5)
	if ticket.First != 21 || ticket.Last != 25 || ticket.Revision != 9 {
		t.Fatalf("Issue(ticket, 5) after restore = %+v, want the ticket watermark to continue", ticket)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsTruncatedPayload(t *testing.T) {
	source := newFence(t)
	mustRegister(t, source, "order")
	mustReserve(t, source, "order", 10)
	mustIssue(t, source, "order", 10)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newFence(t)
	for i, payload := range [][]byte{nil, []byte("not-a-fence-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.OwnerCount(); got != 0 {
			t.Fatalf("OwnerCount() after rejected payload %d = %d, want an unchanged fence", i, got)
		}
		if got := fresh.Generation(); got != 0 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 0", i, got)
		}
	}
	if got := fresh.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.OwnerCount(); got != 1 {
		t.Fatalf("OwnerCount() after a valid restore = %d, want 1", got)
	}
	if got, _ := fresh.Watermark("order"); got != 10 {
		t.Fatalf("Watermark(order) after a valid restore = %d, want 10", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after a valid restore = %d, want the snapshot revision 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelIssuesOnDistinctOwners(t *testing.T) {
	fence := newFence(t)
	owners := []string{"order", "ticket", "refund", "coupon"}
	for _, owner := range owners {
		mustRegister(t, fence, owner)
		mustReserve(t, fence, owner, 2)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(owners))
	for _, owner := range owners {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := fence.Issue(name, 20); err != nil {
				failures <- err
			}
		}(owner)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Issue: %v", err)
	}
	for _, owner := range owners {
		if view, ok := fence.Owner(owner); !ok || view.Watermark != 20 || view.Capacity != 20 {
			t.Fatalf("Owner(%s) = %+v/%v, want the whole capacity issued", owner, view, ok)
		}
		if got, ok := fence.Watermark(owner); !ok || got != 20 {
			t.Fatalf("Watermark(%s) = %d/%v, want 20", owner, got, ok)
		}
	}
	stats := fence.Stats()
	if stats.Issued != 80 || stats.Owners != 4 || stats.Reserved != 4 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want eighty numbers over four owners", stats)
	}
	if got := fence.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := fence.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
