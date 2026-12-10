package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-secret-rotation-approval"
)

func approvalConfig(maxSubjects, maxApprovals, perSubject int, maxQuorum int64, sweepBatch int) impl.Config {
	return impl.Config{
		MaxSubjects:            maxSubjects,
		MaxApprovals:           maxApprovals,
		MaxApprovalsPerSubject: perSubject,
		MaxQuorum:              maxQuorum,
		SweepBatch:             sweepBatch,
	}
}

func approvalSubjectID(i int) string {
	return fmt.Sprintf("subject-%02d", i)
}

func approvalID(i int) string {
	return fmt.Sprintf("approval-%02d", i)
}

func mustRegisterApprovalSubject(t *testing.T, table *impl.SecretRotationApproval, id, owner string, at int64) impl.SubjectRecord {
	t.Helper()
	record, err := table.RegisterSubject(id, owner, at)
	if err != nil {
		t.Fatalf("RegisterSubject(%q, %q, %d) failed: %v", id, owner, at, err)
	}
	return record
}

func mustOpenApproval(t *testing.T, table *impl.SecretRotationApproval, id, subjectID, requester string, quorum, at int64) impl.ApprovalRecord {
	t.Helper()
	record, err := table.OpenApproval(id, subjectID, requester, quorum, at)
	if err != nil {
		t.Fatalf("OpenApproval(%q, %q, %q, %d, %d) failed: %v", id, subjectID, requester, quorum, at, err)
	}
	return record
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	table := impl.NewSecretRotationApproval(impl.Config{})
	want := impl.Config{MaxSubjects: 50000, MaxApprovals: 200000, MaxApprovalsPerSubject: 1000, MaxQuorum: 16, SweepBatch: 4096}
	if got := table.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if table.SubjectCount() != 0 || table.ApprovalCount() != 0 || table.PendingCount() != 0 || table.Sequence() != 0 {
		t.Fatalf("fresh table reports subjects %d, approvals %d, pending %d, sequence %d; want all zero",
			table.SubjectCount(), table.ApprovalCount(), table.PendingCount(), table.Sequence())
	}
	if err := table.Configure(approvalConfig(8, 16, 8, 8, 2)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	if err := table.Configure(approvalConfig(0, 16, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero subject ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(500001, 16, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized subject ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(8, 0, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero approval ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(8, 2000001, 8, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized approval ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(8, 16, 0, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero per-subject ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(8, 16, 100001, 8, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized per-subject ceiling) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(8, 16, 8, 0, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero quorum) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(8, 16, 8, 65, 2)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized quorum) = %v, want %v", err, impl.ErrBadConfig)
	}
	if err := table.Configure(approvalConfig(8, 16, 8, 8, 0)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero sweep batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowUsage(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 8, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustRegisterApprovalSubject(t, table, approvalSubjectID(2), "platform", 1)
	mustRegisterApprovalSubject(t, table, approvalSubjectID(3), "secops", 2)
	if err := table.Configure(approvalConfig(2, 8, 8, 8, 2)); !errors.Is(err, impl.ErrSubjectsBelowUsage) {
		t.Fatalf("Configure(subject ceiling below subjects) = %v, want %v", err, impl.ErrSubjectsBelowUsage)
	}
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 2, 3)
	mustOpenApproval(t, table, approvalID(2), approvalSubjectID(2), "bob", 2, 4)
	mustOpenApproval(t, table, approvalID(3), approvalSubjectID(3), "carol", 2, 5)
	if err := table.Configure(approvalConfig(8, 2, 8, 8, 2)); !errors.Is(err, impl.ErrApprovalsBelowUsage) {
		t.Fatalf("Configure(approval ceiling below approvals) = %v, want %v", err, impl.ErrApprovalsBelowUsage)
	}
}

func TestRegisterSubjectAssignsSequenceAndIndex(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(16, 32, 8, 8, 2))

	first := mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 10)
	wantFirst := impl.SubjectRecord{
		ID:        approvalSubjectID(1),
		Owner:     "secops",
		Revision:  1,
		Sequence:  1,
		CreatedAt: 10,
	}
	if first != wantFirst {
		t.Fatalf("RegisterSubject() = %+v, want %+v", first, wantFirst)
	}
	second := mustRegisterApprovalSubject(t, table, approvalSubjectID(2), "platform", 11)
	if second.Sequence != 2 {
		t.Fatalf("second registration = %+v, want sequence 2", second)
	}
	mustRegisterApprovalSubject(t, table, approvalSubjectID(3), "secops", 12)

	byOwner, err := table.SubjectsByOwner("secops", 10)
	if err != nil {
		t.Fatalf("SubjectsByOwner() failed: %v", err)
	}
	if len(byOwner) != 2 || byOwner[0].ID != approvalSubjectID(3) || byOwner[1].ID != approvalSubjectID(1) {
		t.Fatalf("SubjectsByOwner(secops) = %+v, want the newest subject first", byOwner)
	}
	recent, err := table.RecentSubjects(2)
	if err != nil || len(recent) != 2 || recent[0].ID != approvalSubjectID(3) || recent[1].ID != approvalSubjectID(2) {
		t.Fatalf("RecentSubjects(2) = %+v/%v, want the two newest subjects", recent, err)
	}
	report, err := table.SubjectReport(approvalSubjectID(1))
	if err != nil || report != first {
		t.Fatalf("SubjectReport() = %+v/%v, want %+v", report, err, first)
	}
	stats := table.Stats()
	if stats.Subjects != 3 || stats.SubjectCapacity != 16 || stats.Capacity != 32 || stats.QuorumCapacity != 8 || stats.Sequence != 0 {
		t.Fatalf("Stats() = %+v, want three subjects with capacity 32 and quorum capacity 8", stats)
	}
}

func TestOpenApprovalBindsSubjectRevision(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)

	first := mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 0, 1)
	wantFirst := impl.ApprovalRecord{
		ID:              approvalID(1),
		Subject:         approvalSubjectID(1),
		Requester:       "alice",
		Quorum:          2,
		State:           impl.ApprovalPending,
		SubjectRevision: 1,
		Sequence:        1,
		OpenedAt:        1,
	}
	if first != wantFirst {
		t.Fatalf("OpenApproval() = %+v, want %+v", first, wantFirst)
	}
	second := mustOpenApproval(t, table, approvalID(2), approvalSubjectID(1), "bob", 3, 2)
	if second.SubjectRevision != 2 || second.Sequence != 2 || second.Quorum != 3 {
		t.Fatalf("second approval = %+v, want sequence 2 under subject revision 2", second)
	}
	subject, err := table.SubjectReport(approvalSubjectID(1))
	if err != nil || subject.Revision != 3 || subject.Approvals != 2 || subject.Pending != 2 || subject.Approved != 0 {
		t.Fatalf("SubjectReport() = %+v/%v, want two pending approvals under revision 3", subject, err)
	}
	recent, err := table.RecentApprovals(1)
	if err != nil || len(recent) != 1 || recent[0].ID != approvalID(2) {
		t.Fatalf("RecentApprovals(1) = %+v/%v, want only %q", recent, err, approvalID(2))
	}
	bySubject, err := table.ApprovalsBySubject(approvalSubjectID(1), 10)
	if err != nil || len(bySubject) != 2 || bySubject[0].ID != approvalID(2) || bySubject[1].ID != approvalID(1) {
		t.Fatalf("ApprovalsBySubject() = %+v/%v, want the newest approval first", bySubject, err)
	}
	pending, err := table.PendingApprovals(10)
	if err != nil || len(pending) != 2 || pending[0].ID != approvalID(2) {
		t.Fatalf("PendingApprovals() = %+v/%v, want both approvals newest first", pending, err)
	}
	if table.PendingCount() != 2 || table.ApprovalCount() != 2 || table.Sequence() != 2 {
		t.Fatalf("gauges = pending %d, approvals %d, sequence %d; want 2, 2, 2",
			table.PendingCount(), table.ApprovalCount(), table.Sequence())
	}
	stats := table.Stats()
	if stats.Opened != 2 || stats.Pending != 2 || stats.Approvals != 2 || stats.Approved != 0 {
		t.Fatalf("Stats() = %+v, want two opened pending approvals", stats)
	}
}

func TestApproveReachesQuorumOnce(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 2, 1)

	first, err := table.Approve(approvalID(1), "alice", 2)
	if err != nil {
		t.Fatalf("Approve(first) failed: %v", err)
	}
	if first.Approvers != 1 || first.State != impl.ApprovalPending {
		t.Fatalf("Approve(first) = %+v, want one approver on a pending approval", first)
	}
	if _, err := table.Approve(approvalID(1), "alice", 3); !errors.Is(err, impl.ErrApproverAlreadyVoted) {
		t.Fatalf("Approve(duplicate) = %v, want %v", err, impl.ErrApproverAlreadyVoted)
	}
	approved, err := table.Approve(approvalID(1), "bob", 4)
	if err != nil {
		t.Fatalf("Approve(quorum) failed: %v", err)
	}
	if approved.Approvers != 2 || approved.State != impl.ApprovalApproved || approved.DecidedAt != 4 {
		t.Fatalf("Approve(quorum) = %+v, want the approval approved at 4", approved)
	}
	subject, err := table.SubjectReport(approvalSubjectID(1))
	if err != nil || subject.Pending != 0 || subject.Approved != 1 || subject.Revision != 5 {
		t.Fatalf("SubjectReport() = %+v/%v, want one approved approval under revision 5", subject, err)
	}
	if _, err := table.Approve(approvalID(1), "carol", 5); !errors.Is(err, impl.ErrApprovalClosed) {
		t.Fatalf("Approve(after approval) = %v, want %v", err, impl.ErrApprovalClosed)
	}
	stats := table.Stats()
	if stats.Opened != 1 || stats.Votes != 2 || stats.Approved != 1 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want two votes and one approval", stats)
	}
}

