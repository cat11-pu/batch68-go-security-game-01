package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-egress-token-bucket"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxBuckets:   8,
		Capacity:     100,
		ReserveLimit: 4,
		MaxScan:      32,
	}
}

func newEgress(t *testing.T) *impl.EgressTokenBucket {
	t.Helper()
	return impl.NewEgressTokenBucket(testConfig())
}

func mustAdd(t *testing.T, egress *impl.EgressTokenBucket, name string) impl.AddReceipt {
	t.Helper()
	receipt, err := egress.AddBucket(name)
	if err != nil {
		t.Fatalf("AddBucket(%s): %v", name, err)
	}
	return receipt
}

func mustRefill(t *testing.T, egress *impl.EgressTokenBucket, name string, tokens int) impl.RefillReport {
	t.Helper()
	report, err := egress.Refill(name, tokens, egress.Generation())
	if err != nil {
		t.Fatalf("Refill(%s, %d): %v", name, tokens, err)
	}
	return report
}

func mustTake(t *testing.T, egress *impl.EgressTokenBucket, name string, tokens int) impl.TakeReceipt {
	t.Helper()
	receipt, err := egress.Take(name, tokens, egress.Generation())
	if err != nil {
		t.Fatalf("Take(%s, %d): %v", name, tokens, err)
	}
	checkScanned(t, receipt.Scanned, egress.Config().MaxScan)
	return receipt
}

