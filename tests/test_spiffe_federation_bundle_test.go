package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-16"
)

var federationNow = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

const (
	alphaDomain = "alpha.example"
	betaDomain  = "beta.example"
)

func defaultBundleConfig() impl.BundleConfig {
	return impl.BundleConfig{
		MaxBundleBytes: 4096,
		MaxKeys:        4,
		MaxBundles:     8,
		MinRefreshHint: 5 * time.Second,
		MaxRefreshHint: time.Hour,
		MaxClockSkew:   30 * time.Second,
		EndpointKeys: map[string][]byte{
			alphaDomain: []byte("alpha-endpoint-key"),
			betaDomain:  []byte("beta-endpoint-key"),
		},
	}
}

func newFederationRegistry(t *testing.T) *impl.SpiffeFederationBundle {
	t.Helper()
	r := impl.NewSpiffeFederationBundle(defaultBundleConfig())
	r.SetNow(federationNow)
	return r
}

func sampleFederationBundle(domain string, sequence uint64) impl.FederationBundle {
	return impl.FederationBundle{
		TrustDomain: domain,
		Sequence:    sequence,
		RefreshHint: time.Minute,
		Keys: []impl.BundleKey{
			{
				KeyID:    "key-a",
				Purpose:  "token",
				Material: []byte("material-a"),
				NotAfter: federationNow.Add(30 * time.Minute),
			},
		},
		Roots:     []string{"root-a"},
		NotBefore: federationNow.Add(-time.Minute),
		NotAfter:  federationNow.Add(time.Hour),
	}
}

func signFederationBundle(t *testing.T, r *impl.SpiffeFederationBundle, b impl.FederationBundle) []byte {
	t.Helper()
	sig, err := r.SignBundle(b, r.Config().EndpointKeys[b.TrustDomain])
	if err != nil {
		t.Fatalf("SignBundle failed: %v", err)
	}
	return sig
}

func activateFederationBundle(t *testing.T, r *impl.SpiffeFederationBundle, b impl.FederationBundle) {
	t.Helper()
	if _, err := r.IngestBundle(b, signFederationBundle(t, r, b)); err != nil {
		t.Fatalf("IngestBundle failed: %v", err)
	}
	if _, err := r.ActivateBundle(b.TrustDomain); err != nil {
		t.Fatalf("ActivateBundle failed: %v", err)
	}
}

func tokenEvidence(domain, keyID string) impl.PeerEvidence {
	return impl.PeerEvidence{
		DeclaredDomain: domain,
		BundleDomain:   domain,
		KeyID:          keyID,
		Purpose:        "token",
	}
}

func signPeerEvidence(t *testing.T, r *impl.SpiffeFederationBundle, ev impl.PeerEvidence, material []byte) impl.PeerEvidence {
	t.Helper()
	sig, err := r.SignEvidence(ev, material)
	if err != nil {
		t.Fatalf("SignEvidence failed: %v", err)
	}
	ev.Signature = sig
	return ev
}

func TestIngestBundleRejectsOversizedPayload(t *testing.T) {
	cfg := defaultBundleConfig()
	cfg.MaxBundleBytes = 32
	r := impl.NewSpiffeFederationBundle(cfg)
	r.SetNow(federationNow)
	bundle := sampleFederationBundle(alphaDomain, 3)
	if _, err := r.IngestBundle(bundle, signFederationBundle(t, r, bundle)); !errors.Is(err, impl.ErrBundleTooLarge) {
		t.Fatalf("oversized bundle error = %v, want ErrBundleTooLarge", err)
	}
	if _, ok := r.Bundle(alphaDomain); ok {
		t.Fatal("oversized bundle became the active view")
	}
	if stats := r.Stats(); stats.Ingested != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no ingest and one rejection", stats)
	}
}

func TestIngestBundleRejectsInvalidEndpointSignature(t *testing.T) {
	r := newFederationRegistry(t)
	bundle := sampleFederationBundle(alphaDomain, 3)
	sig := signFederationBundle(t, r, bundle)
	sig[0] ^= 0xff
	if _, err := r.IngestBundle(bundle, sig); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("bad endpoint signature error = %v, want ErrSignatureInvalid", err)
	}
	if state, ok := r.State(alphaDomain); ok && state != impl.BundleNone {
		t.Fatalf("state after invalid signature = %v, want no bundle", state)
	}
	if _, err := r.ActivateBundle(alphaDomain); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("activate after rejected ingest error = %v, want ErrStateViolation", err)
	}
}

