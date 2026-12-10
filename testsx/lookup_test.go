package testsx

import (
	"testing"

	impl "gsb/batch68-go-security-rbac-role-index"
)

// A cache-hit allow must not rebuild the effective set. The first decision is
// a miss that builds the cache; the second is a hit and must report Cached.
func TestCacheHitDoesNotRebuild(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("r0")
	idx.CreateRole("r1")
	idx.GrantPermission("r0", "p")
	idx.GrantPermission("r1", "p")
	idx.Bind("alice", "r0", 1)
	idx.Bind("alice", "r1", 1)

	first, err := idx.Decide("alice", "p", 2)
	if err != nil || first.Cached {
		t.Fatalf("first decision cached=%v err=%v, want miss", first.Cached, err)
	}
	before := idx.Stats().CacheMisses
	for i := 0; i < 100; i++ {
		d, err := idx.Decide("alice", "p", int64(3+i))
		if err != nil || !d.Cached || !d.Allowed {
			t.Fatalf("hit %d = %+v err=%v", i, d, err)
		}
	}
	after := idx.Stats().CacheMisses
	if after != before {
		t.Fatalf("cache misses grew from %d to %d on the hit path", before, after)
	}
}

// The smallest granting role is reported even when several roles grant it.
func TestSmallestGrantingRole(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("zzz")
	idx.CreateRole("aaa")
	idx.CreateRole("mmm")
	idx.GrantPermission("zzz", "p")
	idx.GrantPermission("aaa", "p")
	idx.GrantPermission("mmm", "p")
	idx.Bind("alice", "zzz", 1)
	idx.Bind("alice", "aaa", 1)
	idx.Bind("alice", "mmm", 1)
	d, err := idx.Decide("alice", "p", 2)
	if err != nil || !d.Allowed || d.Role != "aaa" {
		t.Fatalf("decision=%+v err=%v, want role aaa", d, err)
	}
}

// Stale cache after a permission change is rebuilt and answers the new truth.
func TestStaleCacheRebuilds(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("r")
	idx.GrantPermission("r", "p")
	idx.Bind("alice", "r", 1)
	if d, _ := idx.Decide("alice", "p", 2); !d.Allowed {
		t.Fatal("want allow before revoke")
	}
	idx.RevokePermission("r", "p")
	missesBefore := idx.Stats().CacheMisses
	d, err := idx.Decide("alice", "p", 3)
	if err != nil || d.Allowed || d.Cached {
		t.Fatalf("after revoke d=%+v err=%v, want uncached deny", d, err)
	}
	if idx.Stats().CacheMisses != missesBefore+1 {
		t.Fatal("stale entry was not rebuilt")
	}
}
