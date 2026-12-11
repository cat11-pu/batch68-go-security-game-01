package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-infra-deadlock-wait-graph"
)

func testAdmissionConfig() impl.AdmissionConfig {
	return impl.AdmissionConfig{
		MaxTickets:    32,
		MaxLocks:      32,
		MaxQueueDepth: 8,
	}
}

func mustIssue(t *testing.T, l *impl.AdmissionLedger, owner string) impl.Ticket {
	t.Helper()
	ticket, err := l.IssueTicket(owner)
	if err != nil {
		t.Fatalf("IssueTicket(%q) failed: %v", owner, err)
	}
	return ticket
}

func mustArm(t *testing.T, l *impl.AdmissionLedger, ticketID, lockID string) impl.WaitEdge {
	t.Helper()
	edge, err := l.ArmWait(ticketID, lockID)
	if err != nil {
		t.Fatalf("ArmWait(%q, %q) failed: %v", ticketID, lockID, err)
	}
	return edge
}

func mustGrant(t *testing.T, l *impl.AdmissionLedger, lockID string, epoch uint64) impl.Grant {
	t.Helper()
	grant, err := l.GrantNext(lockID, epoch)
	if err != nil {
		t.Fatalf("GrantNext(%q, %d) failed: %v", lockID, epoch, err)
	}
	return grant
}

func mustExpire(t *testing.T, l *impl.AdmissionLedger, ticketID string) impl.Ticket {
	t.Helper()
	ticket, err := l.ExpireTicket(ticketID)
	if err != nil {
		t.Fatalf("ExpireTicket(%q) failed: %v", ticketID, err)
	}
	return ticket
}

func TestNewLedgerStartsAtFirstEpoch(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	if got := l.Epoch(); got != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh ledger", got)
	}
	if got := l.Limits(); got != testAdmissionConfig() {
		t.Fatalf("Limits() = %+v, want %+v", got, testAdmissionConfig())
	}
	if ticket, ok := l.TicketState("tkt-1"); ok {
		t.Fatalf("TicketState(tkt-1) = %+v/%v, want no ticket", ticket, ok)
	}
	if queue := l.QueueOf("lock-1"); len(queue) != 0 {
		t.Fatalf("QueueOf(lock-1) = %v, want an empty queue", queue)
	}
	if stats := l.Stats(); stats.Tickets != 0 || stats.WaitEdges != 0 || stats.Grants != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	next := impl.AdmissionConfig{MaxTickets: 64, MaxLocks: 64, MaxQueueDepth: 16}
	if err := l.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := l.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	cases := []impl.AdmissionConfig{
		{MaxTickets: 0, MaxLocks: 8, MaxQueueDepth: 4},
		{MaxTickets: 8, MaxLocks: 0, MaxQueueDepth: 4},
		{MaxTickets: 8, MaxLocks: 8, MaxQueueDepth: 0},
	}
	for i, cfg := range cases {
		if err := l.ApplyLimits(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := l.Limits(); got != testAdmissionConfig() {
		t.Fatalf("Limits() = %+v, want the original bounds after rejected changes", got)
	}
}

func TestIssueTicketAllocatesOpenTicket(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	first := mustIssue(t, l, "tx-a")
	if first.TicketID != "tkt-1" || first.State != impl.TicketOpen || first.Epoch != 1 || first.Sequence != 1 {
		t.Fatalf("ticket = %+v, want the first open ticket at epoch 1", first)
	}
	second := mustIssue(t, l, "tx-b")
	if second.TicketID != "tkt-2" || second.Sequence != 2 {
		t.Fatalf("second ticket = %+v, want ticket 2 at sequence 2", second)
	}
	stats := l.Stats()
	if stats.Tickets != 2 || stats.Open != 2 {
		t.Fatalf("Stats() = %+v, want two open tickets", stats)
	}
}

func TestIssueTicketRejectsDuplicateOwner(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	mustIssue(t, l, "tx-a")
	if _, err := l.IssueTicket("tx-a"); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate owner error = %v, want ErrTicketExists", err)
	}
	if _, err := l.IssueTicket(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty owner error = %v, want ErrInvalidArgument", err)
	}
	if stats := l.Stats(); stats.Tickets != 1 || stats.Rejections != 2 {
		t.Fatalf("Stats() = %+v, want one ticket and two rejections", stats)
	}
}