func TestRejectApprovalClosesPending(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 3, 1)
	if _, err := table.Approve(approvalID(1), "alice", 2); err != nil {
		t.Fatalf("Approve() failed: %v", err)
	}
	rejected, err := table.Reject(approvalID(1), "bob", 3)
	if err != nil {
		t.Fatalf("Reject() failed: %v", err)
	}
	if rejected.State != impl.ApprovalRejected || rejected.Rejections != 1 || rejected.DecidedAt != 3 {
		t.Fatalf("Reject() = %+v, want the approval rejected at 3", rejected)
	}
	subject, err := table.SubjectReport(approvalSubjectID(1))
	if err != nil || subject.Pending != 0 || subject.Rejected != 1 || subject.Approved != 0 {
		t.Fatalf("SubjectReport() = %+v/%v, want one rejected approval", subject, err)
	}
	if _, err := table.Approve(approvalID(1), "carol", 4); !errors.Is(err, impl.ErrApprovalClosed) {
		t.Fatalf("Approve(after rejection) = %v, want %v", err, impl.ErrApprovalClosed)
	}
	stats := table.Stats()
	if stats.Votes != 1 || stats.Rejected != 1 || stats.Approved != 0 {
		t.Fatalf("Stats() = %+v, want one vote and one rejection", stats)
	}
}

