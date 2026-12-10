package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-ct-inclusion-proof"
)

func inclusionConfig(maxLogs, maxProofs, perLog int, depth int64, sweepBatch int) impl.Config {
	return impl.Config{
		MaxLogs:       maxLogs,
		MaxProofs:     maxProofs,
		PerLogProofs:  perLog,
		MaxProofDepth: depth,
		SweepBatch:    sweepBatch,
	}
}

func inclusionLogID(i int) string {
	return fmt.Sprintf("log-%02d", i)
}

func inclusionProofID(i int) string {
	return fmt.Sprintf("proof-%02d", i)
}

func mustRegisterInclusionLog(t *testing.T, ledger *impl.CTInclusionProofLedger, id string, treeSize, at int64) impl.LogRecord {
	t.Helper()
	record, err := ledger.RegisterLog(id, treeSize, at)
	if err != nil {
		t.Fatalf("RegisterLog(%q, %d, %d) failed: %v", id, treeSize, at, err)
	}
	return record
}

func mustSubmitInclusionProof(t *testing.T, ledger *impl.CTInclusionProofLedger, id, logID string, leafIndex, treeSize, depth, at int64) impl.ProofRecord {
	t.Helper()
	record, err := ledger.SubmitProof(id, logID, leafIndex, treeSize, depth, at)
	if err != nil {
		t.Fatalf("SubmitProof(%q, %q, %d, %d, %d, %d) failed: %v", id, logID, leafIndex, treeSize, depth, at, err)
	}
	return record
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(impl.Config{})
	want := impl.Config{MaxLogs: 100000, MaxProofs: 1000000, PerLogProofs: 200000, MaxProofDepth: 64, SweepBatch: 4096}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if ledger.LogCount() != 0 || ledger.ProofCount() != 0 || ledger.PendingCount() != 0 || ledger.Sequence() != 0 {
		t.Fatalf("fresh ledger reports logs %d, proofs %d, pending %d, sequence %d; want all zero",
			ledger.LogCount(), ledger.ProofCount(), ledger.PendingCount(), ledger.Sequence())
	}
	if err := ledger.Configure(inclusionConfig(8, 16, 8, 8, 2)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	if err := ledger.Configure(inclusionConfig(0, 16, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero log ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(1000001, 16, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized log ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(8, 0, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero proof ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(8, 5000001, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized proof ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(8, 16, 0, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero per-log ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(8, 16, 1000001, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized per-log ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(8, 16, 8, 0, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero depth) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(8, 16, 8, 65, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized depth) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := ledger.Configure(inclusionConfig(8, 16, 8, 8, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero sweep batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 8, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)
	mustRegisterInclusionLog(t, ledger, inclusionLogID(2), 100, 1)
	mustRegisterInclusionLog(t, ledger, inclusionLogID(3), 100, 2)
	if err := ledger.Configure(inclusionConfig(2, 8, 8, 8, 2)); !errors.Is(err, impl.ErrLogsBelowUsage) {
		t.Fatalf("Configure(log ceiling below logs) = %v, want %v", err, impl.ErrLogsBelowUsage)
	}
	mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 1, 32, 5, 3)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(2), inclusionLogID(2), 1, 32, 5, 4)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(3), inclusionLogID(3), 1, 32, 5, 5)
	if err := ledger.Configure(inclusionConfig(8, 2, 8, 8, 2)); !errors.Is(err, impl.ErrProofsBelowUsage) {
		t.Fatalf("Configure(proof ceiling below proofs) = %v, want %v", err, impl.ErrProofsBelowUsage)
	}
}

func TestRegisterLogAssignsSequenceAndEpoch(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(16, 32, 8, 8, 2))

	first := mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 10)
	wantFirst := impl.LogRecord{
		ID:         inclusionLogID(1),
		TreeSize:   100,
		Epoch:      1,
		Sequence:   1,
		CreatedAt:  10,
		AdvancedAt: 10,
	}
	if first != wantFirst {
		t.Fatalf("RegisterLog() = %+v, want %+v", first, wantFirst)
	}
	second := mustRegisterInclusionLog(t, ledger, inclusionLogID(2), 0, 11)
	if second.Sequence != 2 || second.TreeSize != 0 || second.Epoch != 1 {
		t.Fatalf("second registration = %+v, want sequence 2 with tree size 0", second)
	}
	recent, err := ledger.RecentLogs(1)
	if err != nil {
		t.Fatalf("RecentLogs() failed: %v", err)
	}
	if len(recent) != 1 || recent[0].ID != inclusionLogID(2) {
		t.Fatalf("RecentLogs(1) = %+v, want only %q", recent, inclusionLogID(2))
	}
	report, err := ledger.LogReport(inclusionLogID(1))
	if err != nil || report != first {
		t.Fatalf("LogReport() = %+v/%v, want %+v", report, err, first)
	}
	stats := ledger.Stats()
	if stats.Logs != 2 || stats.Capacity != 32 || stats.LogCapacity != 16 || stats.Sequence != 0 {
		t.Fatalf("Stats() = %+v, want two logs with capacity 32 and log capacity 16", stats)
	}
}

func TestAdvanceLogGrowsTreeAndEpoch(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 5, 0)

	same, err := ledger.AdvanceLog(inclusionLogID(1), 5, 1)
	if err != nil {
		t.Fatalf("AdvanceLog(same size) failed: %v", err)
	}
	if same.TreeSize != 5 || same.Epoch != 1 || same.AdvancedAt != 0 {
		t.Fatalf("AdvanceLog(same size) = %+v, want an unchanged record", same)
	}
	grown, err := ledger.AdvanceLog(inclusionLogID(1), 9, 2)
	if err != nil {
		t.Fatalf("AdvanceLog(growth) failed: %v", err)
	}
	if grown.TreeSize != 9 || grown.Epoch != 2 || grown.AdvancedAt != 2 {
		t.Fatalf("AdvanceLog(growth) = %+v, want tree size 9 under epoch 2", grown)
	}
	if _, err := ledger.AdvanceLog(inclusionLogID(1), 7, 3); !errors.Is(err, impl.ErrTreeShrinks) {
		t.Fatalf("AdvanceLog(shrink) = %v, want %v", err, impl.ErrTreeShrinks)
	}
	if _, err := ledger.AdvanceLog(inclusionLogID(1), 10, 1); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("AdvanceLog(backwards time) = %v, want %v", err, impl.ErrClockBackwards)
	}
	if _, err := ledger.AdvanceLog(inclusionLogID(9), 10, 4); !errors.Is(err, impl.ErrLogUnknown) {
		t.Fatalf("AdvanceLog(unknown) = %v, want %v", err, impl.ErrLogUnknown)
	}
	stats := ledger.Stats()
	if stats.Advanced != 1 || stats.Logs != 1 {
		t.Fatalf("Stats() = %+v, want one advance over one log", stats)
	}
}

func TestSubmitProofRecordsPendingState(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)

	first := mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 5, 64, 6, 1)
	wantFirst := impl.ProofRecord{
		ID:          inclusionProofID(1),
		Log:         inclusionLogID(1),
		LeafIndex:   5,
		TreeSize:    64,
		Depth:       6,
		Epoch:       1,
		Sequence:    1,
		State:       impl.ProofPending,
		SubmittedAt: 1,
	}
	if first != wantFirst {
		t.Fatalf("SubmitProof() = %+v, want %+v", first, wantFirst)
	}
	second := mustSubmitInclusionProof(t, ledger, inclusionProofID(2), inclusionLogID(1), 0, 100, 7, 2)
	if second.Sequence != 2 || second.Epoch != 2 {
		t.Fatalf("second proof = %+v, want sequence 2 under log epoch 2", second)
	}
	log, err := ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Proofs != 2 || log.Pending != 2 || log.Verified != 0 || log.Rejected != 0 || log.Epoch != 3 {
		t.Fatalf("LogReport() = %+v/%v, want two pending proofs under epoch 3", log, err)
	}
	byLog, err := ledger.ProofsByLog(inclusionLogID(1), 10)
	if err != nil || len(byLog) != 2 || byLog[0].ID != inclusionProofID(2) || byLog[1].ID != inclusionProofID(1) {
		t.Fatalf("ProofsByLog() = %+v/%v, want the newest proof first", byLog, err)
	}
	pending, err := ledger.PendingProofs(10)
	if err != nil || len(pending) != 2 || pending[0].ID != inclusionProofID(2) {
		t.Fatalf("PendingProofs() = %+v/%v, want the two pending proofs newest first", pending, err)
	}
	if ledger.PendingCount() != 2 || ledger.ProofCount() != 2 || ledger.Sequence() != 2 {
		t.Fatalf("gauges = pending %d, proofs %d, sequence %d; want 2, 2, 2",
			ledger.PendingCount(), ledger.ProofCount(), ledger.Sequence())
	}
	stats := ledger.Stats()
	if stats.Submitted != 2 || stats.Pending != 2 || stats.Proofs != 2 || stats.Verified != 0 {
		t.Fatalf("Stats() = %+v, want two submitted pending proofs", stats)
	}
}

