package task

import (
	"bytes"
	"errors"
	"math"
	"math/rand"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-safety-net-02"
)

// zzESNLaunchBarrier runs fn in workers goroutines that all release at once
// after every goroutine has been created.
func zzESNLaunchBarrier(workers int, fn func(worker int)) {
	start := make(chan struct{})
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func(id int) {
			defer wait.Done()
			<-start
			fn(id)
		}(worker)
	}
	close(start)
	wait.Wait()
}

// TestZZESNFace1_Concurrent128Over64Exact reproduces the face-one threshold:
// 128 concurrent deliveries covering 64 unique sequence numbers (each twice,
// shuffled) must yield exactly 64 accepts and 64 duplicates, each unique seq
// accepted exactly once, with zero stale verdicts.
func TestZZESNFace1_Concurrent128Over64Exact(t *testing.T) {
	const unique = 64
	for round := 0; round < 32; round++ {
		window := newReplayWindow(t, unique, 2)
		registerSession(t, window, "c1", false)

		ops := make([]uint64, 0, unique*2)
		for seq := uint64(1); seq <= unique; seq++ {
			ops = append(ops, seq, seq)
		}
		rng := rand.New(rand.NewSource(int64(20261209 + round)))
		rng.Shuffle(len(ops), func(i, j int) { ops[i], ops[j] = ops[j], ops[i] })

		var accepts, duplicates, stale, failures int64
		var mapMu sync.Mutex
		acceptedTimes := make(map[uint64]int32)

		zzESNLaunchBarrier(len(ops), func(index int) {
			seq := ops[index]
			verdict, err := window.Receive("c1", seq)
			if err != nil {
				atomic.AddInt64(&failures, 1)
				t.Errorf("round %d Receive(%d) error: %v", round, seq, err)
				return
			}
			switch verdict {
			case impl.VerdictAccept:
				atomic.AddInt64(&accepts, 1)
				mapMu.Lock()
				acceptedTimes[seq]++
				mapMu.Unlock()
			case impl.VerdictDuplicate:
				atomic.AddInt64(&duplicates, 1)
			case impl.VerdictStale:
				atomic.AddInt64(&stale, 1)
			}
		})

		if accepts != unique || duplicates != unique || stale != 0 || failures != 0 {
			t.Fatalf("round %d counts accept=%d duplicate=%d stale=%d failures=%d, want %d/%d/0/0",
				round, accepts, duplicates, stale, failures, unique, unique)
		}
		if len(acceptedTimes) != unique {
			t.Fatalf("round %d accepted unique set size=%d, want %d", round, len(acceptedTimes), unique)
		}
		for seq, times := range acceptedTimes {
			if times != 1 {
				t.Fatalf("round %d seq %d accepted %d times, want exactly once", round, seq, times)
			}
		}
		state := mustState(t, window, "c1")
		if state.Accepted != unique || state.Duplicates != unique || state.Stale != 0 || state.MaxSeq != unique {
			t.Fatalf("round %d state=%+v", round, state)
		}
		wantSeqs := make([]uint64, unique)
		for index := range wantSeqs {
			wantSeqs[index] = uint64(index + 1)
		}
		if !equalSeqs(state.SeenSeqs, wantSeqs) {
			t.Fatalf("round %d SeenSeqs=%v, want 1..%d", round, state.SeenSeqs, unique)
		}
		stats := window.Stats()
		if stats.Accepted != unique || stats.Duplicates != unique || stats.Stale != 0 {
			t.Fatalf("round %d stats=%+v", round, stats)
		}
	}
}

