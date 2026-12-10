package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-h2-flow-window-restore"
)

func testFlowConfig() impl.Config {
	return impl.Config{
		InitialWindow:  16384,
		StreamWindow:   16384,
		MaxStreams:     6,
		MaxSends:       4,
		MaxCheckpoints: 2,
		MaxScan:        32,
	}
}

func newConnection(t *testing.T) *impl.H2FlowWindow {
	t.Helper()
	return impl.NewH2FlowWindow(testFlowConfig())
}

func openStream(t *testing.T, conn *impl.H2FlowWindow, want uint32) impl.StreamView {
	t.Helper()
	stream, err := conn.OpenStream()
	if err != nil {
		t.Fatalf("OpenStream(): %v", err)
	}
	if stream.ID != want {
		t.Fatalf("OpenStream() returned stream %d, want %d", stream.ID, want)
	}
	return stream
}

func beginSend(t *testing.T, conn *impl.H2FlowWindow, stream uint32, bytes int) impl.SendPlan {
	t.Helper()
	plan, err := conn.BeginSend(stream, bytes)
	if err != nil {
		t.Fatalf("BeginSend(%d, %d): %v", stream, bytes, err)
	}
	return plan
}

func commitSend(t *testing.T, conn *impl.H2FlowWindow, plan impl.SendPlan) impl.SendReceipt {
	t.Helper()
	receipt, err := conn.CommitSend(plan.ID, plan.Generation)
	if err != nil {
		t.Fatalf("CommitSend(%d, %d): %v", plan.ID, plan.Generation, err)
	}
	checkScanned(t, receipt.Scanned, conn.Config().MaxScan)
	if got := conn.LastSend(); got != receipt {
		t.Fatalf("LastSend() = %+v, want the receipt just returned %+v", got, receipt)
	}
	return receipt
}

func releaseBytes(t *testing.T, conn *impl.H2FlowWindow, stream uint32, bytes int) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := conn.Release(stream, bytes)
	if err != nil {
		t.Fatalf("Release(%d, %d): %v", stream, bytes, err)
	}
	return receipt
}

func closeStream(t *testing.T, conn *impl.H2FlowWindow, stream uint32) impl.StreamReceipt {
	t.Helper()
	receipt, err := conn.CloseStream(stream)
	if err != nil {
		t.Fatalf("CloseStream(%d): %v", stream, err)
	}
	checkScanned(t, receipt.Scanned, conn.Config().MaxScan)
	if got := conn.LastClose(); got != receipt {
		t.Fatalf("LastClose() = %+v, want the receipt just returned %+v", got, receipt)
	}
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d streams, want between 1 and %d", scanned, max)
	}
}

func checkConserved(t *testing.T, conn *impl.H2FlowWindow) {
	t.Helper()
	view := conn.Window()
	if view.SendWindow+view.Reserved+view.InFlight != view.Initial {
		t.Fatalf("window %+v does not conserve the initial window", view)
	}
	streams := conn.Streams()
	if view.Streams != len(streams) {
		t.Fatalf("window reports %d streams while the stream table holds %d", view.Streams, len(streams))
	}
	inFlight := 0
	for _, stream := range streams {
		inFlight += stream.InFlight
		if stream.InFlight < 0 || stream.SendWindow < 0 {
			t.Fatalf("stream %+v holds a negative window", stream)
		}
	}
	if inFlight != view.InFlight {
		t.Fatalf("streams hold %d in-flight bytes while the connection reports %d", inFlight, view.InFlight)
	}
}

