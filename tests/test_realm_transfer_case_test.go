package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-other-03"
)

func transferConfig() impl.TransferConfig {
	return impl.TransferConfig{
		PerRealmQuota:    3,
		CarryCurrencyCap: 1000,
		CooldownFrames:   10,
		MaxCases:         8,
		MaxRealms:        4,
		MaxQualifyItems:  5,
		MinRank:          10,
	}
}

func sourceRealm() impl.RealmSpec {
	return impl.RealmSpec{
		RealmID:   "src",
		Name:      "Source",
		RoleSlots: 4,
		Roles:     []impl.RoleSeed{{RoleID: "r1", Name: "Hero"}, {RoleID: "r2", Name: "Mage"}},
	}
}

func targetRealm() impl.RealmSpec {
	return impl.RealmSpec{RealmID: "dst", Name: "Target", RoleSlots: 4}
}

func newTransfer() *impl.RealmTransferCase {
	return impl.NewRealmTransferCase(transferConfig())
}

func mustRealm(t *testing.T, m *impl.RealmTransferCase, spec impl.RealmSpec) {
	t.Helper()
	if err := m.RegisterRealm(spec); err != nil {
		t.Fatalf("RegisterRealm(%s) failed: %v", spec.RealmID, err)
	}
}

func setupTransfer(t *testing.T) *impl.RealmTransferCase {
	t.Helper()
	m := newTransfer()
	mustRealm(t, m, sourceRealm())
	mustRealm(t, m, targetRealm())
	return m
}

func transferRequest(caseID, roleID, roleName string) impl.TransferRequest {
	return impl.TransferRequest{
		CaseID:      caseID,
		AccountID:   "acct",
		SourceRealm: "src",
		TargetRealm: "dst",
		RoleName:    roleName,
		Profile: impl.RoleProfile{
			RoleID:     roleID,
			Name:       roleName,
			Realm:      "src",
			Rank:       20,
			Currency:   100,
			Items:      []string{"sword", "bound-ring"},
			BoundItems: []string{"bound-ring"},
		},
	}
}

func mustSubmit(t *testing.T, m *impl.RealmTransferCase, req impl.TransferRequest) impl.CaseInfo {
	t.Helper()
	info, err := m.Submit(req)
	if err != nil {
		t.Fatalf("Submit(%s) failed: %v", req.CaseID, err)
	}
	return info
}

func mustWorkCase(t *testing.T, m *impl.RealmTransferCase, req impl.TransferRequest) impl.CaseInfo {
	t.Helper()
	info := mustSubmit(t, m, req)
	result, err := m.Qualify(req.CaseID)
	if err != nil {
		t.Fatalf("Qualify(%s) failed: %v", req.CaseID, err)
	}
	if !result.Passed {
		t.Fatalf("Qualify(%s) failed item %q", req.CaseID, result.FailedItem)
	}
	if err := m.ReserveQuota(req.CaseID); err != nil {
		t.Fatalf("ReserveQuota(%s) failed: %v", req.CaseID, err)
	}
	if err := m.LockRole(req.CaseID); err != nil {
		t.Fatalf("LockRole(%s) failed: %v", req.CaseID, err)
	}
	return info
}

func TestTransferConfigValidation(t *testing.T) {
	base := transferConfig()
	bad := []impl.TransferConfig{base, base, base, base, base, base}
	bad[0].PerRealmQuota = 0
	bad[1].CarryCurrencyCap = 0
	bad[2].CooldownFrames = 0
	bad[3].MaxCases = 0
	bad[4].MaxRealms = 0
	bad[5].MinRank = -1
	for i, cfg := range bad {
		m := impl.NewRealmTransferCase(cfg)
		err := m.RegisterRealm(sourceRealm())
		if err == nil {
			err = m.RegisterRealm(targetRealm())
		}
		if err == nil {
			_, err = m.Submit(transferRequest("c1", "r1", "Hero"))
		}
		if !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d config %+v error = %v, want ErrInvalidConfig", i, cfg, err)
		}
	}
}

