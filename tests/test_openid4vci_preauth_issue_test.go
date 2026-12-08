package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-20"
)

var issuanceNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

var holderPrivateKey = []byte("holder-private-key")
var holderPublicKey = []byte("holder-public-key")

func defaultIssueConfig() impl.IssueConfig {
	return impl.IssueConfig{
		MaxProofBytes:        512,
		MaxTxAttempts:        3,
		CodeLifetime:         5 * time.Minute,
		TokenLifetime:        2 * time.Minute,
		MaxCredentialConfigs: 4,
		MaxPinnedVersions:    4,
	}
}

func newIssuer(t *testing.T) *impl.Openid4vciPreauthIssue {
	t.Helper()
	svc := impl.NewOpenid4vciPreauthIssue(defaultIssueConfig())
	svc.SetNow(issuanceNow)
	return svc
}

func sampleCredentialConfig() impl.CredentialConfig {
	return impl.CredentialConfig{
		ID:              "sd-jwt",
		Version:         "2026-01",
		Format:          "vc+sd-jwt",
		BindingRequired: true,
	}
}

func registerSampleConfig(t *testing.T, svc *impl.Openid4vciPreauthIssue) impl.CredentialConfig {
	t.Helper()
	cfg := sampleCredentialConfig()
	if err := svc.RegisterConfig(cfg); err != nil {
		t.Fatalf("RegisterConfig failed: %v", err)
	}
	return cfg
}

func createOffer(t *testing.T, svc *impl.Openid4vciPreauthIssue, txCode string) impl.Offer {
	t.Helper()
	offer, err := svc.CreateOffer("https://issuer.example", "sd-jwt", txCode)
	if err != nil {
		t.Fatalf("CreateOffer failed: %v", err)
	}
	return offer
}

func exchangeOffer(t *testing.T, svc *impl.Openid4vciPreauthIssue, offer impl.Offer) impl.TokenGrant {
	t.Helper()
	grant, err := svc.ExchangePreAuthCode(offer.PreAuthCode, offer.TxCode)
	if err != nil {
		t.Fatalf("ExchangePreAuthCode failed: %v", err)
	}
	return grant
}

func proofFor(t *testing.T, svc *impl.Openid4vciPreauthIssue, grant impl.TokenGrant, version string) impl.Proof {
	t.Helper()
	proof := impl.Proof{
		Nonce:         grant.Nonce,
		Audience:      "https://issuer.example",
		ConfigID:      "sd-jwt",
		ConfigVersion: version,
		HolderKey:     holderPublicKey,
	}
	signature, err := svc.SignProof(proof, holderPrivateKey)
	if err != nil {
		t.Fatalf("SignProof failed: %v", err)
	}
	proof.Signature = signature
	return proof
}

