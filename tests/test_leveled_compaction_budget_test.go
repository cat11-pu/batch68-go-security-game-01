package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-leveled-compaction-budget"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxKeys:           100,
		LevelFanout:       60,
		MaxLevels:         4,
		MaxCompactionKeys: 30,
		MaxScan:           32,
	}
}

func newStore(t *testing.T) *impl.LeveledCompactionBudget {
	t.Helper()
	return impl.NewLeveledCompactionBudget(testConfig())
}

func mustPut(t *testing.T, store *impl.LeveledCompactionBudget, key string, value uint64) impl.PutReceipt {
	t.Helper()
	receipt, err := store.Put(key, value)
	if err != nil {
		t.Fatalf("Put(%s): %v", key, err)
	}
	checkScanned(t, receipt.Scanned, store.Config().MaxScan)
	return receipt
}

func fillKeys(t *testing.T, store *impl.LeveledCompactionBudget, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		mustPut(t, store, fmt.Sprintf("k%03d", i), uint64(i+1))
	}
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("decision inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func sortedCopy(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func wantKeys(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(sortedCopy(got), sortedCopy(want)) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewStoreReportsEmptyLevels(t *testing.T) {
	store := impl.NewLeveledCompactionBudget(testConfig())
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := store.LevelCount(); got != 4 {
		t.Fatalf("LevelCount() = %d, want 4", got)
	}
	if got := store.Keys(); got != 0 {
		t.Fatalf("Keys() = %d, want 0", got)
	}
	if got := store.KeysAtLevel(1); len(got) != 0 {
		t.Fatalf("KeysAtLevel(1) = %v, want none", got)
	}
	span, ok := store.LevelSpan(1)
	if !ok || span.Level != 1 || span.Keys != 0 || span.Low != "" || span.High != "" {
		t.Fatalf("LevelSpan(1) = %+v/%v, want an empty first level", span, ok)
	}
	if _, ok := store.LevelSpan(9); ok {
		t.Fatalf("LevelSpan(9) reported a level that does not exist")
	}
	if got := store.Levels(); len(got) != 4 {
		t.Fatalf("Levels() = %v, want four levels", got)
	}
	if got := store.Pending(); len(got) != 0 {
		t.Fatalf("Pending() = %v, want none", got)
	}
	if store.NeedsCompaction(1) {
		t.Fatalf("NeedsCompaction(1) = true on an empty store")
	}
	if view, ok := store.Get("k001"); ok || view.Found {
		t.Fatalf("Get(k001) = %+v/%v, want a miss", view, ok)
	}
	if got := store.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := store.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := store.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := store.LastPut(); got != (impl.PutReceipt{}) {
		t.Fatalf("LastPut() = %+v, want zero", got)
	}
	if got := store.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate() on an empty store: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	store := newStore(t)
	mustPut(t, store, "k001", 1)
	mustPut(t, store, "k002", 2)
	mustPut(t, store, "k003", 3)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxKeys = 0 },
		func(c *impl.Config) { c.LevelFanout = -1 },
		func(c *impl.Config) { c.MaxLevels = 0 },
		func(c *impl.Config) { c.MaxCompactionKeys = 0 },
		func(c *impl.Config) { c.MaxScan = -2 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := store.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := store.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 3", got)
	}
	if got := store.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	store := newStore(t)
	wide := impl.Config{
		MaxKeys:           80,
		LevelFanout:       70,
		MaxLevels:         4,
		MaxCompactionKeys: 40,
		MaxScan:           48,
	}
	if err := store.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := store.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if store.NeedsCompaction(1) {
		t.Fatalf("NeedsCompaction(1) = true below the new ratio")
	}
	fillKeys(t, store, 50)
	if got := store.Keys(); got != 50 {
		t.Fatalf("Keys() = %d, want 50", got)
	}
	if got := store.Generation(); got != 50 {
		t.Fatalf("Generation() = %d, want 50", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPutGetOverwriteAndDelete(t *testing.T) {
	store := newStore(t)
	first := mustPut(t, store, "k001", 1)
	if first.Key != "k001" || first.Level != 1 || first.Keys != 1 || first.Revision != 1 {
		t.Fatalf("Put(k001) = %+v, want the first key at the top level", first)
	}
	second := mustPut(t, store, "k002", 2)
	if second.Keys != 2 || second.Revision != 2 {
		t.Fatalf("Put(k002) = %+v, want two keys at revision 2", second)
	}
	over := mustPut(t, store, "k001", 9)
	if over.Level != 1 || over.Keys != 2 || over.Revision != 3 {
		t.Fatalf("overwriting Put(k001) = %+v, want the key to stay put", over)
	}
	view, ok := store.Get("k001")
	if !ok || view != (impl.GetView{Key: "k001", Value: 9, Level: 1, Found: true}) {
		t.Fatalf("Get(k001) = %+v/%v, want the overwritten value", view, ok)
	}
	if _, ok := store.Get("k003"); ok {
		t.Fatalf("Get(k003) reported a key that was never stored")
	}
	if err := store.Delete("k002"); err != nil {
		t.Fatalf("Delete(k002): %v", err)
	}
	if _, ok := store.Get("k002"); ok {
		t.Fatalf("Get(k002) after Delete reported the key")
	}
	if err := store.Delete("k002"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("repeated Delete(k002) = %v, want ErrNotFound", err)
	}
	if got := store.Keys(); got != 1 {
		t.Fatalf("Keys() = %d, want 1", got)
	}
	stats := store.Stats()
	if stats.Puts != 3 || stats.Gets != 2 || stats.Deletes != 2 || stats.Rejected != 1 || stats.Keys != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want three puts, two gets, two deletes and one rejection", stats)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLevelSpansTrackStoredKeys(t *testing.T) {
	store := newStore(t)
	mustPut(t, store, "k002", 2)
	mustPut(t, store, "k001", 1)
	mustPut(t, store, "k003", 3)
	span, ok := store.LevelSpan(1)
	if !ok || span.Level != 1 || span.Keys != 3 || span.Low != "k001" || span.High != "k003" {
		t.Fatalf("LevelSpan(1) = %+v/%v, want three keys from k001 to k003", span, ok)
	}
	second, ok := store.LevelSpan(2)
	if !ok || second.Keys != 0 {
		t.Fatalf("LevelSpan(2) = %+v/%v, want an empty level", second, ok)
	}
	if _, ok := store.LevelSpan(7); ok {
		t.Fatalf("LevelSpan(7) reported a level that does not exist")
	}
	if got := store.LevelCount(); got != 4 {
		t.Fatalf("LevelCount() = %d, want 4", got)
	}
	if got := store.Levels(); len(got) != 4 {
		t.Fatalf("Levels() = %+v, want four levels", got)
	}
	wantKeys(t, "KeysAtLevel(1)", store.KeysAtLevel(1), []string{"k001", "k002", "k003"})
	if got := store.KeysAtLevel(2); len(got) != 0 {
		t.Fatalf("KeysAtLevel(2) = %v, want none", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactionSinksBudgetedKeys(t *testing.T) {
	store := newStore(t)
	fillKeys(t, store, 100)
	if got := store.Pending(); !slices.Equal(got, []int32{1}) {
		t.Fatalf("Pending() = %v, want the top level", got)
	}
	if !store.NeedsCompaction(1) || store.NeedsCompaction(2) {
		t.Fatalf("NeedsCompaction = %v/%v, want only the top level over its ratio", store.NeedsCompaction(1), store.NeedsCompaction(2))
	}
	plan, err := store.BeginCompaction(1, store.Generation())
	if err != nil {
		t.Fatalf("BeginCompaction(1): %v", err)
	}
	if plan.FromLevel != 1 || plan.ToLevel != 2 || plan.Keys != 30 || plan.ID == 0 {
		t.Fatalf("BeginCompaction(1) = %+v, want a thirty-key round into level 2", plan)
	}
	if got := store.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	report, err := store.CommitCompaction(plan.ID, store.Generation())
	if err != nil {
		t.Fatalf("CommitCompaction(%d): %v", plan.ID, err)
	}
	if report.FromLevel != 1 || report.ToLevel != 2 || report.Moved != 30 || report.Revision != 101 {
		t.Fatalf("CommitCompaction = %+v, want thirty keys sunk at revision 101", report)
	}
	second, ok := store.LevelSpan(2)
	if !ok || second.Keys != 30 {
		t.Fatalf("LevelSpan(2) = %+v/%v, want thirty keys", second, ok)
	}
	if got := store.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after Commit = %d, want 0", got)
	}
	if got := store.Stats().Compactions; got != 1 {
		t.Fatalf("Stats().Compactions = %d, want 1", got)
	}
	if got := store.Pending(); !slices.Equal(got, []int32{1}) {
		t.Fatalf("Pending() after one round = %v, want the top level still over its ratio", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactionPlanIsTwoPhase(t *testing.T) {
	store := newStore(t)
	fillKeys(t, store, 100)
	generation := store.Generation()
	plan, err := store.BeginCompaction(1, generation)
	if err != nil {
		t.Fatalf("BeginCompaction(1): %v", err)
	}
	if got := store.Generation(); got != generation {
		t.Fatalf("Generation() after Begin = %d, want %d", got, generation)
	}
	mustPut(t, store, "k200", 7)
	if _, err := store.CommitCompaction(plan.ID, store.Generation()); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitCompaction after a write = %v, want ErrStaleGeneration", err)
	}
	if got := store.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() after a rejected commit = %d, want the plan to stay open", got)
	}
	if err := store.AbortCompaction(plan.ID); err != nil {
		t.Fatalf("AbortCompaction(%d): %v", plan.ID, err)
	}
	if got := store.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after Abort = %d, want 0", got)
	}
	if _, err := store.BeginCompaction(1, generation); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("BeginCompaction with an old generation = %v, want ErrStaleGeneration", err)
	}
	fresh, err := store.BeginCompaction(1, store.Generation())
	if err != nil {
		t.Fatalf("BeginCompaction(1) on the current generation: %v", err)
	}
	report, err := store.CommitCompaction(fresh.ID, store.Generation())
	if err != nil {
		t.Fatalf("CommitCompaction(%d): %v", fresh.ID, err)
	}
	if report.Moved != 30 {
		t.Fatalf("CommitCompaction moved %d keys, want 30", report.Moved)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactOneShotMatchesPlan(t *testing.T) {
	store := newStore(t)
	fillKeys(t, store, 100)
	generation := store.Generation()
	report, err := store.Compact(1, generation)
	if err != nil {
		t.Fatalf("Compact(1): %v", err)
	}
	if report.FromLevel != 1 || report.ToLevel != 2 || report.Moved != 30 || report.Revision != generation+1 {
		t.Fatalf("Compact(1) = %+v, want the same round as a two-phase plan", report)
	}
	if !slices.Equal(store.Pending(), []int32{1}) {
		t.Fatalf("Pending() = %v, want the top level still over its ratio", store.Pending())
	}
	if _, err := store.Compact(2, store.Generation()); !errors.Is(err, impl.ErrNoCompaction) {
		t.Fatalf("Compact(2) below its ratio = %v, want ErrNoCompaction", err)
	}
	if _, err := store.Compact(1, generation); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Compact with an old generation = %v, want ErrStaleGeneration", err)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndMissingKeys(t *testing.T) {
	store := newStore(t)
	if _, err := store.Put("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Put with an empty key = %v, want ErrArgument", err)
	}
	if err := store.Delete(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Delete with an empty key = %v, want ErrArgument", err)
	}
	if err := store.Delete("k404"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Delete of a missing key = %v, want ErrNotFound", err)
	}
	if _, ok := store.Get(""); ok {
		t.Fatalf("Get with an empty key reported a hit")
	}
	if got := store.Keys(); got != 0 {
		t.Fatalf("Keys() after rejected writes = %d, want 0", got)
	}
	if got := store.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadCompactionLevels(t *testing.T) {
	store := newStore(t)
	fillKeys(t, store, 100)
	generation := store.Generation()
	for _, level := range []int32{0, 5, 4} {
		if _, err := store.BeginCompaction(level, generation); !errors.Is(err, impl.ErrLevel) {
			t.Fatalf("BeginCompaction(%d) = %v, want ErrLevel", level, err)
		}
	}
	if _, err := store.BeginCompaction(2, generation); !errors.Is(err, impl.ErrNoCompaction) {
		t.Fatalf("BeginCompaction(2) without excess = %v, want ErrNoCompaction", err)
	}
	if got := store.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after rejected plans = %d, want 0", got)
	}
	if got := store.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStaleAndUnknownPlan(t *testing.T) {
	store := newStore(t)
	fillKeys(t, store, 100)
	generation := store.Generation()
	plan, err := store.BeginCompaction(1, generation)
	if err != nil {
		t.Fatalf("BeginCompaction(1): %v", err)
	}
	if _, err := store.CommitCompaction(99, generation); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("CommitCompaction(99) = %v, want ErrNoPlan", err)
	}
	if _, err := store.CommitCompaction(plan.ID, generation+5); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitCompaction with a foreign generation = %v, want ErrStaleGeneration", err)
	}
	if err := store.AbortCompaction(99); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("AbortCompaction(99) = %v, want ErrNoPlan", err)
	}
	if got := store.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want the rejected calls to leave one plan open", got)
	}
	if got := store.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestKeyQuotaRejectsExtraPuts(t *testing.T) {
	cfg := testConfig()
	cfg.MaxKeys = 20
	store := impl.NewLeveledCompactionBudget(cfg)
	fillKeys(t, store, 20)
	if got := store.Keys(); got != 20 {
		t.Fatalf("Keys() = %d, want 20", got)
	}
	if _, err := store.Put("k020", 21); !errors.Is(err, impl.ErrFull) {
		t.Fatalf("Put past the key budget = %v, want ErrFull", err)
	}
	if got := store.Keys(); got != 20 {
		t.Fatalf("Keys() after a rejected put = %d, want 20", got)
	}
	if got := store.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := store.Delete("k000"); err != nil {
		t.Fatalf("Delete(k000): %v", err)
	}
	mustPut(t, store, "k020", 21)
	if got := store.Keys(); got != 20 {
		t.Fatalf("Keys() after a delete and a put = %d, want 20", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactionBudgetPerRound(t *testing.T) {
	small := impl.NewLeveledCompactionBudget(impl.Config{
		MaxKeys:           100,
		LevelFanout:       60,
		MaxLevels:         4,
		MaxCompactionKeys: 8,
		MaxScan:           32,
	})
	fillKeys(t, small, 100)
	plan, err := small.BeginCompaction(1, small.Generation())
	if err != nil {
		t.Fatalf("BeginCompaction(1): %v", err)
	}
	if plan.Keys != 8 {
		t.Fatalf("plan.Keys = %d, want the per-round budget of 8", plan.Keys)
	}
	report, err := small.CommitCompaction(plan.ID, small.Generation())
	if err != nil {
		t.Fatalf("CommitCompaction: %v", err)
	}
	if report.Moved != 8 {
		t.Fatalf("report.Moved = %d, want 8", report.Moved)
	}
	if span, ok := small.LevelSpan(2); !ok || span.Keys != 8 {
		t.Fatalf("LevelSpan(2) = %+v/%v, want eight keys", span, ok)
	}
	if got := small.Stats().Scanned; got < 1 || got > small.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, small.Config().MaxScan)
	}
	wide := newStore(t)
	fillKeys(t, wide, 100)
	widePlan, err := wide.BeginCompaction(1, wide.Generation())
	if err != nil {
		t.Fatalf("BeginCompaction(1) with the default budget: %v", err)
	}
	if widePlan.Keys != 30 {
		t.Fatalf("plan.Keys = %d, want the default budget of 30", widePlan.Keys)
	}
	if err := small.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsStore(t *testing.T) {
	source := newStore(t)
	fillKeys(t, source, 100)
	if _, err := source.Compact(1, source.Generation()); err != nil {
		t.Fatalf("Compact(1): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLeveledCompactionBudget(impl.Config{
		MaxKeys:           200,
		LevelFanout:       90,
		MaxLevels:         5,
		MaxCompactionKeys: 50,
		MaxScan:           40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	span, ok := fresh.LevelSpan(2)
	if !ok || span.Keys != 30 {
		t.Fatalf("LevelSpan(2) after restore = %+v/%v, want thirty keys", span, ok)
	}
	if got := fresh.Pending(); !slices.Equal(got, []int32{1}) {
		t.Fatalf("Pending() after restore = %v, want the top level", got)
	}
	summary := fresh.Summary()
	if summary.Levels != 2 || summary.Pending != 1 || summary.Plans != 0 {
		t.Fatalf("Summary() after restore = %+v, want two used levels and one pending level", summary)
	}
	before := fresh.Generation()
	mustPut(t, fresh, "k500", 5)
	if view, ok := fresh.Get("k500"); !ok || view.Value != 5 {
		t.Fatalf("Get(k500) after restore = %+v/%v, want the new key", view, ok)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-store-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before+1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before+1)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPutsOnDistinctKeys(t *testing.T) {
	store := newStore(t)
	const workers = 50
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := store.Put(fmt.Sprintf("p%02d", id), uint64(id)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Put: %v", err)
	}
	if got := store.Keys(); got != workers {
		t.Fatalf("Keys() = %d, want %d", got, workers)
	}
	if got := store.Stats().Puts; got != workers {
		t.Fatalf("Stats().Puts = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("p%02d", i)
		if view, ok := store.Get(key); !ok || view.Value != uint64(i) {
			t.Fatalf("Get(%s) = %+v/%v, want the concurrently stored value", key, view, ok)
		}
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
