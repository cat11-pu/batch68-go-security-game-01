package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-ws-trust-token-service"
)

func testTokenConfig() impl.Config {
	return impl.Config{
		MaxRealms:      3,
		MaxTokens:      4,
		MaxKeyRing:     2,
		MaxRevocations: 4,
		MaxEntropy:     16,
		MaxScan:        8,
	}
}

func newTokenService(t *testing.T) *impl.TrustTokenService {
	t.Helper()
	return impl.NewTrustTokenService(testTokenConfig())
}

func registerRealm(t *testing.T, svc *impl.TrustTokenService, realm string) impl.RealmView {
	t.Helper()
	view, err := svc.RegisterRealm(realm)
	if err != nil {
		t.Fatalf("RegisterRealm(%s): %v", realm, err)
	}
	return view
}

func rotateKey(t *testing.T, svc *impl.TrustTokenService, realm, key string) impl.RotateReceipt {
	t.Helper()
	receipt, err := svc.RotateProofKey(realm, key)
	if err != nil {
		t.Fatalf("RotateProofKey(%s, %s): %v", realm, key, err)
	}
	return receipt
}

func issueToken(t *testing.T, svc *impl.TrustTokenService, realm, subject, key, entropy string, uses int) impl.IssueReceipt {
	t.Helper()
	receipt, err := svc.IssueToken(realm, subject, key, entropy, uses)
	if err != nil {
		t.Fatalf("IssueToken(%s, %s): %v", realm, subject, err)
	}
	if receipt.Token == "" {
		t.Fatalf("IssueToken(%s, %s) returned an empty token", realm, subject)
	}
	return receipt
}

func validateToken(t *testing.T, svc *impl.TrustTokenService, token, key string) impl.ValidationView {
	t.Helper()
	view, err := svc.ValidateToken(token, key)
	if err != nil {
		t.Fatalf("ValidateToken(%s): %v", token, err)
	}
	return view
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewServiceReportsEmptyState(t *testing.T) {
	svc := impl.NewTrustTokenService(testTokenConfig())
	if got := svc.Config(); got != testTokenConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTokenConfig())
	}
	if got := svc.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := svc.Realms(); len(got) != 0 {
		t.Fatalf("Realms() = %v, want none", got)
	}
	if got := svc.RealmCount(); got != 0 {
		t.Fatalf("RealmCount() = %d, want 0", got)
	}
	if view, ok := svc.Realm("app1"); ok || view.Realm != "" {
		t.Fatalf("Realm(app1) = %+v/%v, want an unknown realm", view, ok)
	}
	if key, generation, ok := svc.CurrentProofKey("app1"); ok || key != "" || generation != 0 {
		t.Fatalf("CurrentProofKey(app1) = %q/%d/%v, want no key", key, generation, ok)
	}
	if got := svc.ProofKeys("app1"); len(got) != 0 {
		t.Fatalf("ProofKeys(app1) = %v, want none", got)
	}
	if got := svc.Tokens(); len(got) != 0 {
		t.Fatalf("Tokens() = %v, want none", got)
	}
	if got := svc.TokenCount(); got != 0 {
		t.Fatalf("TokenCount() = %d, want 0", got)
	}
	if got := svc.RealmTokens("app1"); len(got) != 0 {
		t.Fatalf("RealmTokens(app1) = %v, want none", got)
	}
	if got := svc.SubjectTokens("alice"); len(got) != 0 {
		t.Fatalf("SubjectTokens(alice) = %v, want none", got)
	}
	if got := svc.RevokedCount(); got != 0 {
		t.Fatalf("RevokedCount() = %d, want 0", got)
	}
	if got := svc.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := svc.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := svc.LastIssue(); got != (impl.IssueReceipt{}) {
		t.Fatalf("LastIssue() = %+v, want zero", got)
	}
	if got := svc.LastValidation(); got != (impl.ValidationView{}) {
		t.Fatalf("LastValidation() = %+v, want zero", got)
	}
	if got := svc.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate() on an empty service: %v", err)
	}
}

