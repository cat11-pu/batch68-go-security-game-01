package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-sys-08"
)

func newGate(maxSockets, maxRequests, maxBatches int) *impl.NetlinkCredentialGate {
	return impl.NewNetlinkCredentialGate(impl.GateConfig{
		MaxSockets:     maxSockets,
		MaxRequests:    maxRequests,
		MaxDumpBatches: maxBatches,
	})
}

func mustBind(t *testing.T, g *impl.NetlinkCredentialGate, portID uint32, namespace string) impl.SocketID {
	t.Helper()
	socket, err := g.BindSocket(portID, namespace)
	if err != nil {
		t.Fatalf("BindSocket(%d, %q) failed: %v", portID, namespace, err)
	}
	return socket
}

func mustRegister(t *testing.T, g *impl.NetlinkCredentialGate, socket impl.SocketID, pid int, caps impl.Capability) {
	t.Helper()
	sender := impl.Sender{
		Cred: impl.Credential{PID: pid, UID: 1000, GID: 1000, Namespace: "pid-ns"},
		Caps: caps,
	}
	if err := g.RegisterSender(socket, sender); err != nil {
		t.Fatalf("RegisterSender(%d) failed: %v", socket, err)
	}
}

func mustSubmit(t *testing.T, g *impl.NetlinkCredentialGate, socket impl.SocketID, sequence uint32, kind string) impl.RequestID {
	t.Helper()
	id, err := g.SubmitRequest(socket, sequence, kind, []byte("payload"), nil)
	if err != nil {
		t.Fatalf("SubmitRequest(%d, %d, %q) failed: %v", socket, sequence, kind, err)
	}
	return id
}

func TestBindSocketValidatesPortAndNamespace(t *testing.T) {
	g := newGate(4, 16, 8)
	if _, err := g.BindSocket(0, "pid-ns"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.BindSocket(7, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty namespace error = %v, want ErrInvalidRequest", err)
	}
	first := mustBind(t, g, 7, "pid-ns")
	if _, err := g.BindSocket(7, "pid-ns"); !errors.Is(err, impl.ErrPortInUse) {
		t.Fatalf("duplicate port error = %v, want ErrPortInUse", err)
	}
	second := mustBind(t, g, 8, "pid-ns")
	if second <= first {
		t.Fatalf("socket identifiers did not increase: %d then %d", first, second)
	}
}

func TestBindSocketEnforcesSocketBudget(t *testing.T) {
	g := newGate(1, 16, 8)
	mustBind(t, g, 7, "pid-ns")
	if _, err := g.BindSocket(8, "pid-ns"); !errors.Is(err, impl.ErrSocketBudget) {
		t.Fatalf("socket over budget error = %v, want ErrSocketBudget", err)
	}
}

func TestRegisterSenderValidatesCredentialAndSocket(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	if err := g.RegisterSender(999, impl.Sender{Cred: impl.Credential{PID: 42, Namespace: "pid-ns"}}); !errors.Is(err, impl.ErrSocketNotFound) {
		t.Fatalf("register on unknown socket error = %v, want ErrSocketNotFound", err)
	}
	if err := g.RegisterSender(socket, impl.Sender{Cred: impl.Credential{PID: 0, Namespace: "pid-ns"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero pid error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterSender(socket, impl.Sender{Cred: impl.Credential{PID: 42, Namespace: "other-ns"}}); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("namespace mismatch error = %v, want ErrSourceUnknown", err)
	}
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin|impl.CapNetRaw)
}

func TestSubmitRequestRecordsKernelCredential(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin|impl.CapNetRaw)
	req := mustSubmit(t, g, socket, 1, "get-route")
	info, err := g.LookupRequest(req)
	if err != nil {
		t.Fatalf("LookupRequest failed: %v", err)
	}
	if info.PortID != 7 || info.Sequence != 1 || info.Kind != "get-route" {
		t.Fatalf("request ledger = %+v, want port 7 sequence 1 kind get-route", info)
	}
	if info.Sender.PID != 4242 || info.Sender.UID != 1000 || info.Caps != impl.CapNetAdmin|impl.CapNetRaw {
		t.Fatalf("sender record = %+v caps %v, want kernel credential of pid 4242", info.Sender, info.Caps)
	}
	if info.Generation != 1 || info.Authorized {
		t.Fatalf("request generation/authorization = %d/%v, want generation 1 unauthorized", info.Generation, info.Authorized)
	}
	if stats := g.Stats(); stats.Requests != 1 {
		t.Fatalf("request count = %d, want 1", stats.Requests)
	}
}

func TestSubmitRequestRejectsBadPayloadAndClosedSocket(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin)
	if _, err := g.SubmitRequest(socket, 1, "", []byte("payload"), nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty kind error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.SubmitRequest(socket, 1, "get", nil, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty payload error = %v, want ErrInvalidRequest", err)
	}
	if err := g.CloseSocket(socket); err != nil {
		t.Fatalf("CloseSocket failed: %v", err)
	}
	if _, err := g.SubmitRequest(socket, 1, "get", []byte("payload"), nil); !errors.Is(err, impl.ErrSocketClosed) {
		t.Fatalf("submit on closed socket error = %v, want ErrSocketClosed", err)
	}
}

func TestSubmitRequestRejectsReplayedSequence(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin)
	mustSubmit(t, g, socket, 1, "get")
	if _, err := g.SubmitRequest(socket, 1, "get", []byte("payload"), nil); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("replayed sequence error = %v, want ErrSequenceReplay", err)
	}
	mustSubmit(t, g, socket, 2, "get")
	stats := g.Stats()
	if stats.Requests != 2 || stats.Replays != 1 {
		t.Fatalf("stats after replay = %+v, want two requests and one replay", stats)
	}
}

