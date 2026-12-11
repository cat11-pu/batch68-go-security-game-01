package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-dnssec-denial-cache"
)

func testCacheConfig() impl.CacheConfig {
	return impl.CacheConfig{
		MaxZones:         8,
		MaxProofsPerZone: 4,
		MaxCacheEntries:  16,
		MaxComparisons:   8,
	}
}

func newTestCache(t *testing.T) *impl.DenialCache {
	t.Helper()
	return impl.NewDenialCache(testCacheConfig())
}

func addTestZone(t *testing.T, c *impl.DenialCache, id string, soaTTL int64) impl.Zone {
	t.Helper()
	zone, err := c.AddZone(id, soaTTL)
	if err != nil {
		t.Fatalf("AddZone(%q) failed: %v", id, err)
	}
	return zone
}

func addTestProof(t *testing.T, c *impl.DenialCache, zone, owner, next string, types []string, expires int64) impl.Proof {
	t.Helper()
	proof, err := c.AddProof(zone, owner, next, types, expires)
	if err != nil {
		t.Fatalf("AddProof(%q, %q) failed: %v", zone, owner, err)
	}
	return proof
}

func TestConfigureReplacesCacheBounds(t *testing.T) {
	c := newTestCache(t)
	next := impl.CacheConfig{
		MaxZones:         16,
		MaxProofsPerZone: 6,
		MaxCacheEntries:  32,
		MaxComparisons:   4,
	}
	if err := c.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := c.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	c := newTestCache(t)
	cases := []impl.CacheConfig{
		{MaxZones: 0, MaxProofsPerZone: 2, MaxCacheEntries: 4, MaxComparisons: 4},
		{MaxZones: 4, MaxProofsPerZone: 0, MaxCacheEntries: 4, MaxComparisons: 4},
		{MaxZones: 4, MaxProofsPerZone: 2, MaxCacheEntries: 0, MaxComparisons: 4},
		{MaxZones: 4, MaxProofsPerZone: 2, MaxCacheEntries: 4, MaxComparisons: 0},
	}
	for i, cfg := range cases {
		if err := c.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := c.Config(); got != testCacheConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshCacheStartsEmpty(t *testing.T) {
	c := newTestCache(t)
	if seq := c.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := c.Zones(); n != 0 {
		t.Fatalf("Zones() = %d, want 0", n)
	}
	if n := c.Entries(); n != 0 {
		t.Fatalf("Entries() = %d, want 0", n)
	}
	stats := c.Stats()
	if stats.Zones != 0 || stats.Proofs != 0 || stats.Entries != 0 || stats.Proved != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := c.Zone("zone-missing"); ok {
		t.Fatalf("Zone of a missing id reported ok")
	}
	if _, ok := c.ZoneKey("zone-missing"); ok {
		t.Fatalf("ZoneKey of a missing id reported ok")
	}
}

func TestAddZoneRecordsNegativeTTL(t *testing.T) {
	c := newTestCache(t)
	zone := addTestZone(t, c, "example.", 3600)
	if zone.ID != "example." || zone.SOATTL != 3600 || zone.KVNO != 1 || zone.Proofs != 0 || zone.Entries != 0 {
		t.Fatalf("zone = %+v, want example. at generation 1 with a 3600 ttl", zone)
	}
	stored, ok := c.Zone("example.")
	if !ok || stored.SOATTL != 3600 || stored.KVNO != 1 {
		t.Fatalf("Zone(example.) = %+v/%v, want the registered zone", stored, ok)
	}
	if kvno, ok := c.ZoneKey("example."); !ok || kvno != 1 {
		t.Fatalf("ZoneKey(example.) = %d/%v, want 1/true", kvno, ok)
	}
	if stats := c.Stats(); stats.Zones != 1 {
		t.Fatalf("Stats() = %+v, want one zone", stats)
	}
	if _, err := c.AddZone("example.", 7200); !errors.Is(err, impl.ErrZoneExists) {
		t.Fatalf("duplicate zone error = %v, want ErrZoneExists", err)
	}
	if n := c.Zones(); n != 1 {
		t.Fatalf("Zones() = %d, want 1", n)
	}
}

func TestAddProofAndCheckCoverage(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	proof := addTestProof(t, c, "example.", "a", "m", []string{"A"}, 5000)
	if proof.Zone != "example." || proof.Owner != "a" || proof.Next != "m" || proof.KVNO != 1 || proof.Expires != 5000 || len(proof.Types) != 1 || proof.Types[0] != "A" {
		t.Fatalf("proof = %+v, want a to m at generation 1", proof)
	}
	stored, ok := c.Proof("example.", "a")
	if !ok || stored.Next != "m" || stored.Expires != 5000 {
		t.Fatalf("Proof(example., a) = %+v/%v, want the registered interval", stored, ok)
	}
	covering, err := c.CheckCoverage("example.", "aa")
	if err != nil {
		t.Fatalf("CheckCoverage failed: %v", err)
	}
	if covering.Owner != "a" || covering.Next != "m" {
		t.Fatalf("covering proof = %+v, want the a to m interval", covering)
	}
	if _, err := c.CheckCoverage("example.", "a"); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("owner name error = %v, want ErrNameExists", err)
	}
	if _, err := c.CheckCoverage("example.", "z"); !errors.Is(err, impl.ErrNoCoverage) {
		t.Fatalf("uncovered name error = %v, want ErrNoCoverage", err)
	}
	if stats := c.Stats(); stats.Proofs != 1 {
		t.Fatalf("Stats() = %+v, want one proof", stats)
	}
}

func TestProveNXDOMAINCachesNegative(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "z", nil, 5000)
	first, err := c.ProveNXDOMAIN("example.", "aa", 100)
	if err != nil {
		t.Fatalf("ProveNXDOMAIN failed: %v", err)
	}
	if first.Zone != "example." || first.Name != "aa" || first.Type != "*" || first.Category != impl.CategoryNXDOMAIN || first.Expires != 3700 || first.KVNO != 1 {
		t.Fatalf("negative entry = %+v, want nxdomain for aa expiring at 3700", first)
	}
	if n := c.Entries(); n != 1 {
		t.Fatalf("Entries() = %d, want 1", n)
	}
	if n := c.ZoneEntries("example."); n != 1 {
		t.Fatalf("ZoneEntries() = %d, want 1", n)
	}
	if expiry, ok := c.NextExpiry("example."); !ok || expiry != 3700 {
		t.Fatalf("NextExpiry() = %d/%v, want 3700/true", expiry, ok)
	}
	second, err := c.ProveNXDOMAIN("example.", "aa", 200)
	if err != nil {
		t.Fatalf("second ProveNXDOMAIN failed: %v", err)
	}
	if second.Expires != 3700 {
		t.Fatalf("second entry expires = %d, want the cached 3700", second.Expires)
	}
	if n := c.Entries(); n != 1 {
		t.Fatalf("Entries() = %d, want the entry to be reused", n)
	}
	if entry, ok := c.LookupNegative("example.", "aa", "*", 200); !ok || entry.Expires != 3700 {
		t.Fatalf("LookupNegative = %+v/%v, want the cached nxdomain", entry, ok)
	}
	if _, ok := c.LookupNegative("example.", "aa", "A", 200); ok {
		t.Fatalf("LookupNegative for a concrete type hit the nxdomain entry")
	}
	third, err := c.ProveNXDOMAIN("example.", "aa", 3800)
	if err != nil {
		t.Fatalf("third ProveNXDOMAIN failed: %v", err)
	}
	if third.Expires != 5000 {
		t.Fatalf("refreshed entry expires = %d, want the proof expiry 5000", third.Expires)
	}
	if stats := c.Stats(); stats.Proved != 2 || stats.Reused != 1 || stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want two proofs, one reuse and one expiry", stats)
	}
}