func TestRegisterRealmAndRotateProofKey(t *testing.T) {
	svc := newTokenService(t)
	if got := registerRealm(t, svc, "app1"); got != (impl.RealmView{Realm: "app1", Revision: 1}) {
		t.Fatalf("RegisterRealm(app1) = %+v, want an empty realm at revision 1", got)
	}
	if got := registerRealm(t, svc, "app2"); got != (impl.RealmView{Realm: "app2", Revision: 2}) {
		t.Fatalf("RegisterRealm(app2) = %+v, want an empty realm at revision 2", got)
	}
	wantNames(t, "Realms()", svc.Realms(), []string{"app1", "app2"})
	if got := svc.RealmCount(); got != 2 {
		t.Fatalf("RealmCount() = %d, want 2", got)
	}
	if _, err := svc.RegisterRealm("app1"); !errors.Is(err, impl.ErrDuplicateRealm) {
		t.Fatalf("repeated RegisterRealm = %v, want ErrDuplicateRealm", err)
	}
	if _, err := svc.RegisterRealm(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterRealm with an empty name = %v, want ErrArgument", err)
	}
	if got := rotateKey(t, svc, "app1", "k1"); got != (impl.RotateReceipt{Realm: "app1", Key: "k1", KeyGeneration: 1, Revision: 3}) {
		t.Fatalf("RotateProofKey(app1, k1) = %+v, want the first key generation at revision 3", got)
	}
	if got := rotateKey(t, svc, "app1", "k2"); got != (impl.RotateReceipt{Realm: "app1", Key: "k2", Retired: "k1", KeyGeneration: 2, Revision: 4}) {
		t.Fatalf("RotateProofKey(app1, k2) = %+v, want the retired k1 at revision 4", got)
	}
	wantNames(t, "ProofKeys(app1)", svc.ProofKeys("app1"), []string{"k2", "k1"})
	if key, generation, ok := svc.CurrentProofKey("app1"); !ok || key != "k2" || generation != 2 {
		t.Fatalf("CurrentProofKey(app1) = %q/%d/%v, want k2 at generation 2", key, generation, ok)
	}
	rotateKey(t, svc, "app1", "k3")
	wantNames(t, "ProofKeys(app1) after the third rotation", svc.ProofKeys("app1"), []string{"k3", "k2"})
	view, ok := svc.Realm("app1")
	if !ok || view.Key != "k3" || view.KeyGeneration != 3 || view.Keys != 2 || view.Tokens != 0 || view.Revoked != 0 {
		t.Fatalf("Realm(app1) = %+v/%v, want k3 over two retained keys", view, ok)
	}
	if _, err := svc.RotateProofKey("app1", "k3"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateProofKey to the current key = %v, want ErrArgument", err)
	}
	if _, err := svc.RotateProofKey("app1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateProofKey to an empty key = %v, want ErrArgument", err)
	}
	if _, err := svc.RotateProofKey("ghost", "k9"); !errors.Is(err, impl.ErrUnknownRealm) {
		t.Fatalf("RotateProofKey on an unknown realm = %v, want ErrUnknownRealm", err)
	}
	if got := svc.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureBoundsAndRejection(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	registerRealm(t, svc, "app2")
	tight := testTokenConfig()
	tight.MaxRealms = 1
	if err := svc.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the realm count = %v, want ErrConfig", err)
	}
	if got := svc.Config(); got != testTokenConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxRealms:      5,
		MaxTokens:      6,
		MaxKeyRing:     3,
		MaxRevocations: 5,
		MaxEntropy:     32,
		MaxScan:        12,
	}
	if err := svc.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := svc.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := svc.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := wide
	negative.MaxScan = -2
	if err := svc.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan bound = %v, want ErrConfig", err)
	}
	if got := svc.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	if got := svc.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3 after two registrations and one configure", got)
	}
	for i := 0; i < 4; i++ {
		if _, err := svc.RegisterRealm("r" + string(rune('a'+i))); err != nil && !errors.Is(err, impl.ErrRealmLimit) {
			t.Fatalf("RegisterRealm past the widened cap: %v", err)
		}
	}
	if got := svc.RealmCount(); got != 5 {
		t.Fatalf("RealmCount() = %d, want the widened realm cap honoured", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssueAndValidateToken(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	issued := issueToken(t, svc, "app1", "alice", "k1", "entropy-1", 2)
	stripped := issued
	stripped.Token = ""
	if stripped != (impl.IssueReceipt{Realm: "app1", Subject: "alice", KeyGeneration: 1, Uses: 2, Revision: 3}) {
		t.Fatalf("IssueToken = %+v, want a two-use token bound to generation 1", stripped)
	}
	view, ok := svc.Token(issued.Token)
	if !ok || view != (impl.TokenView{Token: issued.Token, Realm: "app1", Subject: "alice", KeyGeneration: 1, Uses: 2, UsesLeft: 2, Revision: 3}) {
		t.Fatalf("Token(%s) = %+v/%v, want the live two-use token", issued.Token, view, ok)
	}
	wantNames(t, "Tokens()", svc.Tokens(), []string{issued.Token})
	wantNames(t, "RealmTokens(app1)", svc.RealmTokens("app1"), []string{issued.Token})
	wantNames(t, "SubjectTokens(alice)", svc.SubjectTokens("alice"), []string{issued.Token})
	first := validateToken(t, svc, issued.Token, "k1")
	if first != (impl.ValidationView{Token: issued.Token, Realm: "app1", Subject: "alice", KeyGeneration: 1, UsesLeft: 1, Revision: 4}) {
		t.Fatalf("ValidateToken = %+v, want one use left at revision 4", first)
	}
	if got := svc.LastValidation(); got != first {
		t.Fatalf("LastValidation() = %+v, want %+v", got, first)
	}
	second := validateToken(t, svc, issued.Token, "k1")
	if second.UsesLeft != 0 {
		t.Fatalf("ValidateToken = %+v, want the budget spent", second)
	}
	if _, err := svc.ValidateToken(issued.Token, "k1"); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("ValidateToken past the use budget = %v, want ErrTokenExpired", err)
	}
	if _, err := svc.IssueToken("app1", "bob", "k0", "entropy-2", 1); !errors.Is(err, impl.ErrStaleProofKey) {
		t.Fatalf("IssueToken with a retired or unknown key = %v, want ErrStaleProofKey", err)
	}
	if _, err := svc.ValidateToken("nope", "k1"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("ValidateToken on an unknown token = %v, want ErrUnknownToken", err)
	}
	if _, err := svc.ValidateToken(issued.Token, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ValidateToken with an empty proof key = %v, want ErrArgument", err)
	}
	stats := svc.Stats()
	if stats.Cancelled != 0 || stats.Issued != 1 || stats.Validated != 2 || stats.Rejected != 3 || stats.Tokens != 1 {
		t.Fatalf("Stats() = %+v, want one token, two validations and three rejections", stats)
	}
	if got := svc.Summary(); got != (impl.Summary{Realms: 1, Tokens: 1, Revocations: 0, Subjects: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one realm holding one subject", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateInvalidatesOldBindings(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	issued := issueToken(t, svc, "app1", "alice", "k1", "entropy-1", 1)
	rotateKey(t, svc, "app1", "k2")
	if _, err := svc.ValidateToken(issued.Token, "k1"); !errors.Is(err, impl.ErrStaleProofKey) {
		t.Fatalf("ValidateToken with the retired key = %v, want ErrStaleProofKey", err)
	}
	if _, err := svc.RenewToken(issued.Token, "k1"); !errors.Is(err, impl.ErrStaleProofKey) {
		t.Fatalf("RenewToken with the retired key = %v, want ErrStaleProofKey", err)
	}
	if _, err := svc.RenewToken(issued.Token, "k2"); !errors.Is(err, impl.ErrStaleProofKey) {
		t.Fatalf("RenewToken of a token bound to the retired generation = %v, want ErrStaleProofKey", err)
	}
	fresh := issueToken(t, svc, "app1", "bob", "k2", "entropy-2", 1)
	if fresh.KeyGeneration != 2 {
		t.Fatalf("IssueToken after the rotation = %+v, want key generation 2", fresh)
	}
	if got := validateToken(t, svc, fresh.Token, "k2"); got.KeyGeneration != 2 || got.UsesLeft != 0 {
		t.Fatalf("ValidateToken after the rotation = %+v, want the generation 2 binding spent", got)
	}
	view, _ := svc.Realm("app1")
	if view.Tokens != 1 || view.KeyGeneration != 2 {
		t.Fatalf("Realm(app1) = %+v, want one live token over generation 2", view)
	}
	if got := svc.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRenewTokenRestoresUses(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	issued := issueToken(t, svc, "app1", "alice", "k1", "entropy-1", 2)
	validateToken(t, svc, issued.Token, "k1")
	renewed, err := svc.RenewToken(issued.Token, "k1")
	if err != nil {
		t.Fatalf("RenewToken: %v", err)
	}
	if renewed != (impl.RenewReceipt{Token: issued.Token, KeyGeneration: 1, Uses: 2, UsesLeft: 2, Revision: 5}) {
		t.Fatalf("RenewToken = %+v, want the use budget reset at revision 5", renewed)
	}
	validateToken(t, svc, issued.Token, "k1")
	validateToken(t, svc, issued.Token, "k1")
	if _, err := svc.ValidateToken(issued.Token, "k1"); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("ValidateToken after the renewed budget = %v, want ErrTokenExpired", err)
	}
	if got := svc.Stats().Renewed; got != 1 {
		t.Fatalf("Stats().Renewed = %d, want 1", got)
	}
	if got := svc.Stats().Validated; got != 3 {
		t.Fatalf("Stats().Validated = %d, want 3", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCancelTokenRevokesSequence(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	first := issueToken(t, svc, "app1", "alice", "k1", "entropy-1", 1)
	second := issueToken(t, svc, "app1", "bob", "k1", "entropy-2", 1)
	cancelled, err := svc.CancelToken(first.Token, "k1")
	if err != nil {
		t.Fatalf("CancelToken: %v", err)
	}
	if cancelled != (impl.CancelReceipt{Token: first.Token, Realm: "app1", Sequence: 1, Revoked: 1, Revision: 5}) {
		t.Fatalf("CancelToken = %+v, want the first sequence revoked at revision 5", cancelled)
	}
	if _, ok := svc.Token(first.Token); ok {
		t.Fatalf("Token(%s) is still live after the cancellation", first.Token)
	}
	wantNames(t, "Tokens()", svc.Tokens(), []string{second.Token})
	wantNames(t, "SubjectTokens(alice)", svc.SubjectTokens("alice"), nil)
	if _, err := svc.ValidateToken(first.Token, "k1"); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("ValidateToken on a cancelled token = %v, want ErrTokenRevoked", err)
	}
	if _, err := svc.CancelToken(first.Token, "k1"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("repeated CancelToken = %v, want ErrUnknownToken", err)
	}
	if got := svc.RevokedCount(); got != 1 {
		t.Fatalf("RevokedCount() = %d, want 1", got)
	}
	if got := svc.Stats().Cancelled; got != 1 {
		t.Fatalf("Stats().Cancelled = %d, want 1", got)
	}
	if got := svc.LastIssue(); got.Token != second.Token {
		t.Fatalf("LastIssue() = %+v, want the second token", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedIssueRequests(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	if _, err := svc.IssueToken("app1", "alice", "k1", "entropy-1", 1); !errors.Is(err, impl.ErrStaleProofKey) {
		t.Fatalf("IssueToken before any proof key = %v, want ErrStaleProofKey", err)
	}
	rotateKey(t, svc, "app1", "k1")
	cases := []struct {
		name string
		err  error
		call func() error
	}{
		{"empty realm", impl.ErrArgument, func() error { _, err := svc.IssueToken("", "alice", "k1", "e", 1); return err }},
		{"unknown realm", impl.ErrUnknownRealm, func() error { _, err := svc.IssueToken("ghost", "alice", "k1", "e", 1); return err }},
		{"empty subject", impl.ErrArgument, func() error { _, err := svc.IssueToken("app1", "", "k1", "e", 1); return err }},
		{"empty proof key", impl.ErrArgument, func() error { _, err := svc.IssueToken("app1", "alice", "", "e", 1); return err }},
		{"empty entropy", impl.ErrArgument, func() error { _, err := svc.IssueToken("app1", "alice", "k1", "", 1); return err }},
		{"long entropy", impl.ErrEntropy, func() error {
			_, err := svc.IssueToken("app1", "alice", "k1", "0123456789abcdefg", 1)
			return err
		}},
		{"zero uses", impl.ErrArgument, func() error { _, err := svc.IssueToken("app1", "alice", "k1", "e", 0); return err }},
	}
	for _, item := range cases {
		if err := item.call(); !errors.Is(err, item.err) {
			t.Fatalf("IssueToken with %s = %v, want %v", item.name, err, item.err)
		}
	}
	if got := svc.TokenCount(); got != 0 {
		t.Fatalf("TokenCount() = %d, want the rejected requests to issue nothing", got)
	}
	if got := svc.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if got := svc.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedValidations(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	issued := issueToken(t, svc, "app1", "alice", "k1", "entropy-1", 2)
	if _, err := svc.ValidateToken("", "k1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ValidateToken with an empty token = %v, want ErrArgument", err)
	}
	if _, err := svc.ValidateToken("ghost", "k1"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("ValidateToken with an unknown token = %v, want ErrUnknownToken", err)
	}
	if _, err := svc.ValidateToken(issued.Token, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ValidateToken with an empty proof key = %v, want ErrArgument", err)
	}
	if _, err := svc.ValidateToken(issued.Token, "k9"); !errors.Is(err, impl.ErrProofKeyMismatch) {
		t.Fatalf("ValidateToken with a foreign proof key = %v, want ErrProofKeyMismatch", err)
	}
	if got := validateToken(t, svc, issued.Token, "k1"); got.UsesLeft != 1 {
		t.Fatalf("ValidateToken = %+v, want the rejected attempts to leave one use", got)
	}
	if _, err := svc.CancelToken(issued.Token, "k1"); err != nil {
		t.Fatalf("CancelToken: %v", err)
	}
	if _, err := svc.ValidateToken(issued.Token, "k1"); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("ValidateToken after the cancellation = %v, want ErrTokenRevoked", err)
	}
	if got := svc.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := svc.Stats().Validated; got != 1 {
		t.Fatalf("Stats().Validated = %d, want 1", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidRealmAndKeyOperations(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	registerRealm(t, svc, "app2")
	registerRealm(t, svc, "app3")
	if _, err := svc.RegisterRealm("app4"); !errors.Is(err, impl.ErrRealmLimit) {
		t.Fatalf("RegisterRealm past the realm cap = %v, want ErrRealmLimit", err)
	}
	rotateKey(t, svc, "app1", "k1")
	if _, err := svc.RotateProofKey("app9", "k2"); !errors.Is(err, impl.ErrUnknownRealm) {
		t.Fatalf("RotateProofKey on an unknown realm = %v, want ErrUnknownRealm", err)
	}
	if _, err := svc.RotateProofKey("app1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateProofKey with an empty key = %v, want ErrArgument", err)
	}
	if _, err := svc.RotateProofKey("app1", "k1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateProofKey to the same key = %v, want ErrArgument", err)
	}
	if key, generation, ok := svc.CurrentProofKey("app1"); !ok || key != "k1" || generation != 1 {
		t.Fatalf("CurrentProofKey(app1) = %q/%d/%v, want k1 unchanged", key, generation, ok)
	}
	wantNames(t, "ProofKeys(app1)", svc.ProofKeys("app1"), []string{"k1"})
	if got := svc.RealmCount(); got != 3 {
		t.Fatalf("RealmCount() = %d, want 3", got)
	}
	if got := svc.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4 after three registrations and one rotation", got)
	}
	if got := svc.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRealmTokenQuota(t *testing.T) {
	cfg := testTokenConfig()
	cfg.MaxTokens = 2
	svc := impl.NewTrustTokenService(cfg)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	first := issueToken(t, svc, "app1", "alice", "k1", "e1", 1)
	second := issueToken(t, svc, "app1", "bob", "k1", "e2", 1)
	if _, err := svc.IssueToken("app1", "carol", "k1", "e3", 1); !errors.Is(err, impl.ErrTokenLimit) {
		t.Fatalf("IssueToken past the realm quota = %v, want ErrTokenLimit", err)
	}
	wantNames(t, "Tokens()", svc.Tokens(), []string{first.Token, second.Token})
	wide := cfg
	wide.MaxTokens = 3
	if err := svc.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	third := issueToken(t, svc, "app1", "carol", "k1", "e3", 1)
	if got := svc.TokenCount(); got != 3 {
		t.Fatalf("TokenCount() = %d, want 3", got)
	}
	wantNames(t, "SubjectTokens(carol)", svc.SubjectTokens("carol"), []string{third.Token})
	if got := svc.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevocationSweepKeepsNewestRecords(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	var issued []string
	for i := 0; i < 3; i++ {
		receipt := issueToken(t, svc, "app1", "alice", "k1", "entropy", 1)
		issued = append(issued, receipt.Token)
		if _, err := svc.CancelToken(receipt.Token, "k1"); err != nil {
			t.Fatalf("CancelToken: %v", err)
		}
	}
	if got := svc.RevokedCount(); got != 3 {
		t.Fatalf("RevokedCount() = %d, want 3", got)
	}
	report, err := svc.SweepRevocations(2)
	if err != nil {
		t.Fatalf("SweepRevocations(2): %v", err)
	}
	if report.Swept != 1 || report.Remaining != 2 {
		t.Fatalf("SweepRevocations(2) = %+v, want one swept and two retained", report)
	}
	if report.Scanned < 1 || report.Scanned > testTokenConfig().MaxScan {
		t.Fatalf("SweepRevocations(2) scanned %d records, want between 1 and %d", report.Scanned, testTokenConfig().MaxScan)
	}
	if report.Revision != svc.Generation() {
		t.Fatalf("SweepRevocations(2) revision = %d, want %d", report.Revision, svc.Generation())
	}
	if got := svc.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if _, err := svc.ValidateToken(issued[2], "k1"); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("ValidateToken on a retained cancellation = %v, want ErrTokenRevoked", err)
	}
	again, err := svc.SweepRevocations(2)
	if err != nil {
		t.Fatalf("repeated SweepRevocations(2): %v", err)
	}
	if again.Swept != 0 || again.Remaining != 2 {
		t.Fatalf("repeated SweepRevocations(2) = %+v, want no change", again)
	}
	if got := svc.Stats().Sweeps; got != 2 {
		t.Fatalf("Stats().Sweeps = %d, want 2", got)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsBindings(t *testing.T) {
	source := newTokenService(t)
	registerRealm(t, source, "app1")
	rotateKey(t, source, "app1", "k1")
	alice := issueToken(t, source, "app1", "alice", "k1", "entropy-1", 2)
	bob := issueToken(t, source, "app1", "bob", "k1", "entropy-2", 3)
	validateToken(t, source, alice.Token, "k1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTrustTokenService(impl.Config{
		MaxRealms:      1,
		MaxTokens:      1,
		MaxKeyRing:     1,
		MaxRevocations: 1,
		MaxEntropy:     4,
		MaxScan:        2,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTokenConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != source.Generation()+1 {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation()+1)
	}
	if key, generation, ok := fresh.CurrentProofKey("app1"); !ok || key != "k1" || generation != 1 {
		t.Fatalf("CurrentProofKey(app1) after restore = %q/%d/%v, want k1 at generation 1", key, generation, ok)
	}
	if got := fresh.TokenCount(); got != 2 {
		t.Fatalf("TokenCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Token(alice.Token); !ok || view.UsesLeft != 1 || view.KeyGeneration != 1 {
		t.Fatalf("Token(alice) after restore = %+v/%v, want one use left on generation 1", view, ok)
	}
	if view, ok := fresh.Token(bob.Token); !ok || view.UsesLeft != 3 {
		t.Fatalf("Token(bob) after restore = %+v/%v, want the full budget", view, ok)
	}
	if got := validateToken(t, fresh, bob.Token, "k1"); got.UsesLeft != 2 {
		t.Fatalf("ValidateToken(bob) after restore = %+v, want two uses left", got)
	}
	if got := validateToken(t, fresh, alice.Token, "k1"); got.UsesLeft != 0 {
		t.Fatalf("ValidateToken(alice) after restore = %+v, want the last use spent", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-trust-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.TokenCount(); got != 2 {
			t.Fatalf("TokenCount() after rejected payload %d = %d, want 2", i, got)
		}
		if key, generation, ok := fresh.CurrentProofKey("app1"); !ok || key != "k1" || generation != 1 {
			t.Fatalf("CurrentProofKey(app1) after rejected payload %d = %q/%d/%v, want k1 unchanged", i, key, generation, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores after rejected payloads = %d, want 1", got)
	}
	more := issueToken(t, fresh, "app1", "carol", "k1", "entropy-3", 1)
	wantNames(t, "SubjectTokens(carol)", fresh.SubjectTokens("carol"), []string{more.Token})
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredServiceContinuesLifecycle(t *testing.T) {
	source := newTokenService(t)
	registerRealm(t, source, "app1")
	rotateKey(t, source, "app1", "k1")
	issued := issueToken(t, source, "app1", "alice", "k1", "entropy-1", 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newTokenService(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	rotateKey(t, fresh, "app1", "k2")
	if _, err := fresh.ValidateToken(issued.Token, "k1"); !errors.Is(err, impl.ErrStaleProofKey) {
		t.Fatalf("ValidateToken after a rotation on the restored service = %v, want ErrStaleProofKey", err)
	}
	next := issueToken(t, fresh, "app1", "bob", "k2", "entropy-2", 1)
	if got := validateToken(t, fresh, next.Token, "k2"); got.KeyGeneration != 2 || got.UsesLeft != 0 {
		t.Fatalf("ValidateToken on the restored service = %+v, want a spent generation 2 binding", got)
	}
	cancelled, err := fresh.CancelToken(next.Token, "k2")
	if err != nil {
		t.Fatalf("CancelToken: %v", err)
	}
	if cancelled.Sequence != 2 || cancelled.Revoked != 1 {
		t.Fatalf("CancelToken = %+v, want the second sequence revoked", cancelled)
	}
	report, err := fresh.SweepRevocations(1)
	if err != nil {
		t.Fatalf("SweepRevocations(1): %v", err)
	}
	if report.Swept != 0 || report.Remaining != 1 {
		t.Fatalf("SweepRevocations(1) = %+v, want no change", report)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelValidationOnDistinctTokens(t *testing.T) {
	svc := newTokenService(t)
	registerRealm(t, svc, "app1")
	rotateKey(t, svc, "app1", "k1")
	var tokens []string
	for i := 0; i < 4; i++ {
		receipt := issueToken(t, svc, "app1", "subject-"+string(rune('a'+i)), "k1", "entropy", 1)
		tokens = append(tokens, receipt.Token)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(tokens))
	for _, token := range tokens {
		wg.Add(1)
		go func(value string) {
			defer wg.Done()
			if _, err := svc.ValidateToken(value, "k1"); err != nil {
				failures <- err
			}
		}(token)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("ValidateToken: %v", err)
	}
	for _, token := range tokens {
		view, ok := svc.Token(token)
		if !ok || view.UsesLeft != 0 {
			t.Fatalf("Token(%s) = %+v/%v, want the single use spent", token, view, ok)
		}
	}
	stats := svc.Stats()
	if stats.Validated != 4 || stats.Rejected != 0 || stats.Tokens != 4 {
		t.Fatalf("Stats() = %+v, want four validations over distinct tokens", stats)
	}
	if err := svc.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
