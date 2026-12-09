package task

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-11"
)

func TestRotationRetainsBoundConnectionsThroughGraceBoundary(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxKeysPerPeer = 4
	cfg.MaxGraceTicks = 50
	r := impl.NewTcpMd5KeyRotation(cfg)

	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(1, "fp-g1", 100)}, 1, 100); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}
	if _, err := r.BindConnection("peer-a", "conn-1", 105); err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(2, "fp-g2", 120)}, 2, 120); err != nil {
		t.Fatalf("rotation failed: %v", err)
	}

	fps := r.KeyFingerprints("peer-a")
	if len(fps) != 2 || fps[0].Fingerprint != "fp-g2" || fps[1].Fingerprint != "fp-g1" {
		t.Fatalf("ring after rotation = %+v, want current and retained predecessor", fps)
	}
	if fps[1].GraceEndsAt != 170 {
		t.Fatalf("predecessor grace end = %d, want 170", fps[1].GraceEndsAt)
	}

	for _, tick := range []int64{120, 170} {
		outcome, err := r.VerifySegment("peer-a", 1, "fp-g1", tick)
		if err != nil || !outcome.Accepted || outcome.Reason != impl.ReasonPrevious {
			t.Fatalf("predecessor verify at %d = %+v, %v; want accepted in grace", tick, outcome, err)
		}
		sign, err := r.SignSegment("peer-a", "conn-1", tick)
		if err != nil || !sign.Accepted || sign.Reason != impl.ReasonPrevious {
			t.Fatalf("bound predecessor sign at %d = %+v, %v; want accepted in grace", tick, sign, err)
		}
	}

	outcome, err := r.VerifySegment("peer-a", 1, "fp-g1", 171)
	if err != nil || outcome.Accepted || outcome.Reason != impl.ReasonUnknownKey {
		t.Fatalf("predecessor verify after grace = %+v, %v; want rejected", outcome, err)
	}
	sign, err := r.SignSegment("peer-a", "conn-1", 171)
	if err != nil || sign.Accepted {
		t.Fatalf("bound predecessor sign after grace = %+v, %v; want rejected", sign, err)
	}
	if removed := r.ExpireGrace("peer-a", 170); removed != 0 {
		t.Fatalf("expire at grace end removed %d keys, want 0", removed)
	}
	if removed := r.ExpireGrace("peer-a", 171); removed != 1 {
		t.Fatalf("expire after grace removed %d keys, want 1", removed)
	}
	current, err := r.VerifySegment("peer-a", 2, "fp-g2", 172)
	if err != nil || !current.Accepted || current.Reason != impl.ReasonCurrent {
		t.Fatalf("current verify after expiry = %+v, %v; want accepted", current, err)
	}
}

func TestMultipleRotationsKeepEveryActiveGraceKey(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxKeysPerPeer = 4
	cfg.MaxGraceTicks = 50
	r := impl.NewTcpMd5KeyRotation(cfg)

	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(1, "fp-g1", 100)}, 1, 100); err != nil {
		t.Fatalf("install g1 failed: %v", err)
	}
	if _, err := r.BindConnection("peer-a", "conn-1", 101); err != nil {
		t.Fatalf("bind g1 failed: %v", err)
	}
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(2, "fp-g2", 120)}, 2, 120); err != nil {
		t.Fatalf("install g2 failed: %v", err)
	}
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(3, "fp-g3", 140)}, 3, 140); err != nil {
		t.Fatalf("install g3 failed: %v", err)
	}

	if got := len(r.KeyFingerprints("peer-a")); got != 3 {
		t.Fatalf("active ring entries = %d, want 3", got)
	}
	for _, sample := range []struct {
		generation  uint64
		fingerprint string
		tick        int64
		accepted    bool
	}{
		{1, "fp-g1", 145, true},
		{2, "fp-g2", 145, true},
		{1, "fp-g1", 171, false},
		{2, "fp-g2", 191, false},
	} {
		outcome, err := r.VerifySegment("peer-a", sample.generation, sample.fingerprint, sample.tick)
		if err != nil {
			t.Fatalf("verify g%d at %d failed: %v", sample.generation, sample.tick, err)
		}
		if outcome.Accepted != sample.accepted {
			t.Fatalf("verify g%d at %d = %+v, want accepted=%v", sample.generation, sample.tick, outcome, sample.accepted)
		}
	}
}

