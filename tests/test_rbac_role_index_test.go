package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-rbac-role-index"
)

func roleTestConfig() impl.Config {
	return impl.Config{
		MaxRoles:                100,
		MaxPermissionsPerRole:   8,
		MaxBindingsPerPrincipal: 4,
		MaxCacheEntries:         64,
		SweepBatch:              8,
	}
}

func roleName(i int) string {
	return fmt.Sprintf("role-%02d", i)
}

func mustCreateRole(t *testing.T, index *impl.RoleIndex, role string) impl.RoleStamp {
	t.Helper()
	stamp, err := index.CreateRole(role)
	if err != nil {
		t.Fatalf("CreateRole(%q) failed: %v", role, err)
	}
	return stamp
}

func mustGrant(t *testing.T, index *impl.RoleIndex, role, permission string) impl.RoleStamp {
	t.Helper()
	stamp, err := index.GrantPermission(role, permission)
	if err != nil {
		t.Fatalf("GrantPermission(%q, %q) failed: %v", role, permission, err)
	}
	return stamp
}

func mustBind(t *testing.T, index *impl.RoleIndex, principal, role string, at int64) impl.Binding {
	t.Helper()
	binding, err := index.Bind(principal, role, at)
	if err != nil {
		t.Fatalf("Bind(%q, %q, %d) failed: %v", principal, role, at, err)
	}
	return binding
}

func TestConstructorClipsZeroConfig(t *testing.T) {
	index := impl.NewRoleIndex(impl.Config{})
	want := impl.Config{
		MaxRoles:                100000,
		MaxPermissionsPerRole:   64,
		MaxBindingsPerPrincipal: 32,
		MaxCacheEntries:         100000,
		SweepBatch:              4096,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := index.CacheCapacity(); got != 100000 {
		t.Fatalf("CacheCapacity() = %d, want 100000", got)
	}
	if index.RoleCount() != 0 || index.PrincipalCount() != 0 || index.BindingCount() != 0 || index.CacheCount() != 0 || index.Epoch() != 0 {
		t.Fatalf("fresh index reports roles %d, principals %d, bindings %d, cached %d, epoch %d; want all zero",
			index.RoleCount(), index.PrincipalCount(), index.BindingCount(), index.CacheCount(), index.Epoch())
	}
	if err := index.Configure(roleTestConfig()); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsOutOfRange(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	cases := []impl.Config{
		{MaxRoles: 0, MaxPermissionsPerRole: 4, MaxBindingsPerPrincipal: 2, MaxCacheEntries: 8, SweepBatch: 4},
		{MaxRoles: 8, MaxPermissionsPerRole: 0, MaxBindingsPerPrincipal: 2, MaxCacheEntries: 8, SweepBatch: 4},
		{MaxRoles: 8, MaxPermissionsPerRole: 4, MaxBindingsPerPrincipal: 0, MaxCacheEntries: 8, SweepBatch: 4},
		{MaxRoles: 8, MaxPermissionsPerRole: 4, MaxBindingsPerPrincipal: 2, MaxCacheEntries: 0, SweepBatch: 4},
		{MaxRoles: 8, MaxPermissionsPerRole: 4, MaxBindingsPerPrincipal: 2, MaxCacheEntries: 8, SweepBatch: 0},
	}
	for _, cfg := range cases {
		if err := index.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) = %v, want %v", cfg, err, impl.ErrBadConfig)
		}
	}
}