// TestZZESNFace1_WrapConcurrentBurstAndOldSamples anchors a 32-bit session at
// the 2^32 wrap point, then delivers 64 unique post-wrap low sequences twice
// under real concurrency. It also probes every pre-wrap boundary sample and
// requires zero mis-accepts.
func TestZZESNFace1_WrapConcurrentBurstAndOldSamples(t *testing.T) {
	const width = 64
	window := newReplayWindow(t, width, 2)
	registerSession(t, window, "c1", false)

	// Establish the wrap context deterministically (same anchor as the public
	// wraparound test).
	receiveSeq(t, window, "c1", 0xFFFFFFFE, impl.VerdictAccept)
	receiveSeq(t, window, "c1", 0xFFFFFFFF, impl.VerdictAccept)

	const unique = 64
	wrapBase := uint64(1) << 32
	ops := make([]uint64, 0, unique*2)
	for wire := uint64(1); wire <= unique; wire++ {
		ops = append(ops, wire, wire)
	}
	rng := rand.New(rand.NewSource(778899))
	rng.Shuffle(len(ops), func(i, j int) { ops[i], ops[j] = ops[j], ops[i] })

	var accepts, duplicates, stale, failures int64
	var mapMu sync.Mutex
	acceptedTimes := make(map[uint64]int32)
	zzESNLaunchBarrier(len(ops), func(index int) {
		wire := ops[index]
		verdict, err := window.Receive("c1", wire)
		if err != nil {
			atomic.AddInt64(&failures, 1)
			t.Errorf("wrap burst Receive(%d) error: %v", wire, err)
			return
		}
		switch verdict {
		case impl.VerdictAccept:
			atomic.AddInt64(&accepts, 1)
			mapMu.Lock()
			acceptedTimes[wire]++
			mapMu.Unlock()
		case impl.VerdictDuplicate:
			atomic.AddInt64(&duplicates, 1)
		case impl.VerdictStale:
			atomic.AddInt64(&stale, 1)
		}
	})
	if accepts != unique || duplicates != unique || stale != 0 || failures != 0 {
		t.Fatalf("wrap burst counts accept=%d duplicate=%d stale=%d failures=%d", accepts, duplicates, stale, failures)
	}
	for wire, times := range acceptedTimes {
		if times != 1 {
			t.Fatalf("wrap wire %d accepted %d times", wire, times)
		}
	}

	state := mustState(t, window, "c1")
	wantMax := wrapBase + unique
	if state.MaxSeq != wantMax {
		t.Fatalf("wrap MaxSeq=%#x, want %#x", state.MaxSeq, wantMax)
	}
	wantSeqs := make([]uint64, unique)
	for index := range wantSeqs {
		wantSeqs[index] = wrapBase + uint64(index+1)
	}
	if !equalSeqs(state.SeenSeqs, wantSeqs) {
		t.Fatalf("wrap SeenSeqs mismatch: got %v want %v", state.SeenSeqs, wantSeqs)
	}
	if state.Accepted != unique+2 || state.Duplicates != unique || state.Stale != 0 {
		t.Fatalf("wrap state counters=%+v", state)
	}

	// Every pre-wrap sample in 0xFFFFFF00..0xFFFFFFFF is at least one position
	// beyond the final lower boundary and must be classified stale, never
	// accepted and never mutate the window.
	beforeProbe := mustState(t, window, "c1")
	oldMisAccepts := 0
	for wire := uint64(0xFFFFFF00); wire <= math.MaxUint32; wire++ {
		verdict, err := window.Receive("c1", wire)
		if err != nil {
			t.Fatalf("old wrap sample %#x returned error %v", wire, err)
		}
		if verdict != impl.VerdictStale {
			oldMisAccepts++
			t.Errorf("old pre-wrap sample %#x verdict=%v, want stale", wire, verdict)
		}
	}
	if oldMisAccepts != 0 {
		t.Fatalf("pre-wrap old samples mis-accepted: %d", oldMisAccepts)
	}
	afterProbe := mustState(t, window, "c1")
	if afterProbe.MaxSeq != beforeProbe.MaxSeq || !equalSeqs(afterProbe.SeenSeqs, beforeProbe.SeenSeqs) ||
		afterProbe.Accepted != beforeProbe.Accepted || afterProbe.Duplicates != beforeProbe.Duplicates ||
		afterProbe.Stale != beforeProbe.Stale+256 {
		t.Fatalf("old-sample probes mutated state: before=%+v after=%+v", beforeProbe, afterProbe)
	}

	// Post-wrap wires are now in-window duplicates.
	for wire := uint64(1); wire <= unique; wire++ {
		receiveSeq(t, window, "c1", wire, impl.VerdictDuplicate)
	}

	// Rotation must empty the window so old numbers (including wrap-era wire
	// values) can be received again in the new epoch.
	if err := window.RotateKey("c1", 2); err != nil {
		t.Fatalf("RotateKey after wrap burst failed: %v", err)
	}
	rotated := mustState(t, window, "c1")
	if rotated.KeyEpoch != 2 || rotated.MaxSeq != 0 || len(rotated.SeenSeqs) != 0 || rotated.Rotations != 1 {
		t.Fatalf("post-rotation state=%+v, want empty epoch 2", rotated)
	}
	receiveSeq(t, window, "c1", 1, impl.VerdictAccept)
	receiveSeq(t, window, "c1", math.MaxUint32, impl.VerdictAccept)
}

