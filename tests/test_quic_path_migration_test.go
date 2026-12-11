package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-quic-path-migration"
)

func testGuardConfig() impl.GuardConfig {
	return impl.GuardConfig{
		MaxConnections:        8,
		MaxPathsPerConnection: 4,
		MaxCIDsPerConnection:  4,
		MaxComparisons:        8,
		AmplificationFactor:   3,
	}
}

func newTestGuard(t *testing.T) *impl.MigrationGuard {
	t.Helper()
	return impl.NewMigrationGuard(testGuardConfig())
}

func registerTestConnection(t *testing.T, g *impl.MigrationGuard, id, peerCID string) impl.Connection {
	t.Helper()
	conn, err := g.RegisterConnection(id, peerCID)
	if err != nil {
		t.Fatalf("RegisterConnection(%q) failed: %v", id, err)
	}
	return conn
}

func readyTestPath(t *testing.T, g *impl.MigrationGuard, connection, path string, received int64) impl.PathState {
	t.Helper()
	if _, err := g.OpenPath(connection, path); err != nil {
		t.Fatalf("OpenPath(%q, %q) failed: %v", connection, path, err)
	}
	if _, err := g.ReceiveBytes(connection, path, received); err != nil {
		t.Fatalf("ReceiveBytes(%q, %q) failed: %v", connection, path, err)
	}
	if _, err := g.SendProbe(connection, path, 1); err != nil {
		t.Fatalf("SendProbe(%q, %q) failed: %v", connection, path, err)
	}
	state, err := g.ConfirmPath(connection, path)
	if err != nil {
		t.Fatalf("ConfirmPath(%q, %q) failed: %v", connection, path, err)
	}
	return state
}