func TestConfigureRejectsRoleCeilingBelowUsage(t *testing.T) {
	cfg := roleTestConfig()
	cfg.MaxRoles = 8
	index := impl.NewRoleIndex(cfg)
	for i := 1; i <= 4; i++ {
		mustCreateRole(t, index, roleName(i))
	}
	cfg.MaxRoles = 3
	if err := index.Configure(cfg); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below roles) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestCreateRoleAndGrantPermission(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	created := mustCreateRole(t, index, "reader")
	if created.Role != "reader" || created.Version != 1 || created.Permissions != 0 || created.Principals != 0 {
		t.Fatalf("CreateRole() = %+v, want reader at version 1 with no permissions", created)
	}
	granted := mustGrant(t, index, "reader", "doc:read")
	if granted.Version != 2 || granted.Permissions != 1 {
		t.Fatalf("GrantPermission() = %+v, want version 2 with one permission", granted)
	}
	view, err := index.Role("reader")
	if err != nil {
		t.Fatalf("Role() failed: %v", err)
	}
	if view.Version != 2 || len(view.Permissions) != 1 || view.Permissions[0] != "doc:read" {
		t.Fatalf("Role() = %+v, want version 2 with doc:read", view)
	}
	permissions, err := index.RolePermissions("reader", 8)
	if err != nil || len(permissions) != 1 || permissions[0] != "doc:read" {
		t.Fatalf("RolePermissions() = %v/%v, want [doc:read]", permissions, err)
	}
	stats := index.Stats()
	if stats.Created != 1 || stats.Granted != 1 || stats.Roles != 1 || stats.Epoch != 2 {
		t.Fatalf("stats = %+v, want one role and one grant at epoch 2", stats)
	}
}

func TestBindAndDecideFromCache(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	mustCreateRole(t, index, "reader")
	mustGrant(t, index, "reader", "doc:read")
	binding := mustBind(t, index, "alice", "reader", 10)
	if binding.Principal != "alice" || binding.Role != "reader" || binding.BoundAt != 10 {
		t.Fatalf("Bind() = %+v, want alice bound to reader at 10", binding)
	}

	first, err := index.Decide("alice", "doc:read", 20)
	if err != nil {
		t.Fatalf("Decide() failed: %v", err)
	}
	if !first.Allowed || first.Role != "reader" || first.Cached || first.Epoch != 3 {
		t.Fatalf("Decide() = %+v, want an uncached allow from reader at epoch 3", first)
	}
	second, err := index.Decide("alice", "doc:read", 30)
	if err != nil {
		t.Fatalf("Decide() second call failed: %v", err)
	}
	if !second.Allowed || !second.Cached {
		t.Fatalf("Decide() second call = %+v, want a cached allow", second)
	}
	stamp, err := index.PrincipalStamp("alice")
	if err != nil {
		t.Fatalf("PrincipalStamp() failed: %v", err)
	}
	if stamp.Roles != 1 || stamp.Permissions != 1 || stamp.Epoch != 3 || stamp.LastDecidedAt != 30 {
		t.Fatalf("PrincipalStamp() = %+v, want one role, one permission and last decision at 30", stamp)
	}
	stats := index.Stats()
	if stats.Decisions != 2 || stats.CacheMisses != 1 || stats.CacheHits != 1 {
		t.Fatalf("stats = %+v, want two decisions with one miss and one hit", stats)
	}
}

func TestRevokePermissionInvalidatesDecision(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	mustCreateRole(t, index, "reader")
	mustGrant(t, index, "reader", "doc:read")
	mustBind(t, index, "alice", "reader", 10)
	if decision, err := index.Decide("alice", "doc:read", 20); err != nil || !decision.Allowed {
		t.Fatalf("Decide(before revoke) = %+v/%v, want allowed", decision, err)
	}

	revoked := mustGrantRevoke(t, index, "reader", "doc:read")
	if revoked.Version != 3 || revoked.Permissions != 0 {
		t.Fatalf("RevokePermission() = %+v, want version 3 with no permissions", revoked)
	}
	if got := index.Epoch(); got != 4 {
		t.Fatalf("Epoch() = %d, want 4", got)
	}
	denied, err := index.Decide("alice", "doc:read", 30)
	if err != nil {
		t.Fatalf("Decide(after revoke) failed: %v", err)
	}
	if denied.Allowed || denied.Cached || denied.Epoch != 4 {
		t.Fatalf("Decide(after revoke) = %+v, want an uncached deny at epoch 4", denied)
	}
	stats := index.Stats()
	if stats.Revoked != 1 || stats.Invalidated != 1 || stats.CacheMisses != 2 {
		t.Fatalf("stats = %+v, want one revocation, one invalidation and two misses", stats)
	}
}

