package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-07"
)

func newMacService(t *testing.T) *impl.MacaroonCaveatAttenuation {
	t.Helper()
	service := impl.NewMacaroonCaveatAttenuation(impl.MacaroonConfig{
		MaxCaveats:        4,
		MaxDischargeDepth: 2,
		TokenTTLSec:       100,
		RevocationLimit:   10,
	})
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	return service
}

func mintMacToken(t *testing.T, service *impl.MacaroonCaveatAttenuation, subject string, caveats []string, now int64) impl.CapabilityToken {
	t.Helper()
	token, err := service.Mint("issuer-1", subject, caveats, now)
	if err != nil {
		t.Fatalf("Mint failed: %v", err)
	}
	return token
}

func TestMacaroonConfigAndRegisterRoot(t *testing.T) {
	cfg := impl.MacaroonConfig{MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 100, RevocationLimit: 10}
	service := impl.NewMacaroonCaveatAttenuation(cfg)
	if got := service.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	if _, err := service.RegisterRoot("", "secret"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	if _, err := service.RegisterRoot("issuer-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank secret error = %v, want ErrInvalidRequest", err)
	}
	root, err := service.RegisterRoot("issuer-1", "root-secret")
	if err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if root.Issuer != "issuer-1" || root.Epoch != 1 || !root.Active {
		t.Fatalf("root = %+v, want active epoch 1", root)
	}
	if _, ok := service.RootInfo("issuer-ghost"); ok {
		t.Fatal("RootInfo reported an unknown issuer")
	}
	if _, err := service.RegisterRoot("issuer-1", "other"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("duplicate root error = %v, want ErrRootExists", err)
	}
	if _, err := service.RotateRoot("issuer-ghost"); !errors.Is(err, impl.ErrRootUnknown) {
		t.Fatalf("unknown rotate error = %v, want ErrRootUnknown", err)
	}
}

func TestMintBindsIssuerSubjectAndExpiry(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", []string{"role=user"}, 1000)
	if token.ID == "" || token.Signature == "" || token.Issuer != "issuer-1" || token.Subject != "alice" {
		t.Fatalf("token = %+v, want a bound capability token", token)
	}
	if token.Epoch != 1 || token.IssuedAt != 1000 || token.ExpiresAt != 1100 {
		t.Fatalf("token timing = %+v, want epoch 1 valid from 1000 to 1100", token)
	}
	if len(token.Caveats) != 1 || token.Caveats[0] != "role=user" {
		t.Fatalf("caveats = %+v, want role=user", token.Caveats)
	}
	if err := service.Verify(token, map[string]string{"role": "user"}, 1000); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if _, err := service.Mint("issuer-1", "", nil, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := service.Mint("issuer-1", "alice", []string{""}, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank caveat error = %v, want ErrInvalidRequest", err)
	}
	if _, err := service.Mint("issuer-1", "alice", []string{"a=1", "b=2", "c=3", "d=4", "e=5"}, 1000); !errors.Is(err, impl.ErrCaveatBudget) {
		t.Fatalf("caveat budget error = %v, want ErrCaveatBudget", err)
	}
	if _, err := service.Mint("issuer-ghost", "alice", nil, 1000); !errors.Is(err, impl.ErrRootUnknown) {
		t.Fatalf("unknown issuer mint error = %v, want ErrRootUnknown", err)
	}
	if stats := service.Stats(); stats.Roots != 1 || stats.Minted != 1 {
		t.Fatalf("stats = %+v, want one root and one mint", stats)
	}
}

func TestAttenuateAppendsCaveatAndSignature(t *testing.T) {
	service := newMacService(t)
	base := mintMacToken(t, service, "alice", nil, 1000)
	attenuated, err := service.Attenuate(base, "role=admin")
	if err != nil {
		t.Fatalf("Attenuate failed: %v", err)
	}
	if len(attenuated.Caveats) != 1 || attenuated.Caveats[0] != "role=admin" {
		t.Fatalf("caveats = %+v, want role=admin", attenuated.Caveats)
	}
	if attenuated.Signature == base.Signature {
		t.Fatal("attenuated signature did not change")
	}
	if err := service.Verify(attenuated, map[string]string{"role": "admin"}, 1000); err != nil {
		t.Fatalf("Verify attenuated token failed: %v", err)
	}
	if stats := service.Stats(); stats.Attenuated != 1 {
		t.Fatalf("attenuated = %d, want 1", stats.Attenuated)
	}
}

func TestAttenuateBudget(t *testing.T) {
	service := impl.NewMacaroonCaveatAttenuation(impl.MacaroonConfig{MaxCaveats: 1, MaxDischargeDepth: 2, TokenTTLSec: 100, RevocationLimit: 10})
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	token := mintMacToken(t, service, "alice", []string{"role=user"}, 1000)
	if _, err := service.Attenuate(token, "tenant=acme"); !errors.Is(err, impl.ErrCaveatBudget) {
		t.Fatalf("caveat budget error = %v, want ErrCaveatBudget", err)
	}
	if _, err := service.Attenuate(token, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank caveat error = %v, want ErrInvalidRequest", err)
	}
}

func TestVerifyCaveatContext(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", []string{"role=user", "tenant=acme"}, 1000)
	if err := service.Verify(token, map[string]string{"role": "user"}, 1000); !errors.Is(err, impl.ErrCaveatMismatch) {
		t.Fatalf("missing tenant error = %v, want ErrCaveatMismatch", err)
	}
	if err := service.Verify(token, map[string]string{"role": "user", "tenant": "other"}, 1000); !errors.Is(err, impl.ErrCaveatMismatch) {
		t.Fatalf("wrong tenant error = %v, want ErrCaveatMismatch", err)
	}
	if err := service.Verify(token, map[string]string{"role": "user", "tenant": "acme"}, 1000); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
}

func TestVerifyRejectsTamperedToken(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", []string{"role=user"}, 1000)
	tampered := token
	tampered.Subject = "mallory"
	if err := service.Verify(tampered, map[string]string{"role": "user"}, 1000); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("tampered subject error = %v, want ErrSignatureMismatch", err)
	}
	extra := token
	extra.Caveats = append(append([]string{}, token.Caveats...), "role=admin")
	if err := service.Verify(extra, map[string]string{"role": "admin"}, 1000); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("tampered caveat error = %v, want ErrSignatureMismatch", err)
	}
	if err := service.Verify(token, map[string]string{"role": "user"}, 1101); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("expired token error = %v, want ErrTokenExpired", err)
	}
}

