package task

import (
	"errors"
	"math"
	"math/rand"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-02"
)

func newReplayWindow(t *testing.T, windowSize, maxSessions int) *impl.IPsecESNReplayWindow {
	t.Helper()
	window := impl.NewIPsecESNReplayWindow(impl.ESNReplayConfig{WindowSize: windowSize, MaxSessions: maxSessions})
	if window == nil {
		t.Fatal("NewIPsecESNReplayWindow returned nil")
	}
	return window
}

func registerSession(t *testing.T, window *impl.IPsecESNReplayWindow, sessionID string, esn bool) {
	t.Helper()
	if err := window.RegisterSession(sessionID, esn); err != nil {
		t.Fatalf("RegisterSession(%q) failed: %v", sessionID, err)
	}
}

func receiveSeq(t *testing.T, window *impl.IPsecESNReplayWindow, sessionID string, seq uint64, want impl.ReplayVerdict) {
	t.Helper()
	got, err := window.Receive(sessionID, seq)
	if err != nil {
		t.Fatalf("Receive(%q, %d) failed: %v", sessionID, seq, err)
	}
	if got != want {
		t.Fatalf("Receive(%q, %d) = %v, want %v", sessionID, seq, got, want)
	}
}

func mustState(t *testing.T, window *impl.IPsecESNReplayWindow, sessionID string) impl.ESNReplayState {
	t.Helper()
	state, ok := window.State(sessionID)
	if !ok {
		t.Fatalf("State(%q) reports a missing session", sessionID)
	}
	return state
}

func equalSeqs(got, want []uint64) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestConfigAndRegisterSession(t *testing.T) {
	badConfigs := []impl.ESNReplayConfig{
		{WindowSize: 0, MaxSessions: 2},
		{WindowSize: impl.MaxReplayWindowBits + 1, MaxSessions: 2},
		{WindowSize: 8, MaxSessions: 0},
		{WindowSize: 8, MaxSessions: impl.MaxReplaySessions + 1},
	}
	for _, cfg := range badConfigs {
		invalid := impl.NewIPsecESNReplayWindow(cfg)
		if err := invalid.RegisterSession("c1", false); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("RegisterSession with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
		if stats := invalid.Stats(); stats.Sessions != 0 {
			t.Fatalf("invalid config %+v tracked %d sessions", cfg, stats.Sessions)
		}
	}
	window := newReplayWindow(t, 8, 2)
	cfg := window.Config()
	if cfg.WindowSize != 8 || cfg.MaxSessions != 2 {
		t.Fatalf("Config = %+v, want window 8 and session cap 2", cfg)
	}
	if err := window.RegisterSession("", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session id error = %v, want ErrInvalidRequest", err)
	}
	if err := window.RegisterSession("   ", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("whitespace session id error = %v, want ErrInvalidRequest", err)
	}
	registerSession(t, window, "c1", true)
	state := mustState(t, window, "c1")
	if state.SessionID != "c1" || !state.ESN || state.KeyEpoch != 1 || state.MaxSeq != 0 || state.WindowSize != 8 {
		t.Fatalf("fresh state = %+v, want c1/ESN/epoch 1/window 8", state)
	}
	if len(state.SeenSeqs) != 0 || state.Accepted != 0 || state.Rotations != 0 {
		t.Fatalf("fresh state counters = %+v, want an empty window", state)
	}
	if err := window.RegisterSession("c1", false); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	if _, ok := window.State("ghost"); ok {
		t.Fatal("State reported an unregistered session")
	}
	if stats := window.Stats(); stats.Sessions != 1 {
		t.Fatalf("stats sessions = %d, want 1", stats.Sessions)
	}
}

func TestSessionLimitExactBoundary(t *testing.T) {
	window := newReplayWindow(t, 8, 3)
	for _, sessionID := range []string{"s1", "s2", "s3"} {
		registerSession(t, window, sessionID, false)
	}
	if err := window.RegisterSession("s4", false); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("fourth session error = %v, want ErrSessionLimit", err)
	}
	if stats := window.Stats(); stats.Sessions != 3 {
		t.Fatalf("stats sessions = %d, want 3", stats.Sessions)
	}
	if err := window.RemoveSession("s2"); err != nil {
		t.Fatalf("RemoveSession(s2) failed: %v", err)
	}
	if _, ok := window.State("s2"); ok {
		t.Fatal("removed session is still visible")
	}
	registerSession(t, window, "s4", false)
	if got := window.Sessions(); !equalStrings(got, []string{"s1", "s3", "s4"}) {
		t.Fatalf("Sessions = %v, want sorted s1 s3 s4", got)
	}
	if err := window.RemoveSession("s2"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("second removal error = %v, want ErrSessionUnknown", err)
	}
	if err := window.RemoveSession(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank removal error = %v, want ErrInvalidRequest", err)
	}
	if stats := window.Stats(); stats.Sessions != 3 {
		t.Fatalf("stats sessions after churn = %d, want 3", stats.Sessions)
	}
}