func mustGrantRevoke(t *testing.T, index *impl.RoleIndex, role, permission string) impl.RoleStamp {
	t.Helper()
	stamp, err := index.RevokePermission(role, permission)
	if err != nil {
		t.Fatalf("RevokePermission(%q, %q) failed: %v", role, permission, err)
	}
	return stamp
}

func TestDeleteRoleCascadesBindings(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	mustCreateRole(t, index, "reader")
	mustCreateRole(t, index, "writer")
	mustGrant(t, index, "reader", "doc:read")
	mustGrant(t, index, "writer", "doc:write")
	mustBind(t, index, "alice", "reader", 10)
	mustBind(t, index, "alice", "writer", 11)

	affected, err := index.DeleteRole("writer")
	if err != nil {
		t.Fatalf("DeleteRole() failed: %v", err)
	}
	if affected != 1 {
		t.Fatalf("DeleteRole() = %d, want 1 affected principal", affected)
	}
	if got := index.RoleCount(); got != 1 {
		t.Fatalf("RoleCount() = %d, want 1", got)
	}
	if got := index.BindingCount(); got != 1 {
		t.Fatalf("BindingCount() = %d, want 1", got)
	}
	roles, err := index.PrincipalRoles("alice")
	if err != nil || len(roles) != 1 || roles[0] != "reader" {
		t.Fatalf("PrincipalRoles() = %v/%v, want [reader]", roles, err)
	}
	if _, err := index.Role("writer"); !errors.Is(err, impl.ErrRoleUnknown) {
		t.Fatalf("Role(deleted) = %v, want %v", err, impl.ErrRoleUnknown)
	}
	if decision, err := index.Decide("alice", "doc:write", 20); err != nil || decision.Allowed {
		t.Fatalf("Decide(deleted permission) = %+v/%v, want denied", decision, err)
	}
	if decision, err := index.Decide("alice", "doc:read", 20); err != nil || !decision.Allowed {
		t.Fatalf("Decide(kept permission) = %+v/%v, want allowed", decision, err)
	}
	stats := index.Stats()
	if stats.Deleted != 1 || stats.Roles != 1 {
		t.Fatalf("stats = %+v, want one deleted role", stats)
	}
}

func TestDecideBatchReportsEachPermission(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	mustCreateRole(t, index, "reader")
	mustGrant(t, index, "reader", "doc:read")
	mustBind(t, index, "alice", "reader", 10)

	decisions, err := index.DecideBatch("alice", []string{"doc:read", "doc:write"}, 20)
	if err != nil {
		t.Fatalf("DecideBatch() failed: %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2", len(decisions))
	}
	if decisions[0].Permission != "doc:read" || !decisions[0].Allowed || decisions[0].Role != "reader" {
		t.Fatalf("decisions[0] = %+v, want an allow for doc:read from reader", decisions[0])
	}
	if decisions[1].Permission != "doc:write" || decisions[1].Allowed || decisions[1].Role != "" {
		t.Fatalf("decisions[1] = %+v, want a deny for doc:write", decisions[1])
	}
	stats := index.Stats()
	if stats.Decisions != 2 || stats.CacheMisses != 1 || stats.CacheHits != 1 {
		t.Fatalf("stats = %+v, want two decisions with one miss and one hit", stats)
	}
}

func TestCreateRoleRejectsInvalidName(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	cases := []string{
		"",
		strings.Repeat("r", impl.MaxNameBytes+1),
		"bad role",
		"role/name",
	}
	for _, role := range cases {
		if _, err := index.CreateRole(role); !errors.Is(err, impl.ErrInvalidRole) {
			t.Fatalf("CreateRole(%q) = %v, want %v", role, err, impl.ErrInvalidRole)
		}
	}
	stats := index.Stats()
	if stats.Invalid != uint64(len(cases)) || stats.Roles != 0 {
		t.Fatalf("stats = %+v, want rejected identifiers only", stats)
	}
}

