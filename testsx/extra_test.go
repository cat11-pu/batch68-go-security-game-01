package testsx

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-security-rbac-role-index"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, e error, want error) {
	t.Helper()
	if !errors.Is(e, want) {
		t.Fatalf("got %v want %v", e, want)
	}
}

// Same role + same permission, many concurrent writers: exactly one grant may
// land, every loser must receive ErrPermissionExists.
func TestConcurrentSamePermissionGrantsOnce(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	_, err := idx.CreateRole("r")
	check(t, err)
	const workers = 200
	var ok, exists, other int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := idx.GrantPermission("r", "p")
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
			case errors.Is(err, impl.ErrPermissionExists):
				atomic.AddInt64(&exists, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || exists != int64(workers-1) || other != 0 {
		t.Fatalf("ok=%d exists=%d other=%d", ok, exists, other)
	}
	view, err := idx.Role("r")
	check(t, err)
	if len(view.Permissions) != 1 || view.Permissions[0] != "p" {
		t.Fatalf("role = %+v, want exactly [p]", view)
	}
}

// Repeated same-permission grants across many rounds never duplicate.
func TestRepeatedGrantIdempotent(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	_, err := idx.CreateRole("r")
	check(t, err)
	_, err = idx.GrantPermission("r", "p")
	check(t, err)
	for i := 0; i < 1000; i++ {
		_, err := idx.GrantPermission("r", "p")
		expect(t, err, impl.ErrPermissionExists)
	}
	view, _ := idx.Role("r")
	if len(view.Permissions) != 1 {
		t.Fatalf("perms=%v want one", view.Permissions)
	}
}

// A permission revoked before a snapshot must not be allowed after restore.
func TestRevokedPermissionNotResurrected(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	_, err := idx.CreateRole("r")
	check(t, err)
	_, err = idx.GrantPermission("r", "p")
	check(t, err)
	_, err = idx.Bind("alice", "r", 1)
	check(t, err)
	if d, err := idx.Decide("alice", "p", 2); err != nil || !d.Allowed {
		t.Fatalf("before revoke d=%+v err=%v", d, err)
	}
	_, err = idx.RevokePermission("r", "p")
	check(t, err)
	snap, err := idx.Snapshot()
	check(t, err)
	restored := impl.NewRoleIndex(impl.Config{})
	check(t, restored.Restore(snap))
	d, err := restored.Decide("alice", "p", 3)
	check(t, err)
	if d.Allowed || d.Cached {
		t.Fatalf("after restore d=%+v, want uncached deny", d)
	}
}

// All structural rejections must be total on narrow input.
func TestRejectionRate(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{
		MaxRoles: 2, MaxPermissionsPerRole: 1,
		MaxBindingsPerPrincipal: 2, MaxCacheEntries: 1, SweepBatch: 1,
	})
	_, err := idx.CreateRole("r")
	check(t, err)
	_, err = idx.CreateRole("r2")
	check(t, err)

	_, e := idx.CreateRole("")
	expect(t, e, impl.ErrInvalidRole)
	_, e = idx.CreateRole("r")
	expect(t, e, impl.ErrRoleExists)
	_, e = idx.CreateRole("third")
	expect(t, e, impl.ErrRoleLimit)

	_, e = idx.GrantPermission("ghost", "p")
	expect(t, e, impl.ErrRoleUnknown)
	_, e = idx.GrantPermission("r", "")
	expect(t, e, impl.ErrInvalidPermission)
	_, err = idx.GrantPermission("r", "p")
	check(t, err)
	_, e = idx.GrantPermission("r", "p")
	expect(t, e, impl.ErrPermissionExists)
	_, e = idx.GrantPermission("r", "q")
	expect(t, e, impl.ErrPermissionLimit)

	_, e = idx.Bind("a", "ghost", 1)
	expect(t, e, impl.ErrRoleUnknown)
	_, e = idx.Bind("", "r", 1)
	expect(t, e, impl.ErrInvalidPrincipal)
	_, err = idx.Bind("a", "r", 1)
	check(t, err)
	_, e = idx.Bind("a", "r", 2)
	expect(t, e, impl.ErrBindingExists)
	_, err = idx.Bind("a", "r2", 1)
	check(t, err)

	if stats := idx.Stats(); stats.Invalid == 0 {
		t.Fatalf("invalid counter = %d, want > 0", stats.Invalid)
	}
}

// Binding ceiling: a principal holding the maximum roles is refused one more.
func TestBindingCeilingExtra(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{MaxBindingsPerPrincipal: 2})
	for _, name := range []string{"r0", "r1", "r2"} {
		_, err := idx.CreateRole(name)
		check(t, err)
	}
	_, err := idx.Bind("a", "r0", 1)
	check(t, err)
	_, err = idx.Bind("a", "r1", 1)
	check(t, err)
	_, e := idx.Bind("a", "r2", 1)
	expect(t, e, impl.ErrBindingLimit)
}

func TestDeleteRoleClearsBindings(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	_, err := idx.CreateRole("r")
	check(t, err)
	_, err = idx.Bind("a", "r", 1)
	check(t, err)
	if n, err := idx.DeleteRole("r"); err != nil || n != 1 {
		t.Fatalf("DeleteRole n=%d err=%v", n, err)
	}
	if idx.BindingCount() != 0 {
		t.Fatalf("bindings=%d want 0", idx.BindingCount())
	}
	if roles, err := idx.PrincipalRoles("a"); err != nil || len(roles) != 0 {
		t.Fatalf("roles=%v err=%v want empty", roles, err)
	}
}

func TestCheckConsistent(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	for i := 0; i < 10; i++ {
		r := fmt.Sprintf("r%d", i)
		_, err := idx.CreateRole(r)
		check(t, err)
		_, err = idx.GrantPermission(r, "p")
		check(t, err)
		_, err = idx.Bind("alice", r, int64(i))
		check(t, err)
	}
	_, err := idx.Decide("alice", "p", 99)
	check(t, err)
	if err := idx.Check(); err != nil {
		t.Fatalf("Check = %v, want nil", err)
	}
}
