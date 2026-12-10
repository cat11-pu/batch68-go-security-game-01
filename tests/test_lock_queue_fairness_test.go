package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-lock-queue-fairness"
)

func testLockConfig() impl.Config {
	return impl.Config{MaxWaiters: 6, MaxPlans: 3, MaxScan: 32}
}

func newLock(t *testing.T) *impl.LockQueueFairness {
	t.Helper()
	return impl.NewLockQueueFairness(testLockConfig())
}

func acquireLock(t *testing.T, queue *impl.LockQueueFairness, waiter string, deadline uint64) impl.AcquireReceipt {
	t.Helper()
	before := queue.Generation()
	receipt, err := queue.Acquire(waiter, deadline)
	if err != nil {
		t.Fatalf("Acquire(%s, %d): %v", waiter, deadline, err)
	}
	if receipt.Revision != before+1 || queue.Generation() != receipt.Revision {
		t.Fatalf("Acquire(%s) revision = %d, generation = %d, want %d", waiter, receipt.Revision, queue.Generation(), before+1)
	}
	checkLockScan(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func prepareWake(t *testing.T, queue *impl.LockQueueFairness, holder string) impl.WakePlan {
	t.Helper()
	before := queue.Generation()
	plan, err := queue.PrepareRelease(holder, before)
	if err != nil {
		t.Fatalf("PrepareRelease(%s): %v", holder, err)
	}
	if queue.Generation() != before {
		t.Fatalf("PrepareRelease(%s) moved the generation to %d, want %d", holder, queue.Generation(), before)
	}
	if plan.Generation != before {
		t.Fatalf("PrepareRelease(%s) plan generation = %d, want %d", holder, plan.Generation, before)
	}
	return plan
}

func grantWake(t *testing.T, queue *impl.LockQueueFairness, planID uint64) impl.GrantReceipt {
	t.Helper()
	before := queue.Generation()
	receipt, err := queue.Grant(planID, before)
	if err != nil {
		t.Fatalf("Grant(%d): %v", planID, err)
	}
	if receipt.Revision != before+1 || queue.Generation() != receipt.Revision {
		t.Fatalf("Grant(%d) revision = %d, generation = %d, want %d", planID, receipt.Revision, queue.Generation(), before+1)
	}
	checkLockScan(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func releaseLock(t *testing.T, queue *impl.LockQueueFairness, holder string) impl.GrantReceipt {
	t.Helper()
	before := queue.Generation()
	receipt, err := queue.Release(holder, before)
	if err != nil {
		t.Fatalf("Release(%s): %v", holder, err)
	}
	if receipt.Revision != before+1 || queue.Generation() != receipt.Revision {
		t.Fatalf("Release(%s) revision = %d, generation = %d, want %d", holder, receipt.Revision, queue.Generation(), before+1)
	}
	checkLockScan(t, receipt.Scanned, queue.Config().MaxScan)
	return receipt
}

func expireWaiters(t *testing.T, queue *impl.LockQueueFairness, now uint64) impl.ExpireReport {
	t.Helper()
	report, err := queue.Expire(now)
	if err != nil {
		t.Fatalf("Expire(%d): %v", now, err)
	}
	if report.Revision != queue.Generation() {
		t.Fatalf("Expire(%d) revision = %d, generation = %d", now, report.Revision, queue.Generation())
	}
	return report
}

func checkLockScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNoLockErr(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func wantTickets(t *testing.T, what string, got []impl.WaiterView, want []uint64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s has %d waiters, want %d", what, len(got), len(want))
	}
	for index, ticket := range want {
		if got[index].Ticket != ticket {
			t.Fatalf("%s[%d] ticket = %d, want %d", what, index, got[index].Ticket, ticket)
		}
	}
}

func TestNewLockReportsFreeState(t *testing.T) {
	queue := impl.NewLockQueueFairness(testLockConfig())
	if got := queue.Config(); got != testLockConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testLockConfig())
	}
	if got := queue.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := queue.Now(); got != 1000 {
		t.Fatalf("Now() = %d, want 1000", got)
	}
	if view, ok := queue.Holder(); ok || view.Waiter != "" {
		t.Fatalf("Holder() = %+v/%v, want no holder", view, ok)
	}
	if got := queue.Waiters(); len(got) != 0 {
		t.Fatalf("Waiters() = %v, want none", got)
	}
	if view, ok := queue.Waiter("w1"); ok || view.Waiter != "" {
		t.Fatalf("Waiter(w1) = %+v/%v, want an unknown waiter", view, ok)
	}
	if got := queue.QueueDepth(); got != 0 {
		t.Fatalf("QueueDepth() = %d, want 0", got)
	}
	if got := queue.NextTicket(); got != 1 {
		t.Fatalf("NextTicket() = %d, want 1", got)
	}
	if got := queue.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := queue.Summary(); got != (impl.Summary{NextTicket: 1}) {
		t.Fatalf("Summary() = %+v, want a free empty queue", got)
	}
	stats := queue.Stats()
	if stats.Acquired != 0 || stats.Granted != 0 || stats.Depth != 0 || stats.Plans != 0 ||
		stats.Held || stats.NextTicket != 1 || stats.Revision != 0 {
		t.Fatalf("Stats() = %+v, want zero counters", stats)
	}
	if got := queue.LastAcquire(); got != (impl.AcquireReceipt{}) {
		t.Fatalf("LastAcquire() = %+v, want zero", got)
	}
	if got := queue.LastGrant(); got != (impl.GrantReceipt{}) {
		t.Fatalf("LastGrant() = %+v, want zero", got)
	}
	if got := queue.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate() on a fresh queue: %v", err)
	}
}

func TestConfigureBounds(t *testing.T) {
	queue := newLock(t)
	base := testLockConfig()
	for _, bad := range []impl.Config{
		{MaxWaiters: 0, MaxPlans: 3, MaxScan: 32},
		{MaxWaiters: 6, MaxPlans: 0, MaxScan: 32},
		{MaxWaiters: 6, MaxPlans: 3, MaxScan: 0},
		{MaxWaiters: -1, MaxPlans: 3, MaxScan: 32},
	} {
		if err := queue.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
	}
	if got := queue.Config(); got != base {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, base)
	}
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 2000)
	acquireLock(t, queue, "w2", 2000)
	tight := impl.Config{MaxWaiters: 1, MaxPlans: 3, MaxScan: 32}
	if err := queue.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the wait depth = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxWaiters: 9, MaxPlans: 5, MaxScan: 40}
	before := queue.Generation()
	wantNoLockErr(t, queue.Configure(wide), "Configure(wide)")
	if queue.Generation() != before+1 {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", queue.Generation(), before+1)
	}
	if got := queue.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAcquireQueuesByTicket(t *testing.T) {
	queue := newLock(t)
	first := acquireLock(t, queue, "h0", 2000)
	if first != (impl.AcquireReceipt{Waiter: "h0", Holder: true, Deadline: 2000, Scanned: first.Scanned, Revision: 1}) {
		t.Fatalf("Acquire(h0) = %+v, want the lock held at revision 1", first)
	}
	if view, ok := queue.Holder(); !ok || view != (impl.HolderView{Waiter: "h0", Since: 1000, Revision: 1}) {
		t.Fatalf("Holder() = %+v/%v, want h0", view, ok)
	}
	second := acquireLock(t, queue, "w1", 1010)
	if second.Holder || second.Ticket != 1 || second.Depth != 1 || second.Revision != 2 {
		t.Fatalf("Acquire(w1) = %+v, want the first ticket at revision 2", second)
	}
	third := acquireLock(t, queue, "w2", 1030)
	if third.Ticket != 2 || third.Depth != 2 || third.Revision != 3 {
		t.Fatalf("Acquire(w2) = %+v, want the second ticket at revision 3", third)
	}
	waiters := queue.Waiters()
	want := []impl.WaiterView{
		{Waiter: "w1", Ticket: 1, Deadline: 1010, Revision: 2},
		{Waiter: "w2", Ticket: 2, Deadline: 1030, Revision: 3},
	}
	if !slices.Equal(waiters, want) {
		t.Fatalf("Waiters() = %+v, want %+v", waiters, want)
	}
	if view, ok := queue.Waiter("w1"); !ok || view != want[0] {
		t.Fatalf("Waiter(w1) = %+v/%v, want the queued waiter", view, ok)
	}
	if view, ok := queue.Waiter("h0"); ok || view.Waiter != "" {
		t.Fatalf("Waiter(h0) = %+v/%v, want the holder to stay out of the queue", view, ok)
	}
	if _, err := queue.Acquire("h0", 2000); !errors.Is(err, impl.ErrDuplicateWaiter) {
		t.Fatalf("Acquire of the holder = %v, want ErrDuplicateWaiter", err)
	}
	if _, err := queue.Acquire("w1", 2000); !errors.Is(err, impl.ErrDuplicateWaiter) {
		t.Fatalf("Acquire of a queued waiter = %v, want ErrDuplicateWaiter", err)
	}
	if got := queue.QueueDepth(); got != 2 {
		t.Fatalf("QueueDepth() = %d, want 2", got)
	}
	if got := queue.NextTicket(); got != 3 {
		t.Fatalf("NextTicket() = %d, want 3", got)
	}
	if got := queue.Summary(); got != (impl.Summary{Held: true, Depth: 2, NextTicket: 3, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one holder and two waiters", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPrepareAndGrantTransferOwnership(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 1010)
	acquireLock(t, queue, "w2", 1030)
	plan := prepareWake(t, queue, "h0")
	if plan != (impl.WakePlan{ID: 1, Holder: "h0", Nominee: "w1", Ticket: 1, Deadline: 1010, Generation: 3}) {
		t.Fatalf("PrepareRelease(h0) = %+v, want the first ticket nominated", plan)
	}
	if got := queue.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	if view, ok := queue.Holder(); !ok || view.Waiter != "h0" {
		t.Fatalf("Holder() before the grant = %+v/%v, want h0 kept", view, ok)
	}
	receipt := grantWake(t, queue, plan.ID)
	if receipt != (impl.GrantReceipt{Holder: "h0", Waiter: "w1", Ticket: 1, Depth: 1, Scanned: receipt.Scanned, Revision: 4}) {
		t.Fatalf("Grant = %+v, want w1 holding the lock at revision 4", receipt)
	}
	if view, ok := queue.Holder(); !ok || view != (impl.HolderView{Waiter: "w1", Since: 1000, Revision: 4}) {
		t.Fatalf("Holder() after the grant = %+v/%v, want w1", view, ok)
	}
	wantTickets(t, "Waiters() after the grant", queue.Waiters(), []uint64{2})
	if got := queue.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after the grant = %d, want 0", got)
	}
	if got := queue.QueueDepth(); got != 1 {
		t.Fatalf("QueueDepth() = %d, want 1", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseGrantsLowestTicket(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 2000)
	acquireLock(t, queue, "w2", 2000)
	first := releaseLock(t, queue, "h0")
	if first.Waiter != "w1" || first.Ticket != 1 || first.Depth != 1 || first.Freed || first.Revision != 4 {
		t.Fatalf("Release(h0) = %+v, want w1 granted at revision 4", first)
	}
	second := releaseLock(t, queue, "w1")
	if second.Waiter != "w2" || second.Ticket != 2 || second.Depth != 0 || second.Freed || second.Revision != 5 {
		t.Fatalf("Release(w1) = %+v, want w2 granted at revision 5", second)
	}
	freed := releaseLock(t, queue, "w2")
	if !freed.Freed || freed.Waiter != "" || freed.Holder != "w2" || freed.Revision != 6 {
		t.Fatalf("Release(w2) = %+v, want the lock freed at revision 6", freed)
	}
	if view, ok := queue.Holder(); ok || view.Waiter != "" {
		t.Fatalf("Holder() after the final release = %+v/%v, want no holder", view, ok)
	}
	if _, err := queue.Release("w2", 6); !errors.Is(err, impl.ErrNotHolder) {
		t.Fatalf("Release without the lock = %v, want ErrNotHolder", err)
	}
	stats := queue.Stats()
	if stats.Acquired != 3 || stats.Granted != 3 || stats.Depth != 0 || stats.Held {
		t.Fatalf("Stats() = %+v, want three acquisitions and three grants", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireRemovesTimedOutWaiters(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 1010)
	acquireLock(t, queue, "w2", 1030)
	acquireLock(t, queue, "w3", 1050)
	if _, err := queue.Advance(1010); err != nil {
		t.Fatalf("Advance(1010): %v", err)
	}
	report := expireWaiters(t, queue, 1010)
	if report.Now != 1010 || report.Removed != 1 || report.Revision != 5 {
		t.Fatalf("Expire(1010) = %+v, want one waiter removed at revision 5", report)
	}
	wantTickets(t, "Waiters() after the first expiry", queue.Waiters(), []uint64{2, 3})
	if got := queue.LastExpire(); got != report {
		t.Fatalf("LastExpire() = %+v, want %+v", got, report)
	}
	if _, err := queue.Expire(1000); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Expire before the current clock = %v, want ErrArgument", err)
	}
	again := expireWaiters(t, queue, 1010)
	if again.Removed != 0 || again.Revision != 5 {
		t.Fatalf("repeated Expire(1010) = %+v, want no removal and no revision bump", again)
	}
	last := expireWaiters(t, queue, 1050)
	if last.Removed != 2 || last.Revision != 6 {
		t.Fatalf("Expire(1050) = %+v, want the remaining two removed at revision 6", last)
	}
	if got := queue.Waiters(); len(got) != 0 {
		t.Fatalf("Waiters() = %+v, want none", got)
	}
	if view, ok := queue.Holder(); !ok || view.Waiter != "h0" {
		t.Fatalf("Holder() after the expiry = %+v/%v, want the holder untouched", view, ok)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortWakeKeepsHolderAndQueue(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 2000)
	plan := prepareWake(t, queue, "h0")
	wantNoLockErr(t, queue.AbortWake(plan.ID), "AbortWake")
	if got := queue.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after abort = %d, want 0", got)
	}
	if view, ok := queue.Holder(); !ok || view.Waiter != "h0" {
		t.Fatalf("Holder() after abort = %+v/%v, want h0 kept", view, ok)
	}
	if got := queue.QueueDepth(); got != 1 {
		t.Fatalf("QueueDepth() after abort = %d, want 1", got)
	}
	if _, err := queue.Grant(plan.ID, queue.Generation()); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("Grant of an aborted plan = %v, want ErrNoPlan", err)
	}
	if err := queue.AbortWake(plan.ID); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("repeated AbortWake = %v, want ErrNoPlan", err)
	}
	free := newLock(t)
	acquireLock(t, free, "h0", 2000)
	if _, err := free.PrepareRelease("h0", free.Generation()); !errors.Is(err, impl.ErrNoWaiter) {
		t.Fatalf("PrepareRelease with an empty queue = %v, want ErrNoWaiter", err)
	}
	if err := free.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedLockWrites(t *testing.T) {
	queue := newLock(t)
	if _, err := queue.Acquire("", 2000); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Acquire with an empty waiter = %v, want ErrArgument", err)
	}
	if _, err := queue.Acquire("h0", 1000); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Acquire with a deadline at the current clock = %v, want ErrArgument", err)
	}
	acquireLock(t, queue, "h0", 2000)
	if _, err := queue.Acquire("h0", 2000); !errors.Is(err, impl.ErrDuplicateWaiter) {
		t.Fatalf("Acquire of the holder = %v, want ErrDuplicateWaiter", err)
	}
	acquireLock(t, queue, "w1", 1010)
	if _, err := queue.Acquire("w1", 1010); !errors.Is(err, impl.ErrDuplicateWaiter) {
		t.Fatalf("Acquire of a queued waiter = %v, want ErrDuplicateWaiter", err)
	}
	if _, err := queue.Acquire("w2", 999); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Acquire with a deadline in the past = %v, want ErrArgument", err)
	}
	if _, err := queue.PrepareRelease("w1", queue.Generation()); !errors.Is(err, impl.ErrNotHolder) {
		t.Fatalf("PrepareRelease by a waiter = %v, want ErrNotHolder", err)
	}
	if _, err := queue.PrepareRelease("h0", queue.Generation()+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("PrepareRelease at a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	plan, err := queue.PrepareRelease("h0", queue.Generation())
	if err != nil {
		t.Fatalf("PrepareRelease: %v", err)
	}
	if _, err := queue.Grant(plan.ID, queue.Generation()+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Grant at a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	if _, err := queue.Grant(99, queue.Generation()); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("Grant of an unknown plan = %v, want ErrNoPlan", err)
	}
	if err := queue.Cancel("h0"); !errors.Is(err, impl.ErrNotQueued) {
		t.Fatalf("Cancel of the holder = %v, want ErrNotQueued", err)
	}
	if err := queue.Cancel("ghost"); !errors.Is(err, impl.ErrNotQueued) {
		t.Fatalf("Cancel of an unknown waiter = %v, want ErrNotQueued", err)
	}
	if _, err := queue.Release("h0", queue.Generation()); err != nil {
		t.Fatalf("Release(h0): %v", err)
	}
	if _, err := queue.Release("h0", queue.Generation()); !errors.Is(err, impl.ErrNotHolder) {
		t.Fatalf("Release without the lock = %v, want ErrNotHolder", err)
	}
	if got := queue.Stats().Rejected; got != 12 {
		t.Fatalf("Stats().Rejected = %d, want 12", got)
	}
	if view, ok := queue.Holder(); !ok || view.Waiter != "w1" || view.Revision != 3 {
		t.Fatalf("Holder() = %+v/%v, want w1 at revision 3", view, ok)
	}
	if got := queue.Summary(); got != (impl.Summary{Held: true, Plans: 1, NextTicket: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want the granted holder and one open plan", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStaleGenerationRejectedPerCall(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 1010)
	base := queue.Generation()
	if _, err := queue.PrepareRelease("h0", base+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("PrepareRelease with a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	if _, err := queue.Release("h0", base-1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Release with a stale generation = %v, want ErrStaleGeneration", err)
	}
	plan := prepareWake(t, queue, "h0")
	if _, err := queue.Grant(plan.ID, base+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Grant with a generation that is not current = %v, want ErrStaleGeneration", err)
	}
	if view, ok := queue.Holder(); !ok || view.Waiter != "h0" {
		t.Fatalf("Holder() after rejected grants = %+v/%v, want h0 kept", view, ok)
	}
	receipt := grantWake(t, queue, plan.ID)
	if receipt.Waiter != "w1" || receipt.Revision != 3 {
		t.Fatalf("Grant = %+v, want w1 granted at revision 3", receipt)
	}
	if got := queue.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCancelRemovesWaiterByTicket(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 2000)
	acquireLock(t, queue, "w2", 2000)
	acquireLock(t, queue, "w3", 2000)
	wantNoLockErr(t, queue.Cancel("w2"), "Cancel(w2)")
	if got := queue.QueueDepth(); got != 2 {
		t.Fatalf("QueueDepth() after cancel = %d, want 2", got)
	}
	wantTickets(t, "Waiters() after cancel", queue.Waiters(), []uint64{1, 3})
	if got := queue.NextTicket(); got != 4 {
		t.Fatalf("NextTicket() after cancel = %d, want 4", got)
	}
	if err := queue.Cancel("w2"); !errors.Is(err, impl.ErrNotQueued) {
		t.Fatalf("repeated Cancel = %v, want ErrNotQueued", err)
	}
	first := releaseLock(t, queue, "h0")
	if first.Waiter != "w1" || first.Depth != 1 {
		t.Fatalf("Release(h0) = %+v, want w1 granted", first)
	}
	second := releaseLock(t, queue, "w1")
	if second.Waiter != "w3" || second.Depth != 0 {
		t.Fatalf("Release(w1) = %+v, want w3 granted", second)
	}
	stats := queue.Stats()
	if stats.Acquired != 4 || stats.Granted != 2 || stats.Canceled != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want four acquisitions, two grants and one cancel", stats)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWaiterAndPlanBudgets(t *testing.T) {
	cfg := impl.Config{MaxWaiters: 2, MaxPlans: 1, MaxScan: 16}
	queue := impl.NewLockQueueFairness(cfg)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 2000)
	acquireLock(t, queue, "w2", 2000)
	if _, err := queue.Acquire("w3", 2000); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("Acquire past the wait budget = %v, want ErrWaitLimit", err)
	}
	plan := prepareWake(t, queue, "h0")
	if _, err := queue.PrepareRelease("h0", queue.Generation()); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("PrepareRelease past the plan budget = %v, want ErrPlanLimit", err)
	}
	wantNoLockErr(t, queue.AbortWake(plan.ID), "AbortWake")
	receipt := releaseLock(t, queue, "h0")
	if receipt.Waiter != "w1" || receipt.Depth != 1 {
		t.Fatalf("Release(h0) = %+v, want w1 granted", receipt)
	}
	if got := queue.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := queue.Summary(); got != (impl.Summary{Held: true, Depth: 1, NextTicket: 3, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one queue and one holder", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTicketSequenceAcrossChurn(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	acquireLock(t, queue, "w1", 2000)
	acquireLock(t, queue, "w2", 2000)
	acquireLock(t, queue, "w3", 2000)
	wantNoLockErr(t, queue.Cancel("w2"), "Cancel(w2)")
	acquireLock(t, queue, "w4", 2000)
	if got := queue.NextTicket(); got != 5 {
		t.Fatalf("NextTicket() = %d, want 5", got)
	}
	if got := queue.QueueDepth(); got != 3 {
		t.Fatalf("QueueDepth() = %d, want 3", got)
	}
	wantTickets(t, "Waiters()", queue.Waiters(), []uint64{1, 3, 4})
	first := releaseLock(t, queue, "h0")
	second := releaseLock(t, queue, first.Waiter)
	third := releaseLock(t, queue, second.Waiter)
	freed := releaseLock(t, queue, third.Waiter)
	if first.Waiter != "w1" || second.Waiter != "w3" || third.Waiter != "w4" || !freed.Freed {
		t.Fatalf("grant order = %s, %s, %s, freed=%v, want w1, w3, w4, freed", first.Waiter, second.Waiter, third.Waiter, freed.Freed)
	}
	stats := queue.Stats()
	if stats.Acquired != 5 || stats.Granted != 4 || stats.Canceled != 1 || stats.Depth != 0 || stats.Held {
		t.Fatalf("Stats() = %+v, want five acquisitions and four grants", stats)
	}
	if got := queue.Summary(); got != (impl.Summary{NextTicket: 5, Revision: 10}) {
		t.Fatalf("Summary() = %+v, want the ticket sequence kept at 5", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsTicketsAndPlan(t *testing.T) {
	source := newLock(t)
	acquireLock(t, source, "h0", 2000)
	acquireLock(t, source, "w1", 1010)
	acquireLock(t, source, "w2", 1030)
	plan := prepareWake(t, source, "h0")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLockQueueFairness(impl.Config{MaxWaiters: 9, MaxPlans: 9, MaxScan: 90})
	wantNoLockErr(t, fresh.Restore(data), "Restore")
	if got := fresh.Config(); got != testLockConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testLockConfig())
	}
	if got := fresh.Now(); got != 1000 {
		t.Fatalf("Now() after restore = %d, want 1000", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if view, ok := fresh.Holder(); !ok || view != (impl.HolderView{Waiter: "h0", Since: 1000, Revision: 1}) {
		t.Fatalf("Holder() after restore = %+v/%v, want h0", view, ok)
	}
	want := []impl.WaiterView{
		{Waiter: "w1", Ticket: 1, Deadline: 1010, Revision: 2},
		{Waiter: "w2", Ticket: 2, Deadline: 1030, Revision: 3},
	}
	if got := fresh.Waiters(); !slices.Equal(got, want) {
		t.Fatalf("Waiters() after restore = %+v, want %+v", got, want)
	}
	if got := fresh.QueueDepth(); got != 2 {
		t.Fatalf("QueueDepth() after restore = %d, want 2", got)
	}
	if got := fresh.NextTicket(); got != 3 {
		t.Fatalf("NextTicket() after restore = %d, want 3", got)
	}
	if got := fresh.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() after restore = %d, want 1", got)
	}
	receipt := grantWake(t, fresh, plan.ID)
	if receipt.Waiter != "w1" || receipt.Revision != 4 {
		t.Fatalf("Grant after restore = %+v, want w1 granted at revision 4", receipt)
	}
	second := releaseLock(t, fresh, "w1")
	if second.Waiter != "w2" || second.Revision != 5 {
		t.Fatalf("Release after restore = %+v, want w2 granted at revision 5", second)
	}
	stats := fresh.Stats()
	if stats.Acquired != 3 || stats.Granted != 2 || stats.Restores != 1 || stats.Depth != 0 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	source := newLock(t)
	acquireLock(t, source, "h0", 2000)
	acquireLock(t, source, "w1", 1010)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newLock(t)
	wantNoLockErr(t, fresh.Restore(data), "Restore")
	beforeSummary := fresh.Summary()
	beforeGeneration := fresh.Generation()
	beforeNow := fresh.Now()
	beforeHolder, _ := fresh.Holder()
	beforeWaiters := fresh.Waiters()
	for _, payload := range [][]byte{nil, []byte("not-a-lock-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore of a %d byte payload = %v, want ErrSnapshot", len(payload), err)
		}
		if got := fresh.Summary(); got != beforeSummary {
			t.Fatalf("Summary() after a rejected payload = %+v, want %+v", got, beforeSummary)
		}
		if got := fresh.Generation(); got != beforeGeneration {
			t.Fatalf("Generation() after a rejected payload = %d, want %d", got, beforeGeneration)
		}
		if got := fresh.Now(); got != beforeNow {
			t.Fatalf("Now() after a rejected payload = %d, want %d", got, beforeNow)
		}
		if got, ok := fresh.Holder(); !ok || got != beforeHolder {
			t.Fatalf("Holder() after a rejected payload = %+v/%v, want %+v", got, ok, beforeHolder)
		}
		if got := fresh.Waiters(); !slices.Equal(got, beforeWaiters) {
			t.Fatalf("Waiters() after a rejected payload = %+v, want %+v", got, beforeWaiters)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAcquiresOnDistinctWaiters(t *testing.T) {
	queue := newLock(t)
	acquireLock(t, queue, "h0", 2000)
	waiters := []string{"w1", "w2", "w3", "w4", "w5", "w6"}
	var wg sync.WaitGroup
	receipts := make(chan impl.AcquireReceipt, len(waiters))
	failures := make(chan error, len(waiters))
	for _, waiter := range waiters {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			receipt, err := queue.Acquire(name, 2000)
			if err != nil {
				failures <- err
				return
			}
			receipts <- receipt
		}(waiter)
	}
	wg.Wait()
	close(failures)
	close(receipts)
	for err := range failures {
		t.Fatalf("Acquire: %v", err)
	}
	seenTickets := make(map[uint64]struct{}, len(waiters))
	for receipt := range receipts {
		if receipt.Holder {
			t.Fatalf("parallel Acquire(%s) took the lock instead of queueing", receipt.Waiter)
		}
		if _, ok := seenTickets[receipt.Ticket]; ok {
			t.Fatalf("ticket %d was handed out twice", receipt.Ticket)
		}
		seenTickets[receipt.Ticket] = struct{}{}
	}
	if len(seenTickets) != len(waiters) {
		t.Fatalf("handed out %d tickets, want %d", len(seenTickets), len(waiters))
	}
	if got := queue.QueueDepth(); got != 6 {
		t.Fatalf("QueueDepth() = %d, want 6", got)
	}
	if got := queue.NextTicket(); got != 7 {
		t.Fatalf("NextTicket() = %d, want 7", got)
	}
	stats := queue.Stats()
	if stats.Acquired != 7 || stats.Granted != 0 || stats.Rejected != 0 || stats.Depth != 6 || !stats.Held {
		t.Fatalf("Stats() = %+v, want seven acquisitions with six waiting", stats)
	}
	if got := queue.Summary(); got != (impl.Summary{Held: true, Depth: 6, NextTicket: 7, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want six waiters behind one holder", got)
	}
	if err := queue.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
