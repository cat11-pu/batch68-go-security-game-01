package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-deadlock-wait-graph"
)

func TestCloseTicketRequiresTerminalState(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	if _, err := l.CloseTicket(a.TicketID); !errors.Is(err, impl.ErrTicketNotTerminal) {
		t.Fatalf("close open ticket error = %v, want ErrTicketNotTerminal", err)
	}
	mustArm(t, l, a.TicketID, "lock-1")
	mustExpire(t, l, a.TicketID)
	closed, err := l.CloseTicket(a.TicketID)
	if err != nil {
		t.Fatalf("CloseTicket after expiry failed: %v", err)
	}
	if closed.State != impl.TicketClosed {
		t.Fatalf("closed ticket = %+v, want the closed state", closed)
	}
}

func TestArmWaitRejectsDuplicateAndSelfHold(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	b := mustIssue(t, l, "tx-b")
	mustArm(t, l, a.TicketID, "lock-1")
	if _, err := l.ArmWait(a.TicketID, "lock-2"); !errors.Is(err, impl.ErrAlreadyQueued) {
		t.Fatalf("second wait edge error = %v, want ErrAlreadyQueued", err)
	}
	mustArm(t, l, b.TicketID, "lock-2")
	mustGrant(t, l, "lock-2", 1)
	if _, err := l.ArmWait(b.TicketID, "lock-2"); !errors.Is(err, impl.ErrSelfHold) {
		t.Fatalf("self hold error = %v, want ErrSelfHold", err)
	}
	if stats := l.Stats(); stats.WaitEdges != 1 {
		t.Fatalf("Stats() = %+v, want only the original edge", stats)
	}
}

func TestArmWaitRejectsCycleClosingEdge(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	b := mustIssue(t, l, "tx-b")
	mustArm(t, l, a.TicketID, "lock-1")
	mustGrant(t, l, "lock-1", 1)
	mustArm(t, l, b.TicketID, "lock-2")
	mustGrant(t, l, "lock-2", 1)
	mustArm(t, l, a.TicketID, "lock-2")
	if _, err := l.ArmWait(b.TicketID, "lock-1"); !errors.Is(err, impl.ErrCycleRefused) {
		t.Fatalf("cycle closing error = %v, want ErrCycleRefused", err)
	}
	stats := l.Stats()
	if stats.CycleRefusals != 1 || stats.WaitEdges != 2 || stats.Waiting != 2 {
		t.Fatalf("Stats() = %+v, want two edges and one refused cycle", stats)
	}
	if _, ok := l.EdgeOf(b.TicketID); ok {
		t.Fatalf("EdgeOf(b) reported an edge, want the refused edge absent")
	}
}

func TestExpireTicketClearsEdge(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	mustArm(t, l, a.TicketID, "lock-1")
	expired := mustExpire(t, l, a.TicketID)
	if expired.State != impl.TicketExpired {
		t.Fatalf("expired ticket = %+v, want the expired state", expired)
	}
	if edge, ok := l.EdgeOf(a.TicketID); !ok || edge.State != impl.EdgeCleared {
		t.Fatalf("edge = %+v/%v, want a cleared edge record", edge, ok)
	}
	if got := l.ExpiredCount(); got != 1 {
		t.Fatalf("ExpiredCount = %d, want 1", got)
	}
	lock, ok := l.LockState("lock-1")
	if !ok || lock.Epoch != 2 || lock.QueueDepth != 0 {
		t.Fatalf("LockState = %+v/%v, want epoch 2 and an empty queue", lock, ok)
	}
	if stats := l.Stats(); stats.WaitEdges != 0 || stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want the edge gone and one expiry", stats)
	}
}

func TestQueueDepthCapEnforced(t *testing.T) {
	cfg := testAdmissionConfig()
	cfg.MaxQueueDepth = 1
	l := impl.NewAdmissionLedger(cfg)
	a := mustIssue(t, l, "tx-a")
	b := mustIssue(t, l, "tx-b")
	mustArm(t, l, a.TicketID, "lock-1")
	if _, err := l.ArmWait(b.TicketID, "lock-1"); !errors.Is(err, impl.ErrQueueDepth) {
		t.Fatalf("over queue depth error = %v, want ErrQueueDepth", err)
	}
	if queue := l.QueueOf("lock-1"); len(queue) != 1 || queue[0] != a.TicketID {
		t.Fatalf("QueueOf(lock-1) = %v, want only the original waiter", queue)
	}
	if _, err := l.GrantNext("lock-missing", 1); !errors.Is(err, impl.ErrLockNotFound) {
		t.Fatalf("missing lock error = %v, want ErrLockNotFound", err)
	}
}

