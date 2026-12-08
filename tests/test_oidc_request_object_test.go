package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	impl "gsb/batch68-go-safety-auth-09"
)

const (
	oidcIssuer      = "https://issuer.example"
	oidcClientID    = "client-a"
	oidcKeyID       = "key-1"
	oidcSecret      = "client-secret"
	oidcOtherClient = "client-b"
	oidcOtherKey    = "key-b"
	oidcOtherSecret = "other-secret"
)

func newOidcIssuer(cfg impl.OidcConfig) *impl.OidcRequestObject {
	return impl.NewOidcRequestObject(cfg)
}

func oidcConfig() impl.OidcConfig {
	return impl.OidcConfig{
		Issuer:           oidcIssuer,
		MaxObjectBytes:   2048,
		MaxFetchAttempts: 3,
		FetchTimeout:     100,
		MaxClientKeys:    2,
		IdRetention:      100,
		MaxParams:        8,
	}
}

func mustOidcKey(t *testing.T, issuer *impl.OidcRequestObject, clientID, keyID, secret string) {
	t.Helper()
	if err := issuer.RegisterClientKey(impl.ClientKey{ClientID: clientID, KeyID: keyID, Secret: secret}); err != nil {
		t.Fatalf("RegisterClientKey(%q, %q) failed: %v", clientID, keyID, err)
	}
}

func oidcObject(id, clientID string, issuedAt, expiresAt int64, params map[string]string) impl.RequestObject {
	return impl.RequestObject{
		ID:        id,
		ClientID:  clientID,
		Issuer:    oidcIssuer,
		IssuedAt:  issuedAt,
		ExpiresAt: expiresAt,
		Params:    params,
	}
}

func mustSignObject(t *testing.T, issuer *impl.OidcRequestObject, obj impl.RequestObject, keyID string) impl.SignedObject {
	t.Helper()
	signed, err := issuer.SignObject(obj, keyID)
	if err != nil {
		t.Fatalf("SignObject(%q) failed: %v", obj.ID, err)
	}
	return signed
}

func payloadDigest(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func TestOidcConfigValidation(t *testing.T) {
	cases := []impl.OidcConfig{
		{Issuer: "", MaxObjectBytes: 1024, MaxFetchAttempts: 2, FetchTimeout: 100, MaxClientKeys: 2, IdRetention: 100, MaxParams: 8},
		{Issuer: oidcIssuer, MaxObjectBytes: 0, MaxFetchAttempts: 2, FetchTimeout: 100, MaxClientKeys: 2, IdRetention: 100, MaxParams: 8},
		{Issuer: oidcIssuer, MaxObjectBytes: 1024, MaxFetchAttempts: 0, FetchTimeout: 100, MaxClientKeys: 2, IdRetention: 100, MaxParams: 8},
		{Issuer: oidcIssuer, MaxObjectBytes: 1024, MaxFetchAttempts: 2, FetchTimeout: 0, MaxClientKeys: 2, IdRetention: 100, MaxParams: 8},
		{Issuer: oidcIssuer, MaxObjectBytes: 1024, MaxFetchAttempts: 2, FetchTimeout: 100, MaxClientKeys: 0, IdRetention: 100, MaxParams: 8},
		{Issuer: oidcIssuer, MaxObjectBytes: 1024, MaxFetchAttempts: 2, FetchTimeout: 100, MaxClientKeys: 2, IdRetention: 0, MaxParams: 8},
		{Issuer: oidcIssuer, MaxObjectBytes: 1024, MaxFetchAttempts: 2, FetchTimeout: 100, MaxClientKeys: 2, IdRetention: 100, MaxParams: 0},
	}
	for index, cfg := range cases {
		issuer := newOidcIssuer(cfg)
		err := issuer.RegisterClientKey(impl.ClientKey{ClientID: oidcClientID, KeyID: oidcKeyID, Secret: oidcSecret})
		if !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d: RegisterClientKey error = %v, want ErrInvalidRequest", index, err)
		}
	}
}

func TestOidcSetTickMovesForwardOnly(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick(10) failed: %v", err)
	}
	if issuer.Tick() != 10 {
		t.Fatalf("Tick() = %d, want 10", issuer.Tick())
	}
	if err := issuer.SetTick(9); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("backward SetTick error = %v, want ErrInvalidRequest", err)
	}
	if issuer.Tick() != 10 {
		t.Fatalf("Tick() after backward move = %d, want 10", issuer.Tick())
	}
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick to the same instant failed: %v", err)
	}
}