func TestVerifyProofUpdatesProofAndLog(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 5, 64, 6, 1)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(2), inclusionLogID(1), 6, 64, 6, 2)

	verified, err := ledger.VerifyProof(inclusionProofID(1), 3)
	if err != nil {
		t.Fatalf("VerifyProof() failed: %v", err)
	}
	if verified.State != impl.ProofVerified || verified.VerifiedAt != 3 || verified.Checks != 1 || verified.Epoch != 1 {
		t.Fatalf("VerifyProof() = %+v, want verified at 3 after one check", verified)
	}
	log, err := ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Pending != 1 || log.Verified != 1 || log.VerifiedSize != 64 || log.Epoch != 4 {
		t.Fatalf("LogReport() = %+v/%v, want one verified proof of size 64 under epoch 4", log, err)
	}
	again, err := ledger.VerifyProof(inclusionProofID(1), 4)
	if err != nil || again != verified {
		t.Fatalf("VerifyProof(again) = %+v/%v, want the unchanged record %+v", again, err, verified)
	}
	if stats := ledger.Stats(); stats.Verified != 1 {
		t.Fatalf("Stats() after repeated verification = %+v, want a single verification", stats)
	}
	second, err := ledger.VerifyProof(inclusionProofID(2), 5)
	if err != nil {
		t.Fatalf("VerifyProof(second) failed: %v", err)
	}
	if second.State != impl.ProofVerified || second.VerifiedAt != 5 || second.Checks != 1 {
		t.Fatalf("VerifyProof(second) = %+v, want verified at 5", second)
	}
	log, err = ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Pending != 0 || log.Verified != 2 || log.VerifiedSize != 64 {
		t.Fatalf("LogReport() = %+v/%v, want two verified proofs and the largest size kept", log, err)
	}
	if stats := ledger.Stats(); stats.Verified != 2 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want two verifications and no pending proof", stats)
	}
}

