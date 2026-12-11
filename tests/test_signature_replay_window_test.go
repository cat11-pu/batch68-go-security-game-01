package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-signature-replay-window"
)

func testWindowLimits() impl.WindowLimits {
	return impl.WindowLimits{
		MaxSessions:     8,
		WindowWidth:     64,
		MaxEpochs:       4,
		MaxSkewMillis:   30000,
		MaxCompareWords: 4,
	}
}

func openTestSession(t *testing.T, w *impl.ReplayWindowLedger, peer string, epoch uint64, width int) impl.SessionView {
	t.Helper()
	view, err := w.OpenSession(peer, epoch, width)
	if err != nil {
		t.Fatalf("OpenSession(%q, %d, %d): %v", peer, epoch, width, err)
	}
	return view
}

func establishTestSession(t *testing.T, w *impl.ReplayWindowLedger, peer string, epoch uint64) impl.SessionView {
	t.Helper()
	if _, err := w.AcceptEpoch(peer, epoch); err != nil {
		t.Fatalf("AcceptEpoch(%q, %d): %v", peer, epoch, err)
	}
	view, err := w.Establish(peer)
	if err != nil {
		t.Fatalf("Establish(%q): %v", peer, err)
	}
	return view
}

func signTest(t *testing.T, w *impl.ReplayWindowLedger, peer string, epoch uint64, seq, timestampMillis int64) string {
	t.Helper()
	signature, err := w.Sign(peer, epoch, seq, timestampMillis)
	if err != nil {
		t.Fatalf("Sign(%q, %d, %d, %d): %v", peer, epoch, seq, timestampMillis, err)
	}
	return signature
}

