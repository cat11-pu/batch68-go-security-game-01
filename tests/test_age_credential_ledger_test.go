package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-age-assurance-credential"
)

func testCredentialConfig() impl.Config {
	return impl.Config{
		MaxCredentials:       6,
		MaxIssuers:           4,
		MaxKeyHistory:        4,
		MaxCredentialAgeDays: 365,
		MaxScan:              32,
	}
}

func newCredentials(t *testing.T) *impl.AgeCredentialLedger {
	t.Helper()
	return impl.NewAgeCredentialLedger(testCredentialConfig())
}

func mustRegisterIssuer(t *testing.T, ledger *impl.AgeCredentialLedger, issuer string) impl.IssuerView {
	t.Helper()
	view, err := ledger.RegisterIssuer(issuer)
	if err != nil {
		t.Fatalf("RegisterIssuer(%s): %v", issuer, err)
	}
	return view
}

func mustIssueCredential(t *testing.T, ledger *impl.AgeCredentialLedger, user, issuer string, ageDays int) impl.CredentialView {
	t.Helper()
	view, err := ledger.IssueCredential(user, issuer, ageDays)
	if err != nil {
		t.Fatalf("IssueCredential(%s, %s, %d): %v", user, issuer, ageDays, err)
	}
	return view
}

func mustPresent(t *testing.T, ledger *impl.AgeCredentialLedger, user string, minAge int) impl.PresentationReport {
	t.Helper()
	report, err := ledger.PresentCredential(user, minAge)
	if err != nil {
		t.Fatalf("PresentCredential(%s, %d): %v", user, minAge, err)
	}
	checkCredentialScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkCredentialScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 0 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 0 and %d", scanned, max)
	}
}

