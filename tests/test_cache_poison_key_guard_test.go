package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-vuln-02"
)

func keyConfig() impl.CacheConfig {
	return impl.CacheConfig{
		QueryWhitelist: []string{"id", "lang"},
		VariantHeaders: []string{"accept-language"},
		UnkeyedHeaders: []string{"x-trace"},
		MaxQueryParams: 4,
		MaxEntries:     4,
		MaxBodyBytes:   64,
	}
}

func newKeyGuard() *impl.CachePoisonKeyGuard {
	return impl.NewCachePoisonKeyGuard(keyConfig())
}

func keyRequest(path, query string) impl.CacheRequest {
	return impl.CacheRequest{
		Scheme:  "https",
		Host:    "app.example",
		Path:    path,
		Query:   query,
		Headers: map[string]string{"Accept-Language": "en", "X-Trace": "trace-a"},
	}
}

func TestConfigDefaultsAndCopy(t *testing.T) {
	g := impl.NewCachePoisonKeyGuard(impl.CacheConfig{})
	cfg := g.Config()
	if cfg.MaxQueryParams != 16 || cfg.MaxEntries != 32 || cfg.MaxBodyBytes != 1048576 {
		t.Fatalf("defaults = %d/%d/%d, want 16/32/1048576", cfg.MaxQueryParams, cfg.MaxEntries, cfg.MaxBodyBytes)
	}
	g = newKeyGuard()
	first := g.Config()
	first.QueryWhitelist[0] = "evil"
	second := g.Config()
	if second.QueryWhitelist[0] != "id" {
		t.Fatalf("config copy = %+v, want the deployment whitelist kept", second.QueryWhitelist)
	}
}

