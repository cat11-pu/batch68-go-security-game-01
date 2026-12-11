package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-serviceaccount-token-projection"
)

func testProjectionLimits() impl.ProjectionLimits {
	return impl.ProjectionLimits{
		MaxAccounts:           8,
		MaxAudiences:          6,
		MaxBindingsPerAccount: 3,
		MaxTokensPerBinding:   2,
		MaxTTL:                90,
	}
}

func admitTestAccount(t *testing.T, b *impl.TokenProjectionBroker, name string) impl.AccountView {
	t.Helper()
	view, err := b.AdmitAccount(name, "ns-"+name)
	if err != nil {
		t.Fatalf("AdmitAccount(%q) failed: %v", name, err)
	}
	return view
}

func grantTestAudience(t *testing.T, b *impl.TokenProjectionBroker, audience string, ttl int) impl.AudienceGrantView {
	t.Helper()
	view, err := b.GrantAudience(audience, ttl)
	if err != nil {
		t.Fatalf("GrantAudience(%q) failed: %v", audience, err)
	}
	return view
}

func projectTestBinding(t *testing.T, b *impl.TokenProjectionBroker, account, node string) impl.BindingView {
	t.Helper()
	view, err := b.ProjectBinding(account, node)
	if err != nil {
		t.Fatalf("ProjectBinding(%q, %q) failed: %v", account, node, err)
	}
	return view
}

func mintTestToken(t *testing.T, b *impl.TokenProjectionBroker, bindingID, audience string) impl.TokenView {
	t.Helper()
	view, err := b.MintToken(bindingID, audience)
	if err != nil {
		t.Fatalf("MintToken(%q, %q) failed: %v", bindingID, audience, err)
	}
	return view
}

func TestApplyLimitsReplacesProjectionBounds(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	if got := b.Limits(); got != testProjectionLimits() {
		t.Fatalf("Limits() = %+v, want the constructor bounds", got)
	}
	next := impl.ProjectionLimits{
		MaxAccounts:           16,
		MaxAudiences:          12,
		MaxBindingsPerAccount: 5,
		MaxTokensPerBinding:   4,
		MaxTTL:                180,
	}
	if err := b.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := b.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	cases := []impl.ProjectionLimits{
		{MaxAccounts: 0, MaxAudiences: 6, MaxBindingsPerAccount: 3, MaxTokensPerBinding: 2, MaxTTL: 90},
		{MaxAccounts: 8, MaxAudiences: 0, MaxBindingsPerAccount: 3, MaxTokensPerBinding: 2, MaxTTL: 90},
		{MaxAccounts: 8, MaxAudiences: 6, MaxBindingsPerAccount: 0, MaxTokensPerBinding: 2, MaxTTL: 90},
		{MaxAccounts: 8, MaxAudiences: 6, MaxBindingsPerAccount: 3, MaxTokensPerBinding: 0, MaxTTL: 90},
		{MaxAccounts: 8, MaxAudiences: 6, MaxBindingsPerAccount: 3, MaxTokensPerBinding: 2, MaxTTL: 0},
	}
	for n, limits := range cases {
		if err := b.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", n, limits, err)
		}
	}
	if got := b.Limits(); got != testProjectionLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestAdmitAccountRecordsNamespace(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	view := admitTestAccount(t, b, "sa-payments")
	if view.Name != "sa-payments" || view.Namespace != "ns-sa-payments" || view.State != impl.AccountAdmitted {
		t.Fatalf("account view = %+v, want an admitted account in its namespace", view)
	}
	if view.Bindings != 0 || view.Tokens != 0 {
		t.Fatalf("account view = %+v, want zero bindings and tokens", view)
	}
	if stored, ok := b.Account("sa-payments"); !ok || stored.Namespace != "ns-sa-payments" {
		t.Fatalf("Account = %+v/%v, want the admitted account", stored, ok)
	}
	if accounts := b.Accounts(); len(accounts) != 1 || accounts[0].Name != "sa-payments" {
		t.Fatalf("Accounts = %+v, want the admitted account", accounts)
	}
	if count := b.AccountCount(); count != 1 {
		t.Fatalf("AccountCount = %d, want 1", count)
	}
}

