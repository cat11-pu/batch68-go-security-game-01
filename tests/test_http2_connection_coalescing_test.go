package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-08"
)

func newCoalescer(t *testing.T, cfg impl.CoalesceConfig) *impl.Http2ConnectionCoalescing {
	t.Helper()
	coalescer, err := impl.NewHttp2ConnectionCoalescing(cfg)
	if err != nil {
		t.Fatalf("new coalescer: %v", err)
	}
	return coalescer
}

func defaultCoalesceConfig() impl.CoalesceConfig {
	return impl.CoalesceConfig{
		MaxOriginsPerConn:    4,
		MaxNegativeEntries:   4,
		NegativeTTL:          20,
		MaxConcurrentStreams: 8,
	}
}

func TestAcquireCoalescesOntoCoveredConnection(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"a.example", "b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if !decision.Coalesced || decision.NewConnection || decision.ConnectionID != "c1" {
		t.Fatalf("decision = %+v, want coalesced onto c1", decision)
	}
	if decision.Authority != "b.example" {
		t.Fatalf("authority = %q, want b.example", decision.Authority)
	}
	conn, ok := coalescer.Connection("c1")
	if !ok || conn.OpenStreams != 1 || len(conn.CoalescedOrigins) != 1 || conn.CoalescedOrigins[0] != "b.example" {
		t.Fatalf("connection after acquire = %+v/%v", conn, ok)
	}
}

func TestAcquireRejectsCertificateWithoutNewOrigin(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"a.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if decision.Coalesced || !decision.NewConnection || decision.ConnectionID != "" {
		t.Fatalf("decision = %+v, want new connection", decision)
	}
	if coalescer.Stats().NewConnections != 1 {
		t.Fatalf("new connection counter = %d, want 1", coalescer.Stats().NewConnections)
	}
}

func TestAcquireRejectsAddressMismatchAndReevaluates(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.99"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire with mismatched address: %v", err)
	}
	if decision.Coalesced {
		t.Fatalf("decision = %+v, want new connection for mismatched address", decision)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("update resolution: %v", err)
	}
	decision, err = coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire after resolution change: %v", err)
	}
	if !decision.Coalesced || decision.ConnectionID != "c1" {
		t.Fatalf("decision after resolution change = %+v, want c1", decision)
	}
}

func TestOriginClaimsRestrictCoalescing(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"a.example", "b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if err := coalescer.SetOriginClaims("c1", []string{"a.example"}); err != nil {
		t.Fatalf("set origin claims: %v", err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire with restrictive claims: %v", err)
	}
	if decision.Coalesced {
		t.Fatalf("decision = %+v, want new connection for unclaimed origin", decision)
	}
	if err := coalescer.SetOriginClaims("c1", []string{"a.example", "b.example"}); err != nil {
		t.Fatalf("update origin claims: %v", err)
	}
	decision, err = coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire after claims update: %v", err)
	}
	if !decision.Coalesced || decision.ConnectionID != "c1" {
		t.Fatalf("decision after claims update = %+v, want c1", decision)
	}
}

func TestMisdirectedEntersNegativeCacheUntilExpiry(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if _, err := coalescer.Acquire("b.example"); err != nil {
		t.Fatalf("initial acquire: %v", err)
	}
	if err := coalescer.ReportMisdirected("c1", "b.example"); err != nil {
		t.Fatalf("report misdirected: %v", err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire during negative cache: %v", err)
	}
	if decision.Coalesced {
		t.Fatalf("decision = %+v, want new connection during negative cache", decision)
	}
	if coalescer.Stats().NegativeHits != 1 {
		t.Fatalf("negative hit counter = %d, want 1", coalescer.Stats().NegativeHits)
	}
	coalescer.SetNow(19)
	if decision, err := coalescer.Acquire("b.example"); err != nil || decision.Coalesced {
		t.Fatalf("decision at ttl-1 = %+v/%v, want still suppressed", decision, err)
	}
	coalescer.SetNow(20)
	decision, err = coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire after ttl: %v", err)
	}
	if !decision.Coalesced || decision.ConnectionID != "c1" {
		t.Fatalf("decision after ttl = %+v, want c1", decision)
	}
}

