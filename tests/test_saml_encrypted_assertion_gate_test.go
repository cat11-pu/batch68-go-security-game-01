package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-13"
)

var samlNow = time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)

type fakeDecryptor struct {
	mu           sync.Mutex
	doc          impl.DecryptedAssertion
	decryptErr   error
	verifyOK     bool
	decryptCalls int
	verifyCalls  int
}

func (f *fakeDecryptor) Decrypt(key impl.EncryptedKey, ciphertext string) (impl.DecryptedAssertion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decryptCalls += 1
	if f.decryptErr != nil {
		return impl.DecryptedAssertion{}, f.decryptErr
	}
	return f.doc, nil
}

func (f *fakeDecryptor) Verify(assertion impl.DecryptedAssertion) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifyCalls += 1
	return f.verifyOK
}

func (f *fakeDecryptor) setDecryptError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decryptErr = err
}

func (f *fakeDecryptor) calls() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.decryptCalls, f.verifyCalls
}

func validDecryptedAssertion() impl.DecryptedAssertion {
	return impl.DecryptedAssertion{
		ID:           "assertion-1",
		Issuer:       "idp",
		Audience:     "sp",
		Recipient:    "sp",
		NotBefore:    samlNow.Add(-time.Minute),
		NotOnOrAfter: samlNow.Add(time.Hour),
		SignedBytes:  []byte("signed-assertion-bytes"),
		Signature:    []byte("signature"),
	}
}

func validEncryptedResponse() impl.EncryptedAssertionResponse {
	return impl.EncryptedAssertionResponse{
		Assertions: []impl.EncryptedAssertion{
			{
				Ciphertext: "ciphertext",
				Keys: []impl.EncryptedKey{
					{Algorithm: "rsa-oaep", Recipient: "sp-cert", Value: "wrapped-key"},
				},
				ContentAlgorithm: "aes256-gcm",
			},
		},
	}
}

func newSamlGate(t *testing.T, fake *fakeDecryptor, maxAttempts int) *impl.SamlEncryptedAssertionGate {
	t.Helper()
	if maxAttempts == 0 {
		maxAttempts = 5
	}
	gate, err := impl.NewSamlEncryptedAssertionGate(impl.GateConfig{
		KeyTransportAlgorithm: "rsa-oaep",
		ContentAlgorithm:      "aes256-gcm",
		RecipientFingerprint:  "sp-cert",
		MaxCiphertextBytes:    64,
		MaxDecryptAttempts:    maxAttempts,
		ClockSkew:             30 * time.Second,
	}, fake)
	if err != nil {
		t.Fatalf("NewSamlEncryptedAssertionGate failed: %v", err)
	}
	gate.SetNow(samlNow)
	if err := gate.SetExpectations(impl.AssertionExpectations{
		Issuer:    "idp",
		Audience:  "sp",
		Recipient: "sp",
	}); err != nil {
		t.Fatalf("SetExpectations failed: %v", err)
	}
	return gate
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	fake := &fakeDecryptor{}
	configs := []impl.GateConfig{
		{KeyTransportAlgorithm: "", ContentAlgorithm: "aes256-gcm", RecipientFingerprint: "sp-cert", MaxCiphertextBytes: 64, MaxDecryptAttempts: 3},
		{KeyTransportAlgorithm: "rsa-oaep", ContentAlgorithm: "", RecipientFingerprint: "sp-cert", MaxCiphertextBytes: 64, MaxDecryptAttempts: 3},
		{KeyTransportAlgorithm: "rsa-oaep", ContentAlgorithm: "aes256-gcm", RecipientFingerprint: "", MaxCiphertextBytes: 64, MaxDecryptAttempts: 3},
		{KeyTransportAlgorithm: "rsa-oaep", ContentAlgorithm: "aes256-gcm", RecipientFingerprint: "sp-cert", MaxCiphertextBytes: 0, MaxDecryptAttempts: 3},
		{KeyTransportAlgorithm: "rsa-oaep", ContentAlgorithm: "aes256-gcm", RecipientFingerprint: "sp-cert", MaxCiphertextBytes: 64, MaxDecryptAttempts: 0},
		{KeyTransportAlgorithm: "rsa-oaep", ContentAlgorithm: "aes256-gcm", RecipientFingerprint: "sp-cert", MaxCiphertextBytes: 64, MaxDecryptAttempts: 3, ClockSkew: -time.Second},
	}
	for index, cfg := range configs {
		if _, err := impl.NewSamlEncryptedAssertionGate(cfg, fake); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", index, err)
		}
	}
}

