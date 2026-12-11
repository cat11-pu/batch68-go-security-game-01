package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch69-go-infra-signature-replay-window"
)

func TestConcurrentSameSequenceOnlyAcceptsOnce(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	signature := signTest(t, w, "peer-a", 1, 10, 1000)

	const workers = 32
	var accepted int32
	var replays int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			_, err := w.Verify("peer-a", 1, 10, 1000, signature)
			switch {
			case err == nil:
				atomic.AddInt32(&accepted, 1)
			case errors.Is(err, impl.ErrSequenceReplay):
				atomic.AddInt32(&replays, 1)
			default:
				t.Errorf("unexpected verify error: %v", err)
			}
		}()
	}
	wg.Wait()
	if accepted != 1 || replays != workers-1 {
		t.Fatalf("accepted=%d replays=%d, want 1 and %d", accepted, replays, workers-1)
	}
	if got := w.AcceptCount("peer-a"); got != 1 {
		t.Fatalf("AcceptCount = %d, want 1", got)
	}
}

func TestWindowSlideAcrossWordsAndRotation(t *testing.T) {
	cfg := testWindowLimits()
	cfg.WindowWidth = 256
	cfg.MaxCompareWords = 4
	w := impl.NewReplayWindowLedger(cfg)
	openTestSession(t, w, "peer-a", 1, 130)
	establishTestSession(t, w, "peer-a", 1)
	for _, seq := range []int64{1, 2, 70, 130} {
		if _, err := w.Verify("peer-a", 1, seq, 1000, signTest(t, w, "peer-a", 1, seq, 1000)); err != nil {
			t.Fatalf("accept seq %d: %v", seq, err)
		}
	}
	if _, err := w.Verify("peer-a", 1, 200, 1000, signTest(t, w, "peer-a", 1, 200, 1000)); err != nil {
		t.Fatalf("accept seq 200: %v", err)
	}
	if got := w.WindowStart("peer-a"); got != 71 {
		t.Fatalf("WindowStart = %d, want 71", got)
	}
	if _, err := w.Verify("peer-a", 1, 70, 1000, signTest(t, w, "peer-a", 1, 70, 1000)); !errors.Is(err, impl.ErrSequenceTooOld) {
		t.Fatalf("seq 70 = %v, want ErrSequenceTooOld", err)
	}
	if _, err := w.Verify("peer-a", 1, 130, 1000, signTest(t, w, "peer-a", 1, 130, 1000)); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("seq 130 = %v, want ErrSequenceReplay", err)
	}
	if !w.Seen("peer-a", 130) || w.Seen("peer-a", 70) {
		t.Fatalf("window bits are inconsistent after slide")
	}

	if _, err := w.OfferEpoch("peer-a", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AcceptEpoch("peer-a", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Verify("peer-a", 2, 130, 1000, signTest(t, w, "peer-a", 2, 130, 1000)); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("sequence from the previous epoch was accepted again: %v", err)
	}
}

func TestExportLoadKeepsEpochAndSlide(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 8)
	establishTestSession(t, w, "peer-a", 1)
	if _, err := w.Verify("peer-a", 1, 20, 1000, signTest(t, w, "peer-a", 1, 20, 1000)); err != nil {
		t.Fatal(err)
	}
	old := signTest(t, w, "peer-a", 1, 17, 1000)
	if _, err := w.OfferEpoch("peer-a", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AcceptEpoch("peer-a", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Verify("peer-a", 2, 21, 1000, signTest(t, w, "peer-a", 2, 21, 1000)); err != nil {
		t.Fatal(err)
	}
	data, err := w.ExportWindow()
	if err != nil {
		t.Fatal(err)
	}
	target := impl.NewReplayWindowLedger(impl.WindowLimits{MaxSessions: 1, WindowWidth: 1, MaxEpochs: 1, MaxSkewMillis: 1, MaxCompareWords: 1})
	if err := target.LoadWindow(data); err != nil {
		t.Fatal(err)
	}
	if _, err := target.Verify("peer-a", 1, 17, 1000, old); !errors.Is(err, impl.ErrEpochRetired) {
		t.Fatalf("retired epoch after load = %v, want ErrEpochRetired", err)
	}
	if _, err := target.Verify("peer-a", 2, 10, 1000, signTest(t, target, "peer-a", 2, 10, 1000)); !errors.Is(err, impl.ErrSequenceTooOld) {
		t.Fatalf("old sequence after load = %v, want ErrSequenceTooOld", err)
	}
	if _, err := target.Verify("peer-a", 2, 20, 1000, signTest(t, target, "peer-a", 2, 20, 1000)); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("accepted sequence after load = %v, want ErrSequenceReplay", err)
	}
	if !target.Seen("peer-a", 20) || !target.Seen("peer-a", 21) || target.Seen("peer-a", 17) {
		t.Fatal("loaded window lost its occupied positions")
	}
}