func TestRebindAdoptsWindowLimits(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	next := impl.WindowLimits{
		MaxSessions:     16,
		WindowWidth:     128,
		MaxEpochs:       8,
		MaxSkewMillis:   60000,
		MaxCompareWords: 8,
	}
	if err := w.Rebind(next); err != nil {
		t.Fatalf("Rebind: %v", err)
	}
	if got := w.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	bad := next
	bad.MaxCompareWords = 0
	if err := w.Rebind(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Rebind with a zero word budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Limits(); got != next {
		t.Fatalf("Limits() after a rejected Rebind = %+v, want the previous bounds %+v", got, next)
	}
}

func TestOpenSessionStartsOpened(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	view := openTestSession(t, w, "peer-a", 1, 64)
	if view.Peer != "peer-a" || view.State != impl.SessionOpened || view.Epoch != 1 || view.Width != 64 {
		t.Fatalf("OpenSession = %+v, want an opened 64-wide session at epoch 1", view)
	}
	if view.HighestSeq != 0 || view.WindowStart != 0 || view.Accepted != 0 || view.Replays != 0 {
		t.Fatalf("OpenSession = %+v, want an empty window", view)
	}
	stored, ok := w.Session("peer-a")
	if !ok || stored != view {
		t.Fatalf("Session = %+v/%v, want the opened session", stored, ok)
	}
	epoch, ok := w.EpochOf("peer-a")
	if !ok || epoch.Epoch != 1 || epoch.State != impl.EpochOffered {
		t.Fatalf("EpochOf = %+v/%v, want the offered epoch 1", epoch, ok)
	}
	if list := w.Sessions(); len(list) != 1 || list[0] != "peer-a" {
		t.Fatalf("Sessions() = %+v, want the opened peer", list)
	}
	if got := w.HighestSeq("peer-a"); got != 0 {
		t.Fatalf("HighestSeq = %d, want 0", got)
	}
	if got := w.WindowStart("peer-a"); got != 0 {
		t.Fatalf("WindowStart = %d, want 0", got)
	}
}

func TestEstablishAndAcceptEpoch(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	if _, err := w.Establish("peer-a"); !errors.Is(err, impl.ErrEpochNotAccepted) {
		t.Fatalf("Establish before an accepted epoch = %v, want ErrEpochNotAccepted", err)
	}
	accepted, err := w.AcceptEpoch("peer-a", 1)
	if err != nil {
		t.Fatalf("AcceptEpoch: %v", err)
	}
	if accepted.Peer != "peer-a" || accepted.Epoch != 1 || accepted.State != impl.EpochAccepted {
		t.Fatalf("AcceptEpoch = %+v, want epoch 1 accepted", accepted)
	}
	established, err := w.Establish("peer-a")
	if err != nil {
		t.Fatalf("Establish: %v", err)
	}
	if established.State != impl.SessionEstablished || established.Epoch != 1 {
		t.Fatalf("Establish = %+v, want an established session at epoch 1", established)
	}
	if _, err := w.OfferEpoch("peer-a", 2); err != nil {
		t.Fatalf("OfferEpoch: %v", err)
	}
	if _, err := w.AcceptEpoch("peer-a", 2); err != nil {
		t.Fatalf("AcceptEpoch 2: %v", err)
	}
	current, ok := w.EpochOf("peer-a")
	if !ok || current.Epoch != 2 || current.State != impl.EpochAccepted {
		t.Fatalf("EpochOf = %+v/%v, want epoch 2 accepted", current, ok)
	}
	retired, err := w.RetireEpoch("peer-a", 2)
	if err != nil {
		t.Fatalf("RetireEpoch: %v", err)
	}
	if retired.Epoch != 2 || retired.State != impl.EpochRetired {
		t.Fatalf("RetireEpoch = %+v, want epoch 2 retired", retired)
	}
}

func TestVerifyAcceptsSlidingSequences(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 8)
	establishTestSession(t, w, "peer-a", 1)
	first, err := w.Verify("peer-a", 1, 1, 1000, signTest(t, w, "peer-a", 1, 1, 1000))
	if err != nil {
		t.Fatalf("Verify first request: %v", err)
	}
	if !first.Accepted || first.Reason != impl.ReasonAccepted || first.HighestSeq != 1 || first.WindowStart != 1 {
		t.Fatalf("first acceptance = %+v, want sequence 1 accepted", first)
	}
	if first.Compared <= 0 || first.Compared > 4 {
		t.Fatalf("first acceptance compared %d words, want 1..4", first.Compared)
	}
	second, err := w.Verify("peer-a", 1, 2, 1100, signTest(t, w, "peer-a", 1, 2, 1100))
	if err != nil || !second.Accepted || second.HighestSeq != 2 {
		t.Fatalf("second acceptance = %+v/%v, want highest sequence 2", second, err)
	}
	fifth, err := w.Verify("peer-a", 1, 5, 1300, signTest(t, w, "peer-a", 1, 5, 1300))
	if err != nil || !fifth.Accepted || fifth.HighestSeq != 5 {
		t.Fatalf("fifth acceptance = %+v/%v, want highest sequence 5", fifth, err)
	}
	if !w.Seen("peer-a", 5) {
		t.Fatal("Seen reports false for the accepted sequence 5")
	}
	if w.Seen("peer-a", 3) {
		t.Fatal("Seen reports true for the never accepted sequence 3")
	}
	if got := w.AcceptCount("peer-a"); got != 3 {
		t.Fatalf("AcceptCount = %d, want 3", got)
	}
	if got := w.CompareWords("peer-a"); got <= 0 || got > 4 {
		t.Fatalf("CompareWords = %d, want 1..4", got)
	}
}

func TestVerifySignedReportsAcceptance(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	req := impl.SignedRequest{
		Peer:            "peer-a",
		Epoch:           1,
		Seq:             10,
		TimestampMillis: 5000,
		Signature:       signTest(t, w, "peer-a", 1, 10, 5000),
	}
	view, err := w.VerifySigned(req)
	if err != nil {
		t.Fatalf("VerifySigned: %v", err)
	}
	if !view.Accepted || view.Peer != "peer-a" || view.Epoch != 1 || view.Seq != 10 {
		t.Fatalf("VerifySigned = %+v, want sequence 10 accepted", view)
	}
	if view.HighestSeq != 10 || view.Reason != impl.ReasonAccepted {
		t.Fatalf("VerifySigned = %+v, want highest sequence 10", view)
	}
	next, err := w.Verify("peer-a", 1, 11, 5100, signTest(t, w, "peer-a", 1, 11, 5100))
	if err != nil || !next.Accepted || next.HighestSeq != 11 {
		t.Fatalf("Verify after VerifySigned = %+v/%v, want highest sequence 11", next, err)
	}
	if got := w.AcceptCount("peer-a"); got != 2 {
		t.Fatalf("AcceptCount = %d, want 2", got)
	}
}