func TestNewRejectsMissingDecryptor(t *testing.T) {
	if _, err := impl.NewSamlEncryptedAssertionGate(impl.GateConfig{
		KeyTransportAlgorithm: "rsa-oaep",
		ContentAlgorithm:      "aes256-gcm",
		RecipientFingerprint:  "sp-cert",
		MaxCiphertextBytes:    64,
		MaxDecryptAttempts:    3,
	}, nil); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("missing decryptor error = %v, want ErrInvalidConfig", err)
	}
}

func TestProcessConsumesVerifiedAssertion(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	result, err := gate.Process(validEncryptedResponse())
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if result.AssertionID != "assertion-1" {
		t.Fatalf("assertion id = %q, want assertion-1", result.AssertionID)
	}
	if result.Issuer != "idp" || result.Audience != "sp" {
		t.Fatalf("result identity = %q/%q, want idp/sp", result.Issuer, result.Audience)
	}
	if !result.ConsumedAt.Equal(samlNow) {
		t.Fatalf("consumed at = %v, want %v", result.ConsumedAt, samlNow)
	}
	if !gate.Consumed("assertion-1") {
		t.Fatal("assertion not marked consumed")
	}
	stats := gate.Stats()
	if stats.Received != 1 || stats.Decrypted != 1 || stats.Verified != 1 || stats.Consumed != 1 {
		t.Fatalf("stats = %+v, want one received, decrypted, verified and consumed", stats)
	}
	if got := gate.RemainingAttempts(); got != 5 {
		t.Fatalf("remaining attempts = %d, want 5", got)
	}
}

func TestProcessRejectsDuplicateAssertion(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	if _, err := gate.Process(validEncryptedResponse()); err != nil {
		t.Fatalf("first Process failed: %v", err)
	}
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("second Process error = %v, want ErrAssertionRejected", err)
	}
	if got := gate.Stats(); got.Consumed != 1 || got.Rejected != 1 {
		t.Fatalf("stats after duplicate = %+v, want one consumed and one rejected", got)
	}
}

func TestProcessRejectsRecipientMismatch(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	response := validEncryptedResponse()
	response.Assertions[0].Keys[0].Recipient = "other-cert"
	if _, err := gate.Process(response); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("recipient mismatch error = %v, want ErrAssertionRejected", err)
	}
	if gate.Consumed("assertion-1") {
		t.Fatal("assertion consumed after recipient mismatch")
	}
}

func TestProcessRejectsOversizedCiphertext(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	response := validEncryptedResponse()
	response.Assertions[0].Ciphertext = strings.Repeat("x", 65)
	if _, err := gate.Process(response); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("oversized ciphertext error = %v, want ErrAssertionRejected", err)
	}
	if decryptCalls, _ := fake.calls(); decryptCalls != 0 {
		t.Fatalf("decryptor called %d times before size rejection", decryptCalls)
	}
}

func TestProcessRejectsDecryptionFailure(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	fake.setDecryptError(errors.New("bad padding"))
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("decryption failure error = %v, want ErrAssertionRejected", err)
	}
	if got := gate.Stats(); got.Rejected != 1 {
		t.Fatalf("rejected counter = %d, want 1", got.Rejected)
	}
	if got := gate.RemainingAttempts(); got != 4 {
		t.Fatalf("remaining attempts = %d, want 4", got)
	}
}

