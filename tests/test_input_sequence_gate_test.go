package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-input-sequence-gate"
)

func testInputGateConfig() impl.InputGateConfig {
	return impl.InputGateConfig{
		MaxStreams:    8,
		ReorderWindow: 4,
		MaxBuffered:   4,
		MaxLookups:    1,
	}
}

func registerTestStream(t *testing.T, gate *impl.InputSequenceGate, streamID string) impl.StreamStatus {
	t.Helper()
	status, err := gate.RegisterStream(streamID)
	if err != nil {
		t.Fatalf("RegisterStream(%q) failed: %v", streamID, err)
	}
	return status
}

func submitTestFrame(t *testing.T, gate *impl.InputSequenceGate, streamID string, sequence uint64, action string) impl.InputVerdict {
	t.Helper()
	verdict, err := gate.SubmitInput(impl.InputFrame{
		StreamID: streamID,
		Sequence: sequence,
		Action:   action,
	})
	if err != nil {
		t.Fatalf("SubmitInput(%q, %d) failed: %v", streamID, sequence, err)
	}
	return verdict
}

func TestInputGateEchoesConfiguredBounds(t *testing.T) {
	cfg := testInputGateConfig()
	gate := impl.NewInputSequenceGate(cfg)
	if got := gate.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if epoch := gate.NodeEpoch(); epoch != 1 {
		t.Fatalf("NodeEpoch() = %d, want 1 for a fresh gate", epoch)
	}
}

func TestRegisterStreamReportsInitialFloor(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	status := registerTestStream(t, gate, "s1")
	if status.StreamID != "s1" || status.LastSequence != 0 || status.Buffered != 0 || status.Retired || status.Epoch != 1 {
		t.Fatalf("status = %+v, want a fresh stream at epoch 1", status)
	}
	if count := gate.StreamCount(); count != 1 {
		t.Fatalf("StreamCount() = %d, want 1", count)
	}
	if pending := gate.PendingActions("s1"); pending != 0 {
		t.Fatalf("PendingActions(s1) = %d, want 0", pending)
	}
}

func TestRegisterStreamRegistersDistinctStreams(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	for _, streamID := range []string{"s1", "s2", "s3"} {
		registerTestStream(t, gate, streamID)
	}
	if count := gate.StreamCount(); count != 3 {
		t.Fatalf("StreamCount() = %d, want 3", count)
	}
	for _, streamID := range []string{"s1", "s2", "s3"} {
		status, ok := gate.InspectStream(streamID)
		if !ok || status.StreamID != streamID {
			t.Fatalf("InspectStream(%q) = %+v/%v, want the registered stream", streamID, status, ok)
		}
	}
	if _, ok := gate.InspectStream("s4"); ok {
		t.Fatal("InspectStream(s4) found a stream that was never registered")
	}
}

func TestSubmitFirstSequenceAppliesImmediately(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	verdict := submitTestFrame(t, gate, "s1", 1, "jump")
	if !verdict.Accepted || !verdict.Applied || verdict.Buffered || verdict.Reason != impl.ReasonApplied {
		t.Fatalf("verdict = %+v, want the first sequence applied immediately", verdict)
	}
	if verdict.LastSequence != 1 || verdict.Epoch != 1 {
		t.Fatalf("verdict = %+v, want sequence 1 at epoch 1", verdict)
	}
	if verdict.Lookups > 1 {
		t.Fatalf("lookups = %d, want at most 1", verdict.Lookups)
	}
	status, ok := gate.InspectStream("s1")
	if !ok || status.LastSequence != 1 || status.Buffered != 0 {
		t.Fatalf("status = %+v/%v, want sequence 1 applied with nothing buffered", status, ok)
	}
	stats := gate.GateStats()
	if stats.Applied != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one applied input and no rejections", stats)
	}
}

func TestSubmitBuffersGapThenAppliesInOrder(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	first := submitTestFrame(t, gate, "s1", 1, "jump")
	if !first.Accepted || !first.Applied {
		t.Fatalf("first verdict = %+v, want sequence 1 applied", first)
	}
	third := submitTestFrame(t, gate, "s1", 3, "dash")
	if !third.Accepted || third.Applied || !third.Buffered || third.Reason != impl.ReasonBuffered {
		t.Fatalf("third verdict = %+v, want sequence 3 buffered behind the gap", third)
	}
	if third.LastSequence != 3 {
		t.Fatalf("third verdict last sequence = %d, want 3", third.LastSequence)
	}
	status, ok := gate.InspectStream("s1")
	if !ok || status.LastSequence != 3 || status.Buffered != 1 {
		t.Fatalf("status = %+v/%v, want one buffered action", status, ok)
	}
	second := submitTestFrame(t, gate, "s1", 2, "walk")
	if !second.Accepted || !second.Applied || second.Buffered || second.Reason != impl.ReasonApplied {
		t.Fatalf("second verdict = %+v, want sequence 2 applied", second)
	}
	if second.LastSequence != 3 {
		t.Fatalf("second verdict last sequence = %d, want the gap closure to reach 3", second.LastSequence)
	}
	status, ok = gate.InspectStream("s1")
	if !ok || status.LastSequence != 3 || status.Buffered != 0 {
		t.Fatalf("status = %+v/%v, want the buffered action drained", status, ok)
	}
	if stats := gate.GateStats(); stats.Applied != 3 {
		t.Fatalf("stats = %+v, want three applied inputs", stats)
	}
}