func TestThirdPartyCaveatRequiresDischarge(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", []string{"thirdparty:auth"}, 1000)
	if err := service.Verify(token, nil, 1000); !errors.Is(err, impl.ErrDischargeMissing) {
		t.Fatalf("missing discharge error = %v, want ErrDischargeMissing", err)
	}
	if _, err := service.AttachDischarge(token, "auth", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank discharge error = %v, want ErrInvalidRequest", err)
	}
	if _, err := service.AttachDischarge(token, "unknown", "value"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown caveat error = %v, want ErrInvalidRequest", err)
	}
}

func TestAttachDischargeAndVerify(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", []string{"thirdparty:auth"}, 1000)
	discharge, err := service.IssueDischarge("issuer-1", "auth", "alice")
	if err != nil {
		t.Fatalf("IssueDischarge failed: %v", err)
	}
	withDischarge, err := service.AttachDischarge(token, "auth", discharge)
	if err != nil {
		t.Fatalf("AttachDischarge failed: %v", err)
	}
	if err := service.Verify(withDischarge, nil, 1000); err != nil {
		t.Fatalf("Verify with discharge failed: %v", err)
	}
	withDischarge.Discharges["auth"] = "forged"
	if err := service.Verify(withDischarge, nil, 1000); !errors.Is(err, impl.ErrDischargeInvalid) {
		t.Fatalf("forged discharge error = %v, want ErrDischargeInvalid", err)
	}
}

func TestDischargeDepthLimit(t *testing.T) {
	service := impl.NewMacaroonCaveatAttenuation(impl.MacaroonConfig{MaxCaveats: 4, MaxDischargeDepth: 1, TokenTTLSec: 100, RevocationLimit: 10})
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	token := mintMacToken(t, service, "alice", []string{"thirdparty:a", "thirdparty:b"}, 1000)
	first, err := service.IssueDischarge("issuer-1", "a", "alice")
	if err != nil {
		t.Fatalf("IssueDischarge(a) failed: %v", err)
	}
	second, err := service.IssueDischarge("issuer-1", "b", "alice")
	if err != nil {
		t.Fatalf("IssueDischarge(b) failed: %v", err)
	}
	withFirst, err := service.AttachDischarge(token, "a", first)
	if err != nil {
		t.Fatalf("first discharge failed: %v", err)
	}
	if _, err := service.AttachDischarge(withFirst, "b", second); !errors.Is(err, impl.ErrDischargeDepth) {
		t.Fatalf("depth limit error = %v, want ErrDischargeDepth", err)
	}
}

func TestRevokeBlocksVerification(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", nil, 1000)
	if err := service.Revoke(token.ID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if !service.IsRevoked(token.ID) {
		t.Fatal("IsRevoked = false after revocation")
	}
	if err := service.Verify(token, nil, 1000); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("revoked token error = %v, want ErrTokenRevoked", err)
	}
	if err := service.Revoke(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank revoke error = %v, want ErrInvalidRequest", err)
	}
	tight := impl.NewMacaroonCaveatAttenuation(impl.MacaroonConfig{MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 100, RevocationLimit: 1})
	if _, err := tight.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	if err := tight.Revoke("token-1"); err != nil {
		t.Fatalf("first revoke failed: %v", err)
	}
	if err := tight.Revoke("token-2"); !errors.Is(err, impl.ErrRevocationFull) {
		t.Fatalf("revocation limit error = %v, want ErrRevocationFull", err)
	}
}

