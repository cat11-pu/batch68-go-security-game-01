package task

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-security-session-token-epoch"
)

func testEpochConfig() impl.TokenEpochConfig {
	return impl.TokenEpochConfig{
		MaxEpochs:           4,
		MaxSessionsPerEpoch: 8,
		MaxEpochCompares:    1,
	}
}

func newEpochGate(t *testing.T) *impl.SessionEpochGate {
	t.Helper()
	return impl.NewSessionEpochGate(testEpochConfig())
}

func issueToken(t *testing.T, gate *impl.SessionEpochGate, identity string) impl.EpochToken {
	t.Helper()
	token, err := gate.IssueSession(identity)
	if err != nil {
		t.Fatalf("IssueSession(%s): %v", identity, err)
	}
	return token
}

func TestSessionEpochGateStartsAtFirstEpoch(t *testing.T) {
	gate := newEpochGate(t)
	if got := gate.Config(); got != testEpochConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testEpochConfig())
	}
	if got := gate.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	manifest := gate.EpochManifest()
	if len(manifest) != 1 {
		t.Fatalf("EpochManifest() returned %d epochs, want 1", len(manifest))
	}
	if manifest[0].Number != 1 || manifest[0].State != impl.EpochStateActive || manifest[0].Issued != 0 {
		t.Fatalf("EpochManifest()[0] = %+v, want the empty first epoch", manifest[0])
	}
	if _, ok := gate.Lookup("sess-1"); ok {
		t.Fatal("Lookup reported a session that was never issued")
	}
	stats := gate.Stats()
	if stats.Issued != 0 || stats.Validated != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want a clean gate", stats)
	}
}

func TestConfigureBoundsEpochCapacity(t *testing.T) {
	gate := newEpochGate(t)
	tight := impl.TokenEpochConfig{MaxEpochs: 2, MaxSessionsPerEpoch: 2, MaxEpochCompares: 1}
	if err := gate.Configure(tight); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := gate.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	issueToken(t, gate, "alice")
	issueToken(t, gate, "bob")
	if _, err := gate.IssueSession("carol"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("IssueSession past the configured capacity = %v, want ErrSessionLimit", err)
	}
	manifest := gate.EpochManifest()
	if len(manifest) != 1 || manifest[0].Issued != 2 {
		t.Fatalf("EpochManifest() = %+v, want one epoch with two sessions", manifest)
	}
	stats := gate.Stats()
	if stats.Issued != 2 || stats.Rejected != 1 || stats.ActiveSessions != 2 {
		t.Fatalf("Stats() = %+v, want two sessions and one rejection", stats)
	}
}

func TestIssueSessionReturnsSequentialIdentifiers(t *testing.T) {
	gate := newEpochGate(t)
	first := issueToken(t, gate, "alice")
	if first.ID != "sess-1" || first.Identity != "alice" || first.Epoch != 1 {
		t.Fatalf("first token = %+v, want sess-1/alice at epoch 1", first)
	}
	second := issueToken(t, gate, "bob")
	if second.ID != "sess-2" || second.Identity != "bob" || second.Epoch != 1 {
		t.Fatalf("second token = %+v, want sess-2/bob at epoch 1", second)
	}
	stored, ok := gate.Lookup("sess-1")
	if !ok || stored.Identity != "alice" || stored.Epoch != 1 {
		t.Fatalf("Lookup(sess-1) = %+v/%v, want the first session", stored, ok)
	}
	if _, ok := gate.Lookup("sess-9"); ok {
		t.Fatal("Lookup reported a session that was never issued")
	}
	stats := gate.Stats()
	if stats.Issued != 2 || stats.ActiveSessions != 2 {
		t.Fatalf("Stats() = %+v, want two issued sessions", stats)
	}
	manifest := gate.EpochManifest()
	if len(manifest) != 1 || manifest[0].Issued != 2 {
		t.Fatalf("EpochManifest() = %+v, want two sessions in the first epoch", manifest)
	}
}