func TestExecuteAndRevokeApprovals(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 1, 1)
	if _, err := table.Approve(approvalID(1), "alice", 2); err != nil {
		t.Fatalf("Approve(first) failed: %v", err)
	}
	subject, err := table.Execute(approvalID(1), 3)
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	if subject.Executed != 1 || subject.Approved != 0 || subject.LastRotatedAt != 3 {
		t.Fatalf("Execute() = %+v, want one executed rotation at 3", subject)
	}
	executed, err := table.ApprovalReport(approvalID(1))
	if err != nil || executed.State != impl.ApprovalExecuted || executed.ExecutedAt != 3 {
		t.Fatalf("ApprovalReport() = %+v/%v, want the approval executed at 3", executed, err)
	}
	if _, err := table.Execute(approvalID(1), 4); !errors.Is(err, impl.ErrApprovalClosed) {
		t.Fatalf("Execute(again) = %v, want %v", err, impl.ErrApprovalClosed)
	}
	if _, err := table.RevokeApproval(approvalID(1), 4); !errors.Is(err, impl.ErrApprovalClosed) {
		t.Fatalf("RevokeApproval(executed) = %v, want %v", err, impl.ErrApprovalClosed)
	}
	mustOpenApproval(t, table, approvalID(2), approvalSubjectID(1), "bob", 1, 5)
	if _, err := table.Approve(approvalID(2), "bob", 6); err != nil {
		t.Fatalf("Approve(second) failed: %v", err)
	}
	revoked, err := table.RevokeApproval(approvalID(2), 7)
	if err != nil {
		t.Fatalf("RevokeApproval() failed: %v", err)
	}
	if revoked.State != impl.ApprovalRevoked || revoked.DecidedAt != 7 {
		t.Fatalf("RevokeApproval() = %+v, want the approval revoked at 7", revoked)
	}
	mustOpenApproval(t, table, approvalID(3), approvalSubjectID(1), "carol", 2, 8)
	if _, err := table.RevokeApproval(approvalID(3), 9); err != nil {
		t.Fatalf("RevokeApproval(pending) failed: %v", err)
	}
	subject, err = table.SubjectReport(approvalSubjectID(1))
	if err != nil || subject.Approvals != 3 || subject.Pending != 0 || subject.Approved != 0 || subject.Executed != 1 || subject.Revoked != 2 {
		t.Fatalf("SubjectReport() = %+v/%v, want one executed and two revoked approvals", subject, err)
	}
	stats := table.Stats()
	if stats.Opened != 3 || stats.Votes != 2 || stats.Approved != 2 || stats.Executed != 1 || stats.Revoked != 2 {
		t.Fatalf("Stats() = %+v, want two approved, one executed and two revoked", stats)
	}
}