func TestRealmRegistrationValidation(t *testing.T) {
	m := newTransfer()
	bad := []struct {
		spec impl.RealmSpec
		want error
	}{
		{impl.RealmSpec{RealmID: "", Name: "Source", RoleSlots: 1}, impl.ErrInvalidRequest},
		{impl.RealmSpec{RealmID: "src", Name: "", RoleSlots: 1}, impl.ErrInvalidRequest},
		{impl.RealmSpec{RealmID: "src", Name: "Source", RoleSlots: -1}, impl.ErrInvalidRequest},
		{impl.RealmSpec{RealmID: "src", Name: "Source", RoleSlots: 1, Roles: []impl.RoleSeed{{RoleID: "r1", Name: "Hero"}, {RoleID: "r1", Name: "Mage"}}}, impl.ErrDuplicateRole},
		{impl.RealmSpec{RealmID: "src", Name: "Source", RoleSlots: 1, Roles: []impl.RoleSeed{{RoleID: "r1", Name: "Hero"}, {RoleID: "r2", Name: "hero"}}}, impl.ErrDuplicateRole},
	}
	for i, tc := range bad {
		if err := m.RegisterRealm(tc.spec); !errors.Is(err, tc.want) {
			t.Fatalf("case %d error = %v, want %v", i, err, tc.want)
		}
	}
	mustRealm(t, m, sourceRealm())
	if err := m.RegisterRealm(sourceRealm()); !errors.Is(err, impl.ErrDuplicateRealm) {
		t.Fatalf("duplicate realm error = %v, want ErrDuplicateRealm", err)
	}
}

func TestSubmitValidation(t *testing.T) {
	m := setupTransfer(t)
	self := transferRequest("c1", "r1", "Hero")
	self.TargetRealm = "src"
	if _, err := m.Submit(self); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self transfer error = %v, want ErrInvalidRequest", err)
	}
	unknown := transferRequest("c2", "r1", "Hero")
	unknown.TargetRealm = "nowhere"
	if _, err := m.Submit(unknown); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown target error = %v, want ErrInvalidRequest", err)
	}
	missing := transferRequest("c3", "r9", "Hero")
	if _, err := m.Submit(missing); !errors.Is(err, impl.ErrRoleNotFound) {
		t.Fatalf("missing role error = %v, want ErrRoleNotFound", err)
	}
	noAccount := transferRequest("c4", "r1", "Hero")
	noAccount.AccountID = ""
	if _, err := m.Submit(noAccount); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing account error = %v, want ErrInvalidRequest", err)
	}
}

func TestNameCollisionRejectedBeforeLock(t *testing.T) {
	m := newTransfer()
	mustRealm(t, m, sourceRealm())
	occupied := targetRealm()
	occupied.Roles = []impl.RoleSeed{{RoleID: "t1", Name: "Hero"}}
	mustRealm(t, m, occupied)
	req := transferRequest("c1", "r1", "hero")
	if _, err := m.Submit(req); !errors.Is(err, impl.ErrNameOccupied) {
		t.Fatalf("name collision error = %v, want ErrNameOccupied", err)
	}
	quota, err := m.Quota("dst")
	if err != nil {
		t.Fatalf("Quota failed: %v", err)
	}
	if quota.Used != 0 {
		t.Fatalf("used = %d, want 0 before any reservation", quota.Used)
	}
	role, err := m.RoleState("src", "r1")
	if err != nil {
		t.Fatalf("RoleState failed: %v", err)
	}
	if !role.Writable {
		t.Fatal("source role must stay writable after a name collision")
	}
	if got := m.Stats().NameRejected; got != 1 {
		t.Fatalf("name rejected = %d, want 1", got)
	}
}

func TestQualificationFailureLeavesQuota(t *testing.T) {
	m := setupTransfer(t)
	req := transferRequest("c1", "r1", "Hero")
	req.Profile.Rank = 5
	mustSubmit(t, m, req)
	result, err := m.Qualify("c1")
	if err != nil {
		t.Fatalf("Qualify failed: %v", err)
	}
	if result.Passed || result.FailedItem != impl.QualifyRank {
		t.Fatalf("result = %+v, want the rank item to fail", result)
	}
	if err := m.ReserveQuota("c1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("ReserveQuota error = %v, want ErrInvalidRequest", err)
	}
	quota, err := m.Quota("dst")
	if err != nil {
		t.Fatalf("Quota failed: %v", err)
	}
	if quota.Used != 0 {
		t.Fatalf("used = %d, want 0", quota.Used)
	}
}

func TestCarryCurrencyCap(t *testing.T) {
	m := setupTransfer(t)
	req := transferRequest("c1", "r1", "Hero")
	req.Profile.Currency = 2000
	mustSubmit(t, m, req)
	result, err := m.Qualify("c1")
	if err != nil {
		t.Fatalf("Qualify failed: %v", err)
	}
	if result.Passed || result.FailedItem != impl.QualifyCarry {
		t.Fatalf("result = %+v, want the carry item to fail", result)
	}
	quota, err := m.Quota("dst")
	if err != nil {
		t.Fatalf("Quota failed: %v", err)
	}
	if quota.Used != 0 {
		t.Fatalf("used = %d, want 0", quota.Used)
	}
}

