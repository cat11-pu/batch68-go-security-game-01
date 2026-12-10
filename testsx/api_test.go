package testsx

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-security-rbac-role-index"
)

func baseIndex(t *testing.T) *impl.RoleIndex {
	t.Helper()
	idx := impl.NewRoleIndex(impl.Config{MaxCacheEntries: 4, SweepBatch: 2})
	check(t, func() error { _, e := idx.CreateRole("r"); return e }())
	check(t, func() error { _, e := idx.GrantPermission("r", "p"); return e }())
	_, err := idx.Bind("alice", "r", 1)
	check(t, err)
	return idx
}

func TestInvalidateDropsCache(t *testing.T) {
	idx := baseIndex(t)
	_, err := idx.Decide("alice", "p", 2)
	check(t, err)
	if idx.CacheCount() != 1 {
		t.Fatalf("cached=%d want 1", idx.CacheCount())
	}
	n, err := idx.Invalidate("alice")
	check(t, err)
	if n != 1 || idx.CacheCount() != 0 {
		t.Fatalf("invalidate n=%d cached=%d", n, idx.CacheCount())
	}
	if _, err := idx.Invalidate("ghost"); !errors.Is(err, impl.ErrPrincipalUnknown) {
		t.Fatalf("invalidate unknown = %v want ErrPrincipalUnknown", err)
	}
}

func TestRefreshRebuilds(t *testing.T) {
	idx := baseIndex(t)
	entry, err := idx.Refresh("alice", 5)
	check(t, err)
	if !entry.Fresh || entry.Permissions != 1 || entry.BuiltAt != 5 {
		t.Fatalf("refresh entry=%+v", entry)
	}
	if _, err := idx.Refresh("ghost", 5); !errors.Is(err, impl.ErrPrincipalUnknown) {
		t.Fatalf("refresh unknown = %v", err)
	}
}

func TestEffectiveRebuildsAndCaches(t *testing.T) {
	idx := baseIndex(t)
	entry, err := idx.Effective("alice", 7)
	check(t, err)
	if !entry.Fresh || entry.Permissions != 1 || entry.BuiltAt != 7 {
		t.Fatalf("effective=%+v", entry)
	}
	if _, err := idx.Effective("ghost", 7); !errors.Is(err, impl.ErrPrincipalUnknown) {
		t.Fatalf("effective unknown=%v", err)
	}
}

func TestRecentPrincipalsOrdering(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("r")
	idx.GrantPermission("r", "p")
	idx.Bind("a", "r", 1)
	idx.Bind("b", "r", 1)
	idx.Decide("a", "p", 10)
	idx.Decide("b", "p", 20)
	list, err := idx.RecentPrincipals(10)
	check(t, err)
	if len(list) != 2 || list[0].Principal != "b" || list[1].Principal != "a" {
		t.Fatalf("recent=%+v want b then a", list)
	}
	limited, err := idx.RecentPrincipals(1)
	check(t, err)
	if len(limited) != 1 || limited[0].Principal != "b" {
		t.Fatalf("limited=%+v", limited)
	}
	empty, err := idx.RecentPrincipals(0)
	check(t, err)
	if len(empty) != 0 {
		t.Fatalf("limit 0 = %+v want empty", empty)
	}
}

func TestConfigureCacheCeilingBelowUsage(t *testing.T) {
	idx := baseIndex(t)
	_, err := idx.Decide("alice", "p", 2)
	check(t, err)
	cfg := idx.Config()
	cfg.MaxCacheEntries = 0
	if err := idx.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero ceiling = %v want ErrBadConfig", err)
	}
	cfg = idx.Config()
	cfg.MaxCacheEntries = 1
	if err := idx.Configure(cfg); err != nil {
		t.Fatalf("valid configure = %v", err)
	}
}

func TestRestoreRejectsGarbage(t *testing.T) {
	idx := baseIndex(t)
	for _, data := range [][]byte{nil, []byte("not json"), []byte(`{"magic":"wrong"}`)} {
		if err := idx.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%v) = %v want ErrBadSnapshot", data, err)
		}
	}
}

func TestUnknownPrincipalDecideIsDeny(t *testing.T) {
	idx := baseIndex(t)
	d, err := idx.Decide("nobody", "p", 1)
	check(t, err)
	if d.Allowed || d.Role != "" {
		t.Fatalf("unknown principal decision=%+v want deny", d)
	}
}

func TestDecideBatchValidation(t *testing.T) {
	idx := baseIndex(t)
	if _, err := idx.DecideBatch("alice", []string{"p", ""}, 1); !errors.Is(err, impl.ErrInvalidPermission) {
		t.Fatalf("batch bad permission = %v", err)
	}
	if _, err := idx.DecideBatch("", []string{"p"}, 1); !errors.Is(err, impl.ErrInvalidPrincipal) {
		t.Fatalf("batch bad principal = %v", err)
	}
	decisions, err := idx.DecideBatch("alice", []string{"p", "x"}, 1)
	check(t, err)
	if len(decisions) != 2 || !decisions[0].Allowed || decisions[1].Allowed {
		t.Fatalf("batch=%+v", decisions)
	}
}

func TestRolesListingAndLimits(t *testing.T) {
	idx := impl.NewRoleIndex(impl.Config{})
	idx.CreateRole("b")
	idx.CreateRole("a")
	roles, err := idx.Roles(10)
	check(t, err)
	if len(roles) != 2 || roles[0].Role != "a" || roles[1].Role != "b" {
		t.Fatalf("roles=%+v want a,b", roles)
	}
	one, err := idx.Roles(1)
	check(t, err)
	if len(one) != 1 || one[0].Role != "a" {
		t.Fatalf("limit 1=%+v", one)
	}
	perms, err := idx.RolePermissions("a", 10)
	check(t, err)
	if len(perms) != 0 {
		t.Fatalf("fresh role perms=%v want empty", perms)
	}
	if _, err := idx.RolePermissions("ghost", 10); !errors.Is(err, impl.ErrRoleUnknown) {
		t.Fatalf("unknown role perms=%v", err)
	}
}