func TestConfigureReplacesGuardBounds(t *testing.T) {
	g := newTestGuard(t)
	next := impl.GuardConfig{
		MaxConnections:        16,
		MaxPathsPerConnection: 6,
		MaxCIDsPerConnection:  5,
		MaxComparisons:        4,
		AmplificationFactor:   4,
	}
	if err := g.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := g.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	g := newTestGuard(t)
	cases := []impl.GuardConfig{
		{MaxConnections: 0, MaxPathsPerConnection: 2, MaxCIDsPerConnection: 2, MaxComparisons: 4, AmplificationFactor: 3},
		{MaxConnections: 4, MaxPathsPerConnection: 0, MaxCIDsPerConnection: 2, MaxComparisons: 4, AmplificationFactor: 3},
		{MaxConnections: 4, MaxPathsPerConnection: 2, MaxCIDsPerConnection: 0, MaxComparisons: 4, AmplificationFactor: 3},
		{MaxConnections: 4, MaxPathsPerConnection: 2, MaxCIDsPerConnection: 2, MaxComparisons: 0, AmplificationFactor: 3},
		{MaxConnections: 4, MaxPathsPerConnection: 2, MaxCIDsPerConnection: 2, MaxComparisons: 4, AmplificationFactor: 0},
	}
	for i, cfg := range cases {
		if err := g.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := g.Config(); got != testGuardConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshGuardStartsEmpty(t *testing.T) {
	g := newTestGuard(t)
	if seq := g.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := g.Connections(); n != 0 {
		t.Fatalf("Connections() = %d, want 0", n)
	}
	if n := g.ActiveConnections(); n != 0 {
		t.Fatalf("ActiveConnections() = %d, want 0", n)
	}
	stats := g.Stats()
	if stats.Connections != 0 || stats.CIDs != 0 || stats.Paths != 0 || stats.Migrations != 0 || stats.Blocked != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := g.ActivePath("conn-missing"); ok {
		t.Fatalf("ActivePath of a missing connection reported ok")
	}
}

func TestRegisterConnectionRecordsPeerCID(t *testing.T) {
	g := newTestGuard(t)
	conn := registerTestConnection(t, g, "conn-1", "peer-cid")
	if conn.ID != "conn-1" || conn.PeerCID != "peer-cid" || conn.State != impl.ConnOpen || conn.ActivePath != "" || conn.CIDCount != 1 || conn.PathCount != 0 {
		t.Fatalf("connection = %+v, want an open connection with one peer id and no path", conn)
	}
	stored, ok := g.Connection("conn-1")
	if !ok || stored.PeerCID != "peer-cid" || stored.State != impl.ConnOpen {
		t.Fatalf("Connection(conn-1) = %+v/%v, want the registered connection", stored, ok)
	}
	if !g.ValidateCID("conn-1", "peer-cid") {
		t.Fatalf("ValidateCID(conn-1, peer-cid) = false, want true")
	}
	if state, ok := g.CIDState("conn-1", "peer-cid"); !ok || state != impl.CIDActive {
		t.Fatalf("CIDState(conn-1, peer-cid) = %q/%v, want active/true", state, ok)
	}
	stats := g.Stats()
	if stats.Connections != 1 || stats.CIDs != 1 || stats.RetiredCIDs != 0 {
		t.Fatalf("Stats() = %+v, want one connection with one id", stats)
	}
}

func TestIssueCIDAdvancesSequence(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	first, err := g.IssueCID("conn-1")
	if err != nil {
		t.Fatalf("IssueCID failed: %v", err)
	}
	if first.Value != "cid-2" || first.Connection != "conn-1" || first.Sequence != 2 || first.State != impl.CIDActive {
		t.Fatalf("first cid = %+v, want cid-2 at sequence 2", first)
	}
	second, err := g.IssueCID("conn-1")
	if err != nil {
		t.Fatalf("IssueCID failed: %v", err)
	}
	if second.Value != "cid-3" || second.Sequence != 3 {
		t.Fatalf("second cid = %+v, want cid-3 at sequence 3", second)
	}
	if seq := g.Sequence(); seq != 4 {
		t.Fatalf("Sequence() = %d, want 4", seq)
	}
	if count := g.CIDCount("conn-1"); count != 3 {
		t.Fatalf("CIDCount(conn-1) = %d, want 3", count)
	}
	if err := g.RetireCID("conn-1", first.Value); err != nil {
		t.Fatalf("RetireCID failed: %v", err)
	}
	if g.ValidateCID("conn-1", first.Value) {
		t.Fatalf("retired cid still validates")
	}
	if state, ok := g.CIDState("conn-1", first.Value); !ok || state != impl.CIDRetired {
		t.Fatalf("CIDState = %q/%v, want retired/true", state, ok)
	}
	if count := g.CIDCount("conn-1"); count != 2 {
		t.Fatalf("CIDCount(conn-1) = %d, want 2 after retirement", count)
	}
	if stats := g.Stats(); stats.CIDs != 2 || stats.RetiredCIDs != 1 {
		t.Fatalf("Stats() = %+v, want two active ids and one retired", stats)
	}
}

func TestReceiveBytesExtendsProbeAllowance(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	if _, err := g.OpenPath("conn-1", "path-a"); err != nil {
		t.Fatalf("OpenPath failed: %v", err)
	}
	if _, err := g.ReceiveBytes("conn-1", "path-a", 100); err != nil {
		t.Fatalf("ReceiveBytes failed: %v", err)
	}
	if got := g.RemainingAllowance("conn-1", "path-a"); got != 300 {
		t.Fatalf("RemainingAllowance = %d, want 300", got)
	}
	state, err := g.SendProbe("conn-1", "path-a", 120)
	if err != nil {
		t.Fatalf("SendProbe failed: %v", err)
	}
	if state.Sent != 120 || state.Probes != 1 {
		t.Fatalf("path = %+v, want 120 sent and one probe", state)
	}
	if got := g.RemainingAllowance("conn-1", "path-a"); got != 180 {
		t.Fatalf("RemainingAllowance = %d, want 180", got)
	}
	if _, err := g.ReceiveBytes("conn-1", "path-a", 50); err != nil {
		t.Fatalf("ReceiveBytes failed: %v", err)
	}
	if got := g.RemainingAllowance("conn-1", "path-a"); got != 330 {
		t.Fatalf("RemainingAllowance = %d, want 330", got)
	}
	if stats := g.Stats(); stats.Paths != 1 {
		t.Fatalf("Stats() = %+v, want one path", stats)
	}
}

func TestConfirmAndMigrateActivatesPath(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	path := readyTestPath(t, g, "conn-1", "path-a", 120)
	if path.State != impl.PathValidated || path.Received != 120 || path.Probes != 1 {
		t.Fatalf("confirmed path = %+v, want a validated path with one probe", path)
	}
	if stats := g.Stats(); stats.Validated != 1 {
		t.Fatalf("Stats() = %+v, want one validated path", stats)
	}
	conn, err := g.Migrate("conn-1", "path-a")
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if conn.ActivePath != "path-a" || conn.State != impl.ConnOpen || conn.PathCount != 1 {
		t.Fatalf("connection after migration = %+v, want path-a active", conn)
	}
	active, ok := g.ActivePath("conn-1")
	if !ok || active.Path != "path-a" || active.State != impl.PathActive {
		t.Fatalf("ActivePath = %+v/%v, want path-a active", active, ok)
	}
	if stats := g.Stats(); stats.Migrations != 1 || stats.Blocked != 0 {
		t.Fatalf("Stats() = %+v, want one migration", stats)
	}
}

func TestMigrateRejectsUnvalidatedPath(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	if _, err := g.OpenPath("conn-1", "path-a"); err != nil {
		t.Fatalf("OpenPath failed: %v", err)
	}
	if _, err := g.Migrate("conn-1", "path-a"); !errors.Is(err, impl.ErrPathNotValidated) {
		t.Fatalf("migrate of a probing path error = %v, want ErrPathNotValidated", err)
	}
	conn, ok := g.Connection("conn-1")
	if !ok || conn.ActivePath != "" {
		t.Fatalf("connection = %+v/%v, want no active path", conn, ok)
	}
	if stats := g.Stats(); stats.Migrations != 0 || stats.Blocked != 1 {
		t.Fatalf("Stats() = %+v, want no migration and one block", stats)
	}
	readyTestPath(t, g, "conn-1", "path-a", 90)
	if _, err := g.Migrate("conn-1", "path-a"); err != nil {
		t.Fatalf("migration after validation failed: %v", err)
	}
}

func TestRetireCIDRejectsRetiredAndLastID(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	issued, err := g.IssueCID("conn-1")
	if err != nil {
		t.Fatalf("IssueCID failed: %v", err)
	}
	if err := g.RetireCID("conn-1", issued.Value); err != nil {
		t.Fatalf("RetireCID failed: %v", err)
	}
	if err := g.RetireCID("conn-1", issued.Value); !errors.Is(err, impl.ErrCIDRetired) {
		t.Fatalf("second retirement error = %v, want ErrCIDRetired", err)
	}
	if err := g.RetireCID("conn-1", "cid-missing"); !errors.Is(err, impl.ErrCIDUnknown) {
		t.Fatalf("unknown id retirement error = %v, want ErrCIDUnknown", err)
	}
	if err := g.RetireCID("conn-1", "peer-cid"); !errors.Is(err, impl.ErrLastCID) {
		t.Fatalf("retirement of the last active id error = %v, want ErrLastCID", err)
	}
	if count := g.CIDCount("conn-1"); count != 1 {
		t.Fatalf("CIDCount = %d, want 1", count)
	}
	if !g.ValidateCID("conn-1", "peer-cid") {
		t.Fatalf("the remaining id stopped validating")
	}
	if stats := g.Stats(); stats.RetiredCIDs != 1 {
		t.Fatalf("Stats() = %+v, want one retired id", stats)
	}
}

func TestClosedConnectionRejectsPathWork(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	if err := g.CloseConnection("conn-1"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	conn, ok := g.Connection("conn-1")
	if !ok || conn.State != impl.ConnClosed {
		t.Fatalf("Connection = %+v/%v, want closed", conn, ok)
	}
	if n := g.ActiveConnections(); n != 0 {
		t.Fatalf("ActiveConnections() = %d, want 0", n)
	}
	if _, err := g.OpenPath("conn-1", "path-a"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("open path on closed connection error = %v, want ErrConnectionClosed", err)
	}
	if _, err := g.ReceiveBytes("conn-1", "path-a", 10); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("receive on closed connection error = %v, want ErrConnectionClosed", err)
	}
	if _, err := g.Migrate("conn-1", "path-a"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("migrate on closed connection error = %v, want ErrConnectionClosed", err)
	}
	if err := g.CloseConnection("conn-1"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("second close error = %v, want ErrConnectionClosed", err)
	}
	if stats := g.Stats(); stats.Closed != 1 || stats.Paths != 0 {
		t.Fatalf("Stats() = %+v, want one closed connection and no paths", stats)
	}
}

func TestCIDCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxCIDsPerConnection = 2
	g := impl.NewMigrationGuard(cfg)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	issued, err := g.IssueCID("conn-1")
	if err != nil {
		t.Fatalf("IssueCID failed: %v", err)
	}
	if _, err := g.IssueCID("conn-1"); !errors.Is(err, impl.ErrCIDCap) {
		t.Fatalf("over capacity error = %v, want ErrCIDCap", err)
	}
	if count := g.CIDCount("conn-1"); count != 2 {
		t.Fatalf("CIDCount = %d, want 2", count)
	}
	if err := g.RetireCID("conn-1", issued.Value); err != nil {
		t.Fatalf("RetireCID failed: %v", err)
	}
	replacement, err := g.IssueCID("conn-1")
	if err != nil {
		t.Fatalf("IssueCID after release failed: %v", err)
	}
	if replacement.Value != "cid-4" {
		t.Fatalf("replacement cid = %+v, want cid-4", replacement)
	}
	if count := g.CIDCount("conn-1"); count != 2 {
		t.Fatalf("CIDCount = %d, want 2", count)
	}
	if stats := g.Stats(); stats.CIDs != 2 || stats.RetiredCIDs != 1 {
		t.Fatalf("Stats() = %+v, want two active ids and one retired", stats)
	}
}

func TestPathCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxPathsPerConnection = 2
	g := impl.NewMigrationGuard(cfg)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	if _, err := g.OpenPath("conn-1", "path-a"); err != nil {
		t.Fatalf("OpenPath(a) failed: %v", err)
	}
	if _, err := g.OpenPath("conn-1", "path-b"); err != nil {
		t.Fatalf("OpenPath(b) failed: %v", err)
	}
	if _, err := g.OpenPath("conn-1", "path-c"); !errors.Is(err, impl.ErrPathCap) {
		t.Fatalf("over path capacity error = %v, want ErrPathCap", err)
	}
	if err := g.AbandonPath("conn-1", "path-b"); err != nil {
		t.Fatalf("AbandonPath(b) failed: %v", err)
	}
	if _, err := g.OpenPath("conn-1", "path-c"); err != nil {
		t.Fatalf("OpenPath(c) after release failed: %v", err)
	}
	if paths := g.PathsOf("conn-1"); len(paths) != 2 || paths[0] != "path-a" || paths[1] != "path-c" {
		t.Fatalf("PathsOf = %v, want [path-a path-c]", paths)
	}
	if state, ok := g.Path("conn-1", "path-b"); !ok || state.State != impl.PathAbandoned {
		t.Fatalf("abandoned path = %+v/%v, want abandoned", state, ok)
	}
	readyTestPath(t, g, "conn-1", "path-a", 60)
	if _, err := g.Migrate("conn-1", "path-a"); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if err := g.AbandonPath("conn-1", "path-a"); !errors.Is(err, impl.ErrPathActive) {
		t.Fatalf("abandon of active path error = %v, want ErrPathActive", err)
	}
	if err := g.AbandonPath("conn-1", "path-c"); err != nil {
		t.Fatalf("AbandonPath(c) failed: %v", err)
	}
	if stats := g.Stats(); stats.Paths != 1 {
		t.Fatalf("Stats() = %+v, want one live path", stats)
	}
}

