package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-auth-08"
)

func TestUID74374BlankAssertionIdentifiers(t *testing.T) {
	ledger := newLedger(t, ledgerConfig())
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	if _, err := ledger.Assert(impl.AssertionEvidence{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty assertion error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.Assert(impl.AssertionEvidence{CredentialID: "cred-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device assertion error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.Assert(impl.AssertionEvidence{CredentialID: "cred-ghost", DeviceID: "dev-1"}); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential assertion error = %v, want ErrCredentialUnknown", err)
	}
	if _, err := ledger.Assert(impl.AssertionEvidence{CredentialID: "cred-1", DeviceID: "dev-ghost"}); !errors.Is(err, impl.ErrDeviceUnknown) {
		t.Fatalf("unknown device assertion error = %v, want ErrDeviceUnknown", err)
	}
}

func TestUID74374ZeroCounterAfterPositiveIsRegression(t *testing.T) {
	ledger := newLedger(t, ledgerConfig())
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	grant := mustGrant(t, ledger, "cred-1")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: grant.ID, SignCounter: 7,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})

	zeroGrant := mustGrant(t, ledger, "cred-1")
	if _, err := ledger.Assert(impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: zeroGrant.ID, SignCounter: 0,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("zero after positive error = %v, want ErrCounterRegression", err)
	}
	view := currentCredential(t, ledger, "cred-1")
	if view.SignCounter != 7 || view.Generation != 1 || view.BackupState != impl.BackupStateNotBackedUp || view.Strikes != 1 {
		t.Fatalf("state polluted by zero regression: %+v", view)
	}
	events := cloneEvents(t, ledger, "cred-1")
	if len(events) != 1 || events[0].ObservedCounter != 0 || events[0].ExpectedCounter != 7 ||
		events[0].Reason != impl.CloneReasonCounterRegression {
		t.Fatalf("zero regression event = %+v", events)
	}
}

func TestUID74374ByteCorruptedSnapshotIsAtomic(t *testing.T) {
	cfg := ledgerConfig()
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))
	mustSync(t, ledger, syncEnvelope("cred-1", "dev-1", 1, impl.BackupStateBackedUp, "nonce-1"))
	grant := mustGrant(t, ledger, "cred-1")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: grant.ID, SignCounter: 42,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 2,
	})

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	beforeStats := ledgerStats(t, ledger)
	beforeCred := currentCredential(t, ledger, "cred-1")

	corrupted := append([]byte(nil), snapshot...)
	corrupted[len(corrupted)/2] ^= 0xff
	if err := ledger.Restore(corrupted); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupted snapshot restore error = %v, want ErrBadSnapshot", err)
	}
	if got := ledgerStats(t, ledger); got != beforeStats {
		t.Fatalf("stats changed after corrupted restore: %+v want %+v", got, beforeStats)
	}
	if got := currentCredential(t, ledger, "cred-1"); got != beforeCred {
		t.Fatalf("credential changed after corrupted restore: %+v want %+v", got, beforeCred)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-1", 2, impl.BackupStateBackedUp, "nonce-1")); !errors.Is(err, impl.ErrDuplicateSync) {
		t.Fatalf("nonce record lost after failed restore: %v", err)
	}
}

func TestUID74374QuarantineAndRevocationSurviveRestore(t *testing.T) {
	cfg := ledgerConfig()
	cfg.CloneStrikeLimit = 2
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-q", "alice", "dev-1"))

	baseline := mustGrant(t, ledger, "cred-q")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-q", DeviceID: "dev-1", GrantID: baseline.ID, SignCounter: 50,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})
	strikeGrant := mustGrant(t, ledger, "cred-q")
	for _, counter := range []uint32{50, 49} {
		if _, err := ledger.Assert(impl.AssertionEvidence{
			CredentialID: "cred-q", DeviceID: "dev-1", GrantID: strikeGrant.ID, SignCounter: counter,
			Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
		}); !errors.Is(err, impl.ErrCounterRegression) {
			t.Fatalf("strike counter %d error = %v, want ErrCounterRegression", counter, err)
		}
	}
	if got := currentCredential(t, ledger, "cred-q"); got.Status != impl.CredentialQuarantined || got.Strikes != 2 {
		t.Fatalf("cred-q = %+v, want quarantined with 2 strikes", got)
	}
	quarantineSnapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	restored := newLedger(t, cfg)
	if err := restored.Restore(quarantineSnapshot); err != nil {
		t.Fatalf("Restore quarantine snapshot: %v", err)
	}
	if got := currentCredential(t, restored, "cred-q"); got.Status != impl.CredentialQuarantined || got.Strikes != 2 {
		t.Fatalf("restored cred-q = %+v, quarantine marker lost", got)
	}
	if _, err := restored.ProveUserVerification("cred-q"); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("grant after restore error = %v, want ErrCredentialQuarantined", err)
	}
	if _, err := restored.Assert(impl.AssertionEvidence{
		CredentialID: "cred-q", DeviceID: "dev-1", GrantID: "probe", SignCounter: 99,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("assert after restore error = %v, want ErrCredentialQuarantined", err)
	}
	if err := restored.RevokeCredential("cred-q"); err != nil {
		t.Fatalf("Revoke after restore: %v", err)
	}
	revokedSnapshot, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("revoked Snapshot: %v", err)
	}
	revokedLedger := newLedger(t, cfg)
	if err := revokedLedger.Restore(revokedSnapshot); err != nil {
		t.Fatalf("Restore revoked snapshot: %v", err)
	}
	if got := currentCredential(t, revokedLedger, "cred-q"); got.Status != impl.CredentialRevoked {
		t.Fatalf("restored cred-q status = %v, want revoked", got.Status)
	}
	if _, err := revokedLedger.Assert(impl.AssertionEvidence{
		CredentialID: "cred-q", DeviceID: "dev-1", GrantID: "probe", SignCounter: 99,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("assert on restored revoked error = %v, want ErrCredentialRevoked", err)
	}
}

func TestUID74374GenerationCeilingDoesNotConsumeNonce(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxGenerations = 2
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	mustSync(t, ledger, syncEnvelope("cred-1", "dev-1", 1, impl.BackupStateBackedUp, "nonce-1"))
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-1", 2, impl.BackupStateNotBackedUp, "nonce-2")); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("ceiling sync error = %v, want ErrGenerationLimit", err)
	}
	if got := currentCredential(t, ledger, "cred-1"); got.Generation != 2 || got.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("state after ceiling rejection = %+v", got)
	}
	noop := mustSync(t, ledger, syncEnvelope("cred-1", "dev-1", 2, impl.BackupStateBackedUp, "nonce-2"))
	if noop.Generation != 2 || noop.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("reused rejected nonce noop = %+v, want unchanged gen 2 backed up", noop)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-1", 2, impl.BackupStateBackedUp, "nonce-2")); !errors.Is(err, impl.ErrDuplicateSync) {
		t.Fatalf("nonce should now be consumed: %v", err)
	}
}