func TestSubmitAdvancesAcrossManyFrames(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	for sequence := uint64(1); sequence <= 12; sequence++ {
		verdict := submitTestFrame(t, gate, "s1", sequence, "move")
		if !verdict.Accepted || !verdict.Applied || verdict.Buffered {
			t.Fatalf("verdict for sequence %d = %+v, want it applied in order", sequence, verdict)
		}
	}
	status, ok := gate.InspectStream("s1")
	if !ok || status.LastSequence != 12 || status.Buffered != 0 {
		t.Fatalf("status = %+v/%v, want twelve applied sequences", status, ok)
	}
	stats := gate.GateStats()
	if stats.Applied != 12 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want twelve applied inputs and no rejections", stats)
	}
}

func TestRetireStreamStopsFurtherInput(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	if err := gate.RetireStream("s1"); err != nil {
		t.Fatalf("RetireStream(s1) failed: %v", err)
	}
	status, ok := gate.InspectStream("s1")
	if !ok || !status.Retired {
		t.Fatalf("status = %+v/%v, want a retired stream", status, ok)
	}
	if _, err := gate.SubmitInput(impl.InputFrame{StreamID: "s1", Sequence: 1, Action: "jump"}); !errors.Is(err, impl.ErrStreamRetired) {
		t.Fatalf("submit after retire error = %v, want ErrStreamRetired", err)
	}
	if err := gate.RetireStream("s1"); !errors.Is(err, impl.ErrStreamRetired) {
		t.Fatalf("second RetireStream error = %v, want ErrStreamRetired", err)
	}
	if stats := gate.GateStats(); stats.Retired != 1 {
		t.Fatalf("stats = %+v, want one retired stream", stats)
	}
}

func TestRegisterStreamRejectsEmptyIdentifier(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	if _, err := gate.RegisterStream(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty stream error = %v, want ErrInvalidArgument", err)
	}
	if _, err := gate.SubmitInput(impl.InputFrame{StreamID: "", Sequence: 1, Action: "jump"}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("submit on empty stream error = %v, want ErrInvalidArgument", err)
	}
	if count := gate.StreamCount(); count != 0 {
		t.Fatalf("StreamCount() = %d, want 0", count)
	}
}

func TestRegisterStreamRejectsDuplicateIdentifier(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	if _, err := gate.RegisterStream("s1"); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("duplicate stream error = %v, want ErrStreamExists", err)
	}
	if count := gate.StreamCount(); count != 1 {
		t.Fatalf("StreamCount() = %d, want the original stream only", count)
	}
	status, ok := gate.InspectStream("s1")
	if !ok || status.StreamID != "s1" || status.LastSequence != 0 {
		t.Fatalf("status = %+v/%v, want the original stream untouched", status, ok)
	}
}

func TestSubmitRejectsUnknownStream(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	if _, err := gate.SubmitInput(impl.InputFrame{StreamID: "ghost", Sequence: 1, Action: "jump"}); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("unknown stream submit error = %v, want ErrUnknownStream", err)
	}
	if _, ok := gate.InspectStream("ghost"); ok {
		t.Fatal("InspectStream(ghost) found an unknown stream")
	}
	if err := gate.RetireStream("ghost"); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("unknown stream retire error = %v, want ErrUnknownStream", err)
	}
	if count := gate.StreamCount(); count != 0 {
		t.Fatalf("StreamCount() = %d, want 0", count)
	}
}

func TestSubmitStaysWithinSingleLookup(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	cases := []struct {
		sequence uint64
		accepted bool
		reason   string
	}{
		{1, true, impl.ReasonApplied},
		{3, true, impl.ReasonBuffered},
		{3, false, impl.ReasonDuplicate},
		{2, true, impl.ReasonApplied},
		{1, false, impl.ReasonStale},
	}
	for _, tc := range cases {
		verdict := submitTestFrame(t, gate, "s1", tc.sequence, "move")
		if verdict.Accepted != tc.accepted || verdict.Reason != tc.reason {
			t.Fatalf("verdict for sequence %d = %+v, want accepted=%v reason=%q", tc.sequence, verdict, tc.accepted, tc.reason)
		}
		if verdict.Lookups > 1 {
			t.Fatalf("lookups for sequence %d = %d, want at most 1", tc.sequence, verdict.Lookups)
		}
	}
	stats := gate.GateStats()
	if stats.Duplicates != 1 || stats.Stale != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want one duplicate and one stale rejection", stats)
	}
}

