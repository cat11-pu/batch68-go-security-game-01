package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-capacity-forecast-quota"
)

func testQuotaConfig() impl.Config {
	return impl.Config{
		TotalCapacity:   1000,
		MaxWindows:      8,
		MaxReservations: 4,
		MaxScan:         32,
	}
}

func newQuota(t *testing.T) *impl.CapacityForecastQuota {
	t.Helper()
	return impl.NewCapacityForecastQuota(testQuotaConfig())
}

func mustWindow(t *testing.T, table *impl.CapacityForecastQuota, id string, forecast int64) impl.WindowView {
	t.Helper()
	view, err := table.RegisterWindow(id, forecast)
	if err != nil {
		t.Fatalf("RegisterWindow(%s, %d): %v", id, forecast, err)
	}
	return view
}

func mustAllocate(t *testing.T, table *impl.CapacityForecastQuota, window string, amount int64) impl.AllocationReceipt {
	t.Helper()
	receipt, err := table.Allocate(window, amount)
	if err != nil {
		t.Fatalf("Allocate(%s, %d): %v", window, amount, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustRelease(t *testing.T, table *impl.CapacityForecastQuota, window string, amount int64) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := table.Release(window, amount)
	if err != nil {
		t.Fatalf("Release(%s, %d): %v", window, amount, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustReserve(t *testing.T, table *impl.CapacityForecastQuota, window string, amount int64) impl.Reservation {
	t.Helper()
	reservation, err := table.Reserve(window, amount)
	if err != nil {
		t.Fatalf("Reserve(%s, %d): %v", window, amount, err)
	}
	return reservation
}

func mustCommit(t *testing.T, table *impl.CapacityForecastQuota, id uint64) impl.AllocationReceipt {
	t.Helper()
	receipt, err := table.CommitReservation(id)
	if err != nil {
		t.Fatalf("CommitReservation(%d): %v", id, err)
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

func TestNewQuotaReportsEmptyState(t *testing.T) {
	table := impl.NewCapacityForecastQuota(testQuotaConfig())
	if got := table.Config(); got != testQuotaConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testQuotaConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.TotalCapacity(); got != 1000 {
		t.Fatalf("TotalCapacity() = %d, want 1000", got)
	}
	if got := table.WindowCount(); got != 0 {
		t.Fatalf("WindowCount() = %d, want 0", got)
	}
	if got := table.Windows(); len(got) != 0 {
		t.Fatalf("Windows() = %v, want none", got)
	}
	if got := table.Forecast(); len(got) != 0 {
		t.Fatalf("Forecast() = %+v, want none", got)
	}
	if got := table.Ledger(); len(got) != 0 {
		t.Fatalf("Ledger() = %+v, want none", got)
	}
	if got := table.Allocated(); got != 0 {
		t.Fatalf("Allocated() = %d, want 0", got)
	}
	if got := table.Reserved(); got != 0 {
		t.Fatalf("Reserved() = %d, want 0", got)
	}
	if got := table.Remaining(); got != 1000 {
		t.Fatalf("Remaining() = %d, want the whole capacity", got)
	}
	if got := table.ReservationCount(); got != 0 {
		t.Fatalf("ReservationCount() = %d, want 0", got)
	}
	if got := table.Reservations(); len(got) != 0 {
		t.Fatalf("Reservations() = %v, want none", got)
	}
	if view, ok := table.Window("w1"); ok || view.ID != "" {
		t.Fatalf("Window(w1) = %+v/%v, want an unknown window", view, ok)
	}
	if view, ok := table.Reservation(1); ok || view.ID != 0 {
		t.Fatalf("Reservation(1) = %+v/%v, want an unknown reservation", view, ok)
	}
	if got := table.Summary(); got != (impl.Summary{Total: 1000, Remaining: 1000}) {
		t.Fatalf("Summary() = %+v, want an empty table with the whole capacity", got)
	}
	if got := table.Stats(); got != (impl.Stats{Remaining: 1000}) {
		t.Fatalf("Stats() = %+v, want zero counters and the whole capacity", got)
	}
	if got := table.LastAllocation(); got != (impl.AllocationReceipt{}) {
		t.Fatalf("LastAllocation() = %+v, want zero", got)
	}
	if got := table.LastReservation(); got != (impl.Reservation{}) {
		t.Fatalf("LastReservation() = %+v, want zero", got)
	}
	if got := table.LastRelease(); got != (impl.ReleaseReceipt{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newQuota(t)
	mustWindow(t, table, "w1", 600)
	mustWindow(t, table, "w2", 400)
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.TotalCapacity = 0 },
		func(c *impl.Config) { c.MaxWindows = 0 },
		func(c *impl.Config) { c.MaxReservations = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		cfg := testQuotaConfig()
		patch(&cfg)
		if err := table.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	tight := testQuotaConfig()
	tight.MaxWindows = 1
	if err := table.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the window count = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testQuotaConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	stats := table.Stats()
	if stats.Registered != 2 || stats.Rejected != 5 || stats.Windows != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two windows and five rejections", stats)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 2", got)
	}
	if got := table.Summary(); got != (impl.Summary{Windows: 2, Total: 1000, Remaining: 1000, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two empty windows", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newQuota(t)
	first := mustWindow(t, table, "w1", 600)
	wide := impl.Config{
		TotalCapacity:   2000,
		MaxWindows:      12,
		MaxReservations: 8,
		MaxScan:         48,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := table.TotalCapacity(); got != 2000 {
		t.Fatalf("TotalCapacity() = %d, want 2000", got)
	}
	if got := table.Remaining(); got != 2000 {
		t.Fatalf("Remaining() = %d, want the whole wider capacity", got)
	}
	if view, ok := table.Window("w1"); !ok || view != first {
		t.Fatalf("Window(w1) = %+v/%v, want the registered window kept", view, ok)
	}
	mustWindow(t, table, "w2", 400)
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

func TestRegisterWindowAndForecastShares(t *testing.T) {
	table := newQuota(t)
	first := mustWindow(t, table, "w1", 600)
	second := mustWindow(t, table, "w2", 400)
	if first != (impl.WindowView{ID: "w1", Forecast: 600, Quota: 0, Reserved: 0, Revision: 1}) {
		t.Fatalf("RegisterWindow(w1) = %+v, want an empty quota at revision 1", first)
	}
	if second != (impl.WindowView{ID: "w2", Forecast: 400, Quota: 0, Reserved: 0, Revision: 2}) {
		t.Fatalf("RegisterWindow(w2) = %+v, want an empty quota at revision 2", second)
	}
	wantStrings(t, "Windows()", table.Windows(), []string{"w1", "w2"})
	if got := table.WindowCount(); got != 2 {
		t.Fatalf("WindowCount() = %d, want 2", got)
	}
	wantForecast := []impl.ForecastView{
		{Window: "w1", Forecast: 600, Share: 600},
		{Window: "w2", Forecast: 400, Share: 400},
	}
	if got := table.Forecast(); !slices.Equal(got, wantForecast) {
		t.Fatalf("Forecast() = %+v, want %+v", got, wantForecast)
	}
	wantLedger := []impl.WindowView{
		{ID: "w1", Forecast: 600, Quota: 0, Reserved: 0, Revision: 1},
		{ID: "w2", Forecast: 400, Quota: 0, Reserved: 0, Revision: 2},
	}
	if got := table.Ledger(); !slices.Equal(got, wantLedger) {
		t.Fatalf("Ledger() = %+v, want %+v", got, wantLedger)
	}
	if _, err := table.RegisterWindow("w1", 100); !errors.Is(err, impl.ErrDuplicateWindow) {
		t.Fatalf("repeated RegisterWindow = %v, want ErrDuplicateWindow", err)
	}
	if _, err := table.RegisterWindow("w3", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterWindow with a zero forecast = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterWindow("", 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterWindow with an empty identifier = %v, want ErrArgument", err)
	}
	stats := table.Stats()
	if stats.Registered != 2 || stats.Rejected != 3 || stats.Windows != 2 {
		t.Fatalf("Stats() = %+v, want two windows and three rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAllocateAndReleaseQuota(t *testing.T) {
	table := newQuota(t)
	mustWindow(t, table, "w1", 600)
	mustWindow(t, table, "w2", 400)
	first := mustAllocate(t, table, "w1", 300)
	first.Scanned = 0
	if first != (impl.AllocationReceipt{Window: "w1", Amount: 300, Quota: 300, Allocated: 300, Reserved: 0, Remaining: 700, Revision: 3}) {
		t.Fatalf("Allocate(w1, 300) = %+v, want 300 committed at revision 3", first)
	}
	second := mustAllocate(t, table, "w2", 200)
	second.Scanned = 0
	if second != (impl.AllocationReceipt{Window: "w2", Amount: 200, Quota: 200, Allocated: 500, Reserved: 0, Remaining: 500, Revision: 4}) {
		t.Fatalf("Allocate(w2, 200) = %+v, want 500 committed at revision 4", second)
	}
	mustAllocate(t, table, "w1", 100)
	released := mustRelease(t, table, "w1", 150)
	released.Scanned = 0
	if released != (impl.ReleaseReceipt{Window: "w1", Amount: 150, Quota: 250, Allocated: 350, Remaining: 650, Revision: 6}) {
		t.Fatalf("Release(w1, 150) = %+v, want the quota rolled back at revision 6", released)
	}
	if got := table.LastAllocation(); got.Window != "w1" || got.Quota != 400 {
		t.Fatalf("LastAllocation() = %+v, want the last allocation to w1", got)
	}
	if got := table.LastRelease(); got.Window != "w1" || got.Amount != 150 {
		t.Fatalf("LastRelease() = %+v, want the accepted release", got)
	}
	if view, ok := table.Window("w1"); !ok || view != (impl.WindowView{ID: "w1", Forecast: 600, Quota: 250, Reserved: 0, Revision: 6}) {
		t.Fatalf("Window(w1) = %+v/%v, want 250 committed", view, ok)
	}
	if got := table.Allocated(); got != 350 {
		t.Fatalf("Allocated() = %d, want 350", got)
	}
	if got := table.Remaining(); got != 650 {
		t.Fatalf("Remaining() = %d, want 650", got)
	}
	stats := table.Stats()
	if stats.Allocations != 3 || stats.Releases != 1 || stats.Allocated != 350 || stats.Remaining != 650 {
		t.Fatalf("Stats() = %+v, want three allocations and one release", stats)
	}
	if got := table.Summary(); got != (impl.Summary{Windows: 2, Total: 1000, Allocated: 350, Remaining: 650, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want 350 committed over two windows", got)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReserveThenCommitQuota(t *testing.T) {
	table := newQuota(t)
	mustWindow(t, table, "w1", 1000)
	reservation := mustReserve(t, table, "w1", 400)
	if reservation != (impl.Reservation{ID: 1, Window: "w1", Amount: 400, Revision: 2}) {
		t.Fatalf("Reserve(w1, 400) = %+v, want the first reservation at revision 2", reservation)
	}
	if got := table.LastReservation(); got != reservation {
		t.Fatalf("LastReservation() = %+v, want %+v", got, reservation)
	}
	if got := table.Reserved(); got != 400 {
		t.Fatalf("Reserved() = %d, want 400", got)
	}
	if got := table.Allocated(); got != 0 {
		t.Fatalf("Allocated() = %d, want the reservation not committed yet", got)
	}
	if got := table.Remaining(); got != 600 {
		t.Fatalf("Remaining() = %d, want 600", got)
	}
	if view, ok := table.Reservation(1); !ok || view != (impl.ReservationView{ID: 1, Window: "w1", Amount: 400, Open: true, Revision: 2}) {
		t.Fatalf("Reservation(1) = %+v/%v, want an open reservation", view, ok)
	}
	receipt := mustCommit(t, table, 1)
	receipt.Scanned = 0
	if receipt != (impl.AllocationReceipt{Window: "w1", Amount: 400, Quota: 400, Allocated: 400, Reserved: 0, Remaining: 600, Revision: 3}) {
		t.Fatalf("CommitReservation(1) = %+v, want 400 committed at revision 3", receipt)
	}
	if view, ok := table.Reservation(1); !ok || view.Open {
		t.Fatalf("Reservation(1) after commit = %+v/%v, want it closed", view, ok)
	}
	second := mustReserve(t, table, "w1", 300)
	if second.ID != 2 || second.Revision != 4 {
		t.Fatalf("Reserve(w1, 300) = %+v, want the second reservation at revision 4", second)
	}
	if err := table.AbortReservation(2); err != nil {
		t.Fatalf("AbortReservation(2): %v", err)
	}
	if got := table.Reserved(); got != 0 {
		t.Fatalf("Reserved() = %d, want the aborted claim released", got)
	}
	if got := table.Allocated(); got != 400 {
		t.Fatalf("Allocated() = %d, want the committed claim kept", got)
	}
	stats := table.Stats()
	if stats.Reserves != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Allocated != 400 {
		t.Fatalf("Stats() = %+v, want two reservations with one commit and one abort", stats)
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLedgerOrdersWindows(t *testing.T) {
	table := newQuota(t)
	mustWindow(t, table, "w2", 300)
	mustWindow(t, table, "w1", 700)
	mustAllocate(t, table, "w2", 100)
	mustAllocate(t, table, "w1", 200)
	wantStrings(t, "Windows()", table.Windows(), []string{"w1", "w2"})
	wantLedger := []impl.WindowView{
		{ID: "w1", Forecast: 700, Quota: 200, Reserved: 0, Revision: 4},
		{ID: "w2", Forecast: 300, Quota: 100, Reserved: 0, Revision: 3},
	}
	if got := table.Ledger(); !slices.Equal(got, wantLedger) {
		t.Fatalf("Ledger() = %+v, want %+v", got, wantLedger)
	}
	wantForecast := []impl.ForecastView{
		{Window: "w1", Forecast: 700, Share: 700},
		{Window: "w2", Forecast: 300, Share: 300},
	}
	if got := table.Forecast(); !slices.Equal(got, wantForecast) {
		t.Fatalf("Forecast() = %+v, want shares in window order", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadWindows(t *testing.T) {
	table := newQuota(t)
	if _, err := table.RegisterWindow("", 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterWindow with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterWindow("w1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterWindow with a zero forecast = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterWindow("w1", -5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterWindow with a negative forecast = %v, want ErrArgument", err)
	}
	mustWindow(t, table, "w1", 500)
	if _, err := table.RegisterWindow("w1", 100); !errors.Is(err, impl.ErrDuplicateWindow) {
		t.Fatalf("repeated RegisterWindow = %v, want ErrDuplicateWindow", err)
	}
	if view, ok := table.Window("w1"); !ok || view.Forecast != 500 || view.Revision != 1 {
		t.Fatalf("Window(w1) = %+v/%v, want the first registration kept", view, ok)
	}
	stats := table.Stats()
	if stats.Registered != 1 || stats.Rejected != 4 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want one window and four rejections", stats)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectAllocationAboveCapacity(t *testing.T) {
	table := newQuota(t)
	mustWindow(t, table, "w1", 600)
	mustWindow(t, table, "w2", 400)
	if _, err := table.Allocate("w1", 1200); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Allocate above the total capacity = %v, want ErrCapacity", err)
	}
	if _, err := table.Allocate("w1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Allocate with a zero amount = %v, want ErrArgument", err)
	}
	if _, err := table.Allocate("ghost", 10); !errors.Is(err, impl.ErrUnknownWindow) {
		t.Fatalf("Allocate on an unknown window = %v, want ErrUnknownWindow", err)
	}
	if _, err := table.Release("w1", 10); !errors.Is(err, impl.ErrReleaseAboveQuota) {
		t.Fatalf("Release above the committed quota = %v, want ErrReleaseAboveQuota", err)
	}
	mustAllocate(t, table, "w1", 600)
	if _, err := table.Allocate("w2", 500); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Allocate past the remaining capacity = %v, want ErrCapacity", err)
	}
	if got := table.Allocated(); got != 600 {
		t.Fatalf("Allocated() = %d, want the accepted quota only", got)
	}
	if got := table.Remaining(); got != 400 {
		t.Fatalf("Remaining() = %d, want 400", got)
	}
	stats := table.Stats()
	if stats.Allocations != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one allocation and five rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReservationLifecycle(t *testing.T) {
	table := newQuota(t)
	mustWindow(t, table, "w1", 1000)
	mustReserve(t, table, "w1", 400)
	mustCommit(t, table, 1)
	if _, err := table.CommitReservation(1); !errors.Is(err, impl.ErrReservationClosed) {
		t.Fatalf("repeated CommitReservation = %v, want ErrReservationClosed", err)
	}
	if err := table.AbortReservation(1); !errors.Is(err, impl.ErrReservationClosed) {
		t.Fatalf("AbortReservation after commit = %v, want ErrReservationClosed", err)
	}
	if _, err := table.CommitReservation(99); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("CommitReservation of an unknown id = %v, want ErrUnknownReservation", err)
	}
	if err := table.AbortReservation(99); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("AbortReservation of an unknown id = %v, want ErrUnknownReservation", err)
	}
	if _, err := table.Reserve("ghost", 10); !errors.Is(err, impl.ErrUnknownWindow) {
		t.Fatalf("Reserve on an unknown window = %v, want ErrUnknownWindow", err)
	}
	if _, err := table.Reserve("w1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with a zero amount = %v, want ErrArgument", err)
	}
	if got := table.Allocated(); got != 400 {
		t.Fatalf("Allocated() = %d, want the committed reservation only", got)
	}
	if got := table.Reserved(); got != 0 {
		t.Fatalf("Reserved() = %d, want no open claim", got)
	}
	stats := table.Stats()
	if stats.Commits != 1 || stats.Aborts != 0 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one commit and five rejections", stats)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected claims to leave it at 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWindowAndReservationQuotas(t *testing.T) {
	cfg := impl.Config{
		TotalCapacity:   1000,
		MaxWindows:      2,
		MaxReservations: 2,
		MaxScan:         32,
	}
	table := impl.NewCapacityForecastQuota(cfg)
	mustWindow(t, table, "w1", 500)
	mustWindow(t, table, "w2", 500)
	if _, err := table.RegisterWindow("w3", 100); !errors.Is(err, impl.ErrWindowLimit) {
		t.Fatalf("RegisterWindow past the window budget = %v, want ErrWindowLimit", err)
	}
	first := mustReserve(t, table, "w1", 100)
	second := mustReserve(t, table, "w2", 100)
	if first.ID != 1 || second.ID != 2 {
		t.Fatalf("reservations = %+v/%+v, want ascending identifiers", first, second)
	}
	if _, err := table.Reserve("w1", 100); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("Reserve past the reservation budget = %v, want ErrReservationLimit", err)
	}
	if got := table.ReservationCount(); got != 2 {
		t.Fatalf("ReservationCount() = %d, want 2", got)
	}
	if got := table.Summary(); got != (impl.Summary{Windows: 2, OpenReservations: 2, Total: 1000, Reserved: 200, Remaining: 800, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two open claims", got)
	}
	mustCommit(t, table, 1)
	mustCommit(t, table, 2)
	if got := table.Allocated(); got != 200 {
		t.Fatalf("Allocated() = %d, want 200", got)
	}
	stats := table.Stats()
	if stats.Registered != 2 || stats.Reserves != 2 || stats.Commits != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two windows and two rejections", stats)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCapacityBudgetAndScanBudget(t *testing.T) {
	table := newQuota(t)
	mustWindow(t, table, "w1", 500)
	mustWindow(t, table, "w2", 500)
	first := mustAllocate(t, table, "w1", 500)
	first.Scanned = 0
	if first.Remaining != 500 {
		t.Fatalf("Allocate(w1, 500) = %+v, want half the capacity left", first)
	}
	second := mustAllocate(t, table, "w2", 500)
	second.Scanned = 0
	if second.Remaining != 0 {
		t.Fatalf("Allocate(w2, 500) = %+v, want the capacity exhausted", second)
	}
	if _, err := table.Allocate("w1", 1); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Allocate with no capacity left = %v, want ErrCapacity", err)
	}
	released := mustRelease(t, table, "w2", 250)
	released.Scanned = 0
	if released.Remaining != 250 {
		t.Fatalf("Release(w2, 250) = %+v, want a quarter of the capacity back", released)
	}
	last := mustAllocate(t, table, "w1", 250)
	last.Scanned = 0
	if last.Remaining != 0 || last.Allocated != 1000 {
		t.Fatalf("Allocate(w1, 250) = %+v, want the capacity exactly filled", last)
	}
	if got := table.Remaining(); got != 0 {
		t.Fatalf("Remaining() = %d, want 0", got)
	}
	if got := table.Reserved(); got != 0 {
		t.Fatalf("Reserved() = %d, want no open claim", got)
	}
	stats := table.Stats()
	if stats.Allocations != 3 || stats.Releases != 1 || stats.Rejected != 2 || stats.Scanned < 1 {
		t.Fatalf("Stats() = %+v, want three allocations and two rejections", stats)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsQuota(t *testing.T) {
	source := newQuota(t)
	mustWindow(t, source, "w1", 600)
	mustWindow(t, source, "w2", 400)
	mustAllocate(t, source, "w1", 300)
	mustReserve(t, source, "w2", 200)
	mustCommit(t, source, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewCapacityForecastQuota(impl.Config{
		TotalCapacity:   2000,
		MaxWindows:      12,
		MaxReservations: 8,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testQuotaConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.TotalCapacity(); got != 1000 {
		t.Fatalf("TotalCapacity() after restore = %d, want 1000", got)
	}
	if got := fresh.Allocated(); got != 500 {
		t.Fatalf("Allocated() after restore = %d, want 500", got)
	}
	if got := fresh.Reserved(); got != 0 {
		t.Fatalf("Reserved() after restore = %d, want 0", got)
	}
	if got := fresh.Remaining(); got != 500 {
		t.Fatalf("Remaining() after restore = %d, want 500", got)
	}
	wantLedger := []impl.WindowView{
		{ID: "w1", Forecast: 600, Quota: 300, Reserved: 0, Revision: 3},
		{ID: "w2", Forecast: 400, Quota: 200, Reserved: 0, Revision: 5},
	}
	if got := fresh.Ledger(); !slices.Equal(got, wantLedger) {
		t.Fatalf("Ledger() after restore = %+v, want %+v", got, wantLedger)
	}
	if view, ok := fresh.Window("w2"); !ok || view.Quota != 200 {
		t.Fatalf("Window(w2) after restore = %+v/%v, want the committed claim", view, ok)
	}
	stats := fresh.Stats()
	if stats.Registered != 2 || stats.Allocations != 1 || stats.Reserves != 1 || stats.Commits != 1 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	mustAllocate(t, fresh, "w2", 100)
	if got := fresh.Allocated(); got != 600 {
		t.Fatalf("Allocated() after the restored allocation = %d, want 600", got)
	}
	if got := fresh.Remaining(); got != 400 {
		t.Fatalf("Remaining() after the restored allocation = %d, want 400", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	source := newQuota(t)
	mustWindow(t, source, "w1", 600)
	mustAllocate(t, source, "w1", 100)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewCapacityForecastQuota(testQuotaConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-quota-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.Allocated(); got != 100 {
			t.Fatalf("Allocated() after rejected payload %d = %d, want 100", i, got)
		}
		if got := fresh.WindowCount(); got != 1 {
			t.Fatalf("WindowCount() after rejected payload %d = %d, want 1", i, got)
		}
		if view, ok := fresh.Window("w1"); !ok || view.Quota != 100 {
			t.Fatalf("Window(w1) after rejected payload %d = %+v/%v, want the committed quota", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAllocationsOnDistinctWindows(t *testing.T) {
	table := newQuota(t)
	windows := []string{"w1", "w2", "w3", "w4", "w5"}
	for _, window := range windows {
		mustWindow(t, table, window, 200)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(windows))
	for _, window := range windows {
		wg.Add(1)
		go func(window string) {
			defer wg.Done()
			if _, err := table.Allocate(window, 100); err != nil {
				failures <- err
			}
		}(window)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Allocate: %v", err)
	}
	if got := table.Allocated(); got != 500 {
		t.Fatalf("Allocated() = %d, want 500", got)
	}
	if got := table.Remaining(); got != 500 {
		t.Fatalf("Remaining() = %d, want 500", got)
	}
	if got := table.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	stats := table.Stats()
	if stats.Allocations != 5 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want five distinct allocations", stats)
	}
	wantStrings(t, "Windows()", table.Windows(), windows)
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
