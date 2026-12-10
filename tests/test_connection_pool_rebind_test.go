package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-connection-pool-rebind"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxIdle:    2,
		MaxOpen:    100,
		EvictBatch: 2,
		MaxScan:    32,
	}
}

func newPool(t *testing.T) *impl.ConnectionPoolRebind {
	t.Helper()
	return impl.NewConnectionPoolRebind(testConfig())
}

func mustBackend(t *testing.T, pool *impl.ConnectionPoolRebind, backend string, generation uint64) impl.BackendReport {
	t.Helper()
	report, err := pool.SetBackend(backend, generation)
	if err != nil {
		t.Fatalf("SetBackend(%s, %d): %v", backend, generation, err)
	}
	return report
}

func mustPreheat(t *testing.T, pool *impl.ConnectionPoolRebind, count int) impl.WarmReport {
	t.Helper()
	report, err := pool.Preheat(count, pool.BackendGeneration())
	if err != nil {
		t.Fatalf("Preheat(%d): %v", count, err)
	}
	checkScanned(t, report.Scanned, pool.Config().MaxScan)
	return report
}

func mustAcquire(t *testing.T, pool *impl.ConnectionPoolRebind) impl.AcquireReceipt {
	t.Helper()
	receipt, err := pool.Acquire(pool.BackendGeneration())
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	checkScanned(t, receipt.Scanned, pool.Config().MaxScan)
	return receipt
}

func mustRelease(t *testing.T, pool *impl.ConnectionPoolRebind, conn string) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := pool.Release(conn, pool.BackendGeneration())
	if err != nil {
		t.Fatalf("Release(%s): %v", conn, err)
	}
	return receipt
}