func TestRejectProofClosesProof(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 5, 64, 6, 1)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(2), inclusionLogID(1), 6, 64, 6, 2)

	rejected, err := ledger.RejectProof(inclusionProofID(1), "path-length", 3)
	if err != nil {
		t.Fatalf("RejectProof() failed: %v", err)
	}
	if rejected.State != impl.ProofRejected || rejected.RejectedAt != 3 || rejected.Reason != "path-length" {
		t.Fatalf("RejectProof() = %+v, want rejected at 3 for the declared reason", rejected)
	}
	log, err := ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Pending != 1 || log.Rejected != 1 || log.Verified != 0 || log.Epoch != 4 {
		t.Fatalf("LogReport() = %+v/%v, want one rejected proof under epoch 4", log, err)
	}
	if _, err := ledger.VerifyProof(inclusionProofID(1), 4); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("VerifyProof(rejected) = %v, want %v", err, impl.ErrProofRejected)
	}
	if _, err := ledger.RejectProof(inclusionProofID(1), "again", 4); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("RejectProof(again) = %v, want %v", err, impl.ErrProofRejected)
	}
	if _, err := ledger.RejectProof(inclusionProofID(2), "", 4); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("RejectProof(empty reason) = %v, want %v", err, impl.ErrInvalidReason)
	}
	second, err := ledger.RejectProof(inclusionProofID(2), "root-mismatch", 5)
	if err != nil || second.State != impl.ProofRejected || second.Reason != "root-mismatch" {
		t.Fatalf("RejectProof(second) = %+v/%v, want it rejected at 5", second, err)
	}
	log, err = ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Pending != 0 || log.Rejected != 2 {
		t.Fatalf("LogReport() = %+v/%v, want both proofs rejected", log, err)
	}
	if stats := ledger.Stats(); stats.Rejected != 2 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestSubmitProofRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)

	if _, err := ledger.SubmitProof("", inclusionLogID(1), 1, 32, 5, 1); !errors.Is(err, impl.ErrInvalidProofID) {
		t.Fatalf("SubmitProof(empty proof) = %v, want %v", err, impl.ErrInvalidProofID)
	}
	if _, err := ledger.SubmitProof(strings.Repeat("p", impl.MaxProofIDBytes+1), inclusionLogID(1), 1, 32, 5, 1); !errors.Is(err, impl.ErrInvalidProofID) {
		t.Fatalf("SubmitProof(oversized proof) = %v, want %v", err, impl.ErrInvalidProofID)
	}
	if _, err := ledger.SubmitProof("bad proof", inclusionLogID(1), 1, 32, 5, 1); !errors.Is(err, impl.ErrInvalidProofID) {
		t.Fatalf("SubmitProof(whitespace proof) = %v, want %v", err, impl.ErrInvalidProofID)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), "", 1, 32, 5, 1); !errors.Is(err, impl.ErrInvalidLogID) {
		t.Fatalf("SubmitProof(empty log) = %v, want %v", err, impl.ErrInvalidLogID)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), inclusionLogID(9), 1, 32, 5, 1); !errors.Is(err, impl.ErrLogUnknown) {
		t.Fatalf("SubmitProof(unknown log) = %v, want %v", err, impl.ErrLogUnknown)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), inclusionLogID(1), -1, 10, 5, 1); !errors.Is(err, impl.ErrInvalidLeafIndex) {
		t.Fatalf("SubmitProof(negative leaf) = %v, want %v", err, impl.ErrInvalidLeafIndex)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), inclusionLogID(1), 10, 10, 5, 1); !errors.Is(err, impl.ErrInvalidLeafIndex) {
		t.Fatalf("SubmitProof(leaf at tree size) = %v, want %v", err, impl.ErrInvalidLeafIndex)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), inclusionLogID(1), 0, 0, 5, 1); !errors.Is(err, impl.ErrInvalidTreeSize) {
		t.Fatalf("SubmitProof(zero tree size) = %v, want %v", err, impl.ErrInvalidTreeSize)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), inclusionLogID(1), 1, 32, 0, 1); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("SubmitProof(zero depth) = %v, want %v", err, impl.ErrInvalidDepth)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), inclusionLogID(1), 1, 32, 9, 1); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("SubmitProof(oversized depth) = %v, want %v", err, impl.ErrInvalidDepth)
	}
	if _, err := ledger.SubmitProof(inclusionProofID(1), inclusionLogID(1), 1, 32, 5, -1); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("SubmitProof(backwards time) = %v, want %v", err, impl.ErrClockBackwards)
	}
	stats := ledger.Stats()
	if stats.Invalid != 9 || stats.Submitted != 0 || stats.Proofs != 0 {
		t.Fatalf("Stats() = %+v, want nine structural rejections and nothing submitted", stats)
	}
}