func TestProveNODATAForKnownName(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "www", "zzz", []string{"A", "TXT"}, 5000)
	entry, err := c.ProveNODATA("example.", "www", "AAAA", 100)
	if err != nil {
		t.Fatalf("ProveNODATA failed: %v", err)
	}
	if entry.Category != impl.CategoryNODATA || entry.Type != "AAAA" || entry.Name != "www" || entry.Expires != 3700 || entry.KVNO != 1 {
		t.Fatalf("negative entry = %+v, want nodata for www/AAAA expiring at 3700", entry)
	}
	if _, err := c.ProveNODATA("example.", "www", "A", 100); !errors.Is(err, impl.ErrTypeExists) {
		t.Fatalf("existing type error = %v, want ErrTypeExists", err)
	}
	if _, err := c.ProveNXDOMAIN("example.", "www", 100); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("existing name error = %v, want ErrNameExists", err)
	}
	if stats := c.Stats(); stats.Rejected != 2 || stats.Proved != 1 {
		t.Fatalf("Stats() = %+v, want two rejections and one proof", stats)
	}
}

func TestProveRejectsExpiredProof(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "z", nil, 50)
	if _, err := c.ProveNXDOMAIN("example.", "aa", 100); !errors.Is(err, impl.ErrProofExpired) {
		t.Fatalf("expired proof error = %v, want ErrProofExpired", err)
	}
	if n := c.Entries(); n != 0 {
		t.Fatalf("Entries() = %d, want 0 after the rejection", n)
	}
	if stats := c.Stats(); stats.Rejected != 1 || stats.Proved != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no proof", stats)
	}
	if err := c.RemoveProof("example.", "a"); err != nil {
		t.Fatalf("RemoveProof failed: %v", err)
	}
	addTestProof(t, c, "example.", "a", "z", nil, 5000)
	if _, err := c.ProveNXDOMAIN("example.", "aa", 100); err != nil {
		t.Fatalf("fresh proof failed: %v", err)
	}
}