func TestValidateSessionAcceptsCurrentEpochToken(t *testing.T) {
	gate := newEpochGate(t)
	token := issueToken(t, gate, "alice")
	claim, err := gate.ValidateSession(token)
	if err != nil {
		t.Fatalf("ValidateSession: %v", err)
	}
	if claim.ID != token.ID || claim.Identity != "alice" || claim.Epoch != 1 {
		t.Fatalf("claim = %+v, want sess-1/alice at epoch 1", claim)
	}
	stats := gate.Stats()
	if stats.Validated != 1 || stats.EpochCompares != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one validation with one epoch comparison", stats)
	}
}

func TestRotateEpochRetiresPreviousGeneration(t *testing.T) {
	gate := newEpochGate(t)
	issueToken(t, gate, "alice")
	info, err := gate.RotateEpoch()
	if err != nil {
		t.Fatalf("RotateEpoch: %v", err)
	}
	if info.Number != 2 || info.State != impl.EpochStateActive || info.Issued != 0 {
		t.Fatalf("RotateEpoch() = %+v, want the fresh second epoch", info)
	}
	if got := gate.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	manifest := gate.EpochManifest()
	if len(manifest) != 2 {
		t.Fatalf("EpochManifest() returned %d epochs, want 2", len(manifest))
	}
	if manifest[0].Number != 1 || manifest[0].State != impl.EpochStateRetired || manifest[0].Issued != 1 {
		t.Fatalf("EpochManifest()[0] = %+v, want the retired first epoch", manifest[0])
	}
	if manifest[1].Number != 2 || manifest[1].State != impl.EpochStateActive || manifest[1].Issued != 0 {
		t.Fatalf("EpochManifest()[1] = %+v, want the active second epoch", manifest[1])
	}
	token := issueToken(t, gate, "bob")
	if token.Epoch != 2 {
		t.Fatalf("issued token = %+v, want epoch 2", token)
	}
	claim, err := gate.ValidateSession(token)
	if err != nil {
		t.Fatalf("ValidateSession: %v", err)
	}
	if claim.Identity != "bob" || claim.Epoch != 2 {
		t.Fatalf("claim = %+v, want bob at epoch 2", claim)
	}
	stats := gate.Stats()
	if stats.Rotations != 1 || stats.Issued != 2 || stats.Validated != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and two issued sessions", stats)
	}
}

func TestRetiredSessionStopsValidating(t *testing.T) {
	gate := newEpochGate(t)
	token := issueToken(t, gate, "alice")
	if err := gate.RetireSession(token); err != nil {
		t.Fatalf("RetireSession: %v", err)
	}
	if _, ok := gate.Lookup(token.ID); ok {
		t.Fatal("a retired session is still visible")
	}
	if _, err := gate.ValidateSession(token); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("ValidateSession after retirement = %v, want ErrSessionUnknown", err)
	}
	next := issueToken(t, gate, "bob")
	claim, err := gate.ValidateSession(next)
	if err != nil {
		t.Fatalf("ValidateSession for a fresh session: %v", err)
	}
	if claim.Identity != "bob" {
		t.Fatalf("claim = %+v, want bob", claim)
	}
	stats := gate.Stats()
	if stats.Issued != 2 || stats.Validated != 1 || stats.Rejected != 1 || stats.ActiveSessions != 1 {
		t.Fatalf("Stats() = %+v, want one retired and one active session", stats)
	}
}

func TestEpochRetentionDropsOldestGeneration(t *testing.T) {
	gate := newEpochGate(t)
	for i := 0; i < 4; i++ {
		if _, err := gate.RotateEpoch(); err != nil {
			t.Fatalf("RotateEpoch: %v", err)
		}
	}
	if got := gate.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	manifest := gate.EpochManifest()
	if len(manifest) != 4 {
		t.Fatalf("EpochManifest() returned %d epochs, want the configured 4", len(manifest))
	}
	if manifest[0].Number != 2 || manifest[0].State != impl.EpochStateRetired {
		t.Fatalf("EpochManifest()[0] = %+v, want the oldest retained epoch to be 2", manifest[0])
	}
	if manifest[3].Number != 5 || manifest[3].State != impl.EpochStateActive {
		t.Fatalf("EpochManifest()[3] = %+v, want epoch 5 active", manifest[3])
	}
	token := issueToken(t, gate, "alice")
	if token.Epoch != 5 {
		t.Fatalf("issued token = %+v, want epoch 5", token)
	}
	if _, err := gate.ValidateSession(token); err != nil {
		t.Fatalf("ValidateSession: %v", err)
	}
	stats := gate.Stats()
	if stats.Rotations != 4 || stats.RetainedEpochs != 4 {
		t.Fatalf("Stats() = %+v, want four rotations and four retained epochs", stats)
	}
}