// TestZZESNFace2_WindowWidth8StrictBoundary pins the exact inclusive lower
// boundary: with width 8 and max 10 the lower edge is 3 (accept) and 2 is
// stale; sliding by one moves the edge to 4 and evicts 3.
func TestZZESNFace2_WindowWidth8StrictBoundary(t *testing.T) {
	t.Run("extended-space-width-8", func(t *testing.T) {
		window := newReplayWindow(t, 8, 2)
		registerSession(t, window, "c64", true)
		receiveSeq(t, window, "c64", 10, impl.VerdictAccept)

		check := func(seq uint64, want impl.ReplayVerdict) {
			t.Helper()
			got, err := window.Check("c64", seq)
			if err != nil {
				t.Fatalf("Check(%d) error: %v", seq, err)
			}
			if got != want {
				t.Fatalf("Check(%d)=%v want %v", seq, got, want)
			}
		}
		check(3, impl.VerdictAccept)
		check(2, impl.VerdictStale)
		receiveSeq(t, window, "c64", 3, impl.VerdictAccept)
		receiveSeq(t, window, "c64", 2, impl.VerdictStale)

		state := mustState(t, window, "c64")
		if !equalSeqs(state.SeenSeqs, []uint64{3, 10}) || state.Accepted != 2 || state.Stale != 1 {
			t.Fatalf("edge state=%+v", state)
		}

		receiveSeq(t, window, "c64", 11, impl.VerdictAccept)
		check(4, impl.VerdictAccept)
		check(3, impl.VerdictStale)
		receiveSeq(t, window, "c64", 4, impl.VerdictAccept)
		state = mustState(t, window, "c64")
		if !equalSeqs(state.SeenSeqs, []uint64{4, 10, 11}) {
			t.Fatalf("slid edge state=%+v", state)
		}
	})

	t.Run("width-1-single-slot", func(t *testing.T) {
		window := newReplayWindow(t, 1, 2)
		registerSession(t, window, "c1", false)
		receiveSeq(t, window, "c1", 5, impl.VerdictAccept)
		check := func(seq uint64, want impl.ReplayVerdict) {
			t.Helper()
			got, err := window.Check("c1", seq)
			if err != nil {
				t.Fatalf("Check(%d) error: %v", seq, err)
			}
			if got != want {
				t.Fatalf("Check(%d)=%v want %v", seq, got, want)
			}
		}
		check(5, impl.VerdictDuplicate)
		check(4, impl.VerdictStale)
		receiveSeq(t, window, "c1", 6, impl.VerdictAccept)
		check(6, impl.VerdictDuplicate)
		check(5, impl.VerdictStale)
	})
}

// TestZZESNFace2_ConcurrentRotationExactlyOneWinner runs the 64-way same-epoch
// rotation threshold for several rounds; each round must have exactly one
// success and 63 ErrKeyEpoch rejections.
func TestZZESNFace2_ConcurrentRotationExactlyOneWinner(t *testing.T) {
	for round := 0; round < 8; round++ {
		window := newReplayWindow(t, 8, 2)
		registerSession(t, window, "c1", true)
		receiveSeq(t, window, "c1", 1, impl.VerdictAccept)
		epoch := uint64(2 + round)

		var successes, epochRejects, unexpected int64
		zzESNLaunchBarrier(64, func(int) {
			err := window.RotateKey("c1", epoch)
			switch {
			case err == nil:
				atomic.AddInt64(&successes, 1)
			case errors.Is(err, impl.ErrKeyEpoch):
				atomic.AddInt64(&epochRejects, 1)
			default:
				atomic.AddInt64(&unexpected, 1)
				t.Errorf("round %d unexpected rotation error: %v", round, err)
			}
		})
		if successes != 1 || epochRejects != 63 || unexpected != 0 {
			t.Fatalf("round %d rotation outcomes success=%d epochReject=%d unexpected=%d",
				round, successes, epochRejects, unexpected)
		}
		state := mustState(t, window, "c1")
		if state.KeyEpoch != epoch || state.Rotations != 1 || state.MaxSeq != 0 || len(state.SeenSeqs) != 0 {
			t.Fatalf("round %d post-rotation state=%+v", round, state)
		}
		if stats := window.Stats(); stats.Rotations != 1 {
			t.Fatalf("round %d stats rotations=%d want 1", round, stats.Rotations)
		}
	}
}

