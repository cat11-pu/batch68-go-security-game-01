package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-state-delta-sync"
)

func testDeltaConfig() impl.Config {
	return impl.Config{
		MaxClients: 4,
		MaxChain:   4,
		MaxPending: 3,
		MaxScan:    32,
	}
}

func newDeltaLedger(t *testing.T) *impl.StateDeltaSync {
	t.Helper()
	return impl.NewStateDeltaSync(testDeltaConfig())
}

func openClient(t *testing.T, ledger *impl.StateDeltaSync, client string) impl.ClientView {
	t.Helper()
	view, err := ledger.OpenClient(client)
	if err != nil {
		t.Fatalf("OpenClient(%s): %v", client, err)
	}
	return view
}

func encodeDelta(t *testing.T, ledger *impl.StateDeltaSync, client string, target uint64) impl.DeltaReceipt {
	t.Helper()
	receipt, err := ledger.Encode(client, target)
	if err != nil {
		t.Fatalf("Encode(%s, %d): %v", client, target, err)
	}
	checkDeltaScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func beginEncode(t *testing.T, ledger *impl.StateDeltaSync, client string, target uint64) impl.SyncPlan {
	t.Helper()
	plan, err := ledger.BeginEncode(client, target)
	if err != nil {
		t.Fatalf("BeginEncode(%s, %d): %v", client, target, err)
	}
	checkDeltaScan(t, plan.Scanned, ledger.Config().MaxScan)
	return plan
}

func commitEncode(t *testing.T, ledger *impl.StateDeltaSync, id, generation uint64) impl.DeltaReceipt {
	t.Helper()
	receipt, err := ledger.CommitEncode(id, generation)
	if err != nil {
		t.Fatalf("CommitEncode(%d, %d): %v", id, generation, err)
	}
	checkDeltaScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func acknowledge(t *testing.T, ledger *impl.StateDeltaSync, client string, version, generation uint64) impl.AckReceipt {
	t.Helper()
	receipt, err := ledger.Ack(client, version, generation)
	if err != nil {
		t.Fatalf("Ack(%s, %d, %d): %v", client, version, generation, err)
	}
	checkDeltaScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkDeltaScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d links, want between 1 and %d", scanned, max)
	}
}

func wantLinks(t *testing.T, what string, got, want []impl.LinkView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewDeltaLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewStateDeltaSync(testDeltaConfig())
	if got := ledger.Config(); got != testDeltaConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDeltaConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ClientCount(); got != 0 {
		t.Fatalf("ClientCount() = %d, want 0", got)
	}
	if got := ledger.Clients(); len(got) != 0 {
		t.Fatalf("Clients() = %v, want none", got)
	}
	if view, ok := ledger.Client("c-1"); ok || view.Client != "" {
		t.Fatalf("Client(c-1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Baseline("c-1"); ok || view.Client != "" {
		t.Fatalf("Baseline(c-1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Chain("c-1"); len(got) != 0 {
		t.Fatalf("Chain(c-1) = %+v, want none", got)
	}
	if got := ledger.ChainLength("c-1"); got != 0 {
		t.Fatalf("ChainLength(c-1) = %d, want 0", got)
	}
	if got := ledger.Watermark("c-1"); got != 0 {
		t.Fatalf("Watermark(c-1) = %d, want 0", got)
	}
	if got := ledger.PendingEncodes(); len(got) != 0 {
		t.Fatalf("PendingEncodes() = %+v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastOpen(); got != (impl.ClientView{}) {
		t.Fatalf("LastOpen() = %+v, want zero", got)
	}
	if got := ledger.LastDelta(); got != (impl.DeltaReceipt{}) {
		t.Fatalf("LastDelta() = %+v, want zero", got)
	}
	if got := ledger.LastAck(); got != (impl.AckReceipt{}) {
		t.Fatalf("LastAck() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensDeltaBudget(t *testing.T) {
	ledger := newDeltaLedger(t)
	wide := impl.Config{
		MaxClients: 8,
		MaxChain:   6,
		MaxPending: 5,
		MaxScan:    40,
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
	view := openClient(t, ledger, "c-1")
	if view != (impl.ClientView{Client: "c-1", Baseline: 1, Generation: 1, Watermark: 1, Acked: 1, Revision: 1}) {
		t.Fatalf("OpenClient(c-1) = %+v, want a fresh baseline at revision 1", view)
	}
	receipt := encodeDelta(t, ledger, "c-1", 5)
	if receipt.Client != "c-1" || receipt.From != 1 || receipt.To != 5 || receipt.Bytes != 4 || receipt.Links != 1 || receipt.Watermark != 5 || receipt.Generation != 1 || receipt.Revision != 2 {
		t.Fatalf("Encode(c-1, 5) = %+v, want four bytes at revision 2", receipt)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Links: 1, Bytes: 4, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one link over four bytes", got)
	}
	stats := ledger.Stats()
	if stats.Opens != 1 || stats.Encodes != 1 || stats.Clients != 1 || stats.Links != 1 || stats.DeltaBytes != 4 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one opened client over one encode", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newDeltaLedger(t)
	openClient(t, ledger, "c-1")
	encodeDelta(t, ledger, "c-1", 5)
	zeroClients := testDeltaConfig()
	zeroClients.MaxClients = 0
	if err := ledger.Configure(zeroClients); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a client budget = %v, want ErrConfig", err)
	}
	zeroChain := testDeltaConfig()
	zeroChain.MaxChain = 0
	if err := ledger.Configure(zeroChain); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a chain budget = %v, want ErrConfig", err)
	}
	zeroPending := testDeltaConfig()
	zeroPending.MaxPending = 0
	if err := ledger.Configure(zeroPending); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a staging budget = %v, want ErrConfig", err)
	}
	negativeScan := testDeltaConfig()
	negativeScan.MaxScan = -1
	if err := ledger.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testDeltaConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testDeltaConfig())
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 2", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Links: 1, Bytes: 4, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the held link unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEncodeBuildsDiffChain(t *testing.T) {
	ledger := newDeltaLedger(t)
	openClient(t, ledger, "c-1")
	first := encodeDelta(t, ledger, "c-1", 5)
	if first.Client != "c-1" || first.From != 1 || first.To != 5 || first.Bytes != 4 || first.Links != 1 || first.Watermark != 5 || first.Generation != 1 || first.Revision != 2 {
		t.Fatalf("Encode(c-1, 5) = %+v, want the first link at revision 2", first)
	}
	second := encodeDelta(t, ledger, "c-1", 10)
	if second.Client != "c-1" || second.From != 5 || second.To != 10 || second.Bytes != 5 || second.Links != 2 || second.Watermark != 10 || second.Generation != 1 || second.Revision != 3 {
		t.Fatalf("Encode(c-1, 10) = %+v, want the second link at revision 3", second)
	}
	wantLinks(t, "Chain(c-1)", ledger.Chain("c-1"), []impl.LinkView{{From: 1, To: 5, Bytes: 4}, {From: 5, To: 10, Bytes: 5}})
	if got := ledger.ChainLength("c-1"); got != 2 {
		t.Fatalf("ChainLength(c-1) = %d, want 2", got)
	}
	if got := ledger.Watermark("c-1"); got != 10 {
		t.Fatalf("Watermark(c-1) = %d, want 10", got)
	}
	if view, ok := ledger.Client("c-1"); !ok || view != (impl.ClientView{
		Client: "c-1", Baseline: 1, Generation: 1, Watermark: 10, Links: 2, EncodedBytes: 9, Acked: 1, Revision: 3,
	}) {
		t.Fatalf("Client(c-1) = %+v/%v, want two links over nine bytes", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Links: 2, Bytes: 9, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two links over nine bytes", got)
	}
	stats := ledger.Stats()
	if stats.Encodes != 2 || stats.DeltaBytes != 9 || stats.Links != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two encodes over nine bytes", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAckAdvancesBaseline(t *testing.T) {
	ledger := newDeltaLedger(t)
	openClient(t, ledger, "c-1")
	encodeDelta(t, ledger, "c-1", 10)
	receipt := acknowledge(t, ledger, "c-1", 5, 1)
	if receipt.Client != "c-1" || receipt.From != 1 || receipt.To != 5 || receipt.Generation != 2 || receipt.Links != 1 || receipt.Watermark != 10 || receipt.Revision != 3 {
		t.Fatalf("Ack(c-1, 5, 1) = %+v, want the baseline at 5 under generation 2", receipt)
	}
	if view, ok := ledger.Baseline("c-1"); !ok || view != (impl.BaselineView{Client: "c-1", Version: 5, Generation: 2, Acked: 5, Revision: 3}) {
		t.Fatalf("Baseline(c-1) = %+v/%v, want version 5 under generation 2", view, ok)
	}
	if view, ok := ledger.Client("c-1"); !ok || view.Baseline != 5 || view.Generation != 2 || view.Watermark != 10 || view.Links != 1 || view.Acked != 5 || view.Revision != 3 {
		t.Fatalf("Client(c-1) after the acknowledgement = %+v/%v, want the advanced baseline", view, ok)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if got := ledger.Stats().Acks; got != 1 {
		t.Fatalf("Stats().Acks = %d, want 1", got)
	}
}

func TestStagedEncodeCommits(t *testing.T) {
	ledger := newDeltaLedger(t)
	openClient(t, ledger, "c-1")
	plan := beginEncode(t, ledger, "c-1", 6)
	if plan.ID != 1 || plan.Client != "c-1" || plan.From != 1 || plan.To != 6 || plan.Bytes != 5 || plan.Generation != 1 {
		t.Fatalf("BeginEncode(c-1, 6) = %+v, want a five-byte plan at generation 1", plan)
	}
	if got := ledger.PendingEncodes(); !slices.Equal(got, []impl.SyncPlan{plan}) {
		t.Fatalf("PendingEncodes() = %+v, want the staged plan", got)
	}
	if got := ledger.Watermark("c-1"); got != 1 {
		t.Fatalf("Watermark(c-1) after staging = %d, want 1", got)
	}
	receipt := commitEncode(t, ledger, plan.ID, plan.Generation)
	if receipt.Client != "c-1" || receipt.From != 1 || receipt.To != 6 || receipt.Bytes != 5 || receipt.Links != 1 || receipt.Watermark != 6 || receipt.Generation != 1 || receipt.Revision != 2 {
		t.Fatalf("CommitEncode(1, 1) = %+v, want the link published at revision 2", receipt)
	}
	second := beginEncode(t, ledger, "c-1", 9)
	if err := ledger.AbortEncode(second.ID); err != nil {
		t.Fatalf("AbortEncode(%d): %v", second.ID, err)
	}
	if got := ledger.PendingEncodes(); len(got) != 0 {
		t.Fatalf("PendingEncodes() after the abort = %+v, want none", got)
	}
	if _, err := ledger.CommitEncode(second.ID, second.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitEncode after the abort = %v, want ErrUnknownPlan", err)
	}
	if got := ledger.Watermark("c-1"); got != 6 {
		t.Fatalf("Watermark(c-1) = %d, want the aborted target to leave it at 6", got)
	}
	stats := ledger.Stats()
	if stats.Opens != 1 || stats.Encodes != 1 || stats.Aborts != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted plan", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClientsKeepIndependentChains(t *testing.T) {
	ledger := newDeltaLedger(t)
	openClient(t, ledger, "c-1")
	openClient(t, ledger, "c-2")
	encodeDelta(t, ledger, "c-1", 5)
	encodeDelta(t, ledger, "c-2", 8)
	if view, ok := ledger.Client("c-1"); !ok || view.Watermark != 5 || view.Links != 1 || view.EncodedBytes != 4 || view.Revision != 3 {
		t.Fatalf("Client(c-1) = %+v/%v, want its own link", view, ok)
	}
	if view, ok := ledger.Client("c-2"); !ok || view.Watermark != 8 || view.Links != 1 || view.EncodedBytes != 7 || view.Revision != 4 {
		t.Fatalf("Client(c-2) = %+v/%v, want its own link", view, ok)
	}
	wantLinks(t, "Chain(c-1)", ledger.Chain("c-1"), []impl.LinkView{{From: 1, To: 5, Bytes: 4}})
	wantLinks(t, "Chain(c-2)", ledger.Chain("c-2"), []impl.LinkView{{From: 1, To: 8, Bytes: 7}})
	if got := ledger.Clients(); !slices.Equal(got, []string{"c-1", "c-2"}) {
		t.Fatalf("Clients() = %v, want both clients", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 2, Links: 2, Bytes: 11, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two independent links", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedClientsAndEncodes(t *testing.T) {
	ledger := newDeltaLedger(t)
	if _, err := ledger.OpenClient(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenClient with an empty identifier = %v, want ErrArgument", err)
	}
	openClient(t, ledger, "c-1")
	if _, err := ledger.OpenClient("c-1"); !errors.Is(err, impl.ErrDuplicateClient) {
		t.Fatalf("repeated OpenClient = %v, want ErrDuplicateClient", err)
	}
	if _, err := ledger.Encode("ghost", 5); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("Encode for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := ledger.Encode("c-1", 1); !errors.Is(err, impl.ErrChainOrder) {
		t.Fatalf("Encode at the baseline = %v, want ErrChainOrder", err)
	}
	if _, err := ledger.Ack("ghost", 2, 1); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("Ack for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := ledger.Ack("c-1", 1, 1); !errors.Is(err, impl.ErrAckOrder) {
		t.Fatalf("Ack of the baseline = %v, want ErrAckOrder", err)
	}
	if _, err := ledger.Ack("c-1", 5, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Ack under a future generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := ledger.BeginEncode("ghost", 5); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("BeginEncode for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := ledger.CommitEncode(99, 1); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitEncode for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if err := ledger.AbortEncode(99); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortEncode for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want the opened client unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 10 {
		t.Fatalf("Stats().Rejected = %d, want 10", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectAcksInWrongOrder(t *testing.T) {
	ledger := newDeltaLedger(t)
	openClient(t, ledger, "c-1")
	encodeDelta(t, ledger, "c-1", 10)
	if _, err := ledger.Ack("c-1", 1, 1); !errors.Is(err, impl.ErrAckOrder) {
		t.Fatalf("Ack of the baseline = %v, want ErrAckOrder", err)
	}
	if _, err := ledger.Ack("c-1", 5, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Ack under a future generation = %v, want ErrStaleGeneration", err)
	}
	acknowledge(t, ledger, "c-1", 5, 1)
	if _, err := ledger.Ack("c-1", 5, 2); !errors.Is(err, impl.ErrAckOrder) {
		t.Fatalf("Ack at the current baseline = %v, want ErrAckOrder", err)
	}
	if _, err := ledger.Ack("c-1", 4, 2); !errors.Is(err, impl.ErrAckOrder) {
		t.Fatalf("Ack behind the baseline = %v, want ErrAckOrder", err)
	}
	if view, ok := ledger.Baseline("c-1"); !ok || view.Version != 5 || view.Generation != 2 {
		t.Fatalf("Baseline(c-1) = %+v/%v, want the accepted switch only", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
}

func TestClientAndChainQuota(t *testing.T) {
	cfg := impl.Config{
		MaxClients: 2,
		MaxChain:   2,
		MaxPending: 3,
		MaxScan:    16,
	}
	ledger := impl.NewStateDeltaSync(cfg)
	openClient(t, ledger, "c-1")
	openClient(t, ledger, "c-2")
	if _, err := ledger.OpenClient("c-3"); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("OpenClient past the client cap = %v, want ErrClientLimit", err)
	}
	encodeDelta(t, ledger, "c-1", 2)
	encodeDelta(t, ledger, "c-1", 3)
	if _, err := ledger.Encode("c-1", 4); !errors.Is(err, impl.ErrChainLimit) {
		t.Fatalf("Encode past the chain cap = %v, want ErrChainLimit", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 2, Links: 2, Bytes: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two clients over two links", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPendingAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxClients: 2,
		MaxChain:   4,
		MaxPending: 2,
		MaxScan:    8,
	}
	ledger := impl.NewStateDeltaSync(cfg)
	openClient(t, ledger, "c-1")
	first := beginEncode(t, ledger, "c-1", 2)
	second := beginEncode(t, ledger, "c-1", 3)
	if _, err := ledger.BeginEncode("c-1", 4); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginEncode past the staging cap = %v, want ErrPlanLimit", err)
	}
	if first.Scanned < 1 || first.Scanned > cfg.MaxScan {
		t.Fatalf("BeginEncode scanned %d links, want within %d", first.Scanned, cfg.MaxScan)
	}
	receipt := commitEncode(t, ledger, first.ID, first.Generation)
	if receipt.From != 1 || receipt.To != 2 || receipt.Bytes != 1 || receipt.Links != 1 || receipt.Revision != 2 {
		t.Fatalf("CommitEncode(first) = %+v, want the one-byte link at revision 2", receipt)
	}
	if err := ledger.AbortEncode(second.ID); err != nil {
		t.Fatalf("AbortEncode(second): %v", err)
	}
	third := beginEncode(t, ledger, "c-1", 5)
	last := commitEncode(t, ledger, third.ID, third.Generation)
	if last.From != 2 || last.To != 5 || last.Bytes != 3 || last.Links != 2 || last.Revision != 3 {
		t.Fatalf("CommitEncode(third) = %+v, want the second link at revision 3", last)
	}
	if _, err := ledger.BeginEncode("c-1", 4); !errors.Is(err, impl.ErrChainOrder) {
		t.Fatalf("BeginEncode behind the watermark = %v, want ErrChainOrder", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Links: 2, Bytes: 4, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two links over four bytes", got)
	}
	stats := ledger.Stats()
	if stats.Encodes != 2 || stats.Aborts != 1 || stats.Rejected != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two encodes and one abort", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsDeltaLedger(t *testing.T) {
	source := newDeltaLedger(t)
	openClient(t, source, "c-1")
	openClient(t, source, "c-2")
	encodeDelta(t, source, "c-1", 5)
	encodeDelta(t, source, "c-1", 9)
	encodeDelta(t, source, "c-2", 4)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewStateDeltaSync(impl.Config{
		MaxClients: 8,
		MaxChain:   6,
		MaxPending: 5,
		MaxScan:    40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDeltaConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if view, ok := fresh.Client("c-1"); !ok || view != (impl.ClientView{
		Client: "c-1", Baseline: 1, Generation: 1, Watermark: 9, Links: 2, EncodedBytes: 8, Acked: 1, Revision: 4,
	}) {
		t.Fatalf("Client(c-1) after restore = %+v/%v, want two links over eight bytes", view, ok)
	}
	if view, ok := fresh.Client("c-2"); !ok || view.Watermark != 4 || view.Links != 1 || view.EncodedBytes != 3 || view.Revision != 5 {
		t.Fatalf("Client(c-2) after restore = %+v/%v, want its own link", view, ok)
	}
	wantLinks(t, "Chain(c-1) after restore", fresh.Chain("c-1"), []impl.LinkView{{From: 1, To: 5, Bytes: 4}, {From: 5, To: 9, Bytes: 4}})
	if got := fresh.Summary(); got != (impl.Summary{Clients: 2, Links: 3, Bytes: 11, Revision: 5}) {
		t.Fatalf("Summary() after restore = %+v, want two clients over three links", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	next := encodeDelta(t, fresh, "c-2", 7)
	if next.From != 4 || next.To != 7 || next.Bytes != 3 || next.Links != 2 || next.Revision != 6 {
		t.Fatalf("Encode(c-2, 7) after restore = %+v, want the chain extended at revision 6", next)
	}
	if got := fresh.Summary(); got != (impl.Summary{Clients: 2, Links: 4, Bytes: 14, Revision: 6}) {
		t.Fatalf("Summary() after the restored encode = %+v, want four links", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newDeltaLedger(t)
	openClient(t, source, "m1")
	encodeDelta(t, source, "m1", 3)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newDeltaLedger(t)
	openClient(t, fresh, "x")
	encodeDelta(t, fresh, "x", 3)
	for i, payload := range [][]byte{nil, []byte("not-a-delta-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.Summary(); got != (impl.Summary{Clients: 1, Links: 1, Bytes: 2, Revision: 2}) {
			t.Fatalf("Summary() after rejected payload %d = %+v, want the held link unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelClientsOnDistinctChains(t *testing.T) {
	ledger := newDeltaLedger(t)
	clients := []string{"c0", "c1", "c2", "c3"}
	var wg sync.WaitGroup
	failures := make(chan error, len(clients))
	for _, client := range clients {
		wg.Add(1)
		go func(client string) {
			defer wg.Done()
			if _, err := ledger.OpenClient(client); err != nil {
				failures <- err
				return
			}
			if _, err := ledger.Encode(client, 5); err != nil {
				failures <- err
			}
		}(client)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("delta client: %v", err)
	}
	for _, client := range clients {
		view, ok := ledger.Client(client)
		if !ok || view.Watermark != 5 || view.Links != 1 || view.EncodedBytes != 4 || view.Baseline != 1 {
			t.Fatalf("Client(%s) = %+v/%v, want its own link", client, view, ok)
		}
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 4, Links: 4, Bytes: 16, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want four independent links", got)
	}
	stats := ledger.Stats()
	if stats.Opens != 4 || stats.Encodes != 4 || stats.Rejected != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four clients over four encodes", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectStagedEncodeInWrongState(t *testing.T) {
	ledger := newDeltaLedger(t)
	openClient(t, ledger, "c-1")
	plan := beginEncode(t, ledger, "c-1", 5)
	if _, err := ledger.CommitEncode(plan.ID, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitEncode under a wrong generation = %v, want ErrStaleGeneration", err)
	}
	commitEncode(t, ledger, plan.ID, plan.Generation)
	if _, err := ledger.CommitEncode(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("repeated CommitEncode = %v, want ErrUnknownPlan", err)
	}
	if err := ledger.AbortEncode(plan.ID); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortEncode after the commit = %v, want ErrUnknownPlan", err)
	}
	if _, err := ledger.BeginEncode("c-1", 3); !errors.Is(err, impl.ErrChainOrder) {
		t.Fatalf("BeginEncode behind the watermark = %v, want ErrChainOrder", err)
	}
	if _, err := ledger.BeginEncode("ghost", 8); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("BeginEncode for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := ledger.CommitEncode(99, 1); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitEncode for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if err := ledger.AbortEncode(99); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortEncode for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Links: 1, Bytes: 4, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the committed link unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