func TestRotateZoneKeyInvalidatesProofs(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "z", nil, 5000)
	if _, err := c.ProveNXDOMAIN("example.", "aa", 100); err != nil {
		t.Fatalf("ProveNXDOMAIN failed: %v", err)
	}
	zone, err := c.RotateZoneKey("example.", 2)
	if err != nil {
		t.Fatalf("RotateZoneKey failed: %v", err)
	}
	if zone.KVNO != 2 || zone.Proofs != 0 || zone.Entries != 0 {
		t.Fatalf("zone after rotation = %+v, want generation 2 with no proofs or entries", zone)
	}
	if proofs := c.ProofsOf("example."); len(proofs) != 0 {
		t.Fatalf("ProofsOf = %+v, want no proofs after rotation", proofs)
	}
	if _, ok := c.LookupNegative("example.", "aa", "*", 200); ok {
		t.Fatalf("cached answer survived the key rotation")
	}
	if n := c.Entries(); n != 0 {
		t.Fatalf("Entries() = %d, want 0 after rotation", n)
	}
	if _, err := c.ProveNXDOMAIN("example.", "aa", 200); !errors.Is(err, impl.ErrNoCoverage) {
		t.Fatalf("proof without an interval error = %v, want ErrNoCoverage", err)
	}
	addTestProof(t, c, "example.", "a", "z", nil, 9000)
	if _, err := c.ProveNXDOMAIN("example.", "aa", 200); err != nil {
		t.Fatalf("proof under the new generation failed: %v", err)
	}
	if _, err := c.RotateZoneKey("example.", 2); !errors.Is(err, impl.ErrKeyRegression) {
		t.Fatalf("equal generation error = %v, want ErrKeyRegression", err)
	}
	if _, err := c.RotateZoneKey("example.", 1); !errors.Is(err, impl.ErrKeyRegression) {
		t.Fatalf("lower generation error = %v, want ErrKeyRegression", err)
	}
	if _, err := c.RotateZoneKey("missing.", 2); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("unknown zone rotation error = %v, want ErrZoneNotFound", err)
	}
	if stats := c.Stats(); stats.Invalidated != 2 {
		t.Fatalf("Stats() = %+v, want one proof and one entry invalidated", stats)
	}
}