func TestSubmitRejectsBeyondReorderWindow(t *testing.T) {
	cfg := testInputGateConfig()
	cfg.ReorderWindow = 4
	gate := impl.NewInputSequenceGate(cfg)
	registerTestStream(t, gate, "s1")
	submitTestFrame(t, gate, "s1", 1, "jump")
	far := submitTestFrame(t, gate, "s1", 6, "dash")
	if far.Accepted || far.Reason != impl.ReasonWindow {
		t.Fatalf("verdict = %+v, want sequence 6 rejected outside the reorder window", far)
	}
	if far.LastSequence != 1 {
		t.Fatalf("verdict last sequence = %d, want 1", far.LastSequence)
	}
	edge := submitTestFrame(t, gate, "s1", 5, "walk")
	if !edge.Accepted || !edge.Buffered || edge.Reason != impl.ReasonBuffered {
		t.Fatalf("verdict = %+v, want sequence 5 buffered at the window edge", edge)
	}
	status, ok := gate.InspectStream("s1")
	if !ok || status.Buffered != 1 || status.LastSequence != 5 {
		t.Fatalf("status = %+v/%v, want one buffered action at the window edge", status, ok)
	}
	stats := gate.GateStats()
	if stats.Window != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one window rejection", stats)
	}
}

func TestGateSnapshotKeepsVisibleStreamState(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	registerTestStream(t, gate, "s2")
	submitTestFrame(t, gate, "s1", 1, "jump")
	submitTestFrame(t, gate, "s1", 2, "dash")
	submitTestFrame(t, gate, "s2", 1, "walk")
	submitTestFrame(t, gate, "s2", 3, "block")
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	restored := impl.NewInputSequenceGate(testInputGateConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.NodeEpoch() != gate.NodeEpoch() {
		t.Fatalf("restored epoch = %d, want %d", restored.NodeEpoch(), gate.NodeEpoch())
	}
	if count := restored.StreamCount(); count != 2 {
		t.Fatalf("StreamCount() = %d, want 2", count)
	}
	first, ok := restored.InspectStream("s1")
	if !ok || first.LastSequence != 2 || first.Buffered != 0 || first.Retired {
		t.Fatalf("restored s1 = %+v/%v, want two applied sequences", first, ok)
	}
	second, ok := restored.InspectStream("s2")
	if !ok || second.LastSequence != 3 {
		t.Fatalf("restored s2 = %+v/%v, want the visible sequence progress preserved", second, ok)
	}
	verdict, err := restored.SubmitInput(impl.InputFrame{StreamID: "s2", Sequence: 4, Action: "dash"})
	if err != nil {
		t.Fatalf("SubmitInput after restore failed: %v", err)
	}
	if !verdict.Accepted || verdict.LastSequence != 4 {
		t.Fatalf("verdict = %+v, want sequence 4 accepted after the restore", verdict)
	}
}

func TestMalformedGateSnapshotIsRejected(t *testing.T) {
	gate := impl.NewInputSequenceGate(testInputGateConfig())
	registerTestStream(t, gate, "s1")
	submitTestFrame(t, gate, "s1", 1, "jump")
	if err := gate.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := gate.Restore([]byte(`{"streams": [`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := gate.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	status, ok := gate.InspectStream("s1")
	if !ok || status.LastSequence != 1 || status.Buffered != 0 || status.Retired {
		t.Fatalf("status after rejected restore = %+v/%v, want the untouched stream", status, ok)
	}
	if count := gate.StreamCount(); count != 1 {
		t.Fatalf("StreamCount() = %d, want the untouched stream", count)
	}
}

func TestConcurrentStreamsKeepEveryAction(t *testing.T) {
	cfg := testInputGateConfig()
	cfg.MaxStreams = 8
	gate := impl.NewInputSequenceGate(cfg)
	const streams = 6
	const frames = 4
	for s := 0; s < streams; s++ {
		registerTestStream(t, gate, fmt.Sprintf("s%d", s))
	}
	errCh := make(chan error, streams*frames)
	var wg sync.WaitGroup
	wg.Add(streams)
	for s := 0; s < streams; s++ {
		go func(s int) {
			defer wg.Done()
			streamID := fmt.Sprintf("s%d", s)
			for sequence := 1; sequence <= frames; sequence++ {
				verdict, err := gate.SubmitInput(impl.InputFrame{
					StreamID: streamID,
					Sequence: uint64(sequence),
					Action:   "move",
				})
				if err != nil {
					errCh <- fmt.Errorf("SubmitInput(%s, %d): %w", streamID, sequence, err)
					return
				}
				if !verdict.Accepted || !verdict.Applied {
					errCh <- fmt.Errorf("SubmitInput(%s, %d) = %+v, want it applied", streamID, sequence, verdict)
					return
				}
			}
		}(s)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent submit failed: %v", err)
	}
	stats := gate.GateStats()
	if stats.Applied != streams*frames || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d applied inputs", stats, streams*frames)
	}
	if count := gate.StreamCount(); count != streams {
		t.Fatalf("StreamCount() = %d, want %d", count, streams)
	}
	for s := 0; s < streams; s++ {
		status, ok := gate.InspectStream(fmt.Sprintf("s%d", s))
		if !ok || status.LastSequence != frames || status.Buffered != 0 {
			t.Fatalf("status = %+v/%v, want sequence %d applied with nothing buffered", status, ok, frames)
		}
	}
}