func TestNegativeCacheIsPerConnection(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add first connection: %v", err)
	}
	if err := coalescer.AddConnection("c2", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add second connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if decision, err := coalescer.Acquire("b.example"); err != nil || decision.ConnectionID != "c1" {
		t.Fatalf("first acquire = %+v/%v, want c1", decision, err)
	}
	if err := coalescer.ReportMisdirected("c1", "b.example"); err != nil {
		t.Fatalf("report misdirected: %v", err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if !decision.Coalesced || decision.ConnectionID != "c2" {
		t.Fatalf("decision = %+v, want c2 after c1 negative entry", decision)
	}
}

func TestNegativeCacheEntryBudget(t *testing.T) {
	cfg := defaultCoalesceConfig()
	cfg.MaxNegativeEntries = 2
	coalescer := newCoalescer(t, cfg)
	for _, id := range []string{"c1", "c2", "c3"} {
		if err := coalescer.AddConnection(id, "203.0.113.10", []string{"a.example", "b.example"}); err != nil {
			t.Fatalf("add %s: %v", id, err)
		}
	}
	if err := coalescer.SetResolution("a.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution a: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution b: %v", err)
	}
	if err := coalescer.ReportMisdirected("c1", "a.example"); err != nil {
		t.Fatalf("first misdirected: %v", err)
	}
	if err := coalescer.ReportMisdirected("c2", "b.example"); err != nil {
		t.Fatalf("second misdirected: %v", err)
	}
	if err := coalescer.ReportMisdirected("c3", "a.example"); err != nil {
		t.Fatalf("third misdirected: %v", err)
	}
	if got := coalescer.Stats().NegativeEntries; got != 2 {
		t.Fatalf("negative entries = %d, want 2", got)
	}
}

func TestOriginBudgetPerConnection(t *testing.T) {
	cfg := defaultCoalesceConfig()
	cfg.MaxOriginsPerConn = 2
	coalescer := newCoalescer(t, cfg)
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"a.example", "b.example", "c.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	for _, origin := range []string{"a.example", "b.example", "c.example"} {
		if err := coalescer.SetResolution(origin, "203.0.113.10"); err != nil {
			t.Fatalf("set resolution %s: %v", origin, err)
		}
	}
	for _, origin := range []string{"a.example", "b.example"} {
		if decision, err := coalescer.Acquire(origin); err != nil || !decision.Coalesced {
			t.Fatalf("acquire %s = %+v/%v, want coalesced", origin, decision, err)
		}
	}
	decision, err := coalescer.Acquire("c.example")
	if err != nil {
		t.Fatalf("acquire over budget: %v", err)
	}
	if decision.Coalesced {
		t.Fatalf("decision = %+v, want new connection at origin budget", decision)
	}
	conn, _ := coalescer.Connection("c1")
	if len(conn.CoalescedOrigins) != 2 || conn.OpenStreams != 2 {
		t.Fatalf("connection = %+v, want two bound origins and streams", conn)
	}
}

func TestStreamBudgetForcesNewConnection(t *testing.T) {
	cfg := defaultCoalesceConfig()
	cfg.MaxConcurrentStreams = 1
	coalescer := newCoalescer(t, cfg)
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if decision, err := coalescer.Acquire("b.example"); err != nil || !decision.Coalesced {
		t.Fatalf("first acquire = %+v/%v, want coalesced", decision, err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if decision.Coalesced || !decision.NewConnection {
		t.Fatalf("decision = %+v, want new connection at stream budget", decision)
	}
}

func TestReleaseStreamAccounting(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if _, err := coalescer.Acquire("b.example"); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := coalescer.Release("c1"); err != nil {
		t.Fatalf("release: %v", err)
	}
	if conn, _ := coalescer.Connection("c1"); conn.OpenStreams != 0 {
		t.Fatalf("open streams = %d, want 0", conn.OpenStreams)
	}
	if err := coalescer.Release("c1"); !errors.Is(err, impl.ErrNoStreams) {
		t.Fatalf("second release err = %v, want ErrNoStreams", err)
	}
	if err := coalescer.Release("c9"); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("unknown release err = %v, want ErrUnknownConnection", err)
	}
}

func TestCloseConnectionClearsCoalescingState(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if _, err := coalescer.Acquire("b.example"); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := coalescer.ReportMisdirected("c1", "b.example"); err != nil {
		t.Fatalf("report misdirected: %v", err)
	}
	if err := coalescer.CloseConnection("c1"); err != nil {
		t.Fatalf("close connection: %v", err)
	}
	conn, ok := coalescer.Connection("c1")
	if !ok || conn.State != "closed" || len(conn.CoalescedOrigins) != 0 || conn.OpenStreams != 0 {
		t.Fatalf("closed connection = %+v/%v", conn, ok)
	}
	if coalescer.Stats().NegativeEntries != 0 {
		t.Fatalf("negative entries after close = %d, want 0", coalescer.Stats().NegativeEntries)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire after close: %v", err)
	}
	if decision.Coalesced {
		t.Fatalf("decision = %+v, want new connection after close", decision)
	}
}

func TestCertificateUpdateReevaluatesOrigin(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"a.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if decision, err := coalescer.Acquire("b.example"); err != nil || decision.Coalesced {
		t.Fatalf("before certificate update = %+v/%v, want new connection", decision, err)
	}
	if err := coalescer.UpdateCertificate("c1", []string{"a.example", "b.example"}); err != nil {
		t.Fatalf("update certificate: %v", err)
	}
	decision, err := coalescer.Acquire("b.example")
	if err != nil {
		t.Fatalf("after certificate update: %v", err)
	}
	if !decision.Coalesced || decision.ConnectionID != "c1" {
		t.Fatalf("after certificate update = %+v, want c1", decision)
	}
}

