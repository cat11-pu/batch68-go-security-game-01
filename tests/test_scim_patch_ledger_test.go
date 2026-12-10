package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-scim-patch-ledger"
)

func scimTestConfig(maxResources, maxPerDepartment, retainPatches int) impl.Config {
	return impl.Config{
		MaxResources:     maxResources,
		MaxPerDepartment: maxPerDepartment,
		RetainPatches:    retainPatches,
	}
}

func mustRegisterResource(t *testing.T, ledger *impl.SCIMPatchLedger, id, externalID, userName, department string, active bool) impl.ResourceView {
	t.Helper()
	view, err := ledger.Register(impl.Resource{
		ID:          id,
		ExternalID:  externalID,
		UserName:    userName,
		DisplayName: userName,
		Department:  department,
		Active:      active,
	})
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", id, err)
	}
	return view
}

func mustApplySCIMPatch(t *testing.T, ledger *impl.SCIMPatchLedger, id string, expectedVersion uint64, ops ...impl.PatchOp) impl.PatchResult {
	t.Helper()
	result, err := ledger.ApplyPatch(id, expectedVersion, ops)
	if err != nil {
		t.Fatalf("ApplyPatch(%q, %d) failed: %v", id, expectedVersion, err)
	}
	return result
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(impl.Config{})
	want := impl.Config{
		MaxResources:     500000,
		MaxPerDepartment: 100000,
		RetainPatches:    8192,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Capacity(); got != impl.DefaultMaxResources {
		t.Fatalf("Capacity() = %d, want %d", got, impl.DefaultMaxResources)
	}
	if err := ledger.Configure(scimTestConfig(64, 32, 16)); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestConfigureRejectsMalformedBounds(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 8))
	cases := []impl.Config{
		scimTestConfig(0, 8, 8),
		scimTestConfig(16, 0, 8),
		scimTestConfig(16, 8, 0),
		scimTestConfig(impl.MaxResourceCeiling+1, 8, 8),
		scimTestConfig(16, impl.MaxDepartmentCeiling+1, 8),
		scimTestConfig(16, 8, impl.MaxRetainPatches+1),
	}
	for _, cfg := range cases {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) = %v, want %v", cfg, err, impl.ErrBadConfig)
		}
	}
}

func TestConfigureRejectsResourceCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(8, 8, 8))
	for i := 1; i <= 3; i++ {
		mustRegisterResource(t, ledger, fmt.Sprintf("user-%d", i), fmt.Sprintf("ext-%d", i), fmt.Sprintf("name-%d", i), "eng", true)
	}
	if err := ledger.Configure(scimTestConfig(2, 8, 8)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below usage) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
	if got := ledger.Capacity(); got != 8 {
		t.Fatalf("Capacity() after rejected Configure = %d, want the original 8", got)
	}
}

func TestRegisterIndexesNewResource(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 16))
	view := mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)

	if view.ID != "user-1" || view.ExternalID != "ext-1" || view.UserName != "alice" || view.Department != "eng" || !view.Active {
		t.Fatalf("registered view = %+v, want the submitted fields", view)
	}
	if view.Version != 1 || view.LastPatch != 0 {
		t.Fatalf("registered view version = %d, last patch = %d, want version 1 and no patch", view.Version, view.LastPatch)
	}
	if got, err := ledger.Get("user-1"); err != nil || got != view {
		t.Fatalf("Get() = %+v/%v, want %+v", got, err, view)
	}
	if got, err := ledger.FindByExternalID("ext-1"); err != nil || got.ID != "user-1" {
		t.Fatalf("FindByExternalID() = %+v/%v, want user-1", got, err)
	}
	if got, err := ledger.FindByUserName("alice"); err != nil || got.ID != "user-1" {
		t.Fatalf("FindByUserName() = %+v/%v, want user-1", got, err)
	}
	list, err := ledger.ListByDepartment("eng", 5)
	if err != nil {
		t.Fatalf("ListByDepartment() failed: %v", err)
	}
	if len(list) != 1 || list[0].ID != "user-1" {
		t.Fatalf("ListByDepartment() = %+v, want user-1", list)
	}
	stats := ledger.Stats()
	if stats.Registered != 1 || stats.Live != 1 || stats.Active != 1 || stats.Patches != 0 || stats.Capacity != 16 {
		t.Fatalf("stats = %+v, want one active resource and no patches", stats)
	}
}