func TestIngestBundleRejectsRefreshHintOutsideBounds(t *testing.T) {
	r := newFederationRegistry(t)
	tooShort := sampleFederationBundle(alphaDomain, 2)
	tooShort.RefreshHint = time.Second
	if _, err := r.IngestBundle(tooShort, signFederationBundle(t, r, tooShort)); !errors.Is(err, impl.ErrRefreshHint) {
		t.Fatalf("short refresh hint error = %v, want ErrRefreshHint", err)
	}
	tooLong := sampleFederationBundle(alphaDomain, 2)
	tooLong.RefreshHint = 3 * time.Hour
	if _, err := r.IngestBundle(tooLong, signFederationBundle(t, r, tooLong)); !errors.Is(err, impl.ErrRefreshHint) {
		t.Fatalf("long refresh hint error = %v, want ErrRefreshHint", err)
	}
	if stats := r.Stats(); stats.Rejected != 2 {
		t.Fatalf("rejected bundles = %d, want 2", stats.Rejected)
	}
}

func TestIngestBundleRejectsKeyBudget(t *testing.T) {
	cfg := defaultBundleConfig()
	cfg.MaxKeys = 1
	r := impl.NewSpiffeFederationBundle(cfg)
	r.SetNow(federationNow)
	bundle := sampleFederationBundle(alphaDomain, 2)
	bundle.Keys = append(bundle.Keys, impl.BundleKey{
		KeyID:    "key-b",
		Purpose:  "cert",
		Material: []byte("material-b"),
		NotAfter: federationNow.Add(20 * time.Minute),
	})
	if _, err := r.IngestBundle(bundle, signFederationBundle(t, r, bundle)); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("key budget error = %v, want ErrKeyBudget", err)
	}
	if _, ok := r.Bundle(alphaDomain); ok {
		t.Fatal("bundle above the key budget became active")
	}
}

func TestIngestBundleRejectsDuplicateKeyPurpose(t *testing.T) {
	r := newFederationRegistry(t)
	bundle := sampleFederationBundle(alphaDomain, 2)
	bundle.Keys = append(bundle.Keys, impl.BundleKey{
		KeyID:    "key-a",
		Purpose:  "token",
		Material: []byte("material-duplicate"),
		NotAfter: federationNow.Add(20 * time.Minute),
	})
	if _, err := r.IngestBundle(bundle, signFederationBundle(t, r, bundle)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate key purpose error = %v, want ErrInvalidRequest", err)
	}
}

func TestIngestBundleActivatesAndAdvancesSequence(t *testing.T) {
	r := newFederationRegistry(t)
	first := sampleFederationBundle(alphaDomain, 4)
	activateFederationBundle(t, r, first)
	active, ok := r.Bundle(alphaDomain)
	if !ok {
		t.Fatal("Bundle lost the activated bundle")
	}
	if active.Sequence != 4 || active.TrustDomain != alphaDomain {
		t.Fatalf("active bundle = %+v, want sequence 4 of %s", active, alphaDomain)
	}
	if state, ok := r.State(alphaDomain); !ok || state != impl.BundleActive {
		t.Fatalf("state = %v/%v, want active", state, ok)
	}
	second := sampleFederationBundle(alphaDomain, 6)
	activateFederationBundle(t, r, second)
	advanced, _ := r.Bundle(alphaDomain)
	if advanced.Sequence != 6 {
		t.Fatalf("sequence after second activation = %d, want 6", advanced.Sequence)
	}
	if stats := r.Stats(); stats.Ingested != 2 || stats.Activated != 2 {
		t.Fatalf("stats = %+v, want two ingests and two activations", stats)
	}
}

func TestActivateBundleRequiresVerifiedCopy(t *testing.T) {
	r := newFederationRegistry(t)
	if _, err := r.ActivateBundle(alphaDomain); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("activate without ingest error = %v, want ErrStateViolation", err)
	}
	bundle := sampleFederationBundle(alphaDomain, 5)
	if _, err := r.IngestBundle(bundle, signFederationBundle(t, r, bundle)); err != nil {
		t.Fatalf("IngestBundle failed: %v", err)
	}
	if state, ok := r.State(alphaDomain); !ok || state != impl.BundleVerified {
		t.Fatalf("state after ingest = %v/%v, want verified", state, ok)
	}
	if _, ok := r.Bundle(alphaDomain); ok {
		t.Fatal("ingested bundle was exposed as active before activation")
	}
}

