package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-nat-port-binding"
)

func testPortConfig() impl.Config {
	return impl.Config{
		PortCount:      16,
		MaxBindings:    12,
		IdleTicks:      4,
		MaxPlans:       3,
		MaxCheckpoints: 2,
		MaxScan:        32,
	}
}

func newTable(t *testing.T) *impl.NATPortBinding {
	t.Helper()
	return impl.NewNATPortBinding(testPortConfig())
}

func bindPort(t *testing.T, table *impl.NATPortBinding, inside string, port uint16) impl.BindReceipt {
	t.Helper()
	receipt, err := table.Bind(inside, port)
	if err != nil {
		t.Fatalf("Bind(%s, %d): %v", inside, port, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	if got := table.LastBind(); got != receipt {
		t.Fatalf("LastBind() = %+v, want the receipt just returned %+v", got, receipt)
	}
	return receipt
}

func allocatePort(t *testing.T, table *impl.NATPortBinding, inside string, want uint16) impl.BindReceipt {
	t.Helper()
	receipt, err := table.Allocate(inside)
	if err != nil {
		t.Fatalf("Allocate(%s): %v", inside, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	if receipt.Port != want {
		t.Fatalf("Allocate(%s) granted port %d, want %d", inside, receipt.Port, want)
	}
	return receipt
}

func forwardBytes(t *testing.T, table *impl.NATPortBinding, port uint16, generation uint64, bytes int) impl.ForwardReceipt {
	t.Helper()
	receipt, err := table.Forward(port, generation, bytes)
	if err != nil {
		t.Fatalf("Forward(%d, %d, %d): %v", port, generation, bytes, err)
	}
	if got := table.LastForward(); got != receipt {
		t.Fatalf("LastForward() = %+v, want the receipt just returned %+v", got, receipt)
	}
	return receipt
}

func releasePort(t *testing.T, table *impl.NATPortBinding, port uint16, generation uint64) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := table.Release(port, generation)
	if err != nil {
		t.Fatalf("Release(%d, %d): %v", port, generation, err)
	}
	return receipt
}

func beginBind(t *testing.T, table *impl.NATPortBinding, inside string, port uint16) impl.BindPlan {
	t.Helper()
	plan, err := table.BeginBind(inside, port)
	if err != nil {
		t.Fatalf("BeginBind(%s, %d): %v", inside, port, err)
	}
	if plan.ID == 0 {
		t.Fatalf("BeginBind(%s, %d) returned plan identifier zero", inside, port)
	}
	return plan
}

func advanceTicks(t *testing.T, table *impl.NATPortBinding, ticks uint64) impl.ExpireReport {
	t.Helper()
	report, err := table.Advance(ticks)
	if err != nil {
		t.Fatalf("Advance(%d): %v", ticks, err)
	}
	checkScanned(t, report.Scanned, table.Config().MaxScan)
	if got := table.LastExpire(); got != report {
		t.Fatalf("LastExpire() = %+v, want the report just returned %+v", got, report)
	}
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d ports, want between 1 and %d", scanned, max)
	}
}

func checkBitmap(t *testing.T, got []uint64, words int, ports []uint16) {
	t.Helper()
	if len(got) != words {
		t.Fatalf("bitmap has %d words, want %d", len(got), words)
	}
	set := 0
	for _, port := range ports {
		if port == 0 {
			t.Fatalf("test asks for port zero")
		}
		bit := int(port) - 1
		if got[bit/64]&(uint64(1)<<(uint(bit)%64)) == 0 {
			t.Fatalf("bitmap %v does not hold port %d", got, port)
		}
	}
	for _, word := range got {
		set += popcount(word)
	}
	if set != len(ports) {
		t.Fatalf("bitmap %v holds %d ports, want %d", got, set, len(ports))
	}
}

func popcount(word uint64) int {
	count := 0
	for word != 0 {
		word &= word - 1
		count++
	}
	return count
}

func TestNewTableReportsEmptyState(t *testing.T) {
	table := impl.NewNATPortBinding(testPortConfig())
	if got := table.Config(); got != testPortConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPortConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.Ticks(); got != 0 {
		t.Fatalf("Ticks() = %d, want 0", got)
	}
	if got := table.PortCount(); got != 16 {
		t.Fatalf("PortCount() = %d, want 16", got)
	}
	if got := table.Bindings(); got != 0 {
		t.Fatalf("Bindings() = %d, want 0", got)
	}
	if got := table.FreePorts(); got != 16 {
		t.Fatalf("FreePorts() = %d, want 16", got)
	}
	if view, ok := table.Binding(1); ok || view.Port != 0 {
		t.Fatalf("Binding(1) = %+v/%v, want no binding", view, ok)
	}
	if got := table.BindingsOn("10.0.0.1"); len(got) != 0 {
		t.Fatalf("BindingsOn(10.0.0.1) = %v, want none", got)
	}
	if got := table.PendingBinds(); len(got) != 0 {
		t.Fatalf("PendingBinds() = %+v, want none", got)
	}
	if got := table.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints() = %+v, want none", got)
	}
	checkBitmap(t, table.PortBitmap(), 1, nil)
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastBind(); got != (impl.BindReceipt{}) {
		t.Fatalf("LastBind() = %+v, want zero", got)
	}
	if got := table.LastForward(); got != (impl.ForwardReceipt{}) {
		t.Fatalf("LastForward() = %+v, want zero", got)
	}
	if got := table.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureWidensTable(t *testing.T) {
	table := newTable(t)
	wide := impl.Config{
		PortCount:      64,
		MaxBindings:    32,
		IdleTicks:      8,
		MaxPlans:       4,
		MaxCheckpoints: 3,
		MaxScan:        128,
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
	if got := table.PortCount(); got != 64 {
		t.Fatalf("PortCount() = %d, want 64", got)
	}
	if got := table.FreePorts(); got != 64 {
		t.Fatalf("FreePorts() = %d, want 64", got)
	}
	first := bindPort(t, table, "10.0.0.1", 5)
	if first != (impl.BindReceipt{Port: 5, Inside: "10.0.0.1", Generation: 1, Bindings: 1, Free: 63, Scanned: 1, Revision: 1}) {
		t.Fatalf("Bind(10.0.0.1, 5) = %+v, want the first binding at revision 1", first)
	}
	second := allocatePort(t, table, "10.0.0.2", 1)
	if second.Generation != 2 || second.Bindings != 2 || second.Free != 62 || second.Revision != 2 {
		t.Fatalf("Allocate(10.0.0.2) = %+v, want the lowest free port at revision 2", second)
	}
	if view, ok := table.Binding(5); !ok || view != (impl.BindingView{Port: 5, Inside: "10.0.0.1", Generation: 1, TicksLeft: 8, Revision: 1}) {
		t.Fatalf("Binding(5) = %+v/%v, want the widened idle window", view, ok)
	}
	if got := table.BindingsOn("10.0.0.1"); !slices.Equal(got, []uint16{5}) {
		t.Fatalf("BindingsOn(10.0.0.1) = %v, want port 5", got)
	}
	stats := table.Stats()
	if stats.Binds != 2 || stats.Bindings != 2 || stats.Free != 62 || stats.Rejected != 0 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two bindings and no rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsBoundsBelowUsage(t *testing.T) {
	table := newTable(t)
	bindPort(t, table, "a", 3)
	bindPort(t, table, "b", 4)
	bindPort(t, table, "c", 5)
	beginBind(t, table, "d", 6)
	beginBind(t, table, "e", 7)
	belowPorts := testPortConfig()
	belowPorts.PortCount = 6
	if err := table.Configure(belowPorts); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the reserved port = %v, want ErrConfig", err)
	}
	belowBindings := testPortConfig()
	belowBindings.MaxBindings = 2
	if err := table.Configure(belowBindings); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the published bindings = %v, want ErrConfig", err)
	}
	zeroIdle := testPortConfig()
	zeroIdle.IdleTicks = 0
	if err := table.Configure(zeroIdle); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without an idle window = %v, want ErrConfig", err)
	}
	belowPlans := testPortConfig()
	belowPlans.MaxPlans = 1
	if err := table.Configure(belowPlans); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the staged bindings = %v, want ErrConfig", err)
	}
	negativeScan := testPortConfig()
	negativeScan.MaxScan = -1
	if err := table.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := table.Config(); got != testPortConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testPortConfig())
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 5", got)
	}
	if got := table.Bindings(); got != 3 {
		t.Fatalf("Bindings() = %d, want 3", got)
	}
	if got := len(table.PendingBinds()); got != 2 {
		t.Fatalf("PendingBinds() holds %d bindings, want 2", got)
	}
	if got := table.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBindAllocateRelease(t *testing.T) {
	table := newTable(t)
	if got := bindPort(t, table, "a", 4); got != (impl.BindReceipt{Port: 4, Inside: "a", Generation: 1, Bindings: 1, Free: 15, Scanned: 1, Revision: 1}) {
		t.Fatalf("Bind(a, 4) = %+v, want the first binding at revision 1", got)
	}
	if got := allocatePort(t, table, "b", 1); got.Generation != 2 || got.Bindings != 2 || got.Free != 14 || got.Revision != 2 {
		t.Fatalf("Allocate(b) = %+v, want the lowest free port at revision 2", got)
	}
	if got := allocatePort(t, table, "c", 2); got.Generation != 3 || got.Revision != 3 {
		t.Fatalf("Allocate(c) = %+v, want the next free port at revision 3", got)
	}
	if got := table.BindingsOn("a"); !slices.Equal(got, []uint16{4}) {
		t.Fatalf("BindingsOn(a) = %v, want port 4", got)
	}
	if got := table.BindingsOn("b"); !slices.Equal(got, []uint16{1}) {
		t.Fatalf("BindingsOn(b) = %v, want port 1", got)
	}
	if got := table.BindingsOn("z"); len(got) != 0 {
		t.Fatalf("BindingsOn(z) = %v, want none", got)
	}
	if view, ok := table.Binding(1); !ok || view != (impl.BindingView{Port: 1, Inside: "b", Generation: 2, TicksLeft: 4, Revision: 2}) {
		t.Fatalf("Binding(1) = %+v/%v, want the allocated binding", view, ok)
	}
	checkBitmap(t, table.PortBitmap(), 1, []uint16{1, 2, 4})
	if got := releasePort(t, table, 4, 1); got != (impl.ReleaseReceipt{Port: 4, Inside: "a", Generation: 1, Bindings: 2, Free: 14, Revision: 4}) {
		t.Fatalf("Release(4, 1) = %+v, want the first binding dropped at revision 4", got)
	}
	if _, ok := table.Binding(4); ok {
		t.Fatalf("Binding(4) after the release reports a binding, want none")
	}
	if got := allocatePort(t, table, "d", 4); got.Generation != 4 || got.Bindings != 3 || got.Free != 13 || got.Revision != 5 {
		t.Fatalf("Allocate(d) = %+v, want the released port reused at revision 5", got)
	}
	checkBitmap(t, table.PortBitmap(), 1, []uint16{1, 2, 4})
	stats := table.Stats()
	if stats.Binds != 4 || stats.Releases != 1 || stats.Bindings != 3 || stats.Free != 13 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four bindings and one release", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestForwardUsesCurrentGeneration(t *testing.T) {
	table := newTable(t)
	bindPort(t, table, "a", 3)
	if got := forwardBytes(t, table, 3, 1, 512); got != (impl.ForwardReceipt{Port: 3, Inside: "a", Generation: 1, Bytes: 512, Forwards: 1, Revision: 2}) {
		t.Fatalf("Forward(3, 1, 512) = %+v, want the first forward at revision 2", got)
	}
	if got := forwardBytes(t, table, 3, 1, 256); got.Forwards != 2 || got.Bytes != 256 || got.Revision != 3 {
		t.Fatalf("Forward(3, 1, 256) = %+v, want the second forward at revision 3", got)
	}
	if view, ok := table.Binding(3); !ok || view.Forwards != 2 || view.Revision != 3 {
		t.Fatalf("Binding(3) = %+v/%v, want two forwards counted", view, ok)
	}
	if got := advanceTicks(t, table, 2); got != (impl.ExpireReport{Ticks: 2, Expired: 0, Bindings: 1, Free: 15, Scanned: 1, Revision: 4}) {
		t.Fatalf("Advance(2) = %+v, want the tick moved without an expiry", got)
	}
	if view, ok := table.Binding(3); !ok || view.TicksLeft != 2 {
		t.Fatalf("Binding(3) after the advance = %+v/%v, want two ticks left", view, ok)
	}
	stats := table.Stats()
	if stats.Forwards != 2 || stats.Advances != 1 || stats.Rejected != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two forwards and one advance", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRebindAfterReleaseUsesNewGeneration(t *testing.T) {
	table := newTable(t)
	bindPort(t, table, "a", 6)
	if got := releasePort(t, table, 6, 1); got != (impl.ReleaseReceipt{Port: 6, Inside: "a", Generation: 1, Bindings: 0, Free: 16, Revision: 2}) {
		t.Fatalf("Release(6, 1) = %+v, want the table emptied at revision 2", got)
	}
	second := bindPort(t, table, "b", 6)
	if second != (impl.BindReceipt{Port: 6, Inside: "b", Generation: 2, Bindings: 1, Free: 15, Scanned: 1, Revision: 3}) {
		t.Fatalf("Bind(b, 6) = %+v, want a fresh generation at revision 3", second)
	}
	if view, ok := table.Binding(6); !ok || view != (impl.BindingView{Port: 6, Inside: "b", Generation: 2, TicksLeft: 4, Revision: 3}) {
		t.Fatalf("Binding(6) = %+v/%v, want the new inside address", view, ok)
	}
	if got := forwardBytes(t, table, 6, 2, 100); got.Forwards != 1 || got.Revision != 4 {
		t.Fatalf("Forward(6, 2, 100) = %+v, want the reused port to forward", got)
	}
	checkBitmap(t, table.PortBitmap(), 1, []uint16{6})
	stats := table.Stats()
	if stats.Binds != 2 || stats.Releases != 1 || stats.Forwards != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two bindings over one release", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceExpiresIdleBindings(t *testing.T) {
	table := newTable(t)
	bindPort(t, table, "a", 5)
	bindPort(t, table, "b", 6)
	forwardBytes(t, table, 5, 1, 64)
	if got := advanceTicks(t, table, 3); got.Expired != 0 || got.Bindings != 2 || got.Ticks != 3 || got.Revision != 4 {
		t.Fatalf("Advance(3) = %+v, want no binding expired", got)
	}
	forwardBytes(t, table, 5, 1, 64)
	report := advanceTicks(t, table, 1)
	if report.Ticks != 4 || report.Expired != 1 || report.Bindings != 1 || report.Scanned != 2 || report.Revision != 6 {
		t.Fatalf("Advance(1) = %+v, want the idle binding expired at revision 6", report)
	}
	if _, ok := table.Binding(6); ok {
		t.Fatalf("Binding(6) after the expiry reports a binding, want none")
	}
	if view, ok := table.Binding(5); !ok || view.TicksLeft != 3 {
		t.Fatalf("Binding(5) after the expiry = %+v/%v, want the forwarded binding kept", view, ok)
	}
	if _, err := table.Forward(6, 2, 10); !errors.Is(err, impl.ErrUnknownPort) {
		t.Fatalf("Forward through an expired binding = %v, want ErrUnknownPort", err)
	}
	stats := table.Stats()
	if stats.Expired != 1 || stats.Advances != 2 || stats.Bindings != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one expiry over two advances", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidPortsAndArguments(t *testing.T) {
	table := newTable(t)
	if _, err := table.Bind("", 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bind without an inside address = %v, want ErrArgument", err)
	}
	if _, err := table.Bind("a", 0); !errors.Is(err, impl.ErrPortRange) {
		t.Fatalf("Bind on port zero = %v, want ErrPortRange", err)
	}
	if _, err := table.Bind("a", 17); !errors.Is(err, impl.ErrPortRange) {
		t.Fatalf("Bind past the port range = %v, want ErrPortRange", err)
	}
	bindPort(t, table, "a", 3)
	if _, err := table.Bind("b", 3); !errors.Is(err, impl.ErrPortBusy) {
		t.Fatalf("Bind on a bound port = %v, want ErrPortBusy", err)
	}
	if _, err := table.Forward(3, 1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Forward without bytes = %v, want ErrArgument", err)
	}
	if _, err := table.Forward(3, 1, -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Forward a negative byte count = %v, want ErrArgument", err)
	}
	if _, err := table.Forward(4, 1, 100); !errors.Is(err, impl.ErrUnknownPort) {
		t.Fatalf("Forward through an unbound port = %v, want ErrUnknownPort", err)
	}
	if _, err := table.Release(4, 1); !errors.Is(err, impl.ErrUnknownPort) {
		t.Fatalf("Release of an unbound port = %v, want ErrUnknownPort", err)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want the rejections to leave it at 1", got)
	}
	if got := table.Bindings(); got != 1 {
		t.Fatalf("Bindings() = %d, want 1", got)
	}
	if got := table.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	checkBitmap(t, table.PortBitmap(), 1, []uint16{3})
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStaleGenerationOnLiveBinding(t *testing.T) {
	table := newTable(t)
	bindPort(t, table, "a", 3)
	if _, err := table.Forward(3, 2, 100); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Forward with a generation the binding does not carry = %v, want ErrStaleGeneration", err)
	}
	if _, err := table.Release(3, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Release with a generation the binding does not carry = %v, want ErrStaleGeneration", err)
	}
	if got := forwardBytes(t, table, 3, 1, 100); got.Forwards != 1 || got.Revision != 2 {
		t.Fatalf("Forward(3, 1, 100) = %+v, want the live generation accepted", got)
	}
	if got := releasePort(t, table, 3, 1); got.Revision != 3 || got.Bindings != 0 {
		t.Fatalf("Release(3, 1) = %+v, want the binding dropped at revision 3", got)
	}
	if _, err := table.Forward(3, 1, 100); !errors.Is(err, impl.ErrUnknownPort) {
		t.Fatalf("Forward after the release = %v, want ErrUnknownPort", err)
	}
	if _, err := table.Release(3, 1); !errors.Is(err, impl.ErrUnknownPort) {
		t.Fatalf("second Release = %v, want ErrUnknownPort", err)
	}
	if got := table.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	checkBitmap(t, table.PortBitmap(), 1, nil)
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStagedBindPlans(t *testing.T) {
	table := newTable(t)
	bindPort(t, table, "a", 2)
	plan := beginBind(t, table, "b", 3)
	if got := table.PendingBinds(); len(got) != 1 || got[0] != plan {
		t.Fatalf("PendingBinds() = %+v, want the staged binding", got)
	}
	if _, err := table.BeginBind("c", 3); !errors.Is(err, impl.ErrPortBusy) {
		t.Fatalf("BeginBind on a reserved port = %v, want ErrPortBusy", err)
	}
	if _, err := table.CommitBind(plan.ID+40, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitBind of an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if _, err := table.CommitBind(plan.ID, plan.Generation+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitBind with a mismatched generation = %v, want ErrStaleGeneration", err)
	}
	committed, err := table.CommitBind(plan.ID, plan.Generation)
	if err != nil {
		t.Fatalf("CommitBind(%d, %d): %v", plan.ID, plan.Generation, err)
	}
	if committed != (impl.BindReceipt{Port: 3, Inside: "b", Generation: 2, Bindings: 2, Free: 14, Scanned: 1, Revision: 3}) {
		t.Fatalf("CommitBind = %+v, want the staged binding published at revision 3", committed)
	}
	if _, err := table.CommitBind(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("second CommitBind of the same plan = %v, want ErrUnknownPlan", err)
	}
	if err := table.AbortBind(plan.ID); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortBind of a committed plan = %v, want ErrUnknownPlan", err)
	}
	second := beginBind(t, table, "c", 4)
	if err := table.AbortBind(second.ID); err != nil {
		t.Fatalf("AbortBind(%d): %v", second.ID, err)
	}
	if _, err := table.CommitBind(second.ID, second.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitBind after the abort = %v, want ErrUnknownPlan", err)
	}
	if got := table.PendingBinds(); len(got) != 0 {
		t.Fatalf("PendingBinds() = %+v, want none", got)
	}
	if got := table.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if got := table.Bindings(); got != 2 {
		t.Fatalf("Bindings() = %d, want 2", got)
	}
	stats := table.Stats()
	if stats.Rejected != 4 || stats.Aborts != 1 || stats.Commits != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one abort and four rejections", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBindingAndStageQuota(t *testing.T) {
	table := impl.NewNATPortBinding(impl.Config{
		PortCount:      8,
		MaxBindings:    5,
		IdleTicks:      4,
		MaxPlans:       2,
		MaxCheckpoints: 1,
		MaxScan:        16,
	})
	bindPort(t, table, "a", 2)
	bindPort(t, table, "a", 3)
	fifth := beginBind(t, table, "b", 5)
	sixth := beginBind(t, table, "b", 6)
	if _, err := table.BeginBind("b", 7); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginBind past the staging budget = %v, want ErrPlanLimit", err)
	}
	if got := table.FreePorts(); got != 4 {
		t.Fatalf("FreePorts() = %d, want 4 with two reservations held", got)
	}
	if _, err := table.CommitBind(fifth.ID, fifth.Generation); err != nil {
		t.Fatalf("CommitBind(%d, %d): %v", fifth.ID, fifth.Generation, err)
	}
	if err := table.AbortBind(sixth.ID); err != nil {
		t.Fatalf("AbortBind(%d): %v", sixth.ID, err)
	}
	bindPort(t, table, "c", 7)
	bindPort(t, table, "d", 8)
	if _, err := table.Bind("e", 1); !errors.Is(err, impl.ErrBindingLimit) {
		t.Fatalf("Bind past the binding budget = %v, want ErrBindingLimit", err)
	}
	if got := table.Bindings(); got != 5 {
		t.Fatalf("Bindings() = %d, want 5", got)
	}
	stats := table.Stats()
	if stats.Binds != 4 || stats.Commits != 1 || stats.Aborts != 1 || stats.Rejected != 2 || stats.Bindings != 5 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four bindings over one staged commit", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireSweepBudget(t *testing.T) {
	table := impl.NewNATPortBinding(impl.Config{
		PortCount:      8,
		MaxBindings:    8,
		IdleTicks:      3,
		MaxPlans:       2,
		MaxCheckpoints: 1,
		MaxScan:        16,
	})
	for port := uint16(1); port <= 6; port++ {
		bindPort(t, table, "inside", port)
	}
	if got := advanceTicks(t, table, 1); got != (impl.ExpireReport{Ticks: 1, Expired: 0, Bindings: 6, Free: 2, Scanned: 6, Revision: 7}) {
		t.Fatalf("Advance(1) = %+v, want six live bindings at revision 7", got)
	}
	report := advanceTicks(t, table, 2)
	if report.Ticks != 3 || report.Expired != 6 || report.Bindings != 0 || report.Scanned != 6 || report.Revision != 8 {
		t.Fatalf("Advance(2) = %+v, want every idle binding expired at revision 8", report)
	}
	if got := table.Bindings(); got != 0 {
		t.Fatalf("Bindings() = %d, want 0 after the sweep", got)
	}
	if _, ok := table.Binding(1); ok {
		t.Fatalf("Binding(1) after the sweep reports a binding, want none")
	}
	if _, err := table.Forward(1, 1, 10); !errors.Is(err, impl.ErrUnknownPort) {
		t.Fatalf("Forward after the sweep = %v, want ErrUnknownPort", err)
	}
	stats := table.Stats()
	if stats.Expired != 6 || stats.Advances != 2 || stats.Scanned != 6 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want six expired over two advances", stats)
	}
	if got := table.Ticks(); got != 3 {
		t.Fatalf("Ticks() = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsBindings(t *testing.T) {
	source := newTable(t)
	bindPort(t, source, "a", 5)
	allocatePort(t, source, "b", 1)
	forwardBytes(t, source, 5, 1, 512)
	advanceTicks(t, source, 1)
	releasePort(t, source, 1, 2)
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if checkpoint != (impl.CheckpointView{ID: 1, Bindings: 1, Reserved: 0, Ticks: 1, Generation: 2, Revision: 5}) {
		t.Fatalf("Checkpoint() = %+v, want the single live binding at revision 5", checkpoint)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewNATPortBinding(impl.Config{
		PortCount:      8,
		MaxBindings:    4,
		IdleTicks:      2,
		MaxPlans:       1,
		MaxCheckpoints: 1,
		MaxScan:        8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testPortConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testPortConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.Ticks(); got != 1 {
		t.Fatalf("Ticks() after restore = %d, want 1", got)
	}
	if got := fresh.Bindings(); got != 1 {
		t.Fatalf("Bindings() after restore = %d, want 1", got)
	}
	if got := fresh.FreePorts(); got != 15 {
		t.Fatalf("FreePorts() after restore = %d, want 15", got)
	}
	if view, ok := fresh.Binding(5); !ok || view != (impl.BindingView{Port: 5, Inside: "a", Generation: 1, TicksLeft: 3, Forwards: 1, Revision: 3}) {
		t.Fatalf("Binding(5) after restore = %+v/%v, want the forwarded binding", view, ok)
	}
	checkBitmap(t, fresh.PortBitmap(), 1, []uint16{5})
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the snapshot checkpoint", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Binds != 2 || stats.Forwards != 1 || stats.Releases != 1 || stats.Advances != 1 || stats.Bindings != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := bindPort(t, fresh, "c", 9); got.Generation != 3 || got.Bindings != 2 || got.Revision != 6 {
		t.Fatalf("Bind(c, 9) after restore = %+v, want the generation sequence continued at revision 6", got)
	}
	if got := forwardBytes(t, fresh, 5, 1, 64); got.Forwards != 2 || got.Revision != 7 {
		t.Fatalf("Forward after restore = %+v, want the restored binding used at revision 7", got)
	}
	for position, payload := range [][]byte{nil, []byte("not-a-port-table"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", position, len(payload), err)
		}
		if got := fresh.Bindings(); got != 2 {
			t.Fatalf("Bindings() after rejected payload %d = %d, want 2", position, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 7", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreDropsStagedBinds(t *testing.T) {
	source := newTable(t)
	bindPort(t, source, "a", 2)
	plan := beginBind(t, source, "b", 3)
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if checkpoint != (impl.CheckpointView{ID: 1, Bindings: 1, Reserved: 1, Ticks: 0, Generation: 1, Revision: 2}) {
		t.Fatalf("Checkpoint() = %+v, want the reservation recorded", checkpoint)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newTable(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.PendingBinds(); len(got) != 0 {
		t.Fatalf("PendingBinds() after restore = %+v, want the staged binding dropped", got)
	}
	if _, err := fresh.CommitBind(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitBind of a plan staged before the snapshot = %v, want ErrUnknownPlan", err)
	}
	if got := fresh.Summary(); got != (impl.Summary{Bindings: 1, Ticks: 0, Checkpoints: 1, Revision: 2}) {
		t.Fatalf("Summary() after restore = %+v, want the reservation gone", got)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the retained checkpoint", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if got := bindPort(t, fresh, "c", 3); got.Generation != 2 || got.Bindings != 2 || got.Revision != 3 {
		t.Fatalf("Bind(c, 3) after restore = %+v, want the port published at revision 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelBindsOnDistinctPorts(t *testing.T) {
	table := newTable(t)
	var wg sync.WaitGroup
	failures := make(chan error, 40)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			port := uint16(index + 1)
			receipt, err := table.Bind("inside", port)
			if err != nil {
				failures <- err
				return
			}
			for round := 0; round < 4; round++ {
				if _, err := table.Forward(port, receipt.Generation, 128); err != nil {
					failures <- err
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("binding on a distinct port: %v", err)
	}
	for port := uint16(1); port <= 8; port++ {
		view, ok := table.Binding(port)
		if !ok || view.Forwards != 4 || view.Inside != "inside" {
			t.Fatalf("Binding(%d) = %+v/%v, want four forwards", port, view, ok)
		}
	}
	if got := table.Bindings(); got != 8 {
		t.Fatalf("Bindings() = %d, want 8", got)
	}
	if got := table.FreePorts(); got != 8 {
		t.Fatalf("FreePorts() = %d, want 8", got)
	}
	if got := table.Generation(); got != 40 {
		t.Fatalf("Generation() = %d, want 40 after the parallel work", got)
	}
	checkBitmap(t, table.PortBitmap(), 1, []uint16{1, 2, 3, 4, 5, 6, 7, 8})
	stats := table.Stats()
	if stats.Binds != 8 || stats.Forwards != 32 || stats.Rejected != 0 || stats.Bindings != 8 {
		t.Fatalf("Stats() = %+v, want eight bindings over 32 forwards", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