func TestRegisterClientKeyValidation(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.RegisterClientKey(impl.ClientKey{ClientID: "", KeyID: "k", Secret: "s"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client error = %v, want ErrInvalidRequest", err)
	}
	if err := issuer.RegisterClientKey(impl.ClientKey{ClientID: "c", KeyID: "", Secret: "s"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	if err := issuer.RegisterClientKey(impl.ClientKey{ClientID: "c", KeyID: "k", Secret: ""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank secret error = %v, want ErrInvalidRequest", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	if err := issuer.RegisterClientKey(impl.ClientKey{ClientID: oidcClientID, KeyID: oidcKeyID, Secret: "other"}); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	cappedCfg := oidcConfig()
	cappedCfg.MaxClientKeys = 1
	capped := newOidcIssuer(cappedCfg)
	mustOidcKey(t, capped, oidcClientID, oidcKeyID, oidcSecret)
	if err := capped.RegisterClientKey(impl.ClientKey{ClientID: oidcClientID, KeyID: "key-2", Secret: "s"}); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("key budget error = %v, want ErrKeyBudget", err)
	}
}

func TestSubmitInlineMergesAndFreezes(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-1", oidcClientID, 5, 20, map[string]string{"scope": "openid", "prompt": "none"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	params, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
		Query:     map[string]string{"state": "xyz"},
	})
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if params.TransactionID == "" || params.ObjectID != "object-1" || params.ClientID != oidcClientID || params.FrozenAt != 10 {
		t.Fatalf("params = %+v, want a frozen transaction for object-1", params)
	}
	if params.Values["scope"] != "openid" || params.Values["prompt"] != "none" || params.Values["state"] != "xyz" {
		t.Fatalf("merged values = %v, want the object claims and query state", params.Values)
	}
	if params.ObjectDigest != payloadDigest(signed.Payload) {
		t.Fatalf("digest = %q, want the payload digest", params.ObjectDigest)
	}
	stored, err := issuer.Transaction(params.TransactionID)
	if err != nil {
		t.Fatalf("Transaction failed: %v", err)
	}
	if stored.ObjectDigest != params.ObjectDigest || stored.Values["scope"] != "openid" {
		t.Fatalf("stored transaction = %+v, want the frozen parameters", stored)
	}
	if err := issuer.ValidateTransaction(params.TransactionID, nil); err != nil {
		t.Fatalf("ValidateTransaction with no query failed: %v", err)
	}
	if err := issuer.ValidateTransaction(params.TransactionID, map[string]string{"prompt": "login"}); !errors.Is(err, impl.ErrFrozenParams) {
		t.Fatalf("changed frozen parameter error = %v, want ErrFrozenParams", err)
	}
	if stats := issuer.Stats(); stats.Transactions != 1 {
		t.Fatalf("transactions = %d, want 1", stats.Transactions)
	}
}

func TestSubmitRejectsBadSignature(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-bad", oidcClientID, 5, 20, map[string]string{"scope": "openid"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	_, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: "deadbeef",
		KeyID:     signed.KeyID,
	})
	if !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("bad signature error = %v, want ErrSignatureInvalid", err)
	}
	if stats := issuer.Stats(); stats.Transactions != 0 || stats.Rejected == 0 {
		t.Fatalf("stats = %+v, want no transaction and a rejection", stats)
	}
}

func TestSubmitRejectsIssuerMismatch(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-issuer", oidcClientID, 5, 20, map[string]string{"scope": "openid"})
	obj.Issuer = "https://other.example"
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	_, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
	})
	if !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("issuer mismatch error = %v, want ErrIssuerMismatch", err)
	}
}

func TestSubmitRejectsClientMismatch(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	mustOidcKey(t, issuer, oidcOtherClient, oidcOtherKey, oidcOtherSecret)
	obj := oidcObject("object-client", oidcOtherClient, 5, 20, map[string]string{"scope": "openid"})
	signed := mustSignObject(t, issuer, obj, oidcOtherKey)
	_, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
	})
	if !errors.Is(err, impl.ErrClientMismatch) {
		t.Fatalf("client mismatch error = %v, want ErrClientMismatch", err)
	}
}

func TestSubmitRejectsStaleObject(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(100); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	expired := oidcObject("object-old", oidcClientID, 80, 90, map[string]string{"scope": "openid"})
	signed := mustSignObject(t, issuer, expired, oidcKeyID)
	_, err := issuer.Submit(impl.SubmitRequest{ClientID: oidcClientID, Object: signed.Payload, Signature: signed.Signature, KeyID: signed.KeyID})
	if !errors.Is(err, impl.ErrObjectStale) {
		t.Fatalf("expired object error = %v, want ErrObjectStale", err)
	}
	future := oidcObject("object-future", oidcClientID, 110, 130, map[string]string{"scope": "openid"})
	signed = mustSignObject(t, issuer, future, oidcKeyID)
	_, err = issuer.Submit(impl.SubmitRequest{ClientID: oidcClientID, Object: signed.Payload, Signature: signed.Signature, KeyID: signed.KeyID})
	if !errors.Is(err, impl.ErrObjectStale) {
		t.Fatalf("future object error = %v, want ErrObjectStale", err)
	}
}

func TestIdenticalSensitiveParamsAccepted(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-sensitive", oidcClientID, 5, 20, map[string]string{"response_type": "code", "scope": "openid"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	params, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
		Query:     map[string]string{"response_type": "code"},
	})
	if err != nil {
		t.Fatalf("identical sensitive parameter was rejected: %v", err)
	}
	if params.Values["response_type"] != "code" {
		t.Fatalf("response_type = %q, want code", params.Values["response_type"])
	}
}