func TestSequenceGapInvalidatesDumps(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin)
	mustSubmit(t, g, socket, 1, "get")
	dump, err := g.CreateDump(socket, []string{"a", "b"})
	if err != nil {
		t.Fatalf("CreateDump failed: %v", err)
	}
	if _, err := g.SubmitRequest(socket, 3, "get", []byte("payload"), nil); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("sequence gap error = %v, want ErrSequenceGap", err)
	}
	if _, err := g.NextBatch(dump, 1, false); !errors.Is(err, impl.ErrDumpInvalid) {
		t.Fatalf("dump after gap error = %v, want ErrDumpInvalid", err)
	}
	mustSubmit(t, g, socket, 2, "get")
	if stats := g.Stats(); stats.Gaps != 1 {
		t.Fatalf("gap count = %d, want 1", stats.Gaps)
	}
}

func TestAuthorizeChecksCapability(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin)
	first := mustSubmit(t, g, socket, 1, "get")
	if err := g.Authorize(first, impl.CapNetAdmin); err != nil {
		t.Fatalf("authorize with held capability failed: %v", err)
	}
	if info, err := g.LookupRequest(first); err != nil || !info.Authorized {
		t.Fatalf("request after authorize = %+v/%v, want authorized", info, err)
	}
	if err := g.Authorize(first, impl.CapNetAdmin); err != nil {
		t.Fatalf("repeated authorize failed: %v", err)
	}
	if stats := g.Stats(); stats.Authorized != 1 {
		t.Fatalf("authorized count = %d, want 1", stats.Authorized)
	}
	if err := g.Authorize(999, impl.CapNetAdmin); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("authorize unknown request error = %v, want ErrRequestNotFound", err)
	}
	second := mustSubmit(t, g, socket, 2, "set")
	if err := g.Authorize(second, impl.CapSysAdmin); !errors.Is(err, impl.ErrCapabilityDenied) {
		t.Fatalf("missing capability error = %v, want ErrCapabilityDenied", err)
	}
}

func TestCloseSocketRejectsFurtherUse(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin)
	req := mustSubmit(t, g, socket, 1, "get")
	if err := g.CloseSocket(socket); err != nil {
		t.Fatalf("CloseSocket failed: %v", err)
	}
	if err := g.CloseSocket(socket); !errors.Is(err, impl.ErrSocketClosed) {
		t.Fatalf("second close error = %v, want ErrSocketClosed", err)
	}
	if err := g.Authorize(req, impl.CapNetAdmin); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("authorize after close error = %v, want ErrSourceUnknown", err)
	}
	if stats := g.Stats(); stats.ClosedSockets != 1 {
		t.Fatalf("closed socket count = %d, want 1", stats.ClosedSockets)
	}
}

func TestCreateDumpValidatesEntries(t *testing.T) {
	g := newGate(4, 16, 4)
	socket := mustBind(t, g, 7, "pid-ns")
	if _, err := g.CreateDump(socket, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty dump error = %v, want ErrInvalidRequest", err)
	}
	tooMany := []string{"a", "b", "c", "d", "e"}
	if _, err := g.CreateDump(socket, tooMany); !errors.Is(err, impl.ErrBatchBudget) {
		t.Fatalf("over-budget dump error = %v, want ErrBatchBudget", err)
	}
	dump, err := g.CreateDump(socket, []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("CreateDump failed: %v", err)
	}
	info, err := g.LookupDump(dump)
	if err != nil {
		t.Fatalf("LookupDump failed: %v", err)
	}
	if info.Generation != 1 || info.Batches != 3 || info.NextBatch != 1 || info.Done {
		t.Fatalf("new dump = %+v, want generation 1 with three batches", info)
	}
}

func TestNextBatchReturnsOrderedBatches(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	dump, err := g.CreateDump(socket, []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("CreateDump failed: %v", err)
	}
	first, err := g.NextBatch(dump, 1, false)
	if err != nil {
		t.Fatalf("first batch failed: %v", err)
	}
	if first.Entry != "a" || first.End {
		t.Fatalf("first batch = %+v, want entry a without end", first)
	}
	second, err := g.NextBatch(dump, 2, false)
	if err != nil {
		t.Fatalf("second batch failed: %v", err)
	}
	if second.Entry != "b" || second.End {
		t.Fatalf("second batch = %+v, want entry b without end", second)
	}
	third, err := g.NextBatch(dump, 3, true)
	if err != nil {
		t.Fatalf("final batch failed: %v", err)
	}
	if third.Entry != "c" || !third.End {
		t.Fatalf("final batch = %+v, want entry c with end", third)
	}
	info, err := g.LookupDump(dump)
	if err != nil {
		t.Fatalf("LookupDump failed: %v", err)
	}
	if !info.Done || info.NextBatch != 4 {
		t.Fatalf("finished dump = %+v, want done at next batch 4", info)
	}
	if stats := g.Stats(); stats.Batches != 3 {
		t.Fatalf("batch count = %d, want 3", stats.Batches)
	}
}

