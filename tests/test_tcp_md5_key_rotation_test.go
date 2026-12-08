package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-net-11"
)

func testRotationConfig() impl.RotationConfig {
	return impl.RotationConfig{
		MaxKeysPerPeer: 4,
		MinKeyLength:   8,
		MaxKeyLength:   32,
		MaxGraceTicks:  100,
		MaxFailures:    3,
	}
}

func currentKey(generation uint64, fingerprint string, addedAt int64) impl.KeySpec {
	return impl.KeySpec{
		Generation:  generation,
		Key:         []byte("0123456789abcdef"),
		Fingerprint: fingerprint,
		AddedAt:     addedAt,
	}
}

func installTestRing(t *testing.T, r *impl.TcpMd5KeyRotation, peer string, generation uint64, tick int64) {
	t.Helper()
	keys := []impl.KeySpec{
		currentKey(generation, "fp-current", tick),
		currentKey(generation-1, "fp-previous", tick-10),
	}
	if err := r.InstallRing(peer, keys, generation, tick); err != nil {
		t.Fatalf("InstallRing(%s, generation=%d) failed: %v", peer, generation, err)
	}
}

func TestInstallRingPublishesCurrentGeneration(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	if _, ok := r.CurrentGeneration("peer-a"); ok {
		t.Fatal("fresh manager already reports a current generation")
	}
	if err := r.InstallRing("", nil, 1, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty peer error = %v, want ErrInvalidArgument", err)
	}
	keys := []impl.KeySpec{
		currentKey(3, "fp-current", 100),
		currentKey(2, "fp-previous", 90),
	}
	if err := r.InstallRing("peer-a", keys, 3, 100); err != nil {
		t.Fatalf("InstallRing failed: %v", err)
	}
	gen, ok := r.CurrentGeneration("peer-a")
	if !ok || gen != 3 {
		t.Fatalf("current generation = %d/%v, want 3/true", gen, ok)
	}
	fps := r.KeyFingerprints("peer-a")
	if len(fps) != 2 {
		t.Fatalf("published keys = %d, want 2", len(fps))
	}
	if fps[0].Fingerprint != "fp-current" || fps[0].Generation != 3 {
		t.Fatalf("first published key = %+v, want the current generation first", fps[0])
	}
}

func TestInstallRingRejectsDuplicateFingerprint(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	keys := []impl.KeySpec{
		currentKey(2, "fp-shared", 100),
		currentKey(1, "fp-shared", 90),
	}
	if err := r.InstallRing("peer-a", keys, 2, 100); !errors.Is(err, impl.ErrDuplicateFingerprint) {
		t.Fatalf("duplicate fingerprint error = %v, want ErrDuplicateFingerprint", err)
	}
	if _, ok := r.CurrentGeneration("peer-a"); ok {
		t.Fatal("rejected ring published a generation")
	}
	if got := len(r.KeyFingerprints("peer-a")); got != 0 {
		t.Fatalf("rejected ring published %d keys, want 0", got)
	}
}

func TestInstallRingRejectsGenerationRollback(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 5, 100)
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(4, "fp-older", 110)}, 4, 110); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("rollback generation error = %v, want ErrStaleGeneration", err)
	}
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(5, "fp-same", 110)}, 5, 110); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("equal generation error = %v, want ErrStaleGeneration", err)
	}
	gen, ok := r.CurrentGeneration("peer-a")
	if !ok || gen != 5 {
		t.Fatalf("generation after rejected installs = %d/%v, want 5/true", gen, ok)
	}
}

func TestInstallRingEnforcesKeyBudget(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxKeysPerPeer = 2
	r := impl.NewTcpMd5KeyRotation(cfg)
	keys := []impl.KeySpec{
		currentKey(3, "fp-a", 100),
		currentKey(2, "fp-b", 90),
		currentKey(1, "fp-c", 80),
	}
	if err := r.InstallRing("peer-a", keys, 3, 100); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("key budget error = %v, want ErrKeyBudget", err)
	}
	if _, ok := r.CurrentGeneration("peer-a"); ok {
		t.Fatal("over-budget ring published a generation")
	}
}

func TestInstallRingEnforcesKeyLength(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	short := impl.KeySpec{Generation: 1, Key: []byte("short"), Fingerprint: "fp-short", AddedAt: 100}
	if err := r.InstallRing("peer-a", []impl.KeySpec{short}, 1, 100); !errors.Is(err, impl.ErrKeyLength) {
		t.Fatalf("short key error = %v, want ErrKeyLength", err)
	}
	long := impl.KeySpec{Generation: 1, Key: []byte("0123456789abcdef0123456789abcdef!"), Fingerprint: "fp-long", AddedAt: 100}
	if err := r.InstallRing("peer-a", []impl.KeySpec{long}, 1, 100); !errors.Is(err, impl.ErrKeyLength) {
		t.Fatalf("long key error = %v, want ErrKeyLength", err)
	}
}