func TestVerifyProofRejectsClosedAndUnknown(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)

	if _, err := ledger.VerifyProof(inclusionProofID(9), 1); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("VerifyProof(unknown) = %v, want %v", err, impl.ErrProofUnknown)
	}
	if _, err := ledger.VerifyProof("", 1); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("VerifyProof(empty) = %v, want %v", err, impl.ErrProofUnknown)
	}
	mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 1, 32, 5, 1)
	if _, err := ledger.RejectProof(inclusionProofID(1), "root-mismatch", 2); err != nil {
		t.Fatalf("RejectProof() failed: %v", err)
	}
	if _, err := ledger.VerifyProof(inclusionProofID(1), 3); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("VerifyProof(rejected) = %v, want %v", err, impl.ErrProofRejected)
	}
	mustSubmitInclusionProof(t, ledger, inclusionProofID(2), inclusionLogID(1), 2, 32, 5, 4)
	if _, err := ledger.VerifyProof(inclusionProofID(2), 3); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("VerifyProof(before submission) = %v, want %v", err, impl.ErrClockBackwards)
	}
	if _, err := ledger.VerifyProof(inclusionProofID(2), 5); err != nil {
		t.Fatalf("VerifyProof() failed: %v", err)
	}
	if _, err := ledger.RejectProof(inclusionProofID(2), "late", 6); !errors.Is(err, impl.ErrProofVerified) {
		t.Fatalf("RejectProof(verified) = %v, want %v", err, impl.ErrProofVerified)
	}
	stats := ledger.Stats()
	if stats.Submitted != 2 || stats.Verified != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one verified and one rejected proof", stats)
	}
}