func TestReceiveAcceptAndDuplicate(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", false)
	receiveSeq(t, window, "c1", 1, impl.VerdictAccept)
	state := mustState(t, window, "c1")
	if state.MaxSeq != 1 || !equalSeqs(state.SeenSeqs, []uint64{1}) || state.Accepted != 1 || state.Duplicates != 0 {
		t.Fatalf("state after first accept = %+v", state)
	}
	receiveSeq(t, window, "c1", 1, impl.VerdictDuplicate)
	state = mustState(t, window, "c1")
	if state.MaxSeq != 1 || !equalSeqs(state.SeenSeqs, []uint64{1}) || state.Accepted != 1 || state.Duplicates != 1 {
		t.Fatalf("state after duplicate = %+v", state)
	}
	receiveSeq(t, window, "c1", 2, impl.VerdictAccept)
	state = mustState(t, window, "c1")
	if state.MaxSeq != 2 || !equalSeqs(state.SeenSeqs, []uint64{1, 2}) || state.Accepted != 2 || state.Duplicates != 1 {
		t.Fatalf("state after second accept = %+v", state)
	}
	stats := window.Stats()
	if stats.Accepted != 2 || stats.Duplicates != 1 || stats.Stale != 0 {
		t.Fatalf("stats = %+v, want 2 accepted and 1 duplicate", stats)
	}
}

func TestStaleBelowWindow(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", false)
	receiveSeq(t, window, "c1", 10, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 2, impl.VerdictStale)
	state := mustState(t, window, "c1")
	if state.MaxSeq != 10 || !equalSeqs(state.SeenSeqs, []uint64{10}) || state.Stale != 1 {
		t.Fatalf("state after stale sample = %+v", state)
	}
	receiveSeq(t, window, "c1", 3, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 3, impl.VerdictDuplicate)
	receiveSeq(t, window, "c1", 10, impl.VerdictDuplicate)
	state = mustState(t, window, "c1")
	if state.MaxSeq != 10 || !equalSeqs(state.SeenSeqs, []uint64{3, 10}) {
		t.Fatalf("window contents = %+v, want 3 and 10", state)
	}
	if state.Accepted != 2 || state.Duplicates != 2 || state.Stale != 1 {
		t.Fatalf("session counters = %+v, want 2/2/1", state)
	}
}

func TestOutOfOrderWithinWindow(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", false)
	receiveSeq(t, window, "c1", 10, impl.VerdictAccept)
	for _, seq := range []uint64{5, 7, 9} {
		receiveSeq(t, window, "c1", seq, impl.VerdictAccept)
	}
	state := mustState(t, window, "c1")
	if state.MaxSeq != 10 || !equalSeqs(state.SeenSeqs, []uint64{5, 7, 9, 10}) || state.Accepted != 4 {
		t.Fatalf("out-of-order state = %+v", state)
	}
	for _, seq := range []uint64{5, 7, 9} {
		receiveSeq(t, window, "c1", seq, impl.VerdictDuplicate)
	}
	state = mustState(t, window, "c1")
	if state.Accepted != 4 || state.Duplicates != 3 {
		t.Fatalf("counters after duplicates = %+v, want 4 accepted and 3 duplicate", state)
	}
	receiveSeq(t, window, "c1", 11, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 5, impl.VerdictDuplicate)
	receiveSeq(t, window, "c1", 4, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 3, impl.VerdictStale)
	state = mustState(t, window, "c1")
	if state.MaxSeq != 11 || !equalSeqs(state.SeenSeqs, []uint64{4, 5, 7, 9, 10, 11}) {
		t.Fatalf("slid window = %+v, want 4..11 seen subset", state)
	}
	if state.Accepted != 6 || state.Duplicates != 4 || state.Stale != 1 {
		t.Fatalf("final counters = %+v, want 6/4/1", state)
	}
}