func TestApplyPatchAdvancesVersionAndIndexes(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 16))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)

	result := mustApplySCIMPatch(t, ledger, "user-1", 1,
		impl.PatchOp{Path: impl.PathUserName, Value: "alice-2"},
		impl.PatchOp{Path: impl.PathDepartment, Value: "ops"},
	)
	if result.View.Version != 2 || result.View.UserName != "alice-2" || result.View.Department != "ops" || result.View.LastPatch != 1 {
		t.Fatalf("patched view = %+v, want version 2 in department ops", result.View)
	}
	if result.Entry.Sequence != 1 || result.Entry.ResourceID != "user-1" || result.Entry.Version != 2 || result.Entry.Operation != impl.OperationPatch {
		t.Fatalf("patch entry = %+v, want sequence 1 for user-1 at version 2", result.Entry)
	}
	if len(result.Changed) != 2 || result.Changed[0] != impl.PathUserName || result.Changed[1] != impl.PathDepartment {
		t.Fatalf("changed = %v, want the two applied paths in order", result.Changed)
	}
	if result.RetiredPatches != 0 {
		t.Fatalf("retired patches = %d, want 0", result.RetiredPatches)
	}

	if _, err := ledger.FindByUserName("alice"); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("FindByUserName(old) = %v, want %v", err, impl.ErrResourceUnknown)
	}
	if got, err := ledger.FindByUserName("alice-2"); err != nil || got.ID != "user-1" {
		t.Fatalf("FindByUserName(new) = %+v/%v, want user-1", got, err)
	}
	if list, err := ledger.ListByDepartment("eng", 5); err != nil || len(list) != 0 {
		t.Fatalf("ListByDepartment(eng) = %+v/%v, want empty", list, err)
	}
	if list, err := ledger.ListByDepartment("ops", 5); err != nil || len(list) != 1 || list[0].ID != "user-1" {
		t.Fatalf("ListByDepartment(ops) = %+v/%v, want user-1", list, err)
	}

	stats := ledger.Stats()
	if stats.Patched != 1 || stats.Live != 1 || stats.Patches != 1 || stats.LatestSequence != 1 {
		t.Fatalf("stats = %+v, want one patch at sequence 1", stats)
	}
}

func TestApplyPatchRejectsStaleVersion(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 16))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)
	mustApplySCIMPatch(t, ledger, "user-1", 1, impl.PatchOp{Path: impl.PathDisplayName, Value: "first"})

	if _, err := ledger.ApplyPatch("user-1", 1, []impl.PatchOp{{Path: impl.PathDisplayName, Value: "second"}}); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("ApplyPatch(stale version) = %v, want %v", err, impl.ErrVersionConflict)
	}
	view, err := ledger.Get("user-1")
	if err != nil {
		t.Fatalf("Get() failed: %v", err)
	}
	if view.Version != 2 || view.DisplayName != "first" || view.LastPatch != 1 {
		t.Fatalf("view after rejected patch = %+v, want version 2 with the first display name", view)
	}
	if count := ledger.PatchCount(); count != 1 {
		t.Fatalf("PatchCount() = %d, want the rejected patch not recorded", count)
	}
}

func TestApplyPatchRejectsMalformedOps(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 16))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)

	cases := [][]impl.PatchOp{
		nil,
		{},
		{{Path: "nickname", Value: "al"}},
		{{Path: impl.PathUserName, Value: "a"}, {Path: impl.PathUserName, Value: "b"}},
		{{Path: impl.PathActive, Value: "maybe"}},
		{{Path: impl.PathDepartment, Value: ""}},
		{{Path: impl.PathUserName, Value: ""}},
	}
	for _, ops := range cases {
		if _, err := ledger.ApplyPatch("user-1", 1, ops); !errors.Is(err, impl.ErrInvalidPatch) {
			t.Fatalf("ApplyPatch(%+v) = %v, want %v", ops, err, impl.ErrInvalidPatch)
		}
	}
	if got := ledger.PatchCount(); got != 0 {
		t.Fatalf("PatchCount() = %d, want the rejected patches not recorded", got)
	}
}

func TestDeactivateAndReactivateOperations(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 16))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)

	off := mustDeactivate(t, ledger, "user-1", 1)
	if off.View.Active || off.View.Version != 2 || off.Entry.Operation != impl.OperationDeactivate || off.Entry.Paths != nil {
		t.Fatalf("Deactivate() = %+v, want inactive version 2 with a state-only entry", off)
	}
	if _, err := ledger.Deactivate("user-1", 2); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("Deactivate(inactive) = %v, want %v", err, impl.ErrInvalidState)
	}
	on := mustReactivate(t, ledger, "user-1", 2)
	if !on.View.Active || on.View.Version != 3 || on.Entry.Operation != impl.OperationReactivate {
		t.Fatalf("Reactivate() = %+v, want active version 3", on)
	}
	if _, err := ledger.Reactivate("user-1", 3); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("Reactivate(active) = %v, want %v", err, impl.ErrInvalidState)
	}
	stats := ledger.Stats()
	if stats.Deactivated != 1 || stats.Reactivated != 1 || stats.Patched != 0 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one deactivation and one reactivation", stats)
	}
}