func TestApproveRejectsInvalidInput(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 2, 1)

	if _, err := table.Approve(approvalID(9), "alice", 2); !errors.Is(err, impl.ErrApprovalUnknown) {
		t.Fatalf("Approve(unknown) = %v, want %v", err, impl.ErrApprovalUnknown)
	}
	if _, err := table.Approve(approvalID(1), "", 2); !errors.Is(err, impl.ErrInvalidApprover) {
		t.Fatalf("Approve(empty approver) = %v, want %v", err, impl.ErrInvalidApprover)
	}
	if _, err := table.Approve(approvalID(1), "bad approver", 2); !errors.Is(err, impl.ErrInvalidApprover) {
		t.Fatalf("Approve(whitespace approver) = %v, want %v", err, impl.ErrInvalidApprover)
	}
	if _, err := table.Approve(approvalID(1), strings.Repeat("a", impl.MaxActorBytes+1), 2); !errors.Is(err, impl.ErrInvalidApprover) {
		t.Fatalf("Approve(oversized approver) = %v, want %v", err, impl.ErrInvalidApprover)
	}
	if _, err := table.Approve(approvalID(1), "alice", -1); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Approve(backwards time) = %v, want %v", err, impl.ErrClockBackwards)
	}
	if _, err := table.Approve(approvalID(1), "alice", 2); err != nil {
		t.Fatalf("Approve(first) failed: %v", err)
	}
	if _, err := table.Approve(approvalID(1), "bob", 3); err != nil {
		t.Fatalf("Approve(quorum) failed: %v", err)
	}
	if _, err := table.Approve(approvalID(1), "carol", 4); !errors.Is(err, impl.ErrApprovalClosed) {
		t.Fatalf("Approve(closed) = %v, want %v", err, impl.ErrApprovalClosed)
	}
	if _, err := table.Reject(approvalID(1), "dave", 5); !errors.Is(err, impl.ErrApprovalClosed) {
		t.Fatalf("Reject(closed) = %v, want %v", err, impl.ErrApprovalClosed)
	}
	stats := table.Stats()
	if stats.Invalid != 3 || stats.Votes != 2 || stats.Approved != 1 {
		t.Fatalf("Stats() = %+v, want three structural rejections and a single approval", stats)
	}
}

func TestApproveRejectsDuplicateVoter(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 2, 1)

	if _, err := table.Approve(approvalID(1), "alice", 2); err != nil {
		t.Fatalf("Approve() failed: %v", err)
	}
	if _, err := table.Approve(approvalID(1), "alice", 3); !errors.Is(err, impl.ErrApproverAlreadyVoted) {
		t.Fatalf("Approve(same approver) = %v, want %v", err, impl.ErrApproverAlreadyVoted)
	}
	if _, err := table.Reject(approvalID(1), "alice", 4); !errors.Is(err, impl.ErrApproverAlreadyVoted) {
		t.Fatalf("Reject(after approving) = %v, want %v", err, impl.ErrApproverAlreadyVoted)
	}
	rejected, err := table.Reject(approvalID(1), "bob", 5)
	if err != nil || rejected.State != impl.ApprovalRejected || rejected.Rejections != 1 {
		t.Fatalf("Reject() = %+v/%v, want the approval rejected", rejected, err)
	}
	subject, err := table.SubjectReport(approvalSubjectID(1))
	if err != nil || subject.Rejected != 1 || subject.Pending != 0 {
		t.Fatalf("SubjectReport() = %+v/%v, want one rejected approval", subject, err)
	}
	if stats := table.Stats(); stats.Votes != 1 || stats.Rejected != 1 || stats.Approved != 0 {
		t.Fatalf("Stats() = %+v, want one vote and one rejection", stats)
	}
}