func TestProcessRejectsExpiredAssertion(t *testing.T) {
	doc := validDecryptedAssertion()
	doc.NotOnOrAfter = samlNow.Add(-time.Minute)
	fake := &fakeDecryptor{doc: doc, verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("expired assertion error = %v, want ErrAssertionRejected", err)
	}
	if gate.Consumed("assertion-1") {
		t.Fatal("expired assertion marked consumed")
	}
}

func TestProcessRejectsNotYetValidAssertion(t *testing.T) {
	doc := validDecryptedAssertion()
	doc.NotBefore = samlNow.Add(time.Minute)
	fake := &fakeDecryptor{doc: doc, verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("not yet valid assertion error = %v, want ErrAssertionRejected", err)
	}
}

func TestProcessRejectsWrongAudience(t *testing.T) {
	doc := validDecryptedAssertion()
	doc.Audience = "other-sp"
	fake := &fakeDecryptor{doc: doc, verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("wrong audience error = %v, want ErrAssertionRejected", err)
	}
}

func TestProcessRejectsWrongIssuer(t *testing.T) {
	doc := validDecryptedAssertion()
	doc.Issuer = "other-idp"
	fake := &fakeDecryptor{doc: doc, verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("wrong issuer error = %v, want ErrAssertionRejected", err)
	}
}

func TestDecryptAttemptBudgetClosesGate(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 2)
	fake.setDecryptError(errors.New("bad padding"))
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("first failure error = %v, want ErrAssertionRejected", err)
	}
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("second failure error = %v, want ErrAssertionRejected", err)
	}
	if got := gate.RemainingAttempts(); got != 0 {
		t.Fatalf("remaining attempts = %d, want 0", got)
	}
	fake.setDecryptError(nil)
	before, _ := fake.calls()
	if _, err := gate.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("closed gate error = %v, want ErrAssertionRejected", err)
	}
	after, _ := fake.calls()
	if after != before {
		t.Fatalf("decryptor calls after closure = %d, want %d", after, before)
	}
	stats := gate.Stats()
	if stats.AttemptsExhausted != 1 {
		t.Fatalf("attempts exhausted counter = %d, want 1", stats.AttemptsExhausted)
	}
}

func TestSnapshotRestorePreservesConsumedAssertion(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	if _, err := gate.Process(validEncryptedResponse()); err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restoredFake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	restored := newSamlGate(t, restoredFake, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.Consumed("assertion-1") {
		t.Fatal("consumed assertion lost after restore")
	}
	if _, err := restored.Process(validEncryptedResponse()); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("process after restore error = %v, want ErrAssertionRejected", err)
	}
	if got := restored.Stats(); got.Consumed != 1 {
		t.Fatalf("restored consumed counter = %d, want 1", got.Consumed)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	if err := gate.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if gate.Consumed("assertion-1") {
		t.Fatal("assertion consumed after malformed restore")
	}
	if got := gate.Stats(); got.Received != 0 {
		t.Fatalf("received counter after malformed restore = %d, want 0", got.Received)
	}
}

func TestConcurrentProcessSingleConsumption(t *testing.T) {
	fake := &fakeDecryptor{doc: validDecryptedAssertion(), verifyOK: true}
	gate := newSamlGate(t, fake, 0)
	const workers = 10
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i += 1 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := gate.Process(validEncryptedResponse())
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	consumed, rejected := 0, 0
	for err := range results {
		switch {
		case err == nil:
			consumed += 1
		case errors.Is(err, impl.ErrAssertionRejected):
			rejected += 1
		default:
			t.Fatalf("concurrent process error = %v, want nil or ErrAssertionRejected", err)
		}
	}
	if consumed != 1 || rejected != workers-1 {
		t.Fatalf("concurrent processing = %d consumed and %d rejected, want 1 and %d", consumed, rejected, workers-1)
	}
	if got := gate.Stats(); got.Consumed != 1 {
		t.Fatalf("consumed counter = %d, want 1", got.Consumed)
	}
}