func TestMoveDepartmentUpdatesBothBuckets(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 4, 16))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)

	result := mustMove(t, ledger, "user-1", 1, "ops")
	if result.View.Department != "ops" || result.View.Version != 2 || result.Entry.Operation != impl.OperationMove {
		t.Fatalf("MoveDepartment() = %+v, want department ops at version 2", result)
	}
	if list, err := ledger.ListByDepartment("eng", 5); err != nil || len(list) != 0 {
		t.Fatalf("ListByDepartment(eng) = %+v/%v, want empty", list, err)
	}
	if list, err := ledger.ListByDepartment("ops", 5); err != nil || len(list) != 1 || list[0].ID != "user-1" {
		t.Fatalf("ListByDepartment(ops) = %+v/%v, want user-1", list, err)
	}
	if _, err := ledger.MoveDepartment("user-1", 2, "ops"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("MoveDepartment(same) = %v, want %v", err, impl.ErrInvalidState)
	}
	stats := ledger.Stats()
	if stats.Moved != 1 || stats.Patched != 0 {
		t.Fatalf("stats = %+v, want one move", stats)
	}
}

func TestDuplicateIdentityAndUnknownLookups(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 16))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)

	if _, err := ledger.Register(impl.Resource{ID: "user-1", ExternalID: "ext-2", UserName: "bob", Department: "eng", Active: true}); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("Register(reused id) = %v, want %v", err, impl.ErrResourceExists)
	}
	if _, err := ledger.Register(impl.Resource{ID: "user-2", ExternalID: "ext-1", UserName: "bob", Department: "eng", Active: true}); !errors.Is(err, impl.ErrDuplicateIdentity) {
		t.Fatalf("Register(reused external id) = %v, want %v", err, impl.ErrDuplicateIdentity)
	}
	if _, err := ledger.Register(impl.Resource{ID: "user-3", ExternalID: "ext-3", UserName: "alice", Department: "eng", Active: true}); !errors.Is(err, impl.ErrDuplicateIdentity) {
		t.Fatalf("Register(reused user name) = %v, want %v", err, impl.ErrDuplicateIdentity)
	}

	if _, err := ledger.Get("user-9"); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("Get(unknown) = %v, want %v", err, impl.ErrResourceUnknown)
	}
	if _, err := ledger.FindByExternalID("ext-9"); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("FindByExternalID(unknown) = %v, want %v", err, impl.ErrResourceUnknown)
	}
	if _, err := ledger.FindByUserName("nobody"); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("FindByUserName(unknown) = %v, want %v", err, impl.ErrResourceUnknown)
	}
	if _, err := ledger.Version("user-9"); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("Version(unknown) = %v, want %v", err, impl.ErrResourceUnknown)
	}
	if _, err := ledger.PatchHistory("user-9", 5); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("PatchHistory(unknown) = %v, want %v", err, impl.ErrResourceUnknown)
	}
	if count := ledger.LiveCount(); count != 1 {
		t.Fatalf("LiveCount() = %d, want the rejected registrations not recorded", count)
	}
	stats := ledger.Stats()
	if stats.Live != 1 || stats.Registered != 1 || stats.Rejected != 8 {
		t.Fatalf("stats = %+v, want one registered resource and eight rejections", stats)
	}
}

