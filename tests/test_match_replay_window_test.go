package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-replay-window-wide"
)

func testReplayConfig() impl.Config {
	return impl.Config{
		WindowBits:  128,
		MaxMatches:  8,
		MaxAdvance:  4096,
		BatchLimit:  8,
		MaxRetained: 8,
		ByteBudget:  4096,
	}
}

func openMatch(t *testing.T, w *impl.MatchReplayWindow, match string) {
	t.Helper()
	if err := w.OpenMatch(match); err != nil {
		t.Fatalf("OpenMatch(%q) failed: %v", match, err)
	}
}

func acceptNonce(t *testing.T, w *impl.MatchReplayWindow, match string, nonce uint64) impl.Verdict {
	t.Helper()
	verdict, err := w.AcceptNonce(match, nonce)
	if err != nil {
		t.Fatalf("Accept(%q, %d) failed: %v", match, nonce, err)
	}
	return verdict
}

func TestReplayConfigurationRejectsUnalignedWindow(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	zero := testReplayConfig()
	zero.WindowBits = 0
	if err := w.Configure(zero); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero window error = %v, want ErrInvalidArgument", err)
	}
	unaligned := testReplayConfig()
	unaligned.WindowBits = 100
	if err := w.Configure(unaligned); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("unaligned window error = %v, want ErrInvalidArgument", err)
	}
	good := testReplayConfig()
	good.WindowBits = 256
	if err := w.Configure(good); err != nil {
		t.Fatalf("Configure(good) failed: %v", err)
	}
	if cfg := w.Config(); cfg.WindowBits != 256 {
		t.Fatalf("window bits = %d, want 256", cfg.WindowBits)
	}
}

func TestNewReplayWindowReportsConfiguredBounds(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	cfg := w.Config()
	if cfg.WindowBits != 128 || cfg.MaxMatches != 8 || cfg.MaxAdvance != 4096 || cfg.ByteBudget != 4096 {
		t.Fatalf("config = %+v, want the configured bounds", cfg)
	}
	if budget := w.ByteLimit(); budget != 4096 {
		t.Fatalf("budget = %d, want 4096", budget)
	}
	if generation := w.Generation(); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	if matches := w.Matches(); len(matches) != 0 {
		t.Fatalf("matches = %v, want none", matches)
	}
	if live := w.Live(); live != 0 {
		t.Fatalf("live matches = %d, want 0", live)
	}
	if stats := w.Stats(); stats.Matches != 0 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want zero activity", stats)
	}
	if err := w.ResizeBudget(8192); err != nil {
		t.Fatalf("SetBudget(8192) failed: %v", err)
	}
	if budget := w.ByteLimit(); budget != 8192 {
		t.Fatalf("budget after resize = %d, want 8192", budget)
	}
}

func TestSetReplayBudgetRejectsNonPositive(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	if err := w.ResizeBudget(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero budget error = %v, want ErrInvalidArgument", err)
	}
	if err := w.ResizeBudget(-4); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative budget error = %v, want ErrInvalidArgument", err)
	}
	if err := w.ResizeBudget(2048); err != nil {
		t.Fatalf("SetBudget(2048) failed: %v", err)
	}
	if budget := w.ByteLimit(); budget != 2048 {
		t.Fatalf("budget = %d, want 2048", budget)
	}
	if bytes := w.ResidentBytes(); bytes != 0 {
		t.Fatalf("retained bytes = %d, want 0", bytes)
	}
}

func TestOpenMatchRejectsEmptyAndRepeat(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	if err := w.OpenMatch(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty match error = %v, want ErrInvalidArgument", err)
	}
	openMatch(t, w, "match-a")
	if err := w.OpenMatch("match-a"); !errors.Is(err, impl.ErrMatchExists) {
		t.Fatalf("repeat match error = %v, want ErrMatchExists", err)
	}
	matches := w.Matches()
	if len(matches) != 1 || matches[0] != "match-a" {
		t.Fatalf("matches = %v, want exactly match-a", matches)
	}
	if info, ok := w.MatchInfo("match-a"); !ok || info.MatchID != "match-a" {
		t.Fatalf("match info = %+v/%v, want match-a", info, ok)
	}
	if live := w.Live(); live != 1 {
		t.Fatalf("live matches = %d, want 1", live)
	}
}

