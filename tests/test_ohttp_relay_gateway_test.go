package task

import (
	"bytes"
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-net-05"
)

func newGateway() *impl.OhttpRelayGateway {
	return impl.NewOhttpRelayGateway(1024, 100)
}

func testConfig() impl.KeyConfig {
	return impl.KeyConfig{
		KeyID:     5,
		KEM:       "x25519",
		PublicKey: bytes.Repeat([]byte{7}, 32),
		SymAlg:    "aes-128-gcm",
		NotBefore: 0,
		NotAfter:  1000,
	}
}

func installConfig(t *testing.T, gateway *impl.OhttpRelayGateway) {
	t.Helper()
	if err := gateway.InstallConfig(testConfig()); err != nil {
		t.Fatalf("install config: %v", err)
	}
}

func requestContext() impl.RequestContext {
	return impl.RequestContext{
		RequestID: "req-1",
		KeyID:     5,
		SymAlg:    "aes-128-gcm",
		CreatedAt: 10,
	}
}

func TestInstallConfigStoresKey(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	cfg, err := gateway.ConfigForKey(5, 100)
	if err != nil {
		t.Fatalf("config for key 5: %v", err)
	}
	if cfg.KeyID != 5 || cfg.KEM != "x25519" || cfg.SymAlg != "aes-128-gcm" {
		t.Fatalf("config = %+v", cfg)
	}
	if len(cfg.PublicKey) != 32 {
		t.Fatalf("public key length = %d, want 32", len(cfg.PublicKey))
	}
}

func TestInstallRejectsDuplicateKeyID(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	err := gateway.InstallConfig(testConfig())
	if !errors.Is(err, impl.ErrDuplicateConfig) {
		t.Fatalf("duplicate config err = %v, want ErrDuplicateConfig", err)
	}
}

func TestInstallRejectsInvertedWindow(t *testing.T) {
	gateway := newGateway()
	cfg := testConfig()
	cfg.KeyID = 6
	cfg.NotBefore = 200
	cfg.NotAfter = 100
	err := gateway.InstallConfig(cfg)
	if !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("inverted window err = %v, want ErrBadConfig", err)
	}
}

func TestConfigForKeyUnknown(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	_, err := gateway.ConfigForKey(9, 100)
	if !errors.Is(err, impl.ErrConfigMissing) {
		t.Fatalf("unknown key err = %v, want ErrConfigMissing", err)
	}
}

func TestEncapsulateUsesPinnedKey(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), bytes.Repeat([]byte{1}, 16), 4, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	if req.KeyID != 5 {
		t.Fatalf("request key id = %d, want 5", req.KeyID)
	}
	if len(req.Ciphertext) != 20 || req.PaddedLength != 20 {
		t.Fatalf("ciphertext length = %d padded = %d, want 20", len(req.Ciphertext), req.PaddedLength)
	}
}

func TestEncapsulateRejectsOversize(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	_, err := gateway.Encapsulate(requestContext(), bytes.Repeat([]byte{1}, 2000), 0, 20)
	if !errors.Is(err, impl.ErrCipherTooLarge) {
		t.Fatalf("oversize err = %v, want ErrCipherTooLarge", err)
	}
}

func TestEncapsulateRejectsNegativePadding(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	_, err := gateway.Encapsulate(requestContext(), []byte("payload"), -1, 20)
	if !errors.Is(err, impl.ErrBadPadding) {
		t.Fatalf("negative padding err = %v, want ErrBadPadding", err)
	}
}

func TestRelayFingerprintStable(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), []byte("payload"), 2, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	first, err := gateway.RelayFingerprint(req)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	second, err := gateway.RelayFingerprint(req)
	if err != nil {
		t.Fatalf("fingerprint again: %v", err)
	}
	if first != second || len(first) != 64 {
		t.Fatalf("fingerprint = %q and %q, want stable 64 hex chars", first, second)
	}
	other := req
	other.Ciphertext = append([]byte{}, req.Ciphertext...)
	other.Ciphertext[0] ^= 0xff
	third, err := gateway.RelayFingerprint(other)
	if err != nil {
		t.Fatalf("fingerprint other: %v", err)
	}
	if third == first {
		t.Fatal("different ciphertext must produce a different digest")
	}
}

