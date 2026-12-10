package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-quic-path-migration"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxConnections: 6,
		MaxPaths:       4,
		MaxMigrations:  8,
		EvictBatch:     2,
		MaxScan:        16,
	}
}

func newLedger(t *testing.T) *impl.QUICPathMigration {
	t.Helper()
	return impl.NewQUICPathMigration(testConfig())
}

func mustOpen(t *testing.T, ledger *impl.QUICPathMigration, id, name, address string) impl.ConnView {
	t.Helper()
	view, err := ledger.OpenConnection(id, impl.PathSpec{Name: name, Address: address})
	if err != nil {
		t.Fatalf("OpenConnection(%s): %v", id, err)
	}
	return view
}

func mustAdd(t *testing.T, ledger *impl.QUICPathMigration, conn, name, address string) impl.PathReport {
	t.Helper()
	report, err := ledger.AddPath(conn, impl.PathSpec{Name: name, Address: address})
	if err != nil {
		t.Fatalf("AddPath(%s, %s): %v", conn, name, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mustValidate(t *testing.T, ledger *impl.QUICPathMigration, conn, path string, keyGeneration uint64) impl.PathReport {
	t.Helper()
	report, err := ledger.ValidatePath(conn, path, keyGeneration)
	if err != nil {
		t.Fatalf("ValidatePath(%s, %s, %d): %v", conn, path, keyGeneration, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mustBegin(t *testing.T, ledger *impl.QUICPathMigration, conn, path string, keyGeneration uint64) impl.MigrationTicket {
	t.Helper()
	ticket, err := ledger.BeginMigration(conn, path, keyGeneration)
	if err != nil {
		t.Fatalf("BeginMigration(%s, %s, %d): %v", conn, path, keyGeneration, err)
	}
	return ticket
}

func mustCommit(t *testing.T, ledger *impl.QUICPathMigration, ticket string) impl.MigrationReceipt {
	t.Helper()
	receipt, err := ledger.CommitMigration(ticket)
	if err != nil {
		t.Fatalf("CommitMigration(%s): %v", ticket, err)
	}
	return receipt
}

func mustSend(t *testing.T, ledger *impl.QUICPathMigration, conn, path string, keyGeneration uint64, bytes int64) impl.DataReceipt {
	t.Helper()
	receipt, err := ledger.SendData(conn, path, keyGeneration, bytes)
	if err != nil {
		t.Fatalf("SendData(%s, %s, %d): %v", conn, path, keyGeneration, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewQUICPathMigration(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if got := ledger.ConnCount(); got != 0 {
		t.Fatalf("ConnCount() = %d, want 0", got)
	}
	if got := ledger.Conns(); len(got) != 0 {
		t.Fatalf("Conns() = %v, want none", got)
	}
	if view, ok := ledger.Conn("c-1"); ok || view.ID != "" {
		t.Fatalf("Conn(c-1) = %+v/%v, want an unknown connection", view, ok)
	}
	if view, ok := ledger.Path("c-1", "path-a"); ok || view.Name != "" {
		t.Fatalf("Path(c-1, path-a) = %+v/%v, want an unknown path", view, ok)
	}
	if got := ledger.Paths("c-1"); len(got) != 0 {
		t.Fatalf("Paths(c-1) = %+v, want none", got)
	}
	if got := ledger.PathNames("c-1"); len(got) != 0 {
		t.Fatalf("PathNames(c-1) = %v, want none", got)
	}
	if view, ok := ledger.Migration("m-001"); ok || view.ID != "" {
		t.Fatalf("Migration(m-001) = %+v/%v, want an unknown reservation", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastPath(); got != (impl.PathReport{}) {
		t.Fatalf("LastPath() = %+v, want zero", got)
	}
	if got := ledger.LastMigration(); got != (impl.MigrationTicket{}) {
		t.Fatalf("LastMigration() = %+v, want zero", got)
	}
	if got := ledger.LastCommit(); got != (impl.MigrationReceipt{}) {
		t.Fatalf("LastCommit() = %+v, want zero", got)
	}
	if got := ledger.LastData(); got != (impl.DataReceipt{}) {
		t.Fatalf("LastData() = %+v, want zero", got)
	}
	if got := ledger.LastEvict(); got.Conn != "" || got.Revision != 0 || len(got.Evicted) != 0 {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxConnections = 0 },
		func(c *impl.Config) { c.MaxPaths = 0 },
		func(c *impl.Config) { c.MaxMigrations = 0 },
		func(c *impl.Config) { c.EvictBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := ledger.Revision(); got != 1 {
		t.Fatalf("Revision() = %d, want rejected bounds to leave it at 1", got)
	}
	if got := ledger.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	ledger := newLedger(t)
	wide := impl.Config{
		MaxConnections: 12,
		MaxPaths:       8,
		MaxMigrations:  16,
		EvictBatch:     4,
		MaxScan:        32,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 8; i++ {
		mustOpen(t, ledger, fmt.Sprintf("c-%d", i), fmt.Sprintf("path-%d", i), fmt.Sprintf("10.0.1.%d", i))
		mustAdd(t, ledger, fmt.Sprintf("c-%d", i), fmt.Sprintf("alt-%d", i), fmt.Sprintf("10.0.2.%d", i))
	}
	if got := ledger.ConnCount(); got != 8 {
		t.Fatalf("ConnCount() = %d, want 8", got)
	}
	if got := ledger.Summary().Paths; got != 16 {
		t.Fatalf("Summary().Paths = %d, want 16", got)
	}
	if got := ledger.Revision(); got != 16 {
		t.Fatalf("Revision() = %d, want 16", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenAddValidateBeginCommit(t *testing.T) {
	ledger := newLedger(t)
	opened := mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	if opened != (impl.ConnView{ID: "c-1", Current: "path-a", KeyGeneration: 1, Paths: 1, DataSent: 0, Revision: 1}) {
		t.Fatalf("OpenConnection(c-1) = %+v, want the first path current", opened)
	}
	added := mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	added.Scanned = 0
	if added != (impl.PathReport{Conn: "c-1", Path: "path-b", State: "candidate", KeyGeneration: 2, Paths: 2, Revision: 2}) {
		t.Fatalf("AddPath(path-b) = %+v, want a candidate at generation 2", added)
	}
	validated := mustValidate(t, ledger, "c-1", "path-b", 2)
	validated.Scanned = 0
	if validated != (impl.PathReport{Conn: "c-1", Path: "path-b", State: "validated", KeyGeneration: 2, Paths: 2, Revision: 3}) {
		t.Fatalf("ValidatePath(path-b) = %+v, want the path validated", validated)
	}
	ticket := mustBegin(t, ledger, "c-1", "path-b", 2)
	if ticket != (impl.MigrationTicket{
		ID: "m-001", Conn: "c-1", FromPath: "path-a", ToPath: "path-b",
		FromGeneration: 1, KeyGeneration: 2, Pending: true, Revision: 4,
	}) {
		t.Fatalf("BeginMigration(path-b) = %+v, want a pending reservation", ticket)
	}
	if view, ok := ledger.Conn("c-1"); !ok || view.Current != "path-a" || view.KeyGeneration != 1 {
		t.Fatalf("Conn(c-1) after the reservation = %+v/%v, want the old path still current", view, ok)
	}
	committed := mustCommit(t, ledger, "m-001")
	if committed != (impl.MigrationReceipt{ID: "m-001", Conn: "c-1", FromPath: "path-a", ToPath: "path-b", KeyGeneration: 2, Paths: 2, Revision: 5}) {
		t.Fatalf("CommitMigration(m-001) = %+v, want the connection switched", committed)
	}
	if view, ok := ledger.Conn("c-1"); !ok || view != (impl.ConnView{ID: "c-1", Current: "path-b", KeyGeneration: 2, Paths: 2, DataSent: 0, Revision: 5}) {
		t.Fatalf("Conn(c-1) after the commit = %+v/%v, want the new current path", view, ok)
	}
	if view, ok := ledger.Path("c-1", "path-a"); !ok || view.State != "retired" || view.KeyGeneration != 1 || view.Revision != 5 {
		t.Fatalf("Path(c-1, path-a) = %+v/%v, want the old path retired", view, ok)
	}
	if view, ok := ledger.Path("c-1", "path-b"); !ok || view.State != "current" || view.KeyGeneration != 2 {
		t.Fatalf("Path(c-1, path-b) = %+v/%v, want the new path current", view, ok)
	}
	stats := ledger.Stats()
	if stats.Opens != 1 || stats.Adds != 1 || stats.Validates != 1 || stats.Begins != 1 || stats.Commits != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one migration through both stages", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSendDataOnCurrentPath(t *testing.T) {
	ledger := newLedger(t)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	first := mustSend(t, ledger, "c-1", "path-a", 1, 64)
	first.Scanned = 0
	if first != (impl.DataReceipt{Conn: "c-1", Path: "path-a", Address: "10.0.0.1", KeyGeneration: 1, Bytes: 64, DataSent: 64, Revision: 2}) {
		t.Fatalf("SendData(64) = %+v, want the first packet", first)
	}
	second := mustSend(t, ledger, "c-1", "path-a", 1, 32)
	second.Scanned = 0
	if second != (impl.DataReceipt{Conn: "c-1", Path: "path-a", Address: "10.0.0.1", KeyGeneration: 1, Bytes: 32, DataSent: 96, Revision: 3}) {
		t.Fatalf("SendData(32) = %+v, want the accumulated total", second)
	}
	mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	if _, err := ledger.SendData("c-1", "path-b", 2, 16); !errors.Is(err, impl.ErrPathNotCurrent) {
		t.Fatalf("SendData on a candidate path = %v, want ErrPathNotCurrent", err)
	}
	if view, ok := ledger.Conn("c-1"); !ok || view.DataSent != 96 {
		t.Fatalf("Conn(c-1) = %+v/%v, want 96 bytes", view, ok)
	}
	stats := ledger.Stats()
	if stats.Sends != 2 || stats.DataSent != 96 || stats.Rejected != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two sends and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMultipleConnectionsAndPaths(t *testing.T) {
	ledger := newLedger(t)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	mustOpen(t, ledger, "c-2", "path-x", "10.0.3.1")
	mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	wantNames(t, "Conns()", ledger.Conns(), []string{"c-1", "c-2"})
	wantNames(t, "PathNames(c-1)", ledger.PathNames("c-1"), []string{"path-a", "path-b"})
	wantNames(t, "PathNames(c-2)", ledger.PathNames("c-2"), []string{"path-x"})
	if got := ledger.Paths("c-1"); len(got) != 2 || got[0].Name != "path-a" || got[1].State != "candidate" {
		t.Fatalf("Paths(c-1) = %+v, want two paths in name order", got)
	}
	if view, ok := ledger.Path("c-1", "path-x"); ok || view.Name != "" {
		t.Fatalf("Path(c-1, path-x) = %+v/%v, want another connection's path to be invisible", view, ok)
	}
	if got := ledger.ConnCount(); got != 2 {
		t.Fatalf("ConnCount() = %d, want 2", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Connections: 2, Paths: 3, Validated: 0, Retired: 0, DataSent: 0, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two connections over three paths", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictDropsCandidatePaths(t *testing.T) {
	ledger := newLedger(t)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	mustAdd(t, ledger, "c-1", "path-c", "10.0.0.3")
	report, err := ledger.EvictPaths("c-1", 3)
	if err != nil {
		t.Fatalf("EvictPaths: %v", err)
	}
	checkScanned(t, report.Scanned, testConfig().MaxScan)
	report.Scanned = 0
	if report.Conn != "c-1" || !slices.Equal(report.Evicted, []string{"path-b", "path-c"}) ||
		report.Paths != 1 || report.Revision != 4 {
		t.Fatalf("EvictPaths = %+v, want both candidates dropped", report)
	}
	if view, ok := ledger.Path("c-1", "path-a"); !ok || view.State != "current" {
		t.Fatalf("Path(c-1, path-a) = %+v/%v, want the current path kept", view, ok)
	}
	if view, ok := ledger.Conn("c-1"); !ok || view.Current != "path-a" {
		t.Fatalf("Conn(c-1) = %+v/%v, want the current path kept", view, ok)
	}
	again, err := ledger.EvictPaths("c-1", 3)
	if err != nil {
		t.Fatalf("EvictPaths: %v", err)
	}
	if len(again.Evicted) != 0 || again.Revision != 4 {
		t.Fatalf("EvictPaths again = %+v, want no further work", again)
	}
	if got := ledger.Stats().Evictions; got != 1 {
		t.Fatalf("Stats().Evictions = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedOpens(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.OpenConnection("", impl.PathSpec{Name: "path-a", Address: "10.0.0.1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenConnection with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.OpenConnection("c-1", impl.PathSpec{Name: "", Address: "10.0.0.1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenConnection with an empty path name = %v, want ErrArgument", err)
	}
	if _, err := ledger.OpenConnection("c-1", impl.PathSpec{Name: "path-a", Address: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenConnection with an empty address = %v, want ErrArgument", err)
	}
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	if _, err := ledger.OpenConnection("c-1", impl.PathSpec{Name: "path-b", Address: "10.0.0.2"}); !errors.Is(err, impl.ErrDuplicateConn) {
		t.Fatalf("repeated OpenConnection = %v, want ErrDuplicateConn", err)
	}
	if _, err := ledger.AddPath("c-1", impl.PathSpec{Name: "path-a", Address: "10.0.0.9"}); !errors.Is(err, impl.ErrDuplicatePath) {
		t.Fatalf("AddPath with a used path name = %v, want ErrDuplicatePath", err)
	}
	if _, err := ledger.AddPath("ghost", impl.PathSpec{Name: "path-b", Address: "10.0.0.2"}); !errors.Is(err, impl.ErrUnknownConn) {
		t.Fatalf("AddPath for an unknown connection = %v, want ErrUnknownConn", err)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Revision(); got != 1 {
		t.Fatalf("Revision() = %d, want rejected writes to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedValidateAndCommit(t *testing.T) {
	ledger := newLedger(t)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	if _, err := ledger.ValidatePath("c-1", "ghost", 2); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("ValidatePath for an unknown path = %v, want ErrUnknownPath", err)
	}
	if _, err := ledger.ValidatePath("c-1", "path-a", 2); !errors.Is(err, impl.ErrPathCurrent) {
		t.Fatalf("ValidatePath on the current path = %v, want ErrPathCurrent", err)
	}
	if _, err := ledger.BeginMigration("c-1", "path-b", 2); !errors.Is(err, impl.ErrPathNotValidated) {
		t.Fatalf("BeginMigration on a candidate path = %v, want ErrPathNotValidated", err)
	}
	mustValidate(t, ledger, "c-1", "path-b", 2)
	if _, err := ledger.BeginMigration("c-1", "path-a", 2); !errors.Is(err, impl.ErrPathCurrent) {
		t.Fatalf("BeginMigration to the current path = %v, want ErrPathCurrent", err)
	}
	if _, err := ledger.BeginMigration("c-1", "ghost", 2); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("BeginMigration for an unknown path = %v, want ErrUnknownPath", err)
	}
	mustBegin(t, ledger, "c-1", "path-b", 2)
	if _, err := ledger.CommitMigration("m-999"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitMigration for an unknown reservation = %v, want ErrUnknownTicket", err)
	}
	mustCommit(t, ledger, "m-001")
	if _, err := ledger.CommitMigration("m-001"); !errors.Is(err, impl.ErrTicketCommitted) {
		t.Fatalf("repeated CommitMigration = %v, want ErrTicketCommitted", err)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := ledger.Revision(); got != 5 {
		t.Fatalf("Revision() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSends(t *testing.T) {
	ledger := newLedger(t)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	if _, err := ledger.SendData("", "path-a", 1, 16); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendData with an empty connection = %v, want ErrArgument", err)
	}
	if _, err := ledger.SendData("c-1", "path-b", 2, 16); !errors.Is(err, impl.ErrPathNotCurrent) {
		t.Fatalf("SendData on a candidate path = %v, want ErrPathNotCurrent", err)
	}
	if _, err := ledger.SendData("c-1", "ghost", 1, 16); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("SendData on an unknown path = %v, want ErrUnknownPath", err)
	}
	if _, err := ledger.SendData("c-1", "path-a", 0, 16); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendData at generation zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.SendData("c-1", "path-a", 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SendData with zero bytes = %v, want ErrArgument", err)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConnectionQuota(t *testing.T) {
	cfg := impl.Config{
		MaxConnections: 2,
		MaxPaths:       4,
		MaxMigrations:  4,
		EvictBatch:     2,
		MaxScan:        16,
	}
	ledger := impl.NewQUICPathMigration(cfg)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	mustOpen(t, ledger, "c-2", "path-x", "10.0.3.1")
	if _, err := ledger.OpenConnection("c-3", impl.PathSpec{Name: "path-y", Address: "10.0.3.2"}); !errors.Is(err, impl.ErrConnLimit) {
		t.Fatalf("OpenConnection past the cap = %v, want ErrConnLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPathQuota(t *testing.T) {
	cfg := impl.Config{
		MaxConnections: 4,
		MaxPaths:       2,
		MaxMigrations:  4,
		EvictBatch:     2,
		MaxScan:        16,
	}
	ledger := impl.NewQUICPathMigration(cfg)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	if _, err := ledger.AddPath("c-1", impl.PathSpec{Name: "path-c", Address: "10.0.0.3"}); !errors.Is(err, impl.ErrPathLimit) {
		t.Fatalf("AddPath past the cap = %v, want ErrPathLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Summary().Paths; got != 2 {
		t.Fatalf("Summary().Paths = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictRespectsBatch(t *testing.T) {
	cfg := impl.Config{
		MaxConnections: 4,
		MaxPaths:       8,
		MaxMigrations:  4,
		EvictBatch:     1,
		MaxScan:        16,
	}
	ledger := impl.NewQUICPathMigration(cfg)
	mustOpen(t, ledger, "c-1", "path-a", "10.0.0.1")
	mustAdd(t, ledger, "c-1", "path-b", "10.0.0.2")
	mustAdd(t, ledger, "c-1", "path-c", "10.0.0.3")
	mustAdd(t, ledger, "c-1", "path-d", "10.0.0.4")
	for i := 0; i < 3; i++ {
		report, err := ledger.EvictPaths("c-1", 3)
		if err != nil {
			t.Fatalf("EvictPaths: %v", err)
		}
		checkScanned(t, report.Scanned, cfg.MaxScan)
		if len(report.Evicted) != 1 {
			t.Fatalf("EvictPaths pass %d = %+v, want one path per pass", i, report)
		}
	}
	if got := ledger.PathNames("c-1"); !slices.Equal(got, []string{"path-a"}) {
		t.Fatalf("PathNames(c-1) = %v, want only the current path", got)
	}
	last, err := ledger.EvictPaths("c-1", 3)
	if err != nil {
		t.Fatalf("EvictPaths: %v", err)
	}
	if len(last.Evicted) != 0 || last.Revision != 7 {
		t.Fatalf("EvictPaths without work = %+v, want the revision untouched", last)
	}
	if got := ledger.Revision(); got != 7 {
		t.Fatalf("Revision() = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	mustOpen(t, source, "c-1", "path-a", "10.0.0.1")
	mustAdd(t, source, "c-1", "path-b", "10.0.0.2")
	mustValidate(t, source, "c-1", "path-b", 2)
	mustBegin(t, source, "c-1", "path-b", 2)
	mustCommit(t, source, "m-001")
	mustSend(t, source, "c-1", "path-b", 2, 64)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewQUICPathMigration(impl.Config{
		MaxConnections: 10,
		MaxPaths:       8,
		MaxMigrations:  16,
		EvictBatch:     4,
		MaxScan:        32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Revision(); got != 6 {
		t.Fatalf("Revision() after restore = %d, want 6", got)
	}
	if view, ok := fresh.Conn("c-1"); !ok || view != (impl.ConnView{ID: "c-1", Current: "path-b", KeyGeneration: 2, Paths: 2, DataSent: 64, Revision: 6}) {
		t.Fatalf("Conn(c-1) after restore = %+v/%v, want the migrated connection", view, ok)
	}
	if view, ok := fresh.Path("c-1", "path-a"); !ok || view != (impl.PathView{
		Conn: "c-1", Name: "path-a", Address: "10.0.0.1", State: "retired", KeyGeneration: 1, DataSent: 0, Revision: 5,
	}) {
		t.Fatalf("Path(c-1, path-a) after restore = %+v/%v, want the retired path", view, ok)
	}
	if view, ok := fresh.Path("c-1", "path-b"); !ok || view != (impl.PathView{
		Conn: "c-1", Name: "path-b", Address: "10.0.0.2", State: "current", KeyGeneration: 2, DataSent: 64, Revision: 6,
	}) {
		t.Fatalf("Path(c-1, path-b) after restore = %+v/%v, want the current path", view, ok)
	}
	wantNames(t, "PathNames(c-1) after restore", fresh.PathNames("c-1"), []string{"path-a", "path-b"})
	stats := fresh.Stats()
	if stats.Opens != 1 || stats.Adds != 1 || stats.Validates != 1 || stats.Begins != 1 ||
		stats.Commits != 1 || stats.Sends != 1 || stats.Restores != 1 || stats.DataSent != 64 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := fresh.Summary(); got != (impl.Summary{Connections: 1, Paths: 2, Validated: 0, Retired: 1, DataSent: 64, Revision: 6}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	mustSend(t, fresh, "c-1", "path-b", 2, 32)
	mustAdd(t, fresh, "c-1", "path-c", "10.0.0.3")
	mustValidate(t, fresh, "c-1", "path-c", 3)
	mustBegin(t, fresh, "c-1", "path-c", 3)
	mustCommit(t, fresh, "m-002")
	if got := fresh.Revision(); got != 11 {
		t.Fatalf("Revision() after one more migration = %d, want 11", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-quic-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Conn("c-1"); !ok || view.Current != "path-c" || view.KeyGeneration != 3 {
			t.Fatalf("Conn(c-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSendsOnDistinctConnections(t *testing.T) {
	ledger := newLedger(t)
	for i := 1; i <= 4; i++ {
		mustOpen(t, ledger, fmt.Sprintf("c-%d", i), fmt.Sprintf("path-%d", i), fmt.Sprintf("10.0.5.%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 1; i <= 4; i++ {
		wg.Add(1)
		go func(id string, path string) {
			defer wg.Done()
			if _, err := ledger.SendData(id, path, 1, 10); err != nil {
				failures <- err
			}
		}(fmt.Sprintf("c-%d", i), fmt.Sprintf("path-%d", i))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel SendData: %v", err)
	}
	for i := 1; i <= 4; i++ {
		conn := fmt.Sprintf("c-%d", i)
		view, ok := ledger.Conn(conn)
		if !ok || view.DataSent != 10 {
			t.Fatalf("Conn(%s) = %+v/%v, want ten bytes", conn, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Opens != 4 || stats.Sends != 4 || stats.DataSent != 40 || stats.Rejected != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four parallel sends", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