func TestInstallRingEnforcesGraceWindow(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxGraceTicks = 50
	r := impl.NewTcpMd5KeyRotation(cfg)
	keys := []impl.KeySpec{
		currentKey(2, "fp-current", 100),
		currentKey(1, "fp-previous", 30),
	}
	if err := r.InstallRing("peer-a", keys, 2, 100); !errors.Is(err, impl.ErrGraceWindow) {
		t.Fatalf("grace window error = %v, want ErrGraceWindow", err)
	}
	if _, ok := r.CurrentGeneration("peer-a"); ok {
		t.Fatal("out-of-grace ring published a generation")
	}
}

func TestBindConnectionUsesCurrentGeneration(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	binding, err := r.BindConnection("peer-a", "conn-1", 120)
	if err != nil {
		t.Fatalf("BindConnection failed: %v", err)
	}
	if binding.Generation != 2 || binding.BoundAt != 120 || binding.Peer != "peer-a" {
		t.Fatalf("binding = %+v, want generation 2 at tick 120", binding)
	}
	again, err := r.BindConnection("peer-a", "conn-1", 130)
	if err != nil {
		t.Fatalf("repeat BindConnection failed: %v", err)
	}
	if again.BoundAt != binding.BoundAt || again.Generation != binding.Generation {
		t.Fatalf("repeat binding = %+v, want the original %+v", again, binding)
	}
	if got := len(r.Bindings("peer-a")); got != 1 {
		t.Fatalf("bindings = %d, want 1", got)
	}
	if stats := r.Stats("peer-a"); stats.Bindings != 1 {
		t.Fatalf("stats bindings = %d, want 1", stats.Bindings)
	}
}

func TestSignSegmentUsesBoundGeneration(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	if _, err := r.SignSegment("peer-a", "conn-missing", 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("unbound sign error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.BindConnection("peer-a", "conn-1", 120); err != nil {
		t.Fatalf("BindConnection failed: %v", err)
	}
	outcome, err := r.SignSegment("peer-a", "conn-1", 121)
	if err != nil {
		t.Fatalf("SignSegment failed: %v", err)
	}
	if !outcome.Accepted || outcome.Generation != 2 || outcome.Reason != impl.ReasonCurrent {
		t.Fatalf("sign outcome = %+v, want accepted current generation 2", outcome)
	}
	if stats := r.Stats("peer-a"); stats.Signs != 1 {
		t.Fatalf("signs = %d, want 1", stats.Signs)
	}
}

func TestVerifySegmentAcceptsCurrentKey(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	outcome, err := r.VerifySegment("peer-a", 2, "fp-current", 105)
	if err != nil {
		t.Fatalf("VerifySegment failed: %v", err)
	}
	if !outcome.Accepted || outcome.Reason != impl.ReasonCurrent || outcome.Fingerprint != "fp-current" {
		t.Fatalf("verify outcome = %+v, want accepted current key", outcome)
	}
	rejected, err := r.VerifySegment("peer-a", 2, "fp-unknown", 106)
	if err != nil {
		t.Fatalf("unknown fingerprint returned error: %v", err)
	}
	if rejected.Accepted || rejected.Reason != impl.ReasonUnknownKey {
		t.Fatalf("unknown fingerprint outcome = %+v, want rejection", rejected)
	}
	if stats := r.Stats("peer-a"); stats.Verifies != 2 || stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("verify stats = %+v, want 2 verifies with one accept and one reject", stats)
	}
}

func TestExpireGraceRemovesPreviousKey(t *testing.T) {
	cfg := testRotationConfig()
	cfg.MaxGraceTicks = 50
	r := impl.NewTcpMd5KeyRotation(cfg)
	keys := []impl.KeySpec{
		currentKey(2, "fp-current", 100),
		currentKey(1, "fp-previous", 90),
	}
	if err := r.InstallRing("peer-a", keys, 2, 100); err != nil {
		t.Fatalf("InstallRing failed: %v", err)
	}
	if removed := r.ExpireGrace("peer-a", 149); removed != 0 {
		t.Fatalf("expire inside grace removed %d keys, want 0", removed)
	}
	if removed := r.ExpireGrace("peer-a", 151); removed != 1 {
		t.Fatalf("expire after grace removed %d keys, want 1", removed)
	}
	fps := r.KeyFingerprints("peer-a")
	if len(fps) != 1 || fps[0].Fingerprint != "fp-current" {
		t.Fatalf("keys after expiry = %+v, want only the current key", fps)
	}
	if stats := r.Stats("peer-a"); stats.Expired != 1 {
		t.Fatalf("expired counter = %d, want 1", stats.Expired)
	}
}