// TestZZESNFace2_SessionLimitFourthRejectedStateFrozen verifies the cap-3
// threshold and proves the failed fourth registration leaves every observable
// byte of state unchanged.
func TestZZESNFace2_SessionLimitFourthRejectedStateFrozen(t *testing.T) {
	window := newReplayWindow(t, 8, 3)
	for _, id := range []string{"s1", "s2", "s3"} {
		registerSession(t, window, id, false)
	}
	receiveSeq(t, window, "s1", 1, impl.VerdictAccept)
	receiveSeq(t, window, "s1", 2, impl.VerdictAccept)
	receiveSeq(t, window, "s2", 100, impl.VerdictAccept)
	if err := window.RotateKey("s3", 5); err != nil {
		t.Fatalf("RotateKey(s3,5) failed: %v", err)
	}

	beforeSnapshot, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot before failed register: %v", err)
	}
	beforeStats := window.Stats()
	beforeSessions := window.Sessions()
	beforeStates := map[string]impl.ESNReplayState{}
	for _, id := range beforeSessions {
		state, ok := window.State(id)
		if !ok {
			t.Fatalf("State(%s) missing", id)
		}
		beforeStates[id] = state
	}

	if err := window.RegisterSession("s4", false); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("fourth register error=%v, want ErrSessionLimit", err)
	}
	if err := window.RegisterSession("s1", false); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate register error=%v, want ErrSessionExists", err)
	}
	if err := window.RegisterSession("   ", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank register error=%v, want ErrInvalidRequest", err)
	}

	afterStats := window.Stats()
	if afterStats != beforeStats {
		t.Fatalf("stats changed after rejected registrations: before=%+v after=%+v", beforeStats, afterStats)
	}
	if got := window.Sessions(); !equalStrings(got, beforeSessions) {
		t.Fatalf("sessions changed: before=%v after=%v", beforeSessions, got)
	}
	for _, id := range beforeSessions {
		after, ok := window.State(id)
		if !ok {
			t.Fatalf("State(%s) vanished", id)
		}
		if !reflect.DeepEqual(after, beforeStates[id]) {
			t.Fatalf("state of %s changed: before=%+v after=%+v", id, beforeStates[id], after)
		}
	}
	afterSnapshot, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after failed register: %v", err)
	}
	if !bytes.Equal(afterSnapshot, beforeSnapshot) {
		t.Fatal("snapshot bytes changed after failed registrations")
	}

	if err := window.RemoveSession("s2"); err != nil {
		t.Fatalf("RemoveSession(s2): %v", err)
	}
	if err := window.RegisterSession("s4", false); err != nil {
		t.Fatalf("register s4 after removal failed: %v", err)
	}
	if got := window.Sessions(); !equalStrings(got, []string{"s1", "s3", "s4"}) {
		t.Fatalf("sessions after churn=%v want [s1 s3 s4]", got)
	}
}

// TestZZESN_SnapshotTamperRejectedAndStateKept checks checksum-level
// rejection and atomic state preservation.
func TestZZESN_SnapshotTamperRejectedAndStateKept(t *testing.T) {
	window := newReplayWindow(t, 16, 4)
	registerSession(t, window, "c1", false)
	for _, seq := range []uint64{5, 6, 7} {
		receiveSeq(t, window, "c1", seq, impl.VerdictAccept)
	}
	snapshot, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	tampered := append([]byte(nil), snapshot...)
	tampered[len(tampered)/2] ^= 0xFF
	if err := window.Restore(tampered); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("tampered restore error=%v want ErrBadSnapshot", err)
	}
	state := mustState(t, window, "c1")
	if state.MaxSeq != 7 || !equalSeqs(state.SeenSeqs, []uint64{5, 6, 7}) || state.Accepted != 3 {
		t.Fatalf("tampered restore rewrote state: %+v", state)
	}

	crcTampered := append([]byte(nil), snapshot...)
	crcTampered[len(crcTampered)-1] ^= 0xFF
	if err := window.Restore(crcTampered); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("crc-tampered restore error=%v want ErrBadSnapshot", err)
	}
	state = mustState(t, window, "c1")
	if state.MaxSeq != 7 || !equalSeqs(state.SeenSeqs, []uint64{5, 6, 7}) {
		t.Fatalf("crc-tampered restore rewrote state: %+v", state)
	}

	if err := window.Restore(snapshot); err != nil {
		t.Fatalf("valid restore failed: %v", err)
	}
	state = mustState(t, window, "c1")
	if state.MaxSeq != 7 || !equalSeqs(state.SeenSeqs, []uint64{5, 6, 7}) {
		t.Fatalf("valid restore state=%+v", state)
	}
}

