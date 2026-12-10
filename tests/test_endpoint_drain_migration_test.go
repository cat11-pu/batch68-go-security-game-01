package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-endpoint-drain-migration"
)

func testDrainConfig() impl.Config {
	return impl.Config{
		MaxEndpoints:   6,
		MaxConnections: 24,
		MaxPlans:       4,
		MaxCheckpoints: 2,
		MaxScan:        32,
	}
}

func newCluster(t *testing.T) *impl.EndpointDrainMigration {
	t.Helper()
	return impl.NewEndpointDrainMigration(testDrainConfig())
}

func addEndpoint(t *testing.T, table *impl.EndpointDrainMigration, id string, capacity int) impl.EndpointView {
	t.Helper()
	view, err := table.AddEndpoint(id, capacity)
	if err != nil {
		t.Fatalf("AddEndpoint(%s, %d): %v", id, capacity, err)
	}
	return view
}

func registerConn(t *testing.T, table *impl.EndpointDrainMigration, connection, endpoint string) impl.RegisterReceipt {
	t.Helper()
	receipt, err := table.Register(connection, endpoint)
	if err != nil {
		t.Fatalf("Register(%s, %s): %v", connection, endpoint, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	if got := table.LastRegister(); got != receipt {
		t.Fatalf("LastRegister() = %+v, want the receipt just returned %+v", got, receipt)
	}
	return receipt
}

func beginRegister(t *testing.T, table *impl.EndpointDrainMigration, connection, endpoint string) impl.RegisterPlan {
	t.Helper()
	plan, err := table.BeginRegister(connection, endpoint)
	if err != nil {
		t.Fatalf("BeginRegister(%s, %s): %v", connection, endpoint, err)
	}
	if plan.ID == 0 {
		t.Fatalf("BeginRegister(%s, %s) returned plan identifier zero", connection, endpoint)
	}
	return plan
}

func commitRegister(t *testing.T, table *impl.EndpointDrainMigration, plan impl.RegisterPlan) impl.RegisterReceipt {
	t.Helper()
	receipt, err := table.CommitRegister(plan.ID, plan.Generation)
	if err != nil {
		t.Fatalf("CommitRegister(%d, %d): %v", plan.ID, plan.Generation, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func beginDrain(t *testing.T, table *impl.EndpointDrainMigration, endpoint string) impl.DrainPlan {
	t.Helper()
	plan, err := table.BeginDrain(endpoint)
	if err != nil {
		t.Fatalf("BeginDrain(%s): %v", endpoint, err)
	}
	if plan.ID == 0 {
		t.Fatalf("BeginDrain(%s) returned plan identifier zero", endpoint)
	}
	return plan
}

func commitDrain(t *testing.T, table *impl.EndpointDrainMigration, plan impl.DrainPlan) impl.DrainReport {
	t.Helper()
	report, err := table.CommitDrain(plan.ID, plan.Generation)
	if err != nil {
		t.Fatalf("CommitDrain(%d, %d): %v", plan.ID, plan.Generation, err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	if got := table.LastDrain(); got != report {
		t.Fatalf("LastDrain() = %+v, want the report just returned %+v", got, report)
	}
	return report
}

func closeConn(t *testing.T, table *impl.EndpointDrainMigration, connection string) impl.CloseReceipt {
	t.Helper()
	receipt, err := table.CloseConnection(connection)
	if err != nil {
		t.Fatalf("CloseConnection(%s): %v", connection, err)
	}
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewClusterReportsEmptyState(t *testing.T) {
	table := impl.NewEndpointDrainMigration(testDrainConfig())
	if got := table.Config(); got != testDrainConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDrainConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.EndpointCount(); got != 0 {
		t.Fatalf("EndpointCount() = %d, want 0", got)
	}
	if got := table.Endpoints(); len(got) != 0 {
		t.Fatalf("Endpoints() = %+v, want none", got)
	}
	if got := table.DrainingEndpoints(); len(got) != 0 {
		t.Fatalf("DrainingEndpoints() = %v, want none", got)
	}
	if got := table.ConnectionCount(); got != 0 {
		t.Fatalf("ConnectionCount() = %d, want 0", got)
	}
	if got := table.Connections(); len(got) != 0 {
		t.Fatalf("Connections() = %+v, want none", got)
	}
	if view, ok := table.Endpoint("e-1"); ok || view.ID != "" {
		t.Fatalf("Endpoint(e-1) = %+v/%v, want no endpoint", view, ok)
	}
	if view, ok := table.Connection("c-1"); ok || view.ID != "" {
		t.Fatalf("Connection(c-1) = %+v/%v, want no connection", view, ok)
	}
	if got := table.ConnectionsOn("e-1"); len(got) != 0 {
		t.Fatalf("ConnectionsOn(e-1) = %v, want none", got)
	}
	if got := table.PendingRegisters(); len(got) != 0 {
		t.Fatalf("PendingRegisters() = %+v, want none", got)
	}
	if got := table.PendingDrains(); len(got) != 0 {
		t.Fatalf("PendingDrains() = %+v, want none", got)
	}
	if got := table.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints() = %+v, want none", got)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastRegister(); got != (impl.RegisterReceipt{}) {
		t.Fatalf("LastRegister() = %+v, want zero", got)
	}
	if got := table.LastDrain(); got != (impl.DrainReport{}) {
		t.Fatalf("LastDrain() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureWidensClusterBudget(t *testing.T) {
	table := newCluster(t)
	wide := impl.Config{
		MaxEndpoints:   10,
		MaxConnections: 40,
		MaxPlans:       6,
		MaxCheckpoints: 3,
		MaxScan:        64,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() after a configure = %d, want 0", got)
	}
	if got := addEndpoint(t, table, "e-1", 3); got != (impl.EndpointView{ID: "e-1", Capacity: 3, Generation: 1, Revision: 1}) {
		t.Fatalf("AddEndpoint(e-1, 3) = %+v, want an idle endpoint at revision 1", got)
	}
	if got := registerConn(t, table, "c-1", "e-1"); got != (impl.RegisterReceipt{Connection: "c-1", Endpoint: "e-1", Generation: 2, Load: 1, Connections: 1, Scanned: 1, Revision: 2}) {
		t.Fatalf("Register(c-1, e-1) = %+v, want the first connection at revision 2", got)
	}
	if got := registerConn(t, table, "c-2", "e-1"); got.Generation != 3 || got.Load != 2 || got.Connections != 2 || got.Revision != 3 {
		t.Fatalf("Register(c-2, e-1) = %+v, want the second connection at revision 3", got)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 3, Load: 2, Generation: 3, Revision: 3}) {
		t.Fatalf("Endpoint(e-1) = %+v/%v, want two connections", view, ok)
	}
	if got := table.ConnectionsOn("e-1"); !slices.Equal(got, []string{"c-1", "c-2"}) {
		t.Fatalf("ConnectionsOn(e-1) = %v, want both connections", got)
	}
	stats := table.Stats()
	if stats.Adds != 1 || stats.Registers != 2 || stats.Endpoints != 1 || stats.Connections != 2 || stats.Rejected != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one endpoint over two registrations", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsBoundsBelowUsage(t *testing.T) {
	table := newCluster(t)
	addEndpoint(t, table, "e-1", 4)
	addEndpoint(t, table, "e-2", 4)
	registerConn(t, table, "c-1", "e-1")
	registerConn(t, table, "c-2", "e-1")
	registerConn(t, table, "c-3", "e-2")
	beginRegister(t, table, "c-4", "e-2")
	belowEndpoints := testDrainConfig()
	belowEndpoints.MaxEndpoints = 1
	if err := table.Configure(belowEndpoints); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the endpoints = %v, want ErrConfig", err)
	}
	belowConnections := testDrainConfig()
	belowConnections.MaxConnections = 2
	if err := table.Configure(belowConnections); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the connections = %v, want ErrConfig", err)
	}
	belowPlans := testDrainConfig()
	belowPlans.MaxPlans = 0
	if err := table.Configure(belowPlans); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a staging budget = %v, want ErrConfig", err)
	}
	negativeScan := testDrainConfig()
	negativeScan.MaxScan = -1
	if err := table.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	zeroConnections := testDrainConfig()
	zeroConnections.MaxConnections = 0
	if err := table.Configure(zeroConnections); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a connection budget = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testDrainConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testDrainConfig())
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 6", got)
	}
	if got := table.EndpointCount(); got != 2 {
		t.Fatalf("EndpointCount() = %d, want 2", got)
	}
	if got := table.ConnectionCount(); got != 3 {
		t.Fatalf("ConnectionCount() = %d, want 3", got)
	}
	if got := len(table.PendingRegisters()); got != 1 {
		t.Fatalf("PendingRegisters() holds %d plans, want 1", got)
	}
	if got := table.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddRegisterAndClose(t *testing.T) {
	table := newCluster(t)
	addEndpoint(t, table, "e-1", 4)
	addEndpoint(t, table, "e-2", 4)
	if got := registerConn(t, table, "c-1", "e-1"); got != (impl.RegisterReceipt{Connection: "c-1", Endpoint: "e-1", Generation: 2, Load: 1, Connections: 1, Scanned: 1, Revision: 3}) {
		t.Fatalf("Register(c-1, e-1) = %+v, want the first connection at revision 3", got)
	}
	if got := registerConn(t, table, "c-2", "e-1"); got.Generation != 3 || got.Load != 2 || got.Connections != 2 || got.Revision != 4 {
		t.Fatalf("Register(c-2, e-1) = %+v, want the second connection at revision 4", got)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 2, Generation: 3, Revision: 4}) {
		t.Fatalf("Endpoint(e-1) = %+v/%v, want two connections", view, ok)
	}
	if got := table.ConnectionsOn("e-1"); !slices.Equal(got, []string{"c-1", "c-2"}) {
		t.Fatalf("ConnectionsOn(e-1) = %v, want both connections", got)
	}
	if got := len(table.Connections()); got != 2 {
		t.Fatalf("Connections() holds %d connections, want 2", got)
	}
	if view, ok := table.Connection("c-1"); !ok || view != (impl.ConnectionView{ID: "c-1", Endpoint: "e-1", Open: true, Revision: 3}) {
		t.Fatalf("Connection(c-1) = %+v/%v, want the first connection", view, ok)
	}
	if got := closeConn(t, table, "c-2"); got != (impl.CloseReceipt{Connection: "c-2", Endpoint: "e-1", Load: 1, Connections: 1, Revision: 5}) {
		t.Fatalf("CloseConnection(c-2) = %+v, want one connection left at revision 5", got)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 1, Generation: 4, Revision: 5}) {
		t.Fatalf("Endpoint(e-1) after the close = %+v/%v, want one connection", view, ok)
	}
	if got := table.ConnectionsOn("e-1"); !slices.Equal(got, []string{"c-1"}) {
		t.Fatalf("ConnectionsOn(e-1) after the close = %v, want the remaining connection", got)
	}
	stats := table.Stats()
	if stats.Adds != 2 || stats.Registers != 2 || stats.Closes != 1 || stats.Connections != 1 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two registrations and one close", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDrainMigratesConnections(t *testing.T) {
	table := newCluster(t)
	addEndpoint(t, table, "e-1", 4)
	addEndpoint(t, table, "e-2", 4)
	registerConn(t, table, "c-1", "e-1")
	registerConn(t, table, "c-2", "e-1")
	plan := beginDrain(t, table, "e-1")
	if plan != (impl.DrainPlan{ID: 1, Endpoint: "e-1", Target: "e-2", Connections: 2, Generation: 4}) {
		t.Fatalf("BeginDrain(e-1) = %+v, want the second endpoint as target at generation 4", plan)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 2, Draining: true, Generation: 4, Revision: 5}) {
		t.Fatalf("Endpoint(e-1) after the drain began = %+v/%v, want it marked draining", view, ok)
	}
	if got := table.DrainingEndpoints(); !slices.Equal(got, []string{"e-1"}) {
		t.Fatalf("DrainingEndpoints() = %v, want e-1", got)
	}
	if _, err := table.Register("c-9", "e-1"); !errors.Is(err, impl.ErrEndpointDraining) {
		t.Fatalf("Register on a draining endpoint = %v, want ErrEndpointDraining", err)
	}
	report := commitDrain(t, table, plan)
	if report != (impl.DrainReport{ID: 1, Endpoint: "e-1", Target: "e-2", Moved: 2, Remaining: 0, Connections: 2, Scanned: 2, Revision: 6}) {
		t.Fatalf("CommitDrain = %+v, want both connections moved at revision 6", report)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 0, Draining: true, Generation: 5, Revision: 6}) {
		t.Fatalf("Endpoint(e-1) after the drain = %+v/%v, want it empty and draining", view, ok)
	}
	if view, ok := table.Endpoint("e-2"); !ok || view != (impl.EndpointView{ID: "e-2", Capacity: 4, Load: 2, Generation: 2, Revision: 6}) {
		t.Fatalf("Endpoint(e-2) after the drain = %+v/%v, want both connections", view, ok)
	}
	if got := table.ConnectionsOn("e-2"); !slices.Equal(got, []string{"c-1", "c-2"}) {
		t.Fatalf("ConnectionsOn(e-2) = %v, want both connections", got)
	}
	if got := table.ConnectionsOn("e-1"); len(got) != 0 {
		t.Fatalf("ConnectionsOn(e-1) = %v, want none", got)
	}
	removed, err := table.Remove("e-1")
	if err != nil {
		t.Fatalf("Remove(e-1): %v", err)
	}
	if removed != (impl.EndpointView{ID: "e-1", Capacity: 4, Removed: true, Generation: 6, Revision: 7}) {
		t.Fatalf("Remove(e-1) = %+v, want it removed at revision 7", removed)
	}
	if got := table.DrainingEndpoints(); len(got) != 0 {
		t.Fatalf("DrainingEndpoints() after the removal = %v, want none", got)
	}
	if _, err := table.Register("c-3", "e-1"); !errors.Is(err, impl.ErrEndpointRemoved) {
		t.Fatalf("Register on a removed endpoint = %v, want ErrEndpointRemoved", err)
	}
	stats := table.Stats()
	if stats.Drains != 1 || stats.Migrated != 2 || stats.Removes != 1 || stats.Endpoints != 2 || stats.Connections != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one drain of two connections and one removal", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortDrainKeepsEndpoint(t *testing.T) {
	table := newCluster(t)
	addEndpoint(t, table, "e-1", 4)
	addEndpoint(t, table, "e-2", 4)
	registerConn(t, table, "c-1", "e-1")
	registerConn(t, table, "c-2", "e-1")
	plan := beginDrain(t, table, "e-1")
	if err := table.AbortDrain(plan.ID); err != nil {
		t.Fatalf("AbortDrain(%d): %v", plan.ID, err)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 2, Generation: 5, Revision: 6}) {
		t.Fatalf("Endpoint(e-1) after the abort = %+v/%v, want it active again", view, ok)
	}
	if got := table.PendingDrains(); len(got) != 0 {
		t.Fatalf("PendingDrains() after the abort = %+v, want none", got)
	}
	if got := registerConn(t, table, "c-3", "e-1"); got.Load != 3 || got.Generation != 6 || got.Revision != 7 {
		t.Fatalf("Register(c-3, e-1) = %+v, want the endpoint accepting again at revision 7", got)
	}
	stats := table.Stats()
	if stats.Drains != 0 || stats.Aborts != 1 || stats.Registers != 3 || stats.Connections != 3 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one aborted drain over three registrations", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStagedRegistrationCommits(t *testing.T) {
	table := newCluster(t)
	addEndpoint(t, table, "e-1", 4)
	plan := beginRegister(t, table, "c-1", "e-1")
	if plan != (impl.RegisterPlan{ID: 1, Connection: "c-1", Endpoint: "e-1", Generation: 2}) {
		t.Fatalf("BeginRegister(c-1, e-1) = %+v, want the reservation at generation 2", plan)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Reserved: 1, Generation: 2, Revision: 2}) {
		t.Fatalf("Endpoint(e-1) after the reservation = %+v/%v, want one reserved slot", view, ok)
	}
	if got := table.PendingRegisters(); !slices.Equal(got, []impl.RegisterPlan{plan}) {
		t.Fatalf("PendingRegisters() = %+v, want the staged registration", got)
	}
	if got := commitRegister(t, table, plan); got != (impl.RegisterReceipt{Connection: "c-1", Endpoint: "e-1", Generation: 3, Load: 1, Connections: 1, Scanned: 1, Revision: 3}) {
		t.Fatalf("CommitRegister = %+v, want the connection published at revision 3", got)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 1, Generation: 3, Revision: 3}) {
		t.Fatalf("Endpoint(e-1) after the commit = %+v/%v, want the slot published", view, ok)
	}
	second := beginRegister(t, table, "c-2", "e-1")
	if second.Generation != 4 {
		t.Fatalf("BeginRegister(c-2, e-1) = %+v, want generation 4", second)
	}
	if err := table.AbortRegister(second.ID); err != nil {
		t.Fatalf("AbortRegister(%d): %v", second.ID, err)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view.Reserved != 0 || view.Load != 1 || view.Generation != 5 {
		t.Fatalf("Endpoint(e-1) after the abort = %+v/%v, want the reservation released", view, ok)
	}
	stats := table.Stats()
	if stats.Commits != 1 || stats.Aborts != 1 || stats.Connections != 1 || stats.Pending != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one commit and one abort", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownEndpointsAndConnections(t *testing.T) {
	table := newCluster(t)
	if _, err := table.AddEndpoint("", 4); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddEndpoint without an identifier = %v, want ErrArgument", err)
	}
	if _, err := table.AddEndpoint("e-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddEndpoint without a capacity = %v, want ErrArgument", err)
	}
	addEndpoint(t, table, "e-1", 4)
	if _, err := table.AddEndpoint("e-1", 4); !errors.Is(err, impl.ErrDuplicateEndpoint) {
		t.Fatalf("AddEndpoint for a known endpoint = %v, want ErrDuplicateEndpoint", err)
	}
	if _, err := table.Register("c-1", "e-9"); !errors.Is(err, impl.ErrUnknownEndpoint) {
		t.Fatalf("Register on an unknown endpoint = %v, want ErrUnknownEndpoint", err)
	}
	if _, err := table.Register("", "e-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register without a connection identifier = %v, want ErrArgument", err)
	}
	registerConn(t, table, "c-1", "e-1")
	if _, err := table.Register("c-1", "e-1"); !errors.Is(err, impl.ErrDuplicateConnection) {
		t.Fatalf("Register of a known connection = %v, want ErrDuplicateConnection", err)
	}
	if _, err := table.CloseConnection("c-9"); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("CloseConnection of an unknown connection = %v, want ErrUnknownConnection", err)
	}
	if _, err := table.BeginRegister("c-2", "e-9"); !errors.Is(err, impl.ErrUnknownEndpoint) {
		t.Fatalf("BeginRegister on an unknown endpoint = %v, want ErrUnknownEndpoint", err)
	}
	if _, err := table.BeginDrain("e-9"); !errors.Is(err, impl.ErrUnknownEndpoint) {
		t.Fatalf("BeginDrain on an unknown endpoint = %v, want ErrUnknownEndpoint", err)
	}
	if _, ok := table.Connection("c-9"); ok {
		t.Fatalf("Connection(c-9) reports a connection, want none")
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want the rejections to leave it at 2", got)
	}
	if got := table.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDrainingAndRemovedEndpoints(t *testing.T) {
	table := newCluster(t)
	addEndpoint(t, table, "e-1", 2)
	addEndpoint(t, table, "e-2", 4)
	registerConn(t, table, "c-1", "e-1")
	registerConn(t, table, "c-2", "e-1")
	plan := beginDrain(t, table, "e-1")
	if _, err := table.Register("c-3", "e-1"); !errors.Is(err, impl.ErrEndpointDraining) {
		t.Fatalf("Register on a draining endpoint = %v, want ErrEndpointDraining", err)
	}
	if _, err := table.BeginRegister("c-3", "e-1"); !errors.Is(err, impl.ErrEndpointDraining) {
		t.Fatalf("BeginRegister on a draining endpoint = %v, want ErrEndpointDraining", err)
	}
	registerConn(t, table, "c-3", "e-2")
	if got := commitDrain(t, table, plan); got.Moved != 2 || got.Remaining != 0 || got.Target != "e-2" {
		t.Fatalf("CommitDrain = %+v, want both connections moved to e-2", got)
	}
	if view, ok := table.Endpoint("e-2"); !ok || view.Load != 3 {
		t.Fatalf("Endpoint(e-2) after the migration = %+v/%v, want three connections", view, ok)
	}
	if _, err := table.Remove("e-1"); err != nil {
		t.Fatalf("Remove(e-1): %v", err)
	}
	if _, err := table.Register("c-4", "e-1"); !errors.Is(err, impl.ErrEndpointRemoved) {
		t.Fatalf("Register on a removed endpoint = %v, want ErrEndpointRemoved", err)
	}
	if _, err := table.BeginDrain("e-1"); !errors.Is(err, impl.ErrEndpointRemoved) {
		t.Fatalf("BeginDrain on a removed endpoint = %v, want ErrEndpointRemoved", err)
	}
	if _, err := table.Remove("e-1"); !errors.Is(err, impl.ErrEndpointRemoved) {
		t.Fatalf("second Remove = %v, want ErrEndpointRemoved", err)
	}
	registerConn(t, table, "c-4", "e-2")
	if _, err := table.Register("c-5", "e-2"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Register past the endpoint capacity = %v, want ErrCapacity", err)
	}
	if got := table.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDrainCommits(t *testing.T) {
	table := newCluster(t)
	addEndpoint(t, table, "e-1", 4)
	addEndpoint(t, table, "e-2", 4)
	addEndpoint(t, table, "e-3", 4)
	registerConn(t, table, "c-1", "e-1")
	registerConn(t, table, "c-2", "e-1")
	plan := beginDrain(t, table, "e-1")
	if _, err := table.CommitDrain(plan.ID+40, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitDrain of an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if _, err := table.CommitDrain(plan.ID, plan.Generation-1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitDrain with an older generation = %v, want ErrStaleGeneration", err)
	}
	if got := commitDrain(t, table, plan); got.Moved != 2 || got.Revision != 7 {
		t.Fatalf("CommitDrain = %+v, want both connections moved at revision 7", got)
	}
	if _, err := table.CommitDrain(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("second CommitDrain of the same plan = %v, want ErrUnknownPlan", err)
	}
	if err := table.AbortDrain(plan.ID); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortDrain of a committed plan = %v, want ErrUnknownPlan", err)
	}
	if view, ok := table.Endpoint("e-1"); !ok || view.Load != 0 || !view.Draining {
		t.Fatalf("Endpoint(e-1) after the drain = %+v/%v, want it empty", view, ok)
	}
	if view, ok := table.Endpoint("e-2"); !ok || view.Load != 2 {
		t.Fatalf("Endpoint(e-2) after the drain = %+v/%v, want both connections", view, ok)
	}
	if got := table.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want rejected commits to leave it at 7", got)
	}
	if got := table.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEndpointCapacityAndStageQuota(t *testing.T) {
	table := impl.NewEndpointDrainMigration(impl.Config{
		MaxEndpoints:   3,
		MaxConnections: 10,
		MaxPlans:       2,
		MaxCheckpoints: 1,
		MaxScan:        16,
	})
	addEndpoint(t, table, "e-1", 2)
	addEndpoint(t, table, "e-2", 2)
	addEndpoint(t, table, "e-3", 4)
	if _, err := table.AddEndpoint("e-4", 2); !errors.Is(err, impl.ErrEndpointLimit) {
		t.Fatalf("AddEndpoint past the endpoint budget = %v, want ErrEndpointLimit", err)
	}
	registerConn(t, table, "c-1", "e-1")
	registerConn(t, table, "c-2", "e-1")
	if _, err := table.Register("c-3", "e-1"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Register past the endpoint capacity = %v, want ErrCapacity", err)
	}
	registerConn(t, table, "c-3", "e-2")
	registerConn(t, table, "c-4", "e-2")
	if _, err := table.Register("c-5", "e-2"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Register past the second endpoint capacity = %v, want ErrCapacity", err)
	}
	first := beginRegister(t, table, "c-5", "e-3")
	second := beginRegister(t, table, "c-6", "e-3")
	if _, err := table.BeginRegister("c-7", "e-3"); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginRegister past the staging budget = %v, want ErrPlanLimit", err)
	}
	if view, ok := table.Endpoint("e-3"); !ok || view.Reserved != 2 || view.Load != 0 {
		t.Fatalf("Endpoint(e-3) with both reservations = %+v/%v, want two reserved slots", view, ok)
	}
	if got := commitRegister(t, table, first); got.Load != 1 || got.Connections != 5 || got.Revision != 10 {
		t.Fatalf("CommitRegister = %+v, want the fifth connection at revision 10", got)
	}
	if err := table.AbortRegister(second.ID); err != nil {
		t.Fatalf("AbortRegister(%d): %v", second.ID, err)
	}
	if view, ok := table.Endpoint("e-3"); !ok || view.Reserved != 0 || view.Load != 1 {
		t.Fatalf("Endpoint(e-3) after the abort = %+v/%v, want one connection and no reservation", view, ok)
	}
	stats := table.Stats()
	if stats.Adds != 3 || stats.Registers != 4 || stats.Commits != 1 || stats.Aborts != 1 || stats.Rejected != 4 || stats.Connections != 5 || stats.Revision != 11 {
		t.Fatalf("Stats() = %+v, want three endpoints over five connections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConnectionQuota(t *testing.T) {
	table := impl.NewEndpointDrainMigration(impl.Config{
		MaxEndpoints:   4,
		MaxConnections: 6,
		MaxPlans:       2,
		MaxCheckpoints: 1,
		MaxScan:        16,
	})
	addEndpoint(t, table, "e-1", 4)
	addEndpoint(t, table, "e-2", 4)
	for index := 1; index <= 3; index++ {
		registerConn(t, table, fmt.Sprintf("c-%d", index), "e-1")
	}
	for index := 4; index <= 6; index++ {
		registerConn(t, table, fmt.Sprintf("c-%d", index), "e-2")
	}
	if _, err := table.Register("c-7", "e-1"); !errors.Is(err, impl.ErrConnectionLimit) {
		t.Fatalf("Register past the connection budget = %v, want ErrConnectionLimit", err)
	}
	if _, err := table.BeginRegister("c-7", "e-1"); !errors.Is(err, impl.ErrConnectionLimit) {
		t.Fatalf("BeginRegister past the connection budget = %v, want ErrConnectionLimit", err)
	}
	if got := table.ConnectionCount(); got != 6 {
		t.Fatalf("ConnectionCount() = %d, want 6", got)
	}
	for _, id := range []string{"e-1", "e-2"} {
		if view, ok := table.Endpoint(id); !ok || view.Load != 3 {
			t.Fatalf("Endpoint(%s) = %+v/%v, want three connections", id, view, ok)
		}
	}
	stats := table.Stats()
	if stats.Registers != 6 || stats.Rejected != 2 || stats.Connections != 6 || stats.Scanned > 16 {
		t.Fatalf("Stats() = %+v, want six connections inside the scan budget", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsCluster(t *testing.T) {
	source := newCluster(t)
	addEndpoint(t, source, "e-1", 4)
	addEndpoint(t, source, "e-2", 4)
	registerConn(t, source, "c-1", "e-1")
	registerConn(t, source, "c-2", "e-1")
	plan := beginDrain(t, source, "e-1")
	commitDrain(t, source, plan)
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if checkpoint != (impl.CheckpointView{ID: 1, Endpoints: 2, Connections: 2, Draining: 1, Revision: 6}) {
		t.Fatalf("Checkpoint() = %+v, want the drained endpoint recorded", checkpoint)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewEndpointDrainMigration(impl.Config{
		MaxEndpoints:   3,
		MaxConnections: 6,
		MaxPlans:       2,
		MaxCheckpoints: 1,
		MaxScan:        12,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDrainConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testDrainConfig())
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.EndpointCount(); got != 2 {
		t.Fatalf("EndpointCount() after restore = %d, want 2", got)
	}
	if got := fresh.ConnectionCount(); got != 2 {
		t.Fatalf("ConnectionCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 0, Draining: true, Generation: 5, Revision: 6}) {
		t.Fatalf("Endpoint(e-1) after restore = %+v/%v, want the drain mark kept", view, ok)
	}
	if view, ok := fresh.Endpoint("e-2"); !ok || view != (impl.EndpointView{ID: "e-2", Capacity: 4, Load: 2, Generation: 2, Revision: 6}) {
		t.Fatalf("Endpoint(e-2) after restore = %+v/%v, want both connections", view, ok)
	}
	if got := fresh.ConnectionsOn("e-2"); !slices.Equal(got, []string{"c-1", "c-2"}) {
		t.Fatalf("ConnectionsOn(e-2) after restore = %v, want both connections", got)
	}
	if got := fresh.DrainingEndpoints(); !slices.Equal(got, []string{"e-1"}) {
		t.Fatalf("DrainingEndpoints() after restore = %v, want e-1", got)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the snapshot checkpoint", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Adds != 2 || stats.Registers != 2 || stats.Drains != 1 || stats.Migrated != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := registerConn(t, fresh, "c-3", "e-2"); got.Load != 3 || got.Revision != 7 {
		t.Fatalf("Register(c-3, e-2) after restore = %+v, want the restored endpoint accepting at revision 7", got)
	}
	if got := closeConn(t, fresh, "c-1"); got.Load != 2 || got.Revision != 8 {
		t.Fatalf("CloseConnection(c-1) after restore = %+v, want the restored connection closed at revision 8", got)
	}
	for position, payload := range [][]byte{nil, []byte("not-a-cluster"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", position, len(payload), err)
		}
		if got := fresh.ConnectionCount(); got != 2 {
			t.Fatalf("ConnectionCount() after rejected payload %d = %d, want 2", position, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 8", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreDropsStagedRegistrations(t *testing.T) {
	source := newCluster(t)
	addEndpoint(t, source, "e-1", 4)
	registerConn(t, source, "c-1", "e-1")
	plan := beginRegister(t, source, "c-2", "e-1")
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if checkpoint != (impl.CheckpointView{ID: 1, Endpoints: 1, Connections: 1, Draining: 0, Revision: 3}) {
		t.Fatalf("Checkpoint() = %+v, want the reservation left out of the shape", checkpoint)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newCluster(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.PendingRegisters(); len(got) != 0 {
		t.Fatalf("PendingRegisters() after restore = %+v, want the staged registration dropped", got)
	}
	if _, err := fresh.CommitRegister(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitRegister of a plan staged before the snapshot = %v, want ErrUnknownPlan", err)
	}
	if got := fresh.Summary(); got != (impl.Summary{Endpoints: 1, Connections: 1, Checkpoints: 1, Revision: 3}) {
		t.Fatalf("Summary() after restore = %+v, want the reservation gone", got)
	}
	if view, ok := fresh.Endpoint("e-1"); !ok || view != (impl.EndpointView{ID: "e-1", Capacity: 4, Load: 1, Generation: 3, Revision: 3}) {
		t.Fatalf("Endpoint(e-1) after restore = %+v/%v, want the one connection", view, ok)
	}
	if got := registerConn(t, fresh, "c-2", "e-1"); got.Load != 2 || got.Generation != 4 || got.Revision != 4 {
		t.Fatalf("Register(c-2, e-1) after restore = %+v, want the freed slot used at revision 4", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelRegistrationsOnDistinctEndpoints(t *testing.T) {
	table := impl.NewEndpointDrainMigration(impl.Config{
		MaxEndpoints:   8,
		MaxConnections: 24,
		MaxPlans:       4,
		MaxCheckpoints: 1,
		MaxScan:        32,
	})
	for index := 1; index <= 8; index++ {
		addEndpoint(t, table, fmt.Sprintf("e-%d", index), 4)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 24)
	for worker := 1; worker <= 8; worker++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			endpoint := fmt.Sprintf("e-%d", index)
			for round := 0; round < 3; round++ {
				connection := fmt.Sprintf("c-%d-%d", index, round)
				if _, err := table.Register(connection, endpoint); err != nil {
					failures <- err
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("registration on a distinct endpoint: %v", err)
	}
	if got := table.EndpointCount(); got != 8 {
		t.Fatalf("EndpointCount() = %d, want 8", got)
	}
	if got := table.ConnectionCount(); got != 24 {
		t.Fatalf("ConnectionCount() = %d, want 24", got)
	}
	for index := 1; index <= 8; index++ {
		id := fmt.Sprintf("e-%d", index)
		if view, ok := table.Endpoint(id); !ok || view.Load != 3 || view.Generation != 4 {
			t.Fatalf("Endpoint(%s) = %+v/%v, want three connections", id, view, ok)
		}
		if got := len(table.ConnectionsOn(id)); got != 3 {
			t.Fatalf("ConnectionsOn(%s) holds %d connections, want 3", id, got)
		}
	}
	if got := table.Generation(); got != 32 {
		t.Fatalf("Generation() = %d, want 32 after the parallel work", got)
	}
	stats := table.Stats()
	if stats.Adds != 8 || stats.Registers != 24 || stats.Rejected != 0 || stats.Connections != 24 {
		t.Fatalf("Stats() = %+v, want eight endpoints over 24 registrations", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