func TestObjectClaimWinsOverQuery(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-claim", oidcClientID, 5, 20, map[string]string{"prompt": "none"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	params, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
		Query:     map[string]string{"prompt": "login"},
	})
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if params.Values["prompt"] != "none" {
		t.Fatalf("prompt = %q, want the object claim none", params.Values["prompt"])
	}
	if err := issuer.ValidateTransaction(params.TransactionID, map[string]string{"prompt": "login"}); !errors.Is(err, impl.ErrFrozenParams) {
		t.Fatalf("query overwrite after freezing error = %v, want ErrFrozenParams", err)
	}
}

func TestParamBudgetRejects(t *testing.T) {
	cfg := oidcConfig()
	cfg.MaxParams = 3
	issuer := newOidcIssuer(cfg)
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-params", oidcClientID, 5, 20, map[string]string{"a": "1", "b": "2"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	_, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
		Query:     map[string]string{"c": "3", "d": "4"},
	})
	if !errors.Is(err, impl.ErrParamBudget) {
		t.Fatalf("param budget error = %v, want ErrParamBudget", err)
	}
}

func TestObjectByteBudgetRejects(t *testing.T) {
	cfg := oidcConfig()
	cfg.MaxObjectBytes = 128
	issuer := newOidcIssuer(cfg)
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-large", oidcClientID, 5, 20, map[string]string{"big": strings.Repeat("x", 400)})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	_, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
	})
	if !errors.Is(err, impl.ErrObjectTooLarge) {
		t.Fatalf("object size error = %v, want ErrObjectTooLarge", err)
	}
}

func TestReferenceSubmitSuccess(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(5); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-ref", oidcClientID, 1, 30, map[string]string{"scope": "openid"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	if err := issuer.RegisterReference(impl.ReferenceDoc{
		URL:       "https://client.example/request/1",
		Payload:   signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
	}); err != nil {
		t.Fatalf("RegisterReference failed: %v", err)
	}
	params, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Reference: "https://client.example/request/1",
	})
	if err != nil {
		t.Fatalf("reference Submit failed: %v", err)
	}
	if params.ObjectID != "object-ref" || params.ObjectDigest != payloadDigest(signed.Payload) {
		t.Fatalf("params = %+v, want the reference object digest", params)
	}
	if stats := issuer.Stats(); stats.Fetches != 1 || stats.Transactions != 1 {
		t.Fatalf("stats = %+v, want one fetch and one transaction", stats)
	}
}

func TestReferenceExpiryRejects(t *testing.T) {
	cfg := oidcConfig()
	cfg.FetchTimeout = 10
	issuer := newOidcIssuer(cfg)
	if err := issuer.SetTick(5); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-expiry", oidcClientID, 1, 30, map[string]string{"scope": "openid"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	if err := issuer.RegisterReference(impl.ReferenceDoc{
		URL:       "https://client.example/request/3",
		Payload:   signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
	}); err != nil {
		t.Fatalf("RegisterReference failed: %v", err)
	}
	if err := issuer.SetTick(20); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	_, err := issuer.Submit(impl.SubmitRequest{ClientID: oidcClientID, Reference: "https://client.example/request/3"})
	if !errors.Is(err, impl.ErrReferenceExpired) {
		t.Fatalf("stale reference Submit error = %v, want ErrReferenceExpired", err)
	}
	if stats := issuer.Stats(); stats.Fetches != 0 || stats.Transactions != 0 {
		t.Fatalf("stats = %+v, want no fetch and no transaction", stats)
	}
}

func TestSnapshotRestorePreservesTransaction(t *testing.T) {
	issuer := newOidcIssuer(oidcConfig())
	if err := issuer.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustOidcKey(t, issuer, oidcClientID, oidcKeyID, oidcSecret)
	obj := oidcObject("object-snap", oidcClientID, 5, 20, map[string]string{"scope": "openid"})
	signed := mustSignObject(t, issuer, obj, oidcKeyID)
	params, err := issuer.Submit(impl.SubmitRequest{
		ClientID:  oidcClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
		Query:     map[string]string{"state": "frozen"},
	})
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	data, err := issuer.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOidcIssuer(oidcConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 10 {
		t.Fatalf("restored tick = %d, want 10", restored.Tick())
	}
	stored, err := restored.Transaction(params.TransactionID)
	if err != nil {
		t.Fatalf("restored Transaction failed: %v", err)
	}
	if stored.ObjectDigest != params.ObjectDigest || stored.Values["state"] != "frozen" || stored.Values["scope"] != "openid" {
		t.Fatalf("restored transaction = %+v, want the frozen parameters", stored)
	}
	if err := restored.ValidateTransaction(params.TransactionID, nil); err != nil {
		t.Fatalf("ValidateTransaction after restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Transactions != 1 {
		t.Fatalf("restored transactions = %d, want 1", stats.Transactions)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Transaction(params.TransactionID); err != nil {
		t.Fatalf("transaction lost after rejected restore: %v", err)
	}
}