func TestIssueSessionRejectsBlankIdentity(t *testing.T) {
	gate := newEpochGate(t)
	if _, err := gate.IssueSession(""); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("IssueSession with an empty identity = %v, want ErrInvalidIdentity", err)
	}
	if _, err := gate.IssueSession("   "); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("IssueSession with a blank identity = %v, want ErrInvalidIdentity", err)
	}
	if _, ok := gate.Lookup("sess-1"); ok {
		t.Fatal("a rejected identity produced a session")
	}
	stats := gate.Stats()
	if stats.Issued != 0 || stats.Rejected != 2 || stats.ActiveSessions != 0 {
		t.Fatalf("Stats() = %+v, want two rejections and no sessions", stats)
	}
	if manifest := gate.EpochManifest(); len(manifest) != 1 || manifest[0].Issued != 0 {
		t.Fatalf("EpochManifest() = %+v, want no issued session", manifest)
	}
}

func TestValidateSessionRejectsTamperedProof(t *testing.T) {
	gate := newEpochGate(t)
	token := issueToken(t, gate, "alice")
	tampered := token
	tampered.Proof = append(append([]byte(nil), token.Proof...), 0x7f)
	if _, err := gate.ValidateSession(tampered); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("ValidateSession with a tampered proof = %v, want ErrInvalidToken", err)
	}
	claim, err := gate.ValidateSession(token)
	if err != nil {
		t.Fatalf("ValidateSession for the untouched token: %v", err)
	}
	if claim.Identity != "alice" {
		t.Fatalf("claim = %+v, want alice", claim)
	}
	stats := gate.Stats()
	if stats.Validated != 1 || stats.Rejected != 1 || stats.EpochCompares != 2 {
		t.Fatalf("Stats() = %+v, want one success and one rejection", stats)
	}
}

func TestValidateSessionRejectsUnknownEpoch(t *testing.T) {
	gate := newEpochGate(t)
	token := issueToken(t, gate, "alice")
	tampered := token
	tampered.Epoch = 99
	if _, err := gate.ValidateSession(tampered); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("ValidateSession for an unknown epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := gate.ValidateSession(token); err != nil {
		t.Fatalf("ValidateSession for the untouched token: %v", err)
	}
	stats := gate.Stats()
	if stats.Rejected != 1 || stats.Validated != 1 {
		t.Fatalf("Stats() = %+v, want one rejection and one success", stats)
	}
}

func TestIssueSessionStopsAtConfiguredCapacity(t *testing.T) {
	cfg := testEpochConfig()
	cfg.MaxSessionsPerEpoch = 2
	gate := impl.NewSessionEpochGate(cfg)
	issueToken(t, gate, "alice")
	issueToken(t, gate, "bob")
	if _, err := gate.IssueSession("carol"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("IssueSession past the per-epoch capacity = %v, want ErrSessionLimit", err)
	}
	stats := gate.Stats()
	if stats.Issued != 2 || stats.Rejected != 1 || stats.ActiveSessions != 2 {
		t.Fatalf("Stats() = %+v, want two sessions and one rejection", stats)
	}
	if _, err := gate.RotateEpoch(); err != nil {
		t.Fatalf("RotateEpoch: %v", err)
	}
	token := issueToken(t, gate, "carol")
	if token.Epoch != 2 {
		t.Fatalf("issued token = %+v, want a fresh epoch after rotation", token)
	}
	manifest := gate.EpochManifest()
	if len(manifest) != 2 || manifest[1].Issued != 1 {
		t.Fatalf("EpochManifest() = %+v, want one session in the new epoch", manifest)
	}
}