func TestRemoveSubjectRejectsInUse(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 2, 1)

	if err := table.RemoveSubject(approvalSubjectID(1)); !errors.Is(err, impl.ErrSubjectInUse) {
		t.Fatalf("RemoveSubject(pending approval) = %v, want %v", err, impl.ErrSubjectInUse)
	}
	if _, err := table.Reject(approvalID(1), "alice", 2); err != nil {
		t.Fatalf("Reject() failed: %v", err)
	}
	if err := table.RemoveSubject(approvalSubjectID(1)); !errors.Is(err, impl.ErrSubjectInUse) {
		t.Fatalf("RemoveSubject(terminal approval attached) = %v, want %v", err, impl.ErrSubjectInUse)
	}
	swept, err := table.Sweep(2)
	if err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if swept.Removed != 1 || swept.Remaining != 0 || swept.Approvals != 0 {
		t.Fatalf("Sweep() = %+v, want the rejected approval released", swept)
	}
	if err := table.RemoveSubject(approvalSubjectID(1)); err != nil {
		t.Fatalf("RemoveSubject(empty) = %v, want nil", err)
	}
	if table.SubjectCount() != 0 {
		t.Fatalf("SubjectCount() = %d, want 0", table.SubjectCount())
	}
	if err := table.RemoveSubject(approvalSubjectID(1)); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("RemoveSubject(already removed) = %v, want %v", err, impl.ErrSubjectUnknown)
	}
	if stats := table.Stats(); stats.RemovedSubjects != 1 || stats.Swept != 1 {
		t.Fatalf("Stats() = %+v, want one removed subject and one swept approval", stats)
	}
}

func TestSubjectAndApprovalBudgets(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(2, 3, 2, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustRegisterApprovalSubject(t, table, approvalSubjectID(2), "platform", 1)
	if _, err := table.RegisterSubject(approvalSubjectID(3), "secops", 2); !errors.Is(err, impl.ErrSubjectBudget) {
		t.Fatalf("RegisterSubject(full table) = %v, want %v", err, impl.ErrSubjectBudget)
	}
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 1, 2)
	mustOpenApproval(t, table, approvalID(2), approvalSubjectID(1), "bob", 2, 3)
	if _, err := table.OpenApproval(approvalID(3), approvalSubjectID(1), "carol", 2, 4); !errors.Is(err, impl.ErrSubjectApprovalBudget) {
		t.Fatalf("OpenApproval(full subject) = %v, want %v", err, impl.ErrSubjectApprovalBudget)
	}
	mustOpenApproval(t, table, approvalID(3), approvalSubjectID(2), "carol", 2, 4)
	if _, err := table.OpenApproval(approvalID(4), approvalSubjectID(2), "dave", 2, 5); !errors.Is(err, impl.ErrApprovalBudget) {
		t.Fatalf("OpenApproval(full ledger) = %v, want %v", err, impl.ErrApprovalBudget)
	}
	if _, err := table.Approve(approvalID(1), "alice", 5); err != nil {
		t.Fatalf("Approve() failed: %v", err)
	}
	if _, err := table.Execute(approvalID(1), 6); err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	swept, err := table.Sweep(6)
	if err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if swept.Removed != 1 || swept.Remaining != 0 || swept.Approvals != 2 {
		t.Fatalf("Sweep() = %+v, want the executed approval released", swept)
	}
	fourth := mustOpenApproval(t, table, approvalID(4), approvalSubjectID(2), "dave", 2, 7)
	if fourth.Sequence != 4 {
		t.Fatalf("OpenApproval(after sweep) = %+v, want sequence 4", fourth)
	}
	stats := table.Stats()
	if stats.Subjects != 2 || stats.Approvals != 3 || stats.Opened != 4 || stats.Swept != 1 || stats.Capacity != 3 {
		t.Fatalf("Stats() = %+v, want the approval budget released by the sweep", stats)
	}
}

