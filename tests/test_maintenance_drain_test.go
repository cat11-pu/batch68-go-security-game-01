package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-maintenance-drain"
)

func testMaintenanceConfig() impl.Config {
	return impl.Config{
		MaxSessions: 6,
		MaxBatch:    3,
		MaxSeals:    3,
		MaxScan:     32,
	}
}

func newMaintenance(t *testing.T) *impl.MaintenanceDrain {
	t.Helper()
	return impl.NewMaintenanceDrain(testMaintenanceConfig())
}

func beginSession(t *testing.T, ledger *impl.MaintenanceDrain, session string) impl.SessionView {
	t.Helper()
	view, err := ledger.BeginSession(session)
	if err != nil {
		t.Fatalf("BeginSession(%s): %v", session, err)
	}
	return view
}

func commitSession(t *testing.T, ledger *impl.MaintenanceDrain, session string, epoch uint64) impl.SessionView {
	t.Helper()
	view, err := ledger.CommitSession(session, epoch)
	if err != nil {
		t.Fatalf("CommitSession(%s, %d): %v", session, epoch, err)
	}
	return view
}

func openMaintenance(t *testing.T, ledger *impl.MaintenanceDrain) impl.MaintenanceView {
	t.Helper()
	view, err := ledger.BeginMaintenance()
	if err != nil {
		t.Fatalf("BeginMaintenance: %v", err)
	}
	return view
}

func drainSession(t *testing.T, ledger *impl.MaintenanceDrain, session string, epoch uint64) impl.DrainReceipt {
	t.Helper()
	receipt, err := ledger.DrainSession(session, epoch)
	if err != nil {
		t.Fatalf("DrainSession(%s, %d): %v", session, epoch, err)
	}
	checkMaintenanceScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func sealDrainBatch(t *testing.T, ledger *impl.MaintenanceDrain, epoch uint64) impl.SealReport {
	t.Helper()
	report, err := ledger.SealBatch(epoch)
	if err != nil {
		t.Fatalf("SealBatch(%d): %v", epoch, err)
	}
	checkMaintenanceScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkMaintenanceScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d sessions, want between 1 and %d", scanned, max)
	}
}

func wantMaintenanceStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewMaintenanceReportsEmptyState(t *testing.T) {
	ledger := impl.NewMaintenanceDrain(testMaintenanceConfig())
	if got := ledger.Config(); got != testMaintenanceConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testMaintenanceConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.SessionCount(); got != 0 {
		t.Fatalf("SessionCount() = %d, want 0", got)
	}
	if got := ledger.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions() = %v, want none", got)
	}
	if got := ledger.PendingSessions(); len(got) != 0 {
		t.Fatalf("PendingSessions() = %v, want none", got)
	}
	if got := ledger.DrainedSessions(); len(got) != 0 {
		t.Fatalf("DrainedSessions() = %v, want none", got)
	}
	if got := ledger.DrainedCount(); got != 0 {
		t.Fatalf("DrainedCount() = %d, want 0", got)
	}
	if got := ledger.Batches(); len(got) != 0 {
		t.Fatalf("Batches() = %+v, want none", got)
	}
	if view, ok := ledger.Maintenance(); ok || view.Active {
		t.Fatalf("Maintenance() = %+v/%v, want no open window", view, ok)
	}
	if view, ok := ledger.Session("sess-1"); ok || view.Session != "" {
		t.Fatalf("Session(sess-1) = %+v/%v, want no session", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastSession(); got != (impl.SessionView{}) {
		t.Fatalf("LastSession() = %+v, want zero", got)
	}
	if got := ledger.LastDrain(); got != (impl.DrainReceipt{}) {
		t.Fatalf("LastDrain() = %+v, want zero", got)
	}
	if got := ledger.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensMaintenanceBudget(t *testing.T) {
	ledger := newMaintenance(t)
	wide := impl.Config{
		MaxSessions: 10,
		MaxBatch:    4,
		MaxSeals:    4,
		MaxScan:     40,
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
	if got := beginSession(t, ledger, "alice"); got != (impl.SessionView{Session: "alice", Pending: true, Epoch: 0, Revision: 1}) {
		t.Fatalf("BeginSession(alice) = %+v, want a pending admission at revision 1", got)
	}
	if got := commitSession(t, ledger, "alice", 0); got != (impl.SessionView{Session: "alice", Online: true, Epoch: 0, Revision: 2}) {
		t.Fatalf("CommitSession(alice) = %+v, want an online session at revision 2", got)
	}
	if view, ok := ledger.Session("alice"); !ok || view != (impl.SessionView{Session: "alice", Online: true, Epoch: 0, Revision: 2}) {
		t.Fatalf("Session(alice) = %+v/%v, want the committed session", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 1, Online: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one online session", got)
	}
	stats := ledger.Stats()
	if stats.Begins != 1 || stats.Commits != 1 || stats.Sessions != 1 || stats.Online != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one admission and one commit", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newMaintenance(t)
	beginSession(t, ledger, "p0")
	commitSession(t, ledger, "p0", 0)
	beginSession(t, ledger, "p1")
	belowSessions := testMaintenanceConfig()
	belowSessions.MaxSessions = 1
	if err := ledger.Configure(belowSessions); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the held sessions = %v, want ErrConfig", err)
	}
	zeroBatch := testMaintenanceConfig()
	zeroBatch.MaxBatch = 0
	if err := ledger.Configure(zeroBatch); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a batch budget = %v, want ErrConfig", err)
	}
	zeroSeals := testMaintenanceConfig()
	zeroSeals.MaxSeals = 0
	if err := ledger.Configure(zeroSeals); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a seal budget = %v, want ErrConfig", err)
	}
	negativeScan := testMaintenanceConfig()
	negativeScan.MaxScan = -1
	if err := ledger.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testMaintenanceConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testMaintenanceConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 2, Online: 1, Pending: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want the two held sessions", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitSessionAdmitsOnlineSession(t *testing.T) {
	ledger := newMaintenance(t)
	pending := beginSession(t, ledger, "sess-1")
	if pending != (impl.SessionView{Session: "sess-1", Pending: true, Epoch: 0, Revision: 1}) {
		t.Fatalf("BeginSession(sess-1) = %+v, want a pending admission", pending)
	}
	wantMaintenanceStrings(t, "PendingSessions()", ledger.PendingSessions(), []string{"sess-1"})
	wantMaintenanceStrings(t, "Sessions() before the commit", ledger.Sessions(), nil)
	online := commitSession(t, ledger, "sess-1", 0)
	if online != (impl.SessionView{Session: "sess-1", Online: true, Epoch: 0, Revision: 2}) {
		t.Fatalf("CommitSession(sess-1) = %+v, want an online session", online)
	}
	wantMaintenanceStrings(t, "Sessions()", ledger.Sessions(), []string{"sess-1"})
	wantMaintenanceStrings(t, "PendingSessions() after the commit", ledger.PendingSessions(), nil)
	if got := ledger.SessionCount(); got != 1 {
		t.Fatalf("SessionCount() = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 1, Online: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one online session", got)
	}
	if got := ledger.LastSession(); got != online {
		t.Fatalf("LastSession() = %+v, want %+v", got, online)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMaintenanceDrainsAndSealsBatch(t *testing.T) {
	ledger := newMaintenance(t)
	beginSession(t, ledger, "sess-1")
	commitSession(t, ledger, "sess-1", 0)
	beginSession(t, ledger, "sess-2")
	commitSession(t, ledger, "sess-2", 0)
	window := openMaintenance(t, ledger)
	if window.Active != true || window.Epoch != 1 || window.Sessions != 2 || window.Drained != 0 || window.Sealed != 0 || window.Revision != 5 {
		t.Fatalf("BeginMaintenance() = %+v, want two online sessions under epoch 1", window)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	drained := drainSession(t, ledger, "sess-1", 1)
	if drained.Session != "sess-1" || drained.Batch != 1 || drained.Online != 1 || drained.Drained != 1 || drained.Revision != 6 {
		t.Fatalf("DrainSession(sess-1) = %+v, want the first batch entry at revision 6", drained)
	}
	wantMaintenanceStrings(t, "DrainedSessions()", ledger.DrainedSessions(), []string{"sess-1"})
	if view, ok := ledger.Session("sess-1"); !ok || view != (impl.SessionView{Session: "sess-1", Drained: true, Epoch: 0, Revision: 6}) {
		t.Fatalf("Session(sess-1) = %+v/%v, want the drained session", view, ok)
	}
	sealed := sealDrainBatch(t, ledger, 1)
	if sealed.Batch != 1 || sealed.Sealed != 1 || sealed.TotalSealed != 1 || sealed.Online != 1 || sealed.Drained != 0 || sealed.Revision != 7 {
		t.Fatalf("SealBatch(1) = %+v, want one sealed session at revision 7", sealed)
	}
	if got := ledger.Batches(); !slices.Equal(got, []impl.BatchView{{Batch: 1, Sealed: 1, Revision: 7}}) {
		t.Fatalf("Batches() = %+v, want one retained batch", got)
	}
	if view, ok := ledger.Session("sess-1"); !ok || !view.Sealed || view.Online || view.Drained {
		t.Fatalf("Session(sess-1) after the seal = %+v/%v, want a sealed session", view, ok)
	}
	wantMaintenanceStrings(t, "DrainedSessions() after the seal", ledger.DrainedSessions(), nil)
	closed := mustEndMaintenance(t, ledger, 1)
	if closed.Active != false || closed.Epoch != 2 || closed.Sessions != 1 || closed.Sealed != 1 || closed.Revision != 8 {
		t.Fatalf("EndMaintenance(1) = %+v, want the window closed under epoch 2", closed)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 2, Online: 1, Sealed: 1, Batches: 1, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want one online and one sealed session", got)
	}
	stats := ledger.Stats()
	if stats.Begins != 2 || stats.Commits != 2 || stats.Drains != 1 || stats.Seals != 1 || stats.SealedSessions != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want one drain and one seal", stats)
	}
}

func mustEndMaintenance(t *testing.T, ledger *impl.MaintenanceDrain, epoch uint64) impl.MaintenanceView {
	t.Helper()
	view, err := ledger.EndMaintenance(epoch)
	if err != nil {
		t.Fatalf("EndMaintenance(%d): %v", epoch, err)
	}
	return view
}

func TestAbortSessionDropsPending(t *testing.T) {
	ledger := newMaintenance(t)
	beginSession(t, ledger, "sess-1")
	view, err := ledger.AbortSession("sess-1")
	if err != nil {
		t.Fatalf("AbortSession(sess-1): %v", err)
	}
	if view != (impl.SessionView{Session: "sess-1", Revision: 2}) {
		t.Fatalf("AbortSession(sess-1) = %+v, want the dropped admission at revision 2", view)
	}
	if got, ok := ledger.Session("sess-1"); ok || got.Session != "" {
		t.Fatalf("Session(sess-1) = %+v/%v, want the admission gone", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Revision: 2}) {
		t.Fatalf("Summary() = %+v, want an empty ledger", got)
	}
	if got := ledger.Stats().Aborts; got != 1 {
		t.Fatalf("Stats().Aborts = %d, want 1", got)
	}
	again := beginSession(t, ledger, "sess-1")
	if again != (impl.SessionView{Session: "sess-1", Pending: true, Epoch: 0, Revision: 3}) {
		t.Fatalf("BeginSession(sess-1) after the abort = %+v, want a fresh admission", again)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 1, Pending: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one pending session", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMaintenanceWindowsAdvanceGeneration(t *testing.T) {
	ledger := newMaintenance(t)
	beginSession(t, ledger, "sess-1")
	commitSession(t, ledger, "sess-1", 0)
	openMaintenance(t, ledger)
	drainSession(t, ledger, "sess-1", 1)
	sealDrainBatch(t, ledger, 1)
	mustEndMaintenance(t, ledger, 1)
	beginSession(t, ledger, "sess-2")
	commitSession(t, ledger, "sess-2", 2)
	second := openMaintenance(t, ledger)
	if second.Epoch != 3 || second.Active != true || second.Sessions != 1 || second.Revision != 9 {
		t.Fatalf("second BeginMaintenance() = %+v, want epoch 3 over one online session", second)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	mustEndMaintenance(t, ledger, 3)
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4 after the second window", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 2, Online: 1, Sealed: 1, Batches: 1, Revision: 10}) {
		t.Fatalf("Summary() = %+v, want the sealed first session and the online second session", got)
	}
	if got := ledger.Batches(); !slices.Equal(got, []impl.BatchView{{Batch: 1, Sealed: 1, Revision: 5}}) {
		t.Fatalf("Batches() = %+v, want the first batch retained", got)
	}
}

func TestRejectUnknownAndDuplicateSessions(t *testing.T) {
	ledger := newMaintenance(t)
	if _, err := ledger.BeginSession(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginSession with an empty identifier = %v, want ErrArgument", err)
	}
	beginSession(t, ledger, "sess-1")
	if _, err := ledger.BeginSession("sess-1"); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("repeated BeginSession = %v, want ErrDuplicateSession", err)
	}
	if _, err := ledger.CommitSession("ghost", 0); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("CommitSession for an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.AbortSession("ghost"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("AbortSession for an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.CommitSession("sess-1", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitSession under a future epoch = %v, want ErrStaleGeneration", err)
	}
	commitSession(t, ledger, "sess-1", 0)
	if _, err := ledger.CommitSession("sess-1", 0); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("repeated CommitSession = %v, want ErrSessionState", err)
	}
	if _, err := ledger.AbortSession("sess-1"); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("AbortSession on an online session = %v, want ErrSessionState", err)
	}
	if _, err := ledger.BeginSession("sess-1"); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("BeginSession for an online session = %v, want ErrDuplicateSession", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 1, Online: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the accepted session unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDrainsOutsideWindow(t *testing.T) {
	ledger := newMaintenance(t)
	beginSession(t, ledger, "sess-1")
	commitSession(t, ledger, "sess-1", 0)
	if _, err := ledger.DrainSession("sess-1", 0); !errors.Is(err, impl.ErrMaintenanceIdle) {
		t.Fatalf("DrainSession without a window = %v, want ErrMaintenanceIdle", err)
	}
	openMaintenance(t, ledger)
	if _, err := ledger.DrainSession("ghost", 1); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("DrainSession for an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := ledger.DrainSession("sess-1", 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("DrainSession under a future epoch = %v, want ErrStaleGeneration", err)
	}
	drainSession(t, ledger, "sess-1", 1)
	if _, err := ledger.DrainSession("sess-1", 1); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("repeated DrainSession = %v, want ErrSessionState", err)
	}
	if _, err := ledger.SealBatch(2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("SealBatch under a future epoch = %v, want ErrStaleGeneration", err)
	}
	if _, err := ledger.EndMaintenance(2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("EndMaintenance under a future epoch = %v, want ErrStaleGeneration", err)
	}
	sealDrainBatch(t, ledger, 1)
	mustEndMaintenance(t, ledger, 1)
	if _, err := ledger.SealBatch(1); !errors.Is(err, impl.ErrMaintenanceIdle) {
		t.Fatalf("SealBatch after the window = %v, want ErrMaintenanceIdle", err)
	}
	if _, err := ledger.DrainSession("sess-1", 1); !errors.Is(err, impl.ErrMaintenanceIdle) {
		t.Fatalf("DrainSession after the window = %v, want ErrMaintenanceIdle", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 1, Sealed: 1, Batches: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want the sealed session only", got)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
}

func TestSessionQuotaAndSealedTable(t *testing.T) {
	cfg := impl.Config{
		MaxSessions: 3,
		MaxBatch:    3,
		MaxSeals:    2,
		MaxScan:     32,
	}
	ledger := impl.NewMaintenanceDrain(cfg)
	for _, session := range []string{"p0", "p1", "p2"} {
		beginSession(t, ledger, session)
	}
	if _, err := ledger.BeginSession("p3"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("BeginSession past the session cap = %v, want ErrSessionLimit", err)
	}
	for _, session := range []string{"p0", "p1", "p2"} {
		commitSession(t, ledger, session, 0)
	}
	openMaintenance(t, ledger)
	drainSession(t, ledger, "p0", 1)
	report := sealDrainBatch(t, ledger, 1)
	if report.Sealed != 1 || report.TotalSealed != 1 || report.Revision != 9 {
		t.Fatalf("SealBatch(1) = %+v, want one sealed session at revision 9", report)
	}
	if got := ledger.Batches(); !slices.Equal(got, []impl.BatchView{{Batch: 1, Sealed: 1, Revision: 9}}) {
		t.Fatalf("Batches() = %+v, want one retained batch", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 3, Online: 2, Sealed: 1, Batches: 1, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want two online and one sealed session", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
}

func TestDrainBatchBudgetAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxSessions: 4,
		MaxBatch:    2,
		MaxSeals:    3,
		MaxScan:     16,
	}
	ledger := impl.NewMaintenanceDrain(cfg)
	for _, session := range []string{"p0", "p1", "p2"} {
		beginSession(t, ledger, session)
		commitSession(t, ledger, session, 0)
	}
	openMaintenance(t, ledger)
	drainSession(t, ledger, "p0", 1)
	drainSession(t, ledger, "p1", 1)
	if _, err := ledger.DrainSession("p2", 1); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("DrainSession past the batch cap = %v, want ErrBatchLimit", err)
	}
	if got := ledger.LastDrain(); got.Session != "p1" || got.Batch != 1 || got.Online != 1 || got.Drained != 2 || got.Revision != 9 {
		t.Fatalf("LastDrain() = %+v, want the accepted second drain", got)
	}
	report := sealDrainBatch(t, ledger, 1)
	if report.Batch != 1 || report.Sealed != 2 || report.TotalSealed != 2 || report.Online != 1 || report.Drained != 0 || report.Revision != 10 {
		t.Fatalf("SealBatch(1) = %+v, want the full batch sealed at revision 10", report)
	}
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 3, Online: 1, Sealed: 2, Batches: 1, Revision: 10}) {
		t.Fatalf("Summary() = %+v, want two sealed and one online session", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
}

func TestSnapshotRoundTripKeepsMaintenanceLedger(t *testing.T) {
	source := newMaintenance(t)
	for _, session := range []string{"sess-1", "sess-2", "sess-3"} {
		beginSession(t, source, session)
		commitSession(t, source, session, 0)
	}
	openMaintenance(t, source)
	drainSession(t, source, "sess-1", 1)
	drainSession(t, source, "sess-2", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMaintenanceDrain(impl.Config{
		MaxSessions: 10,
		MaxBatch:    5,
		MaxSeals:    5,
		MaxScan:     64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testMaintenanceConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	window, ok := fresh.Maintenance()
	if !ok || window.Active != true || window.Epoch != 1 || window.Sessions != 1 || window.Drained != 2 || window.Revision != 9 {
		t.Fatalf("Maintenance() after restore = %+v/%v, want the open window", window, ok)
	}
	if view, ok := fresh.Session("sess-1"); !ok || !view.Drained || view.Sealed || view.Epoch != 0 {
		t.Fatalf("Session(sess-1) after restore = %+v/%v, want the drained session", view, ok)
	}
	wantMaintenanceStrings(t, "Sessions() after restore", fresh.Sessions(), []string{"sess-3"})
	wantMaintenanceStrings(t, "DrainedSessions() after restore", fresh.DrainedSessions(), []string{"sess-1", "sess-2"})
	if got := fresh.Summary(); got != (impl.Summary{Sessions: 3, Online: 1, Drained: 2, Revision: 9}) {
		t.Fatalf("Summary() after restore = %+v, want three sessions with two drained", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	sealed := sealDrainBatch(t, fresh, 1)
	if sealed.Sealed != 2 || sealed.TotalSealed != 2 || sealed.Revision != 10 {
		t.Fatalf("SealBatch(1) after restore = %+v, want the restored batch sealed", sealed)
	}
	closed := mustEndMaintenance(t, fresh, 1)
	if closed.Epoch != 2 || closed.Sealed != 2 || closed.Revision != 11 {
		t.Fatalf("EndMaintenance(1) after restore = %+v, want the window closed", closed)
	}
	if got := fresh.Summary(); got != (impl.Summary{Sessions: 3, Online: 1, Sealed: 2, Batches: 1, Revision: 11}) {
		t.Fatalf("Summary() after the restored batch = %+v, want two sealed sessions", got)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newMaintenance(t)
	beginSession(t, source, "sess-1")
	commitSession(t, source, "sess-1", 0)
	openMaintenance(t, source)
	drainSession(t, source, "sess-1", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newMaintenance(t)
	beginSession(t, fresh, "other")
	openMaintenance(t, fresh)
	for i, payload := range [][]byte{nil, []byte("not-a-maintenance-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 1", i, got)
		}
		if got := fresh.Summary(); got != (impl.Summary{Sessions: 1, Pending: 1, Revision: 2}) {
			t.Fatalf("Summary() after rejected payload %d = %+v, want the held session unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAdmissionsOnDistinctSessions(t *testing.T) {
	ledger := newMaintenance(t)
	sessions := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(sessions))
	for _, session := range sessions {
		wg.Add(1)
		go func(session string) {
			defer wg.Done()
			if _, err := ledger.BeginSession(session); err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CommitSession(session, 0); err != nil {
				failures <- err
			}
		}(session)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("admission: %v", err)
	}
	if got := ledger.SessionCount(); got != 6 {
		t.Fatalf("SessionCount() = %d, want 6", got)
	}
	wantMaintenanceStrings(t, "Sessions()", ledger.Sessions(), sessions)
	if got := ledger.Summary(); got != (impl.Summary{Sessions: 6, Online: 6, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want six online sessions at revision 12", got)
	}
	stats := ledger.Stats()
	if stats.Begins != 6 || stats.Commits != 6 || stats.Rejected != 0 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six admissions over no rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMaintenanceTransitions(t *testing.T) {
	ledger := newMaintenance(t)
	if _, err := ledger.EndMaintenance(1); !errors.Is(err, impl.ErrMaintenanceIdle) {
		t.Fatalf("EndMaintenance without a window = %v, want ErrMaintenanceIdle", err)
	}
	openMaintenance(t, ledger)
	if _, err := ledger.BeginMaintenance(); !errors.Is(err, impl.ErrMaintenanceActive) {
		t.Fatalf("second BeginMaintenance = %v, want ErrMaintenanceActive", err)
	}
	if _, err := ledger.SealBatch(1); !errors.Is(err, impl.ErrNoBatch) {
		t.Fatalf("SealBatch on an empty batch = %v, want ErrNoBatch", err)
	}
	if _, err := ledger.EndMaintenance(2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("EndMaintenance under a future epoch = %v, want ErrStaleGeneration", err)
	}
	mustEndMaintenance(t, ledger, 1)
	if _, err := ledger.EndMaintenance(2); !errors.Is(err, impl.ErrMaintenanceIdle) {
		t.Fatalf("repeated EndMaintenance = %v, want ErrMaintenanceIdle", err)
	}
	openMaintenance(t, ledger)
	mustEndMaintenance(t, ledger, 3)
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Revision: 4}) {
		t.Fatalf("Summary() = %+v, want no sessions over four maintenance transitions", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