func TestComputeKeyValidation(t *testing.T) {
	g := newKeyGuard()
	if _, err := g.ComputeKey(impl.CacheRequest{Scheme: "https", Path: "/a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank host error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.ComputeKey(impl.CacheRequest{Scheme: "ftp", Host: "app.example", Path: "/a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad scheme error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.ComputeKey(impl.CacheRequest{Scheme: "https", Host: "app.example", Path: "a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("relative path error = %v, want ErrInvalidRequest", err)
	}
}

func TestQueryWhitelistCanonical(t *testing.T) {
	g := newKeyGuard()
	key, err := g.ComputeKey(keyRequest("/p", "b=2&id=7&lang=en"))
	if err != nil {
		t.Fatalf("ComputeKey failed: %v", err)
	}
	if key.Query != "id=7&lang=en" {
		t.Fatalf("canonical query = %q, want id=7&lang=en", key.Query)
	}
	other, err := g.ComputeKey(keyRequest("/p", "id=8&lang=en"))
	if err != nil {
		t.Fatalf("second ComputeKey failed: %v", err)
	}
	if other == key {
		t.Fatalf("keys are equal: %+v, want the whitelisted id to split the key", key)
	}
}

func TestVariantHeaderSplitsKey(t *testing.T) {
	g := newKeyGuard()
	en := keyRequest("/v", "")
	fr := keyRequest("/v", "")
	fr.Headers["Accept-Language"] = "fr"
	enKey, err := g.ComputeKey(en)
	if err != nil {
		t.Fatalf("en key failed: %v", err)
	}
	frKey, err := g.ComputeKey(fr)
	if err != nil {
		t.Fatalf("fr key failed: %v", err)
	}
	if enKey == frKey {
		t.Fatalf("variant keys are equal: %+v, want different digests", enKey)
	}
	repeat, err := g.ComputeKey(en)
	if err != nil {
		t.Fatalf("repeat key failed: %v", err)
	}
	if repeat != enKey {
		t.Fatalf("repeat key = %+v, want %+v", repeat, enKey)
	}
}

func TestMissingVariantHeaderMisses(t *testing.T) {
	g := newKeyGuard()
	req := keyRequest("/m", "")
	result, err := g.Store(req, []byte("english body"))
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}
	if !result.Stored || !result.Shareable {
		t.Fatalf("store result = %+v, want a stored shareable entry", result)
	}
	missing := keyRequest("/m", "")
	delete(missing.Headers, "Accept-Language")
	if _, ok, err := g.Lookup(missing); err != nil || ok {
		t.Fatalf("lookup without variant error = %v hit = %v, want a miss", err, ok)
	}
}

func TestStoreAndLookupHit(t *testing.T) {
	g := newKeyGuard()
	req := keyRequest("/hit", "id=7")
	body := []byte("shared result")
	result, err := g.Store(req, body)
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}
	if !result.Stored || !result.Shareable || len(result.BodyDigest) != 64 {
		t.Fatalf("store result = %+v, want a shareable entry with a sha256 digest", result)
	}
	entry, ok, err := g.Lookup(req)
	if err != nil || !ok {
		t.Fatalf("Lookup error = %v hit = %v, want a hit", err, ok)
	}
	if entry.BodyDigest != result.BodyDigest || entry.Size != len(body) || entry.Generation != 0 {
		t.Fatalf("entry = %+v, want digest %s size %d generation 0", entry, result.BodyDigest, len(body))
	}
}

func TestStoreBodyBudget(t *testing.T) {
	cfg := keyConfig()
	cfg.MaxBodyBytes = 4
	g := impl.NewCachePoisonKeyGuard(cfg)
	if _, err := g.Store(keyRequest("/big", ""), []byte("hello")); !errors.Is(err, impl.ErrBodyBudget) {
		t.Fatalf("body budget error = %v, want ErrBodyBudget", err)
	}
	if stats := g.Stats(); stats.BudgetRejections != 1 {
		t.Fatalf("budget rejections = %d, want 1", stats.BudgetRejections)
	}
}

func TestStoreEntryBudget(t *testing.T) {
	cfg := keyConfig()
	cfg.MaxEntries = 1
	g := impl.NewCachePoisonKeyGuard(cfg)
	if _, err := g.Store(keyRequest("/one", ""), []byte("one")); err != nil {
		t.Fatalf("first store failed: %v", err)
	}
	if _, err := g.Store(keyRequest("/two", ""), []byte("two")); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("entry budget error = %v, want ErrEntryBudget", err)
	}
	if stats := g.Stats(); stats.Stores != 1 || stats.BudgetRejections != 1 {
		t.Fatalf("stats = %+v, want one stored entry and one rejection", stats)
	}
}

func TestAdvanceGenerationMisses(t *testing.T) {
	g := newKeyGuard()
	req := keyRequest("/gen", "")
	key, err := g.ComputeKey(req)
	if err != nil {
		t.Fatalf("ComputeKey failed: %v", err)
	}
	if _, err := g.Store(req, []byte("generation zero")); err != nil {
		t.Fatalf("Store failed: %v", err)
	}
	if gen := g.AdvanceGeneration(); gen != 1 {
		t.Fatalf("generation = %d, want 1", gen)
	}
	if _, ok, err := g.Lookup(req); err != nil || ok {
		t.Fatalf("lookup after advance error = %v hit = %v, want a miss", err, ok)
	}
	if _, ok := g.Entry(key); !ok {
		t.Fatal("entry disappeared before purge")
	}
}

func TestPurgeGeneration(t *testing.T) {
	g := newKeyGuard()
	req := keyRequest("/purge", "")
	key, err := g.ComputeKey(req)
	if err != nil {
		t.Fatalf("ComputeKey failed: %v", err)
	}
	if _, err := g.Store(req, []byte("old entry")); err != nil {
		t.Fatalf("Store failed: %v", err)
	}
	g.AdvanceGeneration()
	if dropped := g.PurgeGeneration(0); dropped != 1 {
		t.Fatalf("PurgeGeneration dropped %d, want 1", dropped)
	}
	if _, ok := g.Entry(key); ok {
		t.Fatal("old generation entry survived the purge")
	}
	if stats := g.Stats(); stats.Purged != 1 {
		t.Fatalf("purged = %d, want 1", stats.Purged)
	}
}