func TestNewConnectionReportsFullWindow(t *testing.T) {
	conn := impl.NewH2FlowWindow(testFlowConfig())
	if got := conn.Config(); got != testFlowConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testFlowConfig())
	}
	if got := conn.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := conn.StreamCount(); got != 0 {
		t.Fatalf("StreamCount() = %d, want 0", got)
	}
	if got := conn.Streams(); len(got) != 0 {
		t.Fatalf("Streams() = %+v, want none", got)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 16384}) {
		t.Fatalf("Window() = %+v, want the full initial window", got)
	}
	if got := conn.PendingSends(); len(got) != 0 {
		t.Fatalf("PendingSends() = %+v, want none", got)
	}
	if got := conn.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints() = %+v, want none", got)
	}
	if got := conn.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := conn.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := conn.LastSend(); got != (impl.SendReceipt{}) {
		t.Fatalf("LastSend() = %+v, want zero", got)
	}
	if got := conn.LastClose(); got != (impl.StreamReceipt{}) {
		t.Fatalf("LastClose() = %+v, want zero", got)
	}
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate() on an idle connection: %v", err)
	}
}

func TestConfigureWidensWindowBudget(t *testing.T) {
	conn := newConnection(t)
	wide := impl.Config{
		InitialWindow:  65535,
		StreamWindow:   32768,
		MaxStreams:     10,
		MaxSends:       8,
		MaxCheckpoints: 4,
		MaxScan:        64,
	}
	if err := conn.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := conn.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := conn.Generation(); got != 0 {
		t.Fatalf("Generation() after a configure = %d, want 0", got)
	}
	if got := openStream(t, conn, 1); got != (impl.StreamView{ID: 1, SendWindow: 32768, Open: true}) {
		t.Fatalf("OpenStream() = %+v, want a full stream window", got)
	}
	openStream(t, conn, 2)
	plan := beginSend(t, conn, 1, 8192)
	if plan != (impl.SendPlan{ID: 1, Stream: 1, Bytes: 8192, Generation: 3, Reserved: 8192}) {
		t.Fatalf("BeginSend(1, 8192) = %+v, want the reservation staged at revision 3", plan)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 65535, SendWindow: 57343, Reserved: 8192, Streams: 2, Revision: 3}) {
		t.Fatalf("Window() = %+v, want the reservation taken from the connection", got)
	}
	receipt := commitSend(t, conn, plan)
	if receipt != (impl.SendReceipt{ID: 1, Stream: 1, Bytes: 8192, InFlight: 8192, SendWindow: 57343, Streams: 2, Scanned: 2, Revision: 4}) {
		t.Fatalf("CommitSend = %+v, want the in-flight bytes registered at revision 4", receipt)
	}
	if got, ok := conn.Stream(1); !ok || got != (impl.StreamView{ID: 1, SendWindow: 24576, InFlight: 8192, Sent: 8192, Open: true}) {
		t.Fatalf("Stream(1) = %+v/%v, want the committed send", got, ok)
	}
	stats := conn.Stats()
	if stats.Streams != 2 || stats.Sends != 1 || stats.Commits != 1 || stats.Rejected != 0 || stats.Open != 2 || stats.InFlight != 8192 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two streams and one committed send", stats)
	}
	checkConserved(t, conn)
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsBoundsBelowUsage(t *testing.T) {
	conn := newConnection(t)
	openStream(t, conn, 1)
	openStream(t, conn, 2)
	first := beginSend(t, conn, 1, 4096)
	commitSend(t, conn, first)
	beginSend(t, conn, 2, 4096)
	belowInitial := testFlowConfig()
	belowInitial.InitialWindow = 4096
	if err := conn.Configure(belowInitial); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the reserved and in-flight bytes = %v, want ErrConfig", err)
	}
	belowStream := testFlowConfig()
	belowStream.StreamWindow = 2048
	if err := conn.Configure(belowStream); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below one stream in flight = %v, want ErrConfig", err)
	}
	belowStreams := testFlowConfig()
	belowStreams.MaxStreams = 1
	if err := conn.Configure(belowStreams); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the open streams = %v, want ErrConfig", err)
	}
	belowSends := testFlowConfig()
	belowSends.MaxSends = 0
	if err := conn.Configure(belowSends); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a staging budget = %v, want ErrConfig", err)
	}
	negativeScan := testFlowConfig()
	negativeScan.MaxScan = -1
	if err := conn.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if got := conn.Config(); got != testFlowConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testFlowConfig())
	}
	if got := conn.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 5", got)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 8192, Reserved: 4096, InFlight: 4096, Streams: 2, Revision: 5}) {
		t.Fatalf("Window() after rejected configures = %+v, want the reservation kept", got)
	}
	if got := len(conn.PendingSends()); got != 1 {
		t.Fatalf("PendingSends() holds %d sends, want 1", got)
	}
	if got := conn.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenSendCommitAck(t *testing.T) {
	conn := newConnection(t)
	if got := openStream(t, conn, 1); got != (impl.StreamView{ID: 1, SendWindow: 16384, Open: true}) {
		t.Fatalf("OpenStream() = %+v, want a full stream window", got)
	}
	plan := beginSend(t, conn, 1, 4096)
	if plan != (impl.SendPlan{ID: 1, Stream: 1, Bytes: 4096, Generation: 2, Reserved: 4096}) {
		t.Fatalf("BeginSend(1, 4096) = %+v, want the reservation staged at revision 2", plan)
	}
	if got := commitSend(t, conn, plan); got != (impl.SendReceipt{ID: 1, Stream: 1, Bytes: 4096, InFlight: 4096, SendWindow: 12288, Streams: 1, Scanned: 1, Revision: 3}) {
		t.Fatalf("CommitSend = %+v, want the send registered at revision 3", got)
	}
	if got, ok := conn.Stream(1); !ok || got != (impl.StreamView{ID: 1, SendWindow: 12288, InFlight: 4096, Sent: 4096, Open: true}) {
		t.Fatalf("Stream(1) = %+v/%v, want the committed send", got, ok)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 12288, InFlight: 4096, Streams: 1, Revision: 3}) {
		t.Fatalf("Window() = %+v, want the in-flight bytes off the connection", got)
	}
	if got := releaseBytes(t, conn, 1, 1024); got != (impl.ReleaseReceipt{Stream: 1, Bytes: 1024, InFlight: 3072, SendWindow: 13312, Revision: 4}) {
		t.Fatalf("Release(1, 1024) = %+v, want the first kilobyte given back", got)
	}
	if got, ok := conn.Stream(1); !ok || got != (impl.StreamView{ID: 1, SendWindow: 13312, InFlight: 3072, Sent: 4096, Open: true}) {
		t.Fatalf("Stream(1) = %+v/%v, want the acknowledged byte given back", got, ok)
	}
	if got := releaseBytes(t, conn, 1, 3072); got != (impl.ReleaseReceipt{Stream: 1, Bytes: 3072, InFlight: 0, SendWindow: 16384, Revision: 5}) {
		t.Fatalf("Release(1, 3072) = %+v, want the stream window full again", got)
	}
	second := beginSend(t, conn, 1, 8192)
	if second != (impl.SendPlan{ID: 2, Stream: 1, Bytes: 8192, Generation: 6, Reserved: 8192}) {
		t.Fatalf("BeginSend(1, 8192) = %+v, want the second reservation at revision 6", second)
	}
	if got := commitSend(t, conn, second); got != (impl.SendReceipt{ID: 2, Stream: 1, Bytes: 8192, InFlight: 8192, SendWindow: 8192, Streams: 1, Scanned: 1, Revision: 7}) {
		t.Fatalf("CommitSend = %+v, want the second send at revision 7", got)
	}
	closed := closeStream(t, conn, 1)
	if closed != (impl.StreamReceipt{Stream: 1, Returned: 8192, Streams: 0, SendWindow: 16384, Scanned: 1, Revision: 8}) {
		t.Fatalf("CloseStream(1) = %+v, want the in-flight bytes given back at revision 8", closed)
	}
	if _, ok := conn.Stream(1); ok {
		t.Fatalf("Stream(1) after the close reports an open stream, want none")
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 16384, Streams: 0, Revision: 8}) {
		t.Fatalf("Window() after the close = %+v, want the full window", got)
	}
	stats := conn.Stats()
	if stats.Streams != 1 || stats.Sends != 2 || stats.Commits != 2 || stats.Acks != 2 || stats.Closes != 1 || stats.Rejected != 0 || stats.Open != 0 || stats.InFlight != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want two sends, two acknowledgements and one close", stats)
	}
	checkConserved(t, conn)
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSendStagesReservation(t *testing.T) {
	conn := newConnection(t)
	openStream(t, conn, 1)
	openStream(t, conn, 2)
	first := beginSend(t, conn, 1, 4096)
	second := beginSend(t, conn, 2, 4096)
	if first.Generation != 3 || second.Generation != 4 {
		t.Fatalf("reservations staged at generations %d and %d, want 3 and 4", first.Generation, second.Generation)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 8192, Reserved: 8192, Streams: 2, Revision: 4}) {
		t.Fatalf("Window() = %+v, want both reservations off the connection", got)
	}
	if got := conn.PendingSends(); !slices.Equal(got, []impl.SendPlan{first, second}) {
		t.Fatalf("PendingSends() = %+v, want both staged sends in identifier order", got)
	}
	if got := commitSend(t, conn, first); got.InFlight != 4096 || got.SendWindow != 12288 || got.Revision != 5 {
		t.Fatalf("CommitSend = %+v, want the first send at revision 5", got)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 12288, Reserved: 4096, InFlight: 4096, Streams: 2, Revision: 5}) {
		t.Fatalf("Window() = %+v, want one reservation left", got)
	}
	if got := commitSend(t, conn, second); got.InFlight != 8192 || got.SendWindow != 8192 || got.Revision != 6 {
		t.Fatalf("CommitSend = %+v, want both sends in flight at revision 6", got)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 8192, InFlight: 8192, Streams: 2, Revision: 6}) {
		t.Fatalf("Window() = %+v, want the in-flight ledger", got)
	}
	if got, ok := conn.Stream(1); !ok || got != (impl.StreamView{ID: 1, SendWindow: 12288, InFlight: 4096, Sent: 4096, Open: true}) {
		t.Fatalf("Stream(1) = %+v/%v, want its own in-flight count", got, ok)
	}
	if got, ok := conn.Stream(2); !ok || got != (impl.StreamView{ID: 2, SendWindow: 12288, InFlight: 4096, Sent: 4096, Open: true}) {
		t.Fatalf("Stream(2) = %+v/%v, want its own in-flight count", got, ok)
	}
	if got := len(conn.PendingSends()); got != 0 {
		t.Fatalf("PendingSends() holds %d sends, want none", got)
	}
	stats := conn.Stats()
	if stats.Sends != 2 || stats.Commits != 2 || stats.InFlight != 8192 || stats.Reserved != 0 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two committed sends", stats)
	}
	checkConserved(t, conn)
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCloseReturnsInFlight(t *testing.T) {
	conn := newConnection(t)
	openStream(t, conn, 1)
	openStream(t, conn, 2)
	commitSend(t, conn, beginSend(t, conn, 1, 4096))
	commitSend(t, conn, beginSend(t, conn, 2, 4096))
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 8192, InFlight: 8192, Streams: 2, Revision: 6}) {
		t.Fatalf("Window() = %+v, want both streams in flight", got)
	}
	first := closeStream(t, conn, 1)
	if first != (impl.StreamReceipt{Stream: 1, Returned: 4096, Streams: 1, SendWindow: 12288, Scanned: 1, Revision: 7}) {
		t.Fatalf("CloseStream(1) = %+v, want the in-flight bytes given back at revision 7", first)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 12288, InFlight: 4096, Streams: 1, Revision: 7}) {
		t.Fatalf("Window() after the first close = %+v, want only the second stream in flight", got)
	}
	if got := conn.Streams(); !slices.Equal(got, []impl.StreamView{{ID: 2, SendWindow: 12288, InFlight: 4096, Sent: 4096, Open: true}}) {
		t.Fatalf("Streams() = %+v, want only the second stream", got)
	}
	second := closeStream(t, conn, 2)
	if second != (impl.StreamReceipt{Stream: 2, Returned: 4096, Streams: 0, SendWindow: 16384, Scanned: 1, Revision: 8}) {
		t.Fatalf("CloseStream(2) = %+v, want the full window back at revision 8", second)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 16384, Streams: 0, Revision: 8}) {
		t.Fatalf("Window() after both closes = %+v, want the full window", got)
	}
	stats := conn.Stats()
	if stats.Closes != 2 || stats.Commits != 2 || stats.Open != 0 || stats.InFlight != 0 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want two closes and nothing in flight", stats)
	}
	checkConserved(t, conn)
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRecordsWindow(t *testing.T) {
	conn := newConnection(t)
	openStream(t, conn, 1)
	openStream(t, conn, 2)
	commitSend(t, conn, beginSend(t, conn, 1, 4096))
	beginSend(t, conn, 2, 4096)
	first, err := conn.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if first != (impl.CheckpointView{ID: 1, SendWindow: 8192, InFlight: 4096, Reserved: 4096, Streams: 2, Generation: 5, Revision: 5}) {
		t.Fatalf("Checkpoint() = %+v, want the in-flight and reserved bytes recorded", first)
	}
	if got := conn.Checkpoints(); len(got) != 1 || got[0] != first {
		t.Fatalf("Checkpoints() = %+v, want the retained checkpoint", got)
	}
	if got := releaseBytes(t, conn, 1, 4096); got.InFlight != 0 || got.SendWindow != 12288 || got.Revision != 6 {
		t.Fatalf("Release(1, 4096) = %+v, want the first stream cleared at revision 6", got)
	}
	second, err := conn.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if second != (impl.CheckpointView{ID: 2, SendWindow: 12288, InFlight: 0, Reserved: 4096, Streams: 2, Generation: 6, Revision: 6}) {
		t.Fatalf("Checkpoint() = %+v, want the reservation still recorded", second)
	}
	third, err := conn.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if third.ID != 3 || third.Revision != 6 || third.Reserved != 4096 {
		t.Fatalf("Checkpoint() = %+v, want the third checkpoint at revision 6", third)
	}
	retained := conn.Checkpoints()
	if len(retained) != 2 || retained[0] != second || retained[1] != third {
		t.Fatalf("Checkpoints() = %+v, want the two most recent checkpoints", retained)
	}
	if got := conn.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want checkpoints to leave it at 6", got)
	}
	if got := conn.Summary(); got != (impl.Summary{Streams: 2, Pending: 1, Reserved: 4096, Checkpoints: 2, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want the pending reservation", got)
	}
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectOverWindowSends(t *testing.T) {
	conn := newConnection(t)
	openStream(t, conn, 1)
	if _, err := conn.BeginSend(1, 16385); !errors.Is(err, impl.ErrOverWindow) {
		t.Fatalf("BeginSend above the initial window = %v, want ErrOverWindow", err)
	}
	if _, err := conn.BeginSend(1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginSend without bytes = %v, want ErrArgument", err)
	}
	if _, err := conn.BeginSend(41, 100); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("BeginSend on an unknown stream = %v, want ErrUnknownStream", err)
	}
	beginSend(t, conn, 1, 4096)
	if _, err := conn.BeginSend(1, 12289); !errors.Is(err, impl.ErrOverWindow) {
		t.Fatalf("BeginSend above the remaining stream window = %v, want ErrOverWindow", err)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 12288, Reserved: 4096, Streams: 1, Revision: 2}) {
		t.Fatalf("Window() = %+v, want the rejected sends to leave the reservation untouched", got)
	}
	if got := conn.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected sends to leave it at 2", got)
	}
	if got := conn.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPlanGenerationAndReplay(t *testing.T) {
	conn := newConnection(t)
	openStream(t, conn, 1)
	plan := beginSend(t, conn, 1, 4096)
	if _, err := conn.CommitSend(plan.ID+40, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitSend of an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if _, err := conn.CommitSend(plan.ID, plan.Generation-1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitSend with an older generation = %v, want ErrStaleGeneration", err)
	}
	if got := commitSend(t, conn, plan); got.InFlight != 4096 || got.Revision != 3 {
		t.Fatalf("CommitSend = %+v, want the send registered at revision 3", got)
	}
	if _, err := conn.CommitSend(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("second CommitSend of the same plan = %v, want ErrUnknownPlan", err)
	}
	if err := conn.AbortSend(plan.ID); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortSend of a committed plan = %v, want ErrUnknownPlan", err)
	}
	if err := conn.AbortSend(plan.ID + 40); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortSend of an unknown plan = %v, want ErrUnknownPlan", err)
	}
	second := beginSend(t, conn, 1, 1024)
	if err := conn.AbortSend(second.ID); err != nil {
		t.Fatalf("AbortSend(%d): %v", second.ID, err)
	}
	if _, err := conn.CommitSend(second.ID, second.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitSend after the abort = %v, want ErrUnknownPlan", err)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 12288, InFlight: 4096, Streams: 1, Revision: 5}) {
		t.Fatalf("Window() = %+v, want the aborted reservation given back", got)
	}
	if got := conn.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want rejected commits to leave it at 5", got)
	}
	stats := conn.Stats()
	if stats.Rejected != 6 || stats.Aborts != 1 || stats.Commits != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one abort and six rejections", stats)
	}
	checkConserved(t, conn)
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndClosedStreams(t *testing.T) {
	conn := newConnection(t)
	openStream(t, conn, 1)
	commitSend(t, conn, beginSend(t, conn, 1, 4096))
	if _, err := conn.Release(41, 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("Release on an unknown stream = %v, want ErrUnknownStream", err)
	}
	if _, err := conn.Release(1, 4097); !errors.Is(err, impl.ErrOverRelease) {
		t.Fatalf("Release above the in-flight bytes = %v, want ErrOverRelease", err)
	}
	if _, err := conn.CloseStream(41); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("CloseStream on an unknown stream = %v, want ErrUnknownStream", err)
	}
	closed := closeStream(t, conn, 1)
	if closed != (impl.StreamReceipt{Stream: 1, Returned: 4096, Streams: 0, SendWindow: 16384, Scanned: 1, Revision: 4}) {
		t.Fatalf("CloseStream(1) = %+v, want the in-flight bytes back at revision 4", closed)
	}
	if _, ok := conn.Stream(1); ok {
		t.Fatalf("Stream(1) after the close reports an open stream, want none")
	}
	if _, err := conn.Release(1, 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("Release after the close = %v, want ErrUnknownStream", err)
	}
	if _, err := conn.CloseStream(1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("second CloseStream = %v, want ErrUnknownStream", err)
	}
	if _, err := conn.BeginSend(1, 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("BeginSend after the close = %v, want ErrUnknownStream", err)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 16384, Streams: 0, Revision: 4}) {
		t.Fatalf("Window() = %+v, want the full window after the close", got)
	}
	if got := conn.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := conn.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want the rejections to leave it at 4", got)
	}
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStreamAndSendCapacity(t *testing.T) {
	conn := impl.NewH2FlowWindow(impl.Config{
		InitialWindow:  16384,
		StreamWindow:   16384,
		MaxStreams:     2,
		MaxSends:       2,
		MaxCheckpoints: 1,
		MaxScan:        16,
	})
	openStream(t, conn, 1)
	openStream(t, conn, 2)
	if _, err := conn.OpenStream(); !errors.Is(err, impl.ErrStreamLimit) {
		t.Fatalf("OpenStream past the stream budget = %v, want ErrStreamLimit", err)
	}
	first := beginSend(t, conn, 1, 1024)
	beginSend(t, conn, 2, 1024)
	if _, err := conn.BeginSend(1, 512); !errors.Is(err, impl.ErrSendLimit) {
		t.Fatalf("BeginSend past the staging budget = %v, want ErrSendLimit", err)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 14336, Reserved: 2048, Streams: 2, Revision: 4}) {
		t.Fatalf("Window() = %+v, want both reservations staged", got)
	}
	if got := commitSend(t, conn, first); got.InFlight != 1024 || got.Revision != 5 {
		t.Fatalf("CommitSend = %+v, want the first send committed at revision 5", got)
	}
	third := beginSend(t, conn, 1, 512)
	if third.Generation != 6 {
		t.Fatalf("BeginSend() = %+v, want the staging budget to reopen at revision 6", third)
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 13824, Reserved: 1536, InFlight: 1024, Streams: 2, Revision: 6}) {
		t.Fatalf("Window() = %+v, want the reopened staging budget used", got)
	}
	stats := conn.Stats()
	if stats.Rejected != 2 || stats.Streams != 2 || stats.Sends != 3 || stats.Open != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two rejections and three staged sends", stats)
	}
	checkConserved(t, conn)
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWindowConservationAcrossOperations(t *testing.T) {
	conn := newConnection(t)
	for id := uint32(1); id <= 4; id++ {
		openStream(t, conn, id)
	}
	checkConserved(t, conn)
	first := commitSend(t, conn, beginSend(t, conn, 1, 2048))
	if first.Revision != 6 {
		t.Fatalf("CommitSend = %+v, want revision 6", first)
	}
	checkConserved(t, conn)
	commitSend(t, conn, beginSend(t, conn, 2, 1024))
	checkConserved(t, conn)
	pending := beginSend(t, conn, 3, 512)
	checkConserved(t, conn)
	releaseBytes(t, conn, 1, 1024)
	checkConserved(t, conn)
	closeStream(t, conn, 4)
	checkConserved(t, conn)
	if _, err := conn.BeginSend(4, 128); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("BeginSend on the closed stream = %v, want ErrUnknownStream", err)
	}
	last := commitSend(t, conn, pending)
	if last.Revision != 12 {
		t.Fatalf("CommitSend = %+v, want revision 12", last)
	}
	checkConserved(t, conn)
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 13824, InFlight: 2560, Streams: 3, Revision: 12}) {
		t.Fatalf("Window() = %+v, want the conservation after every operation", got)
	}
	if got := conn.Summary(); got != (impl.Summary{Streams: 3, InFlight: 2560, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want three streams and their in-flight bytes", got)
	}
	stats := conn.Stats()
	if stats.Streams != 4 || stats.Commits != 3 || stats.Acks != 1 || stats.Closes != 1 || stats.Rejected != 1 || stats.Scanned > testFlowConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want four streams over three commits", stats)
	}
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsFlows(t *testing.T) {
	source := newConnection(t)
	openStream(t, source, 1)
	openStream(t, source, 2)
	commitSend(t, source, beginSend(t, source, 1, 4096))
	commitSend(t, source, beginSend(t, source, 2, 2048))
	releaseBytes(t, source, 1, 1024)
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewH2FlowWindow(impl.Config{
		InitialWindow:  8192,
		StreamWindow:   8192,
		MaxStreams:     2,
		MaxSends:       2,
		MaxCheckpoints: 1,
		MaxScan:        8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testFlowConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testFlowConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	if got := fresh.StreamCount(); got != 2 {
		t.Fatalf("StreamCount() after restore = %d, want 2", got)
	}
	if got, ok := fresh.Stream(1); !ok || got != (impl.StreamView{ID: 1, SendWindow: 13312, InFlight: 3072, Sent: 4096, Open: true}) {
		t.Fatalf("Stream(1) after restore = %+v/%v, want the acknowledged send", got, ok)
	}
	if got, ok := fresh.Stream(2); !ok || got != (impl.StreamView{ID: 2, SendWindow: 14336, InFlight: 2048, Sent: 2048, Open: true}) {
		t.Fatalf("Stream(2) after restore = %+v/%v, want the second stream", got, ok)
	}
	if got := fresh.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 11264, InFlight: 5120, Streams: 2, Revision: 7}) {
		t.Fatalf("Window() after restore = %+v, want the restored window", got)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the snapshot checkpoint", got)
	}
	stats := fresh.Stats()
	if stats.Streams != 2 || stats.Sends != 2 || stats.Commits != 2 || stats.Acks != 1 || stats.Restores != 1 || stats.Open != 2 || stats.InFlight != 5120 || stats.Revision != 7 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	plan := beginSend(t, fresh, 1, 6144)
	if got := commitSend(t, fresh, plan); got.InFlight != 9216 || got.SendWindow != 5120 || got.Revision != 9 {
		t.Fatalf("CommitSend after restore = %+v, want the restored stream to keep sending", got)
	}
	checkConserved(t, fresh)
	for position, payload := range [][]byte{nil, []byte("not-a-window"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", position, len(payload), err)
		}
		if got := fresh.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 5120, InFlight: 9216, Streams: 2, Revision: 9}) {
			t.Fatalf("Window() after rejected payload %d = %+v, want it unchanged", position, got)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 9", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreDropsStagedSends(t *testing.T) {
	source := newConnection(t)
	openStream(t, source, 1)
	plan := beginSend(t, source, 1, 4096)
	checkpoint, err := source.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint(): %v", err)
	}
	if checkpoint != (impl.CheckpointView{ID: 1, SendWindow: 12288, InFlight: 0, Reserved: 4096, Streams: 1, Generation: 2, Revision: 2}) {
		t.Fatalf("Checkpoint() = %+v, want the reservation recorded", checkpoint)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newConnection(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.PendingSends(); len(got) != 0 {
		t.Fatalf("PendingSends() after restore = %+v, want the staged send dropped", got)
	}
	if _, err := fresh.CommitSend(plan.ID, plan.Generation); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitSend of a send staged before the snapshot = %v, want ErrUnknownPlan", err)
	}
	if got := fresh.Window(); got.Reserved != 0 || got.InFlight != 0 || got.Streams != 1 {
		t.Fatalf("Window() after restore = %+v, want no reservation and no in-flight bytes", got)
	}
	if got := fresh.Checkpoints(); len(got) != 1 || got[0] != checkpoint {
		t.Fatalf("Checkpoints() after restore = %+v, want the retained checkpoint", got)
	}
	if got, ok := fresh.Stream(1); !ok || got.InFlight != 0 || got.Sent != 0 || !got.Open {
		t.Fatalf("Stream(1) after restore = %+v/%v, want the idle stream kept", got, ok)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	replay := beginSend(t, fresh, 1, 4096)
	if got := commitSend(t, fresh, replay); got.InFlight != 4096 || got.Revision != 4 {
		t.Fatalf("CommitSend after restore = %+v, want the stream usable again at revision 4", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSendsOnDistinctStreams(t *testing.T) {
	conn := newConnection(t)
	for id := uint32(1); id <= 4; id++ {
		openStream(t, conn, id)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 12)
	for id := uint32(1); id <= 4; id++ {
		wg.Add(1)
		go func(stream uint32) {
			defer wg.Done()
			for round := 0; round < 3; round++ {
				plan, err := conn.BeginSend(stream, 1024)
				if err != nil {
					failures <- err
					return
				}
				if _, err := conn.CommitSend(plan.ID, plan.Generation); err != nil {
					failures <- err
					return
				}
			}
		}(id)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("send on a distinct stream: %v", err)
	}
	for id := uint32(1); id <= 4; id++ {
		if got, ok := conn.Stream(id); !ok || got.InFlight != 3072 || got.SendWindow != 13312 || got.Sent != 3072 {
			t.Fatalf("Stream(%d) = %+v/%v, want three kilobyte sends", id, got, ok)
		}
	}
	if got := conn.Window(); got != (impl.WindowView{Initial: 16384, SendWindow: 4096, InFlight: 12288, Streams: 4, Revision: 28}) {
		t.Fatalf("Window() = %+v, want twelve kilobytes in flight at revision 28", got)
	}
	stats := conn.Stats()
	if stats.Sends != 12 || stats.Commits != 12 || stats.Rejected != 0 || stats.InFlight != 12288 || stats.Revision != 28 {
		t.Fatalf("Stats() = %+v, want twelve committed sends", stats)
	}
	if stats.Scanned < 1 || stats.Scanned > testFlowConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want the scan budget respected", stats.Scanned)
	}
	checkConserved(t, conn)
	if err := conn.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