func TestAcceptRejectsUnknownMatchAndStaleNonce(t *testing.T) {
	cfg := testReplayConfig()
	cfg.WindowBits = 64
	w := impl.NewMatchReplayWindow(cfg)
	if _, err := w.AcceptNonce("missing", 1); !errors.Is(err, impl.ErrMatchMissing) {
		t.Fatalf("unknown match error = %v, want ErrMatchMissing", err)
	}
	openMatch(t, w, "match-a")
	acceptNonce(t, w, "match-a", 1000)
	verdict, err := w.AcceptNonce("match-a", 100)
	if !errors.Is(err, impl.ErrStaleNonce) {
		t.Fatalf("stale nonce error = %v, want ErrStaleNonce", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonStale {
		t.Fatalf("verdict = %+v, want a stale rejection", verdict)
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != 1000 || info.Low != 937 {
		t.Fatalf("window = %+v/%v, want high 1000 and low 937", info, ok)
	}
	if stats := w.Stats(); stats.Stale != 1 {
		t.Fatalf("stale count = %d, want 1", stats.Stale)
	}
}

func TestAcceptRejectsRepeatedNonceAndFarAdvance(t *testing.T) {
	cfg := testReplayConfig()
	cfg.MaxAdvance = 100
	w := impl.NewMatchReplayWindow(cfg)
	openMatch(t, w, "match-a")
	acceptNonce(t, w, "match-a", 7)
	verdict, err := w.AcceptNonce("match-a", 7)
	if !errors.Is(err, impl.ErrReplayNonce) {
		t.Fatalf("repeat nonce error = %v, want ErrReplayNonce", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonReplay {
		t.Fatalf("verdict = %+v, want a replay rejection", verdict)
	}
	verdict, err = w.AcceptNonce("match-a", 500)
	if !errors.Is(err, impl.ErrAdvanceTooFar) {
		t.Fatalf("far advance error = %v, want ErrAdvanceTooFar", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonTooFar {
		t.Fatalf("verdict = %+v, want a too-far rejection", verdict)
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != 7 {
		t.Fatalf("window = %+v/%v, want high 7 unchanged", info, ok)
	}
	stats := w.Stats()
	if stats.Replays != 1 || stats.TooFar != 1 {
		t.Fatalf("stats = %+v, want one replay and one too-far rejection", stats)
	}
}

func TestAcceptFreshNonceAdvancesWindow(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	openMatch(t, w, "match-a")
	verdict, err := w.AcceptNonce("match-a", 1)
	if err != nil {
		t.Fatalf("Accept failed: %v", err)
	}
	if !verdict.Accepted || verdict.Reason != impl.ReasonAccepted {
		t.Fatalf("verdict = %+v, want an accepted nonce", verdict)
	}
	if verdict.Words < 0 || verdict.Words > 2 {
		t.Fatalf("words examined = %d, want at most 2", verdict.Words)
	}
	if verdict.Low != 1 || verdict.High != 1 {
		t.Fatalf("window from verdict = %d..%d, want 1..1", verdict.Low, verdict.High)
	}
	if !w.Seen("match-a", 1) {
		t.Fatal("accepted nonce 1 is not reported as seen")
	}
	if w.Seen("match-a", 2) {
		t.Fatal("nonce 2 is reported as seen although it was never submitted")
	}
	if oldest := w.Oldest("match-a"); oldest != 1 {
		t.Fatalf("oldest nonce = %d, want 1", oldest)
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != 1 || info.Low != 1 || info.Tracked != 1 || info.Generation != 1 {
		t.Fatalf("window = %+v/%v, want high 1 with one tracked nonce", info, ok)
	}
	if match, ok := w.MatchInfo("match-a"); !ok || match.High != 1 || match.Tracked != 1 {
		t.Fatalf("match info = %+v/%v, want high 1 with one tracked nonce", match, ok)
	}
	stats := w.Stats()
	if stats.Matches != 1 || stats.Accepted != 1 || stats.MaxWords > 2 {
		t.Fatalf("stats = %+v, want one match and one acceptance", stats)
	}
}

func TestAcceptWindowAdmitsOutOfOrderNonces(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	openMatch(t, w, "match-a")
	for _, nonce := range []uint64{10, 8, 9} {
		verdict := acceptNonce(t, w, "match-a", nonce)
		if !verdict.Accepted {
			t.Fatalf("nonce %d = %+v, want it accepted", nonce, verdict)
		}
		if verdict.Words < 0 || verdict.Words > 2 {
			t.Fatalf("words examined for nonce %d = %d, want at most 2", nonce, verdict.Words)
		}
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != 10 || info.Low != 1 || info.Tracked != 3 {
		t.Fatalf("window = %+v/%v, want high 10 and three tracked nonces", info, ok)
	}
	if oldest := w.Oldest("match-a"); oldest != 1 {
		t.Fatalf("oldest nonce = %d, want 1", oldest)
	}
	if stats := w.Stats(); stats.Accepted != 3 {
		t.Fatalf("accepted count = %d, want 3", stats.Accepted)
	}
}

func TestAcceptBatchCountsReplays(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	openMatch(t, w, "match-a")
	result, err := w.AcceptNonceBatch("match-a", []uint64{3, 4, 4, 5})
	if err != nil {
		t.Fatalf("AcceptBatch failed: %v", err)
	}
	if result.Accepted != 3 || result.Replays != 1 || result.Stale != 0 || result.TooFar != 0 {
		t.Fatalf("batch verdict = %+v, want three accepted and one replay", result)
	}
	if len(result.Verdicts) != 4 {
		t.Fatalf("verdict count = %d, want 4", len(result.Verdicts))
	}
	if result.Verdicts[2].Accepted || result.Verdicts[2].Reason != impl.ReasonReplay {
		t.Fatalf("third verdict = %+v, want a replay rejection", result.Verdicts[2])
	}
	if result.Words < 0 || result.Words > 2 {
		t.Fatalf("batch words = %d, want at most 2", result.Words)
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != 5 || info.Tracked != 3 {
		t.Fatalf("window = %+v/%v, want high 5 and three tracked nonces", info, ok)
	}
	stats := w.Stats()
	if stats.Batches != 1 || stats.Accepted != 3 || stats.Replays != 1 {
		t.Fatalf("stats = %+v, want one batch with three acceptances and one replay", stats)
	}
}

func TestCompactKeepsWindowAnswers(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	openMatch(t, w, "match-a")
	for _, nonce := range []uint64{20, 22, 24} {
		acceptNonce(t, w, "match-a", nonce)
	}
	beforeBytes := w.ResidentBytes()
	result, err := w.Squeeze("match-a")
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	if result.MatchID != "match-a" || result.Before != 3 || result.After != 3 {
		t.Fatalf("compact result = %+v, want three tracked nonces before and after", result)
	}
	if result.Freed < 0 {
		t.Fatalf("freed bytes = %d, want a non-negative amount", result.Freed)
	}
	if bytes := w.ResidentBytes(); bytes > beforeBytes {
		t.Fatalf("retained bytes after compact = %d, want at most %d", bytes, beforeBytes)
	}
	for _, nonce := range []uint64{20, 22, 24} {
		if !w.Seen("match-a", nonce) {
			t.Fatalf("accepted nonce %d is no longer seen after compaction", nonce)
		}
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != 24 || info.Low != 1 || info.Tracked != 3 {
		t.Fatalf("window after compact = %+v/%v, want high 24 with three tracked nonces", info, ok)
	}
	if verdict := acceptNonce(t, w, "match-a", 21); !verdict.Accepted {
		t.Fatalf("nonce 21 = %+v, want it accepted after compaction", verdict)
	}
	if _, err := w.AcceptNonce("match-a", 22); !errors.Is(err, impl.ErrReplayNonce) {
		t.Fatalf("repeat nonce 22 error = %v, want ErrReplayNonce", err)
	}
	all, err := w.SqueezeAll()
	if err != nil {
		t.Fatalf("CompactAll failed: %v", err)
	}
	if all.Matches != 1 || all.Freed < 0 {
		t.Fatalf("compaction = %+v, want one match with non-negative freed bytes", all)
	}
	if stats := w.Stats(); stats.Compacted != 2 {
		t.Fatalf("compacted count = %d, want 2", stats.Compacted)
	}
}

func TestCheckpointStartsNewReplayGeneration(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	openMatch(t, w, "match-a")
	for _, nonce := range []uint64{10, 11, 12} {
		acceptNonce(t, w, "match-a", nonce)
	}
	witness, err := w.MarkGeneration()
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if witness.Generation != 2 || witness.Matches != 1 || witness.Accepted != 3 || witness.Tracked != 3 {
		t.Fatalf("witness = %+v, want generation 2 with one match and three acceptances", witness)
	}
	if generation := w.Generation(); generation != 2 {
		t.Fatalf("generation = %d, want 2", generation)
	}
	info, ok := w.Window("match-a")
	if !ok || info.Generation != 2 || info.High != 12 || info.Low != 1 {
		t.Fatalf("window = %+v/%v, want generation 2 with high 12", info, ok)
	}
	current, ok := w.CurrentMark()
	if !ok || current.Generation != 2 {
		t.Fatalf("current witness = %+v/%v, want generation 2", current, ok)
	}
	next := acceptNonce(t, w, "match-a", 13)
	if !next.Accepted || next.High != 13 {
		t.Fatalf("verdict after checkpoint = %+v, want an accepted nonce 13", next)
	}
}

func TestWindowChecksStayWithinTwoWords(t *testing.T) {
	cfg := testReplayConfig()
	cfg.WindowBits = 128
	w := impl.NewMatchReplayWindow(cfg)
	openMatch(t, w, "match-a")
	for nonce := uint64(1); nonce <= 100; nonce++ {
		verdict := acceptNonce(t, w, "match-a", nonce)
		if !verdict.Accepted {
			t.Fatalf("nonce %d = %+v, want it accepted", nonce, verdict)
		}
		if verdict.Words < 0 || verdict.Words > 2 {
			t.Fatalf("words examined for nonce %d = %d, want at most 2", nonce, verdict.Words)
		}
		if verdict.High != nonce {
			t.Fatalf("high after nonce %d = %d, want %d", nonce, verdict.High, nonce)
		}
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != 100 || info.Tracked != 100 || info.Low != 1 {
		t.Fatalf("window = %+v/%v, want high 100 with 100 tracked nonces", info, ok)
	}
	if oldest := w.Oldest("match-a"); oldest != 1 {
		t.Fatalf("oldest nonce = %d, want 1", oldest)
	}
	stats := w.Stats()
	if stats.Accepted != 100 || stats.MaxWords > 2 {
		t.Fatalf("stats = %+v, want 100 acceptances within two words", stats)
	}
}

func TestMatchBudgetCapsLiveWindows(t *testing.T) {
	cfg := testReplayConfig()
	cfg.MaxMatches = 2
	w := impl.NewMatchReplayWindow(cfg)
	openMatch(t, w, "match-a")
	openMatch(t, w, "match-b")
	if err := w.OpenMatch("match-c"); !errors.Is(err, impl.ErrMatchBudget) {
		t.Fatalf("match budget error = %v, want ErrMatchBudget", err)
	}
	matches := w.Matches()
	if len(matches) != 2 || matches[0] != "match-a" || matches[1] != "match-b" {
		t.Fatalf("matches = %v, want the original two", matches)
	}
	if live := w.Live(); live != 2 {
		t.Fatalf("live matches = %d, want 2", live)
	}
	if _, ok := w.Window("match-c"); ok {
		t.Fatal("the rejected match window was tracked anyway")
	}
	if stats := w.Stats(); stats.Matches != 2 {
		t.Fatalf("match count = %d, want 2", stats.Matches)
	}
}

func TestCheckpointRoundTripKeepsSeenNonce(t *testing.T) {
	cfg := testReplayConfig()
	w := impl.NewMatchReplayWindow(cfg)
	openMatch(t, w, "match-a")
	for _, nonce := range []uint64{10, 11, 12} {
		acceptNonce(t, w, "match-a", nonce)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	next := impl.NewMatchReplayWindow(cfg)
	if err := next.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation := next.Generation(); generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", generation)
	}
	info, ok := next.Window("match-a")
	if !ok || info.High != 12 || info.Low != 1 || info.Tracked != 3 || info.Generation != 2 {
		t.Fatalf("restored window = %+v/%v, want high 12 at generation 2", info, ok)
	}
	if !next.Seen("match-a", 11) {
		t.Fatal("restored window lost accepted nonce 11")
	}
	verdict, err := next.AcceptNonce("match-a", 13)
	if err != nil {
		t.Fatalf("Accept after restore failed: %v", err)
	}
	if !verdict.Accepted || verdict.High != 13 {
		t.Fatalf("verdict after restore = %+v, want an accepted nonce 13", verdict)
	}
}

func TestConcurrentDistinctNoncesAllAccepted(t *testing.T) {
	w := impl.NewMatchReplayWindow(testReplayConfig())
	openMatch(t, w, "match-a")
	const workers = 8
	verdicts := make([]impl.Verdict, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			verdicts[idx], errs[idx] = w.AcceptNonce("match-a", uint64(idx+1))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Accept(%d) failed: %v", i+1, err)
		}
	}
	for i, verdict := range verdicts {
		if !verdict.Accepted {
			t.Fatalf("nonce %d = %+v, want it accepted", i+1, verdict)
		}
		if verdict.Words < 0 || verdict.Words > 2 {
			t.Fatalf("words examined for nonce %d = %d, want at most 2", i+1, verdict.Words)
		}
	}
	info, ok := w.Window("match-a")
	if !ok || info.High != workers || info.Tracked != workers {
		t.Fatalf("window = %+v/%v, want high %d with %d tracked nonces", info, ok, workers, workers)
	}
	if stats := w.Stats(); stats.Accepted != workers {
		t.Fatalf("accepted count = %d, want %d", stats.Accepted, workers)
	}
	for nonce := uint64(1); nonce <= workers; nonce++ {
		if !w.Seen("match-a", nonce) {
			t.Fatalf("nonce %d is not recorded after the concurrent run", nonce)
		}
	}
}