func TestConcurrentAcquireRespectsOriginBudget(t *testing.T) {
	cfg := defaultCoalesceConfig()
	cfg.MaxOriginsPerConn = 3
	cfg.MaxConcurrentStreams = 20
	coalescer := newCoalescer(t, cfg)
	origins := []string{"o1.example", "o2.example", "o3.example", "o4.example", "o5.example", "o6.example", "o7.example", "o8.example"}
	if err := coalescer.AddConnection("c1", "203.0.113.10", origins); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	for _, origin := range origins {
		if err := coalescer.SetResolution(origin, "203.0.113.10"); err != nil {
			t.Fatalf("set resolution %s: %v", origin, err)
		}
	}
	var wg sync.WaitGroup
	decisions := make([]impl.CoalesceDecision, len(origins))
	errs := make([]error, len(origins))
	for i, origin := range origins {
		wg.Add(1)
		go func(slot int, target string) {
			defer wg.Done()
			decisions[slot], errs[slot] = coalescer.Acquire(target)
		}(i, origin)
	}
	wg.Wait()
	coalesced, created := 0, 0
	for i := range decisions {
		if errs[i] != nil {
			t.Fatalf("acquire %s: %v", origins[i], errs[i])
		}
		if decisions[i].Coalesced {
			coalesced++
		} else if decisions[i].NewConnection {
			created++
		}
	}
	if coalesced != 3 || created != 5 {
		t.Fatalf("coalesced=%d created=%d, want 3 and 5", coalesced, created)
	}
	conn, _ := coalescer.Connection("c1")
	if len(conn.CoalescedOrigins) != 3 || conn.OpenStreams != 3 {
		t.Fatalf("connection = %+v, want exactly three bound origins", conn)
	}
}

func TestSnapshotRestoreKeepsNegativeCache(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if _, err := coalescer.Acquire("b.example"); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := coalescer.ReportMisdirected("c1", "b.example"); err != nil {
		t.Fatalf("report misdirected: %v", err)
	}
	data, err := coalescer.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newCoalescer(t, defaultCoalesceConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	conn, ok := restored.Connection("c1")
	if !ok || conn.OpenStreams != 1 {
		t.Fatalf("restored connection = %+v/%v", conn, ok)
	}
	if restored.Stats().NegativeEntries != 1 {
		t.Fatalf("restored negative entries = %d, want 1", restored.Stats().NegativeEntries)
	}
	decision, err := restored.Acquire("b.example")
	if err != nil {
		t.Fatalf("acquire after restore: %v", err)
	}
	if decision.Coalesced || restored.Stats().NegativeHits != 1 {
		t.Fatalf("decision after restore = %+v hits=%d, want negative cache hit", decision, restored.Stats().NegativeHits)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore err = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Connection("c1"); !ok {
		t.Fatal("rejected restore must keep the previous table")
	}
}

func TestSelectDoesNotReserveStream(t *testing.T) {
	coalescer := newCoalescer(t, defaultCoalesceConfig())
	if err := coalescer.AddConnection("c1", "203.0.113.10", []string{"b.example"}); err != nil {
		t.Fatalf("add connection: %v", err)
	}
	if err := coalescer.SetResolution("b.example", "203.0.113.10"); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	decision, err := coalescer.Select("b.example")
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if !decision.Coalesced || decision.ConnectionID != "c1" {
		t.Fatalf("selection = %+v, want c1", decision)
	}
	if conn, _ := coalescer.Connection("c1"); conn.OpenStreams != 0 || len(conn.CoalescedOrigins) != 0 {
		t.Fatalf("selection reserved state: %+v", conn)
	}
	if _, err := coalescer.Acquire("b.example"); err != nil {
		t.Fatalf("acquire after select: %v", err)
	}
	if conn, _ := coalescer.Connection("c1"); conn.OpenStreams != 1 {
		t.Fatalf("open streams = %d, want 1", conn.OpenStreams)
	}
}
