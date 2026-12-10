package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-oauth-code-redemption"
)

func testConfig() impl.LedgerConfig {
	return impl.LedgerConfig{
		MaxClients:        8,
		MaxCodes:          24,
		MaxCodesPerClient: 6,
		CodeTTL:           300,
		MaxComparisons:    8,
		SweepBudget:       8,
	}
}

func newLedger(t *testing.T) *impl.AuthCodeRedemptionLedger {
	t.Helper()
	return impl.NewAuthCodeRedemptionLedger(testConfig())
}

func redirectURI(clientID string) string {
	return "https://" + clientID + ".example/cb"
}

func codeSpec(code, clientID, subject string, issuedAt int64) impl.CodeSpec {
	return impl.CodeSpec{
		Code:        code,
		ClientID:    clientID,
		Subject:     subject,
		RedirectURI: redirectURI(clientID),
		Challenge:   "verifier-" + code,
		Method:      impl.MethodPlain,
		Scopes:      []string{"profile", "email"},
		IssuedAt:    issuedAt,
	}
}

func registerClient(t *testing.T, ledger *impl.AuthCodeRedemptionLedger, clientID string) impl.Client {
	t.Helper()
	client, err := ledger.RegisterClient(clientID)
	if err != nil {
		t.Fatalf("RegisterClient(%s): %v", clientID, err)
	}
	return client
}

func issueCode(t *testing.T, ledger *impl.AuthCodeRedemptionLedger, code, clientID, subject string, issuedAt int64) impl.CodeView {
	t.Helper()
	view, err := ledger.Issue(codeSpec(code, clientID, subject, issuedAt))
	if err != nil {
		t.Fatalf("Issue(%s, %s, %s, %d): %v", code, clientID, subject, issuedAt, err)
	}
	return view
}

func redeemCode(ledger *impl.AuthCodeRedemptionLedger, code, clientID, verifier string) (impl.Redemption, error) {
	return ledger.Redeem(impl.RedeemRequest{
		Code:        code,
		ClientID:    clientID,
		RedirectURI: redirectURI(clientID),
		Verifier:    verifier,
	})
}

func codeViewsEqual(got, want impl.CodeView) bool {
	return got == want
}