func TestArmWaitRecordsEdgeAndQueue(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	ticket := mustIssue(t, l, "tx-a")
	edge := mustArm(t, l, ticket.TicketID, "lock-1")
	if edge.TicketID != ticket.TicketID || edge.LockID != "lock-1" || edge.Owner != "tx-a" {
		t.Fatalf("edge = %+v, want the a-to-lock-1 edge", edge)
	}
	if edge.State != impl.EdgeAdmitted || edge.Epoch != 1 || edge.Sequence != 1 {
		t.Fatalf("edge = %+v, want the first admitted edge at epoch 1", edge)
	}
	waiting, ok := l.TicketState(ticket.TicketID)
	if !ok || waiting.State != impl.TicketWaiting || waiting.HeldLock != "" {
		t.Fatalf("ticket = %+v/%v, want it waiting without a held lock", waiting, ok)
	}
	if queue := l.QueueOf("lock-1"); len(queue) != 1 || queue[0] != ticket.TicketID {
		t.Fatalf("QueueOf(lock-1) = %v, want [%s]", queue, ticket.TicketID)
	}
	if depth := l.WaitDepth(ticket.TicketID); depth != 1 {
		t.Fatalf("WaitDepth = %d, want 1", depth)
	}
	lock, ok := l.LockState("lock-1")
	if !ok || lock.State != impl.LockIdle || lock.QueueDepth != 1 || lock.Epoch != 1 {
		t.Fatalf("LockState = %+v/%v, want an idle lock with one waiter", lock, ok)
	}
	if stats := l.Stats(); stats.WaitEdges != 1 || stats.Waiting != 1 {
		t.Fatalf("Stats() = %+v, want one waiting edge", stats)
	}
}

func TestArmWaitBuildsWaitChain(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	b := mustIssue(t, l, "tx-b")
	mustArm(t, l, a.TicketID, "lock-1")
	mustGrant(t, l, "lock-1", 1)
	mustArm(t, l, b.TicketID, "lock-1")
	if depth := l.WaitDepth(b.TicketID); depth != 2 {
		t.Fatalf("WaitDepth(b) = %d, want 2 through the holder", depth)
	}
	if depth := l.WaitDepth(a.TicketID); depth != 1 {
		t.Fatalf("WaitDepth(a) = %d, want 1 for the granted ticket", depth)
	}
	queue := l.QueueOf("lock-1")
	if len(queue) != 1 || queue[0] != b.TicketID {
		t.Fatalf("QueueOf(lock-1) = %v, want [%s]", queue, b.TicketID)
	}
	lock, ok := l.LockState("lock-1")
	if !ok || lock.State != impl.LockHeld || lock.Holder != a.TicketID || lock.QueueDepth != 1 {
		t.Fatalf("LockState = %+v/%v, want a held lock with one waiter", lock, ok)
	}
}

func TestGrantNextAdmitsHeadWaiter(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	b := mustIssue(t, l, "tx-b")
	mustArm(t, l, a.TicketID, "lock-1")
	mustArm(t, l, b.TicketID, "lock-1")
	grant := mustGrant(t, l, "lock-1", 1)
	if grant.TicketID != a.TicketID || grant.LockID != "lock-1" || grant.Owner != "tx-a" || grant.Epoch != 1 {
		t.Fatalf("grant = %+v, want the head waiter a at epoch 1", grant)
	}
	edge, ok := l.EdgeOf(a.TicketID)
	if !ok || edge.State != impl.EdgeCleared {
		t.Fatalf("edge = %+v/%v, want the admitted edge cleared", edge, ok)
	}
	held, ok := l.TicketState(a.TicketID)
	if !ok || held.State != impl.TicketGranted || held.HeldLock != "lock-1" {
		t.Fatalf("ticket a = %+v/%v, want it granted lock-1", held, ok)
	}
	if got := l.GrantCount(); got != 1 {
		t.Fatalf("GrantCount = %d, want 1", got)
	}
	if stats := l.Stats(); stats.Grants != 1 || stats.WaitEdges != 1 || stats.Granted != 1 {
		t.Fatalf("Stats() = %+v, want one grant and one remaining edge", stats)
	}
}

func TestReleaseLockFreesHolder(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	mustArm(t, l, a.TicketID, "lock-1")
	mustGrant(t, l, "lock-1", 1)
	released, err := l.ReleaseLock("lock-1")
	if err != nil {
		t.Fatalf("ReleaseLock failed: %v", err)
	}
	if released.State != impl.LockIdle || released.Holder != "" || released.QueueDepth != 0 {
		t.Fatalf("released lock = %+v, want an idle lock", released)
	}
	ticket, ok := l.TicketState(a.TicketID)
	if !ok || ticket.State != impl.TicketReleased || ticket.HeldLock != "" {
		t.Fatalf("ticket = %+v/%v, want it released without a held lock", ticket, ok)
	}
	if held := l.HeldBy("tx-a"); len(held) != 0 {
		t.Fatalf("HeldBy(tx-a) = %v, want no held locks", held)
	}
	if stats := l.Stats(); stats.WaitEdges != 0 || stats.HeldLocks != 0 {
		t.Fatalf("Stats() = %+v, want no held locks", stats)
	}
}