func TestVerifyRejectsReplayInsideWindow(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	signature := signTest(t, w, "peer-a", 1, 10, 1000)
	if _, err := w.Verify("peer-a", 1, 10, 1000, signature); err != nil {
		t.Fatalf("Verify first request: %v", err)
	}
	if _, err := w.Verify("peer-a", 1, 10, 1000, signature); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("same sequence and timestamp = %v, want ErrSequenceReplay", err)
	}
	if _, err := w.Verify("peer-a", 1, 10, 1200, signTest(t, w, "peer-a", 1, 10, 1200)); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("same sequence with a fresh signature = %v, want ErrSequenceReplay", err)
	}
	if got := w.AcceptCount("peer-a"); got != 1 {
		t.Fatalf("AcceptCount = %d, want 1", got)
	}
	if got := w.ReplayCount("peer-a"); got != 2 {
		t.Fatalf("ReplayCount = %d, want 2", got)
	}
	if stats := w.Stats(); stats.Accepted != 1 || stats.ReplayRejects != 2 {
		t.Fatalf("Stats() = %+v, want one acceptance and two replay rejections", stats)
	}
}

func TestVerifyRejectsSequenceBelowWindow(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 4)
	establishTestSession(t, w, "peer-a", 1)
	if _, err := w.Verify("peer-a", 1, 20, 1000, signTest(t, w, "peer-a", 1, 20, 1000)); err != nil {
		t.Fatalf("Verify sequence 20: %v", err)
	}
	if got := w.WindowStart("peer-a"); got != 17 {
		t.Fatalf("WindowStart = %d, want 17 for the width-four window", got)
	}
	if _, err := w.Verify("peer-a", 1, 16, 1050, signTest(t, w, "peer-a", 1, 16, 1050)); !errors.Is(err, impl.ErrSequenceTooOld) {
		t.Fatalf("sequence 16 = %v, want ErrSequenceTooOld", err)
	}
	if _, err := w.Verify("peer-a", 1, 17, 1100, signTest(t, w, "peer-a", 1, 17, 1100)); err != nil {
		t.Fatalf("sequence 17: %v", err)
	}
	if _, err := w.Verify("peer-a", 1, 18, 1200, signTest(t, w, "peer-a", 1, 18, 1200)); err != nil {
		t.Fatalf("sequence 18: %v", err)
	}
	if _, err := w.Verify("peer-a", 1, 21, 1300, signTest(t, w, "peer-a", 1, 21, 1300)); err != nil {
		t.Fatalf("sequence 21: %v", err)
	}
	if got := w.WindowStart("peer-a"); got != 18 {
		t.Fatalf("WindowStart = %d, want 18 after the window slid", got)
	}
	if _, err := w.Verify("peer-a", 1, 17, 1400, signTest(t, w, "peer-a", 1, 17, 1400)); !errors.Is(err, impl.ErrSequenceTooOld) {
		t.Fatalf("sequence 17 after the slide = %v, want ErrSequenceTooOld", err)
	}
}

