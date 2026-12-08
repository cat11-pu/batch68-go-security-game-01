package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-net-12"
)

func testLadderConfig() impl.LadderConfig {
	return impl.LadderConfig{
		WindowSize:       8,
		TagLength:        10,
		MinTagLength:     8,
		MaxPacketsPerKey: 5,
		KeyLifetimeTicks: 1000,
		MaxAuthFailures:  2,
		MaxStreams:       3,
		MaxEpochs:        3,
	}
}

func establishTestStream(t *testing.T, l *impl.SrtpKeyLadder, id string) {
	t.Helper()
	spec := impl.SessionSpec{ID: id, MasterKeyID: "master-" + id, EstablishedAt: 10}
	if err := l.EstablishSession(spec); err != nil {
		t.Fatalf("EstablishSession(%s) failed: %v", id, err)
	}
}

func deriveTestEpoch(t *testing.T, l *impl.SrtpKeyLadder, id string, epoch uint64, tick int64) {
	t.Helper()
	if err := l.DeriveSessionKey(id, epoch, tick); err != nil {
		t.Fatalf("DeriveSessionKey(%s, epoch=%d) failed: %v", id, epoch, err)
	}
}

func TestEstablishSessionRegistersStream(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	if _, ok := l.HighestIndex("stream-a"); ok {
		t.Fatal("fresh manager reports a highest index")
	}
	if err := l.EstablishSession(impl.SessionSpec{ID: "", MasterKeyID: "master"}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty id error = %v, want ErrInvalidArgument", err)
	}
	establishTestStream(t, l, "stream-a")
	if err := l.EstablishSession(impl.SessionSpec{ID: "stream-a", MasterKeyID: "master-a"}); !errors.Is(err, impl.ErrDuplicateStream) {
		t.Fatalf("duplicate stream error = %v, want ErrDuplicateStream", err)
	}
	if _, err := l.SendPacket("stream-missing", 10); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("unknown stream error = %v, want ErrUnknownStream", err)
	}
}

func TestEstablishSessionEnforcesStreamBudget(t *testing.T) {
	cfg := testLadderConfig()
	cfg.MaxStreams = 2
	l := impl.NewSrtpKeyLadder(cfg)
	establishTestStream(t, l, "stream-a")
	establishTestStream(t, l, "stream-b")
	if err := l.EstablishSession(impl.SessionSpec{ID: "stream-c", MasterKeyID: "master-c"}); !errors.Is(err, impl.ErrStreamBudget) {
		t.Fatalf("stream budget error = %v, want ErrStreamBudget", err)
	}
}

func TestDeriveSessionKeyRequiresStream(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	if err := l.DeriveSessionKey("stream-missing", 1, 10); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("unknown stream derive error = %v, want ErrUnknownStream", err)
	}
	establishTestStream(t, l, "stream-a")
	if err := l.DeriveSessionKey("stream-a", 0, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero epoch error = %v, want ErrInvalidArgument", err)
	}
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	epochs := l.Epochs("stream-a")
	if len(epochs) != 1 || epochs[0].Epoch != 1 {
		t.Fatalf("epochs = %+v, want one epoch 1", epochs)
	}
	if err := l.DeriveSessionKey("stream-a", 1, 11); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("repeated epoch error = %v, want ErrEpochStale", err)
	}
}

func TestSendPacketAdvancesIndex(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	first, err := l.SendPacket("stream-a", 11)
	if err != nil {
		t.Fatalf("first SendPacket failed: %v", err)
	}
	if first.Index != 1 || first.Seq != 1 || first.Epoch != 1 {
		t.Fatalf("first packet = %+v, want index 1 seq 1 epoch 1", first)
	}
	second, err := l.SendPacket("stream-a", 12)
	if err != nil {
		t.Fatalf("second SendPacket failed: %v", err)
	}
	if second.Index != 2 || second.Seq != 2 {
		t.Fatalf("second packet = %+v, want index 2 seq 2", second)
	}
	if stats := l.Stats("stream-a"); stats.Sent != 2 {
		t.Fatalf("sent counter = %d, want 2", stats.Sent)
	}
}

func TestSendPacketRequiresDerivedKey(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	if _, err := l.SendPacket("stream-a", 11); !errors.Is(err, impl.ErrKeyNotReady) {
		t.Fatalf("send before derive error = %v, want ErrKeyNotReady", err)
	}
	deriveTestEpoch(t, l, "stream-a", 1, 12)
	if _, err := l.SendPacket("stream-a", 13); err != nil {
		t.Fatalf("send after derive failed: %v", err)
	}
}

