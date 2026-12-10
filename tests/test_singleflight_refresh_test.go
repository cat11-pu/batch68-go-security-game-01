package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-singleflight-refresh"
)

func testRefreshConfig() impl.Config {
	return impl.Config{
		MaxEntries: 8,
		MaxLeases:  4,
		LeaseTTL:   2,
		MaxBody:    64,
		MaxBatch:   2,
		MaxScan:    32,
	}
}

func newCache(t *testing.T) *impl.SingleflightRefresh {
	t.Helper()
	return impl.NewSingleflightRefresh(testRefreshConfig())
}

func mustPut(t *testing.T, cache *impl.SingleflightRefresh, key, body string) impl.EntryView {
	t.Helper()
	view, err := cache.Put(key, []byte(body))
	if err != nil {
		t.Fatalf("Put(%s, %q): %v", key, body, err)
	}
	return view
}

func mustAcquire(t *testing.T, cache *impl.SingleflightRefresh, key string, generation uint64) impl.Lease {
	t.Helper()
	lease, err := cache.Acquire(key, generation)
	if err != nil {
		t.Fatalf("Acquire(%s, %d): %v", key, generation, err)
	}
	return lease
}

func mustCommit(t *testing.T, cache *impl.SingleflightRefresh, id uint64, body string, generation uint64) impl.RefreshReceipt {
	t.Helper()
	receipt, err := cache.Commit(id, []byte(body), generation)
	if err != nil {
		t.Fatalf("Commit(%d, %q, %d): %v", id, body, generation, err)
	}
	checkScanned(t, receipt.Scanned, cache.Config().MaxScan)
	return receipt
}