func TestValidationUsesOneEpochComparison(t *testing.T) {
	cfg := testEpochConfig()
	cfg.MaxEpochs = 6
	gate := impl.NewSessionEpochGate(cfg)
	for i := 0; i < 3; i++ {
		if _, err := gate.RotateEpoch(); err != nil {
			t.Fatalf("RotateEpoch: %v", err)
		}
	}
	tokens := make([]impl.EpochToken, 4)
	for i := range tokens {
		tokens[i] = issueToken(t, gate, fmt.Sprintf("member-%d", i))
		if tokens[i].Epoch != 4 {
			t.Fatalf("token %d = %+v, want epoch 4", i, tokens[i])
		}
	}
	start := gate.Stats().EpochCompares
	for i, token := range tokens {
		if _, err := gate.ValidateSession(token); err != nil {
			t.Fatalf("ValidateSession(%d): %v", i, err)
		}
	}
	delta := gate.Stats().EpochCompares - start
	if delta != int64(len(tokens)) {
		t.Fatalf("epoch comparisons grew by %d for %d validations, want exactly one per validation", delta, len(tokens))
	}
	if stats := gate.Stats(); stats.Validated != int64(len(tokens)) {
		t.Fatalf("Stats().Validated = %d, want %d", stats.Validated, len(tokens))
	}
}

func TestCheckpointKeepsIssuedSessionUsable(t *testing.T) {
	gate := newEpochGate(t)
	token := issueToken(t, gate, "alice")
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewSessionEpochGate(impl.TokenEpochConfig{MaxEpochs: 6, MaxSessionsPerEpoch: 8, MaxEpochCompares: 1})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	stored, ok := fresh.Lookup(token.ID)
	if !ok || stored.ID != token.ID || stored.Identity != "alice" {
		t.Fatalf("Lookup(%s) after restore = %+v/%v, want the checkpointed session", token.ID, stored, ok)
	}
	next := issueToken(t, fresh, "bob")
	claim, err := fresh.ValidateSession(next)
	if err != nil {
		t.Fatalf("ValidateSession after restore: %v", err)
	}
	if claim.Identity != "bob" {
		t.Fatalf("claim = %+v, want bob", claim)
	}
}

func TestCheckpointRejectsMalformedPayload(t *testing.T) {
	gate := newEpochGate(t)
	token := issueToken(t, gate, "alice")
	good, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(good) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(good))
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-snapshot"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := gate.Restore(payload); !errors.Is(err, impl.ErrBadEpochSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadEpochSnapshot", i, len(payload), err)
		}
	}
	claim, err := gate.ValidateSession(token)
	if err != nil {
		t.Fatalf("ValidateSession after rejected payloads: %v", err)
	}
	if claim.Identity != "alice" {
		t.Fatalf("claim = %+v, want alice", claim)
	}
}

func TestSessionValidationHandlesParallelCallers(t *testing.T) {
	gate := newEpochGate(t)
	tokens := make([]impl.EpochToken, 8)
	for i := range tokens {
		tokens[i] = issueToken(t, gate, fmt.Sprintf("member-%d", i))
	}
	var failures int64
	var wg sync.WaitGroup
	claims := make([]impl.EpochClaim, len(tokens))
	for i := range tokens {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			claim, err := gate.ValidateSession(tokens[index])
			if err != nil {
				atomic.AddInt64(&failures, 1)
				return
			}
			if claim.Identity != tokens[index].Identity {
				atomic.AddInt64(&failures, 1)
				return
			}
			claims[index] = claim
		}(i)
	}
	wg.Wait()
	if failures != 0 {
		t.Fatalf("%d concurrent validations failed, want none", failures)
	}
	for i := range tokens {
		if claims[i].ID != tokens[i].ID || claims[i].Identity != tokens[i].Identity {
			t.Fatalf("claim %d = %+v, want token %+v", i, claims[i], tokens[i])
		}
	}
	stats := gate.Stats()
	if stats.Validated != int64(len(tokens)) || stats.EpochCompares != int64(len(tokens)) {
		t.Fatalf("Stats() = %+v, want one validation and one comparison per token", stats)
	}
}