func TestReceivePacketAcceptsAuthenticTag(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	tag, err := l.ExpectedTag("stream-a", 1, 7)
	if err != nil {
		t.Fatalf("ExpectedTag failed: %v", err)
	}
	result, err := l.ReceivePacket("stream-a", 7, tag, 1, 11)
	if err != nil {
		t.Fatalf("ReceivePacket failed: %v", err)
	}
	if !result.Accepted || result.Index != 7 || result.Highest != 7 || result.Reason != impl.ReasonAccepted {
		t.Fatalf("receive result = %+v, want accepted index 7", result)
	}
	if highest, ok := l.HighestIndex("stream-a"); !ok || highest != 7 {
		t.Fatalf("highest index = %d/%v, want 7/true", highest, ok)
	}
	if stats := l.Stats("stream-a"); stats.Accepted != 1 {
		t.Fatalf("accepted counter = %d, want 1", stats.Accepted)
	}
}

func TestReceivePacketRejectsBadTag(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	tag, err := l.ExpectedTag("stream-a", 1, 9)
	if err != nil {
		t.Fatalf("ExpectedTag failed: %v", err)
	}
	tampered := append([]byte(nil), tag...)
	tampered[len(tampered)-1] ^= 0xff
	result, err := l.ReceivePacket("stream-a", 9, tampered, 1, 11)
	if err != nil {
		t.Fatalf("ReceivePacket failed: %v", err)
	}
	if result.Accepted || result.Reason != impl.ReasonBadTag {
		t.Fatalf("tampered tag result = %+v, want bad-tag rejection", result)
	}
	if stats := l.Stats("stream-a"); stats.AuthFailures != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one authentication failure", stats)
	}
}

func TestReceivePacketRejectsDuplicateIndex(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	tag, err := l.ExpectedTag("stream-a", 1, 5)
	if err != nil {
		t.Fatalf("ExpectedTag failed: %v", err)
	}
	if result, err := l.ReceivePacket("stream-a", 5, tag, 1, 11); err != nil || !result.Accepted {
		t.Fatalf("first receive = %+v/%v, want accepted", result, err)
	}
	again, err := l.ReceivePacket("stream-a", 5, tag, 1, 12)
	if err != nil {
		t.Fatalf("duplicate receive failed: %v", err)
	}
	if again.Accepted || again.Reason != impl.ReasonReplay || again.Highest != 5 {
		t.Fatalf("duplicate result = %+v, want replay at highest 5", again)
	}
	if stats := l.Stats("stream-a"); stats.Replayed != 1 {
		t.Fatalf("replayed counter = %d, want 1", stats.Replayed)
	}
}

func TestReceivePacketDropsLateOutsideWindow(t *testing.T) {
	cfg := testLadderConfig()
	cfg.WindowSize = 4
	l := impl.NewSrtpKeyLadder(cfg)
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	tag, err := l.ExpectedTag("stream-a", 1, 100)
	if err != nil {
		t.Fatalf("ExpectedTag failed: %v", err)
	}
	if result, err := l.ReceivePacket("stream-a", 100, tag, 1, 11); err != nil || !result.Accepted {
		t.Fatalf("high receive = %+v/%v, want accepted", result, err)
	}
	lateTag, err := l.ExpectedTag("stream-a", 1, 50)
	if err != nil {
		t.Fatalf("ExpectedTag failed: %v", err)
	}
	late, err := l.ReceivePacket("stream-a", 50, lateTag, 1, 12)
	if err != nil {
		t.Fatalf("late receive failed: %v", err)
	}
	if late.Accepted || late.Reason != impl.ReasonLate || late.Highest != 100 {
		t.Fatalf("late result = %+v, want late rejection at highest 100", late)
	}
	if highest, _ := l.HighestIndex("stream-a"); highest != 100 {
		t.Fatalf("highest after late packet = %d, want 100", highest)
	}
	if stats := l.Stats("stream-a"); stats.Late != 1 {
		t.Fatalf("late counter = %d, want 1", stats.Late)
	}
}

func TestReceivePacketRejectsShortTag(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	if _, err := l.ReceivePacket("stream-a", 3, []byte{1, 2, 3}, 1, 11); !errors.Is(err, impl.ErrTagLength) {
		t.Fatalf("short tag error = %v, want ErrTagLength", err)
	}
	if _, err := l.ReceivePacket("stream-a", 3, make([]byte, 10), 1, 11); err != nil {
		t.Fatalf("full length tag returned error: %v", err)
	}
}