func wantCredentialStrings(t *testing.T, what string, got, want []string) {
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

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewAgeCredentialLedger(testCredentialConfig())
	if got := ledger.Config(); got != testCredentialConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCredentialConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.IssuerCount(); got != 0 {
		t.Fatalf("IssuerCount() = %d, want 0", got)
	}
	if view, ok := ledger.Issuer("i1"); ok || view.Issuer != "" {
		t.Fatalf("Issuer(i1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Issuers(); len(got) != 0 {
		t.Fatalf("Issuers() = %v, want none", got)
	}
	if got := ledger.KeyCount("i1"); got != 0 {
		t.Fatalf("KeyCount(i1) = %d, want 0", got)
	}
	if got := ledger.Keys("i1"); len(got) != 0 {
		t.Fatalf("Keys(i1) = %v, want none", got)
	}
	if view, ok := ledger.KeyAt("i1", 1); ok || view.Issuer != "" {
		t.Fatalf("KeyAt(i1, 1) = %+v/%v, want none", view, ok)
	}
	if got, ok := ledger.CurrentIssuerKey("i1"); ok || got != 0 {
		t.Fatalf("CurrentIssuerKey(i1) = %d/%v, want none", got, ok)
	}
	if got := ledger.CredentialCount(); got != 0 {
		t.Fatalf("CredentialCount() = %d, want 0", got)
	}
	if view, ok := ledger.Credential("u1"); ok || view.User != "" {
		t.Fatalf("Credential(u1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Credentials(); len(got) != 0 {
		t.Fatalf("Credentials() = %v, want none", got)
	}
	if got := ledger.Revoked(); len(got) != 0 {
		t.Fatalf("Revoked() = %v, want none", got)
	}
	if got := ledger.Expired(); len(got) != 0 {
		t.Fatalf("Expired() = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastIssue(); got != (impl.CredentialView{}) {
		t.Fatalf("LastIssue() = %+v, want zero", got)
	}
	if got := ledger.LastPresent(); got != (impl.PresentationReport{}) {
		t.Fatalf("LastPresent() = %+v, want zero", got)
	}
	if got := ledger.LastRevoke(); got != (impl.RevokeReport{}) {
		t.Fatalf("LastRevoke() = %+v, want zero", got)
	}
	if got := ledger.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndAcceptsIssuanceShrink(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	mustRegisterIssuer(t, ledger, "i2")
	mustIssueCredential(t, ledger, "u1", "i1", 10)
	mustIssueCredential(t, ledger, "u2", "i2", 20)
	tightCredentials := testCredentialConfig()
	tightCredentials.MaxCredentials = 1
	if err := ledger.Configure(tightCredentials); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the credential count = %v, want ErrConfig", err)
	}
	tightIssuers := testCredentialConfig()
	tightIssuers.MaxIssuers = 1
	if err := ledger.Configure(tightIssuers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the issuer count = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testCredentialConfig()
	negative.MaxCredentialAgeDays = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative age limit = %v, want ErrConfig", err)
	}
	shrink := testCredentialConfig()
	shrink.MaxCredentialAgeDays = 5
	if err := ledger.Configure(shrink); err != nil {
		t.Fatalf("Configure with a narrower issuance age = %v, want it accepted", err)
	}
	if got := ledger.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if view, ok := ledger.Credential("u1"); !ok || view.AgeDays != 10 {
		t.Fatalf("Credential(u1) = %+v/%v, want the issued age kept", view, ok)
	}
	if err := ledger.Configure(testCredentialConfig()); err != nil {
		t.Fatalf("Configure back to the original bounds: %v", err)
	}
	stats := ledger.Stats()
	if stats.IssuerRegistrations != 2 || stats.Issues != 2 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two issuers, two credentials and four rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Credentials: 2, Issuers: 2, Keys: 2, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want two credentials over two issuers", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterIssuerAndRotateKeys(t *testing.T) {
	ledger := newCredentials(t)
	if _, err := ledger.RegisterIssuer(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterIssuer with an empty identifier = %v, want ErrArgument", err)
	}
	first := mustRegisterIssuer(t, ledger, "i1")
	if first != (impl.IssuerView{Issuer: "i1", KeyGen: 1, Keys: 1}) {
		t.Fatalf("RegisterIssuer(i1) = %+v, want the first key generation", first)
	}
	if _, err := ledger.RegisterIssuer("i1"); !errors.Is(err, impl.ErrDuplicateIssuer) {
		t.Fatalf("repeated RegisterIssuer = %v, want ErrDuplicateIssuer", err)
	}
	if _, err := ledger.RotateIssuerKey("i1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateIssuerKey to generation zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.RotateIssuerKey("i1", 1); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RotateIssuerKey to the current generation = %v, want ErrKeyOrder", err)
	}
	if _, err := ledger.RotateIssuerKey("i1", 3); !errors.Is(err, impl.ErrKeyOrder) {
		t.Fatalf("RotateIssuerKey skipping a generation = %v, want ErrKeyOrder", err)
	}
	second, err := ledger.RotateIssuerKey("i1", 2)
	if err != nil {
		t.Fatalf("RotateIssuerKey(i1, 2): %v", err)
	}
	if second != (impl.KeyView{Issuer: "i1", KeyGen: 2, Active: true}) {
		t.Fatalf("RotateIssuerKey(i1, 2) = %+v, want the second generation", second)
	}
	want := []impl.KeyView{
		{Issuer: "i1", KeyGen: 1},
		{Issuer: "i1", KeyGen: 2, Active: true},
	}
	if got := ledger.Keys("i1"); !slices.Equal(got, want) {
		t.Fatalf("Keys(i1) = %+v, want %+v", got, want)
	}
	if view, ok := ledger.KeyAt("i1", 1); !ok || view.Active {
		t.Fatalf("KeyAt(i1, 1) = %+v/%v, want it retired", view, ok)
	}
	if got, ok := ledger.CurrentIssuerKey("i1"); !ok || got != 2 {
		t.Fatalf("CurrentIssuerKey(i1) = %d/%v, want 2", got, ok)
	}
	if _, err := ledger.RotateIssuerKey("i1", 3); err != nil {
		t.Fatalf("RotateIssuerKey(i1, 3): %v", err)
	}
	if _, err := ledger.RotateIssuerKey("i1", 4); err != nil {
		t.Fatalf("RotateIssuerKey(i1, 4): %v", err)
	}
	if _, err := ledger.RotateIssuerKey("i1", 5); !errors.Is(err, impl.ErrKeyHistory) {
		t.Fatalf("RotateIssuerKey past the key history = %v, want ErrKeyHistory", err)
	}
	if view, ok := ledger.Issuer("i1"); !ok || view != (impl.IssuerView{Issuer: "i1", KeyGen: 4, Keys: 4}) {
		t.Fatalf("Issuer(i1) = %+v/%v, want four key generations", view, ok)
	}
	stats := ledger.Stats()
	if stats.IssuerRegistrations != 1 || stats.Rotations != 3 || stats.Rejected != 6 || stats.KeysHeld != 4 {
		t.Fatalf("Stats() = %+v, want three rotations and six rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssueCredentialIndexesUsers(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	first := mustIssueCredential(t, ledger, "u1", "i1", 30)
	if first != (impl.CredentialView{
		User: "u1", Issuer: "i1", IssuerKeyGen: 1, AgeDays: 30,
	}) {
		t.Fatalf("IssueCredential(u1) = %+v, want a credential on generation one", first)
	}
	mustIssueCredential(t, ledger, "u2", "i1", 200)
	if view, ok := ledger.Credential("u1"); !ok || view != first {
		t.Fatalf("Credential(u1) = %+v/%v, want %+v", view, ok, first)
	}
	wantCredentialStrings(t, "Credentials()", ledger.Credentials(), []string{"u1", "u2"})
	if view, ok := ledger.Issuer("i1"); !ok || view.Credentials != 2 {
		t.Fatalf("Issuer(i1) = %+v/%v, want two credentials", view, ok)
	}
	if view, ok := ledger.KeyAt("i1", 1); !ok || view.Credentials != 2 {
		t.Fatalf("KeyAt(i1, 1) = %+v/%v, want two credentials on the generation", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Credentials: 2, Issuers: 1, Keys: 1, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want two credentials over one key", got)
	}
	stats := ledger.Stats()
	if stats.Issues != 2 || stats.CredentialsHeld != 2 || stats.KeysHeld != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two issues", stats)
	}
	if got := ledger.LastIssue(); got != (impl.CredentialView{
		User: "u2", Issuer: "i1", IssuerKeyGen: 1, AgeDays: 200,
	}) {
		t.Fatalf("LastIssue() = %+v, want the second credential", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPresentCredentialMinimalDisclosureAndCache(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	mustIssueCredential(t, ledger, "u1", "i1", 30)
	first := mustPresent(t, ledger, "u1", 18)
	first.Scanned = 0
	if first != (impl.PresentationReport{
		User: "u1", Issuer: "i1", MinAge: 18, Valid: true, AgeOver: true, Disclosed: 1, Revision: 2,
	}) {
		t.Fatalf("PresentCredential(u1, 18) = %+v, want an age-over proof at revision 2", first)
	}
	hit := mustPresent(t, ledger, "u1", 18)
	if !hit.Cached || !hit.Valid || !hit.AgeOver {
		t.Fatalf("second PresentCredential(u1, 18) = %+v, want a cached proof", hit)
	}
	under := mustPresent(t, ledger, "u1", 40)
	under.Scanned = 0
	if under != (impl.PresentationReport{
		User: "u1", Issuer: "i1", MinAge: 40, Valid: true, Disclosed: 1, Revision: 2,
	}) {
		t.Fatalf("PresentCredential(u1, 40) = %+v, want a valid credential with an under-age answer", under)
	}
	underHit := mustPresent(t, ledger, "u1", 40)
	if !underHit.Cached || underHit.AgeOver {
		t.Fatalf("second PresentCredential(u1, 40) = %+v, want a cached under-age answer", underHit)
	}
	if got := ledger.LastPresent(); got != underHit {
		t.Fatalf("LastPresent() = %+v, want %+v", got, underHit)
	}
	stats := ledger.Stats()
	if stats.Presents != 4 || stats.CacheHits != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want four presentations and two cache hits", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevokeCredentialUpdatesStatus(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	mustIssueCredential(t, ledger, "u1", "i1", 30)
	mustPresent(t, ledger, "u1", 18)
	report, err := ledger.RevokeCredential("u1")
	if err != nil {
		t.Fatalf("RevokeCredential(u1): %v", err)
	}
	checkCredentialScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.RevokeReport{User: "u1", Revoked: 1, Revision: 3}) {
		t.Fatalf("RevokeCredential(u1) = %+v, want one revoked credential at revision 3", report)
	}
	if view, ok := ledger.Credential("u1"); !ok || !view.Revoked {
		t.Fatalf("Credential(u1) = %+v/%v, want it revoked", view, ok)
	}
	wantCredentialStrings(t, "Revoked()", ledger.Revoked(), []string{"u1"})
	if _, err := ledger.RevokeCredential("u1"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("repeated RevokeCredential = %v, want ErrRevoked", err)
	}
	if _, err := ledger.RevokeCredential("ghost"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("RevokeCredential for an unknown user = %v, want ErrUnknownCredential", err)
	}
	if got := ledger.LastRevoke(); got != report {
		t.Fatalf("LastRevoke() = %+v, want %+v", got, report)
	}
	stats := ledger.Stats()
	if stats.Revokes != 1 || stats.Rejected != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one revocation and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireCredentialsMarksOldClaims(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	mustIssueCredential(t, ledger, "u1", "i1", 10)
	mustIssueCredential(t, ledger, "u2", "i1", 100)
	mustIssueCredential(t, ledger, "u3", "i1", 200)
	mustPresent(t, ledger, "u3", 18)
	expired, err := ledger.ExpireCredentials(50)
	if err != nil {
		t.Fatalf("ExpireCredentials(50): %v", err)
	}
	checkCredentialScan(t, expired.Scanned, ledger.Config().MaxScan)
	expired.Scanned = 0
	if expired != (impl.ExpireReport{Limit: 50, Expired: 2, Dropped: 2, Revision: 5}) {
		t.Fatalf("ExpireCredentials(50) = %+v, want two expired credentials at revision 5", expired)
	}
	if view, ok := ledger.Credential("u1"); !ok || view.Expired {
		t.Fatalf("Credential(u1) = %+v/%v, want it still usable", view, ok)
	}
	if view, ok := ledger.Credential("u2"); !ok || !view.Expired {
		t.Fatalf("Credential(u2) = %+v/%v, want it expired", view, ok)
	}
	wantCredentialStrings(t, "Expired()", ledger.Expired(), []string{"u2", "u3"})
	if got := ledger.Summary(); got != (impl.Summary{
		Credentials: 3, Issuers: 1, Expired: 2, Keys: 1, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want two expired credentials", got)
	}
	if _, err := ledger.PresentCredential("u2", 18); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("PresentCredential of an expired credential = %v, want ErrExpired", err)
	}
	again, err := ledger.ExpireCredentials(50)
	if err != nil {
		t.Fatalf("repeated ExpireCredentials(50): %v", err)
	}
	again.Scanned = 0
	if again != (impl.ExpireReport{Limit: 50, Expired: 2, Revision: 6}) {
		t.Fatalf("repeated ExpireCredentials(50) = %+v, want no newly expired credential", again)
	}
	if got := ledger.LastExpire(); got != again {
		t.Fatalf("LastExpire() = %+v, want %+v", got, again)
	}
	stats := ledger.Stats()
	if stats.Expires != 2 || stats.Presents != 1 || stats.Rejected != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two expiration passes and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedArguments(t *testing.T) {
	ledger := newCredentials(t)
	if _, err := ledger.RegisterIssuer(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterIssuer with an empty identifier = %v, want ErrArgument", err)
	}
	mustRegisterIssuer(t, ledger, "i1")
	if _, err := ledger.RegisterIssuer("i1"); !errors.Is(err, impl.ErrDuplicateIssuer) {
		t.Fatalf("repeated RegisterIssuer = %v, want ErrDuplicateIssuer", err)
	}
	if _, err := ledger.IssueCredential("", "i1", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueCredential with an empty user = %v, want ErrArgument", err)
	}
	if _, err := ledger.IssueCredential("u1", "ghost", 10); !errors.Is(err, impl.ErrUnknownIssuer) {
		t.Fatalf("IssueCredential for an unknown issuer = %v, want ErrUnknownIssuer", err)
	}
	if _, err := ledger.IssueCredential("u1", "i1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueCredential with age zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.IssueCredential("u1", "i1", 366); !errors.Is(err, impl.ErrAgeLimit) {
		t.Fatalf("IssueCredential above the age limit = %v, want ErrAgeLimit", err)
	}
	mustIssueCredential(t, ledger, "u1", "i1", 10)
	if _, err := ledger.IssueCredential("u1", "i1", 10); !errors.Is(err, impl.ErrDuplicateCredential) {
		t.Fatalf("IssueCredential for a user holding one = %v, want ErrDuplicateCredential", err)
	}
	if _, err := ledger.PresentCredential("", 18); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PresentCredential with an empty user = %v, want ErrArgument", err)
	}
	if _, err := ledger.PresentCredential("u1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PresentCredential with min age zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.PresentCredential("ghost", 18); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("PresentCredential for an unknown user = %v, want ErrUnknownCredential", err)
	}
	if _, err := ledger.RotateIssuerKey("ghost", 2); !errors.Is(err, impl.ErrUnknownIssuer) {
		t.Fatalf("RotateIssuerKey for an unknown issuer = %v, want ErrUnknownIssuer", err)
	}
	if _, err := ledger.RevokeCredential("ghost"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("RevokeCredential for an unknown user = %v, want ErrUnknownCredential", err)
	}
	if _, err := ledger.ExpireCredentials(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ExpireCredentials with a zero limit = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 13 || stats.Issues != 1 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want thirteen rejections at revision 2", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCredentialIssuerAndKeyQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxCredentials:       2,
		MaxIssuers:           2,
		MaxKeyHistory:        2,
		MaxCredentialAgeDays: 365,
		MaxScan:              16,
	}
	ledger := impl.NewAgeCredentialLedger(cfg)
	mustRegisterIssuer(t, ledger, "i1")
	mustRegisterIssuer(t, ledger, "i2")
	if _, err := ledger.RegisterIssuer("i3"); !errors.Is(err, impl.ErrIssuerLimit) {
		t.Fatalf("RegisterIssuer past the issuer capacity = %v, want ErrIssuerLimit", err)
	}
	mustIssueCredential(t, ledger, "u1", "i1", 10)
	mustIssueCredential(t, ledger, "u2", "i1", 10)
	if _, err := ledger.IssueCredential("u3", "i1", 10); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("IssueCredential past the credential capacity = %v, want ErrCredentialLimit", err)
	}
	if _, err := ledger.RotateIssuerKey("i1", 2); err != nil {
		t.Fatalf("RotateIssuerKey(i1, 2): %v", err)
	}
	if _, err := ledger.RotateIssuerKey("i1", 3); !errors.Is(err, impl.ErrKeyHistory) {
		t.Fatalf("RotateIssuerKey past the key history = %v, want ErrKeyHistory", err)
	}
	tightCredentials := cfg
	tightCredentials.MaxCredentials = 1
	if err := ledger.Configure(tightCredentials); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the credential count = %v, want ErrConfig", err)
	}
	tightIssuers := cfg
	tightIssuers.MaxIssuers = 1
	if err := ledger.Configure(tightIssuers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the issuer count = %v, want ErrConfig", err)
	}
	tightKeys := cfg
	tightKeys.MaxKeyHistory = 1
	if err := ledger.Configure(tightKeys); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the key count = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxCredentials:       4,
		MaxIssuers:           4,
		MaxKeyHistory:        4,
		MaxCredentialAgeDays: 365,
		MaxScan:              24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustIssueCredential(t, ledger, "u3", "i2", 10)
	mustRegisterIssuer(t, ledger, "i3")
	if got := ledger.Summary(); got != (impl.Summary{
		Credentials: 3, Issuers: 3, Keys: 4, Revision: 7,
	}) {
		t.Fatalf("Summary() = %+v, want three credentials over four keys", got)
	}
	stats := ledger.Stats()
	if stats.IssuerRegistrations != 3 || stats.Issues != 3 || stats.Rotations != 1 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want three issues and six rejections", stats)
	}
	if stats.KeysHeld != 4 || stats.CredentialsHeld != 3 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want four keys and three credentials", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPresentAndExpireScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxCredentials:       6,
		MaxIssuers:           4,
		MaxKeyHistory:        4,
		MaxCredentialAgeDays: 365,
		MaxScan:              8,
	}
	ledger := impl.NewAgeCredentialLedger(cfg)
	mustRegisterIssuer(t, ledger, "i1")
	mustIssueCredential(t, ledger, "u1", "i1", 10)
	mustIssueCredential(t, ledger, "u2", "i1", 10)
	present := mustPresent(t, ledger, "u1", 18)
	checkCredentialScan(t, present.Scanned, ledger.Config().MaxScan)
	expire, err := ledger.ExpireCredentials(100)
	if err != nil {
		t.Fatalf("ExpireCredentials(100): %v", err)
	}
	checkCredentialScan(t, expire.Scanned, ledger.Config().MaxScan)
	if got := ledger.Stats().Scanned; got < 0 || got > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 0 and %d", got, ledger.Config().MaxScan)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newCredentials(t)
	mustRegisterIssuer(t, source, "i1")
	mustIssueCredential(t, source, "u1", "i1", 10)
	mustIssueCredential(t, source, "u2", "i1", 20)
	mustPresent(t, source, "u2", 18)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewAgeCredentialLedger(impl.Config{
		MaxCredentials:       10,
		MaxIssuers:           10,
		MaxKeyHistory:        8,
		MaxCredentialAgeDays: 365,
		MaxScan:              48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCredentialConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testCredentialConfig())
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.IssuerCount(); got != 1 {
		t.Fatalf("IssuerCount() after restore = %d, want 1", got)
	}
	if got := fresh.CredentialCount(); got != 2 {
		t.Fatalf("CredentialCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Credential("u1"); !ok || view.AgeDays != 10 || view.IssuerKeyGen != 1 {
		t.Fatalf("Credential(u1) after restore = %+v/%v, want the first claim", view, ok)
	}
	if view, ok := fresh.KeyAt("i1", 1); !ok || view.Credentials != 2 {
		t.Fatalf("KeyAt(i1, 1) after restore = %+v/%v, want two credentials", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Credentials: 2, Issuers: 1, Keys: 1, Revision: 3,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	mustIssueCredential(t, fresh, "u3", "i1", 30)
	report := mustPresent(t, fresh, "u3", 18)
	if !report.Valid || !report.AgeOver || report.Revision != 4 {
		t.Fatalf("PresentCredential(u3) after restore = %+v, want the continued ledger", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	mustIssueCredential(t, ledger, "u1", "i1", 10)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-credential-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := ledger.CredentialCount(); got != 1 {
			t.Fatalf("CredentialCount() after rejected payload %d = %d, want 1", i, got)
		}
		if view, ok := ledger.Credential("u1"); !ok || view.AgeDays != 10 || view.Revoked {
			t.Fatalf("Credential(u1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelIssuanceAndPresentation(t *testing.T) {
	cfg := impl.Config{
		MaxCredentials:       10,
		MaxIssuers:           4,
		MaxKeyHistory:        4,
		MaxCredentialAgeDays: 365,
		MaxScan:              32,
	}
	ledger := impl.NewAgeCredentialLedger(cfg)
	mustRegisterIssuer(t, ledger, "i1")
	users := []string{"u0", "u1", "u2", "u3", "u4", "u5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(users)*2)
	for _, user := range users {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := ledger.IssueCredential(name, "i1", 20); err != nil {
				failures <- err
			}
		}(user)
	}
	wg.Wait()
	for _, user := range users {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := ledger.PresentCredential(name, 18); err != nil {
				failures <- err
			}
		}(user)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel credential operation: %v", err)
	}
	for _, user := range users {
		if view, ok := ledger.Credential(user); !ok || view.AgeDays != 20 {
			t.Fatalf("Credential(%s) = %+v/%v, want an issued claim", user, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Issues != 6 || stats.Presents != 6 || stats.Rejected != 0 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want six issues and six presentations", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Credentials: 6, Issuers: 1, Keys: 1, Revision: 7,
	}) {
		t.Fatalf("Summary() = %+v, want six credentials over one key", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssuanceAgeLimitBoundary(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	atLimit := mustIssueCredential(t, ledger, "u1", "i1", 365)
	if atLimit.AgeDays != 365 {
		t.Fatalf("IssueCredential at the age limit = %+v, want it accepted", atLimit)
	}
	if _, err := ledger.IssueCredential("u2", "i1", 366); !errors.Is(err, impl.ErrAgeLimit) {
		t.Fatalf("IssueCredential above the age limit = %v, want ErrAgeLimit", err)
	}
	shrink := testCredentialConfig()
	shrink.MaxCredentialAgeDays = 300
	if err := ledger.Configure(shrink); err != nil {
		t.Fatalf("Configure with a narrower issuance age: %v", err)
	}
	if _, err := ledger.IssueCredential("u3", "i1", 301); !errors.Is(err, impl.ErrAgeLimit) {
		t.Fatalf("IssueCredential above the narrower limit = %v, want ErrAgeLimit", err)
	}
	atShrunkLimit := mustIssueCredential(t, ledger, "u4", "i1", 300)
	if atShrunkLimit.AgeDays != 300 {
		t.Fatalf("IssueCredential at the narrower limit = %+v, want it accepted", atShrunkLimit)
	}
	if view, ok := ledger.Credential("u1"); !ok || view.AgeDays != 365 {
		t.Fatalf("Credential(u1) = %+v/%v, want the earlier claim kept", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rejected != 2 || stats.Issues != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two issues and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireBoundaryAndRejections(t *testing.T) {
	ledger := newCredentials(t)
	mustRegisterIssuer(t, ledger, "i1")
	mustIssueCredential(t, ledger, "u1", "i1", 100)
	if _, err := ledger.ExpireCredentials(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ExpireCredentials with a zero limit = %v, want ErrArgument", err)
	}
	atLimit, err := ledger.ExpireCredentials(100)
	if err != nil {
		t.Fatalf("ExpireCredentials(100): %v", err)
	}
	atLimit.Scanned = 0
	if atLimit != (impl.ExpireReport{Limit: 100, Revision: 3}) {
		t.Fatalf("ExpireCredentials(100) = %+v, want the exact-age credential kept", atLimit)
	}
	if view, ok := ledger.Credential("u1"); !ok || view.Expired {
		t.Fatalf("Credential(u1) = %+v/%v, want it not expired", view, ok)
	}
	over, err := ledger.ExpireCredentials(99)
	if err != nil {
		t.Fatalf("ExpireCredentials(99): %v", err)
	}
	over.Scanned = 0
	if over != (impl.ExpireReport{Limit: 99, Expired: 1, Dropped: 1, Revision: 4}) {
		t.Fatalf("ExpireCredentials(99) = %+v, want the credential expired", over)
	}
	if _, err := ledger.PresentCredential("u1", 18); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("PresentCredential of an expired credential = %v, want ErrExpired", err)
	}
	if _, err := ledger.RevokeCredential("ghost"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("RevokeCredential for an unknown user = %v, want ErrUnknownCredential", err)
	}
	stats := ledger.Stats()
	if stats.Expires != 2 || stats.Rejected != 3 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two expiration passes and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