func TestRecordFailureFreezesAtBudget(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	for i := 0; i < 3; i++ {
		if err := r.RecordFailure("peer-a", 100+int64(i)); err != nil {
			t.Fatalf("failure %d returned error: %v", i+1, err)
		}
	}
	if r.Frozen("peer-a") {
		t.Fatal("peer frozen before the budget was exceeded")
	}
	if err := r.RecordFailure("peer-a", 104); !errors.Is(err, impl.ErrPeerFrozen) {
		t.Fatalf("over-budget failure error = %v, want ErrPeerFrozen", err)
	}
	if !r.Frozen("peer-a") {
		t.Fatal("peer not frozen after the budget was exceeded")
	}
	if stats := r.Stats("peer-a"); stats.Failures != 4 || !stats.Frozen {
		t.Fatalf("frozen stats = %+v, want 4 failures and frozen", stats)
	}
}

func TestFrozenPeerRejectsRotationUntilReset(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	for i := 0; i < 4; i++ {
		_ = r.RecordFailure("peer-a", 100+int64(i))
	}
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(3, "fp-next", 120)}, 3, 120); !errors.Is(err, impl.ErrPeerFrozen) {
		t.Fatalf("frozen rotation error = %v, want ErrPeerFrozen", err)
	}
	if gen, _ := r.CurrentGeneration("peer-a"); gen != 2 {
		t.Fatalf("generation while frozen = %d, want 2", gen)
	}
	if err := r.ResetFailures("peer-a"); err != nil {
		t.Fatalf("ResetFailures failed: %v", err)
	}
	if r.Frozen("peer-a") {
		t.Fatal("peer still frozen after reset")
	}
	if err := r.InstallRing("peer-a", []impl.KeySpec{currentKey(3, "fp-next", 120)}, 3, 120); err != nil {
		t.Fatalf("rotation after reset failed: %v", err)
	}
}

func TestStatsCountRotationsAndVerifications(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	installTestRing(t, r, "peer-a", 3, 120)
	if _, err := r.VerifySegment("peer-a", 3, "fp-current", 121); err != nil {
		t.Fatalf("VerifySegment failed: %v", err)
	}
	if _, err := r.VerifySegment("peer-a", 3, "fp-unknown", 122); err != nil {
		t.Fatalf("VerifySegment failed: %v", err)
	}
	stats := r.Stats("peer-a")
	if stats.Rotations != 2 || stats.Verifies != 2 || stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want 2 rotations and 2 verifies", stats)
	}
	if other := r.Stats("peer-b"); other.Rotations != 0 {
		t.Fatalf("stats of an untouched peer = %+v, want zeros", other)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	if _, err := r.BindConnection("peer-a", "conn-1", 120); err != nil {
		t.Fatalf("BindConnection failed: %v", err)
	}
	if _, err := r.VerifySegment("peer-a", 2, "fp-current", 121); err != nil {
		t.Fatalf("VerifySegment failed: %v", err)
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTcpMd5KeyRotation(testRotationConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gen, ok := restored.CurrentGeneration("peer-a")
	if !ok || gen != 2 {
		t.Fatalf("restored generation = %d/%v, want 2/true", gen, ok)
	}
	if got := len(restored.KeyFingerprints("peer-a")); got != 2 {
		t.Fatalf("restored keys = %d, want 2", got)
	}
	if got := len(restored.Bindings("peer-a")); got != 1 {
		t.Fatalf("restored bindings = %d, want 1", got)
	}
	if got := restored.Stats("peer-a"); got != r.Stats("peer-a") {
		t.Fatalf("restored stats = %+v, want %+v", got, r.Stats("peer-a"))
	}
}

func TestRestoreRejectsStaleAndMalformed(t *testing.T) {
	r := impl.NewTcpMd5KeyRotation(testRotationConfig())
	installTestRing(t, r, "peer-a", 2, 100)
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	installTestRing(t, r, "peer-a", 3, 120)
	if err := r.Restore(snap); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale restore error = %v, want ErrStaleGeneration", err)
	}
	if gen, _ := r.CurrentGeneration("peer-a"); gen != 3 {
		t.Fatalf("generation after stale restore = %d, want 3", gen)
	}
	if err := r.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if gen, _ := r.CurrentGeneration("peer-a"); gen != 3 {
		t.Fatalf("generation after malformed restore = %d, want 3", gen)
	}
}