func TestSweepTerminalApprovals(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	for i := 1; i <= 4; i++ {
		mustOpenApproval(t, table, approvalID(i), approvalSubjectID(1), "requester", 1, int64(i))
	}
	if _, err := table.Approve(approvalID(1), "alice", 5); err != nil {
		t.Fatalf("Approve(first) failed: %v", err)
	}
	if _, err := table.Approve(approvalID(2), "bob", 6); err != nil {
		t.Fatalf("Approve(second) failed: %v", err)
	}
	if _, err := table.Execute(approvalID(2), 7); err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	if _, err := table.Reject(approvalID(3), "carol", 8); err != nil {
		t.Fatalf("Reject() failed: %v", err)
	}

	early, err := table.Sweep(4)
	if err != nil {
		t.Fatalf("Sweep(early) failed: %v", err)
	}
	if early.Removed != 0 || early.Remaining != 2 || early.Approvals != 4 {
		t.Fatalf("Sweep(early) = %+v, want nothing released", early)
	}
	middle, err := table.Sweep(6)
	if err != nil {
		t.Fatalf("Sweep(middle) failed: %v", err)
	}
	if middle.Removed != 0 || middle.Remaining != 2 {
		t.Fatalf("Sweep(middle) = %+v, want nothing released before the decisions", middle)
	}
	first, err := table.Sweep(8)
	if err != nil {
		t.Fatalf("Sweep(first) failed: %v", err)
	}
	if first.Removed != 2 || first.Remaining != 0 || first.Approvals != 2 {
		t.Fatalf("Sweep(first) = %+v, want the executed and rejected approvals released", first)
	}
	subject, err := table.SubjectReport(approvalSubjectID(1))
	if err != nil || subject.Approvals != 2 || subject.Approved != 1 || subject.Pending != 1 || subject.Executed != 1 || subject.Rejected != 1 {
		t.Fatalf("SubjectReport() = %+v/%v, want one approved and one pending left", subject, err)
	}
	if _, err := table.RevokeApproval(approvalID(1), 9); err != nil {
		t.Fatalf("RevokeApproval() failed: %v", err)
	}
	second, err := table.Sweep(9)
	if err != nil {
		t.Fatalf("Sweep(second) failed: %v", err)
	}
	if second.Removed != 1 || second.Remaining != 0 || second.Approvals != 1 {
		t.Fatalf("Sweep(second) = %+v, want the revoked approval released", second)
	}
	subject, err = table.SubjectReport(approvalSubjectID(1))
	if err != nil || subject.Approvals != 1 || subject.Pending != 1 || subject.Approved != 0 || subject.Revoked != 1 {
		t.Fatalf("SubjectReport() = %+v/%v, want the last pending approval left", subject, err)
	}
	stats := table.Stats()
	if stats.Opened != 4 || stats.Votes != 3 || stats.Approved != 2 || stats.Executed != 1 || stats.Rejected != 1 || stats.Revoked != 1 || stats.Swept != 3 {
		t.Fatalf("Stats() = %+v, want three swept approvals", stats)
	}
}