func TestMaybeRekeyAfterPacketBudget(t *testing.T) {
	cfg := testLadderConfig()
	cfg.MaxPacketsPerKey = 3
	l := impl.NewSrtpKeyLadder(cfg)
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	for i := 0; i < 3; i++ {
		if _, err := l.SendPacket("stream-a", 11+int64(i)); err != nil {
			t.Fatalf("SendPacket %d failed: %v", i, err)
		}
	}
	rekeyed, err := l.MaybeRekey("stream-a", 20)
	if err != nil {
		t.Fatalf("MaybeRekey failed: %v", err)
	}
	if !rekeyed {
		t.Fatal("packet budget reached but stream did not rekey")
	}
	epochs := l.Epochs("stream-a")
	if len(epochs) != 2 {
		t.Fatalf("epochs = %+v, want two epochs", epochs)
	}
	if stats := l.Stats("stream-a"); stats.Rekeyed != 1 {
		t.Fatalf("rekey counter = %d, want 1", stats.Rekeyed)
	}
	again, err := l.MaybeRekey("stream-a", 21)
	if err != nil {
		t.Fatalf("second MaybeRekey failed: %v", err)
	}
	if again {
		t.Fatal("fresh epoch rekeyed without reaching a budget")
	}
}

func TestMaybeRekeyBeforePacketBudget(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	if _, err := l.SendPacket("stream-a", 11); err != nil {
		t.Fatalf("SendPacket failed: %v", err)
	}
	rekeyed, err := l.MaybeRekey("stream-a", 12)
	if err != nil {
		t.Fatalf("MaybeRekey failed: %v", err)
	}
	if rekeyed {
		t.Fatal("stream rekeyed before reaching the packet budget")
	}
	if len(l.Epochs("stream-a")) != 1 {
		t.Fatal("epoch list changed without a rekey")
	}
}

func TestAuthFailureBudgetStopsStream(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	for i := 0; i < 2; i++ {
		if _, err := l.ReceivePacket("stream-a", uint16(i+1), make([]byte, 10), 1, 11); err != nil {
			t.Fatalf("bad tag %d returned error: %v", i+1, err)
		}
	}
	if !l.Stopped("stream-a") {
		t.Fatal("stream not stopped after reaching the authentication failure budget")
	}
	if _, err := l.ReceivePacket("stream-a", 5, make([]byte, 10), 1, 12); !errors.Is(err, impl.ErrStreamStopped) {
		t.Fatalf("stopped stream error = %v, want ErrStreamStopped", err)
	}
	if stats := l.Stats("stream-a"); stats.Stopped != 1 || stats.AuthFailures != 2 {
		t.Fatalf("stats = %+v, want stopped with two failures", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	l := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, l, "stream-a")
	deriveTestEpoch(t, l, "stream-a", 1, 10)
	if _, err := l.SendPacket("stream-a", 11); err != nil {
		t.Fatalf("SendPacket failed: %v", err)
	}
	tag, err := l.ExpectedTag("stream-a", 1, 3)
	if err != nil {
		t.Fatalf("ExpectedTag failed: %v", err)
	}
	if result, err := l.ReceivePacket("stream-a", 3, tag, 1, 12); err != nil || !result.Accepted {
		t.Fatalf("receive = %+v/%v, want accepted", result, err)
	}
	snap, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSrtpKeyLadder(testLadderConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	highest, ok := restored.HighestIndex("stream-a")
	if !ok || highest != 3 {
		t.Fatalf("restored highest = %d/%v, want 3/true", highest, ok)
	}
	if got := restored.Stats("stream-a"); got != l.Stats("stream-a") {
		t.Fatalf("restored stats = %+v, want %+v", got, l.Stats("stream-a"))
	}
	if len(restored.Epochs("stream-a")) != 1 {
		t.Fatalf("restored epochs = %+v, want one epoch", restored.Epochs("stream-a"))
	}
}

func TestRestoreRejectsMalformedAndEpochMismatch(t *testing.T) {
	source := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, source, "stream-a")
	deriveTestEpoch(t, source, "stream-a", 1, 10)
	snap, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	target := impl.NewSrtpKeyLadder(testLadderConfig())
	establishTestStream(t, target, "stream-a")
	deriveTestEpoch(t, target, "stream-a", 3, 20)
	if err := target.Restore(snap); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("epoch mismatch error = %v, want ErrEpochMismatch", err)
	}
	if err := target.Restore([]byte("x")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}