func mustEvictIdle(t *testing.T, pool *impl.ConnectionPoolRebind) impl.EvictReport {
	t.Helper()
	report, err := pool.EvictIdle(pool.BackendGeneration())
	if err != nil {
		t.Fatalf("EvictIdle: %v", err)
	}
	checkScanned(t, report.Scanned, pool.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantConns(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewPoolReportsEmptyState(t *testing.T) {
	pool := impl.NewConnectionPoolRebind(testConfig())
	if got := pool.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := pool.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := pool.Backend(); got != "" {
		t.Fatalf("Backend() = %q, want no backend", got)
	}
	if got := pool.BackendGeneration(); got != 1 {
		t.Fatalf("BackendGeneration() = %d, want 1", got)
	}
	if got := pool.Conns(); len(got) != 0 {
		t.Fatalf("Conns() = %v, want none", got)
	}
	if got := pool.BackendConns("backend-a"); len(got) != 0 {
		t.Fatalf("BackendConns(backend-a) = %v, want none", got)
	}
	if got := pool.IdleConns(); len(got) != 0 {
		t.Fatalf("IdleConns() = %v, want none", got)
	}
	if got := pool.InUseConns(); len(got) != 0 {
		t.Fatalf("InUseConns() = %v, want none", got)
	}
	if got := pool.IdleCount(); got != 0 {
		t.Fatalf("IdleCount() = %d, want 0", got)
	}
	if got := pool.OpenCount(); got != 0 {
		t.Fatalf("OpenCount() = %d, want 0", got)
	}
	if got := pool.InUseCount(); got != 0 {
		t.Fatalf("InUseCount() = %d, want 0", got)
	}
	if view, ok := pool.Conn("c1"); ok || view.Conn != "" {
		t.Fatalf("Conn(c1) = %+v/%v, want an unknown connection", view, ok)
	}
	if got := pool.Summary(); got != (impl.Summary{Generation: 1}) {
		t.Fatalf("Summary() = %+v, want an empty pool at generation one", got)
	}
	if got := pool.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := pool.LastAcquire(); got != (impl.AcquireReceipt{}) {
		t.Fatalf("LastAcquire() = %+v, want zero", got)
	}
	if got := pool.LastRelease(); got != (impl.ReleaseReceipt{}) {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if got := pool.LastEvict(); got != (impl.EvictReport{}) {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if got := pool.LastBackend(); got != (impl.BackendReport{}) {
		t.Fatalf("LastBackend() = %+v, want zero", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate() on an empty pool: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	pool := newPool(t)
	mustBackend(t, pool, "backend-a", 1)
	mustPreheat(t, pool, 2)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxIdle = 0 },
		func(c *impl.Config) { c.MaxOpen = 0 },
		func(c *impl.Config) { c.EvictBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := pool.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := pool.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := pool.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := pool.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	pool := newPool(t)
	wide := impl.Config{
		MaxIdle:    60,
		MaxOpen:    60,
		EvictBatch: 5,
		MaxScan:    48,
	}
	if err := pool.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := pool.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	mustBackend(t, pool, "backend-a", 1)
	warm := mustPreheat(t, pool, 60)
	warm.Scanned = 0
	if warm != (impl.WarmReport{Dialed: 60, Idle: 60, Open: 60, Revision: 2}) {
		t.Fatalf("Preheat(60) = %+v, want sixty idle connections", warm)
	}
	if got := len(pool.Conns()); got != 60 {
		t.Fatalf("Conns() has %d entries, want 60", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPreheatAndAcquireReuse(t *testing.T) {
	pool := newPool(t)
	report := mustBackend(t, pool, "backend-a", 1)
	if report.Backend != "backend-a" || report.Previous != "" || report.Generation != 2 {
		t.Fatalf("SetBackend(backend-a) = %+v, want the first backend at generation two", report)
	}
	if report.Closed != 0 || report.Idle != 0 || report.Revision != 1 {
		t.Fatalf("SetBackend(backend-a) = %+v, want an empty pool touched", report)
	}
	warm := mustPreheat(t, pool, 3)
	warm.Scanned = 0
	if warm != (impl.WarmReport{Dialed: 3, Idle: 3, Open: 3, Revision: 2}) {
		t.Fatalf("Preheat(3) = %+v, want three idle connections", warm)
	}
	first := mustAcquire(t, pool)
	first.Scanned = 0
	if first != (impl.AcquireReceipt{Conn: "c1", Backend: "backend-a", Generation: 2, Reused: true, Idle: 2, Open: 3, Revision: 3}) {
		t.Fatalf("Acquire() = %+v, want the first idle connection reused", first)
	}
	mustAcquire(t, pool)
	mustAcquire(t, pool)
	dialed := mustAcquire(t, pool)
	dialed.Scanned = 0
	if dialed != (impl.AcquireReceipt{Conn: "c4", Backend: "backend-a", Generation: 2, Reused: false, Idle: 0, Open: 4, Revision: 6}) {
		t.Fatalf("fourth Acquire() = %+v, want a freshly dialled connection", dialed)
	}
	wantConns(t, "Conns()", pool.Conns(), []string{"c1", "c2", "c3", "c4"})
	wantConns(t, "InUseConns()", pool.InUseConns(), []string{"c1", "c2", "c3", "c4"})
	wantConns(t, "IdleConns()", pool.IdleConns(), nil)
	if got := pool.InUseCount(); got != 4 {
		t.Fatalf("InUseCount() = %d, want 4", got)
	}
	if view, ok := pool.Conn("c1"); !ok || !view.InUse || view.Reuses != 1 || view.Generation != 2 {
		t.Fatalf("Conn(c1) = %+v/%v, want an in-use connection on its first reuse", view, ok)
	}
	released := mustRelease(t, pool, "c1")
	if released != (impl.ReleaseReceipt{Conn: "c1", Backend: "backend-a", Generation: 2, Idle: 1, Revision: 7}) {
		t.Fatalf("Release(c1) = %+v, want the connection parked", released)
	}
	again := mustAcquire(t, pool)
	if again.Conn != "c1" || !again.Reused {
		t.Fatalf("Acquire() = %+v, want the released connection reused", again)
	}
	if view, ok := pool.Conn("c1"); !ok || view.Reuses != 2 {
		t.Fatalf("Conn(c1) = %+v/%v, want two reuses", view, ok)
	}
	stats := pool.Stats()
	if stats.Preheated != 1 || stats.Acquires != 5 || stats.Releases != 1 || stats.Dialed != 4 {
		t.Fatalf("Stats() = %+v, want one preheat, five acquisitions and four dials", stats)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAcquireDialsWhenIdleEmpty(t *testing.T) {
	pool := newPool(t)
	mustBackend(t, pool, "backend-a", 1)
	first := mustAcquire(t, pool)
	first.Scanned = 0
	if first != (impl.AcquireReceipt{Conn: "c1", Backend: "backend-a", Generation: 2, Reused: false, Idle: 0, Open: 1, Revision: 2}) {
		t.Fatalf("Acquire() = %+v, want the first dialled connection", first)
	}
	second := mustAcquire(t, pool)
	if second.Conn == first.Conn {
		t.Fatalf("second Acquire() returned %s twice", second.Conn)
	}
	if second.Open != 2 || second.Idle != 0 || second.Reused {
		t.Fatalf("second Acquire() = %+v, want a second dialled connection", second)
	}
	wantConns(t, "InUseConns()", pool.InUseConns(), []string{"c1", "c2"})
	if got := pool.IdleCount(); got != 0 {
		t.Fatalf("IdleCount() = %d, want 0", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseEnforcesIdleBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxIdle = 2
	cfg.MaxOpen = 10
	pool := impl.NewConnectionPoolRebind(cfg)
	mustBackend(t, pool, "backend-a", 1)
	mustAcquire(t, pool)
	mustAcquire(t, pool)
	mustAcquire(t, pool)
	mustRelease(t, pool, "c1")
	mustRelease(t, pool, "c2")
	last := mustRelease(t, pool, "c3")
	if last != (impl.ReleaseReceipt{Conn: "c3", Backend: "backend-a", Generation: 2, Idle: 2, Revision: 7}) {
		t.Fatalf("Release(c3) = %+v, want the idle budget to close the least reused connection", last)
	}
	if _, ok := pool.Conn("c1"); ok {
		t.Fatal("Conn(c1) reported a connection closed by the idle budget")
	}
	wantConns(t, "Conns()", pool.Conns(), []string{"c2", "c3"})
	if got := pool.IdleCount(); got != 2 {
		t.Fatalf("IdleCount() = %d, want 2", got)
	}
	if got := pool.Stats().Closed; got != 1 {
		t.Fatalf("Stats().Closed = %d, want 1", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSetBackendClosesPreviousBackend(t *testing.T) {
	pool := newPool(t)
	mustBackend(t, pool, "backend-a", 1)
	mustPreheat(t, pool, 4)
	report := mustBackend(t, pool, "backend-b", 2)
	if report.Backend != "backend-b" || report.Previous != "backend-a" || report.Generation != 3 {
		t.Fatalf("SetBackend(backend-b) = %+v, want the second backend at generation three", report)
	}
	if report.Closed != 4 || report.Idle != 0 || report.Revision != 3 {
		t.Fatalf("SetBackend(backend-b) = %+v, want the four old connections closed", report)
	}
	if got := pool.Backend(); got != "backend-b" {
		t.Fatalf("Backend() = %s, want backend-b", got)
	}
	if got := pool.BackendGeneration(); got != 3 {
		t.Fatalf("BackendGeneration() = %d, want 3", got)
	}
	if got := len(pool.Conns()); got != 0 {
		t.Fatalf("Conns() has %d entries, want none after the switch", got)
	}
	mustPreheat(t, pool, 2)
	wantConns(t, "BackendConns(backend-b)", pool.BackendConns("backend-b"), []string{"c5", "c6"})
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndSameBackend(t *testing.T) {
	pool := newPool(t)
	if _, err := pool.SetBackend("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetBackend with an empty address = %v, want ErrArgument", err)
	}
	mustBackend(t, pool, "backend-a", 1)
	if _, err := pool.SetBackend("backend-a", 2); !errors.Is(err, impl.ErrSameBackend) {
		t.Fatalf("SetBackend to the same address = %v, want ErrSameBackend", err)
	}
	if _, err := pool.SetBackend("backend-b", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("SetBackend with an old generation = %v, want ErrStaleGeneration", err)
	}
	if got := pool.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := pool.Backend(); got != "backend-a" {
		t.Fatalf("Backend() = %s, want the rejected switches to keep backend-a", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownConnectionAndDoubleRelease(t *testing.T) {
	pool := newPool(t)
	mustBackend(t, pool, "backend-a", 1)
	acquired := mustAcquire(t, pool)
	if _, err := pool.Release("ghost", 2); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("Release of an unknown connection = %v, want ErrConnNotFound", err)
	}
	if err := pool.Close("ghost", 2); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("Close of an unknown connection = %v, want ErrConnNotFound", err)
	}
	mustRelease(t, pool, acquired.Conn)
	if _, err := pool.Release(acquired.Conn, 2); !errors.Is(err, impl.ErrNotInUse) {
		t.Fatalf("Release of an idle connection = %v, want ErrNotInUse", err)
	}
	if got := pool.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSwitchWhileConnectionsInUse(t *testing.T) {
	pool := newPool(t)
	mustBackend(t, pool, "backend-a", 1)
	mustAcquire(t, pool)
	mustAcquire(t, pool)
	if _, err := pool.SetBackend("backend-b", 2); !errors.Is(err, impl.ErrInUse) {
		t.Fatalf("SetBackend with connections in use = %v, want ErrInUse", err)
	}
	if got := pool.Backend(); got != "backend-a" {
		t.Fatalf("Backend() = %s, want the rejected switch to keep backend-a", got)
	}
	if got := pool.InUseCount(); got != 2 {
		t.Fatalf("InUseCount() = %d, want the two connections kept", got)
	}
	if got := pool.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPreheatWithoutBackendAndCloseInUse(t *testing.T) {
	pool := newPool(t)
	if _, err := pool.Preheat(1, 1); !errors.Is(err, impl.ErrBackendMissing) {
		t.Fatalf("Preheat without a backend = %v, want ErrBackendMissing", err)
	}
	mustBackend(t, pool, "backend-a", 1)
	acquired := mustAcquire(t, pool)
	if err := pool.Close(acquired.Conn, 2); !errors.Is(err, impl.ErrInUse) {
		t.Fatalf("Close of an in-use connection = %v, want ErrInUse", err)
	}
	if _, ok := pool.Conn(acquired.Conn); !ok {
		t.Fatal("Conn reported a connection closed by a rejected close")
	}
	if got := pool.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPoolBudgetRejectsExtraAcquires(t *testing.T) {
	cfg := testConfig()
	cfg.MaxIdle = 3
	cfg.MaxOpen = 3
	pool := impl.NewConnectionPoolRebind(cfg)
	mustBackend(t, pool, "backend-a", 1)
	mustPreheat(t, pool, 3)
	mustAcquire(t, pool)
	mustAcquire(t, pool)
	mustAcquire(t, pool)
	if _, err := pool.Acquire(2); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("Acquire past the connection budget = %v, want ErrPoolFull", err)
	}
	if got := len(pool.Conns()); got != 3 {
		t.Fatalf("Conns() has %d entries, want 3", got)
	}
	if got := pool.InUseCount(); got != 3 {
		t.Fatalf("InUseCount() = %d, want 3", got)
	}
	if got := pool.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictIdleRespectsBatch(t *testing.T) {
	cfg := testConfig()
	cfg.MaxIdle = 6
	cfg.EvictBatch = 2
	pool := impl.NewConnectionPoolRebind(cfg)
	mustBackend(t, pool, "backend-a", 1)
	mustPreheat(t, pool, 5)
	first := mustEvictIdle(t, pool)
	first.Scanned = 0
	if first != (impl.EvictReport{Closed: 2, Remaining: 3, Revision: 3}) {
		t.Fatalf("EvictIdle() = %+v, want two closed", first)
	}
	second := mustEvictIdle(t, pool)
	second.Scanned = 0
	if second != (impl.EvictReport{Closed: 2, Remaining: 1, Revision: 4}) {
		t.Fatalf("second EvictIdle() = %+v, want another two closed", second)
	}
	third := mustEvictIdle(t, pool)
	third.Scanned = 0
	if third != (impl.EvictReport{Closed: 1, Remaining: 0, Revision: 5}) {
		t.Fatalf("third EvictIdle() = %+v, want the last connection closed", third)
	}
	if got := pool.IdleCount(); got != 0 {
		t.Fatalf("IdleCount() = %d, want 0", got)
	}
	if got := len(pool.Conns()); got != 0 {
		t.Fatalf("Conns() has %d entries, want none", got)
	}
	if got := pool.Stats().Evicted; got != 5 {
		t.Fatalf("Stats().Evicted = %d, want 5", got)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsPool(t *testing.T) {
	source := newPool(t)
	mustBackend(t, source, "backend-a", 1)
	mustPreheat(t, source, 3)
	first := mustAcquire(t, source)
	second := mustAcquire(t, source)
	mustRelease(t, source, first.Conn)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewConnectionPoolRebind(impl.Config{
		MaxIdle:    10,
		MaxOpen:    100,
		EvictBatch: 5,
		MaxScan:    48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Backend(); got != "backend-a" {
		t.Fatalf("Backend() after restore = %s, want backend-a", got)
	}
	if got := fresh.BackendGeneration(); got != 2 {
		t.Fatalf("BackendGeneration() after restore = %d, want 2", got)
	}
	if got := len(fresh.Conns()); got != 3 {
		t.Fatalf("Conns() after restore has %d entries, want 3", len(fresh.Conns()))
	}
	if got := fresh.IdleCount(); got != 2 {
		t.Fatalf("IdleCount() after restore = %d, want 2", got)
	}
	if got := fresh.InUseCount(); got != 1 {
		t.Fatalf("InUseCount() after restore = %d, want 1", got)
	}
	if view, ok := fresh.Conn(second.Conn); !ok || !view.InUse {
		t.Fatalf("Conn(%s) after restore = %+v/%v, want the in-use connection", second.Conn, view, ok)
	}
	released := mustRelease(t, fresh, second.Conn)
	if released.Idle != 2 || len(fresh.Conns()) != 2 {
		t.Fatalf("Release(%s) after restore = %+v, want the idle budget enforced", second.Conn, released)
	}
	if view, ok := fresh.Conn(first.Conn); !ok || view.InUse {
		t.Fatalf("Conn(%s) after restore = %+v/%v, want the idle connection", first.Conn, view, ok)
	}
	acquired := mustAcquire(t, fresh)
	if acquired.Conn != first.Conn || !acquired.Reused {
		t.Fatalf("Acquire() after restore = %+v, want the restored idle connection reused", acquired)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	before := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-pool-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if got := len(fresh.Conns()); got != 2 {
			t.Fatalf("Conns() after rejected payload %d has %d entries, want 2", i, len(fresh.Conns()))
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAcquiresOnDistinctConnections(t *testing.T) {
	cfg := testConfig()
	cfg.MaxIdle = 40
	cfg.MaxOpen = 40
	pool := impl.NewConnectionPoolRebind(cfg)
	mustBackend(t, pool, "backend-a", 1)
	const workers = 40
	var wg sync.WaitGroup
	receipts := make(chan impl.AcquireReceipt, workers)
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			receipt, err := pool.Acquire(2)
			if err != nil {
				failures <- err
				return
			}
			receipts <- receipt
		}()
	}
	wg.Wait()
	close(failures)
	close(receipts)
	for err := range failures {
		t.Fatalf("Acquire: %v", err)
	}
	seen := make(map[string]struct{}, workers)
	var ids []string
	for receipt := range receipts {
		if receipt.Reused {
			t.Fatalf("Acquire() = %+v, want a dialled connection", receipt)
		}
		if _, ok := seen[receipt.Conn]; ok {
			t.Fatalf("Acquire() handed out %s twice", receipt.Conn)
		}
		seen[receipt.Conn] = struct{}{}
		ids = append(ids, receipt.Conn)
	}
	if len(ids) != workers {
		t.Fatalf("acquired %d connections, want %d", len(ids), workers)
	}
	slices.Sort(ids)
	wantConns(t, "InUseConns()", pool.InUseConns(), ids)
	if got := pool.Stats().Acquires; got != workers {
		t.Fatalf("Stats().Acquires = %d, want %d", got, workers)
	}
	for _, id := range ids {
		mustRelease(t, pool, id)
	}
	if got := pool.IdleCount(); got != workers {
		t.Fatalf("IdleCount() = %d, want %d", got, workers)
	}
	if got := len(pool.Conns()); got != workers {
		t.Fatalf("Conns() has %d entries, want %d", got, workers)
	}
	if err := pool.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