func TestLogAndProofBudgets(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(2, 3, 2, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)
	mustRegisterInclusionLog(t, ledger, inclusionLogID(2), 100, 1)
	if _, err := ledger.RegisterLog(inclusionLogID(3), 100, 2); !errors.Is(err, impl.ErrLogBudget) {
		t.Fatalf("RegisterLog(full table) = %v, want %v", err, impl.ErrLogBudget)
	}
	mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 1, 10, 4, 2)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(2), inclusionLogID(1), 2, 10, 4, 3)
	if _, err := ledger.SubmitProof(inclusionProofID(3), inclusionLogID(1), 3, 10, 4, 4); !errors.Is(err, impl.ErrLogProofBudget) {
		t.Fatalf("SubmitProof(full log) = %v, want %v", err, impl.ErrLogProofBudget)
	}
	mustSubmitInclusionProof(t, ledger, inclusionProofID(3), inclusionLogID(2), 3, 10, 4, 4)
	if _, err := ledger.SubmitProof(inclusionProofID(4), inclusionLogID(2), 4, 10, 4, 5); !errors.Is(err, impl.ErrProofBudget) {
		t.Fatalf("SubmitProof(full ledger) = %v, want %v", err, impl.ErrProofBudget)
	}
	if _, err := ledger.RejectProof(inclusionProofID(1), "path-length", 6); err != nil {
		t.Fatalf("RejectProof() failed: %v", err)
	}
	if _, err := ledger.VerifyProof(inclusionProofID(2), 7); err != nil {
		t.Fatalf("VerifyProof() failed: %v", err)
	}
	swept, err := ledger.Sweep(7)
	if err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if swept.Removed != 2 || swept.Remaining != 0 || swept.Proofs != 1 || swept.Logs != 2 {
		t.Fatalf("Sweep() = %+v, want the two terminal proofs released", swept)
	}
	fourth := mustSubmitInclusionProof(t, ledger, inclusionProofID(4), inclusionLogID(2), 4, 10, 4, 8)
	if fourth.Sequence != 4 {
		t.Fatalf("SubmitProof(after sweep) = %+v, want sequence 4", fourth)
	}
	if stats := ledger.Stats(); stats.Submitted != 4 || stats.Swept != 2 || stats.Proofs != 2 {
		t.Fatalf("Stats() = %+v, want the proof budget released by the sweep", stats)
	}
}