func TestRegisterConfigRequiresCompleteFields(t *testing.T) {
	svc := newIssuer(t)
	if err := svc.RegisterConfig(impl.CredentialConfig{Version: "v1", Format: "vc"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identifier error = %v, want ErrInvalidRequest", err)
	}
	if err := svc.RegisterConfig(impl.CredentialConfig{ID: "sd-jwt", Format: "vc"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank version error = %v, want ErrInvalidRequest", err)
	}
	if err := svc.RegisterConfig(impl.CredentialConfig{ID: "sd-jwt", Version: "v1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank format error = %v, want ErrInvalidRequest", err)
	}
	cfg := registerSampleConfig(t, svc)
	if err := svc.RegisterConfig(cfg); !errors.Is(err, impl.ErrConfigExists) {
		t.Fatalf("duplicate config error = %v, want ErrConfigExists", err)
	}
}

func TestRegisterConfigBudget(t *testing.T) {
	cfg := defaultIssueConfig()
	cfg.MaxCredentialConfigs = 1
	svc := impl.NewOpenid4vciPreauthIssue(cfg)
	svc.SetNow(issuanceNow)
	registerSampleConfig(t, svc)
	second := impl.CredentialConfig{ID: "mdoc", Version: "v1", Format: "mso-mdoc"}
	if err := svc.RegisterConfig(second); !errors.Is(err, impl.ErrConfigBudget) {
		t.Fatalf("config budget error = %v, want ErrConfigBudget", err)
	}
}

func TestCreateOfferRequiresRegisteredConfig(t *testing.T) {
	svc := newIssuer(t)
	if _, err := svc.CreateOffer("https://issuer.example", "sd-jwt", ""); !errors.Is(err, impl.ErrConfigUnknown) {
		t.Fatalf("unknown config error = %v, want ErrConfigUnknown", err)
	}
	registerSampleConfig(t, svc)
	if _, err := svc.CreateOffer("", "sd-jwt", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
}

func TestCreateOfferPinsConfigVersion(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	first := createOffer(t, svc, "")
	if first.ConfigVersion != "2026-01" || first.PreAuthCode == "" || first.ExpiresAt.IsZero() {
		t.Fatalf("offer = %+v, want a pinned version and a pre-authorized code", first)
	}
	bumped := impl.CredentialConfig{ID: "sd-jwt", Version: "2026-02", Format: "vc+sd-jwt", BindingRequired: true}
	if err := svc.RegisterConfig(bumped); err != nil {
		t.Fatalf("RegisterConfig bump failed: %v", err)
	}
	second := createOffer(t, svc, "")
	if second.ConfigVersion != "2026-02" {
		t.Fatalf("new offer version = %q, want 2026-02", second.ConfigVersion)
	}
	stored, ok := svc.Credential(first.OfferID)
	if ok {
		t.Fatalf("credential lookup for the offer identifier returned %+v", stored)
	}
	if first.ConfigVersion != "2026-01" {
		t.Fatalf("first offer version changed to %q after the config bump", first.ConfigVersion)
	}
	if stats := svc.Stats(); stats.Offers != 2 {
		t.Fatalf("offer counter = %d, want 2", stats.Offers)
	}
}

func TestExchangePreAuthCodeIssuesNonce(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	grant := exchangeOffer(t, svc, offer)
	if grant.AccessToken == "" || grant.Nonce == "" {
		t.Fatalf("grant = %+v, want an access token and a nonce", grant)
	}
	if !grant.ExpiresAt.Equal(issuanceNow.Add(2 * time.Minute)) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, issuanceNow.Add(2*time.Minute))
	}
	if stats := svc.Stats(); stats.Exchanged != 1 {
		t.Fatalf("exchange counter = %d, want 1", stats.Exchanged)
	}
}

func TestExchangePreAuthCodeRejectsExpired(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	svc.SetNow(issuanceNow.Add(6 * time.Minute))
	if _, err := svc.ExchangePreAuthCode(offer.PreAuthCode, offer.TxCode); !errors.Is(err, impl.ErrCodeExpired) {
		t.Fatalf("expired code error = %v, want ErrCodeExpired", err)
	}
	if stats := svc.Stats(); stats.Expired != 1 {
		t.Fatalf("expired counter = %d, want 1", stats.Expired)
	}
}

func TestExchangePreAuthCodeRejectsUnknownCode(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	if _, err := svc.ExchangePreAuthCode("code-that-never-existed", ""); !errors.Is(err, impl.ErrOfferUnknown) {
		t.Fatalf("unknown code error = %v, want ErrOfferUnknown", err)
	}
}

func TestExchangePreAuthCodeRejectsWrongTxCode(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "123456")
	if _, err := svc.ExchangePreAuthCode(offer.PreAuthCode, "000000"); !errors.Is(err, impl.ErrTxCodeInvalid) {
		t.Fatalf("wrong transaction code error = %v, want ErrTxCodeInvalid", err)
	}
	attempts, err := svc.TxAttempts(offer.OfferID)
	if err != nil {
		t.Fatalf("TxAttempts failed: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("transaction code attempts = %d, want 1", attempts)
	}
	if stats := svc.Stats(); stats.TxFailures != 1 {
		t.Fatalf("transaction failure counter = %d, want 1", stats.TxFailures)
	}
}

func TestSubmitProofIssuesBoundCredential(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	grant := exchangeOffer(t, svc, offer)
	credential, err := svc.SubmitProof(grant, proofFor(t, svc, grant, "2026-01"))
	if err != nil {
		t.Fatalf("SubmitProof failed: %v", err)
	}
	if credential.Serial == "" || credential.Credential == "" {
		t.Fatalf("credential = %+v, want a serial and a body", credential)
	}
	if credential.ConfigVersion != "2026-01" || credential.ConfigID != "sd-jwt" {
		t.Fatalf("credential config = %+v, want the pinned 2026-01 config", credential)
	}
	if !bytes.Equal(credential.HolderKey, holderPublicKey) {
		t.Fatalf("credential holder key = %q, want the holder public key", credential.HolderKey)
	}
	if !credential.IssuedAt.Equal(issuanceNow) {
		t.Fatalf("issued at = %v, want %v", credential.IssuedAt, issuanceNow)
	}
	stored, ok := svc.Credential(credential.Serial)
	if !ok || stored.ConfigVersion != credential.ConfigVersion {
		t.Fatalf("stored credential = %+v/%v", stored, ok)
	}
	if stats := svc.Stats(); stats.Issued != 1 {
		t.Fatalf("issued counter = %d, want 1", stats.Issued)
	}
}

func TestSubmitProofRejectsOversizedProof(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	grant := exchangeOffer(t, svc, offer)
	proof := proofFor(t, svc, grant, "2026-01")
	proof.HolderKey = bytes.Repeat([]byte("k"), 1024)
	if _, err := svc.SubmitProof(grant, proof); !errors.Is(err, impl.ErrProofTooLarge) {
		t.Fatalf("oversized proof error = %v, want ErrProofTooLarge", err)
	}
	if stats := svc.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected counter = %d, want 1", stats.Rejected)
	}
}