func TestVerifyRejectsRetiredEpochAndSkew(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	oldSignature := signTest(t, w, "peer-a", 1, 1, 1000)
	if _, err := w.OfferEpoch("peer-a", 2); err != nil {
		t.Fatalf("OfferEpoch: %v", err)
	}
	if _, err := w.AcceptEpoch("peer-a", 2); err != nil {
		t.Fatalf("AcceptEpoch: %v", err)
	}
	if _, err := w.Verify("peer-a", 1, 1, 1000, oldSignature); !errors.Is(err, impl.ErrEpochRetired) {
		t.Fatalf("retired epoch signature = %v, want ErrEpochRetired", err)
	}
	if _, err := w.Verify("peer-a", 2, 1, 1000, signTest(t, w, "peer-a", 2, 1, 1000)); err != nil {
		t.Fatalf("current epoch signature: %v", err)
	}
	if _, err := w.Verify("peer-a", 2, 2, 1000+30001, signTest(t, w, "peer-a", 2, 2, 1000+30001)); !errors.Is(err, impl.ErrTimestampSkew) {
		t.Fatalf("timestamp beyond the skew = %v, want ErrTimestampSkew", err)
	}
	if _, err := w.Verify("peer-a", 2, 2, 1000-30001, signTest(t, w, "peer-a", 2, 2, 1000-30001)); !errors.Is(err, impl.ErrTimestampSkew) {
		t.Fatalf("timestamp before the skew = %v, want ErrTimestampSkew", err)
	}
	good := signTest(t, w, "peer-a", 2, 2, 1000)
	if _, err := w.Verify("peer-a", 2, 2, 1000, good); err != nil {
		t.Fatalf("in-skew sequence 2: %v", err)
	}
	if _, err := w.Verify("peer-a", 2, 3, 1000, good); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("signature of another sequence = %v, want ErrSignatureInvalid", err)
	}
}

func TestDrainSessionStopsAcceptance(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	openTestSession(t, w, "peer-b", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	if _, err := w.Drain("peer-b"); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("Drain on an opened session = %v, want ErrSessionState", err)
	}
	drained, err := w.Drain("peer-a")
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if drained.State != impl.SessionDraining {
		t.Fatalf("Drain = %+v, want a draining session", drained)
	}
	if _, err := w.Verify("peer-a", 1, 1, 1000, signTest(t, w, "peer-a", 1, 1, 1000)); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("Verify on a draining session = %v, want ErrSessionState", err)
	}
	closed, err := w.CloseSession("peer-a")
	if err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if closed.State != impl.SessionClosed {
		t.Fatalf("CloseSession = %+v, want a closed session", closed)
	}
	if _, err := w.Verify("peer-a", 1, 2, 1100, signTest(t, w, "peer-a", 1, 2, 1100)); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("Verify on a closed session = %v, want ErrSessionState", err)
	}
	if got := w.AcceptCount("peer-a"); got != 0 {
		t.Fatalf("AcceptCount = %d, want 0 for the drained session", got)
	}
}

func TestWindowWidthAndWordBudgetBounded(t *testing.T) {
	cfg := testWindowLimits()
	cfg.WindowWidth = 64
	cfg.MaxCompareWords = 4
	w := impl.NewReplayWindowLedger(cfg)
	if _, err := w.OpenSession("peer-wide", 1, 65); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("width over the limit = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.OpenSession("peer-zero", 1, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero width = %v, want ErrInvalidArgument", err)
	}
	openTestSession(t, w, "peer-a", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	view, err := w.Verify("peer-a", 1, 1, 1000, signTest(t, w, "peer-a", 1, 1, 1000))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if view.Compared <= 0 || view.Compared > 4 {
		t.Fatalf("Compared = %d, want 1..4 words", view.Compared)
	}
	if got := w.CompareWords("peer-a"); got <= 0 || got > 4 {
		t.Fatalf("CompareWords = %d, want 1..4", got)
	}
}