func TestTicketAndLockCapsEnforced(t *testing.T) {
	cfg := testAdmissionConfig()
	cfg.MaxTickets = 2
	cfg.MaxLocks = 1
	l := impl.NewAdmissionLedger(cfg)
	a := mustIssue(t, l, "tx-a")
	b := mustIssue(t, l, "tx-b")
	if _, err := l.IssueTicket("tx-c"); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("over ticket cap error = %v, want ErrTicketCap", err)
	}
	mustArm(t, l, a.TicketID, "lock-1")
	if _, err := l.ArmWait(b.TicketID, "lock-2"); !errors.Is(err, impl.ErrLockCap) {
		t.Fatalf("over lock cap error = %v, want ErrLockCap", err)
	}
	if got := l.RejectionCount(); got != 2 {
		t.Fatalf("RejectionCount = %d, want 2", got)
	}
}

func TestFreezeAndLoadLedgerRoundTrip(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	b := mustIssue(t, l, "tx-b")
	mustArm(t, l, a.TicketID, "lock-1")
	mustGrant(t, l, "lock-1", 1)
	mustArm(t, l, b.TicketID, "lock-1")
	data, err := l.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger failed: %v", err)
	}
	restored := impl.NewAdmissionLedger(testAdmissionConfig())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if got, want := restored.Epoch(), l.Epoch(); got != want {
		t.Fatalf("restored Epoch = %d, want %d", got, want)
	}
	if stats := restored.Stats(); stats.Tickets != 2 || stats.WaitEdges != 1 || stats.Grants != 1 {
		t.Fatalf("restored Stats = %+v, want two tickets, one edge and one grant", stats)
	}
	held, ok := restored.TicketState(a.TicketID)
	if !ok || held.State != impl.TicketGranted || held.HeldLock != "lock-1" {
		t.Fatalf("restored ticket a = %+v/%v, want it granted lock-1", held, ok)
	}
	if queue := restored.QueueOf("lock-1"); len(queue) != 1 || queue[0] != b.TicketID {
		t.Fatalf("restored QueueOf(lock-1) = %v, want [%s]", queue, b.TicketID)
	}
	if _, err := restored.ReleaseLock("lock-1"); err != nil {
		t.Fatalf("ReleaseLock after load failed: %v", err)
	}
	grant := mustGrant(t, restored, "lock-1", 1)
	if grant.TicketID != b.TicketID {
		t.Fatalf("grant after load = %+v, want the queued ticket b", grant)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	a := mustIssue(t, l, "tx-a")
	mustArm(t, l, a.TicketID, "lock-1")
	data, err := l.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger failed: %v", err)
	}
	if err := l.LoadLedger(nil); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("nil ledger error = %v, want ErrBadLedger", err)
	}
	if err := l.LoadLedger(data[:len(data)/2]); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("truncated ledger error = %v, want ErrBadLedger", err)
	}
	if err := l.LoadLedger([]byte("{not-a-ledger")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("garbage ledger error = %v, want ErrBadLedger", err)
	}
	ticket, ok := l.TicketState(a.TicketID)
	if !ok || ticket.State != impl.TicketWaiting {
		t.Fatalf("ticket after rejected loads = %+v/%v, want the untouched waiting ticket", ticket, ok)
	}
	if stats := l.Stats(); stats.WaitEdges != 1 {
		t.Fatalf("Stats() = %+v, want the original edge untouched", stats)
	}
}

func TestConcurrentDifferentOwnersArm(t *testing.T) {
	l := impl.NewAdmissionLedger(testAdmissionConfig())
	const owners = 6
	tickets := make([]impl.Ticket, owners)
	for i := 0; i < owners; i++ {
		tickets[i] = mustIssue(t, l, fmt.Sprintf("tx-%02d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, owners)
	wg.Add(owners)
	for i := 0; i < owners; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = l.ArmWait(tickets[i].TicketID, fmt.Sprintf("lock-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("wait %d failed: %v", i, err)
		}
	}
	stats := l.Stats()
	if stats.WaitEdges != owners || stats.Waiting != owners {
		t.Fatalf("Stats() = %+v, want %d waiting edges", stats, owners)
	}
	for i := 0; i < owners; i++ {
		queue := l.QueueOf(fmt.Sprintf("lock-%02d", i))
		if len(queue) != 1 || queue[0] != tickets[i].TicketID {
			t.Fatalf("QueueOf(lock-%02d) = %v, want [%s]", i, queue, tickets[i].TicketID)
		}
	}
}