func TestSubmitProofRejectsBadSignature(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	grant := exchangeOffer(t, svc, offer)
	proof := proofFor(t, svc, grant, "2026-01")
	proof.Signature[0] ^= 0xff
	if _, err := svc.SubmitProof(grant, proof); !errors.Is(err, impl.ErrProofSignature) {
		t.Fatalf("bad proof signature error = %v, want ErrProofSignature", err)
	}
}

func TestSubmitProofRejectsConfigVersionChanged(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	grant := exchangeOffer(t, svc, offer)
	bumped := impl.CredentialConfig{ID: "sd-jwt", Version: "2026-02", Format: "vc+sd-jwt", BindingRequired: true}
	if err := svc.RegisterConfig(bumped); err != nil {
		t.Fatalf("RegisterConfig bump failed: %v", err)
	}
	if _, err := svc.SubmitProof(grant, proofFor(t, svc, grant, "2026-01")); !errors.Is(err, impl.ErrConfigVersionChanged) {
		t.Fatalf("changed config version error = %v, want ErrConfigVersionChanged", err)
	}
	if stats := svc.Stats(); stats.Issued != 0 {
		t.Fatalf("issued counter = %d, want 0", stats.Issued)
	}
}

func TestInvalidateOfferStopsIssuance(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	if err := svc.InvalidateOffer(offer.OfferID); err != nil {
		t.Fatalf("InvalidateOffer failed: %v", err)
	}
	if _, err := svc.ExchangePreAuthCode(offer.PreAuthCode, offer.TxCode); !errors.Is(err, impl.ErrOfferUnknown) {
		t.Fatalf("exchange after invalidation error = %v, want ErrOfferUnknown", err)
	}
	if err := svc.InvalidateOffer(offer.OfferID); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("repeated invalidation error = %v, want ErrStateViolation", err)
	}
	if stats := svc.Stats(); stats.Invalidated != 1 {
		t.Fatalf("invalidated counter = %d, want 1", stats.Invalidated)
	}
}

func TestConcurrentExchangeYieldsOneToken(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.ExchangePreAuthCode(offer.PreAuthCode, offer.TxCode)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	reused := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrCodeReused):
			reused++
		default:
			t.Fatalf("unexpected concurrent error = %v", err)
		}
	}
	if success != 1 || reused != workers-1 {
		t.Fatalf("success/reused = %d/%d, want 1/%d", success, reused, workers-1)
	}
	if stats := svc.Stats(); stats.Exchanged != 1 {
		t.Fatalf("exchange counter = %d, want 1", stats.Exchanged)
	}
}

func TestSnapshotRestoreKeepsConsumedCodes(t *testing.T) {
	svc := newIssuer(t)
	registerSampleConfig(t, svc)
	offer := createOffer(t, svc, "")
	grant := exchangeOffer(t, svc, offer)
	credential, err := svc.SubmitProof(grant, proofFor(t, svc, grant, "2026-01"))
	if err != nil {
		t.Fatalf("SubmitProof failed: %v", err)
	}
	data, err := svc.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOpenid4vciPreauthIssue(impl.IssueConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Credential(credential.Serial)
	if !ok || stored.ConfigVersion != "2026-01" {
		t.Fatalf("restored credential = %+v/%v, want the issued credential", stored, ok)
	}
	if _, err := restored.ExchangePreAuthCode(offer.PreAuthCode, offer.TxCode); !errors.Is(err, impl.ErrCodeReused) {
		t.Fatalf("exchange after restore error = %v, want ErrCodeReused", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Credential(credential.Serial); !ok {
		t.Fatal("rejected restore discarded the existing credentials")
	}
}