func TestForwardJumpClearsWindow(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", false)
	receiveSeq(t, window, "c1", 10, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 100, impl.VerdictAccept)
	state := mustState(t, window, "c1")
	if state.MaxSeq != 100 || !equalSeqs(state.SeenSeqs, []uint64{100}) {
		t.Fatalf("state after forward jump = %+v, want only 100 visible", state)
	}
	receiveSeq(t, window, "c1", 10, impl.VerdictStale)
	receiveSeq(t, window, "c1", 93, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 92, impl.VerdictStale)
	receiveSeq(t, window, "c1", 99, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 100, impl.VerdictDuplicate)
	state = mustState(t, window, "c1")
	if state.MaxSeq != 100 || !equalSeqs(state.SeenSeqs, []uint64{93, 99, 100}) {
		t.Fatalf("window after edge samples = %+v, want 93 99 100", state)
	}
	if state.Accepted != 4 || state.Duplicates != 1 || state.Stale != 2 {
		t.Fatalf("counters = %+v, want 4/1/2", state)
	}
}

func TestInvalidWireSequenceBounds(t *testing.T) {
	window := newReplayWindow(t, 16, 2)
	registerSession(t, window, "c32", false)
	if _, err := window.Receive("c32", 0); !errors.Is(err, impl.ErrInvalidSequence) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidSequence", err)
	}
	if _, err := window.Receive("c32", uint64(1)<<32); !errors.Is(err, impl.ErrInvalidSequence) {
		t.Fatalf("32-bit overflow error = %v, want ErrInvalidSequence", err)
	}
	state := mustState(t, window, "c32")
	if state.MaxSeq != 0 || state.Accepted != 0 {
		t.Fatalf("rejected sequences changed state: %+v", state)
	}
	receiveSeq(t, window, "c32", math.MaxUint32, impl.VerdictAccept)
	registerSession(t, window, "c64", true)
	receiveSeq(t, window, "c64", uint64(1)<<32, impl.VerdictAccept)
	receiveSeq(t, window, "c64", uint64(1)<<40, impl.VerdictAccept)
	if got := impl.MaxWireSequence(false); got != math.MaxUint32 {
		t.Fatalf("MaxWireSequence(false) = %d, want %d", got, uint64(math.MaxUint32))
	}
	if got := impl.MaxWireSequence(true); got != math.MaxUint64 {
		t.Fatalf("MaxWireSequence(true) = %d, want %d", got, uint64(math.MaxUint64))
	}
	if got := impl.CombineESN(0x12345678, 0x9ABCDEF0); got != 0x123456789ABCDEF0 {
		t.Fatalf("CombineESN = %#x, want 0x123456789ABCDEF0", got)
	}
	high, low := impl.SplitESN(0x123456789ABCDEF0)
	if high != 0x12345678 || low != 0x9ABCDEF0 {
		t.Fatalf("SplitESN = %#x/%#x, want 0x12345678/0x9ABCDEF0", high, low)
	}
}

func TestSequenceWraparound32Bit(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", false)
	receiveSeq(t, window, "c1", 0xFFFFFFFE, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 0xFFFFFFFF, impl.VerdictAccept)
	state := mustState(t, window, "c1")
	if state.MaxSeq != 0xFFFFFFFF || !equalSeqs(state.SeenSeqs, []uint64{0xFFFFFFFE, 0xFFFFFFFF}) {
		t.Fatalf("pre-wrap state = %+v", state)
	}
	const wrapped uint64 = (uint64(1) << 32) + 2
	receiveSeq(t, window, "c1", 2, impl.VerdictAccept)
	state = mustState(t, window, "c1")
	if state.MaxSeq != wrapped || !equalSeqs(state.SeenSeqs, []uint64{0xFFFFFFFE, 0xFFFFFFFF, wrapped}) {
		t.Fatalf("post-wrap state = %+v, want extended max %d", state, wrapped)
	}
	receiveSeq(t, window, "c1", 2, impl.VerdictDuplicate)
	receiveSeq(t, window, "c1", 0xFFFFFFFE, impl.VerdictDuplicate)
	receiveSeq(t, window, "c1", 0xFFFFFFF0, impl.VerdictStale)
	receiveSeq(t, window, "c1", 0xFFFFFFFB, impl.VerdictAccept)
	state = mustState(t, window, "c1")
	if state.MaxSeq != wrapped || !equalSeqs(state.SeenSeqs, []uint64{0xFFFFFFFB, 0xFFFFFFFE, 0xFFFFFFFF, wrapped}) {
		t.Fatalf("wrap window = %+v, want pre-wrap boundary plus post-wrap refs", state)
	}
	receiveSeq(t, window, "c1", 3, impl.VerdictAccept)
	state = mustState(t, window, "c1")
	if state.MaxSeq != wrapped+1 {
		t.Fatalf("max after wrap advance = %d, want %d", state.MaxSeq, wrapped+1)
	}
	if !equalSeqs(state.SeenSeqs, []uint64{0xFFFFFFFE, 0xFFFFFFFF, wrapped, wrapped + 1}) {
		t.Fatalf("seen after wrap advance = %v", state.SeenSeqs)
	}
}