func TestPatchHistoryRetentionDropsOldest(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 2))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)

	for i := 1; i <= 5; i++ {
		result := mustApplySCIMPatch(t, ledger, "user-1", uint64(i), impl.PatchOp{Path: impl.PathDisplayName, Value: fmt.Sprintf("display-%d", i)})
		wantRetired := 0
		if i >= 3 {
			wantRetired = 1
		}
		if result.RetiredPatches != wantRetired {
			t.Fatalf("patch %d retired %d entries, want %d", i, result.RetiredPatches, wantRetired)
		}
	}
	if count := ledger.PatchCount(); count != 2 {
		t.Fatalf("PatchCount() = %d, want the retention window of 2", count)
	}
	history, err := ledger.PatchHistory("user-1", 10)
	if err != nil {
		t.Fatalf("PatchHistory() failed: %v", err)
	}
	if len(history) != 2 || history[0].Sequence != 5 || history[1].Sequence != 4 {
		t.Fatalf("PatchHistory() = %+v, want sequences 5 and 4 newest first", history)
	}
	if _, err := ledger.PatchBySequence(3); !errors.Is(err, impl.ErrPatchUnknown) {
		t.Fatalf("PatchBySequence(3) = %v, want %v", err, impl.ErrPatchUnknown)
	}
	if _, err := ledger.PatchBySequence(4); err != nil {
		t.Fatalf("PatchBySequence(4) failed: %v", err)
	}
	recent, err := ledger.RecentPatches(10)
	if err != nil || len(recent) != 2 || recent[0].Sequence != 5 {
		t.Fatalf("RecentPatches() = %+v/%v, want the two retained entries newest first", recent, err)
	}
	stats := ledger.Stats()
	if stats.RetiredPatches != 3 || stats.Patches != 2 || stats.LatestSequence != 5 {
		t.Fatalf("stats = %+v, want three retired entries and sequence 5", stats)
	}
}

func TestRegistrationQuotasEnforced(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(2, 3, 8))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)
	mustRegisterResource(t, ledger, "user-2", "ext-2", "bob", "eng", true)
	if _, err := ledger.Register(impl.Resource{ID: "user-3", ExternalID: "ext-3", UserName: "carol", Department: "ops", Active: true}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("Register(over total ceiling) = %v, want %v", err, impl.ErrQuotaExceeded)
	}

	departmentLedger := impl.NewSCIMPatchLedger(scimTestConfig(4, 1, 8))
	mustRegisterResource(t, departmentLedger, "user-1", "ext-1", "alice", "eng", true)
	if _, err := departmentLedger.Register(impl.Resource{ID: "user-2", ExternalID: "ext-2", UserName: "bob", Department: "eng", Active: true}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("Register(over department ceiling) = %v, want %v", err, impl.ErrQuotaExceeded)
	}
	if _, err := departmentLedger.Register(impl.Resource{ID: "user-3", ExternalID: "ext-3", UserName: "carol", Department: "ops", Active: true}); err != nil {
		t.Fatalf("Register(other department) failed: %v", err)
	}

	stats := ledger.Stats()
	if stats.Live != 2 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two live resources and one rejection", stats)
	}
}

func TestSnapshotRestorePreservesResourceLedger(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(8, 4, 8))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)
	mustApplySCIMPatch(t, ledger, "user-1", 1, impl.PatchOp{Path: impl.PathDisplayName, Value: "snapshot-name"})
	mustRegisterResource(t, ledger, "user-2", "ext-2", "bob", "eng", true)

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustApplySCIMPatch(t, ledger, "user-1", 2, impl.PatchOp{Path: impl.PathDisplayName, Value: "after-snapshot"})
	mustRegisterResource(t, ledger, "user-3", "ext-3", "carol", "ops", false)
	mustDeactivate(t, ledger, "user-2", 1)

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	view, err := ledger.Get("user-1")
	if err != nil || view.Version != 2 || view.DisplayName != "snapshot-name" || view.LastPatch != 1 {
		t.Fatalf("Get() after restore = %+v/%v, want the snapshot version 2", view, err)
	}
	if _, err := ledger.Get("user-3"); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("Get(post-snapshot resource) = %v, want %v", err, impl.ErrResourceUnknown)
	}
	if got := ledger.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() after restore = %d, want 2", got)
	}
	if got := ledger.PatchCount(); got != 1 {
		t.Fatalf("PatchCount() after restore = %d, want 1", got)
	}
	if got := ledger.ActiveCount(); got != 2 {
		t.Fatalf("ActiveCount() after restore = %d, want 2", got)
	}
	if _, err := ledger.PatchBySequence(2); !errors.Is(err, impl.ErrPatchUnknown) {
		t.Fatalf("PatchBySequence(post-snapshot) = %v, want %v", err, impl.ErrPatchUnknown)
	}

	next := mustApplySCIMPatch(t, ledger, "user-1", 2, impl.PatchOp{Path: impl.PathDisplayName, Value: "resumed"})
	if next.View.Version != 3 || next.Entry.Sequence != 2 {
		t.Fatalf("patch after restore = %+v, want version 3 at sequence 2", next)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if kept, err := ledger.Get("user-1"); err != nil || kept.Version != 3 {
		t.Fatalf("Get() after broken restore = %+v/%v, want the state kept", kept, err)
	}
}

