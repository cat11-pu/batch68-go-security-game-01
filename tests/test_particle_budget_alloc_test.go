package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-particle-budget-alloc"
)

func testBudgetConfig() impl.Config {
	return impl.Config{
		MaxEmitters:  6,
		MaxParticles: 64,
		MaxActive:    100,
		MaxScan:      32,
	}
}

func newBudget(t *testing.T) *impl.ParticleBudget {
	t.Helper()
	return impl.NewParticleBudget(testBudgetConfig())
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func createEmitter(t *testing.T, budget *impl.ParticleBudget, name string, ceiling int32) impl.EmitterView {
	t.Helper()
	view, err := budget.Create(name, ceiling)
	if err != nil {
		t.Fatalf("Create(%s, %d): %v", name, ceiling, err)
	}
	return view
}

func emitParticles(t *testing.T, budget *impl.ParticleBudget, name string, count int32) impl.EmitReceipt {
	t.Helper()
	receipt, err := budget.Emit(name, count)
	if err != nil {
		t.Fatalf("Emit(%s, %d): %v", name, count, err)
	}
	checkScanned(t, receipt.Scanned, budget.Config().MaxScan)
	return receipt
}

func recycleParticles(t *testing.T, budget *impl.ParticleBudget, name string, count int32) impl.RecycleReport {
	t.Helper()
	report, err := budget.Recycle(name, count)
	if err != nil {
		t.Fatalf("Recycle(%s, %d): %v", name, count, err)
	}
	checkScanned(t, report.Scanned, budget.Config().MaxScan)
	return report
}

func rebalanceBudget(t *testing.T, budget *impl.ParticleBudget) impl.RebalanceReport {
	t.Helper()
	report, err := budget.Rebalance()
	if err != nil {
		t.Fatalf("Rebalance(): %v", err)
	}
	checkScanned(t, report.Scanned, budget.Config().MaxScan)
	return report
}

func commitEmit(t *testing.T, budget *impl.ParticleBudget, ticket impl.Ticket) impl.EmitReceipt {
	t.Helper()
	receipt, err := budget.CommitEmit(ticket)
	if err != nil {
		t.Fatalf("CommitEmit(%+v): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, budget.Config().MaxScan)
	return receipt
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

func TestNewBudgetReportsEmptyLedger(t *testing.T) {
	budget := impl.NewParticleBudget(testBudgetConfig())
	if got := budget.Config(); got != testBudgetConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBudgetConfig())
	}
	if got := budget.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := budget.EmitterCount(); got != 0 {
		t.Fatalf("EmitterCount() = %d, want 0", got)
	}
	wantStrings(t, "Emitters()", budget.Emitters(), nil)
	if view, ok := budget.Emitter("spark"); ok || view.Emitter != "" {
		t.Fatalf("Emitter(spark) = %+v/%v, want no emitter", view, ok)
	}
	if got := budget.Active(); got != 0 {
		t.Fatalf("Active() = %d, want 0", got)
	}
	if got := budget.Pool(); got != testBudgetConfig().MaxActive {
		t.Fatalf("Pool() = %d, want the whole budget free", got)
	}
	if got := budget.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := budget.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := budget.LastEmit(); got != (impl.EmitReceipt{}) {
		t.Fatalf("LastEmit() = %+v, want zero", got)
	}
	if got := budget.LastRecycle(); got != (impl.RecycleReport{}) {
		t.Fatalf("LastRecycle() = %+v, want zero", got)
	}
	if got := budget.LastRebalance(); got != (impl.RebalanceReport{}) {
		t.Fatalf("LastRebalance() = %+v, want zero", got)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	budget := newBudget(t)
	createEmitter(t, budget, "spark", 60)
	createEmitter(t, budget, "ember", 30)
	tight := testBudgetConfig()
	tight.MaxEmitters = 1
	if err := budget.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the emitter count = %v, want ErrConfig", err)
	}
	if got := budget.Config(); got != testBudgetConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxEmitters:  8,
		MaxParticles: 128,
		MaxActive:    200,
		MaxScan:      40,
	}
	if err := budget.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := budget.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := createEmitter(t, budget, "smoke", 100); got.Ceiling != 100 || got.Revision != 3 {
		t.Fatalf("Create(smoke) = %+v, want the wider ceiling at revision 3", got)
	}
	if err := budget.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := budget.Configure(impl.Config{
		MaxEmitters:  8,
		MaxParticles: 0,
		MaxActive:    200,
		MaxScan:      40,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero particle ceiling = %v, want ErrConfig", err)
	}
	if got := budget.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := budget.Stats()
	if stats.Creates != 3 || stats.Rejects != 3 || stats.Emitters != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three emitters and three rejections", stats)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCreateEmitterTable(t *testing.T) {
	cfg := impl.Config{MaxEmitters: 3, MaxParticles: 64, MaxActive: 100, MaxScan: 32}
	budget := impl.NewParticleBudget(cfg)
	createEmitter(t, budget, "spark", 60)
	if _, err := budget.Create("spark", 30); !errors.Is(err, impl.ErrDuplicateEmitter) {
		t.Fatalf("repeated Create = %v, want ErrDuplicateEmitter", err)
	}
	if _, err := budget.Create("", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Create with an empty name = %v, want ErrArgument", err)
	}
	if _, err := budget.Create("ember", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Create with a zero ceiling = %v, want ErrArgument", err)
	}
	if _, err := budget.Create("ember", 65); !errors.Is(err, impl.ErrEmitterCeiling) {
		t.Fatalf("Create above the particle ceiling = %v, want ErrEmitterCeiling", err)
	}
	createEmitter(t, budget, "ember", 30)
	createEmitter(t, budget, "smoke", 20)
	if _, err := budget.Create("dust", 10); !errors.Is(err, impl.ErrEmitterLimit) {
		t.Fatalf("Create past the emitter capacity = %v, want ErrEmitterLimit", err)
	}
	if got := budget.EmitterCount(); got != 3 {
		t.Fatalf("EmitterCount() = %d, want 3", got)
	}
	wantStrings(t, "Emitters()", budget.Emitters(), []string{"ember", "smoke", "spark"})
	if view, ok := budget.Emitter("spark"); !ok || view != (impl.EmitterView{Emitter: "spark", Ceiling: 60, Active: 0, Revision: 1}) {
		t.Fatalf("Emitter(spark) = %+v/%v, want the declared ceiling", view, ok)
	}
	if got := budget.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if got := budget.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := budget.Summary(); got != (impl.Summary{Emitters: 3, Active: 0, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three empty emitters", got)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEmitGrowsEmitterAndTotal(t *testing.T) {
	budget := newBudget(t)
	createEmitter(t, budget, "e1", 30)
	createEmitter(t, budget, "e2", 20)
	first := emitParticles(t, budget, "e1", 12)
	if first != (impl.EmitReceipt{Emitter: "e1", Count: 12, Active: 12, Total: 12, Scanned: first.Scanned, Revision: 3}) {
		t.Fatalf("Emit(e1, 12) = %+v, want twelve particles at revision 3", first)
	}
	second := emitParticles(t, budget, "e1", 8)
	if second.Active != 20 || second.Total != 20 || second.Revision != 4 {
		t.Fatalf("Emit(e1, 8) = %+v, want twenty particles at revision 4", second)
	}
	third := emitParticles(t, budget, "e2", 5)
	if third.Active != 5 || third.Total != 25 || third.Revision != 5 {
		t.Fatalf("Emit(e2, 5) = %+v, want twenty-five particles at revision 5", third)
	}
	if view, ok := budget.Emitter("e1"); !ok || view != (impl.EmitterView{
		Emitter: "e1", Ceiling: 30, Active: 20, Emitted: 20, Recycled: 0, Dropped: 0, Revision: 4,
	}) {
		t.Fatalf("Emitter(e1) = %+v/%v, want twenty particles", view, ok)
	}
	if got := budget.Active(); got != 25 {
		t.Fatalf("Active() = %d, want 25", got)
	}
	if got := budget.Pool(); got != 75 {
		t.Fatalf("Pool() = %d, want 75", got)
	}
	stats := budget.Stats()
	if stats.Emits != 3 || stats.Emitted != 25 || stats.Active != 25 || stats.Emitters != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three emissions", stats)
	}
	if got := budget.LastEmit(); got.Emitter != "e2" || got.Count != 5 || got.Total != 25 {
		t.Fatalf("LastEmit() = %+v, want the last e2 emission", got)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecycleReturnsParticles(t *testing.T) {
	budget := newBudget(t)
	createEmitter(t, budget, "e1", 30)
	emitParticles(t, budget, "e1", 12)
	first := recycleParticles(t, budget, "e1", 5)
	if first != (impl.RecycleReport{Emitter: "e1", Count: 5, Active: 7, Total: 7, Scanned: first.Scanned, Revision: 3}) {
		t.Fatalf("Recycle(e1, 5) = %+v, want seven particles at revision 3", first)
	}
	second := recycleParticles(t, budget, "e1", 7)
	if second.Active != 0 || second.Total != 0 || second.Revision != 4 {
		t.Fatalf("Recycle(e1, 7) = %+v, want an empty emitter at revision 4", second)
	}
	if got := emitParticles(t, budget, "e1", 30); got.Active != 30 || got.Revision != 5 {
		t.Fatalf("Emit(e1, 30) = %+v, want the ceiling reached at revision 5", got)
	}
	if _, err := budget.Emit("e1", 1); !errors.Is(err, impl.ErrEmitterCeiling) {
		t.Fatalf("Emit past the ceiling = %v, want ErrEmitterCeiling", err)
	}
	stats := budget.Stats()
	if stats.Recycles != 2 || stats.Recycled != 12 || stats.Emits != 2 || stats.Rejects != 1 || stats.Active != 30 {
		t.Fatalf("Stats() = %+v, want two recycles and one rejection", stats)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRebalanceIsExplicitPass(t *testing.T) {
	budget := newBudget(t)
	createEmitter(t, budget, "spark", 20)
	createEmitter(t, budget, "ember", 10)
	emitParticles(t, budget, "spark", 20)
	emitParticles(t, budget, "ember", 10)
	report := rebalanceBudget(t, budget)
	if report != (impl.RebalanceReport{Before: 30, After: 30, Dropped: 0, Scanned: report.Scanned, Revision: 4}) {
		t.Fatalf("Rebalance() = %+v, want no change at revision 4", report)
	}
	if view, ok := budget.Emitter("spark"); !ok || view.Active != 20 || view.Ceiling != 20 || view.Dropped != 0 {
		t.Fatalf("Emitter(spark) after the rebalance = %+v/%v, want twenty particles kept", view, ok)
	}
	if got := budget.Active(); got != 30 {
		t.Fatalf("Active() = %d, want 30", got)
	}
	stats := budget.Stats()
	if stats.Rebalances != 1 || stats.Dropped != 0 || stats.Emits != 2 || stats.Rejects != 0 {
		t.Fatalf("Stats() = %+v, want a single rebalance pass without drops", stats)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestGlobalBudgetRejectsEmit(t *testing.T) {
	cfg := impl.Config{MaxEmitters: 4, MaxParticles: 50, MaxActive: 20, MaxScan: 32}
	budget := impl.NewParticleBudget(cfg)
	createEmitter(t, budget, "a", 50)
	createEmitter(t, budget, "b", 50)
	emitParticles(t, budget, "a", 15)
	emitParticles(t, budget, "b", 5)
	if _, err := budget.Emit("a", 1); !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("Emit past the global budget = %v, want ErrBudget", err)
	}
	if got := recycleParticles(t, budget, "b", 5); got.Active != 0 || got.Total != 15 || got.Revision != 5 {
		t.Fatalf("Recycle(b, 5) = %+v, want the whole emitter recycled at revision 5", got)
	}
	if got := emitParticles(t, budget, "a", 5); got.Active != 20 || got.Total != 20 || got.Revision != 6 {
		t.Fatalf("Emit(a, 5) = %+v, want the budget filled at revision 6", got)
	}
	if _, err := budget.Emit("a", 1); !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("Emit past the refilled budget = %v, want ErrBudget", err)
	}
	stats := budget.Stats()
	if stats.Rejects != 2 || stats.Emits != 3 || stats.Recycles != 1 || stats.Active != 20 {
		t.Fatalf("Stats() = %+v, want three emissions and two rejections", stats)
	}
	if i := budget.Pool(); i != 0 {
		t.Fatalf("Pool() = %d, want an exhausted budget", i)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectParticleArguments(t *testing.T) {
	budget := newBudget(t)
	if _, err := budget.Create("", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Create with an empty name = %v, want ErrArgument", err)
	}
	if _, err := budget.Emit("ghost", 1); !errors.Is(err, impl.ErrUnknownEmitter) {
		t.Fatalf("Emit for an unknown emitter = %v, want ErrUnknownEmitter", err)
	}
	createEmitter(t, budget, "a", 10)
	if _, err := budget.Emit("a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Emit of zero particles = %v, want ErrArgument", err)
	}
	if _, err := budget.Emit("a", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Emit of negative particles = %v, want ErrArgument", err)
	}
	if _, err := budget.Recycle("ghost", 1); !errors.Is(err, impl.ErrUnknownEmitter) {
		t.Fatalf("Recycle for an unknown emitter = %v, want ErrUnknownEmitter", err)
	}
	if _, err := budget.Recycle("a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Recycle of zero particles = %v, want ErrArgument", err)
	}
	if _, err := budget.Emit("a", 11); !errors.Is(err, impl.ErrEmitterCeiling) {
		t.Fatalf("Emit past the ceiling = %v, want ErrEmitterCeiling", err)
	}
	emitParticles(t, budget, "a", 1)
	if _, err := budget.Destroy("a"); !errors.Is(err, impl.ErrEmitterActive) {
		t.Fatalf("Destroy of an active emitter = %v, want ErrEmitterActive", err)
	}
	if _, err := budget.Destroy("ghost"); !errors.Is(err, impl.ErrUnknownEmitter) {
		t.Fatalf("Destroy of an unknown emitter = %v, want ErrUnknownEmitter", err)
	}
	stats := budget.Stats()
	if stats.Rejects != 9 || stats.Emits != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want nine rejections and one emission", stats)
	}
	if got := budget.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmissionTicketMisuse(t *testing.T) {
	budget := newBudget(t)
	createEmitter(t, budget, "a", 30)
	ticket, err := budget.BeginEmit("a", 10)
	if err != nil {
		t.Fatalf("BeginEmit(a, 10): %v", err)
	}
	checkScanned(t, ticket.Scanned, testBudgetConfig().MaxScan)
	if ticket.Generation != 1 || ticket.Emitter != "a" || ticket.Count != 10 {
		t.Fatalf("BeginEmit(a, 10) = %+v, want a reservation at revision 1", ticket)
	}
	if _, err := budget.BeginEmit("a", 5); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("second BeginEmit = %v, want ErrPending", err)
	}
	if _, err := budget.CommitEmit(impl.Ticket{}); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitEmit of a zero ticket = %v, want ErrTicket", err)
	}
	if err := budget.AbortEmit(ticket); err != nil {
		t.Fatalf("AbortEmit: %v", err)
	}
	if _, err := budget.CommitEmit(ticket); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("CommitEmit after the abort = %v, want ErrTicket", err)
	}
	opened, err := budget.BeginEmit("a", 20)
	if err != nil {
		t.Fatalf("BeginEmit(a, 20): %v", err)
	}
	if got := commitEmit(t, budget, opened); got.Active != 20 || got.Revision != 2 {
		t.Fatalf("CommitEmit = %+v, want twenty particles at revision 2", got)
	}
	if _, err := budget.CommitEmit(opened); !errors.Is(err, impl.ErrTicket) {
		t.Fatalf("repeated CommitEmit = %v, want ErrTicket", err)
	}
	if _, err := budget.BeginEmit("a", 15); !errors.Is(err, impl.ErrEmitterCeiling) {
		t.Fatalf("BeginEmit past the ceiling = %v, want ErrEmitterCeiling", err)
	}
	stats := budget.Stats()
	if stats.Emits != 1 || stats.Rejects != 5 || stats.Active != 20 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one emission and five rejections", stats)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPendingReservationBlocksWrites(t *testing.T) {
	budget := newBudget(t)
	createEmitter(t, budget, "a", 30)
	createEmitter(t, budget, "b", 30)
	ticket, err := budget.BeginEmit("a", 20)
	if err != nil {
		t.Fatalf("BeginEmit(a, 20): %v", err)
	}
	if _, err := budget.Emit("a", 5); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("Emit while a reservation is open = %v, want ErrPending", err)
	}
	if _, err := budget.Rebalance(); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("Rebalance while a reservation is open = %v, want ErrPending", err)
	}
	if _, err := budget.Snapshot(); !errors.Is(err, impl.ErrPending) {
		t.Fatalf("Snapshot while a reservation is open = %v, want ErrPending", err)
	}
	if err := budget.AbortEmit(ticket); err != nil {
		t.Fatalf("AbortEmit: %v", err)
	}
	if got := emitParticles(t, budget, "a", 5); got.Active != 5 || got.Revision != 3 {
		t.Fatalf("Emit after the abort = %+v, want five particles at revision 3", got)
	}
	stats := budget.Stats()
	if stats.Emits != 1 || stats.Rejects != 3 || stats.Active != 5 {
		t.Fatalf("Stats() = %+v, want one emission and three rejections", stats)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEmitterAndCeilingQuota(t *testing.T) {
	cfg := impl.Config{MaxEmitters: 2, MaxParticles: 10, MaxActive: 100, MaxScan: 32}
	budget := impl.NewParticleBudget(cfg)
	createEmitter(t, budget, "a", 10)
	createEmitter(t, budget, "b", 10)
	emitParticles(t, budget, "a", 10)
	if _, err := budget.Emit("a", 1); !errors.Is(err, impl.ErrEmitterCeiling) {
		t.Fatalf("Emit past the emitter ceiling = %v, want ErrEmitterCeiling", err)
	}
	if _, err := budget.Create("c", 5); !errors.Is(err, impl.ErrEmitterLimit) {
		t.Fatalf("Create past the emitter capacity = %v, want ErrEmitterLimit", err)
	}
	emitParticles(t, budget, "b", 10)
	if _, err := budget.Emit("b", 1); !errors.Is(err, impl.ErrEmitterCeiling) {
		t.Fatalf("Emit past the second emitter ceiling = %v, want ErrEmitterCeiling", err)
	}
	if got := recycleParticles(t, budget, "a", 4); got.Active != 6 || got.Revision != 5 {
		t.Fatalf("Recycle(a, 4) = %+v, want six particles at revision 5", got)
	}
	if got := emitParticles(t, budget, "a", 4); got.Active != 10 || got.Revision != 6 {
		t.Fatalf("Emit(a, 4) = %+v, want the ceiling reached again", got)
	}
	stats := budget.Stats()
	if stats.Rejects != 3 || stats.Emits != 3 || stats.Recycles != 1 || stats.Active != 20 {
		t.Fatalf("Stats() = %+v, want three emissions and three rejections", stats)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBudgetReconciliationAndScanBound(t *testing.T) {
	budget := newBudget(t)
	createEmitter(t, budget, "a", 20)
	createEmitter(t, budget, "b", 20)
	createEmitter(t, budget, "c", 20)
	emitParticles(t, budget, "a", 5)
	emitParticles(t, budget, "b", 6)
	emitParticles(t, budget, "c", 7)
	recycleParticles(t, budget, "b", 2)
	rebalanceBudget(t, budget)
	var sum int32
	for _, name := range budget.Emitters() {
		view, ok := budget.Emitter(name)
		if !ok {
			t.Fatalf("Emitter(%s) is missing from the table", name)
		}
		sum += view.Active
	}
	if sum != budget.Active() {
		t.Fatalf("sum of emitter particles = %d, want %d", sum, budget.Active())
	}
	if got := budget.Active(); got != 16 {
		t.Fatalf("Active() = %d, want 16", got)
	}
	if got := budget.Pool(); got != testBudgetConfig().MaxActive-16 {
		t.Fatalf("Pool() = %d, want the rest of the budget", got)
	}
	if got := budget.Summary(); got != (impl.Summary{Emitters: 3, Active: 16, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want three emitters over sixteen particles", got)
	}
	stats := budget.Stats()
	if stats.Emits != 3 || stats.Recycles != 1 || stats.Rebalances != 1 || stats.Emitted != 18 || stats.Recycled != 2 {
		t.Fatalf("Stats() = %+v, want the emission and recycle counters", stats)
	}
	if stats.Comparisons < 1 || stats.Comparisons > int64(5*testBudgetConfig().MaxScan) {
		t.Fatalf("Stats().Comparisons = %d, want the operations inside the scan budget", stats.Comparisons)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsBudget(t *testing.T) {
	source := newBudget(t)
	createEmitter(t, source, "spark", 60)
	createEmitter(t, source, "ember", 30)
	emitParticles(t, source, "spark", 45)
	emitParticles(t, source, "spark", 10)
	emitParticles(t, source, "ember", 12)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewParticleBudget(impl.Config{
		MaxEmitters:  8,
		MaxParticles: 128,
		MaxActive:    200,
		MaxScan:      40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBudgetConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.Active(); got != 67 {
		t.Fatalf("Active() after restore = %d, want 67", got)
	}
	if view, ok := fresh.Emitter("spark"); !ok || view != (impl.EmitterView{
		Emitter: "spark", Ceiling: 60, Active: 55, Emitted: 55, Recycled: 0, Dropped: 0, Revision: 4,
	}) {
		t.Fatalf("Emitter(spark) after restore = %+v/%v, want fifty-five particles", view, ok)
	}
	if view, ok := fresh.Emitter("ember"); !ok || view.Active != 12 || view.Ceiling != 30 {
		t.Fatalf("Emitter(ember) after restore = %+v/%v, want twelve particles", view, ok)
	}
	if got := fresh.Pool(); got != 33 {
		t.Fatalf("Pool() after restore = %d, want 33", got)
	}
	stats := fresh.Stats()
	if stats.Emits != 3 || stats.Emitted != 67 || stats.Restores != 1 || stats.Active != 67 || stats.Emitters != 2 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := emitParticles(t, fresh, "spark", 5); got.Active != 60 || got.Total != 72 || got.Revision != 6 {
		t.Fatalf("Emit after restore = %+v, want the ceiling reached at revision 6", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newBudget(t)
	createEmitter(t, source, "a", 30)
	emitParticles(t, source, "a", 10)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newBudget(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-particle-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Active(); got != 10 {
			t.Fatalf("Active() after rejected payload %d = %d, want 10", i, got)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := emitParticles(t, fresh, "a", 5); got.Active != 15 || got.Revision != 3 {
		t.Fatalf("Emit after rejected payloads = %+v, want fifteen particles at revision 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelEmitsOnDistinctEmitters(t *testing.T) {
	cfg := impl.Config{MaxEmitters: 8, MaxParticles: 50, MaxActive: 400, MaxScan: 64}
	budget := impl.NewParticleBudget(cfg)
	names := []string{"e0", "e1", "e2", "e3", "e4", "e5"}
	for _, name := range names {
		createEmitter(t, budget, name, 50)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := budget.Emit(name, 10); err != nil {
				failures <- err
			}
		}(name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Emit: %v", err)
	}
	if got := budget.Active(); got != 60 {
		t.Fatalf("Active() = %d, want 60", got)
	}
	stats := budget.Stats()
	if stats.Emits != int64(len(names)) || stats.Rejects != 0 || stats.Active != 60 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want one emission per emitter", stats)
	}
	if err := budget.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