func TestKeyRotationResetsWindow(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", false)
	for seq := uint64(1); seq <= 5; seq++ {
		receiveSeq(t, window, "c1", seq, impl.VerdictAccept)
	}
	state := mustState(t, window, "c1")
	if state.KeyEpoch != 1 || state.MaxSeq != 5 || state.Accepted != 5 || state.Rotations != 0 {
		t.Fatalf("pre-rotation state = %+v", state)
	}
	if err := window.RotateKey("c1", 2); err != nil {
		t.Fatalf("RotateKey(c1, 2) failed: %v", err)
	}
	state = mustState(t, window, "c1")
	if state.KeyEpoch != 2 || state.MaxSeq != 0 || len(state.SeenSeqs) != 0 || state.Rotations != 1 || state.Accepted != 5 {
		t.Fatalf("post-rotation state = %+v, want an empty window with cumulative counters", state)
	}
	receiveSeq(t, window, "c1", 1, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 100, impl.VerdictAccept)
	if err := window.RotateKey("c1", 2); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("same epoch error = %v, want ErrKeyEpoch", err)
	}
	if err := window.RotateKey("c1", 1); !errors.Is(err, impl.ErrKeyEpoch) {
		t.Fatalf("regressed epoch error = %v, want ErrKeyEpoch", err)
	}
	state = mustState(t, window, "c1")
	if state.KeyEpoch != 2 || state.MaxSeq != 100 || state.Rotations != 1 {
		t.Fatalf("rejected rotations changed state: %+v", state)
	}
	if err := window.RotateKey("ghost", 2); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session rotation error = %v, want ErrSessionUnknown", err)
	}
	if stats := window.Stats(); stats.Rotations != 1 {
		t.Fatalf("stats rotations = %d, want 1", stats.Rotations)
	}
	if err := window.RotateKey("c1", 3); err != nil {
		t.Fatalf("RotateKey(c1, 3) failed: %v", err)
	}
	state = mustState(t, window, "c1")
	if state.KeyEpoch != 3 || state.MaxSeq != 0 || state.Rotations != 2 || state.Accepted != 7 {
		t.Fatalf("second rotation state = %+v", state)
	}
}

func TestCheckDoesNotAdvanceWindow(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", false)
	receiveSeq(t, window, "c1", 5, impl.VerdictAccept)
	checkVerdict := func(seq uint64, want impl.ReplayVerdict) {
		t.Helper()
		got, err := window.Check("c1", seq)
		if err != nil {
			t.Fatalf("Check(c1, %d) failed: %v", seq, err)
		}
		if got != want {
			t.Fatalf("Check(c1, %d) = %v, want %v", seq, got, want)
		}
	}
	checkVerdict(5, impl.VerdictDuplicate)
	checkVerdict(100, impl.VerdictAccept)
	checkVerdict(1, impl.VerdictAccept)
	if _, err := window.Check("c1", 0); !errors.Is(err, impl.ErrInvalidSequence) {
		t.Fatalf("zero check error = %v, want ErrInvalidSequence", err)
	}
	if _, err := window.Check("ghost", 1); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown check error = %v, want ErrSessionUnknown", err)
	}
	state := mustState(t, window, "c1")
	if state.MaxSeq != 5 || !equalSeqs(state.SeenSeqs, []uint64{5}) || state.Accepted != 1 || state.Duplicates != 0 {
		t.Fatalf("Check changed the window: %+v", state)
	}
	stats := window.Stats()
	if stats.Accepted != 1 || stats.Duplicates != 0 || stats.Stale != 0 {
		t.Fatalf("Check changed stats: %+v", stats)
	}
}