func TestBudgetRejectsRotationInsteadOfDroppingActiveGraceKey(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxKeysPerPeer = 2
	cfg.MaxGraceTicks = 50
	r := impl.NewTcpMd5KeyRotation(cfg)

	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(1, "fp-g1", 100)}, 1, 100); err != nil {
		t.Fatalf("install g1 failed: %v", err)
	}
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(2, "fp-g2", 120)}, 2, 120); err != nil {
		t.Fatalf("install g2 failed: %v", err)
	}
	if got := len(r.KeyFingerprints("peer-a")); got != 2 {
		t.Fatalf("ring at budget = %d entries, want 2", got)
	}
	before := r.Stats("peer-a")
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(3, "fp-g3", 140)}, 3, 140); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("over-budget rotation error = %v, want ErrKeyBudget", err)
	}
	gen, _ := r.CurrentGeneration("peer-a")
	if gen != 2 {
		t.Fatalf("generation after rejected rotation = %d, want 2", gen)
	}
	if got := len(r.KeyFingerprints("peer-a")); got != 2 {
		t.Fatalf("ring after rejected rotation = %d entries, want 2", got)
	}
	if after := r.Stats("peer-a"); after != before {
		t.Fatalf("stats changed on rejected rotation: before=%+v after=%+v", before, after)
	}
}

func TestDuplicateRotationIsAtomicWithExistingState(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	keys := []impl.KeySpec{
		currentKey(1, "fp-current", 100),
		currentKey(0, "fp-previous", 90),
	}
	if err := r.InstallRing("peer-a", keys, 1, 100); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}
	if _, err := r.BindConnection("peer-a", "conn-1", 101); err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	beforeGen, _ := r.CurrentGeneration("peer-a")
	beforeKeys := r.KeyFingerprints("peer-a")
	beforeStats := r.Stats("peer-a")

	duplicates := []impl.KeySpec{
		currentKey(2, "fp-new-current", 120),
		currentKey(2, "fp-new-current", 120),
		currentKey(1, "fp-old", 110),
	}
	if err := r.InstallRing("peer-a", duplicates, 2, 120); !errors.Is(err, impl.ErrDuplicateFingerprint) {
		t.Fatalf("duplicate rotation error = %v, want ErrDuplicateFingerprint", err)
	}
	if afterGen, _ := r.CurrentGeneration("peer-a"); afterGen != beforeGen {
		t.Fatalf("generation after rejected duplicate = %d, want %d", afterGen, beforeGen)
	}
	if afterKeys := r.KeyFingerprints("peer-a"); fmt.Sprintf("%+v", afterKeys) != fmt.Sprintf("%+v", beforeKeys) {
		t.Fatalf("keys after rejected duplicate = %+v, want %+v", afterKeys, beforeKeys)
	}
	if afterStats := r.Stats("peer-a"); afterStats != beforeStats {
		t.Fatalf("stats after rejected duplicate = %+v, want %+v", afterStats, beforeStats)
	}
}