func TestSuccessfulTransfer(t *testing.T) {
	m := setupTransfer(t)
	if err := m.AdvanceFrame(5); err != nil {
		t.Fatalf("AdvanceFrame failed: %v", err)
	}
	req := transferRequest("c1", "r1", "Hero")
	mustWorkCase(t, m, req)
	info, err := m.Commit("c1")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if info.State != impl.CaseCommitted {
		t.Fatalf("state = %q, want committed", info.State)
	}
	source, err := m.RoleState("src", "r1")
	if err != nil {
		t.Fatalf("RoleState(src) failed: %v", err)
	}
	if source.Writable || !source.Transferred {
		t.Fatalf("source role = %+v, want read-only and transferred", source)
	}
	if source.CooldownUntil != 15 {
		t.Fatalf("cooldown = %d, want 15", source.CooldownUntil)
	}
	created, err := m.RoleState("dst", "r1")
	if err != nil {
		t.Fatalf("RoleState(dst) failed: %v", err)
	}
	if created.Name != "Hero" || !created.Writable {
		t.Fatalf("target role = %+v, want a writable Hero", created)
	}
	if got := m.Stats().Committed; got != 1 {
		t.Fatalf("committed = %d, want 1", got)
	}
}

func TestBoundItemsNotCarried(t *testing.T) {
	m := setupTransfer(t)
	req := transferRequest("c1", "r1", "Hero")
	mustWorkCase(t, m, req)
	info, err := m.Commit("c1")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if len(info.CarriedItems) != 1 || info.CarriedItems[0] != "sword" {
		t.Fatalf("carried items = %v, want only sword", info.CarriedItems)
	}
	for _, item := range info.CarriedItems {
		if item == "bound-ring" {
			t.Fatal("bound item must not be carried")
		}
	}
}

func TestRewriteFaultRollsBack(t *testing.T) {
	m := setupTransfer(t)
	req := transferRequest("c1", "r1", "Hero")
	mustWorkCase(t, m, req)
	if err := m.InjectFault("c1", "rewrite"); err != nil {
		t.Fatalf("InjectFault failed: %v", err)
	}
	if _, err := m.Commit("c1"); !errors.Is(err, impl.ErrStageFailed) {
		t.Fatalf("Commit error = %v, want ErrStageFailed", err)
	}
	info, err := m.Case("c1")
	if err != nil {
		t.Fatalf("Case failed: %v", err)
	}
	if info.State != impl.CaseRolledBack {
		t.Fatalf("state = %q, want rolled_back", info.State)
	}
	source, err := m.RoleState("src", "r1")
	if err != nil {
		t.Fatalf("RoleState(src) failed: %v", err)
	}
	if !source.Writable {
		t.Fatal("source role must become writable again after rollback")
	}
	if _, err := m.RoleState("dst", "r1"); !errors.Is(err, impl.ErrRoleNotFound) {
		t.Fatalf("target role error = %v, want ErrRoleNotFound after rollback", err)
	}
	quota, err := m.Quota("dst")
	if err != nil {
		t.Fatalf("Quota failed: %v", err)
	}
	if quota.Used != 0 {
		t.Fatalf("used = %d, want the reservation released", quota.Used)
	}
	if got := m.Stats().RolledBack; got != 1 {
		t.Fatalf("rolled back = %d, want 1", got)
	}
}

func TestTargetQuotaCap(t *testing.T) {
	cfg := transferConfig()
	cfg.PerRealmQuota = 1
	m := impl.NewRealmTransferCase(cfg)
	mustRealm(t, m, sourceRealm())
	mustRealm(t, m, targetRealm())
	first := transferRequest("c1", "r1", "Hero")
	second := transferRequest("c2", "r2", "Mage")
	mustSubmit(t, m, first)
	mustSubmit(t, m, second)
	for _, id := range []string{"c1", "c2"} {
		result, err := m.Qualify(id)
		if err != nil {
			t.Fatalf("Qualify(%s) failed: %v", id, err)
		}
		if !result.Passed {
			t.Fatalf("Qualify(%s) failed item %q", id, result.FailedItem)
		}
	}
	if err := m.ReserveQuota("c1"); err != nil {
		t.Fatalf("ReserveQuota(c1) failed: %v", err)
	}
	if err := m.ReserveQuota("c2"); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("ReserveQuota(c2) error = %v, want ErrQuotaExhausted", err)
	}
	if got := m.Stats().QuotaRejected; got != 1 {
		t.Fatalf("quota rejected = %d, want 1", got)
	}
}

