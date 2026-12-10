package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-replication-latency-drop"
)

func testReplicationConfig() impl.Config {
	return impl.Config{
		MaxConns:      4,
		MaxBacklog:    4,
		MaxDropWindow: 4,
		MaxPending:    3,
		MaxScan:       32,
	}
}

func newReplication(t *testing.T) *impl.ReplicationLatencyDrop {
	t.Helper()
	return impl.NewReplicationLatencyDrop(testReplicationConfig())
}

func openConn(t *testing.T, ledger *impl.ReplicationLatencyDrop, conn string) impl.ConnView {
	t.Helper()
	view, err := ledger.Open(conn)
	if err != nil {
		t.Fatalf("Open(%s): %v", conn, err)
	}
	return view
}

func enqueueUpdate(t *testing.T, ledger *impl.ReplicationLatencyDrop, conn, update string, priority int) impl.EnqueueReceipt {
	t.Helper()
	receipt, err := ledger.Enqueue(conn, update, priority)
	if err != nil {
		t.Fatalf("Enqueue(%s, %s, %d): %v", conn, update, priority, err)
	}
	checkReplicationScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func beginEnqueue(t *testing.T, ledger *impl.ReplicationLatencyDrop, conn, update string, priority int) impl.EnqueuePlan {
	t.Helper()
	plan, err := ledger.BeginEnqueue(conn, update, priority)
	if err != nil {
		t.Fatalf("BeginEnqueue(%s, %s, %d): %v", conn, update, priority, err)
	}
	checkReplicationScan(t, plan.Scanned, ledger.Config().MaxScan)
	return plan
}

func commitEnqueue(t *testing.T, ledger *impl.ReplicationLatencyDrop, id, generation uint64) impl.EnqueueReceipt {
	t.Helper()
	receipt, err := ledger.CommitEnqueue(id, generation)
	if err != nil {
		t.Fatalf("CommitEnqueue(%d, %d): %v", id, generation, err)
	}
	checkReplicationScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func shapeQueue(t *testing.T, ledger *impl.ReplicationLatencyDrop, conn string, target int) impl.EvictReport {
	t.Helper()
	report, err := ledger.DropLowPriority(conn, target)
	if err != nil {
		t.Fatalf("DropLowPriority(%s, %d): %v", conn, target, err)
	}
	checkReplicationScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkReplicationScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d updates, want between 1 and %d", scanned, max)
	}
}

func wantQueue(t *testing.T, what string, got, want []impl.UpdateView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func wantDropped(t *testing.T, what string, got, want []impl.DroppedView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewReplicationReportsEmptyState(t *testing.T) {
	ledger := impl.NewReplicationLatencyDrop(testReplicationConfig())
	if got := ledger.Config(); got != testReplicationConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testReplicationConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ConnCount(); got != 0 {
		t.Fatalf("ConnCount() = %d, want 0", got)
	}
	if got := ledger.Conns(); len(got) != 0 {
		t.Fatalf("Conns() = %v, want none", got)
	}
	if view, ok := ledger.Conn("conn-1"); ok || view.Conn != "" {
		t.Fatalf("Conn(conn-1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.TotalBacklog(); got != 0 {
		t.Fatalf("TotalBacklog() = %d, want 0", got)
	}
	if got := ledger.Backlog("conn-1"); got != 0 {
		t.Fatalf("Backlog(conn-1) = %d, want 0", got)
	}
	if got := ledger.Queue("conn-1"); len(got) != 0 {
		t.Fatalf("Queue(conn-1) = %+v, want none", got)
	}
	if got := ledger.Dropped("conn-1"); len(got) != 0 {
		t.Fatalf("Dropped(conn-1) = %+v, want none", got)
	}
	if got := ledger.PendingEnqueues(); len(got) != 0 {
		t.Fatalf("PendingEnqueues() = %+v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastOpen(); got != (impl.ConnView{}) {
		t.Fatalf("LastOpen() = %+v, want zero", got)
	}
	if got := ledger.LastEnqueue(); got != (impl.EnqueueReceipt{}) {
		t.Fatalf("LastEnqueue() = %+v, want zero", got)
	}
	if got := ledger.LastEvict(); got != (impl.EvictReport{}) {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensReplicationBudget(t *testing.T) {
	ledger := newReplication(t)
	wide := impl.Config{
		MaxConns:      8,
		MaxBacklog:    6,
		MaxDropWindow: 6,
		MaxPending:    5,
		MaxScan:       40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() after a configure = %d, want 0", got)
	}
	view := openConn(t, ledger, "conn-1")
	if view != (impl.ConnView{Conn: "conn-1", Cap: 6, Generation: 1, Revision: 1}) {
		t.Fatalf("Open(conn-1) = %+v, want an empty queue at generation 1", view)
	}
	receipt := enqueueUpdate(t, ledger, "conn-1", "pos", 2)
	if receipt.Conn != "conn-1" || receipt.Update != "pos" || receipt.Priority != 2 || receipt.Backlog != 1 || receipt.Cap != 6 || receipt.Generation != 2 || receipt.Revision != 2 {
		t.Fatalf("Enqueue(conn-1, pos, 2) = %+v, want the first update at revision 2", receipt)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 1, Cap: 6, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one update under the widened cap", got)
	}
	stats := ledger.Stats()
	if stats.Opens != 1 || stats.Enqueues != 1 || stats.Conns != 1 || stats.Backlog != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one open over one enqueue", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newReplication(t)
	openConn(t, ledger, "conn-1")
	enqueueUpdate(t, ledger, "conn-1", "pos", 1)
	zeroConns := testReplicationConfig()
	zeroConns.MaxConns = 0
	if err := ledger.Configure(zeroConns); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a connection budget = %v, want ErrConfig", err)
	}
	zeroBacklog := testReplicationConfig()
	zeroBacklog.MaxBacklog = 0
	if err := ledger.Configure(zeroBacklog); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a backlog cap = %v, want ErrConfig", err)
	}
	zeroWindow := testReplicationConfig()
	zeroWindow.MaxDropWindow = 0
	if err := ledger.Configure(zeroWindow); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a drop window = %v, want ErrConfig", err)
	}
	zeroPending := testReplicationConfig()
	zeroPending.MaxPending = 0
	if err := ledger.Configure(zeroPending); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a staging budget = %v, want ErrConfig", err)
	}
	negativeScan := testReplicationConfig()
	negativeScan.MaxScan = -1
	if err := ledger.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testReplicationConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testReplicationConfig())
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 2", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 1, Cap: 4, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the held update unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEnqueueKeepsArrivalOrder(t *testing.T) {
	ledger := newReplication(t)
	openConn(t, ledger, "conn-1")
	enqueueUpdate(t, ledger, "conn-1", "pos", 1)
	enqueueUpdate(t, ledger, "conn-1", "anim-a", 3)
	enqueueUpdate(t, ledger, "conn-1", "anim-b", 2)
	wantQueue(t, "Queue(conn-1)", ledger.Queue("conn-1"), []impl.UpdateView{
		{Update: "pos", Priority: 1, Seq: 1},
		{Update: "anim-a", Priority: 3, Seq: 2},
		{Update: "anim-b", Priority: 2, Seq: 3},
	})
	if got := ledger.Backlog("conn-1"); got != 3 {
		t.Fatalf("Backlog(conn-1) = %d, want 3", got)
	}
	if got := ledger.TotalBacklog(); got != 3 {
		t.Fatalf("TotalBacklog() = %d, want 3", got)
	}
	if view, ok := ledger.Conn("conn-1"); !ok || view != (impl.ConnView{Conn: "conn-1", Backlog: 3, Cap: 4, Generation: 4, Revision: 4}) {
		t.Fatalf("Conn(conn-1) = %+v/%v, want three updates at generation 4", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 3, Cap: 4, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want three updates", got)
	}
	if got := ledger.LastEnqueue(); got.Update != "anim-b" || got.Backlog != 3 || got.Revision != 4 {
		t.Fatalf("LastEnqueue() = %+v, want the third update", got)
	}
	if got := ledger.Stats().Enqueues; got != 3 {
		t.Fatalf("Stats().Enqueues = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDropLowPriorityShapesQueue(t *testing.T) {
	ledger := newReplication(t)
	openConn(t, ledger, "conn-1")
	enqueueUpdate(t, ledger, "conn-1", "pos", 1)
	enqueueUpdate(t, ledger, "conn-1", "anim-a", 3)
	enqueueUpdate(t, ledger, "conn-1", "anim-b", 2)
	enqueueUpdate(t, ledger, "conn-1", "hp", 1)
	report := shapeQueue(t, ledger, "conn-1", 2)
	if report.Conn != "conn-1" || report.Dropped != 2 || report.Remaining != 2 || report.Cap != 4 || report.Generation != 6 || report.Revision != 6 {
		t.Fatalf("DropLowPriority(conn-1, 2) = %+v, want two drops at revision 6", report)
	}
	wantQueue(t, "Queue(conn-1)", ledger.Queue("conn-1"), []impl.UpdateView{
		{Update: "anim-a", Priority: 3, Seq: 2},
		{Update: "anim-b", Priority: 2, Seq: 3},
	})
	wantDropped(t, "Dropped(conn-1)", ledger.Dropped("conn-1"), []impl.DroppedView{
		{Update: "pos", Priority: 1, Seq: 1},
		{Update: "hp", Priority: 1, Seq: 4},
	})
	if view, ok := ledger.Conn("conn-1"); !ok || view != (impl.ConnView{Conn: "conn-1", Backlog: 2, Cap: 4, Dropped: 2, Generation: 6, Revision: 6}) {
		t.Fatalf("Conn(conn-1) after shaping = %+v/%v, want two updates left", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 2, Cap: 4, Dropped: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two queued and two dropped", got)
	}
	stats := ledger.Stats()
	if stats.Drops != 1 || stats.DroppedUpdates != 2 || stats.Backlog != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one shaping pass over two drops", stats)
	}
	if got := ledger.LastEvict(); got != report {
		t.Fatalf("LastEvict() = %+v, want %+v", got, report)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStagedEnqueueCommits(t *testing.T) {
	ledger := newReplication(t)
	openConn(t, ledger, "conn-1")
	first := beginEnqueue(t, ledger, "conn-1", "pos", 2)
	if first.ID != 1 || first.Conn != "conn-1" || first.Update != "pos" || first.Priority != 2 || first.Generation != 1 {
		t.Fatalf("BeginEnqueue(pos) = %+v, want a plan at generation 1", first)
	}
	if got := ledger.PendingEnqueues(); !slices.Equal(got, []impl.EnqueuePlan{first}) {
		t.Fatalf("PendingEnqueues() = %+v, want the staged plan", got)
	}
	if got := ledger.Backlog("conn-1"); got != 0 {
		t.Fatalf("Backlog(conn-1) after staging = %d, want 0", got)
	}
	receipt := commitEnqueue(t, ledger, first.ID, first.Generation)
	if receipt.Update != "pos" || receipt.Backlog != 1 || receipt.Generation != 2 || receipt.Revision != 2 {
		t.Fatalf("CommitEnqueue(first) = %+v, want the update queued at revision 2", receipt)
	}
	second := beginEnqueue(t, ledger, "conn-1", "anim", 1)
	if err := ledger.AbortEnqueue(second.ID); err != nil {
		t.Fatalf("AbortEnqueue(%d): %v", second.ID, err)
	}
	if got := ledger.PendingEnqueues(); len(got) != 0 {
		t.Fatalf("PendingEnqueues() after the abort = %+v, want none", got)
	}
	third := beginEnqueue(t, ledger, "conn-1", "hp", 3)
	last := commitEnqueue(t, ledger, third.ID, third.Generation)
	if last.Update != "hp" || last.Backlog != 2 || last.Generation != 3 || last.Revision != 3 {
		t.Fatalf("CommitEnqueue(third) = %+v, want the second update at revision 3", last)
	}
	wantQueue(t, "Queue(conn-1)", ledger.Queue("conn-1"), []impl.UpdateView{
		{Update: "pos", Priority: 2, Seq: 1},
		{Update: "hp", Priority: 3, Seq: 2},
	})
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 2, Cap: 4, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two queued updates", got)
	}
	if got := ledger.Stats().Aborts; got != 1 {
		t.Fatalf("Stats().Aborts = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConnectionsKeepIndependentBacklogs(t *testing.T) {
	ledger := newReplication(t)
	openConn(t, ledger, "conn-1")
	openConn(t, ledger, "conn-2")
	enqueueUpdate(t, ledger, "conn-1", "pos", 3)
	enqueueUpdate(t, ledger, "conn-2", "anim", 1)
	if view, ok := ledger.Conn("conn-1"); !ok || view.Backlog != 1 || view.Generation != 2 || view.Revision != 3 {
		t.Fatalf("Conn(conn-1) = %+v/%v, want its own update", view, ok)
	}
	if view, ok := ledger.Conn("conn-2"); !ok || view.Backlog != 1 || view.Generation != 2 || view.Revision != 4 {
		t.Fatalf("Conn(conn-2) = %+v/%v, want its own update", view, ok)
	}
	if got := ledger.Conns(); !slices.Equal(got, []string{"conn-1", "conn-2"}) {
		t.Fatalf("Conns() = %v, want both connections", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 2, Backlog: 2, Cap: 4, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two independent queues", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownConnectionsAndPlans(t *testing.T) {
	ledger := newReplication(t)
	if _, err := ledger.Open(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Open with an empty identifier = %v, want ErrArgument", err)
	}
	openConn(t, ledger, "conn-1")
	if _, err := ledger.Open("conn-1"); !errors.Is(err, impl.ErrDuplicateConn) {
		t.Fatalf("repeated Open = %v, want ErrDuplicateConn", err)
	}
	if _, err := ledger.Enqueue("ghost", "pos", 1); !errors.Is(err, impl.ErrUnknownConn) {
		t.Fatalf("Enqueue for an unknown connection = %v, want ErrUnknownConn", err)
	}
	if _, err := ledger.BeginEnqueue("ghost", "pos", 1); !errors.Is(err, impl.ErrUnknownConn) {
		t.Fatalf("BeginEnqueue for an unknown connection = %v, want ErrUnknownConn", err)
	}
	if _, err := ledger.CommitEnqueue(99, 1); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitEnqueue for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if err := ledger.AbortEnqueue(99); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortEnqueue for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if _, err := ledger.DropLowPriority("ghost", 1); !errors.Is(err, impl.ErrUnknownConn) {
		t.Fatalf("DropLowPriority for an unknown connection = %v, want ErrUnknownConn", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Cap: 4, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want the opened connection unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDropTargetsOutsideCap(t *testing.T) {
	ledger := newReplication(t)
	openConn(t, ledger, "conn-1")
	enqueueUpdate(t, ledger, "conn-1", "a", 1)
	enqueueUpdate(t, ledger, "conn-1", "b", 2)
	if _, err := ledger.DropLowPriority("conn-1", 5); !errors.Is(err, impl.ErrTarget) {
		t.Fatalf("DropLowPriority above the cap = %v, want ErrTarget", err)
	}
	if _, err := ledger.DropLowPriority("conn-1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DropLowPriority with a negative target = %v, want ErrArgument", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 2, Cap: 4, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want the two updates unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConnectionQuota(t *testing.T) {
	cfg := impl.Config{
		MaxConns:      2,
		MaxBacklog:    3,
		MaxDropWindow: 2,
		MaxPending:    2,
		MaxScan:       16,
	}
	ledger := impl.NewReplicationLatencyDrop(cfg)
	openConn(t, ledger, "c1")
	openConn(t, ledger, "c2")
	if _, err := ledger.Open("c3"); !errors.Is(err, impl.ErrConnLimit) {
		t.Fatalf("Open past the connection cap = %v, want ErrConnLimit", err)
	}
	wide := cfg
	wide.MaxConns = 3
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	openConn(t, ledger, "c3")
	if got := ledger.ConnCount(); got != 3 {
		t.Fatalf("ConnCount() = %d, want 3", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 3, Cap: 3, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three empty queues", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPendingAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxConns:      2,
		MaxBacklog:    4,
		MaxDropWindow: 3,
		MaxPending:    2,
		MaxScan:       8,
	}
	ledger := impl.NewReplicationLatencyDrop(cfg)
	openConn(t, ledger, "conn-1")
	first := beginEnqueue(t, ledger, "conn-1", "pos", 1)
	second := beginEnqueue(t, ledger, "conn-1", "anim", 2)
	if _, err := ledger.BeginEnqueue("conn-1", "hp", 3); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginEnqueue past the staging cap = %v, want ErrPlanLimit", err)
	}
	if first.Scanned < 1 || first.Scanned > cfg.MaxScan {
		t.Fatalf("BeginEnqueue scanned %d updates, want within %d", first.Scanned, cfg.MaxScan)
	}
	receipt := commitEnqueue(t, ledger, first.ID, first.Generation)
	if receipt.Update != "pos" || receipt.Backlog != 1 || receipt.Revision != 2 {
		t.Fatalf("CommitEnqueue(first) = %+v, want the first update at revision 2", receipt)
	}
	if err := ledger.AbortEnqueue(second.ID); err != nil {
		t.Fatalf("AbortEnqueue(second): %v", err)
	}
	third := beginEnqueue(t, ledger, "conn-1", "hp", 3)
	last := commitEnqueue(t, ledger, third.ID, third.Generation)
	if last.Update != "hp" || last.Backlog != 2 || last.Revision != 3 {
		t.Fatalf("CommitEnqueue(third) = %+v, want the second update at revision 3", last)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 2, Cap: 4, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two queued updates", got)
	}
	stats := ledger.Stats()
	if stats.Enqueues != 2 || stats.Aborts != 1 || stats.Rejected != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two enqueues and one abort", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsReplicationLedger(t *testing.T) {
	source := newReplication(t)
	openConn(t, source, "conn-1")
	enqueueUpdate(t, source, "conn-1", "pos", 1)
	enqueueUpdate(t, source, "conn-1", "anim-a", 3)
	enqueueUpdate(t, source, "conn-1", "anim-b", 2)
	enqueueUpdate(t, source, "conn-1", "hp", 1)
	shapeQueue(t, source, "conn-1", 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewReplicationLatencyDrop(impl.Config{
		MaxConns:      8,
		MaxBacklog:    6,
		MaxDropWindow: 6,
		MaxPending:    5,
		MaxScan:       40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testReplicationConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if view, ok := fresh.Conn("conn-1"); !ok || view != (impl.ConnView{Conn: "conn-1", Backlog: 2, Cap: 4, Dropped: 2, Generation: 6, Revision: 6}) {
		t.Fatalf("Conn(conn-1) after restore = %+v/%v, want the shaped queue", view, ok)
	}
	wantQueue(t, "Queue(conn-1) after restore", fresh.Queue("conn-1"), []impl.UpdateView{
		{Update: "anim-a", Priority: 3, Seq: 2},
		{Update: "anim-b", Priority: 2, Seq: 3},
	})
	wantDropped(t, "Dropped(conn-1) after restore", fresh.Dropped("conn-1"), []impl.DroppedView{
		{Update: "pos", Priority: 1, Seq: 1},
		{Update: "hp", Priority: 1, Seq: 4},
	})
	if got := fresh.Summary(); got != (impl.Summary{Conns: 1, Backlog: 2, Cap: 4, Dropped: 2, Revision: 6}) {
		t.Fatalf("Summary() after restore = %+v, want two queued and two dropped", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	enqueueUpdate(t, fresh, "conn-1", "late", 2)
	if got := fresh.Backlog("conn-1"); got != 3 {
		t.Fatalf("Backlog(conn-1) after the restored enqueue = %d, want 3", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{Conns: 1, Backlog: 3, Cap: 4, Dropped: 2, Revision: 7}) {
		t.Fatalf("Summary() after the restored enqueue = %+v, want three queued updates", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newReplication(t)
	openConn(t, source, "m1")
	enqueueUpdate(t, source, "m1", "pos", 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newReplication(t)
	openConn(t, fresh, "x")
	enqueueUpdate(t, fresh, "x", "pos", 2)
	for i, payload := range [][]byte{nil, []byte("not-a-replication-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.Summary(); got != (impl.Summary{Conns: 1, Backlog: 1, Cap: 4, Revision: 2}) {
			t.Fatalf("Summary() after rejected payload %d = %+v, want the held update unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelEnqueuesOnDistinctConnections(t *testing.T) {
	ledger := newReplication(t)
	conns := []string{"c0", "c1", "c2", "c3"}
	var wg sync.WaitGroup
	failures := make(chan error, len(conns))
	for i, conn := range conns {
		wg.Add(1)
		go func(conn, update string) {
			defer wg.Done()
			if _, err := ledger.Open(conn); err != nil {
				failures <- err
				return
			}
			if _, err := ledger.Enqueue(conn, update, 2); err != nil {
				failures <- err
			}
		}(conn, []string{"u0", "u1", "u2", "u3"}[i])
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("replication enqueue: %v", err)
	}
	for _, conn := range conns {
		view, ok := ledger.Conn(conn)
		if !ok || view.Backlog != 1 || view.Generation != 2 || view.Cap != 4 {
			t.Fatalf("Conn(%s) = %+v/%v, want its own update", conn, view, ok)
		}
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 4, Backlog: 4, Cap: 4, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want four independent queues", got)
	}
	stats := ledger.Stats()
	if stats.Opens != 4 || stats.Enqueues != 4 || stats.Rejected != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four connections over four enqueues", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicatesAndPriorities(t *testing.T) {
	ledger := newReplication(t)
	openConn(t, ledger, "conn-1")
	if _, err := ledger.Enqueue("conn-1", "", 2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Enqueue with an empty update = %v, want ErrArgument", err)
	}
	if _, err := ledger.Enqueue("conn-1", "pos", 0); !errors.Is(err, impl.ErrPriority) {
		t.Fatalf("Enqueue with priority zero = %v, want ErrPriority", err)
	}
	if _, err := ledger.Enqueue("conn-1", "pos", 4); !errors.Is(err, impl.ErrPriority) {
		t.Fatalf("Enqueue above the priority range = %v, want ErrPriority", err)
	}
	enqueueUpdate(t, ledger, "conn-1", "pos", 1)
	if _, err := ledger.Enqueue("conn-1", "pos", 1); !errors.Is(err, impl.ErrDuplicateUpdate) {
		t.Fatalf("repeated Enqueue = %v, want ErrDuplicateUpdate", err)
	}
	enqueueUpdate(t, ledger, "conn-1", "a", 2)
	enqueueUpdate(t, ledger, "conn-1", "b", 2)
	enqueueUpdate(t, ledger, "conn-1", "c", 2)
	if _, err := ledger.Enqueue("conn-1", "d", 2); !errors.Is(err, impl.ErrBacklogFull) {
		t.Fatalf("Enqueue past the backlog cap = %v, want ErrBacklogFull", err)
	}
	if got := ledger.Backlog("conn-1"); got != 4 {
		t.Fatalf("Backlog(conn-1) = %d, want 4", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Conns: 1, Backlog: 4, Cap: 4, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want four queued updates", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