func TestAcceptReturnsBoundContext(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), []byte("payload"), 1, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	ctx, err := gateway.Accept(req, 25)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if ctx.RequestID == "" || ctx.KeyID != 5 || ctx.SymAlg != "aes-128-gcm" {
		t.Fatalf("accepted context = %+v", ctx)
	}
}

func TestFetchSourceBindsResponseContext(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), []byte("payload"), 0, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	ctx, err := gateway.Accept(req, 25)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	respCtx, err := gateway.FetchSource(ctx, []byte("origin body"))
	if err != nil {
		t.Fatalf("fetch source: %v", err)
	}
	if respCtx.RequestID != ctx.RequestID || respCtx.KeyID != ctx.KeyID || respCtx.SymAlg != ctx.SymAlg {
		t.Fatalf("response context = %+v, want bound to %+v", respCtx, ctx)
	}
}

func TestRespondCarriesNonce(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), []byte("payload"), 0, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	ctx, err := gateway.Accept(req, 25)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	respCtx, err := gateway.FetchSource(ctx, []byte("origin body"))
	if err != nil {
		t.Fatalf("fetch source: %v", err)
	}
	nonce := []byte("nonce-01")
	resp, err := gateway.Respond(respCtx, []byte("origin body"), nonce)
	if err != nil {
		t.Fatalf("respond: %v", err)
	}
	if !bytes.Equal(resp.Nonce, nonce) || resp.KeyID != respCtx.KeyID {
		t.Fatalf("response = %+v, want nonce and key id from context", resp)
	}
}

func TestRespondRejectsEmptyNonce(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), []byte("payload"), 0, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	ctx, err := gateway.Accept(req, 25)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	respCtx, err := gateway.FetchSource(ctx, []byte("origin body"))
	if err != nil {
		t.Fatalf("fetch source: %v", err)
	}
	_, err = gateway.Respond(respCtx, []byte("origin body"), nil)
	if !errors.Is(err, impl.ErrBadNonce) {
		t.Fatalf("empty nonce err = %v, want ErrBadNonce", err)
	}
}

func TestDecryptResponseRoundtrip(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	payload := []byte("sealed request payload")
	req, err := gateway.Encapsulate(requestContext(), payload, 3, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	ctx, err := gateway.Accept(req, 25)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	respCtx, err := gateway.FetchSource(ctx, []byte("origin body"))
	if err != nil {
		t.Fatalf("fetch source: %v", err)
	}
	resp, err := gateway.Respond(respCtx, []byte("origin body"), []byte("nonce-02"))
	if err != nil {
		t.Fatalf("respond: %v", err)
	}
	body, err := gateway.DecryptResponse(respCtx, resp, 30)
	if err != nil {
		t.Fatalf("decrypt response: %v", err)
	}
	if string(body) != "origin body" {
		t.Fatalf("decrypted body = %q, want origin body", body)
	}
}

func TestDecryptResponseRejectsWrongContext(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), []byte("payload"), 0, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	ctx, err := gateway.Accept(req, 25)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	respCtx, err := gateway.FetchSource(ctx, []byte("origin body"))
	if err != nil {
		t.Fatalf("fetch source: %v", err)
	}
	resp, err := gateway.Respond(respCtx, []byte("origin body"), []byte("nonce-03"))
	if err != nil {
		t.Fatalf("respond: %v", err)
	}
	other := respCtx
	other.RequestID = "req-other"
	_, err = gateway.DecryptResponse(other, resp, 30)
	if !errors.Is(err, impl.ErrContextMismatch) {
		t.Fatalf("wrong context err = %v, want ErrContextMismatch", err)
	}
}

func TestPurgeReleasesReplayEntries(t *testing.T) {
	gateway := newGateway()
	installConfig(t, gateway)
	req, err := gateway.Encapsulate(requestContext(), []byte("payload"), 0, 20)
	if err != nil {
		t.Fatalf("encapsulate: %v", err)
	}
	if _, err := gateway.Accept(req, 25); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got := gateway.ReplayCount(); got != 1 {
		t.Fatalf("replay entries = %d, want 1", got)
	}
	if got := gateway.Purge(1000); got != 1 {
		t.Fatalf("purged = %d, want 1", got)
	}
	if got := gateway.ReplayCount(); got != 0 {
		t.Fatalf("replay entries after purge = %d, want 0", got)
	}
}
