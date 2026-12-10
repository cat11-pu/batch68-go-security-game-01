package testsx

import (
	"testing"

	impl "gsb/batch68-go-security-rbac-role-index"
)

// An entry built under an older global epoch is stale and Sweep drops it.
func TestSweepDropsStaleEntries(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{MaxCacheEntries: 10, SweepBatch: 10})
	idx.CreateRole("r")
	idx.GrantPermission("r", "p")
	idx.Bind("alice", "r", 1)
	if _, err := idx.Decide("alice", "p", 2); err != nil {
		t.Fatal(err)
	}
	builtEpoch := idx.Epoch()
	// An unrelated grant moves the epoch without touching alice's cache entry.
	idx.CreateRole("other")
	if idx.Epoch() == builtEpoch {
		t.Fatal("epoch did not advance")
	}
	before := idx.CacheCount()
	res, err := idx.Sweep()
	if err != nil {
		t.Fatal(err)
	}
	if before != 1 || res.Evicted != 1 || res.Cached != 0 {
		t.Fatalf("before=%d sweep=%+v, want the one stale entry evicted", before, res)
	}
}

// The LRU ceiling never lets the cache exceed MaxCacheEntries, even within one
// epoch when many principals decide at once.
func TestCacheLRUCapacity(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{MaxCacheEntries: 2, SweepBatch: 10})
	idx.CreateRole("r")
	idx.GrantPermission("r", "p")
	for _, name := range []string{"a", "b", "c"} {
		if _, err := idx.Bind(name, "r", 1); err != nil {
			t.Fatal(err)
		}
	}
	// All three decide under the same (final) epoch; the cache holds only two.
	for _, name := range []string{"a", "b", "c"} {
		if _, err := idx.Decide(name, "p", 2); err != nil {
			t.Fatal(err)
		}
		if idx.CacheCount() > 2 {
			t.Fatalf("cache exceeded ceiling: %d", idx.CacheCount())
		}
	}
	if idx.CacheCount() != 2 {
		t.Fatalf("cache count=%d want 2", idx.CacheCount())
	}
	if err := idx.Check(); err != nil {
		t.Fatalf("Check = %v", err)
	}
}
