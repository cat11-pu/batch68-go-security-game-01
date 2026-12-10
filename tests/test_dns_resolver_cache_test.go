package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-dns-resolver-cache"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxEntries:  100,
		MaxTTLTicks: 10,
		ExpireBatch: 3,
		MaxScan:     32,
	}
}

func newCache(t *testing.T) *impl.DNSResolverCache {
	t.Helper()
	return impl.NewDNSResolverCache(testConfig())
}

func mustResolve(t *testing.T, cache *impl.DNSResolverCache, name, address string) impl.ResolveReceipt {
	t.Helper()
	receipt, err := cache.Resolve(impl.RecordSpec{Name: name, Address: address})
	if err != nil {
		t.Fatalf("Resolve(%s): %v", name, err)
	}
	checkScanned(t, receipt.Scanned, cache.Config().MaxScan)
	return receipt
}

func mustLookup(t *testing.T, cache *impl.DNSResolverCache, name string, generation uint64) impl.LookupView {
	t.Helper()
	view, err := cache.Lookup(name, generation)
	if err != nil {
		t.Fatalf("Lookup(%s, %d): %v", name, generation, err)
	}
	return view
}

func mustAdvance(t *testing.T, cache *impl.DNSResolverCache, ticks uint64) {
	t.Helper()
	if err := cache.Advance(ticks); err != nil {
		t.Fatalf("Advance(%d): %v", ticks, err)
	}
}