func mustBegin(t *testing.T, egress *impl.EgressTokenBucket, name string, tokens int) impl.ReserveReceipt {
	t.Helper()
	receipt, err := egress.BeginTake(name, tokens, egress.Generation())
	if err != nil {
		t.Fatalf("BeginTake(%s, %d): %v", name, tokens, err)
	}
	checkScanned(t, receipt.Scanned, egress.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewEgressReportsEmptyState(t *testing.T) {
	egress := impl.NewEgressTokenBucket(testConfig())
	if got := egress.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := egress.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := egress.BucketCount(); got != 0 {
		t.Fatalf("BucketCount() = %d, want 0", got)
	}
	if got := egress.Buckets(); len(got) != 0 {
		t.Fatalf("Buckets() = %v, want none", got)
	}
	if view, ok := egress.Bucket("egress"); ok || view.Name != "" {
		t.Fatalf("Bucket(egress) = %+v/%v, want an unknown bucket", view, ok)
	}
	if got, ok := egress.Balance("egress"); ok || got != 0 {
		t.Fatalf("Balance(egress) = %d/%v, want an unknown bucket", got, ok)
	}
	if got, ok := egress.Reserved("egress"); ok || got != 0 {
		t.Fatalf("Reserved(egress) = %d/%v, want an unknown bucket", got, ok)
	}
	if got := egress.Spent("egress"); got != 0 {
		t.Fatalf("Spent(egress) = %d, want 0", got)
	}
	if got := egress.ReserveCount("egress"); got != 0 {
		t.Fatalf("ReserveCount(egress) = %d, want 0", got)
	}
	if got := egress.Ledger("egress"); len(got) != 0 {
		t.Fatalf("Ledger(egress) = %+v, want none", got)
	}
	if got := egress.Summary(); got != (impl.Summary{Capacity: 100}) {
		t.Fatalf("Summary() = %+v, want an empty egress with capacity 100", got)
	}
	if got := egress.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := egress.LastAdd(); got != (impl.AddReceipt{}) {
		t.Fatalf("LastAdd() = %+v, want zero", got)
	}
	if got := egress.LastTake(); got != (impl.TakeReceipt{}) {
		t.Fatalf("LastTake() = %+v, want zero", got)
	}
	if got := egress.LastRefill(); got != (impl.RefillReport{}) {
		t.Fatalf("LastRefill() = %+v, want zero", got)
	}
	if got := egress.LastReserve(); got != (impl.ReserveReceipt{}) {
		t.Fatalf("LastReserve() = %+v, want zero", got)
	}
	if got := egress.LastCommit(); got != (impl.CommitReport{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate() on an empty egress: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	egress := newEgress(t)
	mustAdd(t, egress, "egress")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxBuckets = 0 },
		func(c *impl.Config) { c.Capacity = 0 },
		func(c *impl.Config) { c.ReserveLimit = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := egress.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := egress.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := egress.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 0", got)
	}
	if got := egress.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	egress := newEgress(t)
	wide := impl.Config{
		MaxBuckets:   20,
		Capacity:     20,
		ReserveLimit: 8,
		MaxScan:      48,
	}
	if err := egress.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := egress.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := egress.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	for i := 1; i <= 10; i++ {
		mustAdd(t, egress, fmt.Sprintf("b%d", i))
	}
	if got := egress.BucketCount(); got != 10 {
		t.Fatalf("BucketCount() = %d, want 10", got)
	}
	for i := 1; i <= 10; i++ {
		report := mustRefill(t, egress, fmt.Sprintf("b%d", i), 25)
		if report.Tokens != 20 || report.Balance != 20 {
			t.Fatalf("Refill(b%d, 25) = %+v, want the credit capped at 20", i, report)
		}
	}
	if view, ok := egress.Bucket("b10"); !ok || view.Capacity != 20 || view.Balance != 20 {
		t.Fatalf("Bucket(b10) = %+v/%v, want a full bucket under the new capacity", view, ok)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddBucketAndViews(t *testing.T) {
	egress := newEgress(t)
	added := mustAdd(t, egress, "egress")
	if added != (impl.AddReceipt{Name: "egress", Capacity: 100, Buckets: 1, Revision: 1}) {
		t.Fatalf("AddBucket(egress) = %+v, want the first bucket", added)
	}
	if got := egress.LastAdd(); got != added {
		t.Fatalf("LastAdd() = %+v, want %+v", got, added)
	}
	if view, ok := egress.Bucket("egress"); !ok || view != (impl.BucketView{
		Name: "egress", Capacity: 100, Balance: 0, Reserved: 0, Generation: 0, Revision: 1,
	}) {
		t.Fatalf("Bucket(egress) = %+v/%v, want an empty bucket", view, ok)
	}
	if got := egress.Buckets(); !slices.Equal(got, []string{"egress"}) {
		t.Fatalf("Buckets() = %v, want the declared bucket", got)
	}
	if got := egress.BucketCount(); got != 1 {
		t.Fatalf("BucketCount() = %d, want 1", got)
	}
	if got, ok := egress.Balance("egress"); !ok || got != 0 {
		t.Fatalf("Balance(egress) = %d/%v, want 0", got, ok)
	}
	if got, ok := egress.Reserved("egress"); !ok || got != 0 {
		t.Fatalf("Reserved(egress) = %d/%v, want 0", got, ok)
	}
	if got := egress.Summary(); got != (impl.Summary{Buckets: 1, Capacity: 100, Balance: 0, Reserved: 0, Open: 0, Generation: 0, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one empty bucket", got)
	}
	if got := egress.Stats().Buckets; got != 1 {
		t.Fatalf("Stats().Buckets = %d, want 1", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTakeSpendsBalance(t *testing.T) {
	egress := newEgress(t)
	mustAdd(t, egress, "egress")
	refill := mustRefill(t, egress, "egress", 100)
	if refill.Tokens != 100 || refill.Balance != 100 || refill.Capacity != 100 {
		t.Fatalf("Refill(100) = %+v, want a full bucket", refill)
	}
	receipt := mustTake(t, egress, "egress", 30)
	receipt.Scanned = 0
	if receipt != (impl.TakeReceipt{Bucket: "egress", Tokens: 30, Balance: 70, Reserved: 0, Generation: 0, Revision: 3}) {
		t.Fatalf("Take(30) = %+v, want thirty tokens spent", receipt)
	}
	if got := egress.LastTake(); got.Balance != 70 || got.Tokens != 30 {
		t.Fatalf("LastTake() = %+v, want the accepted take", got)
	}
	if got, ok := egress.Balance("egress"); !ok || got != 70 {
		t.Fatalf("Balance(egress) = %d/%v, want 70", got, ok)
	}
	if got := egress.Spent("egress"); got != 30 {
		t.Fatalf("Spent(egress) = %d, want 30", got)
	}
	ledger := egress.Ledger("egress")
	if len(ledger) != 1 || ledger[0].Tokens != 30 || ledger[0].Bucket != "egress" {
		t.Fatalf("Ledger(egress) = %+v, want the committed take", ledger)
	}
	if _, err := egress.Take("egress", 80, 0); !errors.Is(err, impl.ErrInsufficient) {
		t.Fatalf("Take above the balance = %v, want ErrInsufficient", err)
	}
	if got, ok := egress.Balance("egress"); !ok || got != 70 {
		t.Fatalf("Balance(egress) = %d/%v, want the rejected take to leave 70", got, ok)
	}
	stats := egress.Stats()
	if stats.Takes != 1 || stats.Tokens != 30 || stats.Balance != 70 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one take and one rejection", stats)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRefillCapsAtCapacity(t *testing.T) {
	egress := newEgress(t)
	mustAdd(t, egress, "egress")
	full := mustRefill(t, egress, "egress", 120)
	if full.Tokens != 100 || full.Balance != 100 {
		t.Fatalf("Refill(120) = %+v, want the credit capped at the capacity", full)
	}
	spare := mustRefill(t, egress, "egress", 10)
	if spare.Tokens != 0 || spare.Balance != 100 {
		t.Fatalf("Refill(10) into a full bucket = %+v, want nothing credited", spare)
	}
	taken := mustTake(t, egress, "egress", 40)
	if taken.Balance != 60 {
		t.Fatalf("Take(40) = %+v, want 60 left", taken)
	}
	topped := mustRefill(t, egress, "egress", 100)
	if topped.Tokens != 40 || topped.Balance != 100 {
		t.Fatalf("Refill(100) = %+v, want only the missing 40 credited", topped)
	}
	if got := egress.Stats().Refills; got != 3 {
		t.Fatalf("Stats().Refills = %d, want 3", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReservationCommitsAndAborts(t *testing.T) {
	egress := newEgress(t)
	mustAdd(t, egress, "egress")
	mustRefill(t, egress, "egress", 100)
	reserved := mustBegin(t, egress, "egress", 40)
	reserved.Scanned = 0
	if reserved != (impl.ReserveReceipt{ID: 1, Bucket: "egress", Tokens: 40, Balance: 100, Reserved: 40, Generation: 0, Revision: 3}) {
		t.Fatalf("BeginTake(40) = %+v, want forty tokens held without spending", reserved)
	}
	if view, ok := egress.Bucket("egress"); !ok || view.Balance != 100 || view.Reserved != 40 {
		t.Fatalf("Bucket(egress) = %+v/%v, want the reservation held", view, ok)
	}
	if got := egress.ReserveCount("egress"); got != 1 {
		t.Fatalf("ReserveCount(egress) = %d, want 1", got)
	}
	commit, err := egress.CommitTake(1, 0)
	if err != nil {
		t.Fatalf("CommitTake(1): %v", err)
	}
	if commit != (impl.CommitReport{ID: 1, Bucket: "egress", Tokens: 40, Balance: 60, Reserved: 0, Generation: 0, Revision: 4}) {
		t.Fatalf("CommitTake(1) = %+v, want the held tokens spent", commit)
	}
	second := mustBegin(t, egress, "egress", 20)
	if second.ID != 2 || second.Reserved != 20 {
		t.Fatalf("BeginTake(20) = %+v, want a second reservation", second)
	}
	if err := egress.AbortTake(second.ID); err != nil {
		t.Fatalf("AbortTake(%d): %v", second.ID, err)
	}
	if got := egress.ReserveCount("egress"); got != 0 {
		t.Fatalf("ReserveCount(egress) = %d, want 0", got)
	}
	if view, ok := egress.Bucket("egress"); !ok || view.Balance != 60 || view.Reserved != 0 {
		t.Fatalf("Bucket(egress) = %+v/%v, want the abort to release the hold", view, ok)
	}
	if got := egress.Spent("egress"); got != 40 {
		t.Fatalf("Spent(egress) = %d, want only the committed take", got)
	}
	if got := len(egress.Ledger("egress")); got != 1 {
		t.Fatalf("Ledger(egress) has %d entries, want 1", got)
	}
	stats := egress.Stats()
	if stats.Reserves != 2 || stats.Commits != 1 || stats.Aborts != 1 {
		t.Fatalf("Stats() = %+v, want two reservations, one commit and one abort", stats)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyIdentifiersAndUnknownBuckets(t *testing.T) {
	egress := newEgress(t)
	if _, err := egress.AddBucket(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddBucket with an empty name = %v, want ErrArgument", err)
	}
	mustAdd(t, egress, "egress")
	if _, err := egress.AddBucket("egress"); !errors.Is(err, impl.ErrBucketExists) {
		t.Fatalf("AddBucket twice = %v, want ErrBucketExists", err)
	}
	if view, ok := egress.Bucket("ghost"); ok || view.Name != "" {
		t.Fatalf("Bucket(ghost) = %+v/%v, want an unknown bucket", view, ok)
	}
	if got, ok := egress.Balance("ghost"); ok || got != 0 {
		t.Fatalf("Balance(ghost) = %d/%v, want an unknown bucket", got, ok)
	}
	if got, ok := egress.Reserved("ghost"); ok || got != 0 {
		t.Fatalf("Reserved(ghost) = %d/%v, want an unknown bucket", got, ok)
	}
	if _, err := egress.Take("ghost", 1, 0); !errors.Is(err, impl.ErrBucketNotFound) {
		t.Fatalf("Take from an unknown bucket = %v, want ErrBucketNotFound", err)
	}
	if _, err := egress.Refill("ghost", 1, 0); !errors.Is(err, impl.ErrBucketNotFound) {
		t.Fatalf("Refill of an unknown bucket = %v, want ErrBucketNotFound", err)
	}
	if _, err := egress.BeginTake("ghost", 1, 0); !errors.Is(err, impl.ErrBucketNotFound) {
		t.Fatalf("BeginTake on an unknown bucket = %v, want ErrBucketNotFound", err)
	}
	if got := egress.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := egress.BucketCount(); got != 1 {
		t.Fatalf("BucketCount() = %d, want the rejected declarations to leave 1", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidTokenAmounts(t *testing.T) {
	egress := newEgress(t)
	mustAdd(t, egress, "egress")
	mustRefill(t, egress, "egress", 10)
	if _, err := egress.Take("egress", 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Take of zero tokens = %v, want ErrArgument", err)
	}
	if _, err := egress.Take("egress", -1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Take of a negative amount = %v, want ErrArgument", err)
	}
	if _, err := egress.Refill("egress", 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Refill of zero tokens = %v, want ErrArgument", err)
	}
	if _, err := egress.BeginTake("egress", 0, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginTake of zero tokens = %v, want ErrArgument", err)
	}
	if _, err := egress.Take("egress", 11, 0); !errors.Is(err, impl.ErrInsufficient) {
		t.Fatalf("Take above the balance = %v, want ErrInsufficient", err)
	}
	if _, err := egress.BeginTake("egress", 11, 0); !errors.Is(err, impl.ErrInsufficient) {
		t.Fatalf("BeginTake above the balance = %v, want ErrInsufficient", err)
	}
	if got, ok := egress.Balance("egress"); !ok || got != 10 {
		t.Fatalf("Balance(egress) = %d/%v, want the rejected operations to leave 10", got, ok)
	}
	if got := egress.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownReservation(t *testing.T) {
	egress := newEgress(t)
	mustAdd(t, egress, "egress")
	mustRefill(t, egress, "egress", 100)
	first := mustBegin(t, egress, "egress", 10)
	second := mustBegin(t, egress, "egress", 10)
	if _, err := egress.CommitTake(99, 0); !errors.Is(err, impl.ErrNoReserve) {
		t.Fatalf("CommitTake(99) = %v, want ErrNoReserve", err)
	}
	if err := egress.AbortTake(99); !errors.Is(err, impl.ErrNoReserve) {
		t.Fatalf("AbortTake(99) = %v, want ErrNoReserve", err)
	}
	if err := egress.AbortTake(first.ID); err != nil {
		t.Fatalf("AbortTake(%d): %v", first.ID, err)
	}
	if err := egress.AbortTake(second.ID); err != nil {
		t.Fatalf("AbortTake(%d): %v", second.ID, err)
	}
	if _, err := egress.CommitTake(first.ID, 0); !errors.Is(err, impl.ErrNoReserve) {
		t.Fatalf("CommitTake of an aborted reservation = %v, want ErrNoReserve", err)
	}
	if got := egress.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got, ok := egress.Balance("egress"); !ok || got != 100 {
		t.Fatalf("Balance(egress) = %d/%v, want the aborts to leave 100", got, ok)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBucketBudgetRejectsExtraBuckets(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBuckets = 3
	egress := impl.NewEgressTokenBucket(cfg)
	mustAdd(t, egress, "a")
	mustAdd(t, egress, "b")
	mustAdd(t, egress, "c")
	if _, err := egress.AddBucket("d"); !errors.Is(err, impl.ErrBucketLimit) {
		t.Fatalf("AddBucket past the bucket budget = %v, want ErrBucketLimit", err)
	}
	if got := egress.BucketCount(); got != 3 {
		t.Fatalf("BucketCount() = %d, want 3", got)
	}
	if got := egress.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReservationBudgetReopensAfterAbort(t *testing.T) {
	cfg := testConfig()
	cfg.ReserveLimit = 2
	egress := impl.NewEgressTokenBucket(cfg)
	mustAdd(t, egress, "egress")
	mustRefill(t, egress, "egress", 100)
	first := mustBegin(t, egress, "egress", 10)
	second := mustBegin(t, egress, "egress", 10)
	if _, err := egress.BeginTake("egress", 10, 0); !errors.Is(err, impl.ErrReserveLimit) {
		t.Fatalf("BeginTake past the reservation budget = %v, want ErrReserveLimit", err)
	}
	if err := egress.AbortTake(first.ID); err != nil {
		t.Fatalf("AbortTake(%d): %v", first.ID, err)
	}
	third := mustBegin(t, egress, "egress", 10)
	if third.Reserved != 20 {
		t.Fatalf("BeginTake after the abort = %+v, want two held reservations", third)
	}
	if _, err := egress.CommitTake(second.ID, 0); err != nil {
		t.Fatalf("CommitTake(%d): %v", second.ID, err)
	}
	if err := egress.AbortTake(third.ID); err != nil {
		t.Fatalf("AbortTake(%d): %v", third.ID, err)
	}
	if got, ok := egress.Balance("egress"); !ok || got != 90 {
		t.Fatalf("Balance(egress) = %d/%v, want only the committed take spent", got, ok)
	}
	if got := egress.ReserveCount("egress"); got != 0 {
		t.Fatalf("ReserveCount(egress) = %d, want 0", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsBalances(t *testing.T) {
	source := newEgress(t)
	mustAdd(t, source, "a")
	mustAdd(t, source, "b")
	mustRefill(t, source, "a", 100)
	mustRefill(t, source, "b", 50)
	mustTake(t, source, "a", 30)
	held := mustBegin(t, source, "b", 20)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewEgressTokenBucket(impl.Config{
		MaxBuckets:   20,
		Capacity:     500,
		ReserveLimit: 8,
		MaxScan:      48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.BucketCount(); got != 2 {
		t.Fatalf("BucketCount() after restore = %d, want 2", got)
	}
	if got := fresh.Generation(); got != 0 {
		t.Fatalf("Generation() after restore = %d, want 0", got)
	}
	if view, ok := fresh.Bucket("a"); !ok || view.Balance != 70 || view.Reserved != 0 || view.Capacity != 100 {
		t.Fatalf("Bucket(a) after restore = %+v/%v, want the spent balance kept", view, ok)
	}
	if view, ok := fresh.Bucket("b"); !ok || view.Balance != 50 || view.Reserved != 20 {
		t.Fatalf("Bucket(b) after restore = %+v/%v, want the open reservation kept", view, ok)
	}
	commit, err := fresh.CommitTake(held.ID, 0)
	if err != nil {
		t.Fatalf("CommitTake(%d) after restore: %v", held.ID, err)
	}
	if commit.Balance != 30 || commit.Reserved != 0 {
		t.Fatalf("CommitTake after restore = %+v, want the restored reservation spent", commit)
	}
	taken := mustTake(t, fresh, "a", 10)
	if taken.Balance != 60 {
		t.Fatalf("Take(10) after restore = %+v, want 60 left", taken)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	before := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-token-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if got := fresh.BucketCount(); got != 2 {
			t.Fatalf("BucketCount() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Bucket("a"); !ok || view.Balance != 60 {
			t.Fatalf("Bucket(a) after rejected payload %d = %+v/%v, want the balance unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelTakesOnDistinctBuckets(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBuckets = 40
	egress := impl.NewEgressTokenBucket(cfg)
	for i := 0; i < 40; i++ {
		mustAdd(t, egress, fmt.Sprintf("b%02d", i))
		mustRefill(t, egress, fmt.Sprintf("b%02d", i), 10)
	}
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := egress.Take(fmt.Sprintf("b%02d", id), 1, egress.Generation()); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Take: %v", err)
	}
	if got := egress.Stats().Takes; got != workers {
		t.Fatalf("Stats().Takes = %d, want %d", got, workers)
	}
	if got := egress.Stats().Tokens; got != workers {
		t.Fatalf("Stats().Tokens = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		name := fmt.Sprintf("b%02d", i)
		if got, ok := egress.Balance(name); !ok || got != 9 {
			t.Fatalf("Balance(%s) = %d/%v, want 9", name, got, ok)
		}
	}
	if got := egress.BucketCount(); got != workers {
		t.Fatalf("BucketCount() = %d, want %d", got, workers)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStaleGeneration(t *testing.T) {
	egress := newEgress(t)
	mustAdd(t, egress, "egress")
	mustRefill(t, egress, "egress", 100)
	wide := impl.Config{
		MaxBuckets:   8,
		Capacity:     200,
		ReserveLimit: 4,
		MaxScan:      32,
	}
	if err := egress.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := egress.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if _, err := egress.Take("egress", 1, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Take with an old generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := egress.BeginTake("egress", 1, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("BeginTake with an old generation = %v, want ErrStaleGeneration", err)
	}
	if got, ok := egress.Balance("egress"); !ok || got != 100 {
		t.Fatalf("Balance(egress) = %d/%v, want 100", got, ok)
	}
	taken := mustTake(t, egress, "egress", 1)
	if taken.Balance != 99 || taken.Generation != 1 {
		t.Fatalf("Take at the current generation = %+v, want one token spent", taken)
	}
	if got := egress.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := egress.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
