package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-safety-auth-09"
)

const (
	zzOidcAcceptanceSamples = 3000
	zzClientID              = "client-a"
	zzKeyID                 = "key-1"
	zzSecret                = "client-secret"
	zzIssuer                = "https://issuer.example"
)

func zzAcceptanceConfig() impl.OidcConfig {
	return impl.OidcConfig{
		Issuer:           zzIssuer,
		MaxObjectBytes:   2048,
		MaxFetchAttempts: 3,
		FetchTimeout:     100,
		MaxClientKeys:    2,
		IdRetention:      100,
		MaxParams:        8,
	}
}

func zzNewIssuer() *impl.OidcRequestObject {
	return impl.NewOidcRequestObject(zzAcceptanceConfig())
}

func zzMustKey(t *testing.T, issuer *impl.OidcRequestObject) {
	t.Helper()
	if err := issuer.RegisterClientKey(impl.ClientKey{ClientID: zzClientID, KeyID: zzKeyID, Secret: zzSecret}); err != nil {
		t.Fatalf("RegisterClientKey: %v", err)
	}
}

func zzDigest(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func zzOidcSignedObject(t *testing.T, issuer *impl.OidcRequestObject, id string, params map[string]string) impl.SignedObject {
	t.Helper()
	obj := impl.RequestObject{
		ID:        id,
		ClientID:  zzClientID,
		Issuer:    zzIssuer,
		IssuedAt:  5,
		ExpiresAt: 20,
		Params:    params,
	}
	signed, err := issuer.SignObject(obj, zzKeyID)
	if err != nil {
		t.Fatalf("SignObject: %v", err)
	}
	return signed
}

func TestZZOidcAcceptanceThreeThousandMatrix(t *testing.T) {
	t.Run("sensitive parameter inside outside mismatch", func(t *testing.T) {
		issuer := zzNewIssuer()
		zzMustKey(t, issuer)
		if err := issuer.SetTick(10); err != nil {
			t.Fatal(err)
		}

		sensitiveKeys := []string{
			"response_type", "scope", "redirect_uri", "state", "nonce",
			"response_mode", "code_challenge",
		}
		hits := 0
		for index := 0; index < zzOidcAcceptanceSamples; index++ {
			key := sensitiveKeys[index%len(sensitiveKeys)]
			signed := zzOidcSignedObject(t, issuer, fmt.Sprintf("zz-conflict-%d", index), map[string]string{
				key: fmt.Sprintf("inside-%d", index),
			})
			_, err := issuer.Submit(impl.SubmitRequest{
				ClientID:  zzClientID,
				Object:    signed.Payload,
				Signature: signed.Signature,
				KeyID:     signed.KeyID,
				Query:     map[string]string{key: fmt.Sprintf("outside-%d", index)},
			})
			if errors.Is(err, impl.ErrParamConflict) {
				hits++
			} else {
				t.Fatalf("sample %d: error = %v, want ErrParamConflict", index, err)
			}
		}

		stats := issuer.Stats()
		if hits != zzOidcAcceptanceSamples || stats.Conflicts != zzOidcAcceptanceSamples || stats.Rejected != zzOidcAcceptanceSamples {
			t.Fatalf("hits=%d stats=%+v", hits, stats)
		}
		if stats.Transactions != 0 || stats.Fetches != 0 {
			t.Fatalf("conflict phase created transaction/fetch: %+v", stats)
		}
	})

	t.Run("same object identifier replay", func(t *testing.T) {
		issuer := zzNewIssuer()
		zzMustKey(t, issuer)
		if err := issuer.SetTick(10); err != nil {
			t.Fatal(err)
		}
		signed := zzOidcSignedObject(t, issuer, "zz-replay-id", map[string]string{"scope": "openid"})
		req := impl.SubmitRequest{
			ClientID:  zzClientID,
			Object:    signed.Payload,
			Signature: signed.Signature,
			KeyID:     signed.KeyID,
		}
		if _, err := issuer.Submit(req); err != nil {
			t.Fatalf("initial submission failed: %v", err)
		}

		hits := 0
		for index := 0; index < zzOidcAcceptanceSamples; index++ {
			_, err := issuer.Submit(req)
			if errors.Is(err, impl.ErrObjectReused) {
				hits++
			} else {
				t.Fatalf("replay sample %d: error = %v, want ErrObjectReused", index, err)
			}
		}

		stats := issuer.Stats()
		if hits != zzOidcAcceptanceSamples || stats.Reused != zzOidcAcceptanceSamples || stats.Transactions != 1 {
			t.Fatalf("hits=%d stats=%+v", hits, stats)
		}
	})

	t.Run("same reference address reuse", func(t *testing.T) {
		issuer := zzNewIssuer()
		zzMustKey(t, issuer)
		if err := issuer.SetTick(5); err != nil {
			t.Fatal(err)
		}
		referenceURL := "https://zz-reference.example/request/reuse"
		signed := zzOidcSignedObject(t, issuer, "zz-reference-object", map[string]string{"scope": "openid"})
		if err := issuer.RegisterReference(impl.ReferenceDoc{
			URL:       referenceURL,
			Payload:   signed.Payload,
			Signature: signed.Signature,
			KeyID:     signed.KeyID,
		}); err != nil {
			t.Fatal(err)
		}
		req := impl.SubmitRequest{ClientID: zzClientID, Reference: referenceURL}
		params, steps, err := issuer.SubmitWithFetchTrace(req)
		if err != nil {
			t.Fatalf("initial reference submit failed: %v", err)
		}
		if len(steps) != 1 || steps[0].URL != referenceURL || params.ObjectDigest != zzDigest(signed.Payload) {
			t.Fatalf("trace=%+v params=%+v", steps, params)
		}

		hits := 0
		for index := 0; index < zzOidcAcceptanceSamples; index++ {
			_, err := issuer.Submit(req)
			if errors.Is(err, impl.ErrReferenceUsed) {
				hits++
			} else {
				t.Fatalf("reference reuse sample %d: error = %v, want ErrReferenceUsed", index, err)
			}
		}

		stats := issuer.Stats()
		if hits != zzOidcAcceptanceSamples || stats.Reused != zzOidcAcceptanceSamples {
			t.Fatalf("hits=%d stats=%+v", hits, stats)
		}
		if stats.Fetches != 1 || stats.Transactions != 1 {
			t.Fatalf("repeat reference changed fetch/transaction counters: %+v", stats)
		}
	})
}

func TestZZOidcRedirectTraceAndFrozenOrdinaryParameter(t *testing.T) {
	issuer := zzNewIssuer()
	zzMustKey(t, issuer)
	if err := issuer.SetTick(5); err != nil {
		t.Fatal(err)
	}

	initialURL := "https://zz-redirect-a.example/request/initial"
	targetURL := "https://zz-redirect-b.example/request/target"
	queryRedirect := "https://zz-query-b.example/callback"
	signed := zzOidcSignedObject(t, issuer, "zz-redirect-object", map[string]string{"scope": "openid"})
	if err := issuer.RegisterReference(impl.ReferenceDoc{
		URL:       targetURL,
		Payload:   signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := issuer.RegisterReference(impl.ReferenceDoc{URL: initialURL, Redirect: targetURL}); err != nil {
		t.Fatal(err)
	}

	params, steps, err := issuer.SubmitWithFetchTrace(impl.SubmitRequest{
		ClientID:  zzClientID,
		Reference: initialURL,
		Query:     map[string]string{"redirect_uri": queryRedirect},
	})
	if err != nil {
		t.Fatalf("cross-host redirect submit failed: %v", err)
	}
	if len(steps) != 2 || steps[0].Host != "zz-redirect-a.example" || steps[1].Host != "zz-redirect-b.example" {
		t.Fatalf("fetch trace = %+v, want two distinct hosts", steps)
	}
	if stats := issuer.Stats(); stats.Fetches != 2 {
		t.Fatalf("Fetches = %d, want 2", stats.Fetches)
	}
	if params.Values["redirect_uri"] != queryRedirect {
		t.Fatalf("redirect value = %q, want query value", params.Values["redirect_uri"])
	}
	if _, err := issuer.Submit(impl.SubmitRequest{ClientID: zzClientID, Reference: initialURL}); !errors.Is(err, impl.ErrReferenceUsed) {
		t.Fatalf("repeated redirect reference error = %v, want ErrReferenceUsed", err)
	}
	if stats := issuer.Stats(); stats.Fetches != 2 {
		t.Fatalf("repeated redirected reference incremented Fetches to %d", stats.Fetches)
	}

	frozen := zzNewIssuer()
	zzMustKey(t, frozen)
	if err := frozen.SetTick(10); err != nil {
		t.Fatal(err)
	}
	object := zzOidcSignedObject(t, frozen, "zz-frozen-ordinary", map[string]string{"prompt": "none"})
	query := map[string]string{"prompt": "none"}
	tx, err := frozen.Submit(impl.SubmitRequest{
		ClientID:  zzClientID,
		Object:    object.Payload,
		Signature: object.Signature,
		KeyID:     object.KeyID,
		Query:     query,
	})
	if err != nil {
		t.Fatal(err)
	}
	query["prompt"] = "login"
	query["appended"] = "changed"
	if err := frozen.ValidateTransaction(tx.TransactionID, query); !errors.Is(err, impl.ErrFrozenParams) {
		t.Fatalf("mutated ordinary query validation = %v, want ErrFrozenParams", err)
	}
	stored, err := frozen.Transaction(tx.TransactionID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Values["prompt"] != "none" || stored.Values["appended"] != "" {
		t.Fatalf("caller query mutation leaked into frozen state: %+v", stored.Values)
	}
	tx.Values["prompt"] = "caller-mutation"
	storedAgain, err := frozen.Transaction(tx.TransactionID)
	if err != nil {
		t.Fatal(err)
	}
	if storedAgain.Values["prompt"] != "none" {
		t.Fatalf("returned map mutation leaked: %+v", storedAgain.Values)
	}
}

func TestZZOidcConcurrentSingleWinnerAndSnapshotMix(t *testing.T) {
	issuer := zzNewIssuer()
	zzMustKey(t, issuer)
	if err := issuer.SetTick(10); err != nil {
		t.Fatal(err)
	}
	signed := zzOidcSignedObject(t, issuer, "zz-concurrent-object", map[string]string{"scope": "openid"})
	req := impl.SubmitRequest{
		ClientID:  zzClientID,
		Object:    signed.Payload,
		Signature: signed.Signature,
		KeyID:     signed.KeyID,
	}

	var wg sync.WaitGroup
	var wins, rejections, unexpected int64
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := issuer.Submit(req)
			switch {
			case err == nil:
				atomic.AddInt64(&wins, 1)
			case errors.Is(err, impl.ErrObjectReused):
				atomic.AddInt64(&rejections, 1)
			default:
				atomic.AddInt64(&unexpected, 1)
				t.Errorf("unexpected concurrent object error: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins != 1 || rejections != 63 || unexpected != 0 {
		t.Fatalf("object concurrency wins=%d rejections=%d unexpected=%d", wins, rejections, unexpected)
	}

	reference := zzNewIssuer()
	zzMustKey(t, reference)
	if err := reference.SetTick(5); err != nil {
		t.Fatal(err)
	}
	referenceURL := "https://zz-concurrent-reference.example/r"
	refSigned := zzOidcSignedObject(t, reference, "zz-concurrent-reference-object", map[string]string{"scope": "openid"})
	if err := reference.RegisterReference(impl.ReferenceDoc{
		URL:       referenceURL,
		Payload:   refSigned.Payload,
		Signature: refSigned.Signature,
		KeyID:     refSigned.KeyID,
	}); err != nil {
		t.Fatal(err)
	}
	refReq := impl.SubmitRequest{ClientID: zzClientID, Reference: referenceURL}
	var refWins, refRejections, refUnexpected int64
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := reference.Submit(refReq)
			switch {
			case err == nil:
				atomic.AddInt64(&refWins, 1)
			case errors.Is(err, impl.ErrReferenceUsed):
				atomic.AddInt64(&refRejections, 1)
			default:
				atomic.AddInt64(&refUnexpected, 1)
				t.Errorf("unexpected concurrent reference error: %v", err)
			}
		}()
	}
	wg.Wait()
	if refWins != 1 || refRejections != 63 || refUnexpected != 0 {
		t.Fatalf("reference concurrency wins=%d rejections=%d unexpected=%d", refWins, refRejections, refUnexpected)
	}
	if stats := reference.Stats(); stats.Fetches != 1 {
		t.Fatalf("concurrent reference Fetches=%d, want 1", stats.Fetches)
	}

	mixed := zzNewIssuer()
	zzMustKey(t, mixed)
	if err := mixed.SetTick(10); err != nil {
		t.Fatal(err)
	}
	var mixedSuccess, mixedError int64
	for worker := 0; worker < 16; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for index := 0; index < 250; index++ {
				objectID := fmt.Sprintf("zz-mixed-%d-%d", worker, index)
				object := impl.RequestObject{
					ID:        objectID,
					ClientID:  zzClientID,
					Issuer:    zzIssuer,
					IssuedAt:  5,
					ExpiresAt: 20,
					Params:    map[string]string{"state": objectID},
				}
				signed, err := mixed.SignObject(object, zzKeyID)
				if err != nil {
					atomic.AddInt64(&mixedError, 1)
					t.Errorf("SignObject: %v", err)
					return
				}
				_, err = mixed.Submit(impl.SubmitRequest{
					ClientID:  zzClientID,
					Object:    signed.Payload,
					Signature: signed.Signature,
					KeyID:     signed.KeyID,
					Query:     map[string]string{"state": objectID},
				})
				if err != nil {
					atomic.AddInt64(&mixedError, 1)
					t.Errorf("mixed submit %s: %v", objectID, err)
					return
				}
				atomic.AddInt64(&mixedSuccess, 1)
				if index%32 == 0 {
					snapshot, err := mixed.Snapshot()
					if err != nil {
						t.Errorf("Snapshot: %v", err)
						return
					}
					if err := mixed.Restore(snapshot); err != nil {
						t.Errorf("Restore snapshot: %v", err)
						return
					}
				}
			}
		}(worker)
	}
	wg.Wait()
	if mixedError != 0 || mixedSuccess != 4000 {
		t.Fatalf("mixed concurrency success=%d error=%d", mixedSuccess, mixedError)
	}
}