func TestVerifyPeerReturnsBoundContext(t *testing.T) {
	r := newFederationRegistry(t)
	activateFederationBundle(t, r, sampleFederationBundle(alphaDomain, 7))
	ev := signPeerEvidence(t, r, tokenEvidence(alphaDomain, "key-a"), []byte("material-a"))
	ctx, err := r.VerifyPeer(ev)
	if err != nil {
		t.Fatalf("VerifyPeer failed: %v", err)
	}
	if ctx.TrustDomain != alphaDomain || ctx.KeyID != "key-a" || ctx.Purpose != "token" {
		t.Fatalf("peer context = %+v, want alpha key-a token", ctx)
	}
	if ctx.BundleSequence != 7 {
		t.Fatalf("peer context sequence = %d, want 7", ctx.BundleSequence)
	}
	if !ctx.VerifiedAt.Equal(federationNow) {
		t.Fatalf("verified at = %v, want %v", ctx.VerifiedAt, federationNow)
	}
}

func TestVerifyPeerRejectsPurposeMismatch(t *testing.T) {
	r := newFederationRegistry(t)
	activateFederationBundle(t, r, sampleFederationBundle(alphaDomain, 7))
	ev := tokenEvidence(alphaDomain, "key-a")
	ev.Purpose = "cert"
	ev = signPeerEvidence(t, r, ev, []byte("material-a"))
	if _, err := r.VerifyPeer(ev); !errors.Is(err, impl.ErrPurposeMismatch) {
		t.Fatalf("purpose mismatch error = %v, want ErrPurposeMismatch", err)
	}
}

func TestVerifyPeerRejectsUnknownKey(t *testing.T) {
	r := newFederationRegistry(t)
	activateFederationBundle(t, r, sampleFederationBundle(alphaDomain, 7))
	ev := signPeerEvidence(t, r, tokenEvidence(alphaDomain, "key-z"), []byte("material-a"))
	if _, err := r.VerifyPeer(ev); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
}

func TestRotateKeyKeepsOldKeyAndEnforcesBudget(t *testing.T) {
	cfg := defaultBundleConfig()
	cfg.MaxKeys = 2
	r := impl.NewSpiffeFederationBundle(cfg)
	r.SetNow(federationNow)
	activateFederationBundle(t, r, sampleFederationBundle(alphaDomain, 4))
	rotated, err := r.RotateKey(alphaDomain, impl.BundleKey{
		KeyID:    "key-b",
		Purpose:  "token",
		Material: []byte("material-b"),
		NotAfter: federationNow.Add(20 * time.Minute),
	})
	if err != nil {
		t.Fatalf("RotateKey failed: %v", err)
	}
	if rotated != impl.BundleRotating {
		t.Fatalf("state after rotation = %v, want rotating", rotated)
	}
	keys, err := r.Keys(alphaDomain)
	if err != nil {
		t.Fatalf("Keys failed: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("key count after rotation = %d, want 2", len(keys))
	}
	oldEvidence := signPeerEvidence(t, r, tokenEvidence(alphaDomain, "key-a"), []byte("material-a"))
	if _, err := r.VerifyPeer(oldEvidence); err != nil {
		t.Fatalf("old key failed during overlap: %v", err)
	}
	newEvidence := signPeerEvidence(t, r, tokenEvidence(alphaDomain, "key-b"), []byte("material-b"))
	if _, err := r.VerifyPeer(newEvidence); err != nil {
		t.Fatalf("new key failed after rotation: %v", err)
	}
	if _, err := r.RotateKey(alphaDomain, impl.BundleKey{
		KeyID:    "key-c",
		Purpose:  "token",
		Material: []byte("material-c"),
		NotAfter: federationNow.Add(20 * time.Minute),
	}); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("rotation above the budget error = %v, want ErrKeyBudget", err)
	}
	if stats := r.Stats(); stats.Rotated != 1 {
		t.Fatalf("rotation count = %d, want 1", stats.Rotated)
	}
}