func TestSnapshotRestorePreservesApprovals(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(8, 16, 8, 8, 2))
	mustRegisterApprovalSubject(t, table, approvalSubjectID(1), "secops", 0)
	mustRegisterApprovalSubject(t, table, approvalSubjectID(2), "platform", 1)
	mustOpenApproval(t, table, approvalID(1), approvalSubjectID(1), "alice", 2, 2)
	mustOpenApproval(t, table, approvalID(2), approvalSubjectID(1), "bob", 1, 3)
	mustOpenApproval(t, table, approvalID(3), approvalSubjectID(2), "carol", 2, 4)
	if _, err := table.Approve(approvalID(1), "alice", 5); err != nil {
		t.Fatalf("Approve(first) failed: %v", err)
	}
	if _, err := table.Approve(approvalID(2), "bob", 6); err != nil {
		t.Fatalf("Approve(second) failed: %v", err)
	}
	if _, err := table.Execute(approvalID(2), 7); err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}

	snapshot, err := table.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	if _, err := table.RevokeApproval(approvalID(1), 8); err != nil {
		t.Fatalf("RevokeApproval(after snapshot) failed: %v", err)
	}
	if _, err := table.Approve(approvalID(3), "dave", 9); err != nil {
		t.Fatalf("Approve(after snapshot) failed: %v", err)
	}
	if _, err := table.Sweep(10); err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}

	if err := table.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if table.SubjectCount() != 2 || table.ApprovalCount() != 3 || table.PendingCount() != 2 || table.Sequence() != 3 {
		t.Fatalf("gauges after restore = subjects %d, approvals %d, pending %d, sequence %d; want 2, 3, 2, 3",
			table.SubjectCount(), table.ApprovalCount(), table.PendingCount(), table.Sequence())
	}
	first, err := table.SubjectReport(approvalSubjectID(1))
	if err != nil || first.Revision != 7 || first.Approvals != 2 || first.Pending != 1 || first.Approved != 0 || first.Executed != 1 || first.LastRotatedAt != 7 {
		t.Fatalf("restored first subject = %+v/%v, want one pending and one executed approval", first, err)
	}
	second, err := table.SubjectReport(approvalSubjectID(2))
	if err != nil || second.Revision != 2 || second.Approvals != 1 || second.Pending != 1 {
		t.Fatalf("restored second subject = %+v/%v, want one pending approval", second, err)
	}
	if err := table.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if table.SubjectCount() != 2 || table.ApprovalCount() != 3 {
		t.Fatalf("gauges after broken restore = subjects %d, approvals %d; want 2 and 3",
			table.SubjectCount(), table.ApprovalCount())
	}
	approved, err := table.Approve(approvalID(1), "bob", 11)
	if err != nil {
		t.Fatalf("Approve(after restore) failed: %v", err)
	}
	if approved.State != impl.ApprovalApproved || approved.Approvers != 2 {
		t.Fatalf("Approve(after restore) = %+v, want the restored quorum completed", approved)
	}
	first, err = table.Execute(approvalID(1), 12)
	if err != nil || first.Executed != 2 || first.Approved != 0 || first.LastRotatedAt != 12 {
		t.Fatalf("Execute(after restore) = %+v/%v, want the second executed rotation", first, err)
	}
	fourth := mustOpenApproval(t, table, approvalID(4), approvalSubjectID(2), "dave", 1, 13)
	if fourth.Sequence != 4 || fourth.SubjectRevision != 2 {
		t.Fatalf("OpenApproval(after restore) = %+v, want sequence 4 under subject revision 2", fourth)
	}
	stats := table.Stats()
	if stats.Opened != 4 || stats.Votes != 3 || stats.Approved != 2 || stats.Executed != 2 || stats.Swept != 0 || stats.Restores != 1 {
		t.Fatalf("Stats() = %+v, want the restored counters continued by the follow-up operations", stats)
	}
}

func TestConcurrentDistinctApprovalsApproveOnce(t *testing.T) {
	table := impl.NewSecretRotationApproval(approvalConfig(32, 64, 8, 8, 4))

	const workers = 16
	for i := 0; i < workers; i++ {
		mustRegisterApprovalSubject(t, table, approvalSubjectID(i+1), "secops", int64(i))
		mustOpenApproval(t, table, approvalID(i+1), approvalSubjectID(i+1), "requester", 1, 16)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			record, err := table.Approve(approvalID(i+1), fmt.Sprintf("approver-%02d", i+1), 17)
			if err != nil {
				errs <- fmt.Errorf("Approve(%q): %w", approvalID(i+1), err)
				return
			}
			if record.State != impl.ApprovalApproved || record.Approvers != 1 || record.DecidedAt != 17 {
				errs <- fmt.Errorf("Approve(%q) = %+v, want the approval approved at 17", approvalID(i+1), record)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent approvals failed: %v", failed, <-errs)
	}

	stats := table.Stats()
	if stats.Opened != workers || stats.Votes != workers || stats.Approved != workers || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want %d approvals and votes", stats, workers)
	}
	for i := 0; i < workers; i++ {
		subject, err := table.SubjectReport(approvalSubjectID(i + 1))
		if err != nil || subject.Approved != 1 || subject.Pending != 0 || subject.Approvals != 1 {
			t.Fatalf("SubjectReport(%q) = %+v/%v, want one approved approval", approvalSubjectID(i+1), subject, err)
		}
		report, err := table.ApprovalReport(approvalID(i + 1))
		if err != nil || report.State != impl.ApprovalApproved || report.Approvers != 1 || report.Sequence != uint64(i+1) {
			t.Fatalf("ApprovalReport(%q) = %+v/%v, want approved sequence %d", approvalID(i+1), report, err, i+1)
		}
	}
}
