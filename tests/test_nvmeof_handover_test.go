package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-nvmeof-ownership-handover"
)

func testNVMeOFConfig() impl.Config {
	return impl.Config{
		MaxControllers:             4,
		MaxNamespacesPerController: 4,
		MaxInflightPerNamespace:    4,
		MaxPendingTransfers:        4,
		MaxScan:                    32,
	}
}

func newNVMeOFLedger(t *testing.T) *impl.NVMeOFHandoverLedger {
	t.Helper()
	return impl.NewNVMeOFHandoverLedger(testNVMeOFConfig())
}

func mustController(t *testing.T, ledger *impl.NVMeOFHandoverLedger, controller string) impl.ControllerView {
	t.Helper()
	view, err := ledger.AddController(controller)
	if err != nil {
		t.Fatalf("AddController(%s): %v", controller, err)
	}
	return view
}

func mustNamespace(t *testing.T, ledger *impl.NVMeOFHandoverLedger, namespace, controller string) impl.NamespaceView {
	t.Helper()
	view, err := ledger.AddNamespace(namespace, controller)
	if err != nil {
		t.Fatalf("AddNamespace(%s, %s): %v", namespace, controller, err)
	}
	return view
}

func mustUpgrade(t *testing.T, ledger *impl.NVMeOFHandoverLedger, source, target string) impl.UpgradeTicket {
	t.Helper()
	ticket, err := ledger.BeginUpgrade(source, target)
	if err != nil {
		t.Fatalf("BeginUpgrade(%s, %s): %v", source, target, err)
	}
	return ticket
}

func mustTransfer(t *testing.T, ledger *impl.NVMeOFHandoverLedger, namespace, to string, ownershipGen uint64) impl.TransferTicket {
	t.Helper()
	ticket, err := ledger.BeginTransfer(namespace, to, ownershipGen)
	if err != nil {
		t.Fatalf("BeginTransfer(%s, %s, %d): %v", namespace, to, ownershipGen, err)
	}
	return ticket
}

func mustIO(t *testing.T, ledger *impl.NVMeOFHandoverLedger, namespace, io string, ownerGen uint64) impl.IOTicket {
	t.Helper()
	ticket, err := ledger.BeginIO(namespace, io, ownerGen)
	if err != nil {
		t.Fatalf("BeginIO(%s, %s, %d): %v", namespace, io, ownerGen, err)
	}
	return ticket
}

func checkNVMeOFScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewNVMeOFHandoverLedger(testNVMeOFConfig())
	if got := ledger.Config(); got != testNVMeOFConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testNVMeOFConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ControllerCount(); got != 0 {
		t.Fatalf("ControllerCount() = %d, want 0", got)
	}
	if got := ledger.Controllers(); len(got) != 0 {
		t.Fatalf("Controllers() = %v, want none", got)
	}
	if view, ok := ledger.Controller("c1"); ok || view.Controller != "" {
		t.Fatalf("Controller(c1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.NamespaceCount("c1"); got != 0 {
		t.Fatalf("NamespaceCount(c1) = %d, want 0", got)
	}
	if got := ledger.Namespaces("c1"); len(got) != 0 {
		t.Fatalf("Namespaces(c1) = %v, want none", got)
	}
	if view, ok := ledger.Namespace("ns1"); ok || view.Namespace != "" {
		t.Fatalf("Namespace(ns1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.IOCount("ns1"); got != 0 {
		t.Fatalf("IOCount(ns1) = %d, want 0", got)
	}
	if got := ledger.IOs("ns1"); len(got) != 0 {
		t.Fatalf("IOs(ns1) = %v, want none", got)
	}
	if got := ledger.Inflight("ns1"); len(got) != 0 {
		t.Fatalf("Inflight(ns1) = %v, want none", got)
	}
	if view, ok := ledger.IO("io1"); ok || view.IO != "" {
		t.Fatalf("IO(io1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.UpgradeCount(); got != 0 {
		t.Fatalf("UpgradeCount() = %d, want 0", got)
	}
	if view, ok := ledger.Upgrade("up-1"); ok || view.Ticket != "" {
		t.Fatalf("Upgrade(up-1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.TransferPending("ns1"); ok || view.Ticket != "" {
		t.Fatalf("TransferPending(ns1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastTransfer(); got != (impl.TransferReceipt{}) {
		t.Fatalf("LastTransfer() = %+v, want zero", got)
	}
	if got := ledger.LastIO(); got != (impl.IOReport{}) {
		t.Fatalf("LastIO() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	tight := testNVMeOFConfig()
	tight.MaxControllers = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the controller count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testNVMeOFConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testNVMeOFConfig()
	negative.MaxInflightPerNamespace = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative queue bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxControllers:             6,
		MaxNamespacesPerController: 6,
		MaxInflightPerNamespace:    6,
		MaxPendingTransfers:        6,
		MaxScan:                    40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustController(t, ledger, "c3")
	if view != (impl.ControllerView{Controller: "c3", State: "active"}) {
		t.Fatalf("AddController(c3) = %+v, want a fresh active controller", view)
	}
	stats := ledger.Stats()
	if stats.Controllers != 3 || stats.Rejected != 3 || stats.ControllersHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three controllers and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddControllerAndNamespace(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	first := mustController(t, ledger, "c1")
	if first != (impl.ControllerView{Controller: "c1", State: "active"}) {
		t.Fatalf("AddController(c1) = %+v, want an active controller", first)
	}
	mustController(t, ledger, "c2")
	namespace := mustNamespace(t, ledger, "ns1", "c1")
	if namespace != (impl.NamespaceView{Namespace: "ns1", Owner: "c1", OwnershipGen: 1}) {
		t.Fatalf("AddNamespace(ns1, c1) = %+v, want generation one", namespace)
	}
	if got := ledger.NamespaceCount("c1"); got != 1 {
		t.Fatalf("NamespaceCount(c1) = %d, want 1", got)
	}
	if got := ledger.Namespaces("c1"); !slices.Equal(got, []impl.NamespaceView{namespace}) {
		t.Fatalf("Namespaces(c1) = %+v, want ns1", got)
	}
	if view, ok := ledger.Controller("c1"); !ok || view.Namespaces != 1 {
		t.Fatalf("Controller(c1) = %+v/%v, want one namespace", view, ok)
	}
	if got := ledger.IOCount("ns1"); got != 0 {
		t.Fatalf("IOCount(ns1) = %d, want 0", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Controllers: 2, Namespaces: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two controllers over one namespace", got)
	}
	stats := ledger.Stats()
	if stats.Controllers != 2 || stats.Namespaces != 1 || stats.NamespacesHeld != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two controllers and one namespace", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpgradeAndTransferComplete(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	mustNamespace(t, ledger, "ns1", "c1")
	upgrade := mustUpgrade(t, ledger, "c1", "c2")
	if upgrade != (impl.UpgradeTicket{Ticket: "up-1", Source: "c1", Target: "c2", Open: true}) {
		t.Fatalf("BeginUpgrade(c1, c2) = %+v, want the first ticket", upgrade)
	}
	if view, ok := ledger.Controller("c1"); !ok || view.State != "upgrading" {
		t.Fatalf("Controller(c1) = %+v/%v, want it upgrading", view, ok)
	}
	transfer := mustTransfer(t, ledger, "ns1", "c2", 2)
	if transfer != (impl.TransferTicket{
		Ticket: "tf-1", Namespace: "ns1", From: "c1", To: "c2", OwnershipGen: 2, Open: true,
	}) {
		t.Fatalf("BeginTransfer(ns1, c2, 2) = %+v, want the first handover", transfer)
	}
	if view, ok := ledger.TransferPending("ns1"); !ok || view != transfer {
		t.Fatalf("TransferPending(ns1) = %+v/%v, want the open ticket", view, ok)
	}
	receipt, err := ledger.CommitTransfer(transfer.Ticket)
	if err != nil {
		t.Fatalf("CommitTransfer(%s): %v", transfer.Ticket, err)
	}
	checkNVMeOFScan(t, receipt.Scanned, ledger.Config().MaxScan)
	receipt.Scanned = 0
	if receipt != (impl.TransferReceipt{
		Namespace: "ns1", From: "c1", To: "c2", OwnershipGen: 2, Drained: 0, Revision: 6,
	}) {
		t.Fatalf("CommitTransfer = %+v, want the namespace moved at revision 6", receipt)
	}
	if view, ok := ledger.Namespace("ns1"); !ok || view != (impl.NamespaceView{
		Namespace: "ns1", Owner: "c2", OwnershipGen: 2,
	}) {
		t.Fatalf("Namespace(ns1) = %+v/%v, want c2 at generation two", view, ok)
	}
	report, err := ledger.CommitUpgrade(upgrade.Ticket)
	if err != nil {
		t.Fatalf("CommitUpgrade(%s): %v", upgrade.Ticket, err)
	}
	checkNVMeOFScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.UpgradeReport{
		Ticket: "up-1", Source: "c1", Target: "c2", Remaining: 0, Revision: 7,
	}) {
		t.Fatalf("CommitUpgrade = %+v, want the source retired at revision 7", report)
	}
	if view, ok := ledger.Controller("c1"); !ok || view.State != "retired" || view.Namespaces != 0 {
		t.Fatalf("Controller(c1) = %+v/%v, want it retired without namespaces", view, ok)
	}
	stats := ledger.Stats()
	if stats.Upgrades != 1 || stats.Transfers != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one upgrade and one transfer", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTransferDrainsInflightIO(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	mustNamespace(t, ledger, "ns1", "c1")
	mustUpgrade(t, ledger, "c1", "c2")
	transfer := mustTransfer(t, ledger, "ns1", "c2", 2)
	mustIO(t, ledger, "ns1", "io1", 1)
	mustIO(t, ledger, "ns1", "io2", 1)
	if view, ok := ledger.Namespace("ns1"); !ok || view.Inflight != 2 {
		t.Fatalf("Namespace(ns1) = %+v/%v, want two in-flight ios", view, ok)
	}
	receipt, err := ledger.CommitTransfer(transfer.Ticket)
	if err != nil {
		t.Fatalf("CommitTransfer(%s): %v", transfer.Ticket, err)
	}
	if receipt.Drained != 2 || receipt.Revision != 8 {
		t.Fatalf("CommitTransfer = %+v, want two drained ios at revision 8", receipt)
	}
	if view, ok := ledger.Namespace("ns1"); !ok || view.Inflight != 0 || view.Completed != 2 {
		t.Fatalf("Namespace(ns1) = %+v/%v, want the queue drained", view, ok)
	}
	if _, ok := ledger.IO("io1"); !ok {
		t.Fatalf("IO(io1) = false, want the drained row kept as completed")
	}
	if _, err := ledger.CompleteIO("io1", 1); !errors.Is(err, impl.ErrIOClosed) {
		t.Fatalf("CompleteIO on a drained io = %v, want ErrIOClosed", err)
	}
	mustIO(t, ledger, "ns1", "io3", 2)
	report, err := ledger.CompleteIO("io3", 2)
	if err != nil {
		t.Fatalf("CompleteIO(io3, 2): %v", err)
	}
	checkNVMeOFScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.IOReport{
		IO: "io3", Namespace: "ns1", OwnerGen: 2, Inflight: 0, Revision: 10,
	}) {
		t.Fatalf("CompleteIO(io3, 2) = %+v, want the new generation io completed", report)
	}
	if got := ledger.LastIO(); got.IO != "io3" || got.Revision != 10 {
		t.Fatalf("LastIO() = %+v, want the stored receipt", got)
	}
	stats := ledger.Stats()
	if stats.Admitted != 3 || stats.Completed != 1 || stats.Transfers != 1 {
		t.Fatalf("Stats() = %+v, want three admitted and one completed", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRollbackUpgradeRestoresSource(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	mustUpgrade(t, ledger, "c1", "c2")
	report, err := ledger.RollbackUpgrade("c1")
	if err != nil {
		t.Fatalf("RollbackUpgrade(c1): %v", err)
	}
	checkNVMeOFScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.RollbackReport{Ticket: "up-1", Source: "c1", Target: "c2", Transfers: 0, Revision: 4}) {
		t.Fatalf("RollbackUpgrade(c1) = %+v, want the upgrade closed at revision 4", report)
	}
	if view, ok := ledger.Controller("c1"); !ok || view.State != "active" {
		t.Fatalf("Controller(c1) = %+v/%v, want it active again", view, ok)
	}
	if view, ok := ledger.Upgrade("up-1"); !ok || view.Open {
		t.Fatalf("Upgrade(up-1) = %+v/%v, want it closed", view, ok)
	}
	if _, err := ledger.RollbackUpgrade("c1"); !errors.Is(err, impl.ErrNoUpgrade) {
		t.Fatalf("repeated RollbackUpgrade = %v, want ErrNoUpgrade", err)
	}
	again := mustUpgrade(t, ledger, "c1", "c2")
	if again.Ticket != "up-2" {
		t.Fatalf("BeginUpgrade after the rollback = %+v, want a fresh ticket", again)
	}
	stats := ledger.Stats()
	if stats.Upgrades != 1 || stats.Rollbacks != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one upgrade, one rollback and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactInflightKeepsNewestCompleted(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustNamespace(t, ledger, "ns1", "c1")
	mustIO(t, ledger, "ns1", "io1", 1)
	if _, err := ledger.CompleteIO("io1", 1); err != nil {
		t.Fatalf("CompleteIO(io1, 1): %v", err)
	}
	mustIO(t, ledger, "ns1", "io2", 1)
	if _, err := ledger.CompleteIO("io2", 1); err != nil {
		t.Fatalf("CompleteIO(io2, 1): %v", err)
	}
	report, err := ledger.CompactInflight("ns1", 1)
	if err != nil {
		t.Fatalf("CompactInflight(ns1, 1): %v", err)
	}
	checkNVMeOFScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.CompactReport{Namespace: "ns1", Dropped: 1, Inflight: 0, Revision: 7}) {
		t.Fatalf("CompactInflight(ns1, 1) = %+v, want the older completion dropped", report)
	}
	if _, ok := ledger.IO("io1"); ok {
		t.Fatalf("IO(io1) = true, want the older completion dropped")
	}
	if view, ok := ledger.IO("io2"); !ok || view.State != "completed" {
		t.Fatalf("IO(io2) = %+v/%v, want the newest completion kept", view, ok)
	}
	if got := ledger.IOCount("ns1"); got != 1 {
		t.Fatalf("IOCount(ns1) = %d, want 1", got)
	}
	again, err := ledger.CompactInflight("ns1", 4)
	if err != nil {
		t.Fatalf("repeated CompactInflight(ns1, 4): %v", err)
	}
	again.Scanned = 0
	if again != (impl.CompactReport{Namespace: "ns1", Dropped: 0, Inflight: 0, Revision: 7}) {
		t.Fatalf("repeated CompactInflight = %+v, want no change at revision 7", again)
	}
	mustIO(t, ledger, "ns1", "io3", 1)
	if got := ledger.Summary(); got != (impl.Summary{
		Controllers: 1, Namespaces: 1, Inflight: 1, Completed: 1, Revision: 8,
	}) {
		t.Fatalf("Summary() = %+v, want one in-flight and one completed row", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedArguments(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	if _, err := ledger.AddController(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddController with an empty identifier = %v, want ErrArgument", err)
	}
	mustController(t, ledger, "c1")
	if _, err := ledger.AddController("c1"); !errors.Is(err, impl.ErrDuplicateController) {
		t.Fatalf("repeated AddController = %v, want ErrDuplicateController", err)
	}
	if _, err := ledger.AddNamespace("", "c1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddNamespace with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.AddNamespace("ns1", "ghost"); !errors.Is(err, impl.ErrUnknownController) {
		t.Fatalf("AddNamespace under an unknown controller = %v, want ErrUnknownController", err)
	}
	mustNamespace(t, ledger, "ns1", "c1")
	if _, err := ledger.AddNamespace("ns1", "c1"); !errors.Is(err, impl.ErrDuplicateNamespace) {
		t.Fatalf("repeated AddNamespace = %v, want ErrDuplicateNamespace", err)
	}
	if _, err := ledger.BeginUpgrade("ghost", "c1"); !errors.Is(err, impl.ErrUnknownController) {
		t.Fatalf("BeginUpgrade from an unknown controller = %v, want ErrUnknownController", err)
	}
	if _, err := ledger.BeginUpgrade("c1", "c1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginUpgrade onto the same controller = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginTransfer("ns1", "ghost", 2); !errors.Is(err, impl.ErrUnknownController) {
		t.Fatalf("BeginTransfer to an unknown controller = %v, want ErrUnknownController", err)
	}
	if _, err := ledger.BeginTransfer("ghost", "c1", 2); !errors.Is(err, impl.ErrUnknownNamespace) {
		t.Fatalf("BeginTransfer of an unknown namespace = %v, want ErrUnknownNamespace", err)
	}
	if _, err := ledger.BeginIO("ns1", "io1", 2); !errors.Is(err, impl.ErrOwnershipStale) {
		t.Fatalf("BeginIO under a future generation = %v, want ErrOwnershipStale", err)
	}
	if _, err := ledger.CompleteIO("io1", 1); !errors.Is(err, impl.ErrUnknownIO) {
		t.Fatalf("CompleteIO for an unknown io = %v, want ErrUnknownIO", err)
	}
	if _, err := ledger.CommitTransfer("ghost"); !errors.Is(err, impl.ErrUnknownTransfer) {
		t.Fatalf("CommitTransfer for an unknown ticket = %v, want ErrUnknownTransfer", err)
	}
	if _, err := ledger.CommitUpgrade("ghost"); !errors.Is(err, impl.ErrUnknownUpgrade) {
		t.Fatalf("CommitUpgrade for an unknown ticket = %v, want ErrUnknownUpgrade", err)
	}
	if _, err := ledger.RollbackUpgrade("c1"); !errors.Is(err, impl.ErrNoUpgrade) {
		t.Fatalf("RollbackUpgrade without an open upgrade = %v, want ErrNoUpgrade", err)
	}
	if err := ledger.AbortTransfer("ghost"); !errors.Is(err, impl.ErrUnknownTransfer) {
		t.Fatalf("AbortTransfer for an unknown ticket = %v, want ErrUnknownTransfer", err)
	}
	stats := ledger.Stats()
	if stats.Controllers != 1 || stats.Namespaces != 1 || stats.Rejected != 15 {
		t.Fatalf("Stats() = %+v, want one controller, one namespace and fifteen rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectTransferPreconditions(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	mustController(t, ledger, "c3")
	mustNamespace(t, ledger, "ns1", "c1")
	if _, err := ledger.BeginTransfer("ns1", "c2", 2); !errors.Is(err, impl.ErrNoUpgrade) {
		t.Fatalf("BeginTransfer without an upgrade = %v, want ErrNoUpgrade", err)
	}
	upgrade := mustUpgrade(t, ledger, "c1", "c2")
	if _, err := ledger.BeginTransfer("ns1", "c2", 3); !errors.Is(err, impl.ErrOwnershipGen) {
		t.Fatalf("BeginTransfer skipping a generation = %v, want ErrOwnershipGen", err)
	}
	if _, err := ledger.BeginTransfer("ns1", "c2", 1); !errors.Is(err, impl.ErrOwnershipGen) {
		t.Fatalf("BeginTransfer on the current generation = %v, want ErrOwnershipGen", err)
	}
	transfer := mustTransfer(t, ledger, "ns1", "c2", 2)
	if _, err := ledger.BeginTransfer("ns1", "c2", 2); !errors.Is(err, impl.ErrDuplicateTransfer) {
		t.Fatalf("second BeginTransfer for one namespace = %v, want ErrDuplicateTransfer", err)
	}
	if _, err := ledger.CommitUpgrade(upgrade.Ticket); !errors.Is(err, impl.ErrNamespacesPending) {
		t.Fatalf("CommitUpgrade with a namespace left = %v, want ErrNamespacesPending", err)
	}
	if err := ledger.AbortTransfer(transfer.Ticket); err != nil {
		t.Fatalf("AbortTransfer(%s): %v", transfer.Ticket, err)
	}
	if err := ledger.AbortTransfer(transfer.Ticket); !errors.Is(err, impl.ErrTransferClosed) {
		t.Fatalf("repeated AbortTransfer = %v, want ErrTransferClosed", err)
	}
	if _, err := ledger.CommitTransfer(transfer.Ticket); !errors.Is(err, impl.ErrTransferClosed) {
		t.Fatalf("CommitTransfer after the abort = %v, want ErrTransferClosed", err)
	}
	again := mustTransfer(t, ledger, "ns1", "c2", 2)
	if _, err := ledger.CommitTransfer(again.Ticket); err != nil {
		t.Fatalf("CommitTransfer after a fresh ticket: %v", err)
	}
	if view, ok := ledger.Namespace("ns1"); !ok || view.Owner != "c2" || view.OwnershipGen != 2 {
		t.Fatalf("Namespace(ns1) = %+v/%v, want c2 at generation two", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedIO(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustNamespace(t, ledger, "ns1", "c1")
	if _, err := ledger.BeginIO("", "io1", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginIO with an empty namespace = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginIO("ns1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginIO with an empty identifier = %v, want ErrArgument", err)
	}
	mustIO(t, ledger, "ns1", "io1", 1)
	if _, err := ledger.BeginIO("ns1", "io1", 1); !errors.Is(err, impl.ErrDuplicateIO) {
		t.Fatalf("BeginIO with a repeated identifier = %v, want ErrDuplicateIO", err)
	}
	if _, err := ledger.BeginIO("ns1", "io2", 2); !errors.Is(err, impl.ErrOwnershipStale) {
		t.Fatalf("BeginIO under a future generation = %v, want ErrOwnershipStale", err)
	}
	if _, err := ledger.BeginIO("ghost", "io2", 1); !errors.Is(err, impl.ErrUnknownNamespace) {
		t.Fatalf("BeginIO under an unknown namespace = %v, want ErrUnknownNamespace", err)
	}
	if _, err := ledger.CompleteIO("io9", 1); !errors.Is(err, impl.ErrUnknownIO) {
		t.Fatalf("CompleteIO for an unknown io = %v, want ErrUnknownIO", err)
	}
	if _, err := ledger.CompleteIO("io1", 2); !errors.Is(err, impl.ErrOwnershipStale) {
		t.Fatalf("CompleteIO under another generation = %v, want ErrOwnershipStale", err)
	}
	report, err := ledger.CompleteIO("io1", 1)
	if err != nil {
		t.Fatalf("CompleteIO(io1, 1): %v", err)
	}
	if report.IO != "io1" || report.OwnerGen != 1 || report.Inflight != 0 {
		t.Fatalf("CompleteIO(io1, 1) = %+v, want the io completed", report)
	}
	if _, err := ledger.CompleteIO("io1", 1); !errors.Is(err, impl.ErrIOClosed) {
		t.Fatalf("repeated CompleteIO = %v, want ErrIOClosed", err)
	}
	stats := ledger.Stats()
	if stats.Admitted != 1 || stats.Completed != 1 || stats.Rejected != 8 {
		t.Fatalf("Stats() = %+v, want one io over eight rejections", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestControllerNamespaceAndQueueQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxControllers:             2,
		MaxNamespacesPerController: 2,
		MaxInflightPerNamespace:    2,
		MaxPendingTransfers:        2,
		MaxScan:                    32,
	}
	ledger := impl.NewNVMeOFHandoverLedger(cfg)
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	if _, err := ledger.AddController("c3"); !errors.Is(err, impl.ErrControllerLimit) {
		t.Fatalf("AddController past the controller capacity = %v, want ErrControllerLimit", err)
	}
	mustNamespace(t, ledger, "ns1", "c1")
	mustNamespace(t, ledger, "ns2", "c1")
	if _, err := ledger.AddNamespace("ns3", "c1"); !errors.Is(err, impl.ErrNamespaceLimit) {
		t.Fatalf("AddNamespace past the controller capacity = %v, want ErrNamespaceLimit", err)
	}
	mustIO(t, ledger, "ns1", "io1", 1)
	mustIO(t, ledger, "ns1", "io2", 1)
	if _, err := ledger.BeginIO("ns1", "io3", 1); !errors.Is(err, impl.ErrInflightLimit) {
		t.Fatalf("BeginIO past the queue capacity = %v, want ErrInflightLimit", err)
	}
	if _, err := ledger.CompleteIO("io1", 1); err != nil {
		t.Fatalf("CompleteIO(io1, 1): %v", err)
	}
	if _, err := ledger.CompleteIO("io2", 1); err != nil {
		t.Fatalf("CompleteIO(io2, 1): %v", err)
	}
	if _, err := ledger.BeginIO("ns1", "io3", 1); !errors.Is(err, impl.ErrInflightLimit) {
		t.Fatalf("BeginIO with the queue full of completions = %v, want ErrInflightLimit", err)
	}
	if _, err := ledger.CompactInflight("ns1", 0); err != nil {
		t.Fatalf("CompactInflight(ns1, 0): %v", err)
	}
	mustIO(t, ledger, "ns1", "io3", 1)
	tightControllers := cfg
	tightControllers.MaxControllers = 1
	if err := ledger.Configure(tightControllers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the controller count = %v, want ErrConfig", err)
	}
	tightNamespaces := cfg
	tightNamespaces.MaxNamespacesPerController = 1
	if err := ledger.Configure(tightNamespaces); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the namespace count = %v, want ErrConfig", err)
	}
	zeroQueue := cfg
	zeroQueue.MaxInflightPerNamespace = 0
	if err := ledger.Configure(zeroQueue); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero queue bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxControllers:             4,
		MaxNamespacesPerController: 4,
		MaxInflightPerNamespace:    4,
		MaxPendingTransfers:        4,
		MaxScan:                    40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustController(t, ledger, "c3")
	mustNamespace(t, ledger, "ns3", "c2")
	stats := ledger.Stats()
	if stats.Controllers != 3 || stats.Rejected != 7 || stats.ControllersHeld != 3 || stats.NamespacesHeld != 3 {
		t.Fatalf("Stats() = %+v, want three controllers and three namespaces", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Controllers: 3, Namespaces: 3, Inflight: 1, Completed: 0, Revision: 12,
	}) {
		t.Fatalf("Summary() = %+v, want one in-flight row left", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnTransferCompleteAndCompact(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	max := ledger.Config().MaxScan
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	mustNamespace(t, ledger, "ns1", "c1")
	mustUpgrade(t, ledger, "c1", "c2")
	transfer := mustTransfer(t, ledger, "ns1", "c2", 2)
	mustIO(t, ledger, "ns1", "io1", 1)
	receipt, err := ledger.CommitTransfer(transfer.Ticket)
	if err != nil {
		t.Fatalf("CommitTransfer(%s): %v", transfer.Ticket, err)
	}
	checkNVMeOFScan(t, receipt.Scanned, max)
	mustIO(t, ledger, "ns1", "io2", 2)
	report, err := ledger.CompleteIO("io2", 2)
	if err != nil {
		t.Fatalf("CompleteIO(io2, 2): %v", err)
	}
	checkNVMeOFScan(t, report.Scanned, max)
	compact, err := ledger.CompactInflight("ns1", 0)
	if err != nil {
		t.Fatalf("CompactInflight(ns1, 0): %v", err)
	}
	checkNVMeOFScan(t, compact.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newNVMeOFLedger(t)
	mustController(t, source, "c1")
	mustController(t, source, "c2")
	mustNamespace(t, source, "ns1", "c1")
	mustUpgrade(t, source, "c1", "c2")
	transfer := mustTransfer(t, source, "ns1", "c2", 2)
	mustIO(t, source, "ns1", "io1", 1)
	mustNamespace(t, source, "ns2", "c2")
	mustIO(t, source, "ns2", "io2", 1)
	if _, err := source.CompleteIO("io2", 1); err != nil {
		t.Fatalf("CompleteIO(io2, 1): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewNVMeOFHandoverLedger(impl.Config{
		MaxControllers:             8,
		MaxNamespacesPerController: 8,
		MaxInflightPerNamespace:    8,
		MaxPendingTransfers:        8,
		MaxScan:                    48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testNVMeOFConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 9 {
		t.Fatalf("Generation() after restore = %d, want 9", got)
	}
	if got := fresh.ControllerCount(); got != 2 {
		t.Fatalf("ControllerCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Namespace("ns1"); !ok || view.Owner != "c1" || view.OwnershipGen != 1 || view.Inflight != 1 {
		t.Fatalf("Namespace(ns1) after restore = %+v/%v, want the pending handover", view, ok)
	}
	if view, ok := fresh.Namespace("ns2"); !ok || view.Completed != 1 {
		t.Fatalf("Namespace(ns2) after restore = %+v/%v, want the completed row", view, ok)
	}
	if view, ok := fresh.TransferPending("ns1"); !ok || view != transfer {
		t.Fatalf("TransferPending(ns1) after restore = %+v/%v, want the open ticket", view, ok)
	}
	if view, ok := fresh.Upgrade("up-1"); !ok || !view.Open || view.Source != "c1" {
		t.Fatalf("Upgrade(up-1) after restore = %+v/%v, want the open upgrade", view, ok)
	}
	receipt, err := fresh.CommitTransfer(transfer.Ticket)
	if err != nil {
		t.Fatalf("CommitTransfer after restore: %v", err)
	}
	if receipt.Drained != 1 || receipt.OwnershipGen != 2 {
		t.Fatalf("CommitTransfer after restore = %+v, want the restored io drained", receipt)
	}
	report, err := fresh.CommitUpgrade("up-1")
	if err != nil {
		t.Fatalf("CommitUpgrade after restore: %v", err)
	}
	if report.Remaining != 0 || report.Revision < 9 {
		t.Fatalf("CommitUpgrade after restore = %+v, want the source retired", report)
	}
	if view, ok := fresh.Controller("c1"); !ok || view.State != "retired" {
		t.Fatalf("Controller(c1) after restore = %+v/%v, want it retired", view, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newNVMeOFLedger(t)
	mustController(t, ledger, "c1")
	mustController(t, ledger, "c2")
	mustNamespace(t, ledger, "ns1", "c1")
	mustUpgrade(t, ledger, "c1", "c2")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-nvmeof-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := ledger.Namespace("ns1"); !ok || view.Owner != "c1" || view.OwnershipGen != 1 {
			t.Fatalf("Namespace(ns1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := ledger.Upgrade("up-1"); !ok || !view.Open {
			t.Fatalf("Upgrade(up-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelIOsOnDistinctNamespaces(t *testing.T) {
	cfg := testNVMeOFConfig()
	cfg.MaxControllers = 8
	cfg.MaxNamespacesPerController = 2
	ledger := impl.NewNVMeOFHandoverLedger(cfg)
	namespaces := []string{"ns0", "ns1", "ns2", "ns3", "ns4", "ns5"}
	for _, namespace := range namespaces {
		controller := "c" + namespace[2:]
		mustController(t, ledger, controller)
		mustNamespace(t, ledger, namespace, controller)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(namespaces))
	for _, namespace := range namespaces {
		wg.Add(1)
		go func(ns string) {
			defer wg.Done()
			if _, err := ledger.BeginIO(ns, "io-"+ns, 1); err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CompleteIO("io-"+ns, 1); err != nil {
				failures <- err
			}
		}(namespace)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("io on a distinct namespace: %v", err)
	}
	for _, namespace := range namespaces {
		if view, ok := ledger.Namespace(namespace); !ok || view.Inflight != 0 || view.Completed != 1 {
			t.Fatalf("Namespace(%s) = %+v/%v, want one completed io", namespace, view, ok)
		}
	}
	if got := ledger.Stats().Admitted; got != 6 {
		t.Fatalf("Stats().Admitted = %d, want 6", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Controllers: 6, Namespaces: 6, Inflight: 0, Completed: 6, Revision: 24,
	}) {
		t.Fatalf("Summary() = %+v, want six namespaces over six completions", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