func TestUnknownSessionAndRemoval(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	if _, err := window.Receive("ghost", 1); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown receive error = %v, want ErrSessionUnknown", err)
	}
	if _, err := window.Check("ghost", 1); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown check error = %v, want ErrSessionUnknown", err)
	}
	if _, ok := window.State("ghost"); ok {
		t.Fatal("State reported an unregistered session")
	}
	if err := window.RemoveSession("ghost"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown removal error = %v, want ErrSessionUnknown", err)
	}
	registerSession(t, window, "c1", true)
	receiveSeq(t, window, "c1", 7, impl.VerdictAccept)
	if err := window.RemoveSession("c1"); err != nil {
		t.Fatalf("RemoveSession(c1) failed: %v", err)
	}
	if _, err := window.Receive("c1", 8); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("receive after removal error = %v, want ErrSessionUnknown", err)
	}
	if _, ok := window.State("c1"); ok {
		t.Fatal("removed session is still visible")
	}
	if stats := window.Stats(); stats.Sessions != 0 {
		t.Fatalf("stats sessions after removal = %d, want 0", stats.Sessions)
	}
	registerSession(t, window, "c2", false)
	if err := window.RegisterSession("c2", false); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
}

func TestConcurrentReceiveLinearizes(t *testing.T) {
	window := newReplayWindow(t, 128, 2)
	registerSession(t, window, "c1", false)
	const unique = 64
	ops := make([]uint64, 0, unique*2)
	for seq := 1; seq <= unique; seq++ {
		ops = append(ops, uint64(seq), uint64(seq))
	}
	rng := rand.New(rand.NewSource(42))
	rng.Shuffle(len(ops), func(i, j int) {
		ops[i], ops[j] = ops[j], ops[i]
	})
	type receiveResult struct {
		seq     uint64
		verdict impl.ReplayVerdict
		err     error
	}
	results := make(chan receiveResult, len(ops))
	var wait sync.WaitGroup
	for _, seq := range ops {
		seq := seq
		wait.Add(1)
		go func() {
			defer wait.Done()
			verdict, err := window.Receive("c1", seq)
			results <- receiveResult{seq: seq, verdict: verdict, err: err}
		}()
	}
	wait.Wait()
	close(results)
	accepted := make(map[uint64]int)
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent Receive(%d) failed: %v", result.seq, result.err)
		}
		switch result.verdict {
		case impl.VerdictAccept:
			accepted[result.seq] += 1
		case impl.VerdictDuplicate:
		default:
			t.Fatalf("concurrent Receive(%d) = %v, want accept or duplicate", result.seq, result.verdict)
		}
	}
	if len(accepted) != unique {
		t.Fatalf("accepted sequence set = %d entries, want %d", len(accepted), unique)
	}
	for seq, count := range accepted {
		if count != 1 {
			t.Fatalf("sequence %d accepted %d times, want exactly once", seq, count)
		}
	}
	state := mustState(t, window, "c1")
	if state.MaxSeq != unique || state.Accepted != unique || state.Duplicates != unique {
		t.Fatalf("state after concurrent receives = %+v, want 64 accept and 64 duplicate", state)
	}
	stats := window.Stats()
	if stats.Accepted != unique || stats.Duplicates != unique || stats.Stale != 0 {
		t.Fatalf("stats after concurrent receives = %+v", stats)
	}
}