func TestRemoveLogRejectsNonEmpty(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 1, 32, 5, 1)

	if err := ledger.RemoveLog(inclusionLogID(1)); !errors.Is(err, impl.ErrLogNotEmpty) {
		t.Fatalf("RemoveLog(pending proof) = %v, want %v", err, impl.ErrLogNotEmpty)
	}
	if _, err := ledger.RejectProof(inclusionProofID(1), "root-mismatch", 2); err != nil {
		t.Fatalf("RejectProof() failed: %v", err)
	}
	if err := ledger.RemoveLog(inclusionLogID(1)); !errors.Is(err, impl.ErrLogNotEmpty) {
		t.Fatalf("RemoveLog(terminal proof attached) = %v, want %v", err, impl.ErrLogNotEmpty)
	}
	if _, err := ledger.Sweep(2); err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if err := ledger.RemoveLog(inclusionLogID(1)); err != nil {
		t.Fatalf("RemoveLog(empty) = %v, want nil", err)
	}
	if ledger.LogCount() != 0 {
		t.Fatalf("LogCount() = %d, want 0", ledger.LogCount())
	}
	if err := ledger.RemoveLog(inclusionLogID(1)); !errors.Is(err, impl.ErrLogUnknown) {
		t.Fatalf("RemoveLog(already removed) = %v, want %v", err, impl.ErrLogUnknown)
	}
	if stats := ledger.Stats(); stats.RemovedLogs != 1 || stats.Logs != 0 {
		t.Fatalf("Stats() = %+v, want one removed log", stats)
	}
}

