package testsx

import (
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-rbac-role-index"
)

// Multiple principals bound to the same role must all see a fresh answer after
// the role's permissions change; none may keep deciding on a stale set.
func TestAllPrincipalsSeeRevocation(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("r")
	idx.GrantPermission("r", "p")
	const n = 50
	for i := 0; i < n; i++ {
		if _, err := idx.Bind(principal(i), "r", 1); err != nil {
			t.Fatal(err)
		}
		if d, err := idx.Decide(principal(i), "p", 2); err != nil || !d.Allowed {
			t.Fatalf("principal %d not allowed before revoke", i)
		}
	}
	if _, err := idx.RevokePermission("r", "p"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		d, err := idx.Decide(principal(i), "p", 3)
		if err != nil {
			t.Fatal(err)
		}
		if d.Allowed || d.Cached {
			t.Fatalf("principal %d still allowed/stale after revoke: %+v", i, d)
		}
	}
}

// Deleting a role must remove it from every bound principal and deny decisions
// that relied on it.
func TestDeleteRoleNoLeftoverBindings(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("r")
	idx.GrantPermission("r", "p")
	for i := 0; i < 30; i++ {
		idx.Bind(principal(i), "r", 1)
	}
	if n, err := idx.DeleteRole("r"); err != nil || n != 30 {
		t.Fatalf("DeleteRole n=%d err=%v", n, err)
	}
	if idx.BindingCount() != 0 {
		t.Fatalf("bindings left: %d", idx.BindingCount())
	}
	for i := 0; i < 30; i++ {
		roles, err := idx.PrincipalRoles(principal(i))
		if err != nil || len(roles) != 0 {
			t.Fatalf("principal %d roles=%v err=%v", i, roles, err)
		}
		if d, _ := idx.Decide(principal(i), "p", 2); d.Allowed {
			t.Fatalf("principal %d still allowed after role delete", i)
		}
	}
	if err := idx.Check(); err != nil {
		t.Fatalf("Check=%v", err)
	}
}

// Concurrent grants of the same permission across many goroutines land once.
func TestConcurrentGrantStrictlyOnce(t *testing.T) {
	for round := 0; round < 20; round++ {
		idx := impl.NewRoleIndex(impl.Config{})
		idx.CreateRole("r")
		const w = 64
		var wg sync.WaitGroup
		var successes int
		var mu sync.Mutex
		for i := 0; i < w; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := idx.GrantPermission("r", "p")
				if err == nil {
					mu.Lock()
					successes++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if successes != 1 {
			t.Fatalf("round %d successes=%d want exactly 1", round, successes)
		}
		view, _ := idx.Role("r")
		if len(view.Permissions) != 1 {
			t.Fatalf("round %d perms=%v", round, view.Permissions)
		}
	}
}

// Restart must not resurrect a revoked permission across a snapshot cycle.
func TestRestartDeniesRevoked(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("r")
	idx.GrantPermission("r", "p")
	idx.Bind("alice", "r", 1)
	idx.Decide("alice", "p", 2)
	idx.RevokePermission("r", "p")
	snap, err := idx.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	next := impl.NewRoleIndex(impl.Config{})
	if err := next.Restore(snap); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		d, err := next.Decide("alice", "p", 3)
		if err != nil {
			t.Fatal(err)
		}
		if d.Allowed {
			t.Fatalf("decision %d allowed after restart of a revoked permission", i)
		}
	}
}

func principal(i int) string {
	return fmt.Sprintf("prin-%04d", i)
}