func TestConcurrentRotationSingleWinner(t *testing.T) {
	window := newReplayWindow(t, 8, 2)
	registerSession(t, window, "c1", true)
	receiveSeq(t, window, "c1", 1, impl.VerdictAccept)
	const workers = 64
	var wait sync.WaitGroup
	errs := make(chan error, workers)
	for index := 0; index < workers; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			errs <- window.RotateKey("c1", 2)
		}()
	}
	wait.Wait()
	close(errs)
	success := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			success += 1
		case errors.Is(err, impl.ErrKeyEpoch):
			rejected += 1
		default:
			t.Fatalf("unexpected rotation error: %v", err)
		}
	}
	if success != 1 || rejected != workers-1 {
		t.Fatalf("rotation outcomes = %d success and %d rejected, want 1 and %d", success, rejected, workers-1)
	}
	state := mustState(t, window, "c1")
	if state.KeyEpoch != 2 || state.Rotations != 1 || state.MaxSeq != 0 || len(state.SeenSeqs) != 0 {
		t.Fatalf("state after concurrent rotation = %+v", state)
	}
	if stats := window.Stats(); stats.Rotations != 1 {
		t.Fatalf("stats rotations = %d, want 1", stats.Rotations)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	window := newReplayWindow(t, 32, 4)
	registerSession(t, window, "a", false)
	registerSession(t, window, "b", true)
	for _, seq := range []uint64{100, 90, 91} {
		receiveSeq(t, window, "a", seq, impl.VerdictAccept)
	}
	receiveSeq(t, window, "b", uint64(1)<<40, impl.VerdictAccept)
	beforeA := mustState(t, window, "a")
	beforeB := mustState(t, window, "b")
	beforeStats := window.Stats()
	data, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	receiveSeq(t, window, "a", 200, impl.VerdictAccept)
	if err := window.RemoveSession("b"); err != nil {
		t.Fatalf("RemoveSession(b) failed: %v", err)
	}
	registerSession(t, window, "c", false)
	if err := window.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	afterA := mustState(t, window, "a")
	if afterA.SessionID != beforeA.SessionID || afterA.ESN != beforeA.ESN || afterA.KeyEpoch != beforeA.KeyEpoch ||
		afterA.MaxSeq != beforeA.MaxSeq || afterA.WindowSize != beforeA.WindowSize ||
		!equalSeqs(afterA.SeenSeqs, beforeA.SeenSeqs) || afterA.Accepted != beforeA.Accepted ||
		afterA.Duplicates != beforeA.Duplicates || afterA.Stale != beforeA.Stale || afterA.Rotations != beforeA.Rotations {
		t.Fatalf("restored state a = %+v, want %+v", afterA, beforeA)
	}
	afterB := mustState(t, window, "b")
	if afterB.MaxSeq != beforeB.MaxSeq || afterB.ESN != beforeB.ESN || !equalSeqs(afterB.SeenSeqs, beforeB.SeenSeqs) {
		t.Fatalf("restored state b = %+v, want %+v", afterB, beforeB)
	}
	if _, ok := window.State("c"); ok {
		t.Fatal("session created after the snapshot survived a restore")
	}
	if afterStats := window.Stats(); afterStats != beforeStats {
		t.Fatalf("restored stats = %+v, want %+v", afterStats, beforeStats)
	}
	receiveSeq(t, window, "a", 100, impl.VerdictDuplicate)
	receiveSeq(t, window, "a", 94, impl.VerdictAccept)
	receiveSeq(t, window, "b", uint64(1)<<40, impl.VerdictDuplicate)
	if got := window.Sessions(); !equalStrings(got, []string{"a", "b"}) {
		t.Fatalf("Sessions after restore = %v, want a b", got)
	}
}

func TestSnapshotFailureKeepsState(t *testing.T) {
	window := newReplayWindow(t, 16, 2)
	registerSession(t, window, "c1", false)
	receiveSeq(t, window, "c1", 5, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 6, impl.VerdictAccept)
	before := mustState(t, window, "c1")
	beforeStats := window.Stats()
	snapshot, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot) < 4 {
		t.Fatalf("snapshot payload is too small: %d bytes", len(snapshot))
	}
	badPayloads := [][]byte{
		nil,
		{},
		[]byte("garbage"),
		{0x01, 0x02, 0x03},
		snapshot[:len(snapshot)/2],
	}
	for _, payload := range badPayloads {
		if err := window.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%d bytes) error = %v, want ErrBadSnapshot", len(payload), err)
		}
		state := mustState(t, window, "c1")
		if state.MaxSeq != before.MaxSeq || !equalSeqs(state.SeenSeqs, before.SeenSeqs) ||
			state.Accepted != before.Accepted || state.Duplicates != before.Duplicates ||
			state.Stale != before.Stale || state.Rotations != before.Rotations {
			t.Fatalf("failed restore changed state: %+v, want %+v", state, before)
		}
		if stats := window.Stats(); stats != beforeStats {
			t.Fatalf("failed restore changed stats: %+v, want %+v", stats, beforeStats)
		}
	}
	incompatible := newReplayWindow(t, 32, 2)
	if err := incompatible.Restore(snapshot); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("configuration-incompatible restore error = %v, want ErrBadSnapshot", err)
	}
	if stats := incompatible.Stats(); stats.Sessions != 0 {
		t.Fatalf("incompatible restore tracked %d sessions", stats.Sessions)
	}
	receiveSeq(t, window, "c1", 7, impl.VerdictAccept)
	state := mustState(t, window, "c1")
	if state.MaxSeq != 7 || !equalSeqs(state.SeenSeqs, []uint64{5, 6, 7}) {
		t.Fatalf("state after failed restores = %+v", state)
	}
}