func TestCooldownBlocksResubmit(t *testing.T) {
	m := setupTransfer(t)
	if err := m.AdvanceFrame(5); err != nil {
		t.Fatalf("AdvanceFrame failed: %v", err)
	}
	req := transferRequest("c1", "r1", "Hero")
	mustWorkCase(t, m, req)
	if _, err := m.Commit("c1"); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if err := m.AdvanceFrame(6); err != nil {
		t.Fatalf("AdvanceFrame failed: %v", err)
	}
	again := transferRequest("c2", "r1", "Hero")
	if _, err := m.Submit(again); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("cooldown error = %v, want ErrCooldown", err)
	}
	if got := m.Stats().CooldownRejected; got != 1 {
		t.Fatalf("cooldown rejected = %d, want 1", got)
	}
}

func TestRoleLockedReadOnly(t *testing.T) {
	m := setupTransfer(t)
	req := transferRequest("c1", "r1", "Hero")
	mustSubmit(t, m, req)
	if _, err := m.Qualify("c1"); err != nil {
		t.Fatalf("Qualify failed: %v", err)
	}
	if err := m.ReserveQuota("c1"); err != nil {
		t.Fatalf("ReserveQuota failed: %v", err)
	}
	if err := m.LockRole("c1"); err != nil {
		t.Fatalf("LockRole failed: %v", err)
	}
	role, err := m.RoleState("src", "r1")
	if err != nil {
		t.Fatalf("RoleState failed: %v", err)
	}
	if role.Writable {
		t.Fatal("locked role must be read-only")
	}
	if err := m.LockRole("c1"); !errors.Is(err, impl.ErrRoleLocked) {
		t.Fatalf("second LockRole error = %v, want ErrRoleLocked", err)
	}
	info, err := m.Case("c1")
	if err != nil {
		t.Fatalf("Case failed: %v", err)
	}
	if info.LockGeneration != 1 {
		t.Fatalf("lock generation = %d, want 1", info.LockGeneration)
	}
}

func TestConcurrentSubmitSameRole(t *testing.T) {
	m := setupTransfer(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			req := transferRequest([]string{"c1", "c2"}[index], "r1", "Hero")
			_, err := m.Submit(req)
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, impl.ErrCaseExists) {
			t.Fatalf("concurrent error = %v, want ErrCaseExists", err)
		}
	}
	if success != 1 {
		t.Fatalf("successes = %d, want exactly 1", success)
	}
}

func TestTransferSnapshotRestore(t *testing.T) {
	cfg := transferConfig()
	first := impl.NewRealmTransferCase(cfg)
	if err := first.RegisterRealm(sourceRealm()); err != nil {
		t.Fatalf("RegisterRealm(src) failed: %v", err)
	}
	if err := first.RegisterRealm(targetRealm()); err != nil {
		t.Fatalf("RegisterRealm(dst) failed: %v", err)
	}
	if err := first.AdvanceFrame(5); err != nil {
		t.Fatalf("AdvanceFrame failed: %v", err)
	}
	req := transferRequest("c1", "r1", "Hero")
	mustWorkCase(t, first, req)
	if _, err := first.Commit("c1"); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	data, err := first.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewRealmTransferCase(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	quota, err := restored.Quota("dst")
	if err != nil {
		t.Fatalf("Quota failed: %v", err)
	}
	if quota.Used != 1 {
		t.Fatalf("restored used = %d, want 1", quota.Used)
	}
	role, err := restored.RoleState("src", "r1")
	if err != nil {
		t.Fatalf("RoleState failed: %v", err)
	}
	if role.Writable || !role.Transferred || role.CooldownUntil != 15 {
		t.Fatalf("restored source role = %+v, want transferred with cooldown 15", role)
	}
	again := transferRequest("c2", "r1", "Hero")
	if _, err := restored.Submit(again); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("restored cooldown error = %v, want ErrCooldown", err)
	}
}

func TestTransferRestoreRejectsMalformed(t *testing.T) {
	m := setupTransfer(t)
	req := transferRequest("c1", "r1", "Hero")
	mustSubmit(t, m, req)
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), bytes.Repeat([]byte{0xff}, 8)} {
		if err := m.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%d bytes) error = %v, want ErrBadSnapshot", len(payload), err)
		}
	}
	info, err := m.Case("c1")
	if err != nil {
		t.Fatalf("Case failed: %v", err)
	}
	if info.State != impl.CaseSubmitted {
		t.Fatalf("state after bad restore = %q, want submitted", info.State)
	}
}