func TestSweepTerminalProofsUpToBatch(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)
	for i := 1; i <= 4; i++ {
		mustSubmitInclusionProof(t, ledger, inclusionProofID(i), inclusionLogID(1), int64(i), 32, 5, int64(i))
	}
	if _, err := ledger.RejectProof(inclusionProofID(1), "path-length", 5); err != nil {
		t.Fatalf("RejectProof(first) failed: %v", err)
	}
	if _, err := ledger.RejectProof(inclusionProofID(2), "root-mismatch", 6); err != nil {
		t.Fatalf("RejectProof(second) failed: %v", err)
	}
	if _, err := ledger.VerifyProof(inclusionProofID(3), 7); err != nil {
		t.Fatalf("VerifyProof() failed: %v", err)
	}

	early, err := ledger.Sweep(4)
	if err != nil {
		t.Fatalf("Sweep(early) failed: %v", err)
	}
	if early.Removed != 0 || early.Remaining != 3 || early.Proofs != 4 {
		t.Fatalf("Sweep(early) = %+v, want nothing released", early)
	}
	first, err := ledger.Sweep(6)
	if err != nil {
		t.Fatalf("Sweep(first) failed: %v", err)
	}
	if first.Removed != 2 || first.Remaining != 1 || first.Proofs != 2 {
		t.Fatalf("Sweep(first) = %+v, want two released with one left", first)
	}
	log, err := ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Proofs != 2 || log.Pending != 1 || log.Verified != 1 || log.Rejected != 0 {
		t.Fatalf("LogReport() = %+v/%v, want one verified and one pending proof left", log, err)
	}
	second, err := ledger.Sweep(7)
	if err != nil {
		t.Fatalf("Sweep(second) failed: %v", err)
	}
	if second.Removed != 1 || second.Remaining != 0 || second.Proofs != 1 {
		t.Fatalf("Sweep(second) = %+v, want the verified proof released", second)
	}
	log, err = ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Proofs != 1 || log.Pending != 1 || log.Verified != 0 {
		t.Fatalf("LogReport() = %+v/%v, want the single pending proof left", log, err)
	}
	if stats := ledger.Stats(); stats.Swept != 3 || stats.Proofs != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want three swept proofs and one pending left", stats)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 16, 8, 8, 2))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 100, 0)
	mustRegisterInclusionLog(t, ledger, inclusionLogID(2), 50, 1)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(1), inclusionLogID(1), 1, 32, 5, 2)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(2), inclusionLogID(1), 2, 32, 5, 3)
	mustSubmitInclusionProof(t, ledger, inclusionProofID(3), inclusionLogID(2), 0, 16, 4, 4)
	if _, err := ledger.VerifyProof(inclusionProofID(1), 5); err != nil {
		t.Fatalf("VerifyProof() failed: %v", err)
	}
	if _, err := ledger.RejectProof(inclusionProofID(2), "root-mismatch", 6); err != nil {
		t.Fatalf("RejectProof() failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustSubmitInclusionProof(t, ledger, inclusionProofID(4), inclusionLogID(2), 1, 16, 4, 7)
	if _, err := ledger.VerifyProof(inclusionProofID(3), 8); err != nil {
		t.Fatalf("VerifyProof(after snapshot) failed: %v", err)
	}
	if _, err := ledger.Sweep(9); err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if ledger.LogCount() != 2 || ledger.ProofCount() != 3 || ledger.PendingCount() != 1 || ledger.Sequence() != 3 {
		t.Fatalf("gauges after restore = logs %d, proofs %d, pending %d, sequence %d; want 2, 3, 1, 3",
			ledger.LogCount(), ledger.ProofCount(), ledger.PendingCount(), ledger.Sequence())
	}
	first, err := ledger.LogReport(inclusionLogID(1))
	if err != nil || first.Proofs != 2 || first.Pending != 0 || first.Verified != 1 || first.Rejected != 1 || first.VerifiedSize != 32 {
		t.Fatalf("restored first log = %+v/%v, want one verified and one rejected proof", first, err)
	}
	second, err := ledger.LogReport(inclusionLogID(2))
	if err != nil || second.Proofs != 1 || second.Pending != 1 || second.VerifiedSize != 0 {
		t.Fatalf("restored second log = %+v/%v, want one pending proof", second, err)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if ledger.LogCount() != 2 || ledger.ProofCount() != 3 {
		t.Fatalf("gauges after broken restore = logs %d, proofs %d; want 2 and 3",
			ledger.LogCount(), ledger.ProofCount())
	}
	fourth := mustSubmitInclusionProof(t, ledger, inclusionProofID(4), inclusionLogID(2), 1, 16, 4, 10)
	if fourth.Sequence != 4 {
		t.Fatalf("SubmitProof(after restore) = %+v, want sequence 4", fourth)
	}
	if _, err := ledger.VerifyProof(inclusionProofID(3), 11); err != nil {
		t.Fatalf("VerifyProof(after restore) failed: %v", err)
	}
	second, err = ledger.LogReport(inclusionLogID(2))
	if err != nil || second.Pending != 1 || second.Verified != 1 || second.VerifiedSize != 16 {
		t.Fatalf("second log after restore = %+v/%v, want the restored proof continued", second, err)
	}
	stats := ledger.Stats()
	if stats.Submitted != 4 || stats.Verified != 2 || stats.Rejected != 1 || stats.Swept != 0 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by the follow-up operations", stats)
	}
}

func TestConcurrentDistinctProofsVerifyOnce(t *testing.T) {
	ledger := impl.NewCTInclusionProofLedger(inclusionConfig(8, 64, 64, 8, 4))
	mustRegisterInclusionLog(t, ledger, inclusionLogID(1), 1000, 0)

	const workers = 16
	for i := 0; i < workers; i++ {
		mustSubmitInclusionProof(t, ledger, inclusionProofID(i+1), inclusionLogID(1), int64(i), 512, 9, 1)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			record, err := ledger.VerifyProof(inclusionProofID(i+1), 2)
			if err != nil {
				errs <- fmt.Errorf("VerifyProof(%q): %w", inclusionProofID(i+1), err)
				return
			}
			if record.State != impl.ProofVerified || record.Checks != 1 || record.VerifiedAt != 2 {
				errs <- fmt.Errorf("VerifyProof(%q) = %+v, want verified at 2 after one check", inclusionProofID(i+1), record)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent verifications failed: %v", failed, <-errs)
	}

	log, err := ledger.LogReport(inclusionLogID(1))
	if err != nil || log.Proofs != workers || log.Pending != 0 || log.Verified != workers || log.Rejected != 0 || log.VerifiedSize != 512 {
		t.Fatalf("LogReport() = %+v/%v, want %d verified proofs of size 512", log, err, workers)
	}
	stats := ledger.Stats()
	if stats.Submitted != workers || stats.Verified != workers || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want %d verifications", stats, workers)
	}
	for i := 0; i < workers; i++ {
		report, err := ledger.ProofReport(inclusionProofID(i + 1))
		if err != nil || report.State != impl.ProofVerified || report.Checks != 1 || report.Sequence != uint64(i+1) {
			t.Fatalf("ProofReport(%q) = %+v/%v, want verified sequence %d", inclusionProofID(i+1), report, err, i+1)
		}
	}
}