func TestSessionAndEpochCapsEnforced(t *testing.T) {
	cfg := testWindowLimits()
	cfg.MaxSessions = 2
	cfg.MaxEpochs = 2
	w := impl.NewReplayWindowLedger(cfg)
	openTestSession(t, w, "peer-a", 1, 64)
	openTestSession(t, w, "peer-b", 1, 64)
	if _, err := w.OpenSession("peer-c", 1, 64); !errors.Is(err, impl.ErrSessionCap) {
		t.Fatalf("session over the cap = %v, want ErrSessionCap", err)
	}
	if _, err := w.OpenSession("peer-a", 1, 64); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session = %v, want ErrSessionExists", err)
	}
	if _, err := w.OpenSession("", 1, 64); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty peer = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.OfferEpoch("peer-a", 2); err != nil {
		t.Fatalf("OfferEpoch 2: %v", err)
	}
	if _, err := w.OfferEpoch("peer-a", 3); !errors.Is(err, impl.ErrEpochCap) {
		t.Fatalf("epoch over the cap = %v, want ErrEpochCap", err)
	}
	if _, err := w.OfferEpoch("peer-a", 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("epoch that does not move forward = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.OfferEpoch("ghost", 1); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("epoch on an unknown peer = %v, want ErrSessionMissing", err)
	}
}

func TestExportWindowCarriesBitmapAndEpoch(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	if _, err := w.Verify("peer-a", 1, 10, 1000, signTest(t, w, "peer-a", 1, 10, 1000)); err != nil {
		t.Fatalf("Verify sequence 10: %v", err)
	}
	if _, err := w.Verify("peer-a", 1, 12, 1200, signTest(t, w, "peer-a", 1, 12, 1200)); err != nil {
		t.Fatalf("Verify sequence 12: %v", err)
	}
	data, err := w.ExportWindow()
	if err != nil {
		t.Fatalf("ExportWindow: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportWindow returned an empty payload")
	}

	target := impl.NewReplayWindowLedger(impl.WindowLimits{
		MaxSessions:     1,
		WindowWidth:     1,
		MaxEpochs:       1,
		MaxSkewMillis:   1,
		MaxCompareWords: 1,
	})
	if err := target.LoadWindow(data); err != nil {
		t.Fatalf("LoadWindow: %v", err)
	}
	if got := target.Limits(); got != testWindowLimits() {
		t.Fatalf("Limits after load = %+v, want %+v", got, testWindowLimits())
	}
	session, ok := target.Session("peer-a")
	if !ok || session.State != impl.SessionEstablished || session.HighestSeq != 12 || session.Accepted != 2 {
		t.Fatalf("Session after load = %+v/%v, want the established window at sequence 12", session, ok)
	}
	if !target.Seen("peer-a", 10) || !target.Seen("peer-a", 12) {
		t.Fatal("accepted positions missing from the loaded bitmap")
	}
	if target.Seen("peer-a", 11) {
		t.Fatal("never accepted sequence 11 is marked in the loaded bitmap")
	}
	epoch, ok := target.EpochOf("peer-a")
	if !ok || epoch.Epoch != 1 || epoch.State != impl.EpochAccepted {
		t.Fatalf("EpochOf after load = %+v/%v, want accepted epoch 1", epoch, ok)
	}
	if got := target.CompareWords("peer-a"); got > 4 {
		t.Fatalf("CompareWords after load = %d, want at most 4", got)
	}
	if _, err := target.Verify("peer-a", 1, 11, 1100, signTest(t, target, "peer-a", 1, 11, 1100)); err != nil {
		t.Fatalf("Verify the hole after load: %v", err)
	}
	if got := target.AcceptCount("peer-a"); got != 3 {
		t.Fatalf("AcceptCount after load = %d, want 3", got)
	}
	if stats := target.Stats(); stats.Sessions != 1 || stats.Accepted != 3 {
		t.Fatalf("Stats after load = %+v, want one session with three acceptances", stats)
	}
}

