package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-cache-warmup-generation"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxEntries:   128,
		MaxBatchKeys: 16,
		MaxBatches:   4,
		MaxScan:      32,
	}
}

func newCache(t *testing.T) *impl.WarmupGenerationCache {
	t.Helper()
	return impl.NewWarmupGenerationCache(testConfig())
}

func mustWarm(t *testing.T, cache *impl.WarmupGenerationCache, keys []string, generation uint64) impl.WarmReceipt {
	t.Helper()
	receipt, err := cache.Warm(keys, generation)
	if err != nil {
		t.Fatalf("Warm(%v, %d): %v", keys, generation, err)
	}
	checkScanned(t, receipt.Scanned, cache.Config().MaxScan)
	return receipt
}

func mustBegin(t *testing.T, cache *impl.WarmupGenerationCache, keys []string, generation uint64) impl.BatchPlan {
	t.Helper()
	plan, err := cache.BeginBatch(keys, generation)
	if err != nil {
		t.Fatalf("BeginBatch(%v, %d): %v", keys, generation, err)
	}
	return plan
}

func mustEvict(t *testing.T, cache *impl.WarmupGenerationCache, count int) impl.EvictReport {
	t.Helper()
	report, err := cache.Evict(count)
	if err != nil {
		t.Fatalf("Evict(%d): %v", count, err)
	}
	checkScanned(t, report.Scanned, cache.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func sortedKeys(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func wantKeys(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(sortedKeys(got), sortedKeys(want)) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func sortedEntries(in []impl.EntryView) []impl.EntryView {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b impl.EntryView) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	return out
}

func TestNewCacheReportsEmptyState(t *testing.T) {
	cache := impl.NewWarmupGenerationCache(testConfig())
	if got := cache.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := cache.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if got := cache.Source(); got != 1 {
		t.Fatalf("Source() = %d, want 1", got)
	}
	if got := cache.Len(); got != 0 {
		t.Fatalf("Len() = %d, want 0", got)
	}
	if got := cache.Capacity(); got != 128 {
		t.Fatalf("Capacity() = %d, want 128", got)
	}
	if got := cache.OverLimit(); got != 0 {
		t.Fatalf("OverLimit() = %d, want 0", got)
	}
	if got := cache.Keys(); len(got) != 0 {
		t.Fatalf("Keys() = %v, want none", got)
	}
	if got := cache.Entries(); len(got) != 0 {
		t.Fatalf("Entries() = %v, want none", got)
	}
	if view, ok := cache.Get("k1", 1); ok || view.Key != "" {
		t.Fatalf("Get(k1, 1) = %+v/%v, want a miss", view, ok)
	}
	if view, ok := cache.Peek("k1"); ok || view.Key != "" {
		t.Fatalf("Peek(k1) = %+v/%v, want a miss", view, ok)
	}
	if cache.Contains("k1") {
		t.Fatalf("Contains(k1) reported a key that was never warmed")
	}
	if got, ok := cache.EntryGeneration("k1"); ok || got != 0 {
		t.Fatalf("EntryGeneration(k1) = %d/%v, want a miss", got, ok)
	}
	if got := cache.BatchCount(); got != 0 {
		t.Fatalf("BatchCount() = %d, want 0", got)
	}
	if got := cache.Batches(); len(got) != 0 {
		t.Fatalf("Batches() = %v, want none", got)
	}
	if plan, ok := cache.Batch(1); ok || plan.ID != 0 {
		t.Fatalf("Batch(1) = %+v/%v, want no batch", plan, ok)
	}
	if got := cache.Summary(); got != (impl.Summary{Entries: 0, Over: 0, OpenBatches: 0, Generation: 1, Revision: 0}) {
		t.Fatalf("Summary() = %+v, want an empty cache at generation 1", got)
	}
	if got := cache.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := cache.LastWarm(); got != (impl.WarmReceipt{}) {
		t.Fatalf("LastWarm() = %+v, want zero", got)
	}
	if got := cache.LastEvict(); got != (impl.EvictReport{}) {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate() on an empty cache: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	cache := newCache(t)
	mustWarm(t, cache, []string{"k1"}, 1)
	if got := cache.Revision(); got != 1 {
		t.Fatalf("Revision() = %d, want 1", got)
	}
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxEntries = 0 },
		func(c *impl.Config) { c.MaxBatchKeys = 0 },
		func(c *impl.Config) { c.MaxBatches = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := cache.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := cache.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := cache.Revision(); got != 1 {
		t.Fatalf("Revision() after rejected bounds = %d, want 1", got)
	}
	if got := cache.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureShrinksCapacityAndEvicts(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 8
	cfg.MaxBatchKeys = 8
	cache := impl.NewWarmupGenerationCache(cfg)
	keys := []string{"k0", "k1", "k2", "k3", "k4", "k5", "k6", "k7"}
	receipt := mustWarm(t, cache, keys, 1)
	receipt.Scanned = 0
	if receipt != (impl.WarmReceipt{Batch: 1, Keys: 8, Generation: 1, Total: 8, Over: 0, Revision: 1}) {
		t.Fatalf("Warm(eight keys) = %+v, want eight entries at revision 1", receipt)
	}
	tight := cfg
	tight.MaxEntries = 4
	if err := cache.Configure(tight); err != nil {
		t.Fatalf("Configure(%+v): %v", tight, err)
	}
	if got := cache.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := cache.Len(); got != 8 {
		t.Fatalf("Len() after the shrink = %d, want 8", got)
	}
	if got := cache.OverLimit(); got != 4 {
		t.Fatalf("OverLimit() after the shrink = %d, want 4", got)
	}
	report := mustEvict(t, cache, 3)
	report.Scanned = 0
	if report != (impl.EvictReport{Evicted: 3, Remaining: 5, Over: 1, Revision: 2}) {
		t.Fatalf("Evict(3) = %+v, want three entries removed at revision 2", report)
	}
	wantKeys(t, "Keys() after Evict(3)", cache.Keys(), "k3", "k4", "k5", "k6", "k7")
	if got := cache.OverLimit(); got != 1 {
		t.Fatalf("OverLimit() after Evict(3) = %d, want 1", got)
	}
	second := mustEvict(t, cache, 1)
	second.Scanned = 0
	if second != (impl.EvictReport{Evicted: 1, Remaining: 4, Over: 0, Revision: 3}) {
		t.Fatalf("Evict(1) = %+v, want the cache back within capacity", second)
	}
	wantKeys(t, "Keys() after Evict(1)", cache.Keys(), "k4", "k5", "k6", "k7")
	wide := cfg
	wide.MaxEntries = 16
	if err := cache.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := cache.Revision(); got != 3 {
		t.Fatalf("Revision() = %d, want configures to leave it at 3", got)
	}
	lastEvict := cache.LastEvict()
	lastEvict.Scanned = 0
	if lastEvict != second {
		t.Fatalf("LastEvict() = %+v, want %+v", lastEvict, second)
	}
	if got := cache.Stats().Evicted; got != 4 {
		t.Fatalf("Stats().Evicted = %d, want 4", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWarmStoresKeysWithGeneration(t *testing.T) {
	cache := newCache(t)
	receipt := mustWarm(t, cache, []string{"k1", "k2", "k3"}, 1)
	receipt.Scanned = 0
	if receipt != (impl.WarmReceipt{Batch: 1, Keys: 3, Generation: 1, Total: 3, Over: 0, Revision: 1}) {
		t.Fatalf("Warm(k1..k3) = %+v, want three entries at revision 1", receipt)
	}
	view, ok := cache.Get("k1", 1)
	if !ok || view != (impl.EntryView{Key: "k1", Generation: 1}) {
		t.Fatalf("Get(k1, 1) = %+v/%v, want a hit at generation 1", view, ok)
	}
	if _, ok := cache.Get("k9", 1); ok {
		t.Fatalf("Get(k9, 1) reported a key that was never warmed")
	}
	if got, ok := cache.Peek("k2"); !ok || got != (impl.EntryView{Key: "k2", Generation: 1}) {
		t.Fatalf("Peek(k2) = %+v/%v, want the warmed key", got, ok)
	}
	if !cache.Contains("k3") {
		t.Fatalf("Contains(k3) = false, want true")
	}
	if got, ok := cache.EntryGeneration("k3"); !ok || got != 1 {
		t.Fatalf("EntryGeneration(k3) = %d/%v, want generation 1", got, ok)
	}
	if got := cache.Len(); got != 3 {
		t.Fatalf("Len() = %d, want 3", got)
	}
	if got := cache.Capacity(); got != 128 {
		t.Fatalf("Capacity() = %d, want 128", got)
	}
	wantKeys(t, "Keys()", cache.Keys(), "k1", "k2", "k3")
	wantEntries := []impl.EntryView{{Key: "k1", Generation: 1}, {Key: "k2", Generation: 1}, {Key: "k3", Generation: 1}}
	if got := sortedEntries(cache.Entries()); !slices.Equal(got, wantEntries) {
		t.Fatalf("Entries() = %+v, want %+v", got, wantEntries)
	}
	if got := cache.Summary(); got != (impl.Summary{Entries: 3, Over: 0, OpenBatches: 0, Generation: 1, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want three entries", got)
	}
	stats := cache.Stats()
	if stats.Warmed != 3 || stats.Hits != 1 || stats.Misses != 1 || stats.Entries != 3 || stats.Revision != 1 {
		t.Fatalf("Stats() = %+v, want three keys and two hits", stats)
	}
	lastWarm := cache.LastWarm()
	lastWarm.Scanned = 0
	if lastWarm != receipt {
		t.Fatalf("LastWarm() = %+v, want %+v", lastWarm, receipt)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceSourceAndRewarm(t *testing.T) {
	cache := newCache(t)
	mustWarm(t, cache, []string{"k1", "k2"}, 1)
	view, err := cache.AdvanceSource(2)
	if err != nil {
		t.Fatalf("AdvanceSource(2): %v", err)
	}
	if view != (impl.SourceView{Generation: 2, Revision: 2}) {
		t.Fatalf("AdvanceSource(2) = %+v, want generation 2 at revision 2", view)
	}
	if got := cache.Source(); got != 2 {
		t.Fatalf("Source() = %d, want 2", got)
	}
	receipt := mustWarm(t, cache, []string{"k1", "k2"}, 2)
	receipt.Scanned = 0
	if receipt != (impl.WarmReceipt{Batch: 2, Keys: 2, Generation: 2, Total: 2, Over: 0, Revision: 3}) {
		t.Fatalf("Warm(k1, k2) at generation 2 = %+v, want the two keys replaced", receipt)
	}
	if got, ok := cache.Get("k1", 2); !ok || got.Generation != 2 {
		t.Fatalf("Get(k1, 2) = %+v/%v, want the second generation", got, ok)
	}
	if got, ok := cache.EntryGeneration("k2"); !ok || got != 2 {
		t.Fatalf("EntryGeneration(k2) = %d/%v, want generation 2", got, ok)
	}
	if got := cache.Len(); got != 2 {
		t.Fatalf("Len() = %d, want the rewarm to replace rather than duplicate", got)
	}
	if got := cache.Stats().Warmed; got != 4 {
		t.Fatalf("Stats().Warmed = %d, want 4", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginCommitBatch(t *testing.T) {
	cache := newCache(t)
	plan := mustBegin(t, cache, []string{"k1", "k2"}, 1)
	wantPlan := impl.BatchPlan{ID: 1, Keys: []string{"k1", "k2"}, Generation: 1, Revision: 0}
	if plan.ID != wantPlan.ID || plan.Generation != wantPlan.Generation || plan.Revision != wantPlan.Revision || !slices.Equal(plan.Keys, wantPlan.Keys) {
		t.Fatalf("BeginBatch = %+v, want %+v", plan, wantPlan)
	}
	if got := cache.Revision(); got != 0 {
		t.Fatalf("Revision() after Begin = %d, want 0", got)
	}
	if got := cache.BatchCount(); got != 1 {
		t.Fatalf("BatchCount() = %d, want 1", got)
	}
	if got, ok := cache.Batch(plan.ID); !ok || got.ID != plan.ID || !slices.Equal(got.Keys, plan.Keys) {
		t.Fatalf("Batch(1) = %+v/%v, want the open batch", got, ok)
	}
	if got := cache.Batches(); len(got) != 1 || got[0].ID != plan.ID {
		t.Fatalf("Batches() = %+v, want the open batch", got)
	}
	receipt, err := cache.CommitBatch(plan.ID, 1)
	if err != nil {
		t.Fatalf("CommitBatch(%d, 1): %v", plan.ID, err)
	}
	checkScanned(t, receipt.Scanned, testConfig().MaxScan)
	receipt.Scanned = 0
	if receipt != (impl.WarmReceipt{Batch: 1, Keys: 2, Generation: 1, Total: 2, Over: 0, Revision: 1}) {
		t.Fatalf("CommitBatch(1, 1) = %+v, want two entries at revision 1", receipt)
	}
	if got := cache.BatchCount(); got != 0 {
		t.Fatalf("BatchCount() after Commit = %d, want 0", got)
	}
	if err := cache.AbortBatch(plan.ID); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("AbortBatch after Commit = %v, want ErrBatchNotFound", err)
	}
	if got := cache.Len(); got != 2 {
		t.Fatalf("Len() = %d, want 2", got)
	}
	if got := cache.Stats().Warmed; got != 2 {
		t.Fatalf("Stats().Warmed = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictRemovesOldestGeneration(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 6
	cfg.MaxBatchKeys = 4
	cache := impl.NewWarmupGenerationCache(cfg)
	mustWarm(t, cache, []string{"k1", "k2", "k3"}, 1)
	if _, err := cache.AdvanceSource(2); err != nil {
		t.Fatalf("AdvanceSource(2): %v", err)
	}
	mustWarm(t, cache, []string{"k4", "k5", "k6"}, 2)
	report := mustEvict(t, cache, 2)
	report.Scanned = 0
	if report != (impl.EvictReport{Evicted: 2, Remaining: 4, Over: 0, Revision: 4}) {
		t.Fatalf("Evict(2) = %+v, want the two oldest-generation keys removed", report)
	}
	wantKeys(t, "Keys() after Evict(2)", cache.Keys(), "k3", "k4", "k5", "k6")
	if got, ok := cache.EntryGeneration("k3"); !ok || got != 1 {
		t.Fatalf("EntryGeneration(k3) = %d/%v, want the first generation", got, ok)
	}
	if got, ok := cache.EntryGeneration("k4"); !ok || got != 2 {
		t.Fatalf("EntryGeneration(k4) = %d/%v, want the second generation", got, ok)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyKeysAndStaleGeneration(t *testing.T) {
	cache := newCache(t)
	if _, err := cache.Warm(nil, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Warm without keys = %v, want ErrArgument", err)
	}
	if _, err := cache.Warm([]string{""}, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Warm with an empty key = %v, want ErrArgument", err)
	}
	if _, err := cache.Warm([]string{"k1", "k1"}, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Warm with a duplicate key = %v, want ErrArgument", err)
	}
	if _, err := cache.Warm([]string{"k1"}, 9); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Warm under a foreign generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := cache.CommitBatch(99, 1); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("CommitBatch(99) = %v, want ErrBatchNotFound", err)
	}
	if err := cache.AbortBatch(99); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("AbortBatch(99) = %v, want ErrBatchNotFound", err)
	}
	if _, ok := cache.Get("", 1); ok {
		t.Fatalf("Get with an empty key reported a hit")
	}
	if _, ok := cache.Peek(""); ok {
		t.Fatalf("Peek with an empty key reported a hit")
	}
	if got := cache.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := cache.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectClosedAndStaleBatchCommits(t *testing.T) {
	cache := newCache(t)
	plan := mustBegin(t, cache, []string{"k1"}, 1)
	if _, err := cache.CommitBatch(plan.ID, 1); err != nil {
		t.Fatalf("CommitBatch(%d, 1): %v", plan.ID, err)
	}
	if _, err := cache.CommitBatch(plan.ID, 1); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("repeated CommitBatch = %v, want ErrBatchNotFound", err)
	}
	second := mustBegin(t, cache, []string{"k2"}, 1)
	if _, err := cache.CommitBatch(second.ID, 9); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitBatch under a foreign generation = %v, want ErrStaleGeneration", err)
	}
	if got := cache.BatchCount(); got != 1 {
		t.Fatalf("BatchCount() after a rejected commit = %d, want the batch to stay open", got)
	}
	if err := cache.AbortBatch(second.ID); err != nil {
		t.Fatalf("AbortBatch(%d): %v", second.ID, err)
	}
	if got := cache.BatchCount(); got != 0 {
		t.Fatalf("BatchCount() after Abort = %d, want 0", got)
	}
	if got := cache.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBatchOverKeyBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBatchKeys = 3
	cache := impl.NewWarmupGenerationCache(cfg)
	tooMany := []string{"k1", "k2", "k3", "k4"}
	if _, err := cache.Warm(tooMany, 1); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("Warm over the batch key budget = %v, want ErrBatchLimit", err)
	}
	if _, err := cache.BeginBatch(tooMany, 1); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("BeginBatch over the batch key budget = %v, want ErrBatchLimit", err)
	}
	plan := mustBegin(t, cache, []string{"k1", "k2", "k3"}, 1)
	receipt, err := cache.CommitBatch(plan.ID, 1)
	if err != nil {
		t.Fatalf("CommitBatch(%d, 1): %v", plan.ID, err)
	}
	checkScanned(t, receipt.Scanned, cfg.MaxScan)
	if got := cache.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCapacityRejectsExtraKeys(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 3
	cfg.MaxBatchKeys = 4
	cache := impl.NewWarmupGenerationCache(cfg)
	mustWarm(t, cache, []string{"k1", "k2", "k3"}, 1)
	if _, err := cache.Warm([]string{"k4"}, 1); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Warm past the capacity = %v, want ErrCapacity", err)
	}
	if _, err := cache.BeginBatch([]string{"k4"}, 1); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("BeginBatch past the capacity = %v, want ErrCapacity", err)
	}
	if got := cache.Len(); got != 3 {
		t.Fatalf("Len() = %d, want 3", got)
	}
	if got := cache.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBatchCountQuota(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBatches = 2
	cache := impl.NewWarmupGenerationCache(cfg)
	first := mustBegin(t, cache, []string{"k1"}, 1)
	mustBegin(t, cache, []string{"k2"}, 1)
	if _, err := cache.BeginBatch([]string{"k3"}, 1); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("BeginBatch past the batch budget = %v, want ErrBatchLimit", err)
	}
	if err := cache.AbortBatch(first.ID); err != nil {
		t.Fatalf("AbortBatch(%d): %v", first.ID, err)
	}
	mustBegin(t, cache, []string{"k3"}, 1)
	if got := cache.BatchCount(); got != 2 {
		t.Fatalf("BatchCount() = %d, want 2", got)
	}
	if got := cache.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCache(t *testing.T) {
	source := newCache(t)
	mustWarm(t, source, []string{"k1", "k2"}, 1)
	if _, err := source.AdvanceSource(2); err != nil {
		t.Fatalf("AdvanceSource(2): %v", err)
	}
	mustWarm(t, source, []string{"k3", "k4"}, 2)
	mustBegin(t, source, []string{"k5", "k6"}, 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewWarmupGenerationCache(impl.Config{
		MaxEntries:   64,
		MaxBatchKeys: 8,
		MaxBatches:   6,
		MaxScan:      48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Revision(); got != 3 {
		t.Fatalf("Revision() after restore = %d, want 3", got)
	}
	if got := fresh.Source(); got != 2 {
		t.Fatalf("Source() after restore = %d, want 2", got)
	}
	if got := fresh.Len(); got != 4 {
		t.Fatalf("Len() after restore = %d, want 4", got)
	}
	if got, ok := fresh.EntryGeneration("k1"); !ok || got != 1 {
		t.Fatalf("EntryGeneration(k1) after restore = %d/%v, want the first generation", got, ok)
	}
	if got, ok := fresh.EntryGeneration("k3"); !ok || got != 2 {
		t.Fatalf("EntryGeneration(k3) after restore = %d/%v, want the second generation", got, ok)
	}
	if got := fresh.BatchCount(); got != 1 {
		t.Fatalf("BatchCount() after restore = %d, want 1", got)
	}
	plan, ok := fresh.Batch(3)
	if !ok || plan.Generation != 2 || plan.Revision != 3 || !slices.Equal(plan.Keys, []string{"k5", "k6"}) {
		t.Fatalf("Batch(3) after restore = %+v/%v, want the open batch", plan, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Entries: 4, Over: 0, OpenBatches: 1, Generation: 2, Revision: 3}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	receipt, err := fresh.CommitBatch(plan.ID, 2)
	if err != nil {
		t.Fatalf("CommitBatch(%d, 2) after restore: %v", plan.ID, err)
	}
	checkScanned(t, receipt.Scanned, testConfig().MaxScan)
	receipt.Scanned = 0
	if receipt != (impl.WarmReceipt{Batch: 3, Keys: 2, Generation: 2, Total: 6, Over: 0, Revision: 4}) {
		t.Fatalf("CommitBatch after restore = %+v, want six entries at revision 4", receipt)
	}
	if got, ok := fresh.Get("k5", 2); !ok || got.Generation != 2 {
		t.Fatalf("Get(k5, 2) after restore = %+v/%v, want the committed key", got, ok)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	cache := newCache(t)
	mustWarm(t, cache, []string{"k1"}, 1)
	data, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-warmup-snapshot"), data[:len(data)/2]} {
		if err := cache.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := cache.Revision(); got != 1 {
			t.Fatalf("Revision() after rejected payload %d = %d, want 1", i, got)
		}
		if got, ok := cache.Get("k1", 1); !ok || got.Generation != 1 {
			t.Fatalf("Get(k1, 1) after rejected payload %d = %+v/%v, want it unchanged", i, got, ok)
		}
	}
	if got := cache.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWarmupsOnDistinctKeys(t *testing.T) {
	cache := newCache(t)
	const keys = 20
	var wg sync.WaitGroup
	failures := make(chan error, keys)
	for i := 0; i < keys; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := cache.Warm([]string{fmt.Sprintf("k%02d", id)}, 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Warm: %v", err)
	}
	if got := cache.Len(); got != keys {
		t.Fatalf("Len() = %d, want %d", got, keys)
	}
	if got := cache.Stats().Warmed; got != keys {
		t.Fatalf("Stats().Warmed = %d, want %d", got, keys)
	}
	if got := cache.Revision(); got != keys {
		t.Fatalf("Revision() = %d, want %d", got, keys)
	}
	for i := 0; i < keys; i++ {
		key := fmt.Sprintf("k%02d", i)
		if got, ok := cache.Get(key, 1); !ok || got.Generation != 1 {
			t.Fatalf("Get(%s, 1) = %+v/%v, want a hit at generation 1", key, got, ok)
		}
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