func TestConcurrentDistinctResourcesPatchIndependently(t *testing.T) {
	const workers = 16
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(64, 64, 64))
	for i := 1; i <= workers; i++ {
		mustRegisterResource(t, ledger, fmt.Sprintf("user-%02d", i), fmt.Sprintf("ext-%02d", i), fmt.Sprintf("name-%02d", i), "eng", true)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 1; i <= workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("user-%02d", i)
			if _, err := ledger.ApplyPatch(id, 1, []impl.PatchOp{{Path: impl.PathDisplayName, Value: fmt.Sprintf("worker-%02d", i)}}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent patches failed: %v", failed, <-errs)
	}

	sequences := make(map[uint64]struct{}, workers)
	for i := 1; i <= workers; i++ {
		view, err := ledger.Get(fmt.Sprintf("user-%02d", i))
		if err != nil {
			t.Fatalf("Get() failed: %v", err)
		}
		if view.Version != 2 || view.DisplayName != fmt.Sprintf("worker-%02d", i) {
			t.Fatalf("view = %+v, want version 2 with the worker display name", view)
		}
		sequences[view.LastPatch] = struct{}{}
	}
	if len(sequences) != workers {
		t.Fatalf("distinct patch sequences = %d, want %d", len(sequences), workers)
	}
	stats := ledger.Stats()
	if stats.Patched != workers || stats.Patches != workers || stats.LatestSequence != workers || stats.Live != workers {
		t.Fatalf("stats = %+v, want %d patches", stats, workers)
	}
}

func TestPatchSequenceLookups(t *testing.T) {
	ledger := impl.NewSCIMPatchLedger(scimTestConfig(16, 8, 16))
	mustRegisterResource(t, ledger, "user-1", "ext-1", "alice", "eng", true)
	mustRegisterResource(t, ledger, "user-2", "ext-2", "bob", "eng", true)
	mustApplySCIMPatch(t, ledger, "user-1", 1, impl.PatchOp{Path: impl.PathDisplayName, Value: "a1"})
	mustApplySCIMPatch(t, ledger, "user-1", 2, impl.PatchOp{Path: impl.PathDisplayName, Value: "a2"})
	mustApplySCIMPatch(t, ledger, "user-2", 1, impl.PatchOp{Path: impl.PathDisplayName, Value: "b1"})

	entry, err := ledger.PatchBySequence(1)
	if err != nil || entry.ResourceID != "user-1" || entry.Sequence != 1 {
		t.Fatalf("PatchBySequence(1) = %+v/%v, want the first user-1 patch", entry, err)
	}
	if got := ledger.LatestSequence(); got != 3 {
		t.Fatalf("LatestSequence() = %d, want 3", got)
	}
	recent, err := ledger.RecentPatches(2)
	if err != nil {
		t.Fatalf("RecentPatches(2) failed: %v", err)
	}
	if len(recent) != 2 || recent[0].Sequence != 3 || recent[0].ResourceID != "user-2" || recent[1].Sequence != 2 {
		t.Fatalf("RecentPatches(2) = %+v, want sequences 3 and 2 newest first", recent)
	}
	if empty, err := ledger.RecentPatches(0); err != nil || len(empty) != 0 {
		t.Fatalf("RecentPatches(0) = %+v/%v, want empty", empty, err)
	}
}

func mustDeactivate(t *testing.T, ledger *impl.SCIMPatchLedger, id string, expectedVersion uint64) impl.PatchResult {
	t.Helper()
	result, err := ledger.Deactivate(id, expectedVersion)
	if err != nil {
		t.Fatalf("Deactivate(%q, %d) failed: %v", id, expectedVersion, err)
	}
	return result
}

func mustReactivate(t *testing.T, ledger *impl.SCIMPatchLedger, id string, expectedVersion uint64) impl.PatchResult {
	t.Helper()
	result, err := ledger.Reactivate(id, expectedVersion)
	if err != nil {
		t.Fatalf("Reactivate(%q, %d) failed: %v", id, expectedVersion, err)
	}
	return result
}

func mustMove(t *testing.T, ledger *impl.SCIMPatchLedger, id string, expectedVersion uint64, department string) impl.PatchResult {
	t.Helper()
	result, err := ledger.MoveDepartment(id, expectedVersion, department)
	if err != nil {
		t.Fatalf("MoveDepartment(%q, %d, %q) failed: %v", id, expectedVersion, department, err)
	}
	return result
}