func TestAddProofRejectsOverlap(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "m", nil, 5000)
	if _, err := c.AddProof("example.", "b", "c", nil, 5000); !errors.Is(err, impl.ErrProofOverlap) {
		t.Fatalf("overlapping interval error = %v, want ErrProofOverlap", err)
	}
	if _, err := c.AddProof("example.", "a", "f", nil, 5000); !errors.Is(err, impl.ErrProofExists) {
		t.Fatalf("duplicate owner error = %v, want ErrProofExists", err)
	}
	if _, err := c.AddProof("example.", "n", "m", nil, 5000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("reversed interval error = %v, want ErrInvalidArgument", err)
	}
	addTestProof(t, c, "example.", "m", "z", nil, 5000)
	if proofs := c.ProofsOf("example."); len(proofs) != 2 || proofs[0].Owner != "a" || proofs[1].Owner != "m" {
		t.Fatalf("ProofsOf = %+v, want the a and m intervals in order", proofs)
	}
	if err := c.RemoveProof("example.", "missing"); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("unknown proof removal error = %v, want ErrProofUnknown", err)
	}
	if stats := c.Stats(); stats.Proofs != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two proofs and three rejections", stats)
	}
}

func TestProofCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testCacheConfig()
	cfg.MaxProofsPerZone = 2
	c := impl.NewDenialCache(cfg)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "f", nil, 5000)
	addTestProof(t, c, "example.", "f", "m", nil, 5000)
	if _, err := c.AddProof("example.", "m", "z", nil, 5000); !errors.Is(err, impl.ErrProofCap) {
		t.Fatalf("over proof capacity error = %v, want ErrProofCap", err)
	}
	if zone, ok := c.Zone("example."); !ok || zone.Proofs != 2 {
		t.Fatalf("zone proofs = %+v/%v, want 2", zone, ok)
	}
	if err := c.RemoveProof("example.", "f"); err != nil {
		t.Fatalf("RemoveProof failed: %v", err)
	}
	addTestProof(t, c, "example.", "m", "z", nil, 5000)
	if proofs := c.ProofsOf("example."); len(proofs) != 2 || proofs[0].Owner != "a" || proofs[1].Owner != "m" {
		t.Fatalf("ProofsOf = %+v, want a and m", proofs)
	}
	if stats := c.Stats(); stats.Proofs != 2 {
		t.Fatalf("Stats() = %+v, want two proofs", stats)
	}
}

func TestCacheCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testCacheConfig()
	cfg.MaxCacheEntries = 2
	c := impl.NewDenialCache(cfg)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "z", nil, 5000)
	if _, err := c.ProveNXDOMAIN("example.", "aa", 100); err != nil {
		t.Fatalf("first proof failed: %v", err)
	}
	if _, err := c.ProveNXDOMAIN("example.", "bb", 100); err != nil {
		t.Fatalf("second proof failed: %v", err)
	}
	if _, err := c.ProveNXDOMAIN("example.", "cc", 100); !errors.Is(err, impl.ErrCacheFull) {
		t.Fatalf("over cache capacity error = %v, want ErrCacheFull", err)
	}
	if n := c.Entries(); n != 2 {
		t.Fatalf("Entries() = %d, want 2", n)
	}
	if removed := c.PurgeExpired(3800); removed != 2 {
		t.Fatalf("PurgeExpired = %d, want 2", removed)
	}
	if n := c.Entries(); n != 0 {
		t.Fatalf("Entries() = %d, want 0 after the purge", n)
	}
	entry, err := c.ProveNXDOMAIN("example.", "cc", 4100)
	if err != nil {
		t.Fatalf("proof after the purge failed: %v", err)
	}
	if entry.Expires != 5000 {
		t.Fatalf("entry expires = %d, want 5000", entry.Expires)
	}
	if stats := c.Stats(); stats.Expired != 2 || stats.Proved != 3 {
		t.Fatalf("Stats() = %+v, want two expired and three proofs", stats)
	}
}