func TestSnapshotCarriesPathsAndCIDs(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	issued, err := g.IssueCID("conn-1")
	if err != nil {
		t.Fatalf("IssueCID failed: %v", err)
	}
	readyTestPath(t, g, "conn-1", "path-a", 120)
	if _, err := g.Migrate("conn-1", "path-a"); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMigrationGuard(impl.GuardConfig{
		MaxConnections:        32,
		MaxPathsPerConnection: 8,
		MaxCIDsPerConnection:  8,
		MaxComparisons:        8,
		AmplificationFactor:   3,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testGuardConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	conn, ok := restored.Connection("conn-1")
	if !ok || conn.ActivePath != "path-a" || conn.State != impl.ConnOpen || conn.CIDCount != 2 {
		t.Fatalf("restored connection = %+v/%v, want path-a active with two ids", conn, ok)
	}
	path, ok := restored.Path("conn-1", "path-a")
	if !ok || path.State != impl.PathActive || path.Received != 120 || path.Probes != 1 {
		t.Fatalf("restored path = %+v/%v, want the validated active path", path, ok)
	}
	if !restored.ValidateCID("conn-1", issued.Value) {
		t.Fatalf("restored issued cid does not validate")
	}
	if stats := restored.Stats(); stats.Connections != 1 || stats.CIDs != 2 || stats.Paths != 1 || stats.Migrations != 1 {
		t.Fatalf("restored stats = %+v, want one migrated connection", stats)
	}
	readyTestPath(t, restored, "conn-1", "path-b", 80)
	if _, err := restored.Migrate("conn-1", "path-b"); err != nil {
		t.Fatalf("Migrate after restore failed: %v", err)
	}
	if _, err := restored.Migrate("conn-1", "path-a"); err != nil {
		t.Fatalf("Migrate back to the standby path failed: %v", err)
	}
	if stats := restored.Stats(); stats.Migrations != 3 {
		t.Fatalf("Stats() = %+v, want three migrations", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newTestGuard(t)
	registerTestConnection(t, g, "conn-1", "peer-cid")
	readyTestPath(t, g, "conn-1", "path-a", 120)
	if _, err := g.Migrate("conn-1", "path-a"); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	conn, ok := g.Connection("conn-1")
	if !ok || conn.ActivePath != "path-a" || conn.State != impl.ConnOpen {
		t.Fatalf("connection after rejected restores = %+v/%v, want it untouched", conn, ok)
	}
	path, ok := g.Path("conn-1", "path-a")
	if !ok || path.State != impl.PathActive || path.Received != 120 {
		t.Fatalf("path after rejected restores = %+v/%v, want it untouched", path, ok)
	}
	if stats := g.Stats(); stats.Migrations != 1 || stats.Paths != 1 {
		t.Fatalf("Stats() = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentMigrationsForDistinctConnections(t *testing.T) {
	cfg := testGuardConfig()
	cfg.MaxConnections = 16
	g := impl.NewMigrationGuard(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("conn-%02d", i)
		registerTestConnection(t, g, id, "peer-"+id)
		readyTestPath(t, g, id, "path-main", 100)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = g.Migrate(fmt.Sprintf("conn-%02d", i), "path-main")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("migration %d failed: %v", i, err)
		}
	}
	if n := g.ActiveConnections(); n != workers {
		t.Fatalf("ActiveConnections() = %d, want %d", n, workers)
	}
	for i := 0; i < workers; i++ {
		active, ok := g.ActivePath(fmt.Sprintf("conn-%02d", i))
		if !ok || active.Path != "path-main" || active.State != impl.PathActive {
			t.Fatalf("connection %d active path = %+v/%v, want path-main", i, active, ok)
		}
	}
	if stats := g.Stats(); stats.Migrations != workers {
		t.Fatalf("Stats() = %+v, want %d migrations", stats, workers)
	}
}