func TestAdmitAccountRejectsEmptyAndDuplicate(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	if _, err := b.AdmitAccount("", "ns"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty account error = %v, want ErrInvalidArgument", err)
	}
	if _, err := b.AdmitAccount("sa-payments", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty namespace error = %v, want ErrInvalidArgument", err)
	}
	admitTestAccount(t, b, "sa-payments")
	if _, err := b.AdmitAccount("sa-payments", "ns-other"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if count := b.AccountCount(); count != 1 {
		t.Fatalf("AccountCount = %d, want 1", count)
	}
}

func TestGrantAudienceRecordsMaximumTTL(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	view := grantTestAudience(t, b, "payments-api", 60)
	if view.Audience != "payments-api" || view.MaxTTL != 60 || view.Tokens != 0 || view.State != impl.AudienceGranted {
		t.Fatalf("audience view = %+v, want a granted audience with max ttl 60", view)
	}
	if stored, ok := b.AudienceGrant("payments-api"); !ok || stored.MaxTTL != 60 {
		t.Fatalf("AudienceGrant = %+v/%v, want the granted audience", stored, ok)
	}
	if grants := b.AudienceGrants(); len(grants) != 1 || grants[0].Audience != "payments-api" {
		t.Fatalf("AudienceGrants = %+v, want the granted audience", grants)
	}
	if _, err := b.GrantAudience("payments-api", 60); !errors.Is(err, impl.ErrAudienceExists) {
		t.Fatalf("duplicate audience error = %v, want ErrAudienceExists", err)
	}
}

func TestProjectBindingStartsAtEpochOne(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	admitTestAccount(t, b, "sa-payments")
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	if binding.BindingID == "" || binding.Account != "sa-payments" || binding.Node != "node-a" {
		t.Fatalf("binding = %+v, want the projected account and node", binding)
	}
	if binding.Epoch != 1 || binding.Tokens != 0 || binding.State != impl.BindingProjected {
		t.Fatalf("binding = %+v, want epoch one and no tokens", binding)
	}
	if stored, ok := b.Binding(binding.BindingID); !ok || stored.Node != "node-a" {
		t.Fatalf("Binding = %+v/%v, want the projected binding", stored, ok)
	}
	if bindings := b.Bindings("sa-payments"); len(bindings) != 1 || bindings[0].BindingID != binding.BindingID {
		t.Fatalf("Bindings = %+v, want the projected binding", bindings)
	}
	if count := b.BindingCount(); count != 1 {
		t.Fatalf("BindingCount = %d, want 1", count)
	}
}

func TestMintTokenCarriesEpochAndTTL(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	admitTestAccount(t, b, "sa-payments")
	grantTestAudience(t, b, "payments-api", 60)
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	token := mintTestToken(t, b, binding.BindingID, "payments-api")
	if token.TokenID == "" || token.Account != "sa-payments" || token.Audience != "payments-api" {
		t.Fatalf("token = %+v, want a token for the account and audience", token)
	}
	if token.BindingID != binding.BindingID || token.Epoch != 1 || token.State != impl.TokenMinted || token.RemainingTTL != 60 {
		t.Fatalf("token = %+v, want epoch one and ttl 60", token)
	}
	if stored, ok := b.TokenOf(token.TokenID); !ok || stored.Audience != "payments-api" {
		t.Fatalf("TokenOf = %+v/%v, want the minted token", stored, ok)
	}
	if tokens := b.TokensOf(binding.BindingID); len(tokens) != 1 || tokens[0].TokenID != token.TokenID {
		t.Fatalf("TokensOf = %+v, want the minted token", tokens)
	}
	if count := b.TokenCount(); count != 1 {
		t.Fatalf("TokenCount = %d, want 1", count)
	}
}

func TestRedeemTokenReturnsClaim(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	admitTestAccount(t, b, "sa-payments")
	grantTestAudience(t, b, "payments-api", 60)
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	token := mintTestToken(t, b, binding.BindingID, "payments-api")
	claim, err := b.RedeemToken(token.TokenID, "payments-api")
	if err != nil {
		t.Fatalf("RedeemToken failed: %v", err)
	}
	if !claim.Valid || claim.Account != "sa-payments" || claim.Namespace != "ns-sa-payments" {
		t.Fatalf("claim = %+v, want the admitted account identity", claim)
	}
	if claim.BindingID != binding.BindingID || claim.Epoch != 1 || claim.Audience != "payments-api" {
		t.Fatalf("claim = %+v, want the binding epoch and audience", claim)
	}
}

func TestRebindNodeMakesOlderEpochTokensStale(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	admitTestAccount(t, b, "sa-payments")
	grantTestAudience(t, b, "payments-api", 60)
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	token := mintTestToken(t, b, binding.BindingID, "payments-api")
	rotated, err := b.RebindNode(binding.BindingID)
	if err != nil {
		t.Fatalf("RebindNode failed: %v", err)
	}
	if rotated.Epoch != 2 || rotated.State != impl.BindingRotated {
		t.Fatalf("binding after rebind = %+v, want epoch two and rotated state", rotated)
	}
	if _, err := b.RedeemToken(token.TokenID, "payments-api"); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("old epoch token error = %v, want ErrEpochMismatch", err)
	}
	if stored, ok := b.TokenOf(token.TokenID); !ok || stored.State != impl.TokenStale {
		t.Fatalf("token = %+v/%v, want the stale token", stored, ok)
	}
	fresh := mintTestToken(t, b, binding.BindingID, "payments-api")
	if fresh.Epoch != 2 {
		t.Fatalf("fresh token epoch = %d, want 2", fresh.Epoch)
	}
}

