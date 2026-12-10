package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-dp-query-budget"
)

func testDPConfig() impl.Config {
	return impl.Config{
		MaxDatasets: 4,
		MaxQueries:  8,
		MaxEpsilon:  1000,
		MaxScan:     32,
	}
}

func newDPLedger(t *testing.T) *impl.PrivacyBudgetLedger {
	t.Helper()
	return impl.NewPrivacyBudgetLedger(testDPConfig())
}

func mustDataset(t *testing.T, ledger *impl.PrivacyBudgetLedger, dataset string, epsilon int64, epoch uint64) impl.DatasetView {
	t.Helper()
	view, err := ledger.CreateBudget(dataset, epsilon, epoch)
	if err != nil {
		t.Fatalf("CreateBudget(%s): %v", dataset, err)
	}
	return view
}

func mustQuery(t *testing.T, ledger *impl.PrivacyBudgetLedger, dataset, query string, cost int64) impl.QueryReceipt {
	t.Helper()
	receipt, err := ledger.Query(dataset, query, cost)
	if err != nil {
		t.Fatalf("Query(%s, %s): %v", dataset, query, err)
	}
	checkDPScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkDPScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewPrivacyBudgetLedger(testDPConfig())
	if got := ledger.Config(); got != testDPConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDPConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.DatasetCount(); got != 0 {
		t.Fatalf("DatasetCount() = %d, want 0", got)
	}
	if got := ledger.Datasets(); len(got) != 0 {
		t.Fatalf("Datasets() = %v, want none", got)
	}
	if view, ok := ledger.Dataset("d1"); ok || view.Dataset != "" {
		t.Fatalf("Dataset(d1) = %+v/%v, want no dataset", view, ok)
	}
	if got := ledger.Epoch("d1"); got != 0 {
		t.Fatalf("Epoch(d1) = %d, want 0", got)
	}
	if view, ok := ledger.Budget("d1"); ok || view.Dataset != "" {
		t.Fatalf("Budget(d1) = %+v/%v, want no budget", view, ok)
	}
	if view, ok := ledger.QueryLog("d1", "q1"); ok || view.Query != "" {
		t.Fatalf("QueryLog(d1, q1) = %+v/%v, want no query", view, ok)
	}
	if got := ledger.Queries("d1"); len(got) != 0 {
		t.Fatalf("Queries(d1) = %v, want none", got)
	}
	if got := ledger.QueryCount("d1"); got != 0 {
		t.Fatalf("QueryCount(d1) = %d, want 0", got)
	}
	if got := ledger.SweptEpoch(); got != 0 {
		t.Fatalf("SweptEpoch() = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastQuery(); got != (impl.QueryReceipt{}) {
		t.Fatalf("LastQuery() = %+v, want zero", got)
	}
	if got := ledger.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureAcceptsShrinkAndRejectsBadBounds(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	mustDataset(t, ledger, "d2", 800, 1)
	shrink := testDPConfig()
	shrink.MaxDatasets = 1
	if err := ledger.Configure(shrink); err != nil {
		t.Fatalf("Configure with a smaller dataset cap: %v", err)
	}
	if got := ledger.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := ledger.DatasetCount(); got != 2 {
		t.Fatalf("DatasetCount() = %d, want the created datasets kept", got)
	}
	if _, err := ledger.CreateBudget("d3", 500, 1); !errors.Is(err, impl.ErrDatasetLimit) {
		t.Fatalf("CreateBudget past the shrunken cap = %v, want ErrDatasetLimit", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testDPConfig()
	negative.MaxQueries = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative query cap = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	wide := testDPConfig()
	wide.MaxDatasets = 6
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustDataset(t, ledger, "d3", 500, 1)
	stats := ledger.Stats()
	if stats.Datasets != 3 || stats.Rejected != 3 || stats.DatasetsHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three datasets and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCreateBudgetIndexesDataset(t *testing.T) {
	ledger := newDPLedger(t)
	first := mustDataset(t, ledger, "d1", 1000, 1)
	if first != (impl.DatasetView{Dataset: "d1", Epoch: 1, Epsilon: 1000, Remaining: 1000}) {
		t.Fatalf("CreateBudget = %+v, want a full budget at epoch one", first)
	}
	mustDataset(t, ledger, "d2", 600, 1)
	if got := ledger.DatasetCount(); got != 2 {
		t.Fatalf("DatasetCount() = %d, want 2", got)
	}
	views := ledger.Datasets()
	if len(views) != 2 || views[0].Dataset != "d1" || views[1].Dataset != "d2" {
		t.Fatalf("Datasets() = %+v, want ascending identifiers", views)
	}
	if got := ledger.Epoch("d1"); got != 1 {
		t.Fatalf("Epoch(d1) = %d, want 1", got)
	}
	if view, ok := ledger.Budget("d2"); !ok || view.Epsilon != 600 || view.Remaining != 600 || view.Queries != 0 {
		t.Fatalf("Budget(d2) = %+v/%v, want the full budget", view, ok)
	}
	if _, err := ledger.CreateBudget("", 100, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBudget with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateBudget("d3", 0, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBudget with a zero epsilon = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateBudget("d3", 100, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBudget at epoch zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateBudget("d3", 2000, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBudget above the epsilon cap = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateBudget("d1", 100, 1); !errors.Is(err, impl.ErrDuplicateDataset) {
		t.Fatalf("repeated CreateBudget = %v, want ErrDuplicateDataset", err)
	}
	stats := ledger.Stats()
	if stats.Datasets != 2 || stats.Rejected != 5 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two datasets over five rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Datasets: 2, Epsilon: 1600, Remaining: 1600, Epoch: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the combined budgets", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestQueryDeductsAndLogs(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	receipt := mustQuery(t, ledger, "d1", "q1", 300)
	receipt.Scanned = 0
	if receipt != (impl.QueryReceipt{Dataset: "d1", Query: "q1", Cost: 300, Epoch: 1, Remaining: 700, Revision: 2}) {
		t.Fatalf("Query = %+v, want the budget deducted at revision 2", receipt)
	}
	if view, ok := ledger.Budget("d1"); !ok || view.Remaining != 700 || view.Queries != 1 {
		t.Fatalf("Budget(d1) = %+v/%v, want 700 left over one query", view, ok)
	}
	if view, ok := ledger.QueryLog("d1", "q1"); !ok || view.Cost != 300 || view.Epoch != 1 {
		t.Fatalf("QueryLog(d1, q1) = %+v/%v, want the settled query", view, ok)
	}
	if got := ledger.Queries("d1"); !slices.Equal(got, []string{"q1"}) {
		t.Fatalf("Queries(d1) = %v, want q1", got)
	}
	if got := ledger.QueryCount("d1"); got != 1 {
		t.Fatalf("QueryCount(d1) = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Datasets: 1, Epsilon: 1000, Remaining: 700, Queries: 1, Epoch: 1, Revision: 2,
	}) {
		t.Fatalf("Summary() = %+v, want one settled query", got)
	}
	stats := ledger.Stats()
	if stats.Committed != 1 || stats.Reserved != 1 || stats.Denied != 0 || stats.QueriesHeld != 1 {
		t.Fatalf("Stats() = %+v, want one committed query", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReserveCancelAndCommit(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	reserved, err := ledger.ReserveQuery("d1", "q1", 300)
	if err != nil {
		t.Fatalf("ReserveQuery: %v", err)
	}
	if reserved.Epoch != 1 || reserved.Epsilon != 1000 || reserved.Cost != 300 || reserved.Revision != 2 {
		t.Fatalf("ReserveQuery = %+v, want the cost held at revision 2", reserved)
	}
	if view, ok := ledger.Budget("d1"); !ok || view.Remaining != 700 {
		t.Fatalf("Budget(d1) after the reservation = %+v/%v, want 700 left", view, ok)
	}
	if view, ok := ledger.Dataset("d1"); !ok || view.Reserved != 1 {
		t.Fatalf("Dataset(d1) after the reservation = %+v/%v, want one pending reservation", view, ok)
	}
	cancelled, err := ledger.CancelQuery(reserved.ID)
	if err != nil {
		t.Fatalf("CancelQuery: %v", err)
	}
	if cancelled.Cost != 300 {
		t.Fatalf("CancelQuery = %+v, want the released cost", cancelled)
	}
	if view, ok := ledger.Budget("d1"); !ok || view.Remaining != 1000 {
		t.Fatalf("Budget(d1) after the cancellation = %+v/%v, want the budget back", view, ok)
	}
	again, err := ledger.ReserveQuery("d1", "q1", 300)
	if err != nil {
		t.Fatalf("ReserveQuery after the cancellation: %v", err)
	}
	receipt, err := ledger.CommitQuery(again.ID)
	if err != nil {
		t.Fatalf("CommitQuery: %v", err)
	}
	receipt.Scanned = 0
	if receipt != (impl.QueryReceipt{Dataset: "d1", Query: "q1", Cost: 300, Epoch: 1, Remaining: 700, Revision: 5}) {
		t.Fatalf("CommitQuery = %+v, want the query settled at revision 5", receipt)
	}
	if view, ok := ledger.QueryLog("d1", "q1"); !ok || view.Cost != 300 {
		t.Fatalf("QueryLog(d1, q1) = %+v/%v, want the settled query", view, ok)
	}
	stats := ledger.Stats()
	if stats.Reserved != 2 || stats.Cancelled != 1 || stats.Committed != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two reservations over one cancellation", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResetBudgetAdvancesEpoch(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	mustQuery(t, ledger, "d1", "q1", 300)
	reset, err := ledger.ResetBudget("d1", 1000, 2)
	if err != nil {
		t.Fatalf("ResetBudget: %v", err)
	}
	if reset != (impl.DatasetView{Dataset: "d1", Epoch: 2, Epsilon: 1000, Remaining: 1000}) {
		t.Fatalf("ResetBudget = %+v, want a refilled budget at epoch two", reset)
	}
	if got := ledger.Epoch("d1"); got != 2 {
		t.Fatalf("Epoch(d1) = %d, want 2", got)
	}
	if got := ledger.QueryCount("d1"); got != 0 {
		t.Fatalf("QueryCount(d1) = %d, want the old log voided", got)
	}
	if _, ok := ledger.QueryLog("d1", "q1"); ok {
		t.Fatalf("QueryLog(d1, q1) still present, want the old log voided")
	}
	second := mustQuery(t, ledger, "d1", "q2", 400)
	if second.Epoch != 2 || second.Remaining != 600 {
		t.Fatalf("Query after the reset = %+v, want the new epoch budget", second)
	}
	if _, err := ledger.Query("d1", "q1", 100); !errors.Is(err, impl.ErrDuplicateQuery) {
		t.Fatalf("replaying a settled query = %v, want ErrDuplicateQuery", err)
	}
	stats := ledger.Stats()
	if stats.Resets != 1 || stats.Committed != 2 || stats.Rejected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one reset over one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepDropsOldEpochLogs(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	mustQuery(t, ledger, "d1", "q1", 300)
	if _, err := ledger.ResetBudget("d1", 1000, 2); err != nil {
		t.Fatalf("ResetBudget: %v", err)
	}
	mustQuery(t, ledger, "d1", "q2", 200)
	report, err := ledger.Sweep(2)
	if err != nil {
		t.Fatalf("Sweep(2): %v", err)
	}
	checkDPScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Epoch: 2, Dropped: 1, Queries: 1, Watermark: 2, Revision: 5}) {
		t.Fatalf("Sweep(2) = %+v, want the old log dropped at revision 5", report)
	}
	if _, ok := ledger.QueryLog("d1", "q1"); ok {
		t.Fatalf("QueryLog(d1, q1) still present, want the old log dropped")
	}
	if view, ok := ledger.QueryLog("d1", "q2"); !ok || view.Cost != 200 {
		t.Fatalf("QueryLog(d1, q2) = %+v/%v, want the current log kept", view, ok)
	}
	again, err := ledger.Sweep(2)
	if err != nil {
		t.Fatalf("repeated Sweep(2): %v", err)
	}
	again.Scanned = 0
	if again != (impl.SweepReport{Epoch: 2, Dropped: 0, Queries: 1, Watermark: 2, Revision: 5}) {
		t.Fatalf("repeated Sweep(2) = %+v, want no change at revision 5", again)
	}
	if got := ledger.SweptEpoch(); got != 2 {
		t.Fatalf("SweptEpoch() = %d, want 2", got)
	}
	if got := ledger.LastSweep(); got != again {
		t.Fatalf("LastSweep() = %+v, want %+v", got, again)
	}
	if got := ledger.Stats().Sweeps; got != 1 {
		t.Fatalf("Stats().Sweeps = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedQueries(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	if _, err := ledger.Query("ghost", "q1", 100); !errors.Is(err, impl.ErrUnknownDataset) {
		t.Fatalf("Query on an unknown dataset = %v, want ErrUnknownDataset", err)
	}
	if _, err := ledger.Query("d1", "", 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Query without an identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Query("d1", "q1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Query with a zero cost = %v, want ErrArgument", err)
	}
	if _, err := ledger.Query("d1", "q1", -100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Query with a negative cost = %v, want ErrArgument", err)
	}
	mustQuery(t, ledger, "d1", "q1", 100)
	if _, err := ledger.Query("d1", "q1", 100); !errors.Is(err, impl.ErrDuplicateQuery) {
		t.Fatalf("repeated query = %v, want ErrDuplicateQuery", err)
	}
	if _, err := ledger.Query("d1", "q2", 2000); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("query above the remaining budget = %v, want ErrBudgetExhausted", err)
	}
	if view, ok := ledger.Budget("d1"); !ok || view.Remaining != 900 || view.Queries != 1 {
		t.Fatalf("Budget(d1) = %+v/%v, want the rejected queries to leave it untouched", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedReservations(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	first, err := ledger.ReserveQuery("d1", "q1", 300)
	if err != nil {
		t.Fatalf("ReserveQuery: %v", err)
	}
	if _, err := ledger.CommitQuery(first.ID); err != nil {
		t.Fatalf("CommitQuery: %v", err)
	}
	if _, err := ledger.CommitQuery(first.ID); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("repeated CommitQuery = %v, want ErrUnknownReservation", err)
	}
	second, err := ledger.ReserveQuery("d1", "q2", 300)
	if err != nil {
		t.Fatalf("ReserveQuery: %v", err)
	}
	if _, err := ledger.CancelQuery(second.ID); err != nil {
		t.Fatalf("CancelQuery: %v", err)
	}
	if _, err := ledger.CancelQuery(second.ID); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("repeated CancelQuery = %v, want ErrUnknownReservation", err)
	}
	if _, err := ledger.CommitQuery(second.ID); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("commit after cancellation = %v, want ErrUnknownReservation", err)
	}
	if _, err := ledger.CommitQuery("ghost"); !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("CommitQuery on an unknown reservation = %v, want ErrUnknownReservation", err)
	}
	stats := ledger.Stats()
	if stats.Reserved != 2 || stats.Cancelled != 1 || stats.Committed != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want two reservations over four rejections", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBudgets(t *testing.T) {
	ledger := newDPLedger(t)
	if _, err := ledger.CreateBudget("", 100, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBudget with an empty identifier = %v, want ErrArgument", err)
	}
	mustDataset(t, ledger, "d1", 1000, 1)
	if _, err := ledger.CreateBudget("d1", 100, 1); !errors.Is(err, impl.ErrDuplicateDataset) {
		t.Fatalf("repeated CreateBudget = %v, want ErrDuplicateDataset", err)
	}
	if _, err := ledger.CreateBudget("d2", 0, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBudget with a zero epsilon = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateBudget("d2", 1000, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBudget at epoch zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.ResetBudget("ghost", 1000, 2); !errors.Is(err, impl.ErrUnknownDataset) {
		t.Fatalf("ResetBudget on an unknown dataset = %v, want ErrUnknownDataset", err)
	}
	if _, err := ledger.ResetBudget("d1", 1000, 1); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("ResetBudget to the current epoch = %v, want ErrEpochOrder", err)
	}
	if _, err := ledger.ResetBudget("d1", 0, 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ResetBudget with a zero epsilon = %v, want ErrArgument", err)
	}
	if got := ledger.Epoch("d1"); got != 1 {
		t.Fatalf("Epoch(d1) = %d, want rejected resets to leave it at 1", got)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDatasetQueryAndEpsilonQuotas(t *testing.T) {
	ledger := impl.NewPrivacyBudgetLedger(impl.Config{
		MaxDatasets: 2,
		MaxQueries:  2,
		MaxEpsilon:  100,
		MaxScan:     32,
	})
	mustDataset(t, ledger, "d1", 100, 1)
	mustDataset(t, ledger, "d2", 100, 1)
	if _, err := ledger.CreateBudget("d3", 100, 1); !errors.Is(err, impl.ErrDatasetLimit) {
		t.Fatalf("CreateBudget past the dataset capacity = %v, want ErrDatasetLimit", err)
	}
	mustQuery(t, ledger, "d1", "q1", 60)
	mustQuery(t, ledger, "d1", "q2", 30)
	if _, err := ledger.Query("d1", "q3", 5); !errors.Is(err, impl.ErrQueryLimit) {
		t.Fatalf("Query past the query capacity = %v, want ErrQueryLimit", err)
	}
	if _, err := ledger.Query("d2", "q1", 150); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("Query above the epsilon cap = %v, want ErrBudgetExhausted", err)
	}
	if view, ok := ledger.Budget("d1"); !ok || view.Remaining != 10 || view.Queries != 2 {
		t.Fatalf("Budget(d1) = %+v/%v, want 10 left over two queries", view, ok)
	}
	stats := ledger.Stats()
	if stats.Datasets != 2 || stats.Committed != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two datasets, two queries and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnQueryAndSweep(t *testing.T) {
	ledger := newDPLedger(t)
	max := ledger.Config().MaxScan
	mustDataset(t, ledger, "d1", 1000, 1)
	receipt := mustQuery(t, ledger, "d1", "q1", 300)
	checkDPScan(t, receipt.Scanned, max)
	if _, err := ledger.ResetBudget("d1", 1000, 2); err != nil {
		t.Fatalf("ResetBudget: %v", err)
	}
	mustQuery(t, ledger, "d1", "q2", 200)
	report, err := ledger.Sweep(2)
	if err != nil {
		t.Fatalf("Sweep(2): %v", err)
	}
	checkDPScan(t, report.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newDPLedger(t)
	mustDataset(t, source, "d1", 1000, 1)
	mustDataset(t, source, "d2", 500, 1)
	mustQuery(t, source, "d1", "q1", 300)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPrivacyBudgetLedger(impl.Config{
		MaxDatasets: 8,
		MaxQueries:  16,
		MaxEpsilon:  2000,
		MaxScan:     48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDPConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.DatasetCount(); got != 2 {
		t.Fatalf("DatasetCount() after restore = %d, want 2", got)
	}
	if got := fresh.Epoch("d1"); got != 1 {
		t.Fatalf("Epoch(d1) after restore = %d, want 1", got)
	}
	if view, ok := fresh.Budget("d1"); !ok || view.Remaining != 700 || view.Queries != 1 {
		t.Fatalf("Budget(d1) after restore = %+v/%v, want 700 left over one query", view, ok)
	}
	if view, ok := fresh.QueryLog("d1", "q1"); !ok || view.Cost != 300 || view.Epoch != 1 {
		t.Fatalf("QueryLog(d1, q1) after restore = %+v/%v, want the settled query", view, ok)
	}
	second := mustQuery(t, fresh, "d1", "q2", 200)
	if second.Remaining != 500 || second.Revision != 4 {
		t.Fatalf("Query after restore = %+v, want 500 left at revision 4", second)
	}
	if _, err := fresh.Query("d1", "q1", 100); !errors.Is(err, impl.ErrDuplicateQuery) {
		t.Fatalf("replaying a restored query = %v, want ErrDuplicateQuery", err)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	mustQuery(t, ledger, "d1", "q1", 300)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-privacy-budget-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := ledger.Budget("d1"); !ok || view.Remaining != 700 || view.Epoch != 1 {
			t.Fatalf("Budget(d1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := ledger.QueryLog("d1", "q1"); !ok || view.Cost != 300 {
			t.Fatalf("QueryLog(d1, q1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelQueriesOnDistinctIdentifiers(t *testing.T) {
	ledger := newDPLedger(t)
	mustDataset(t, ledger, "d1", 1000, 1)
	queries := []string{"q1", "q2", "q3", "q4", "q5", "q6"}
	var wg sync.WaitGroup
	failures := make(chan error, len(queries))
	for _, query := range queries {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.Query("d1", id, 100); err != nil {
				failures <- err
			}
		}(query)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Query: %v", err)
	}
	if got := ledger.Queries("d1"); !slices.Equal(got, queries) {
		t.Fatalf("Queries(d1) = %v, want every query settled once", got)
	}
	if view, ok := ledger.Budget("d1"); !ok || view.Remaining != 400 || view.Queries != 6 {
		t.Fatalf("Budget(d1) = %+v/%v, want 400 left over six queries", view, ok)
	}
	stats := ledger.Stats()
	if stats.Committed != 6 || stats.Rejected != 0 || stats.QueriesHeld != 6 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want six parallel queries", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