func mustExpire(t *testing.T, cache *impl.DNSResolverCache) impl.ExpireReport {
	t.Helper()
	report, err := cache.Expire()
	if err != nil {
		t.Fatalf("Expire: %v", err)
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

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewCacheReportsEmptyState(t *testing.T) {
	cache := impl.NewDNSResolverCache(testConfig())
	if got := cache.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := cache.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0", got)
	}
	if got := cache.EntryCount(); got != 0 {
		t.Fatalf("EntryCount() = %d, want 0", got)
	}
	if got := cache.Records(); len(got) != 0 {
		t.Fatalf("Records() = %+v, want none", got)
	}
	if got := cache.Domains(); len(got) != 0 {
		t.Fatalf("Domains() = %v, want none", got)
	}
	if view, ok := cache.Record("example.test"); ok || view.Name != "" {
		t.Fatalf("Record(example.test) = %+v/%v, want an unknown name", view, ok)
	}
	if got, ok := cache.Hits("example.test"); ok || got != 0 {
		t.Fatalf("Hits(example.test) = %d/%v, want an unknown name", got, ok)
	}
	if got := cache.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := cache.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := cache.LastResolve(); got != (impl.ResolveReceipt{}) {
		t.Fatalf("LastResolve() = %+v, want zero", got)
	}
	if got := cache.LastLookup(); got != (impl.LookupView{}) {
		t.Fatalf("LastLookup() = %+v, want zero", got)
	}
	if got := cache.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate() on an empty cache: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	cache := newCache(t)
	mustResolve(t, cache, "a.test", "10.0.0.1")
	mustResolve(t, cache, "b.test", "10.0.0.2")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxEntries = 0 },
		func(c *impl.Config) { c.MaxTTLTicks = 0 },
		func(c *impl.Config) { c.ExpireBatch = 0 },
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
	if got := cache.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 2", got)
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
		MaxEntries:  200,
		MaxTTLTicks: 20,
		ExpireBatch: 5,
		MaxScan:     48,
	}
	if err := cache.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := cache.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 60; i++ {
		mustResolve(t, cache, fmt.Sprintf("n%02d.test", i), fmt.Sprintf("10.0.1.%d", i))
	}
	if got := cache.EntryCount(); got != 60 {
		t.Fatalf("EntryCount() = %d, want 60", got)
	}
	if got := cache.Generation(); got != 60 {
		t.Fatalf("Generation() = %d, want 60", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResolveAndLookup(t *testing.T) {
	cache := newCache(t)
	first := mustResolve(t, cache, "a.test", "10.0.0.1")
	first.Scanned = 0
	if first != (impl.ResolveReceipt{Name: "a.test", Address: "10.0.0.1", RecordGeneration: 1, Entries: 1, Revision: 1}) {
		t.Fatalf("Resolve(a.test) = %+v, want the first record", first)
	}
	second := mustResolve(t, cache, "b.test", "10.0.0.2")
	second.Scanned = 0
	if second != (impl.ResolveReceipt{Name: "b.test", Address: "10.0.0.2", RecordGeneration: 2, Entries: 2, Revision: 2}) {
		t.Fatalf("Resolve(b.test) = %+v, want the second record", second)
	}
	view := mustLookup(t, cache, "a.test", 1)
	if view != (impl.LookupView{Name: "a.test", Address: "10.0.0.1", RecordGeneration: 1, Hits: 1, Found: true}) {
		t.Fatalf("Lookup(a.test, 1) = %+v, want the cached address", view)
	}
	if got := cache.LastLookup(); got != view {
		t.Fatalf("LastLookup() = %+v, want %+v", got, view)
	}
	if record, ok := cache.Record("a.test"); !ok || record != (impl.RecordView{
		Name: "a.test", Address: "10.0.0.1", RecordGeneration: 1, Hits: 1, ExpiresAt: 10, Revision: 1,
	}) {
		t.Fatalf("Record(a.test) = %+v/%v, want one hit and the first expiry", record, ok)
	}
	if got, ok := cache.Hits("a.test"); !ok || got != 1 {
		t.Fatalf("Hits(a.test) = %d/%v, want 1", got, ok)
	}
	if got := cache.Records(); len(got) != 2 || got[0].Name != "a.test" || got[1].Name != "b.test" {
		t.Fatalf("Records() = %+v, want both records in name order", got)
	}
	wantNames(t, "Domains()", cache.Domains(), []string{"a.test", "b.test"})
	if got := cache.Summary(); got != (impl.Summary{Entries: 2, Domains: 2, Clock: 0, RecordGeneration: 2, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two cached records", got)
	}
	stats := cache.Stats()
	if stats.Resolves != 2 || stats.Lookups != 1 || stats.Hits != 1 || stats.Entries != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two resolutions and one hit", stats)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResolveReplacesRecord(t *testing.T) {
	cache := newCache(t)
	mustResolve(t, cache, "a.test", "10.0.0.1")
	replaced := mustResolve(t, cache, "a.test", "10.0.0.9")
	replaced.Scanned = 0
	if replaced != (impl.ResolveReceipt{Name: "a.test", Address: "10.0.0.9", RecordGeneration: 2, Entries: 1, Revision: 2}) {
		t.Fatalf("Resolve(a.test) again = %+v, want the record replaced", replaced)
	}
	if got := cache.EntryCount(); got != 1 {
		t.Fatalf("EntryCount() = %d, want 1", got)
	}
	view := mustLookup(t, cache, "a.test", 2)
	if view.Address != "10.0.0.9" || view.Hits != 1 {
		t.Fatalf("Lookup(a.test, 2) = %+v, want the new address and one hit", view)
	}
	if got, ok := cache.Hits("a.test"); !ok || got != 1 {
		t.Fatalf("Hits(a.test) = %d/%v, want the hit counter reset by the replacement", got, ok)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceAndExpireDropRecords(t *testing.T) {
	cache := newCache(t)
	mustResolve(t, cache, "a.test", "10.0.0.1")
	mustResolve(t, cache, "b.test", "10.0.0.2")
	mustAdvance(t, cache, 10)
	if got := cache.Clock(); got != 10 {
		t.Fatalf("Clock() = %d, want 10", got)
	}
	if _, err := cache.Lookup("a.test", 1); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("Lookup of an expired record = %v, want ErrExpired", err)
	}
	report := mustExpire(t, cache)
	report.Scanned = 0
	if report != (impl.ExpireReport{Expired: 2, Remaining: 0, Revision: 4}) {
		t.Fatalf("Expire() = %+v, want both records dropped", report)
	}
	if got := cache.EntryCount(); got != 0 {
		t.Fatalf("EntryCount() = %d, want 0", got)
	}
	if got := cache.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want two resolutions and two drops", got)
	}
	if got := cache.Stats().Expired; got != 2 {
		t.Fatalf("Stats().Expired = %d, want 2", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPurgeDropsRecord(t *testing.T) {
	cache := newCache(t)
	mustResolve(t, cache, "a.test", "10.0.0.1")
	mustResolve(t, cache, "b.test", "10.0.0.2")
	if err := cache.Purge("a.test"); err != nil {
		t.Fatalf("Purge(a.test): %v", err)
	}
	if got := cache.EntryCount(); got != 1 {
		t.Fatalf("EntryCount() = %d, want 1", got)
	}
	if _, err := cache.Lookup("a.test", 1); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Lookup of a purged record = %v, want ErrNotFound", err)
	}
	if _, ok := cache.Record("a.test"); ok {
		t.Fatal("Record(a.test) reported a purged record")
	}
	if err := cache.Purge("ghost.test"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Purge of an unknown name = %v, want ErrNotFound", err)
	}
	wantNames(t, "Domains()", cache.Domains(), []string{"b.test"})
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownNames(t *testing.T) {
	cache := newCache(t)
	if _, err := cache.Resolve(impl.RecordSpec{Name: "", Address: "10.0.0.1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Resolve with an empty name = %v, want ErrArgument", err)
	}
	if _, err := cache.Resolve(impl.RecordSpec{Name: "a.test", Address: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Resolve with an empty address = %v, want ErrArgument", err)
	}
	if _, err := cache.Lookup("", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Lookup with an empty name = %v, want ErrArgument", err)
	}
	if _, err := cache.Lookup("ghost.test", 0); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Lookup of an unknown name = %v, want ErrNotFound", err)
	}
	if err := cache.Purge("ghost.test"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Purge of an unknown name = %v, want ErrNotFound", err)
	}
	if got := cache.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := cache.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejections to leave it at 0", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectLookupAfterExpiry(t *testing.T) {
	cache := newCache(t)
	mustResolve(t, cache, "a.test", "10.0.0.1")
	mustAdvance(t, cache, 10)
	if _, err := cache.Lookup("a.test", 1); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("Lookup of an expired record = %v, want ErrExpired", err)
	}
	if got := cache.EntryCount(); got != 1 {
		t.Fatalf("EntryCount() = %d, want the expired record to stay until the expiry pass", got)
	}
	if record, ok := cache.Record("a.test"); !ok || record.ExpiresAt != 10 {
		t.Fatalf("Record(a.test) = %+v/%v, want the unchanged expiry tick", record, ok)
	}
	if err := cache.Advance(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance(0) = %v, want ErrArgument", err)
	}
	report := mustExpire(t, cache)
	if report.Expired != 1 || report.Remaining != 0 {
		t.Fatalf("Expire() = %+v, want the expired record dropped", report)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectZeroAdvanceAndUnknownPurge(t *testing.T) {
	cache := newCache(t)
	if err := cache.Advance(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance(0) = %v, want ErrArgument", err)
	}
	if err := cache.Purge("ghost.test"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Purge of an unknown name = %v, want ErrNotFound", err)
	}
	if _, err := cache.Lookup("ghost.test", 1); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Lookup of an unknown name = %v, want ErrNotFound", err)
	}
	if got := cache.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := cache.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want the rejected advance to leave it at 0", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEntryBudgetRejectsNewNames(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 3
	cache := impl.NewDNSResolverCache(cfg)
	mustResolve(t, cache, "a.test", "10.0.0.1")
	mustResolve(t, cache, "b.test", "10.0.0.2")
	mustResolve(t, cache, "c.test", "10.0.0.3")
	if _, err := cache.Resolve(impl.RecordSpec{Name: "d.test", Address: "10.0.0.4"}); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("Resolve past the entry budget = %v, want ErrEntryLimit", err)
	}
	if got := cache.EntryCount(); got != 3 {
		t.Fatalf("EntryCount() = %d, want 3", got)
	}
	if _, err := cache.Resolve(impl.RecordSpec{Name: "a.test", Address: "10.0.0.9"}); err != nil {
		t.Fatalf("Resolve of a held name at the budget: %v", err)
	}
	if got := cache.EntryCount(); got != 3 {
		t.Fatalf("EntryCount() = %d, want the replacement to keep 3", got)
	}
	if got := cache.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireRespectsBatch(t *testing.T) {
	cfg := testConfig()
	cfg.ExpireBatch = 2
	cache := impl.NewDNSResolverCache(cfg)
	for i := 1; i <= 5; i++ {
		mustResolve(t, cache, fmt.Sprintf("n%d.test", i), fmt.Sprintf("10.0.0.%d", i))
	}
	mustAdvance(t, cache, 10)
	first := mustExpire(t, cache)
	if first.Expired != 2 || first.Remaining != 3 {
		t.Fatalf("Expire() = %+v, want two dropped and three remaining", first)
	}
	second := mustExpire(t, cache)
	if second.Expired != 2 || second.Remaining != 1 {
		t.Fatalf("second Expire() = %+v, want another two dropped", second)
	}
	third := mustExpire(t, cache)
	if third.Expired != 1 || third.Remaining != 0 {
		t.Fatalf("third Expire() = %+v, want the last record dropped", third)
	}
	if got := cache.EntryCount(); got != 0 {
		t.Fatalf("EntryCount() = %d, want 0", got)
	}
	if got := cache.Stats().Expired; got != 5 {
		t.Fatalf("Stats().Expired = %d, want 5", got)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireKeepsFreshRecords(t *testing.T) {
	cache := newCache(t)
	mustResolve(t, cache, "a.test", "10.0.0.1")
	mustResolve(t, cache, "b.test", "10.0.0.2")
	mustResolve(t, cache, "c.test", "10.0.0.3")
	mustAdvance(t, cache, 5)
	fresh := mustResolve(t, cache, "d.test", "10.0.0.4")
	mustAdvance(t, cache, 5)
	report := mustExpire(t, cache)
	if report.Expired != 3 || report.Remaining != 1 {
		t.Fatalf("Expire() = %+v, want the three old records dropped", report)
	}
	view := mustLookup(t, cache, "d.test", fresh.RecordGeneration)
	if view.Address != "10.0.0.4" {
		t.Fatalf("Lookup(d.test) = %+v, want the fresh record", view)
	}
	if _, err := cache.Lookup("a.test", 1); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Lookup of a dropped record = %v, want ErrNotFound", err)
	}
	again := mustExpire(t, cache)
	if again.Expired != 0 || again.Remaining != 1 {
		t.Fatalf("second Expire() = %+v, want the fresh record kept", again)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCache(t *testing.T) {
	source := newCache(t)
	mustResolve(t, source, "a.test", "10.0.0.1")
	mustResolve(t, source, "b.test", "10.0.0.2")
	mustResolve(t, source, "c.test", "10.0.0.3")
	mustLookup(t, source, "a.test", 1)
	mustAdvance(t, source, 4)
	mustResolve(t, source, "d.test", "10.0.0.4")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDNSResolverCache(impl.Config{
		MaxEntries:  200,
		MaxTTLTicks: 20,
		ExpireBatch: 5,
		MaxScan:     48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.EntryCount(); got != 4 {
		t.Fatalf("EntryCount() after restore = %d, want 4", got)
	}
	wantNames(t, "Domains() after restore", fresh.Domains(), []string{"a.test", "b.test", "c.test", "d.test"})
	if got := fresh.Clock(); got != 4 {
		t.Fatalf("Clock() after restore = %d, want 4", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if err := fresh.Purge("b.test"); err != nil {
		t.Fatalf("Purge(b.test) after restore: %v", err)
	}
	added := mustResolve(t, fresh, "e.test", "10.0.0.5")
	added.Scanned = 0
	if added != (impl.ResolveReceipt{Name: "e.test", Address: "10.0.0.5", RecordGeneration: 6, Entries: 4, Revision: 7}) {
		t.Fatalf("Resolve(e.test) after restore = %+v, want the sixth record generation", added)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	before := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-resolver-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if got := fresh.EntryCount(); got != 4 {
			t.Fatalf("EntryCount() after rejected payload %d = %d, want 4", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelResolvesOnDistinctNames(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 100
	cache := impl.NewDNSResolverCache(cfg)
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			name := fmt.Sprintf("n%02d.test", id)
			if _, err := cache.Resolve(impl.RecordSpec{Name: name, Address: fmt.Sprintf("10.0.2.%d", id)}); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Resolve: %v", err)
	}
	if got := cache.EntryCount(); got != workers {
		t.Fatalf("EntryCount() = %d, want %d", got, workers)
	}
	if got := cache.Stats().Resolves; got != workers {
		t.Fatalf("Stats().Resolves = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		name := fmt.Sprintf("n%02d.test", i)
		record, ok := cache.Record(name)
		if !ok {
			t.Fatalf("Record(%s) missed an accepted resolution", name)
		}
		if record.Address != fmt.Sprintf("10.0.2.%d", i) {
			t.Fatalf("Record(%s) = %+v, want the resolved address", name, record)
		}
	}
	if got := cache.Domains(); len(got) != workers {
		t.Fatalf("Domains() has %d entries, want %d", len(got), workers)
	}
	if err := cache.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