func TestQueryParameterBudget(t *testing.T) {
	cfg := keyConfig()
	cfg.MaxQueryParams = 1
	g := impl.NewCachePoisonKeyGuard(cfg)
	if _, err := g.ComputeKey(keyRequest("/q", "id=1&lang=en")); !errors.Is(err, impl.ErrQueryBudget) {
		t.Fatalf("query budget error = %v, want ErrQueryBudget", err)
	}
	if stats := g.Stats(); stats.BudgetRejections != 1 {
		t.Fatalf("budget rejections = %d, want 1", stats.BudgetRejections)
	}
}

func TestUnkeyedHeaderKeepsKey(t *testing.T) {
	g := newKeyGuard()
	first := keyRequest("/u", "id=1")
	second := keyRequest("/u", "id=1")
	second.Headers["X-Trace"] = "trace-b"
	firstKey, err := g.ComputeKey(first)
	if err != nil {
		t.Fatalf("first key failed: %v", err)
	}
	secondKey, err := g.ComputeKey(second)
	if err != nil {
		t.Fatalf("second key failed: %v", err)
	}
	if firstKey != secondKey {
		t.Fatalf("keys differ: %+v vs %+v, want the unkeyed header ignored", firstKey, secondKey)
	}
}

func TestStatsCounters(t *testing.T) {
	g := newKeyGuard()
	req := keyRequest("/stats", "")
	if _, err := g.Store(req, []byte("stats body")); err != nil {
		t.Fatalf("Store failed: %v", err)
	}
	if _, ok, err := g.Lookup(req); err != nil || !ok {
		t.Fatalf("hit lookup error = %v hit = %v", err, ok)
	}
	if _, ok, err := g.Lookup(keyRequest("/other", "")); err != nil || ok {
		t.Fatalf("miss lookup error = %v hit = %v", err, ok)
	}
	stats := g.Stats()
	if stats.Stores != 1 || stats.Hits != 1 || stats.Misses != 1 {
		t.Fatalf("stats = %+v, want one store, one hit and one miss", stats)
	}
}

func TestSnapshotRestore(t *testing.T) {
	g := newKeyGuard()
	req := keyRequest("/snap", "id=9")
	if _, err := g.Store(req, []byte("snapshot body")); err != nil {
		t.Fatalf("Store failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	target := newKeyGuard()
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	entry, ok, err := target.Lookup(req)
	if err != nil || !ok {
		t.Fatalf("restored lookup error = %v hit = %v, want a hit", err, ok)
	}
	if entry.BodyDigest == "" || entry.Generation != 0 {
		t.Fatalf("restored entry = %+v, want the saved digest and generation", entry)
	}
	before := target.Stats()
	if err := target.Restore([]byte("broken cache snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if target.Stats() != before {
		t.Fatalf("stats after failed restore = %+v, want %+v", target.Stats(), before)
	}
}

func TestStoreDigestStable(t *testing.T) {
	g := newKeyGuard()
	first, err := g.Store(keyRequest("/d1", ""), []byte("abc"))
	if err != nil {
		t.Fatalf("first store failed: %v", err)
	}
	second, err := g.Store(keyRequest("/d1", ""), []byte("abc"))
	if err != nil {
		t.Fatalf("second store failed: %v", err)
	}
	if first.BodyDigest != second.BodyDigest || len(first.BodyDigest) != 64 {
		t.Fatalf("digests = %s/%s, want a stable 64 character digest", first.BodyDigest, second.BodyDigest)
	}
	third, err := g.Store(keyRequest("/d2", ""), []byte("abd"))
	if err != nil {
		t.Fatalf("third store failed: %v", err)
	}
	if third.BodyDigest == first.BodyDigest {
		t.Fatalf("digest for different bodies = %s, want different digests", third.BodyDigest)
	}
}