func TestNextBatchRejectsOutOfOrderRequests(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	dump, err := g.CreateDump(socket, []string{"a", "b"})
	if err != nil {
		t.Fatalf("CreateDump failed: %v", err)
	}
	if _, err := g.NextBatch(dump, 2, false); !errors.Is(err, impl.ErrBatchOrder) {
		t.Fatalf("out of order batch error = %v, want ErrBatchOrder", err)
	}
	if _, err := g.NextBatch(dump, 1, false); err != nil {
		t.Fatalf("first batch after rejected attempt failed: %v", err)
	}
	if _, err := g.NextBatch(dump, 1, false); !errors.Is(err, impl.ErrBatchOrder) {
		t.Fatalf("duplicate batch error = %v, want ErrBatchOrder", err)
	}
	if stats := g.Stats(); stats.Batches != 1 {
		t.Fatalf("batch count after rejections = %d, want 1", stats.Batches)
	}
}

func TestNextBatchRejectsEarlyEndAndFinishedDump(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	dump, err := g.CreateDump(socket, []string{"a", "b"})
	if err != nil {
		t.Fatalf("CreateDump failed: %v", err)
	}
	if _, err := g.NextBatch(dump, 1, true); !errors.Is(err, impl.ErrProtocol) {
		t.Fatalf("early end marker error = %v, want ErrProtocol", err)
	}
	if _, err := g.NextBatch(dump, 1, false); err != nil {
		t.Fatalf("first batch after early end failed: %v", err)
	}
	if _, err := g.NextBatch(dump, 2, true); err != nil {
		t.Fatalf("final batch failed: %v", err)
	}
	if _, err := g.NextBatch(dump, 3, false); !errors.Is(err, impl.ErrDumpDone) {
		t.Fatalf("batch after done error = %v, want ErrDumpDone", err)
	}
	if _, err := g.NextBatch(999, 1, false); !errors.Is(err, impl.ErrDumpNotFound) {
		t.Fatalf("unknown dump error = %v, want ErrDumpNotFound", err)
	}
}

func TestStatsCountsSocketsRequestsAndDumps(t *testing.T) {
	g := newGate(4, 16, 8)
	first := mustBind(t, g, 7, "pid-ns")
	second := mustBind(t, g, 8, "pid-ns")
	mustRegister(t, g, first, 4242, impl.CapNetAdmin)
	mustRegister(t, g, second, 5151, impl.CapNetAdmin)
	req := mustSubmit(t, g, first, 1, "get")
	if err := g.Authorize(req, impl.CapNetAdmin); err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
	mustSubmit(t, g, second, 1, "get")
	if _, err := g.CreateDump(second, []string{"a", "b"}); err != nil {
		t.Fatalf("CreateDump failed: %v", err)
	}
	if err := g.CloseSocket(first); err != nil {
		t.Fatalf("CloseSocket failed: %v", err)
	}
	stats := g.Stats()
	if stats.Sockets != 2 || stats.ClosedSockets != 1 {
		t.Fatalf("socket counters = %+v, want two sockets and one closed", stats)
	}
	if stats.Requests != 2 || stats.Authorized != 1 {
		t.Fatalf("request counters = %+v, want two requests and one authorized", stats)
	}
	if stats.Dumps != 1 || stats.Batches != 0 {
		t.Fatalf("dump counters = %+v, want one dump without batches", stats)
	}
}

func TestSnapshotRestoreResumesDump(t *testing.T) {
	g := newGate(4, 16, 8)
	socket := mustBind(t, g, 7, "pid-ns")
	mustRegister(t, g, socket, 4242, impl.CapNetAdmin)
	req := mustSubmit(t, g, socket, 1, "get")
	dump, err := g.CreateDump(socket, []string{"a", "b"})
	if err != nil {
		t.Fatalf("CreateDump failed: %v", err)
	}
	if _, err := g.NextBatch(dump, 1, false); err != nil {
		t.Fatalf("first batch failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate(4, 16, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	info, err := restored.LookupRequest(req)
	if err != nil {
		t.Fatalf("LookupRequest after restore failed: %v", err)
	}
	if info.Sender.PID != 4242 || info.PortID != 7 || info.Sequence != 1 {
		t.Fatalf("restored request = %+v, want kernel sender of port 7", info)
	}
	last, err := restored.NextBatch(dump, 2, true)
	if err != nil {
		t.Fatalf("resumed batch failed: %v", err)
	}
	if last.Entry != "b" || !last.End {
		t.Fatalf("resumed batch = %+v, want entry b with end", last)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("stats changed after rejected restore: %+v", restored.Stats())
	}
}