func TestGrantPermissionRejectsInvalidAndDuplicate(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	mustCreateRole(t, index, "reader")
	if _, err := index.GrantPermission("ghost", "doc:read"); !errors.Is(err, impl.ErrRoleUnknown) {
		t.Fatalf("GrantPermission(unknown role) = %v, want %v", err, impl.ErrRoleUnknown)
	}
	if _, err := index.GrantPermission("reader", "bad perm"); !errors.Is(err, impl.ErrInvalidPermission) {
		t.Fatalf("GrantPermission(bad permission) = %v, want %v", err, impl.ErrInvalidPermission)
	}
	mustGrant(t, index, "reader", "doc:read")
	if _, err := index.GrantPermission("reader", "doc:read"); !errors.Is(err, impl.ErrPermissionExists) {
		t.Fatalf("GrantPermission(duplicate) = %v, want %v", err, impl.ErrPermissionExists)
	}
	view, err := index.Role("reader")
	if err != nil || len(view.Permissions) != 1 || view.Version != 2 {
		t.Fatalf("Role() = %+v/%v, want one permission at version 2", view, err)
	}
}

func TestBindRejectsUnknownDuplicateAndInvalid(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	mustCreateRole(t, index, "reader")
	if _, err := index.Bind("alice", "ghost", 10); !errors.Is(err, impl.ErrRoleUnknown) {
		t.Fatalf("Bind(unknown role) = %v, want %v", err, impl.ErrRoleUnknown)
	}
	if _, err := index.Bind("bad principal", "reader", 10); !errors.Is(err, impl.ErrInvalidPrincipal) {
		t.Fatalf("Bind(bad principal) = %v, want %v", err, impl.ErrInvalidPrincipal)
	}
	mustBind(t, index, "alice", "reader", 10)
	if _, err := index.Bind("alice", "reader", 20); !errors.Is(err, impl.ErrBindingExists) {
		t.Fatalf("Bind(duplicate) = %v, want %v", err, impl.ErrBindingExists)
	}
	if got := index.BindingCount(); got != 1 {
		t.Fatalf("BindingCount() = %d, want 1", got)
	}
}

func TestRoleCeilingRejectsCreation(t *testing.T) {
	cfg := roleTestConfig()
	cfg.MaxRoles = 4
	index := impl.NewRoleIndex(cfg)
	for i := 1; i <= 4; i++ {
		mustCreateRole(t, index, roleName(i))
	}
	if _, err := index.CreateRole("role-05"); !errors.Is(err, impl.ErrRoleLimit) {
		t.Fatalf("CreateRole(fifth) = %v, want %v", err, impl.ErrRoleLimit)
	}
	if got := index.RoleCount(); got != 4 {
		t.Fatalf("RoleCount() = %d, want 4", got)
	}
	stats := index.Stats()
	if stats.Created != 4 || stats.Roles != 4 {
		t.Fatalf("stats = %+v, want four created roles", stats)
	}
}

func TestBindingCeilingRejectsThirdRole(t *testing.T) {
	cfg := roleTestConfig()
	cfg.MaxBindingsPerPrincipal = 2
	index := impl.NewRoleIndex(cfg)
	for i := 1; i <= 3; i++ {
		mustCreateRole(t, index, roleName(i))
	}
	mustBind(t, index, "alice", roleName(1), 10)
	mustBind(t, index, "alice", roleName(2), 11)
	if _, err := index.Bind("alice", roleName(3), 12); !errors.Is(err, impl.ErrBindingLimit) {
		t.Fatalf("Bind(third role) = %v, want %v", err, impl.ErrBindingLimit)
	}
	stamp, err := index.PrincipalStamp("alice")
	if err != nil || stamp.Roles != 2 {
		t.Fatalf("PrincipalStamp() = %+v/%v, want two roles", stamp, err)
	}
	if got := index.BindingCount(); got != 2 {
		t.Fatalf("BindingCount() = %d, want 2", got)
	}
}