func TestRetireExpiredKeysRemovesOnlyExpired(t *testing.T) {
	r := newFederationRegistry(t)
	bundle := sampleFederationBundle(alphaDomain, 3)
	bundle.Keys = append(bundle.Keys, impl.BundleKey{
		KeyID:    "key-b",
		Purpose:  "cert",
		Material: []byte("material-b"),
		NotAfter: federationNow.Add(10 * time.Minute),
	})
	activateFederationBundle(t, r, bundle)
	r.SetNow(federationNow.Add(2 * time.Minute))
	if removed := r.RetireExpiredKeys(alphaDomain); removed != 1 {
		t.Fatalf("retired keys = %d, want 1", removed)
	}
	keys, err := r.Keys(alphaDomain)
	if err != nil {
		t.Fatalf("Keys failed: %v", err)
	}
	if len(keys) != 1 || keys[0].KeyID != "key-b" {
		t.Fatalf("remaining keys = %+v, want only key-b", keys)
	}
	ev := signPeerEvidence(t, r, tokenEvidence(alphaDomain, "key-a"), []byte("material-a"))
	if _, err := r.VerifyPeer(ev); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("retired key error = %v, want ErrKeyUnknown", err)
	}
	if stats := r.Stats(); stats.Retired != 1 {
		t.Fatalf("retired count = %d, want 1", stats.Retired)
	}
}

func TestRevokeTrustDomainFailsClosed(t *testing.T) {
	r := newFederationRegistry(t)
	activateFederationBundle(t, r, sampleFederationBundle(alphaDomain, 3))
	if err := r.RevokeTrustDomain(alphaDomain); err != nil {
		t.Fatalf("RevokeTrustDomain failed: %v", err)
	}
	if err := r.RevokeTrustDomain(alphaDomain); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("repeated revoke error = %v, want ErrStateViolation", err)
	}
	if state, ok := r.State(alphaDomain); !ok || state != impl.BundleRejected {
		t.Fatalf("state after revoke = %v/%v, want rejected", state, ok)
	}
	ev := signPeerEvidence(t, r, tokenEvidence(alphaDomain, "key-a"), []byte("material-a"))
	if _, err := r.VerifyPeer(ev); !errors.Is(err, impl.ErrTrustDomainRevoked) {
		t.Fatalf("verify after revoke error = %v, want ErrTrustDomainRevoked", err)
	}
}

func TestSnapshotRestoreKeepsBundleAndSequence(t *testing.T) {
	r := newFederationRegistry(t)
	activateFederationBundle(t, r, sampleFederationBundle(alphaDomain, 5))
	activateFederationBundle(t, r, sampleFederationBundle(betaDomain, 8))
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSpiffeFederationBundle(impl.BundleConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), r.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	for domain, want := range map[string]uint64{alphaDomain: 5, betaDomain: 8} {
		bundle, ok := restored.Bundle(domain)
		if !ok || bundle.Sequence != want {
			t.Fatalf("restored bundle of %s = %+v/%v, want sequence %d", domain, bundle, ok, want)
		}
	}
	ev := signPeerEvidence(t, restored, tokenEvidence(alphaDomain, "key-a"), []byte("material-a"))
	if _, err := restored.VerifyPeer(ev); err != nil {
		t.Fatalf("VerifyPeer after restore failed: %v", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Bundle(alphaDomain); !ok {
		t.Fatal("rejected restore discarded the existing view")
	}
}

func TestConcurrentActivateAppliesOnce(t *testing.T) {
	r := newFederationRegistry(t)
	bundle := sampleFederationBundle(alphaDomain, 9)
	if _, err := r.IngestBundle(bundle, signFederationBundle(t, r, bundle)); err != nil {
		t.Fatalf("IngestBundle failed: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.ActivateBundle(alphaDomain)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent ActivateBundle failed: %v", err)
		}
	}
	active, ok := r.Bundle(alphaDomain)
	if !ok || active.Sequence != 9 {
		t.Fatalf("active bundle = %+v/%v, want sequence 9", active, ok)
	}
	if stats := r.Stats(); stats.Activated != 1 {
		t.Fatalf("activation count = %d, want 1", stats.Activated)
	}
}