func TestRotateRootInvalidatesOldEpoch(t *testing.T) {
	service := newMacService(t)
	old := mintMacToken(t, service, "alice", nil, 1000)
	root, err := service.RotateRoot("issuer-1")
	if err != nil {
		t.Fatalf("RotateRoot failed: %v", err)
	}
	if root.Epoch != 2 || !root.Active {
		t.Fatalf("root = %+v, want active epoch 2", root)
	}
	if err := service.Verify(old, nil, 1000); !errors.Is(err, impl.ErrRootInactive) {
		t.Fatalf("old epoch error = %v, want ErrRootInactive", err)
	}
	fresh := mintMacToken(t, service, "alice", nil, 1000)
	if fresh.Epoch != 2 {
		t.Fatalf("fresh token epoch = %d, want 2", fresh.Epoch)
	}
	if err := service.Verify(fresh, nil, 1000); err != nil {
		t.Fatalf("fresh token verify failed: %v", err)
	}
}

func TestConcurrentAttenuationIsIndependent(t *testing.T) {
	service := newMacService(t)
	base := mintMacToken(t, service, "alice", nil, 1000)
	const workers = 32
	var wg sync.WaitGroup
	tokens := make(chan impl.CapabilityToken, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i += 1 {
		caveat := fmt.Sprintf("slot=%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			attenuated, err := service.Attenuate(base, caveat)
			if err != nil {
				errs <- err
				return
			}
			tokens <- attenuated
		}()
	}
	wg.Wait()
	close(tokens)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Attenuate failed: %v", err)
	}
	seen := make(map[string]bool)
	for token := range tokens {
		slot := ""
		for _, caveat := range token.Caveats {
			if len(caveat) > 5 && caveat[:5] == "slot=" {
				slot = caveat[5:]
			}
		}
		if slot == "" {
			t.Fatalf("attenuated token = %+v, want a slot caveat", token.Caveats)
		}
		if err := service.Verify(token, map[string]string{"slot": slot}, 1000); err != nil {
			t.Fatalf("Verify(%s) failed: %v", slot, err)
		}
		if seen[token.Signature] {
			t.Fatalf("duplicate signature for slot %s", slot)
		}
		seen[token.Signature] = true
	}
	if len(seen) != workers {
		t.Fatalf("unique signatures = %d, want %d", len(seen), workers)
	}
}

func TestSnapshotRestorePreservesRevocationAndEpoch(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", []string{"role=user"}, 1000)
	revoked := mintMacToken(t, service, "bob", nil, 1000)
	if err := service.Revoke(revoked.ID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	data, err := service.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMacaroonCaveatAttenuation(impl.MacaroonConfig{MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 100, RevocationLimit: 10})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if root, ok := restored.RootInfo("issuer-1"); !ok || root.Epoch != 1 || !root.Active {
		t.Fatalf("restored root = %+v/%v, want active epoch 1", root, ok)
	}
	if err := restored.Verify(token, map[string]string{"role": "user"}, 1000); err != nil {
		t.Fatalf("restored token verify failed: %v", err)
	}
	if !restored.IsRevoked(revoked.ID) {
		t.Fatal("restored revocation lost")
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Verify(token, map[string]string{"role": "user"}, 1000); err != nil {
		t.Fatalf("failed restore changed the existing state: %v", err)
	}
}

func TestDischargeBindingRejectsSeparatorCollisions(t *testing.T) {
	service := newMacService(t)
	token := mintMacToken(t, service, "alice", []string{"thirdparty:a\x00b"}, 1000)
	discharge, err := service.IssueDischarge("issuer-1", "a", "b\x00alice")
	if err != nil {
		t.Fatalf("IssueDischarge failed: %v", err)
	}
	attached, err := service.AttachDischarge(token, "a\x00b", discharge)
	if err == nil {
		if err := service.Verify(attached, nil, 1000); err == nil {
			t.Fatal("discharge signed for caveat a and subject b\\x00alice was accepted for caveat a\\x00b and subject alice")
		}
		return
	}
	if !errors.Is(err, impl.ErrDischargeInvalid) && !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("separator collision error = %v, want ErrDischargeInvalid or ErrInvalidRequest", err)
	}
}

func TestRevocationLimitExactBoundary(t *testing.T) {
	service := impl.NewMacaroonCaveatAttenuation(impl.MacaroonConfig{MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 100, RevocationLimit: 4096})
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}
	for i := 0; i < 4096; i += 1 {
		if err := service.Revoke(fmt.Sprintf("token-%d", i)); err != nil {
			t.Fatalf("Revoke(%d) failed: %v", i, err)
		}
	}
	if err := service.Revoke("token-overflow"); !errors.Is(err, impl.ErrRevocationFull) {
		t.Fatalf("4097th revoke error = %v, want ErrRevocationFull", err)
	}
}