func TestSnapshotRestorePreservesRolesAndEpoch(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	mustCreateRole(t, index, "reader")
	mustCreateRole(t, index, "writer")
	mustGrant(t, index, "reader", "doc:read")
	mustBind(t, index, "alice", "reader", 10)
	if decision, err := index.Decide("alice", "doc:read", 20); err != nil || !decision.Allowed {
		t.Fatalf("Decide(before snapshot) = %+v/%v, want allowed", decision, err)
	}

	snapshot, err := index.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	if _, err := index.RevokePermission("reader", "doc:read"); err != nil {
		t.Fatalf("RevokePermission() after snapshot failed: %v", err)
	}
	if _, err := index.DeleteRole("writer"); err != nil {
		t.Fatalf("DeleteRole() after snapshot failed: %v", err)
	}
	if _, err := index.Bind("alice", "writer", 30); !errors.Is(err, impl.ErrRoleUnknown) {
		t.Fatalf("Bind() to deleted role = %v, want %v", err, impl.ErrRoleUnknown)
	}

	if err := index.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := index.Epoch(); got != 4 {
		t.Fatalf("Epoch() after restore = %d, want 4", got)
	}
	if got := index.RoleCount(); got != 2 {
		t.Fatalf("RoleCount() after restore = %d, want 2", got)
	}
	if got := index.BindingCount(); got != 1 {
		t.Fatalf("BindingCount() after restore = %d, want 1", got)
	}
	decision, err := index.Decide("alice", "doc:read", 40)
	if err != nil {
		t.Fatalf("Decide() after restore failed: %v", err)
	}
	if !decision.Allowed || decision.Cached || decision.Epoch != 4 {
		t.Fatalf("Decide() after restore = %+v, want an uncached allow at epoch 4", decision)
	}
	revoked, err := index.RevokePermission("reader", "doc:read")
	if err != nil {
		t.Fatalf("RevokePermission() after restore failed: %v", err)
	}
	if revoked.Version != 3 || revoked.Permissions != 0 {
		t.Fatalf("RevokePermission() = %+v, want version 3 with no permissions", revoked)
	}
	stats := index.Stats()
	if stats.Restores != 1 || stats.Revoked != 1 {
		t.Fatalf("stats = %+v, want one restore and one revocation", stats)
	}

	if err := index.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := index.Epoch(); got != 5 {
		t.Fatalf("Epoch() after broken restore = %d, want 5", got)
	}
}

func TestConcurrentDistinctRolesGrantOnce(t *testing.T) {
	index := impl.NewRoleIndex(roleTestConfig())
	const workers = 32
	for i := 0; i < workers; i++ {
		mustCreateRole(t, index, roleName(i))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := index.GrantPermission(roleName(i), fmt.Sprintf("perm:%02d", i)); err != nil {
				errs <- fmt.Errorf("GrantPermission(%q): %w", roleName(i), err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent grants failed: %v", failed, <-errs)
	}

	stats := index.Stats()
	if stats.Created != workers || stats.Granted != workers || stats.Roles != workers {
		t.Fatalf("stats = %+v, want %d roles each with one grant", stats, workers)
	}
	for i := 0; i < workers; i++ {
		view, err := index.Role(roleName(i))
		if err != nil {
			t.Fatalf("Role(%q) failed: %v", roleName(i), err)
		}
		if view.Version != 2 || len(view.Permissions) != 1 || view.Permissions[0] != fmt.Sprintf("perm:%02d", i) {
			t.Fatalf("Role(%q) = %+v, want version 2 with its own permission", roleName(i), view)
		}
	}
}