func TestRestoreRejectsEmptyEnvelopeWithoutMutation(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	beforeGen, _ := r.CurrentGeneration("peer-a")
	beforeKeys := r.KeyFingerprints("peer-a")
	beforeStats := r.Stats("peer-a")

	for _, data := range [][]byte{[]byte("{}"), []byte("null"), nil, []byte("[]")} {
		if err := r.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if afterGen, _ := r.CurrentGeneration("peer-a"); afterGen != beforeGen {
		t.Fatalf("generation after bad restores = %d, want %d", afterGen, beforeGen)
	}
	if afterKeys := r.KeyFingerprints("peer-a"); fmt.Sprintf("%+v", afterKeys) != fmt.Sprintf("%+v", beforeKeys) {
		t.Fatalf("keys after bad restores = %+v, want %+v", afterKeys, beforeKeys)
	}
	if afterStats := r.Stats("peer-a"); afterStats != beforeStats {
		t.Fatalf("stats after bad restores = %+v, want %+v", afterStats, beforeStats)
	}
}

func TestFailureOnlyPeerCanBeResetAndRestored(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	for i := 0; i < 4; i++ {
		_ = r.RecordFailure("peer-a", 100+int64(i))
	}
	if !r.Frozen("peer-a") {
		t.Fatal("failure-only peer did not freeze at its budget")
	}
	if stats := r.Stats("peer-a"); stats.Failures != 4 {
		t.Fatalf("failure-only stats = %+v, want 4 failures", stats)
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot of failure-only peer failed: %v", err)
	}
	restored := impl.NewTcpMd5KeyRotation(testRotationConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore of failure-only peer failed: %v", err)
	}
	if !restored.Frozen("peer-a") || restored.Stats("peer-a").Failures != 4 {
		t.Fatalf("restored failure-only state = %+v", restored.Stats("peer-a"))
	}
	if err := restored.ResetFailures("peer-a"); err != nil {
		t.Fatalf("reset of restored failure-only peer failed: %v", err)
	}
	if err := restored.InstallRing("peer-a", []impl.KeySpec{currentKey(1, "fp-g1", 200)}, 1, 200); err != nil {
		t.Fatalf("install after reset failed: %v", err)
	}
}

func TestGraceSaturatesAtMaximumTick(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxGraceTicks = math.MaxInt64
	r := impl.NewTcpMd5KeyRotation(cfg)
	keys := []impl.KeySpec{
		currentKey(2, "fp-g2", math.MaxInt64),
		currentKey(1, "fp-g1", 0),
	}
	if err := r.InstallRing("peer-a", keys, 2, math.MaxInt64); err != nil {
		t.Fatalf("install at maximum tick failed: %v", err)
	}
	fps := r.KeyFingerprints("peer-a")
	for _, fp := range fps {
		if fp.Generation == 1 && fp.GraceEndsAt != math.MaxInt64 {
			t.Fatalf("saturated grace end = %d, want %d", fp.GraceEndsAt, int64(math.MaxInt64))
		}
	}
	outcome, err := r.VerifySegment("peer-a", 1, "fp-g1", math.MaxInt64)
	if err != nil || !outcome.Accepted {
		t.Fatalf("verify at maximum tick = %+v, %v; want accepted", outcome, err)
	}
}

func TestConcurrentPeersRotationAndSnapshotStress(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxKeysPerPeer = 4
	cfg.MaxGraceTicks = 100
	r := impl.NewTcpMd5KeyRotation(cfg)

	const peers = 8
	const rounds = 250
	var wg sync.WaitGroup
	for p := 0; p < peers; p++ {
		peer := fmt.Sprintf("peer-%02d", p)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 1; round <= rounds; round++ {
				tick := int64(round) * 200
				generation := uint64(round)
				fingerprint := fmt.Sprintf("%s-g%d", peer, round)
				if err := r.InstallRing(peer, []impl.KeySpec{currentKey(generation, fingerprint, tick)}, generation, tick); err != nil {
					t.Errorf("%s install generation %d failed: %v", peer, round, err)
					return
				}
				connID := fmt.Sprintf("conn-%d", round)
				if _, err := r.BindConnection(peer, connID, tick); err != nil {
					t.Errorf("%s bind generation %d failed: %v", peer, round, err)
					return
				}
				if round > 1 {
					outcome, err := r.VerifySegment(peer, generation-1, fmt.Sprintf("%s-g%d", peer, round-1), tick)
					if err != nil || !outcome.Accepted || outcome.Reason != impl.ReasonPrevious {
						t.Errorf("%s predecessor sample at generation %d = %+v, %v", peer, round, outcome, err)
						return
					}
				}
				if keys := r.KeyFingerprints(peer); len(keys) > cfg.MaxKeysPerPeer {
					t.Errorf("%s published %d keys, budget %d", peer, len(keys), cfg.MaxKeysPerPeer)
					return
				}
			}
		}()
	}

	stop := make(chan struct{})
	var snapshots sync.WaitGroup
	snapshots.Add(1)
	go func() {
		defer snapshots.Done()
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := r.Snapshot(); err != nil {
					t.Errorf("concurrent snapshot failed: %v", err)
					return
				}
			}
		}
	}()

	for p := 0; p < peers; p++ {
		peer := fmt.Sprintf("peer-%02d", p)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				keys := r.KeyFingerprints(peer)
				if len(keys) > cfg.MaxKeysPerPeer {
					t.Errorf("%s sampled %d keys, budget %d", peer, len(keys), cfg.MaxKeysPerPeer)
					return
				}
				for _, binding := range r.Bindings(peer) {
					current, ok := r.CurrentGeneration(peer)
					if !ok || binding.Generation > current {
						t.Errorf("%s sampled binding %+v with current %d/%v", peer, binding, current, ok)
						return
					}
				}
			}
		}()
	}

	wg.Wait()
	close(stop)
	snapshots.Wait()

	for p := 0; p < peers; p++ {
		peer := fmt.Sprintf("peer-%02d", p)
		generation, ok := r.CurrentGeneration(peer)
		if !ok || generation != rounds {
			t.Fatalf("%s final generation = %d/%v, want %d/true", peer, generation, ok, rounds)
		}
		if got := len(r.KeyFingerprints(peer)); got > cfg.MaxKeysPerPeer {
			t.Fatalf("%s final ring has %d keys, budget %d", peer, got, cfg.MaxKeysPerPeer)
		}
		if stats := r.Stats(peer); stats.Rotations != rounds || stats.Bindings != rounds {
			t.Fatalf("%s final stats = %+v, want %d rotations and bindings", peer, stats, rounds)
		}
	}
}
