package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-slo-burn-budget"
)

func testBudgetConfig() impl.Config {
	return impl.Config{
		MaxWindows:      8,
		MaxDeductions:   16,
		MaxReservations: 4,
		BurnSpan:        3,
		MaxScan:         32,
	}
}

func newBudget(t *testing.T) *impl.SLOBurnBudget {
	t.Helper()
	return impl.NewSLOBurnBudget(testBudgetConfig())
}

func mustOpen(t *testing.T, table *impl.SLOBurnBudget, id string, budget int64) impl.WindowView {
	t.Helper()
	view, err := table.OpenWindow(id, budget)
	if err != nil {
		t.Fatalf("OpenWindow(%s, %d): %v", id, budget, err)
	}
	return view
}

func mustDeduct(t *testing.T, table *impl.SLOBurnBudget, id string, token string, amount int64) impl.DeductReceipt {
	t.Helper()
	receipt, err := table.Deduct(id, token, amount)
	if err != nil {
		t.Fatalf("Deduct(%s, %s, %d): %v", id, token, amount, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustReserve(t *testing.T, table *impl.SLOBurnBudget, id string, amount int64) impl.Reservation {
	t.Helper()
	reservation, err := table.ReserveDeduction(id, amount)
	if err != nil {
		t.Fatalf("ReserveDeduction(%s, %d): %v", id, amount, err)
	}
	return reservation
}

func mustCommit(t *testing.T, table *impl.SLOBurnBudget, id uint64) impl.DeductReceipt {
	t.Helper()
	receipt, err := table.CommitDeduction(id)
	if err != nil {
		t.Fatalf("CommitDeduction(%d): %v", id, err)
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

func TestNewBudgetReportsEmptyState(t *testing.T) {
	table := impl.NewSLOBurnBudget(testBudgetConfig())
	if got := table.Config(); got != testBudgetConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBudgetConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.WindowCount(); got != 0 {
		t.Fatalf("WindowCount() = %d, want 0", got)
	}
	if got := table.Windows(); len(got) != 0 {
		t.Fatalf("Windows() = %v, want none", got)
	}
	if view, ok := table.Window("w1"); ok || view.ID != "" {
		t.Fatalf("Window(w1) = %+v/%v, want an unknown window", view, ok)
	}
	if view, ok := table.Balance("w1"); ok || view.Window != "" {
		t.Fatalf("Balance(w1) = %+v/%v, want an unknown window", view, ok)
	}
	if got, ok := table.Available("w1"); ok || got != 0 {
		t.Fatalf("Available(w1) = %d/%v, want an unknown window", got, ok)
	}
	if view, ok := table.BurnRate("w1"); ok || view.Window != "" {
		t.Fatalf("BurnRate(w1) = %+v/%v, want an unknown window", view, ok)
	}
	if view, ok := table.Reservation(1); ok || view.ID != 0 {
		t.Fatalf("Reservation(1) = %+v/%v, want an unknown reservation", view, ok)
	}
	if got := table.Reservations(); len(got) != 0 {
		t.Fatalf("Reservations() = %v, want none", got)
	}
	if got := table.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() = %d, want 0", got)
	}
	if view, ok := table.Deduction(1); ok || view.ID != 0 {
		t.Fatalf("Deduction(1) = %+v/%v, want an unknown record", view, ok)
	}
	if got := table.Deductions("w1"); len(got) != 0 {
		t.Fatalf("Deductions(w1) = %+v, want none", got)
	}
	if got := table.DeductionCount("w1"); got != 0 {
		t.Fatalf("DeductionCount(w1) = %d, want 0", got)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastDeduct(); got != (impl.DeductReceipt{}) {
		t.Fatalf("LastDeduct() = %+v, want zero", got)
	}
	if got := table.LastReserve(); got != (impl.Reservation{}) {
		t.Fatalf("LastReserve() = %+v, want zero", got)
	}
	if got := table.LastCleanup(); got != (impl.CleanupReport{}) {
		t.Fatalf("LastCleanup() = %+v, want zero", got)
	}
	if got := table.LastBurn(); got != (impl.BurnView{}) {
		t.Fatalf("LastBurn() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newBudget(t)
	mustOpen(t, table, "w1", 1000)
	mustDeduct(t, table, "w1", "t1", 100)
	mustDeduct(t, table, "w1", "t2", 50)
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxWindows = 0 },
		func(c *impl.Config) { c.MaxDeductions = 0 },
		func(c *impl.Config) { c.MaxReservations = 0 },
		func(c *impl.Config) { c.BurnSpan = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		cfg := testBudgetConfig()
		patch(&cfg)
		if err := table.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	tight := testBudgetConfig()
	tight.MaxDeductions = 1
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the record count = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testBudgetConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	stats := table.Stats()
	if stats.Opened != 1 || stats.Deducted != 2 || stats.Rejected != 6 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one window and six rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newBudget(t)
	first := mustOpen(t, table, "w1", 1000)
	wide := impl.Config{
		MaxWindows:      12,
		MaxDeductions:   24,
		MaxReservations: 8,
		BurnSpan:        4,
		MaxScan:         48,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view, ok := table.Window("w1"); !ok || view != first {
		t.Fatalf("Window(w1) = %+v/%v, want the opened window kept", view, ok)
	}
	mustOpen(t, table, "w2", 500)
	if got := table.WindowCount(); got != 2 {
		t.Fatalf("WindowCount() = %d, want 2", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want configured bounds to leave the revision alone", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenWindowAndBalance(t *testing.T) {
	table := newBudget(t)
	first := mustOpen(t, table, "w1", 1000)
	if first != (impl.WindowView{ID: "w1", Budget: 1000, Consumed: 0, Balance: 1000, Records: 0, Revision: 1}) {
		t.Fatalf("OpenWindow(w1) = %+v, want a full budget at revision 1", first)
	}
	if view, ok := table.Balance("w1"); !ok || view != (impl.BalanceView{Window: "w1", Budget: 1000, Cleaned: 0, Records: 0, Consumed: 0, Balance: 1000, Revision: 1}) {
		t.Fatalf("Balance(w1) = %+v/%v, want the whole budget", view, ok)
	}
	if got, ok := table.Available("w1"); !ok || got != 1000 {
		t.Fatalf("Available(w1) = %d/%v, want 1000", got, ok)
	}
	mustOpen(t, table, "w2", 500)
	wantStrings(t, "Windows()", table.Windows(), []string{"w1", "w2"})
	if got := table.WindowCount(); got != 2 {
		t.Fatalf("WindowCount() = %d, want 2", got)
	}
	if got := table.Summary(); got != (impl.Summary{Windows: 2, Records: 0, Reservations: 0, Consumed: 0, Balance: 1500, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two untouched windows", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeductAndBurnRate(t *testing.T) {
	table := newBudget(t)
	mustOpen(t, table, "w1", 1000)
	first := mustDeduct(t, table, "w1", "t1", 300)
	first.Scanned = 0
	if first != (impl.DeductReceipt{Window: "w1", Record: 1, Token: "t1", Amount: 300, Consumed: 300, Balance: 700, Burn: 30, Revision: 2}) {
		t.Fatalf("Deduct(t1, 300) = %+v, want the first record at revision 2", first)
	}
	mustDeduct(t, table, "w1", "t2", 200)
	third := mustDeduct(t, table, "w1", "t3", 100)
	third.Scanned = 0
	if third != (impl.DeductReceipt{Window: "w1", Record: 3, Token: "t3", Amount: 100, Consumed: 600, Balance: 400, Burn: 60, Revision: 4}) {
		t.Fatalf("Deduct(t3, 100) = %+v, want a 60 percent burn at revision 4", third)
	}
	if view, ok := table.BurnRate("w1"); !ok || view != (impl.BurnView{Window: "w1", Rate: 60, Consumed: 600, Samples: 3, Revision: 4}) {
		t.Fatalf("BurnRate(w1) = %+v/%v, want the newest three records", view, ok)
	}
	if got := table.LastBurn(); got.Rate != 60 {
		t.Fatalf("LastBurn() = %+v, want the served rate", got)
	}
	fourth := mustDeduct(t, table, "w1", "t4", 50)
	fourth.Scanned = 0
	if fourth.Burn != 35 || fourth.Balance != 350 || fourth.Revision != 5 {
		t.Fatalf("Deduct(t4, 50) = %+v, want the span rolled to 35 percent", fourth)
	}
	if view, ok := table.Balance("w1"); !ok || view != (impl.BalanceView{Window: "w1", Budget: 1000, Cleaned: 0, Records: 4, Consumed: 650, Balance: 350, Revision: 5}) {
		t.Fatalf("Balance(w1) = %+v/%v, want 650 consumed over four records", view, ok)
	}
	wantDeductions := []impl.DeductionView{
		{ID: 1, Window: "w1", Token: "t1", Amount: 300, Revision: 2},
		{ID: 2, Window: "w1", Token: "t2", Amount: 200, Revision: 3},
		{ID: 3, Window: "w1", Token: "t3", Amount: 100, Revision: 4},
		{ID: 4, Window: "w1", Token: "t4", Amount: 50, Revision: 5},
	}
	if got := table.Deductions("w1"); !slices.Equal(got, wantDeductions) {
		t.Fatalf("Deductions(w1) = %+v, want %+v", got, wantDeductions)
	}
	if view, ok := table.Deduction(2); !ok || view != (impl.DeductionView{ID: 2, Window: "w1", Token: "t2", Amount: 200, Revision: 3}) {
		t.Fatalf("Deduction(2) = %+v/%v, want the second record", view, ok)
	}
	stats := table.Stats()
	if stats.Opened != 1 || stats.Deducted != 4 || stats.Consumed != 650 || stats.Balance != 350 {
		t.Fatalf("Stats() = %+v, want four deductions", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReserveCommitAndAbort(t *testing.T) {
	table := newBudget(t)
	mustOpen(t, table, "w1", 1000)
	reservation := mustReserve(t, table, "w1", 400)
	if reservation != (impl.Reservation{ID: 1, Window: "w1", Amount: 400, Revision: 2}) {
		t.Fatalf("ReserveDeduction(w1, 400) = %+v, want the first reservation", reservation)
	}
	if got := table.LastReserve(); got != reservation {
		t.Fatalf("LastReserve() = %+v, want %+v", got, reservation)
	}
	if got, ok := table.Available("w1"); !ok || got != 600 {
		t.Fatalf("Available(w1) = %d/%v, want 600 after the reservation", got, ok)
	}
	if view, ok := table.Balance("w1"); !ok || view.Consumed != 0 || view.Balance != 1000 {
		t.Fatalf("Balance(w1) = %+v/%v, want the reservation not posted yet", view, ok)
	}
	receipt := mustCommit(t, table, 1)
	receipt.Scanned = 0
	if receipt != (impl.DeductReceipt{Window: "w1", Record: 1, Token: "", Amount: 400, Consumed: 400, Balance: 600, Burn: 40, Revision: 3}) {
		t.Fatalf("CommitDeduction(1) = %+v, want the reservation posted at revision 3", receipt)
	}
	if got, ok := table.Available("w1"); !ok || got != 600 {
		t.Fatalf("Available(w1) after commit = %d/%v, want 600", got, ok)
	}
	second := mustReserve(t, table, "w1", 200)
	if second.ID != 2 || second.Revision != 4 {
		t.Fatalf("ReserveDeduction(w1, 200) = %+v, want the second reservation at revision 4", second)
	}
	if got, ok := table.Available("w1"); !ok || got != 400 {
		t.Fatalf("Available(w1) with a second claim = %d/%v, want 400", got, ok)
	}
	if err := table.AbortDeduction(2); err != nil {
		t.Fatalf("AbortDeduction(2): %v", err)
	}
	if got, ok := table.Available("w1"); !ok || got != 600 {
		t.Fatalf("Available(w1) after abort = %d/%v, want 600", got, ok)
	}
	stats := table.Stats()
	if stats.Reserved != 2 || stats.Committed != 1 || stats.Aborted != 1 || stats.Consumed != 400 {
		t.Fatalf("Stats() = %+v, want two reservations with one commit and one abort", stats)
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCleanupKeepsBalance(t *testing.T) {
	table := newBudget(t)
	mustOpen(t, table, "w1", 1000)
	for _, token := range []string{"t1", "t2", "t3", "t4", "t5"} {
		mustDeduct(t, table, "w1", token, 100)
	}
	if view, ok := table.Balance("w1"); !ok || view.Consumed != 500 || view.Balance != 500 {
		t.Fatalf("Balance(w1) = %+v/%v, want 500 consumed and 500 left", view, ok)
	}
	report, err := table.Cleanup("w1", 3)
	if err != nil {
		t.Fatalf("Cleanup(w1, 3): %v", err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.CleanupReport{Window: "w1", Removed: 2, Kept: 3, Cleaned: 200, Balance: 500, Revision: 7}) {
		t.Fatalf("Cleanup(w1, 3) = %+v, want two old records dropped at revision 7", report)
	}
	if got := table.LastCleanup(); got.Removed != 2 || got.Kept != 3 {
		t.Fatalf("LastCleanup() = %+v, want the accepted pass", got)
	}
	if view, ok := table.Balance("w1"); !ok || view != (impl.BalanceView{Window: "w1", Budget: 1000, Cleaned: 200, Records: 3, Consumed: 500, Balance: 500, Revision: 7}) {
		t.Fatalf("Balance(w1) after cleanup = %+v/%v, want the cleaned amount kept", view, ok)
	}
	recomputed, err := table.Recompute("w1")
	if err != nil {
		t.Fatalf("Recompute(w1): %v", err)
	}
	if recomputed != (impl.BalanceView{Window: "w1", Budget: 1000, Cleaned: 200, Records: 3, Consumed: 500, Balance: 500, Revision: 7}) {
		t.Fatalf("Recompute(w1) = %+v, want the books to add up", recomputed)
	}
	if view, ok := table.BurnRate("w1"); !ok || view != (impl.BurnView{Window: "w1", Rate: 30, Consumed: 300, Samples: 3, Revision: 7}) {
		t.Fatalf("BurnRate(w1) = %+v/%v, want the burned rate over the kept records", view, ok)
	}
	last := mustDeduct(t, table, "w1", "t6", 50)
	if last.Burn != 25 || last.Balance != 450 || last.Revision != 8 {
		t.Fatalf("Deduct(t6, 50) = %+v, want the span to slide after cleanup", last)
	}
	stats := table.Stats()
	if stats.Cleanups != 1 || stats.Recomputes != 1 || stats.Deducted != 6 {
		t.Fatalf("Stats() = %+v, want one cleanup and one recompute", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadWindowsAndDeductions(t *testing.T) {
	table := newBudget(t)
	if _, err := table.OpenWindow("", 1000); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenWindow with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := table.OpenWindow("w1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenWindow with a zero budget = %v, want ErrArgument", err)
	}
	if _, err := table.OpenWindow("w1", -5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenWindow with a negative budget = %v, want ErrArgument", err)
	}
	mustOpen(t, table, "w1", 1000)
	if _, err := table.OpenWindow("w1", 500); !errors.Is(err, impl.ErrDuplicateWindow) {
		t.Fatalf("repeated OpenWindow = %v, want ErrDuplicateWindow", err)
	}
	if _, err := table.Deduct("", "t1", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Deduct with an empty window = %v, want ErrArgument", err)
	}
	if _, err := table.Deduct("ghost", "t1", 10); !errors.Is(err, impl.ErrUnknownWindow) {
		t.Fatalf("Deduct on an unknown window = %v, want ErrUnknownWindow", err)
	}
	if _, err := table.Deduct("w1", "", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Deduct with an empty token = %v, want ErrArgument", err)
	}
	if _, err := table.Deduct("w1", "t1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Deduct with a zero amount = %v, want ErrArgument", err)
	}
	if _, err := table.Deduct("w1", "t1", 1200); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Deduct above the budget = %v, want ErrBudgetExceeded", err)
	}
	mustDeduct(t, table, "w1", "t1", 100)
	if view, ok := table.Balance("w1"); !ok || view.Consumed != 100 || view.Balance != 900 {
		t.Fatalf("Balance(w1) = %+v/%v, want one posted record", view, ok)
	}
	stats := table.Stats()
	if stats.Opened != 1 || stats.Deducted != 1 || stats.Rejected != 9 {
		t.Fatalf("Stats() = %+v, want one window and nine rejections", stats)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateTokenAndOversizedDeduction(t *testing.T) {
	table := newBudget(t)
	mustOpen(t, table, "w1", 1000)
	mustDeduct(t, table, "w1", "t1", 300)
	if _, err := table.Deduct("w1", "t1", 100); !errors.Is(err, impl.ErrDuplicateToken) {
		t.Fatalf("repeated deduction token = %v, want ErrDuplicateToken", err)
	}
	if _, err := table.Deduct("w1", "t2", 800); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Deduct above the remaining budget = %v, want ErrBudgetExceeded", err)
	}
	if _, err := table.Deduct("w1", "t2", 700); err != nil {
		t.Fatalf("Deduct(t2, 700): %v", err)
	}
	if _, err := table.Deduct("w1", "t3", 1); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Deduct with an exhausted budget = %v, want ErrBudgetExceeded", err)
	}
	if view, ok := table.Balance("w1"); !ok || view.Consumed != 1000 || view.Balance != 0 {
		t.Fatalf("Balance(w1) = %+v/%v, want the budget exhausted", view, ok)
	}
	stats := table.Stats()
	if stats.Deducted != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two deductions and three rejections", stats)
	}
	if got := table.DeductionCount("w1"); got != 2 {
		t.Fatalf("DeductionCount(w1) = %d, want 2", got)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReservationLifecycleViolations(t *testing.T) {
	table := newBudget(t)
	mustOpen(t, table, "w1", 1000)
	mustReserve(t, table, "w1", 400)
	if err := table.AbortDeduction(1); err != nil {
		t.Fatalf("AbortDeduction(1): %v", err)
	}
	if _, err := table.CommitDeduction(1); !errors.Is(err, impl.ErrReservationClosed) {
		t.Fatalf("CommitDeduction after abort = %v, want ErrReservationClosed", err)
	}
	if err := table.AbortDeduction(1); !errors.Is(err, impl.ErrReservationClosed) {
		t.Fatalf("repeated AbortDeduction = %v, want ErrReservationClosed", err)
	}
	if _, err := table.CommitDeduction(99); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("CommitDeduction of an unknown id = %v, want ErrUnknownReservation", err)
	}
	if err := table.AbortDeduction(99); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("AbortDeduction of an unknown id = %v, want ErrUnknownReservation", err)
	}
	if _, err := table.ReserveDeduction("ghost", 10); !errors.Is(err, impl.ErrUnknownWindow) {
		t.Fatalf("ReserveDeduction on an unknown window = %v, want ErrUnknownWindow", err)
	}
	if _, err := table.ReserveDeduction("w1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReserveDeduction with a zero amount = %v, want ErrArgument", err)
	}
	if got, ok := table.Available("w1"); !ok || got != 1000 {
		t.Fatalf("Available(w1) = %d/%v, want the aborted claim released", got, ok)
	}
	stats := table.Stats()
	if stats.Reserved != 1 || stats.Committed != 0 || stats.Aborted != 1 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want one aborted reservation and six rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWindowDeductionAndReservationQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxWindows:      2,
		MaxDeductions:   3,
		MaxReservations: 2,
		BurnSpan:        2,
		MaxScan:         32,
	}
	table := impl.NewSLOBurnBudget(cfg)
	mustOpen(t, table, "w1", 1000)
	mustOpen(t, table, "w2", 1000)
	if _, err := table.OpenWindow("w3", 1000); !errors.Is(err, impl.ErrWindowLimit) {
		t.Fatalf("OpenWindow past the window budget = %v, want ErrWindowLimit", err)
	}
	for _, token := range []string{"t1", "t2", "t3"} {
		mustDeduct(t, table, "w1", token, 100)
	}
	if _, err := table.Deduct("w1", "t4", 100); !errors.Is(err, impl.ErrDeductionLimit) {
		t.Fatalf("Deduct past the record budget = %v, want ErrDeductionLimit", err)
	}
	mustReserve(t, table, "w1", 200)
	second := mustReserve(t, table, "w2", 100)
	if _, err := table.ReserveDeduction("w1", 50); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("ReserveDeduction past the reservation budget = %v, want ErrReservationLimit", err)
	}
	if err := table.AbortDeduction(1); err != nil {
		t.Fatalf("AbortDeduction(1): %v", err)
	}
	third := mustReserve(t, table, "w1", 50)
	if third.ID != 3 || third.Revision != 9 {
		t.Fatalf("ReserveDeduction after abort = %+v, want reservation 3 at revision 9", third)
	}
	if got, ok := table.Available("w1"); !ok || got != 650 {
		t.Fatalf("Available(w1) = %d/%v, want 300 consumed and 50 held", got, ok)
	}
	if second.ID != 2 {
		t.Fatalf("second reservation = %+v, want identifier 2", second)
	}
	stats := table.Stats()
	if stats.Rejected != 3 || stats.Reserved != 3 || stats.Aborted != 1 {
		t.Fatalf("Stats() = %+v, want three reservations with three rejections", stats)
	}
	if got := table.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBurnSpanAndScanBudget(t *testing.T) {
	table := newBudget(t)
	mustOpen(t, table, "w1", 500)
	mustDeduct(t, table, "w1", "t1", 100)
	mustDeduct(t, table, "w1", "t2", 200)
	mustDeduct(t, table, "w1", "t3", 50)
	last := mustDeduct(t, table, "w1", "t4", 150)
	last.Scanned = 0
	if last.Burn != 40 || last.Consumed != 500 || last.Balance != 0 {
		t.Fatalf("Deduct(t4, 150) = %+v, want a 40 percent burn over the span", last)
	}
	if view, ok := table.BurnRate("w1"); !ok || view != (impl.BurnView{Window: "w1", Rate: 40, Consumed: 200, Samples: 2, Revision: 5}) {
		t.Fatalf("BurnRate(w1) = %+v/%v, want the newest two records", view, ok)
	}
	if view, ok := table.Balance("w1"); !ok || view != (impl.BalanceView{Window: "w1", Budget: 500, Cleaned: 0, Records: 4, Consumed: 500, Balance: 0, Revision: 5}) {
		t.Fatalf("Balance(w1) = %+v/%v, want the budget exhausted", view, ok)
	}
	recomputed, err := table.Recompute("w1")
	if err != nil {
		t.Fatalf("Recompute(w1): %v", err)
	}
	if recomputed.Consumed != 500 || recomputed.Balance != 0 {
		t.Fatalf("Recompute(w1) = %+v, want the same books", recomputed)
	}
	stats := table.Stats()
	if stats.Deducted != 4 || stats.Scanned < 1 || stats.Balance != 0 {
		t.Fatalf("Stats() = %+v, want four deductions with scan counters", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsBudget(t *testing.T) {
	source := newBudget(t)
	mustOpen(t, source, "w1", 1000)
	mustOpen(t, source, "w2", 500)
	mustDeduct(t, source, "w1", "t1", 300)
	mustDeduct(t, source, "w1", "t2", 200)
	mustReserve(t, source, "w2", 100)
	mustCommit(t, source, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSLOBurnBudget(impl.Config{
		MaxWindows:      12,
		MaxDeductions:   24,
		MaxReservations: 8,
		BurnSpan:        4,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBudgetConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.WindowCount(); got != 2 {
		t.Fatalf("WindowCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Balance("w1"); !ok || view != (impl.BalanceView{Window: "w1", Budget: 1000, Cleaned: 0, Records: 2, Consumed: 500, Balance: 500, Revision: 4}) {
		t.Fatalf("Balance(w1) after restore = %+v/%v, want the two records", view, ok)
	}
	if view, ok := fresh.Balance("w2"); !ok || view != (impl.BalanceView{Window: "w2", Budget: 500, Cleaned: 0, Records: 1, Consumed: 100, Balance: 400, Revision: 6}) {
		t.Fatalf("Balance(w2) after restore = %+v/%v, want the committed claim", view, ok)
	}
	if view, ok := fresh.Window("w1"); !ok || view != (impl.WindowView{ID: "w1", Budget: 1000, Consumed: 500, Balance: 500, Records: 2, Revision: 4}) {
		t.Fatalf("Window(w1) after restore = %+v/%v, want the restored shape", view, ok)
	}
	if got := fresh.DeductionCount("w1"); got != 2 {
		t.Fatalf("DeductionCount(w1) after restore = %d, want 2", got)
	}
	if got := fresh.DeductionCount("w2"); got != 1 {
		t.Fatalf("DeductionCount(w2) after restore = %d, want 1", got)
	}
	stats := fresh.Stats()
	if stats.Opened != 2 || stats.Deducted != 3 || stats.Reserved != 1 || stats.Committed != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	mustDeduct(t, fresh, "w2", "t3", 100)
	if view, ok := fresh.Balance("w2"); !ok || view.Balance != 300 {
		t.Fatalf("Balance(w2) after the restored deduction = %+v/%v, want 300 left", view, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	source := newBudget(t)
	mustOpen(t, source, "w1", 1000)
	mustDeduct(t, source, "w1", "t1", 100)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewSLOBurnBudget(testBudgetConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-budget-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Balance("w1"); !ok || view.Consumed != 100 || view.Balance != 900 {
			t.Fatalf("Balance(w1) after rejected payload %d = %+v/%v, want the posted record", i, view, ok)
		}
		if got := fresh.DeductionCount("w1"); got != 1 {
			t.Fatalf("DeductionCount(w1) after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelDeductionsOnDistinctWindows(t *testing.T) {
	table := newBudget(t)
	windows := []string{"w1", "w2", "w3"}
	for _, window := range windows {
		mustOpen(t, table, window, 1000)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(windows))
	tokens := []string{"t1", "t2", "t3"}
	for i, window := range windows {
		wg.Add(1)
		go func(window string, token string) {
			defer wg.Done()
			if _, err := table.Deduct(window, token, 100); err != nil {
				failures <- err
			}
		}(window, tokens[i])
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Deduct: %v", err)
	}
	for _, window := range windows {
		if view, ok := table.Balance(window); !ok || view.Consumed != 100 || view.Balance != 900 {
			t.Fatalf("Balance(%s) = %+v/%v, want one posted record", window, view, ok)
		}
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	stats := table.Stats()
	if stats.Opened != 3 || stats.Deducted != 3 || stats.Rejected != 0 || stats.Consumed != 300 {
		t.Fatalf("Stats() = %+v, want three distinct deductions", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