func mustAdvance(t *testing.T, cache *impl.SingleflightRefresh, rounds int) impl.RoundReport {
	t.Helper()
	report, err := cache.Advance(rounds)
	if err != nil {
		t.Fatalf("Advance(%d): %v", rounds, err)
	}
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantKeys(t *testing.T, what string, got, want []string) {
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

func TestNewCacheReportsEmptyState(t *testing.T) {
	cache := impl.NewSingleflightRefresh(testRefreshConfig())
	if got := cache.Config(); got != testRefreshConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRefreshConfig())
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := cache.Now(); got != 1 {
		t.Fatalf("Now() = %d, want the initial round 1", got)
	}
	if got := cache.EntryCount(); got != 0 {
		t.Fatalf("EntryCount() = %d, want 0", got)
	}
	if got := cache.Keys(); len(got) != 0 {
		t.Fatalf("Keys() = %v, want none", got)
	}
	if view, ok := cache.Value("k1"); ok || view.Key != "" || len(view.Body) != 0 {
		t.Fatalf("Value(k1) = %+v/%v, want a miss", view, ok)
	}
	if got, ok := cache.Version("k1"); ok || got != 0 {
		t.Fatalf("Version(k1) = %d/%v, want a miss", got, ok)
	}
	if got := cache.Leases(); len(got) != 0 {
		t.Fatalf("Leases() = %v, want none", got)
	}
	if got := cache.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want 0", got)
	}
	if lease, ok := cache.Lease(1); ok || lease.ID != 0 {
		t.Fatalf("Lease(1) = %+v/%v, want an unknown lease", lease, ok)
	}
	if got := cache.Conflicts(); got != 0 {
		t.Fatalf("Conflicts() = %d, want 0", got)
	}
	if got := cache.UpstreamCalls(); got != 0 {
		t.Fatalf("UpstreamCalls() = %d, want 0", got)
	}
	if got := cache.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := cache.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := cache.LastRefresh(); got != (impl.RefreshReceipt{}) {
		t.Fatalf("LastRefresh() = %+v, want zero", got)
	}
	if got := cache.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate() on an empty cache: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	cache := newCache(t)
	mustPut(t, cache, "k1", "v1")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxEntries = 0 },
		func(c *impl.Config) { c.MaxLeases = 0 },
		func(c *impl.Config) { c.LeaseTTL = 0 },
		func(c *impl.Config) { c.MaxBody = 0 },
		func(c *impl.Config) { c.MaxBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testRefreshConfig()
		patch(&bad)
		if err := cache.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := cache.Config(); got != testRefreshConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := cache.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 1", got)
	}
	if got := cache.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	cache := newCache(t)
	wide := impl.Config{
		MaxEntries: 16,
		MaxLeases:  8,
		LeaseTTL:   4,
		MaxBody:    128,
		MaxBatch:   4,
		MaxScan:    64,
	}
	if err := cache.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := cache.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want a wider bound set to leave the generation at 0", got)
	}
	entry := mustPut(t, cache, "k1", "v1")
	if entry != (impl.EntryView{Key: "k1", Version: 1, Body: 2}) {
		t.Fatalf("Put(k1, v1) = %+v, want the first version of a two byte body", entry)
	}
	lease := mustAcquire(t, cache, "k1", 1)
	if lease != (impl.Lease{ID: 1, Key: "k1", Version: 1, ExpiresAt: 5, Generation: 1}) {
		t.Fatalf("Acquire(k1, 1) = %+v, want a lease valid through round 4", lease)
	}
	if got := cache.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want taking a lease to leave it at 1", got)
	}
	receipt := mustCommit(t, cache, lease.ID, "v2", 1)
	if receipt != (impl.RefreshReceipt{Lease: 1, Key: "k1", Version: 2, Previous: 1, Body: 2, Scanned: 1, Generation: 1}) {
		t.Fatalf("Commit(1, v2) = %+v, want the second version written", receipt)
	}
	if view, ok := cache.Value("k1"); !ok || view.Version != 2 || string(view.Body) != "v2" {
		t.Fatalf("Value(k1) = %+v/%v, want the refreshed body", view, ok)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPutValueAndInvalidate(t *testing.T) {
	cache := newCache(t)
	mustPut(t, cache, "k1", "aa")
	mustPut(t, cache, "k2", "bbb")
	third := mustPut(t, cache, "k1", "cccc")
	if third != (impl.EntryView{Key: "k1", Version: 2, Body: 4}) {
		t.Fatalf("Put(k1, cccc) = %+v, want the second version of a four byte body", third)
	}
	wantKeys(t, "Keys()", cache.Keys(), []string{"k1", "k2"})
	if got := cache.EntryCount(); got != 2 {
		t.Fatalf("EntryCount() = %d, want 2", got)
	}
	view, ok := cache.Value("k1")
	if !ok || view.Version != 2 || string(view.Body) != "cccc" {
		t.Fatalf("Value(k1) = %+v/%v, want the newest body", view, ok)
	}
	if got, ok := cache.Version("k1"); !ok || got != 2 {
		t.Fatalf("Version(k1) = %d/%v, want 2", got, ok)
	}
	dropped, err := cache.Invalidate("k2")
	if err != nil {
		t.Fatalf("Invalidate(k2): %v", err)
	}
	if dropped != (impl.EntryView{Key: "k2", Version: 1, Body: 3}) {
		t.Fatalf("Invalidate(k2) = %+v, want the dropped entry reported", dropped)
	}
	wantKeys(t, "Keys() after invalidate", cache.Keys(), []string{"k1"})
	if _, ok := cache.Version("k2"); ok {
		t.Fatalf("Version(k2) reported a key that was invalidated")
	}
	if got := cache.Summary(); got != (impl.Summary{Entries: 1, Now: 1, Generation: 4}) {
		t.Fatalf("Summary() = %+v, want one entry at generation 4", got)
	}
	if got := cache.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLeaseIsExclusiveAndReleasable(t *testing.T) {
	cache := newCache(t)
	mustPut(t, cache, "k1", "v1")
	first := mustAcquire(t, cache, "k1", 1)
	if first.Version != 1 || first.ExpiresAt != 3 {
		t.Fatalf("Acquire(k1, 1) = %+v, want the observed version and an expiry at round 3", first)
	}
	if got := cache.LeaseCount(); got != 1 {
		t.Fatalf("LeaseCount() = %d, want 1", got)
	}
	if _, err := cache.Acquire("k1", 1); !errors.Is(err, impl.ErrLeaseHeld) {
		t.Fatalf("second Acquire on the same key = %v, want ErrLeaseHeld", err)
	}
	if got := cache.Conflicts(); got != 1 {
		t.Fatalf("Conflicts() = %d, want 1", got)
	}
	if err := cache.Release(first.ID); err != nil {
		t.Fatalf("Release(1): %v", err)
	}
	if got := cache.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() after release = %d, want 0", got)
	}
	second := mustAcquire(t, cache, "k1", 1)
	receipt := mustCommit(t, cache, second.ID, "v2", 1)
	if receipt.Version != 2 || receipt.Previous != 1 || receipt.Body != 2 {
		t.Fatalf("Commit(2, v2) = %+v, want the version to move to 2", receipt)
	}
	if got := cache.UpstreamCalls(); got != 1 {
		t.Fatalf("UpstreamCalls() = %d, want 1", got)
	}
	stats := cache.Stats()
	if stats.Puts != 1 || stats.Refreshed != 1 || stats.Released != 1 || stats.Conflicts != 1 || stats.Leases != 0 {
		t.Fatalf("Stats() = %+v, want one lease released and one refreshed", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitChecksGeneration(t *testing.T) {
	cache := newCache(t)
	mustPut(t, cache, "k1", "v1")
	lease := mustAcquire(t, cache, "k1", 1)
	if _, err := cache.Commit(lease.ID, []byte("v2"), 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Commit with a stale generation = %v, want ErrStaleGeneration", err)
	}
	if view, ok := cache.Value("k1"); !ok || view.Version != 1 {
		t.Fatalf("Value(k1) after a stale commit = %+v/%v, want the first version", view, ok)
	}
	receipt := mustCommit(t, cache, lease.ID, "v2", 1)
	if receipt.Version != 2 || receipt.Generation != 1 {
		t.Fatalf("Commit with the current generation = %+v, want the refresh written", receipt)
	}
	if got := cache.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceKeepsLeaseValidInsideWindow(t *testing.T) {
	cache := newCache(t)
	mustPut(t, cache, "k1", "v1")
	first := mustAcquire(t, cache, "k1", 1)
	report := mustAdvance(t, cache, 1)
	if report != (impl.RoundReport{Now: 2, Advanced: 1, Generation: 2}) {
		t.Fatalf("Advance(1) = %+v, want round 2 at generation 2", report)
	}
	inside := mustCommit(t, cache, first.ID, "v2", 2)
	if inside.Version != 2 {
		t.Fatalf("Commit inside the lease window = %+v, want the refresh written", inside)
	}
	second := mustAcquire(t, cache, "k1", 2)
	if second.ExpiresAt != 4 {
		t.Fatalf("Acquire(k1, 2) = %+v, want an expiry at round 4", second)
	}
	later := mustAdvance(t, cache, 1)
	if later != (impl.RoundReport{Now: 3, Advanced: 1, Generation: 3}) {
		t.Fatalf("Advance(1) = %+v, want round 3 at generation 3", later)
	}
	third := mustCommit(t, cache, second.ID, "v3", 3)
	if third.Version != 3 || third.Previous != 2 {
		t.Fatalf("second Commit inside the lease window = %+v, want the third version written", third)
	}
	if view, ok := cache.Value("k1"); !ok || view.Version != 3 || string(view.Body) != "v3" {
		t.Fatalf("Value(k1) = %+v/%v, want the refreshed body", view, ok)
	}
	stats := cache.Stats()
	if stats.Advances != 2 || stats.Refreshed != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two advances and two refreshes", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyKeysAndUnknownLeases(t *testing.T) {
	cache := newCache(t)
	if _, err := cache.Put("", []byte("v1")); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Put with an empty key = %v, want ErrArgument", err)
	}
	if _, err := cache.Put("k1", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Put with an empty body = %v, want ErrArgument", err)
	}
	mustPut(t, cache, "k1", "v1")
	if _, err := cache.Acquire("ghost", 1); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("Acquire for an unknown key = %v, want ErrUnknownKey", err)
	}
	if _, err := cache.Commit(99, []byte("v2"), 1); !errors.Is(err, impl.ErrNoLease) {
		t.Fatalf("Commit for an unknown lease = %v, want ErrNoLease", err)
	}
	if err := cache.Release(99); !errors.Is(err, impl.ErrNoLease) {
		t.Fatalf("Release for an unknown lease = %v, want ErrNoLease", err)
	}
	if _, err := cache.Invalidate("ghost"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("Invalidate for an unknown key = %v, want ErrUnknownKey", err)
	}
	if got := cache.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := cache.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectCommitAfterAnotherWriter(t *testing.T) {
	cache := newCache(t)
	mustPut(t, cache, "k1", "v1")
	lease := mustAcquire(t, cache, "k1", 1)
	mustPut(t, cache, "k1", "v2")
	if _, err := cache.Commit(lease.ID, []byte("v3"), 2); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("Commit after another writer = %v, want ErrVersionConflict", err)
	}
	if view, ok := cache.Value("k1"); !ok || view.Version != 2 || string(view.Body) != "v2" {
		t.Fatalf("Value(k1) = %+v/%v, want the newer writer kept", view, ok)
	}
	if got := cache.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInvalidateRejectsLeasedKeys(t *testing.T) {
	cache := newCache(t)
	mustPut(t, cache, "k1", "v1")
	lease := mustAcquire(t, cache, "k1", 1)
	if _, err := cache.Invalidate("k1"); !errors.Is(err, impl.ErrLeaseHeld) {
		t.Fatalf("Invalidate on a leased key = %v, want ErrLeaseHeld", err)
	}
	if err := cache.Release(lease.ID); err != nil {
		t.Fatalf("Release(1): %v", err)
	}
	dropped, err := cache.Invalidate("k1")
	if err != nil {
		t.Fatalf("Invalidate(k1): %v", err)
	}
	if dropped.Key != "k1" || dropped.Version != 1 {
		t.Fatalf("Invalidate(k1) = %+v, want the dropped entry", dropped)
	}
	wantKeys(t, "Keys() after invalidate", cache.Keys(), nil)
	if got := cache.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEntryQuotaRejectsExtraEntries(t *testing.T) {
	cfg := impl.Config{
		MaxEntries: 2,
		MaxLeases:  4,
		LeaseTTL:   2,
		MaxBody:    64,
		MaxBatch:   2,
		MaxScan:    32,
	}
	cache := impl.NewSingleflightRefresh(cfg)
	mustPut(t, cache, "k1", "v1")
	mustPut(t, cache, "k2", "v2")
	if _, err := cache.Put("k3", []byte("v3")); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("Put past the entry budget = %v, want ErrEntryLimit", err)
	}
	wider := cfg
	wider.MaxEntries = 4
	if err := cache.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	view := mustPut(t, cache, "k3", "v3")
	if view != (impl.EntryView{Key: "k3", Version: 1, Body: 2}) {
		t.Fatalf("Put(k3, v3) = %+v, want the third key at its first version", view)
	}
	if got := cache.EntryCount(); got != 3 {
		t.Fatalf("EntryCount() = %d, want 3", got)
	}
	if got := cache.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := cache.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLeaseBudgetAndCompact(t *testing.T) {
	cfg := impl.Config{
		MaxEntries: 8,
		MaxLeases:  2,
		LeaseTTL:   1,
		MaxBody:    64,
		MaxBatch:   1,
		MaxScan:    16,
	}
	cache := impl.NewSingleflightRefresh(cfg)
	mustPut(t, cache, "k1", "v1")
	mustPut(t, cache, "k2", "v2")
	mustPut(t, cache, "k3", "v3")
	mustAcquire(t, cache, "k1", 3)
	mustAcquire(t, cache, "k2", 3)
	if _, err := cache.Acquire("k3", 3); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("Acquire past the lease budget = %v, want ErrLeaseLimit", err)
	}
	mustAdvance(t, cache, 1)
	if _, err := cache.Acquire("k3", 4); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("Acquire while expired leases still hold the budget = %v, want ErrLeaseLimit", err)
	}
	first, err := cache.Compact(4)
	if err != nil {
		t.Fatalf("Compact(4): %v", err)
	}
	checkScanned(t, first.Scanned, cfg.MaxScan)
	if first.Dropped != 1 || first.Remaining != 1 {
		t.Fatalf("Compact(4) = %+v, want one dropped and one left", first)
	}
	second, err := cache.Compact(first.Generation)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScanned(t, second.Scanned, cfg.MaxScan)
	if second.Dropped != 1 || second.Remaining != 0 {
		t.Fatalf("second Compact = %+v, want the last expired lease dropped", second)
	}
	if _, err := cache.Acquire("k1", second.Generation); err != nil {
		t.Fatalf("Acquire after compaction: %v", err)
	}
	if got := cache.Stats().Dropped; got != 2 {
		t.Fatalf("Stats().Dropped = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLeases(t *testing.T) {
	source := newCache(t)
	mustPut(t, source, "k1", "v1")
	mustPut(t, source, "k2", "w1")
	lease := mustAcquire(t, source, "k1", 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSingleflightRefresh(impl.Config{
		MaxEntries: 4,
		MaxLeases:  1,
		LeaseTTL:   9,
		MaxBody:    8,
		MaxBatch:   1,
		MaxScan:    8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRefreshConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testRefreshConfig())
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if got := fresh.Now(); got != 1 {
		t.Fatalf("Now() after restore = %d, want the snapshot round 1", got)
	}
	if got := fresh.EntryCount(); got != 2 {
		t.Fatalf("EntryCount() after restore = %d, want 2", got)
	}
	if got, ok := fresh.Version("k1"); !ok || got != 1 {
		t.Fatalf("Version(k1) after restore = %d/%v, want 1", got, ok)
	}
	if got := fresh.LeaseCount(); got != 1 {
		t.Fatalf("LeaseCount() after restore = %d, want 1", got)
	}
	restored, ok := fresh.Lease(lease.ID)
	if !ok || restored != (impl.Lease{ID: 1, Key: "k1", Version: 1, ExpiresAt: 3, Generation: 2}) {
		t.Fatalf("Lease(1) after restore = %+v/%v, want the observed version and generation", restored, ok)
	}
	receipt := mustCommit(t, fresh, lease.ID, "v2", 2)
	if receipt.Version != 2 || receipt.Previous != 1 {
		t.Fatalf("Commit after restore = %+v, want the refresh written over the restored version", receipt)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsTruncatedPayload(t *testing.T) {
	source := newCache(t)
	mustPut(t, source, "k1", "v1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newCache(t)
	for i, payload := range [][]byte{nil, []byte("not-a-refresh-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.EntryCount(); got != 0 {
			t.Fatalf("EntryCount() after rejected payload %d = %d, want an unchanged cache", i, got)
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
	if got := fresh.EntryCount(); got != 1 {
		t.Fatalf("EntryCount() after a valid restore = %d, want 1", got)
	}
	if view, ok := fresh.Value("k1"); !ok || string(view.Body) != "v1" {
		t.Fatalf("Value(k1) after a valid restore = %+v/%v, want the stored body", view, ok)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after a valid restore = %d, want the snapshot generation 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelRefreshesOnDistinctKeys(t *testing.T) {
	cache := newCache(t)
	keys := []string{"k1", "k2", "k3", "k4"}
	for _, key := range keys {
		mustPut(t, cache, key, "v1")
	}
	leases := make([]impl.Lease, 0, len(keys))
	for _, key := range keys {
		leases = append(leases, mustAcquire(t, cache, key, 4))
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(leases))
	for index, lease := range leases {
		wg.Add(1)
		go func(id uint64, body string) {
			defer wg.Done()
			if _, err := cache.Commit(id, []byte(body), 4); err != nil {
				failures <- err
			}
		}(lease.ID, keys[index]+"-refreshed")
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Commit: %v", err)
	}
	for _, key := range keys {
		view, ok := cache.Value(key)
		if !ok || view.Version != 2 {
			t.Fatalf("Value(%s) = %+v/%v, want the refreshed second version", key, view, ok)
		}
	}
	if got := cache.LeaseCount(); got != 0 {
		t.Fatalf("LeaseCount() = %d, want every lease committed", got)
	}
	if got := cache.UpstreamCalls(); got != 4 {
		t.Fatalf("UpstreamCalls() = %d, want 4", got)
	}
	if got := cache.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want the four seed puts to leave it at 4", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