func TestNewLedgerAdvertisesEmptyState(t *testing.T) {
	ledger := newLedger(t)
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if client, ok := ledger.Client("c1"); ok || client.ClientID != "" {
		t.Fatalf("Client(c1) = %+v/%v, want an unknown client", client, ok)
	}
	if view, ok := ledger.Code("code-1"); ok || view.Code != "" {
		t.Fatalf("Code(code-1) = %+v/%v, want an unknown code", view, ok)
	}
	if got := ledger.Clients(10); len(got) != 0 {
		t.Fatalf("Clients(10) = %v, want no client", got)
	}
	if got := ledger.CodesOfClient("c1", 10); len(got) != 0 {
		t.Fatalf("CodesOfClient(c1) = %v, want no code", got)
	}
	if got := ledger.CodesOfSubject("alice", 10); len(got) != 0 {
		t.Fatalf("CodesOfSubject(alice) = %v, want no code", got)
	}
	if got := ledger.Pending(10); len(got) != 0 {
		t.Fatalf("Pending(10) = %v, want no code", got)
	}
	if got := ledger.PendingOfClient("c1", 10); len(got) != 0 {
		t.Fatalf("PendingOfClient(c1) = %v, want no code", got)
	}
	if got := ledger.ClientCount(); got != 0 {
		t.Fatalf("ClientCount() = %d, want 0", got)
	}
	if got := ledger.CodeCount(); got != 0 {
		t.Fatalf("CodeCount() = %d, want 0", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if got := ledger.ClientCodeCount("c1"); got != 0 {
		t.Fatalf("ClientCodeCount(c1) = %d, want 0", got)
	}
	if got := ledger.SubjectCodeCount("alice"); got != 0 {
		t.Fatalf("SubjectCodeCount(alice) = %d, want 0", got)
	}
	if got := ledger.LastExpiry(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpiry() = %+v, want zero", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.LedgerStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Now(); got != 0 {
		t.Fatalf("Now() = %d, want 0", got)
	}
	client := registerClient(t, ledger, "c1")
	if client != (impl.Client{ClientID: "c1", Quota: 6, Sequence: 1, Generation: 1}) {
		t.Fatalf("RegisterClient(c1) = %+v, want a fresh client at sequence 1", client)
	}
	if got := ledger.ClientCount(); got != 1 {
		t.Fatalf("ClientCount() = %d, want 1", got)
	}
	view := issueCode(t, ledger, "code-1", "c1", "alice", 100)
	want := impl.CodeView{
		Code:       "code-1",
		ClientID:   "c1",
		Subject:    "alice",
		State:      impl.CodePending,
		ScopeCount: 2,
		IssuedAt:   100,
		ExpiresAt:  400,
		Sequence:   2,
		Generation: 2,
	}
	if !codeViewsEqual(view, want) {
		t.Fatalf("Issue(code-1) = %+v, want %+v", view, want)
	}
	if got, ok := ledger.Code("code-1"); !ok || !codeViewsEqual(got, want) {
		t.Fatalf("Code(code-1) = %+v/%v, want the issued code", got, ok)
	}
	if got := ledger.CodesOfClient("c1", 10); len(got) != 1 || !codeViewsEqual(got[0], want) {
		t.Fatalf("CodesOfClient(c1) = %+v, want exactly code-1", got)
	}
	if got := ledger.CodesOfSubject("alice", 10); len(got) != 1 || !codeViewsEqual(got[0], want) {
		t.Fatalf("CodesOfSubject(alice) = %+v, want exactly code-1", got)
	}
	if got := ledger.Pending(10); len(got) != 1 || !codeViewsEqual(got[0], want) {
		t.Fatalf("Pending(10) = %+v, want exactly code-1", got)
	}
	if got := ledger.PendingOfClient("c1", 10); len(got) != 1 || !codeViewsEqual(got[0], want) {
		t.Fatalf("PendingOfClient(c1) = %+v, want exactly code-1", got)
	}
	if got := ledger.ClientCodeCount("c1"); got != 1 {
		t.Fatalf("ClientCodeCount(c1) = %d, want 1", got)
	}
	if got := ledger.SubjectCodeCount("alice"); got != 1 {
		t.Fatalf("SubjectCodeCount(alice) = %d, want 1", got)
	}
	if got := ledger.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() = %d, want 1", got)
	}
	if got := ledger.CodeCount(); got != 1 {
		t.Fatalf("CodeCount() = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 1, Codes: 1, Pending: 1, Subjects: 1, Sequence: 2, Generation: 2}) {
		t.Fatalf("Summary() = %+v, want one pending code", got)
	}
	if got := ledger.Stats(); got != (impl.LedgerStats{Clients: 1, Codes: 1, Pending: 1, Issued: 1, Generation: 2}) {
		t.Fatalf("Stats() = %+v, want one issued code", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestConfigureTightensClientQuota(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCodesPerClient = 2
	ledger := impl.NewAuthCodeRedemptionLedger(cfg)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	issueCode(t, ledger, "code-2", "c1", "bob", 100)
	if _, err := ledger.Issue(codeSpec("code-3", "c1", "alice", 100)); !errors.Is(err, impl.ErrClientQuota) {
		t.Fatalf("Issue past the client quota = %v, want ErrClientQuota", err)
	}
	if got := ledger.CodeCount(); got != 2 {
		t.Fatalf("CodeCount() = %d, want the rejected code to leave no row", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two issued codes and one rejection", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Configure(testConfig()); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() after Configure = %d, want 4", got)
	}
	issueCode(t, ledger, "code-3", "c1", "alice", 100)
	client, ok := ledger.Client("c1")
	if !ok || client.Quota != 6 || client.Codes != 3 || client.Pending != 3 {
		t.Fatalf("Client(c1) = %+v/%v, want three codes under a quota of six", client, ok)
	}
	stats = ledger.Stats()
	if stats.Issued != 3 || stats.Rejected != 1 || stats.Codes != 3 || stats.Pending != 3 || stats.Generation != 5 {
		t.Fatalf("Stats() = %+v, want three issued codes", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestConfigureTightensCodeBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCodes = 2
	ledger := impl.NewAuthCodeRedemptionLedger(cfg)
	registerClient(t, ledger, "c1")
	registerClient(t, ledger, "c2")
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	issueCode(t, ledger, "code-2", "c2", "bob", 100)
	if _, err := ledger.Issue(codeSpec("code-3", "c2", "bob", 100)); !errors.Is(err, impl.ErrCodeLimit) {
		t.Fatalf("Issue past the code budget = %v, want ErrCodeLimit", err)
	}
	if got := ledger.CodeCount(); got != 2 {
		t.Fatalf("CodeCount() = %d, want 2", got)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Configure(testConfig()); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	issueCode(t, ledger, "code-3", "c2", "bob", 100)
	if got := ledger.CodeCount(); got != 3 {
		t.Fatalf("CodeCount() = %d, want 3 after widening", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 3 || stats.Rejected != 1 || stats.Generation != 6 {
		t.Fatalf("Stats() = %+v, want three issued codes", stats)
	}
	if err := ledger.Configure(impl.LedgerConfig{}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Configure(zero bounds) = %v, want ErrInvalidConfig", err)
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the previous bounds", got)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() after a rejected configure = %d, want 6", got)
	}
}

func TestIssueIndexesClientAndSubject(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	registerClient(t, ledger, "c2")
	first := issueCode(t, ledger, "code-1", "c1", "alice", 100)
	second := issueCode(t, ledger, "code-2", "c1", "bob", 110)
	third := issueCode(t, ledger, "code-3", "c2", "alice", 120)
	if first.Sequence != 3 || second.Sequence != 4 || third.Sequence != 5 {
		t.Fatalf("issue sequences = %d/%d/%d, want 3/4/5", first.Sequence, second.Sequence, third.Sequence)
	}
	if view, ok := ledger.Code("code-2"); !ok || !codeViewsEqual(view, second) {
		t.Fatalf("Code(code-2) = %+v/%v, want the second code", view, ok)
	}
	clientCodes := ledger.CodesOfClient("c1", 10)
	if len(clientCodes) != 2 || !codeViewsEqual(clientCodes[0], first) || !codeViewsEqual(clientCodes[1], second) {
		t.Fatalf("CodesOfClient(c1) = %+v, want code-1 then code-2", clientCodes)
	}
	if got := ledger.CodesOfClient("c1", 1); len(got) != 1 || got[0].Code != "code-1" {
		t.Fatalf("CodesOfClient(c1, 1) = %+v, want code-1", got)
	}
	if got := ledger.CodesOfClient("c1", 0); len(got) != 0 {
		t.Fatalf("CodesOfClient(c1, 0) = %+v, want no code", got)
	}
	subjectCodes := ledger.CodesOfSubject("alice", 10)
	if len(subjectCodes) != 2 || subjectCodes[0].Code != "code-1" || subjectCodes[1].Code != "code-3" {
		t.Fatalf("CodesOfSubject(alice) = %+v, want code-1 then code-3", subjectCodes)
	}
	if got := ledger.CodesOfSubject("bob", 10); len(got) != 1 || got[0].Code != "code-2" {
		t.Fatalf("CodesOfSubject(bob) = %+v, want code-2", got)
	}
	if got := ledger.ClientCodeCount("c1"); got != 2 {
		t.Fatalf("ClientCodeCount(c1) = %d, want 2", got)
	}
	if got := ledger.ClientCodeCount("c2"); got != 1 {
		t.Fatalf("ClientCodeCount(c2) = %d, want 1", got)
	}
	if got := ledger.SubjectCodeCount("alice"); got != 2 {
		t.Fatalf("SubjectCodeCount(alice) = %d, want 2", got)
	}
	if got := ledger.SubjectCodeCount("bob"); got != 1 {
		t.Fatalf("SubjectCodeCount(bob) = %d, want 1", got)
	}
	if got := ledger.CodeCount(); got != 3 {
		t.Fatalf("CodeCount() = %d, want 3", got)
	}
	if got := ledger.PendingCount(); got != 3 {
		t.Fatalf("PendingCount() = %d, want 3", got)
	}
	if got := ledger.Pending(2); len(got) != 2 || got[0].Code != "code-1" || got[1].Code != "code-2" {
		t.Fatalf("Pending(2) = %+v, want the first two codes", got)
	}
	if got := ledger.Pending(10); len(got) != 3 {
		t.Fatalf("Pending(10) = %+v, want three codes", got)
	}
	if got := ledger.PendingOfClient("c1", 10); len(got) != 2 {
		t.Fatalf("PendingOfClient(c1) = %+v, want two codes", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Clients: 2, Codes: 3, Pending: 3, Subjects: 2, Sequence: 5, Generation: 5}) {
		t.Fatalf("Summary() = %+v, want three pending codes over two subjects", got)
	}
	stats := ledger.Stats()
	if stats.Clients != 2 || stats.Codes != 3 || stats.Pending != 3 || stats.Issued != 3 || stats.Generation != 5 {
		t.Fatalf("Stats() = %+v, want three issued codes", stats)
	}
}

func TestRedeemConsumesCodeOnce(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	if err := ledger.AdvanceTo(200); err != nil {
		t.Fatalf("AdvanceTo(200): %v", err)
	}
	redemption, err := redeemCode(ledger, "code-1", "c1", "verifier-code-1")
	if err != nil {
		t.Fatalf("Redeem(code-1): %v", err)
	}
	if redemption.Code != "code-1" || redemption.ClientID != "c1" || redemption.Subject != "alice" || redemption.Token == "" {
		t.Fatalf("Redeem(code-1) = %+v, want a token for alice", redemption)
	}
	view, ok := ledger.Code("code-1")
	if !ok || view.State != impl.CodeRedeemed || view.Redemptions != 1 {
		t.Fatalf("Code(code-1) = %+v/%v, want one redemption", view, ok)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if got := ledger.Pending(10); len(got) != 0 {
		t.Fatalf("Pending(10) = %+v, want no code", got)
	}
	if got := ledger.CodesOfClient("c1", 10); len(got) != 1 || got[0].State != impl.CodeRedeemed {
		t.Fatalf("CodesOfClient(c1) = %+v, want the redeemed record", got)
	}
	if got := ledger.ClientCodeCount("c1"); got != 1 {
		t.Fatalf("ClientCodeCount(c1) = %d, want the record retained", got)
	}
	stats := ledger.Stats()
	if stats.Redeemed != 1 || stats.Tokens != 1 || stats.Rejected != 0 || stats.Pending != 0 || stats.Codes != 1 {
		t.Fatalf("Stats() = %+v, want one redemption and one token", stats)
	}
	if _, err := redeemCode(ledger, "code-1", "c1", "verifier-code-1"); !errors.Is(err, impl.ErrCodeRedeemed) {
		t.Fatalf("repeated Redeem = %v, want ErrCodeRedeemed", err)
	}
	stats = ledger.Stats()
	if stats.Redeemed != 1 || stats.Tokens != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() after a repeated redemption = %+v, want no second token", stats)
	}
	issueCode(t, ledger, "code-2", "c1", "alice", 150)
	second, err := redeemCode(ledger, "code-2", "c1", "verifier-code-2")
	if err != nil {
		t.Fatalf("Redeem(code-2): %v", err)
	}
	if second.Token == "" || second.Token == redemption.Token {
		t.Fatalf("tokens = %q and %q, want two distinct tokens", redemption.Token, second.Token)
	}
	stats = ledger.Stats()
	if stats.Redeemed != 2 || stats.Tokens != 2 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want two redemptions and two tokens", stats)
	}
}

func TestRedeemValidatesRedirectAndPKCE(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	if _, err := redeemCode(ledger, "code-1", "c1", "wrong-verifier"); !errors.Is(err, impl.ErrPKCEMismatch) {
		t.Fatalf("Redeem with a bad verifier = %v, want ErrPKCEMismatch", err)
	}
	if view, ok := ledger.Code("code-1"); !ok || view.State != impl.CodePending || view.Redemptions != 0 {
		t.Fatalf("Code(code-1) after a bad verifier = %+v/%v, want it still pending", view, ok)
	}
	_, err := ledger.Redeem(impl.RedeemRequest{Code: "code-1", ClientID: "c1", RedirectURI: "https://evil.example/cb", Verifier: "verifier-code-1"})
	if !errors.Is(err, impl.ErrRedirectMismatch) {
		t.Fatalf("Redeem with a bad redirect = %v, want ErrRedirectMismatch", err)
	}
	_, err = ledger.Redeem(impl.RedeemRequest{Code: "code-1", ClientID: "c2", RedirectURI: redirectURI("c2"), Verifier: "verifier-code-1"})
	if !errors.Is(err, impl.ErrClientMismatch) {
		t.Fatalf("Redeem from another client = %v, want ErrClientMismatch", err)
	}
	if _, err := redeemCode(ledger, "code-1", "c1", "verifier-code-1"); err != nil {
		t.Fatalf("Redeem(code-1) after rejected attempts: %v", err)
	}
	stats := ledger.Stats()
	if stats.Redeemed != 1 || stats.Tokens != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one redemption and three rejections", stats)
	}
	challenge := sha256.Sum256([]byte("verifier-code-2"))
	s256 := codeSpec("code-2", "c1", "bob", 120)
	s256.Challenge = hex.EncodeToString(challenge[:])
	s256.Method = impl.MethodS256
	if _, err := ledger.Issue(s256); err != nil {
		t.Fatalf("Issue(code-2, S256): %v", err)
	}
	if _, err := redeemCode(ledger, "code-2", "c1", "wrong-verifier"); !errors.Is(err, impl.ErrPKCEMismatch) {
		t.Fatalf("S256 Redeem with a bad verifier = %v, want ErrPKCEMismatch", err)
	}
	if _, err := redeemCode(ledger, "code-2", "c1", "verifier-code-2"); err != nil {
		t.Fatalf("S256 Redeem(code-2): %v", err)
	}
	stats = ledger.Stats()
	if stats.Redeemed != 2 || stats.Tokens != 2 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want two redemptions and four rejections", stats)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
}

func TestDenyClosesCode(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	issueCode(t, ledger, "code-2", "c1", "alice", 100)
	report, err := ledger.DenyRedemption("code-1", "resource owner declined")
	if err != nil {
		t.Fatalf("DenyRedemption(code-1): %v", err)
	}
	if report.Code != "code-1" || report.ClientID != "c1" || report.Subject != "alice" || report.State != impl.CodeDenied {
		t.Fatalf("DenyRedemption(code-1) = %+v, want a denied code", report)
	}
	if view, ok := ledger.Code("code-1"); !ok || view.State != impl.CodeDenied || view.Redemptions != 0 {
		t.Fatalf("Code(code-1) = %+v/%v, want it denied", view, ok)
	}
	if got := ledger.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() = %d, want 1", got)
	}
	if got := ledger.Pending(10); len(got) != 1 || got[0].Code != "code-2" {
		t.Fatalf("Pending(10) = %+v, want code-2 only", got)
	}
	if _, err := redeemCode(ledger, "code-1", "c1", "verifier-code-1"); !errors.Is(err, impl.ErrCodeDenied) {
		t.Fatalf("Redeem a denied code = %v, want ErrCodeDenied", err)
	}
	if _, err := ledger.DenyRedemption("code-1", "again"); !errors.Is(err, impl.ErrCodeDenied) {
		t.Fatalf("repeated DenyRedemption = %v, want ErrCodeDenied", err)
	}
	if _, err := ledger.DenyRedemption("ghost", "missing"); !errors.Is(err, impl.ErrCodeMissing) {
		t.Fatalf("DenyRedemption on an unknown code = %v, want ErrCodeMissing", err)
	}
	if err := ledger.Revoke("code-2"); err != nil {
		t.Fatalf("Revoke(code-2): %v", err)
	}
	if view, ok := ledger.Code("code-2"); !ok || view.State != impl.CodeRevoked {
		t.Fatalf("Code(code-2) = %+v/%v, want it revoked", view, ok)
	}
	if _, err := redeemCode(ledger, "code-2", "c1", "verifier-code-2"); !errors.Is(err, impl.ErrCodeRevoked) {
		t.Fatalf("Redeem a revoked code = %v, want ErrCodeRevoked", err)
	}
	if err := ledger.Revoke("code-2"); !errors.Is(err, impl.ErrCodeRevoked) {
		t.Fatalf("repeated Revoke = %v, want ErrCodeRevoked", err)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if got := ledger.ClientCodeCount("c1"); got != 2 {
		t.Fatalf("ClientCodeCount(c1) = %d, want both records retained", got)
	}
	stats := ledger.Stats()
	if stats.Denied != 1 || stats.Revoked != 1 || stats.Redeemed != 0 || stats.Rejected != 5 || stats.Codes != 2 {
		t.Fatalf("Stats() = %+v, want one denial, one revocation and five rejections", stats)
	}
}

func TestRevokeSubjectClosesPendingCodes(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	issueCode(t, ledger, "code-2", "c1", "alice", 100)
	issueCode(t, ledger, "code-3", "c1", "bob", 100)
	if _, err := redeemCode(ledger, "code-2", "c1", "verifier-code-2"); err != nil {
		t.Fatalf("Redeem(code-2): %v", err)
	}
	report, err := ledger.RevokeSubject("alice")
	if err != nil {
		t.Fatalf("RevokeSubject(alice): %v", err)
	}
	if report.Subject != "alice" || report.Revoked != 1 {
		t.Fatalf("RevokeSubject(alice) = %+v, want one pending code revoked", report)
	}
	if view, ok := ledger.Code("code-1"); !ok || view.State != impl.CodeRevoked {
		t.Fatalf("Code(code-1) = %+v/%v, want it revoked", view, ok)
	}
	if view, ok := ledger.Code("code-2"); !ok || view.State != impl.CodeRedeemed {
		t.Fatalf("Code(code-2) = %+v/%v, want it still redeemed", view, ok)
	}
	if view, ok := ledger.Code("code-3"); !ok || view.State != impl.CodePending {
		t.Fatalf("Code(code-3) = %+v/%v, want it still pending", view, ok)
	}
	if got := ledger.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() = %d, want 1", got)
	}
	if got := ledger.Pending(10); len(got) != 1 || got[0].Code != "code-3" {
		t.Fatalf("Pending(10) = %+v, want code-3 only", got)
	}
	if got := ledger.SubjectCodeCount("alice"); got != 2 {
		t.Fatalf("SubjectCodeCount(alice) = %d, want 2 retained records", got)
	}
	if got := ledger.CodesOfSubject("alice", 10); len(got) != 2 {
		t.Fatalf("CodesOfSubject(alice) = %+v, want two retained records", got)
	}
	report, err = ledger.RevokeSubject("alice")
	if err != nil || report.Revoked != 0 {
		t.Fatalf("RevokeSubject(alice) again = %+v/%v, want no further revocation", report, err)
	}
	if _, err := ledger.RevokeSubject("ghost"); !errors.Is(err, impl.ErrSubjectMissing) {
		t.Fatalf("RevokeSubject on an unknown subject = %v, want ErrSubjectMissing", err)
	}
	stats := ledger.Stats()
	if stats.Revoked != 1 || stats.Redeemed != 1 || stats.Rejected != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one subject revocation and one rejection", stats)
	}
}

func TestIssueRejectsMalformedInput(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	base := codeSpec("code-1", "c1", "alice", 100)
	cases := []struct {
		name string
		spec impl.CodeSpec
	}{
		{"empty code", func() impl.CodeSpec { spec := base; spec.Code = ""; return spec }()},
		{"empty client", func() impl.CodeSpec { spec := base; spec.ClientID = ""; return spec }()},
		{"empty subject", func() impl.CodeSpec { spec := base; spec.Subject = ""; return spec }()},
		{"empty redirect", func() impl.CodeSpec { spec := base; spec.RedirectURI = ""; return spec }()},
		{"empty challenge", func() impl.CodeSpec { spec := base; spec.Challenge = ""; return spec }()},
		{"unknown method", func() impl.CodeSpec { spec := base; spec.Method = "HS256"; return spec }()},
		{"no scopes", func() impl.CodeSpec { spec := base; spec.Scopes = nil; return spec }()},
		{"negative issue tick", func() impl.CodeSpec { spec := base; spec.IssuedAt = -1; return spec }()},
	}
	for _, tc := range cases {
		if _, err := ledger.Issue(tc.spec); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Issue(%s) = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
	if got := ledger.CodeCount(); got != 0 {
		t.Fatalf("CodeCount() = %d, want no issue after malformed input", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want no issue after malformed input", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want only the client registration", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 0 || stats.Rejected != int64(len(cases)) || stats.Codes != 0 {
		t.Fatalf("Stats() = %+v, want %d rejections", stats, len(cases))
	}
}

func TestIssueRejectsDuplicateAndUnknownClient(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	if _, err := ledger.RegisterClient("c1"); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("repeated RegisterClient = %v, want ErrClientExists", err)
	}
	if _, err := ledger.RegisterClient(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterClient with an empty identifier = %v, want ErrInvalidArgument", err)
	}
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	if _, err := ledger.Issue(codeSpec("code-1", "c1", "bob", 100)); !errors.Is(err, impl.ErrCodeExists) {
		t.Fatalf("repeated Issue on the same code = %v, want ErrCodeExists", err)
	}
	if _, err := ledger.Issue(codeSpec("code-2", "ghost", "alice", 100)); !errors.Is(err, impl.ErrClientMissing) {
		t.Fatalf("Issue on an unknown client = %v, want ErrClientMissing", err)
	}
	if got := ledger.ClientCount(); got != 1 {
		t.Fatalf("ClientCount() = %d, want 1", got)
	}
	if got := ledger.CodeCount(); got != 1 {
		t.Fatalf("CodeCount() = %d, want 1", got)
	}
	if got := ledger.CodesOfClient("c1", 10); len(got) != 1 || got[0].Code != "code-1" {
		t.Fatalf("CodesOfClient(c1) = %+v, want code-1 only", got)
	}
	if got := ledger.Clients(0); len(got) != 0 {
		t.Fatalf("Clients(0) = %+v, want no client", got)
	}
	if got := ledger.Clients(10); len(got) != 1 || got[0].ClientID != "c1" {
		t.Fatalf("Clients(10) = %+v, want c1", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 1 || stats.Rejected != 4 || stats.Clients != 1 || stats.Codes != 1 {
		t.Fatalf("Stats() = %+v, want one issue and four rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRedeemRejectsUnknownAndExpired(t *testing.T) {
	ledger := newLedger(t)
	if _, err := redeemCode(ledger, "ghost", "c1", "verifier"); !errors.Is(err, impl.ErrCodeMissing) {
		t.Fatalf("Redeem on an unknown code = %v, want ErrCodeMissing", err)
	}
	registerClient(t, ledger, "c1")
	issueCode(t, ledger, "code-1", "c1", "alice", 100)
	if err := ledger.AdvanceTo(400); err != nil {
		t.Fatalf("AdvanceTo(400): %v", err)
	}
	if _, err := redeemCode(ledger, "code-1", "c1", "verifier-code-1"); !errors.Is(err, impl.ErrCodeExpired) {
		t.Fatalf("Redeem at the deadline = %v, want ErrCodeExpired", err)
	}
	if view, ok := ledger.Code("code-1"); !ok || view.State != impl.CodePending {
		t.Fatalf("Code(code-1) = %+v/%v, want the record retained until expiry cleanup", view, ok)
	}
	report, err := ledger.Expire(400)
	if err != nil {
		t.Fatalf("Expire(400): %v", err)
	}
	if report.Now != 400 || report.Examined != 1 || report.Expired != 1 || report.Remaining != 0 {
		t.Fatalf("Expire(400) = %+v, want the expired code removed", report)
	}
	if _, ok := ledger.Code("code-1"); ok {
		t.Fatal("an expired code is still visible after cleanup")
	}
	if got := ledger.CodeCount(); got != 0 {
		t.Fatalf("CodeCount() = %d, want 0", got)
	}
	if _, err := redeemCode(ledger, "code-1", "c1", "verifier-code-1"); !errors.Is(err, impl.ErrCodeMissing) {
		t.Fatalf("Redeem after cleanup = %v, want ErrCodeMissing", err)
	}
	if _, err := ledger.DenyRedemption("ghost", "missing"); !errors.Is(err, impl.ErrCodeMissing) {
		t.Fatalf("DenyRedemption on an unknown code = %v, want ErrCodeMissing", err)
	}
	if err := ledger.Revoke("ghost"); !errors.Is(err, impl.ErrCodeMissing) {
		t.Fatalf("Revoke on an unknown code = %v, want ErrCodeMissing", err)
	}
	if _, err := ledger.RevokeSubject("ghost"); !errors.Is(err, impl.ErrSubjectMissing) {
		t.Fatalf("RevokeSubject on an unknown subject = %v, want ErrSubjectMissing", err)
	}
	stats := ledger.Stats()
	if stats.Expired != 1 || stats.Rejected != 6 || stats.Codes != 0 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want one expiry and six rejections", stats)
	}
}

func TestClientQuotaBoundsPendingQueue(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCodesPerClient = 3
	ledger := impl.NewAuthCodeRedemptionLedger(cfg)
	registerClient(t, ledger, "c1")
	registerClient(t, ledger, "c2")
	issueCode(t, ledger, "c1-code-1", "c1", "alice", 100)
	issueCode(t, ledger, "c1-code-2", "c1", "alice", 100)
	issueCode(t, ledger, "c1-code-3", "c1", "alice", 100)
	issueCode(t, ledger, "c2-code-1", "c2", "bob", 100)
	issueCode(t, ledger, "c2-code-2", "c2", "bob", 100)
	if _, err := ledger.Issue(codeSpec("c1-code-4", "c1", "alice", 100)); !errors.Is(err, impl.ErrClientQuota) {
		t.Fatalf("Issue past the client quota = %v, want ErrClientQuota", err)
	}
	if got := ledger.PendingCount(); got != 5 {
		t.Fatalf("PendingCount() = %d, want 5", got)
	}
	if got := ledger.Pending(10); len(got) != 5 || got[0].Code != "c1-code-1" || got[4].Code != "c2-code-2" {
		t.Fatalf("Pending(10) = %+v, want five codes in issue order", got)
	}
	if got := ledger.Pending(2); len(got) != 2 || got[0].Code != "c1-code-1" || got[1].Code != "c1-code-2" {
		t.Fatalf("Pending(2) = %+v, want the first two codes", got)
	}
	if got := ledger.PendingOfClient("c1", 10); len(got) != 3 {
		t.Fatalf("PendingOfClient(c1) = %+v, want three codes", got)
	}
	client, ok := ledger.Client("c1")
	if !ok || client.Quota != 3 || client.Codes != 3 || client.Pending != 3 {
		t.Fatalf("Client(c1) = %+v/%v, want a full client quota", client, ok)
	}
	if _, err := redeemCode(ledger, "c1-code-2", "c1", "verifier-c1-code-2"); err != nil {
		t.Fatalf("Redeem(c1-code-2): %v", err)
	}
	if got := ledger.PendingCount(); got != 4 {
		t.Fatalf("PendingCount() = %d, want 4", got)
	}
	if got := ledger.Pending(10); len(got) != 4 || got[0].Code != "c1-code-1" || got[1].Code != "c1-code-3" {
		t.Fatalf("Pending(10) = %+v, want the redeemed code dropped from the queue", got)
	}
	if got := ledger.CodesOfClient("c1", 10); len(got) != 3 || got[1].State != impl.CodeRedeemed {
		t.Fatalf("CodesOfClient(c1) = %+v, want all three retained records", got)
	}
	if stats := ledger.Stats(); stats.Comparisons <= 0 || stats.Comparisons > cfg.MaxComparisons {
		t.Fatalf("Stats().Comparisons after Redeem = %d, want between 1 and %d", stats.Comparisons, cfg.MaxComparisons)
	}
	if _, err := ledger.Issue(codeSpec("c1-code-4", "c1", "alice", 100)); !errors.Is(err, impl.ErrClientQuota) {
		t.Fatalf("Issue after a redemption = %v, want the redeemed code to keep its quota until cleanup", err)
	}
	if err := ledger.AdvanceTo(400); err != nil {
		t.Fatalf("AdvanceTo(400): %v", err)
	}
	report, err := ledger.Expire(400)
	if err != nil {
		t.Fatalf("Expire(400): %v", err)
	}
	if report.Examined != 5 || report.Expired != 5 || report.Remaining != 0 {
		t.Fatalf("Expire(400) = %+v, want all five codes removed", report)
	}
	if stats := ledger.Stats(); stats.Comparisons <= 0 || stats.Comparisons > cfg.MaxComparisons {
		t.Fatalf("Stats().Comparisons after Expire = %d, want between 1 and %d", stats.Comparisons, cfg.MaxComparisons)
	}
	if got := ledger.ClientCodeCount("c1"); got != 0 {
		t.Fatalf("ClientCodeCount(c1) after cleanup = %d, want 0", got)
	}
	if got := ledger.SubjectCodeCount("alice"); got != 0 {
		t.Fatalf("SubjectCodeCount(alice) after cleanup = %d, want 0", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() after cleanup = %d, want 0", got)
	}
	issueCode(t, ledger, "c1-code-4", "c1", "alice", 400)
	if got := ledger.CodeCount(); got != 1 {
		t.Fatalf("CodeCount() = %d, want the freed quota to allow one new code", got)
	}
	stats := ledger.Stats()
	if stats.Issued != 6 || stats.Redeemed != 1 || stats.Expired != 5 || stats.Rejected != 2 || stats.Tokens != 1 {
		t.Fatalf("Stats() = %+v, want six issued, one redeemed, five expired", stats)
	}
}

func TestExpireHonoursSweepBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCodes = 64
	cfg.MaxCodesPerClient = 64
	cfg.CodeTTL = 100
	cfg.MaxComparisons = 8
	cfg.SweepBudget = 4
	ledger := impl.NewAuthCodeRedemptionLedger(cfg)
	registerClient(t, ledger, "c1")
	for i := 0; i < 10; i++ {
		code := "code-" + strconv.Itoa(i)
		issueCode(t, ledger, code, "c1", "alice", 100)
	}
	if err := ledger.AdvanceTo(200); err != nil {
		t.Fatalf("AdvanceTo(200): %v", err)
	}
	report, err := ledger.Expire(200)
	if err != nil {
		t.Fatalf("Expire(200): %v", err)
	}
	if report != (impl.ExpireReport{Now: 200, Examined: 4, Expired: 4, Remaining: 6, Generation: 13}) {
		t.Fatalf("first Expire(200) = %+v, want four codes removed at generation 13", report)
	}
	if got := ledger.LastExpiry(); got != report {
		t.Fatalf("LastExpiry() = %+v, want the reported pass", got)
	}
	if stats := ledger.Stats(); stats.Comparisons != 4 {
		t.Fatalf("Stats().Comparisons = %d, want one comparison per examined code", stats.Comparisons)
	}
	if got := ledger.CodeCount(); got != 6 {
		t.Fatalf("CodeCount() = %d, want 6", got)
	}
	if got := ledger.ClientCodeCount("c1"); got != 6 {
		t.Fatalf("ClientCodeCount(c1) = %d, want 6", got)
	}
	report, err = ledger.Expire(200)
	if err != nil {
		t.Fatalf("second Expire(200): %v", err)
	}
	if report.Examined != 4 || report.Expired != 4 || report.Remaining != 2 || report.Generation != 14 {
		t.Fatalf("second Expire(200) = %+v, want four more codes removed", report)
	}
	report, err = ledger.Expire(200)
	if err != nil {
		t.Fatalf("third Expire(200): %v", err)
	}
	if report.Examined != 2 || report.Expired != 2 || report.Remaining != 0 || report.Generation != 15 {
		t.Fatalf("third Expire(200) = %+v, want the last two codes removed", report)
	}
	report, err = ledger.Expire(200)
	if err != nil {
		t.Fatalf("fourth Expire(200): %v", err)
	}
	if report.Examined != 0 || report.Expired != 0 || report.Remaining != 0 || report.Generation != 15 {
		t.Fatalf("fourth Expire(200) = %+v, want no change", report)
	}
	if got := ledger.CodeCount(); got != 0 {
		t.Fatalf("CodeCount() = %d, want 0", got)
	}
	if got := ledger.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if got := ledger.CodesOfClient("c1", 10); len(got) != 0 {
		t.Fatalf("CodesOfClient(c1) = %+v, want no code", got)
	}
	if got := ledger.CodesOfSubject("alice", 10); len(got) != 0 {
		t.Fatalf("CodesOfSubject(alice) = %+v, want no code", got)
	}
	if err := ledger.AdvanceTo(150); !errors.Is(err, impl.ErrClockBack) {
		t.Fatalf("AdvanceTo before the clock = %v, want ErrClockBack", err)
	}
	stats := ledger.Stats()
	if stats.Expired != 10 || stats.Codes != 0 || stats.Pending != 0 || stats.Generation != 15 {
		t.Fatalf("Stats() = %+v, want ten expired codes", stats)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	registerClient(t, ledger, "c2")
	issueCode(t, ledger, "c1-code-1", "c1", "alice", 100)
	issueCode(t, ledger, "c1-code-2", "c1", "alice", 110)
	issueCode(t, ledger, "c2-code-3", "c2", "bob", 120)
	if err := ledger.AdvanceTo(150); err != nil {
		t.Fatalf("AdvanceTo(150): %v", err)
	}
	if _, err := redeemCode(ledger, "c1-code-1", "c1", "verifier-c1-code-1"); err != nil {
		t.Fatalf("Redeem(c1-code-1): %v", err)
	}
	if _, err := ledger.DenyRedemption("c2-code-3", "declined"); err != nil {
		t.Fatalf("DenyRedemption(c2-code-3): %v", err)
	}
	sourceSummary := ledger.Summary()
	sourceStats := ledger.Stats()
	sourceGeneration := ledger.Generation()
	sourceNow := ledger.Now()
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	freshCfg := impl.LedgerConfig{
		MaxClients:        4,
		MaxCodes:          8,
		MaxCodesPerClient: 4,
		CodeTTL:           50,
		MaxComparisons:    4,
		SweepBudget:       2,
	}
	fresh := impl.NewAuthCodeRedemptionLedger(freshCfg)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != freshCfg {
		t.Fatalf("Config() after restore = %+v, want the target bounds", got)
	}
	if got := fresh.Now(); got != sourceNow {
		t.Fatalf("Now() after restore = %d, want %d", got, sourceNow)
	}
	if got := fresh.Generation(); got != sourceGeneration {
		t.Fatalf("Generation() after restore = %d, want %d", got, sourceGeneration)
	}
	if view, ok := fresh.Code("c1-code-1"); !ok || view.State != impl.CodeRedeemed || view.Redemptions != 1 || view.ScopeCount != 2 {
		t.Fatalf("Code(c1-code-1) after restore = %+v/%v, want one redemption", view, ok)
	}
	if view, ok := fresh.Code("c1-code-2"); !ok || view.State != impl.CodePending || view.Redemptions != 0 {
		t.Fatalf("Code(c1-code-2) after restore = %+v/%v, want it pending", view, ok)
	}
	if view, ok := fresh.Code("c2-code-3"); !ok || view.State != impl.CodeDenied {
		t.Fatalf("Code(c2-code-3) after restore = %+v/%v, want it denied", view, ok)
	}
	if got := fresh.CodesOfClient("c1", 10); len(got) != 2 {
		t.Fatalf("CodesOfClient(c1) after restore = %+v, want two codes", got)
	}
	if got := fresh.CodesOfSubject("alice", 10); len(got) != 2 {
		t.Fatalf("CodesOfSubject(alice) after restore = %+v, want two codes", got)
	}
	if got := fresh.Pending(10); len(got) != 1 || got[0].Code != "c1-code-2" {
		t.Fatalf("Pending(10) after restore = %+v, want c1-code-2 only", got)
	}
	if got := fresh.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() after restore = %d, want 1", got)
	}
	if got := fresh.ClientCount(); got != 2 {
		t.Fatalf("ClientCount() after restore = %d, want 2", got)
	}
	if client, ok := fresh.Client("c2"); !ok || client.Codes != 1 || client.Pending != 0 {
		t.Fatalf("Client(c2) after restore = %+v/%v, want one denied code", client, ok)
	}
	if got := fresh.Summary(); got != sourceSummary {
		t.Fatalf("Summary() after restore = %+v, want %+v", got, sourceSummary)
	}
	if got := fresh.Stats(); got != sourceStats {
		t.Fatalf("Stats() after restore = %+v, want %+v", got, sourceStats)
	}
	if _, err := redeemCode(fresh, "c1-code-2", "c1", "verifier-c1-code-2"); err != nil {
		t.Fatalf("Redeem(c1-code-2) after restore: %v", err)
	}
	issueCode(t, fresh, "c2-code-4", "c2", "bob", 150)
	if got := fresh.CodeCount(); got != 4 {
		t.Fatalf("CodeCount() after continuing = %d, want 4", got)
	}
	if got := fresh.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() after continuing = %d, want 1", got)
	}
	if got := fresh.Pending(10); len(got) != 1 || got[0].Code != "c2-code-4" {
		t.Fatalf("Pending(10) after continuing = %+v, want c2-code-4", got)
	}
	beforeSummary := fresh.Summary()
	beforeStats := fresh.Stats()
	beforeGeneration := fresh.Generation()
	payloads := [][]byte{nil, []byte("not-a-redemption-snapshot"), data[:len(data)/2]}
	for i, payload := range payloads {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadSnapshot", i, len(payload), err)
		}
		if got := fresh.Summary(); got != beforeSummary {
			t.Fatalf("Summary() after rejected payload %d = %+v, want %+v", i, got, beforeSummary)
		}
		if got := fresh.Stats(); got != beforeStats {
			t.Fatalf("Stats() after rejected payload %d = %+v, want %+v", i, got, beforeStats)
		}
		if got := fresh.Generation(); got != beforeGeneration {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, beforeGeneration)
		}
		if view, ok := fresh.Code("c2-code-4"); !ok || view.State != impl.CodePending {
			t.Fatalf("Code(c2-code-4) after rejected payload %d = %+v/%v, want it pending", i, view, ok)
		}
	}
}

func TestParallelRedemptionsOnDistinctCodes(t *testing.T) {
	ledger := newLedger(t)
	registerClient(t, ledger, "c1")
	for i := 0; i < 6; i++ {
		issueCode(t, ledger, "code-"+strconv.Itoa(i), "c1", "subject-"+strconv.Itoa(i), 100)
	}
	if err := ledger.AdvanceTo(120); err != nil {
		t.Fatalf("AdvanceTo(120): %v", err)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	tokens := make(chan string, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			code := "code-" + strconv.Itoa(index)
			redemption, err := redeemCode(ledger, code, "c1", "verifier-"+code)
			if err != nil {
				failures <- err
				return
			}
			tokens <- redemption.Token
		}(i)
	}
	wg.Wait()
	close(failures)
	close(tokens)
	for err := range failures {
		t.Fatalf("parallel Redeem: %v", err)
	}
	seen := make(map[string]bool)
	for token := range tokens {
		if token == "" {
			t.Fatal("parallel Redeem returned an empty token")
		}
		if seen[token] {
			t.Fatalf("parallel Redeem returned a duplicate token %q", token)
		}
		seen[token] = true
	}
	if len(seen) != 6 {
		t.Fatalf("parallel Redeem returned %d tokens, want 6", len(seen))
	}
	for i := 0; i < 6; i++ {
		code := "code-" + strconv.Itoa(i)
		view, ok := ledger.Code(code)
		if !ok || view.State != impl.CodeRedeemed || view.Redemptions != 1 {
			t.Fatalf("Code(%s) = %+v/%v, want exactly one redemption", code, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Redeemed != 6 || stats.Tokens != 6 || stats.Pending != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six redemptions and six tokens", stats)
	}
	if got := ledger.CodeCount(); got != 6 {
		t.Fatalf("CodeCount() = %d, want 6", got)
	}
}