func TestWithdrawnAudienceStopsMintingAndRedemption(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	admitTestAccount(t, b, "sa-payments")
	grantTestAudience(t, b, "payments-api", 60)
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	token := mintTestToken(t, b, binding.BindingID, "payments-api")
	view, err := b.WithdrawAudience("payments-api")
	if err != nil {
		t.Fatalf("WithdrawAudience failed: %v", err)
	}
	if view.State != impl.AudienceWithdrawn {
		t.Fatalf("audience view = %+v, want withdrawn state", view)
	}
	if _, err := b.RedeemToken(token.TokenID, "payments-api"); !errors.Is(err, impl.ErrAudienceWithdrawn) {
		t.Fatalf("withdrawn audience redemption error = %v, want ErrAudienceWithdrawn", err)
	}
	if _, err := b.MintToken(binding.BindingID, "payments-api"); !errors.Is(err, impl.ErrAudienceWithdrawn) {
		t.Fatalf("withdrawn audience mint error = %v, want ErrAudienceWithdrawn", err)
	}
}

func TestClosedAccountBlocksProjectionAndTokens(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	admitTestAccount(t, b, "sa-payments")
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	closed, err := b.CloseAccount("sa-payments")
	if err != nil {
		t.Fatalf("CloseAccount failed: %v", err)
	}
	if closed.State != impl.AccountClosed {
		t.Fatalf("account view = %+v, want closed state", closed)
	}
	if _, err := b.ProjectBinding("sa-payments", "node-b"); !errors.Is(err, impl.ErrAccountClosed) {
		t.Fatalf("closed account projection error = %v, want ErrAccountClosed", err)
	}
	if _, err := b.MintToken(binding.BindingID, "payments-api"); !errors.Is(err, impl.ErrAccountClosed) {
		t.Fatalf("closed account mint error = %v, want ErrAccountClosed", err)
	}
	if _, ok := b.Binding(binding.BindingID); ok {
		t.Fatalf("Binding still visible after account close")
	}
}