func TestSnapshotCarriesProofsAndEntries(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "z", []string{"A"}, 5000)
	if _, err := c.ProveNXDOMAIN("example.", "aa", 100); err != nil {
		t.Fatalf("ProveNXDOMAIN failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDenialCache(impl.CacheConfig{
		MaxZones:         32,
		MaxProofsPerZone: 8,
		MaxCacheEntries:  64,
		MaxComparisons:   8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testCacheConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	zone, ok := restored.Zone("example.")
	if !ok || zone.SOATTL != 3600 || zone.KVNO != 1 || zone.Proofs != 1 || zone.Entries != 1 {
		t.Fatalf("restored zone = %+v/%v, want one proof and one entry", zone, ok)
	}
	proof, ok := restored.Proof("example.", "a")
	if !ok || proof.Next != "z" || proof.Expires != 5000 {
		t.Fatalf("restored proof = %+v/%v, want the a to z interval", proof, ok)
	}
	if entry, ok := restored.LookupNegative("example.", "aa", "*", 200); !ok || entry.Expires != 3700 {
		t.Fatalf("restored entry = %+v/%v, want the cached nxdomain", entry, ok)
	}
	if expiry, ok := restored.NextExpiry("example."); !ok || expiry != 3700 {
		t.Fatalf("NextExpiry = %d/%v, want 3700/true", expiry, ok)
	}
	if _, err := restored.ProveNXDOMAIN("example.", "bb", 300); err != nil {
		t.Fatalf("proof after restore failed: %v", err)
	}
	if _, err := restored.ProveNXDOMAIN("example.", "aa", 400); err != nil {
		t.Fatalf("cached proof after restore failed: %v", err)
	}
	if n := restored.Entries(); n != 2 {
		t.Fatalf("Entries() = %d, want 2", n)
	}
	if stats := restored.Stats(); stats.Proved != 2 || stats.Reused != 1 {
		t.Fatalf("Stats() = %+v, want two proofs and one reuse", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	c := newTestCache(t)
	addTestZone(t, c, "example.", 3600)
	addTestProof(t, c, "example.", "a", "z", nil, 5000)
	if _, err := c.ProveNXDOMAIN("example.", "aa", 100); err != nil {
		t.Fatalf("ProveNXDOMAIN failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if entry, ok := c.LookupNegative("example.", "aa", "*", 200); !ok || entry.Expires != 3700 {
		t.Fatalf("entry after rejected restores = %+v/%v, want it untouched", entry, ok)
	}
	if proofs := c.ProofsOf("example."); len(proofs) != 1 || proofs[0].Owner != "a" {
		t.Fatalf("proofs after rejected restores = %+v, want the original interval", proofs)
	}
	if stats := c.Stats(); stats.Proved != 1 || stats.Invalidated != 0 {
		t.Fatalf("Stats() = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentProvesForDistinctZones(t *testing.T) {
	cfg := testCacheConfig()
	cfg.MaxZones = 16
	c := impl.NewDenialCache(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		zone := fmt.Sprintf("zone-%02d.", i)
		addTestZone(t, c, zone, 3600)
		addTestProof(t, c, zone, "a", "z", nil, 5000)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = c.ProveNXDOMAIN(fmt.Sprintf("zone-%02d.", i), "aa", 100)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("proof %d failed: %v", i, err)
		}
	}
	if n := c.Entries(); n != workers {
		t.Fatalf("Entries() = %d, want %d", n, workers)
	}
	for i := 0; i < workers; i++ {
		zone := fmt.Sprintf("zone-%02d.", i)
		if n := c.ZoneEntries(zone); n != 1 {
			t.Fatalf("ZoneEntries(%q) = %d, want 1", zone, n)
		}
	}
	if stats := c.Stats(); stats.Proved != workers || stats.Zones != workers {
		t.Fatalf("Stats() = %+v, want %d proofs", stats, workers)
	}
}