// TestZZESN_ConcurrentChaosLinearizes mixes receives, rotations, failed
// restores and observers under -race; nothing may crash or return unexpected
// errors, and a final known-good restore must reproduce the pre-chaos state.
func TestZZESN_ConcurrentChaosLinearizes(t *testing.T) {
	window := newReplayWindow(t, 16, 8)
	registerSession(t, window, "c1", false)
	for _, seq := range []uint64{5, 6, 7} {
		receiveSeq(t, window, "c1", seq, impl.VerdictAccept)
	}
	goodSnapshot, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	var epochCounter atomic.Uint64
	epochCounter.Store(1)
	var unexpected int64
	badPayloads := [][]byte{nil, {}, []byte("garbage"), {0x01, 0x02, 0x03}, goodSnapshot[:len(goodSnapshot)/2]}

	var chaos sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		chaos.Add(1)
		go func(id int) {
			defer chaos.Done()
			for iteration := 0; iteration < 150; iteration++ {
				seq := uint64(1 + (iteration*7+id*13)%4000)
				if _, err := window.Receive("c1", seq); err != nil {
					atomic.AddInt64(&unexpected, 1)
					t.Errorf("chaos receive: %v", err)
					return
				}
			}
		}(worker)
	}
	for worker := 0; worker < 4; worker++ {
		chaos.Add(1)
		go func() {
			defer chaos.Done()
			for iteration := 0; iteration < 50; iteration++ {
				epoch := epochCounter.Add(1)
				if err := window.RotateKey("c1", epoch); err != nil && !errors.Is(err, impl.ErrKeyEpoch) {
					atomic.AddInt64(&unexpected, 1)
					t.Errorf("chaos rotation epoch=%d: %v", epoch, err)
					return
				}
			}
		}()
	}
	for worker := 0; worker < 2; worker++ {
		chaos.Add(1)
		go func(id int) {
			defer chaos.Done()
			for iteration := 0; iteration < 100; iteration++ {
				payload := badPayloads[(iteration+id)%len(badPayloads)]
				if err := window.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
					atomic.AddInt64(&unexpected, 1)
					t.Errorf("chaos bad restore iteration=%d error=%v", iteration, err)
					return
				}
			}
		}(worker)
	}
	for worker := 0; worker < 2; worker++ {
		chaos.Add(1)
		go func() {
			defer chaos.Done()
			for iteration := 0; iteration < 100; iteration++ {
				if _, ok := window.State("c1"); !ok {
					atomic.AddInt64(&unexpected, 1)
					t.Error("chaos State(c1) missing")
					return
				}
				_ = window.Stats()
				_ = window.Sessions()
				if _, err := window.Snapshot(); err != nil {
					atomic.AddInt64(&unexpected, 1)
					t.Errorf("chaos Snapshot: %v", err)
					return
				}
			}
		}()
	}
	chaos.Wait()
	if unexpected != 0 {
		t.Fatalf("chaos recorded %d unexpected errors", unexpected)
	}

	if err := window.Restore(goodSnapshot); err != nil {
		t.Fatalf("final good restore failed: %v", err)
	}
	state := mustState(t, window, "c1")
	if state.MaxSeq != 7 || !equalSeqs(state.SeenSeqs, []uint64{5, 6, 7}) ||
		state.Accepted != 3 || state.Rotations != 0 || state.KeyEpoch != 1 {
		t.Fatalf("post-chaos restore state=%+v", state)
	}
}