func TestAccountAndBindingCapsEnforced(t *testing.T) {
	limits := testProjectionLimits()
	limits.MaxAccounts = 2
	limits.MaxBindingsPerAccount = 1
	b := impl.NewTokenProjectionBroker(limits)
	admitTestAccount(t, b, "sa-one")
	admitTestAccount(t, b, "sa-two")
	if _, err := b.AdmitAccount("sa-three", "ns-three"); !errors.Is(err, impl.ErrAccountCap) {
		t.Fatalf("over account cap error = %v, want ErrAccountCap", err)
	}
	projectTestBinding(t, b, "sa-one", "node-a")
	if _, err := b.ProjectBinding("sa-one", "node-b"); !errors.Is(err, impl.ErrBindingCap) {
		t.Fatalf("over binding cap error = %v, want ErrBindingCap", err)
	}
	if _, err := b.ProjectBinding("sa-two", "node-a"); err != nil {
		t.Fatalf("binding for another account failed: %v", err)
	}
}

func TestTokenCapPerBindingEnforced(t *testing.T) {
	limits := testProjectionLimits()
	limits.MaxTokensPerBinding = 1
	b := impl.NewTokenProjectionBroker(limits)
	admitTestAccount(t, b, "sa-payments")
	grantTestAudience(t, b, "payments-api", 60)
	grantTestAudience(t, b, "ledger-api", 60)
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	mintTestToken(t, b, binding.BindingID, "payments-api")
	if _, err := b.MintToken(binding.BindingID, "ledger-api"); !errors.Is(err, impl.ErrTokenCap) {
		t.Fatalf("over token cap error = %v, want ErrTokenCap", err)
	}
	if count := b.TokenCount(); count != 1 {
		t.Fatalf("TokenCount = %d, want 1", count)
	}
}

func TestFreezeStateThawStateRoundTrip(t *testing.T) {
	b := impl.NewTokenProjectionBroker(testProjectionLimits())
	admitTestAccount(t, b, "sa-payments")
	grantTestAudience(t, b, "payments-api", 60)
	binding := projectTestBinding(t, b, "sa-payments", "node-a")
	token := mintTestToken(t, b, binding.BindingID, "payments-api")
	if _, err := b.RebindNode(binding.BindingID); err != nil {
		t.Fatalf("RebindNode failed: %v", err)
	}
	data, err := b.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	thawed := impl.NewTokenProjectionBroker(testProjectionLimits())
	if err := thawed.ThawState(data); err != nil {
		t.Fatalf("ThawState failed: %v", err)
	}
	if stored, ok := thawed.Binding(binding.BindingID); !ok || stored.Epoch != 2 || stored.State != impl.BindingRotated {
		t.Fatalf("thawed binding = %+v/%v, want the rotated epoch", stored, ok)
	}
	if stored, ok := thawed.TokenOf(token.TokenID); !ok || stored.State != impl.TokenStale {
		t.Fatalf("thawed token = %+v/%v, want the stale token", stored, ok)
	}
	if err := thawed.ThawState([]byte("{broken")); !errors.Is(err, impl.ErrBadProjection) {
		t.Fatalf("garbage thaw error = %v, want ErrBadProjection", err)
	}
	if count := thawed.BindingCount(); count != 1 {
		t.Fatalf("BindingCount after rejected thaw = %d, want 1", count)
	}
}

func TestConcurrentDistinctBindingsMintTokens(t *testing.T) {
	limits := testProjectionLimits()
	limits.MaxAccounts = 16
	limits.MaxBindingsPerAccount = 2
	limits.MaxTokensPerBinding = 4
	b := impl.NewTokenProjectionBroker(limits)
	grantTestAudience(t, b, "payments-api", 60)
	const workers = 8
	bindingIDs := make([]string, workers)
	for n := 0; n < workers; n++ {
		account := fmt.Sprintf("sa-%02d", n)
		admitTestAccount(t, b, account)
		bindingIDs[n] = projectTestBinding(t, b, account, "node-a").BindingID
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = b.MintToken(bindingIDs[n], "payments-api")
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("mint %d failed: %v", n, err)
		}
	}
	if count := b.TokenCount(); count != workers {
		t.Fatalf("TokenCount = %d, want %d", count, workers)
	}
}