func TestLoadWindowRejectsMalformedPayload(t *testing.T) {
	w := impl.NewReplayWindowLedger(testWindowLimits())
	openTestSession(t, w, "peer-a", 1, 64)
	establishTestSession(t, w, "peer-a", 1)
	if _, err := w.Verify("peer-a", 1, 10, 1000, signTest(t, w, "peer-a", 1, 10, 1000)); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	data, err := w.ExportWindow()
	if err != nil {
		t.Fatalf("ExportWindow: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-window-state"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := w.LoadWindow(payload); !errors.Is(err, impl.ErrBadWindowState) {
			t.Fatalf("LoadWindow(payload %d) = %v, want ErrBadWindowState", i, err)
		}
		session, ok := w.Session("peer-a")
		if !ok || session.State != impl.SessionEstablished || session.HighestSeq != 10 {
			t.Fatalf("session after rejected payload %d = %+v/%v, want it untouched", i, session, ok)
		}
		if !w.Seen("peer-a", 10) {
			t.Fatalf("rejected payload %d dropped the accepted position", i)
		}
	}
}

func TestConcurrentDifferentPeersVerifyIndependently(t *testing.T) {
	cfg := testWindowLimits()
	cfg.MaxSessions = 16
	w := impl.NewReplayWindowLedger(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		peer := fmt.Sprintf("peer-%02d", i)
		openTestSession(t, w, peer, 1, 64)
		establishTestSession(t, w, peer, 1)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(n int) {
			defer wg.Done()
			peer := fmt.Sprintf("peer-%02d", n)
			signature, err := w.Sign(peer, 1, 1, 1000)
			if err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = w.Verify(peer, 1, 1, 1000, signature)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("peer-%02d verify failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		if got := w.AcceptCount(fmt.Sprintf("peer-%02d", i)); got != 1 {
			t.Fatalf("peer-%02d accepted %d requests, want 1", i, got)
		}
	}
	if stats := w.Stats(); stats.Sessions != workers || stats.Accepted != workers {
		t.Fatalf("Stats() = %+v, want %d sessions with one acceptance each", stats, workers)
	}
}

func TestWideVerifyMeetsWindowBudget(t *testing.T) {
	const (
		sessions   = 40000
		perSession = 4
		wordBudget = 12
		probes     = 2000
	)
	cfg := impl.WindowLimits{
		MaxSessions:     sessions,
		WindowWidth:     512,
		MaxEpochs:       4,
		MaxSkewMillis:   120000,
		MaxCompareWords: wordBudget,
	}
	w := impl.NewReplayWindowLedger(cfg)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < sessions; i++ {
		peer := fmt.Sprintf("peer-%05d", i)
		if _, err := w.OpenSession(peer, 1, 512); err != nil {
			t.Fatalf("OpenSession(%q): %v", peer, err)
		}
		if _, err := w.AcceptEpoch(peer, 1); err != nil {
			t.Fatalf("AcceptEpoch(%q): %v", peer, err)
		}
		if _, err := w.Establish(peer); err != nil {
			t.Fatalf("Establish(%q): %v", peer, err)
		}
		for seq := 1; seq <= perSession; seq++ {
			timestamp := int64(1000 + seq)
			signature, err := w.Sign(peer, 1, int64(seq), timestamp)
			if err != nil {
				t.Fatalf("Sign(%q, %d): %v", peer, seq, err)
			}
			if _, err := w.Verify(peer, 1, int64(seq), timestamp, signature); err != nil {
				t.Fatalf("Verify(%q, %d): %v", peer, seq, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 36<<20 {
		t.Fatalf("%d sessions use %d bytes, want at most 36 MiB", sessions, used)
	}

	latencies := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		peer := fmt.Sprintf("peer-%05d", (i*7919)%sessions)
		seq := int64(perSession + 1 + i)
		timestamp := int64(1000 + perSession + 1)
		signature, err := w.Sign(peer, 1, seq, timestamp)
		if err != nil {
			t.Fatalf("Sign(%q, %d): %v", peer, seq, err)
		}
		start := time.Now()
		view, err := w.Verify(peer, 1, seq, timestamp, signature)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Verify(%q, %d): %v", peer, seq, err)
		}
		if view.Compared > wordBudget {
			t.Fatalf("Verify(%q, %d) compared %d words, want at most %d", peer, seq, view.Compared, wordBudget)
		}
		latencies = append(latencies, elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[len(latencies)*99/100-1]
	if p99 > 620*time.Microsecond {
		t.Fatalf("p99 verify = %v, want at most 620us", p99)
	}
}
