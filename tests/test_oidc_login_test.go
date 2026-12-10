package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-oidc-third-party-login"
)

const (
	issuerOne = "https://idp1.example.com"
	issuerTwo = "https://idp2.example.com"
)

func testBrokerConfig() impl.Config {
	return impl.Config{
		MaxIDPs:          4,
		MaxClients:       6,
		MaxAttempts:      8,
		MaxIssuerHistory: 3,
		MaxScan:          32,
	}
}

func newBroker(t *testing.T) *impl.ThirdPartyLoginBroker {
	t.Helper()
	return impl.NewThirdPartyLoginBroker(testBrokerConfig())
}

func mustRegisterIDP(t *testing.T, broker *impl.ThirdPartyLoginBroker, idpid, issuer string) impl.IDPView {
	t.Helper()
	view, err := broker.RegisterIDP(idpid, issuer)
	if err != nil {
		t.Fatalf("RegisterIDP(%s, %s): %v", idpid, issuer, err)
	}
	return view
}

func mustRegisterClient(t *testing.T, broker *impl.ThirdPartyLoginBroker, clientID, idpid string) impl.ClientView {
	t.Helper()
	view, err := broker.RegisterClient(clientID, idpid)
	if err != nil {
		t.Fatalf("RegisterClient(%s, %s): %v", clientID, idpid, err)
	}
	return view
}

func mustStart(t *testing.T, broker *impl.ThirdPartyLoginBroker, clientID, idpid, issuer string) impl.LoginStart {
	t.Helper()
	start, err := broker.StartLogin(clientID, idpid, issuer)
	if err != nil {
		t.Fatalf("StartLogin(%s, %s, %s): %v", clientID, idpid, issuer, err)
	}
	return start
}

func mustComplete(t *testing.T, broker *impl.ThirdPartyLoginBroker, start impl.LoginStart, subject string) impl.LoginReceipt {
	t.Helper()
	receipt, err := broker.CompleteLogin(start.AttemptID, start.State, start.Issuer, subject)
	if err != nil {
		t.Fatalf("CompleteLogin(%s): %v", start.AttemptID, err)
	}
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewBrokerReportsEmptyState(t *testing.T) {
	broker := impl.NewThirdPartyLoginBroker(testBrokerConfig())
	if got := broker.Config(); got != testBrokerConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBrokerConfig())
	}
	if got := broker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := broker.IDPCount(); got != 0 {
		t.Fatalf("IDPCount() = %d, want 0", got)
	}
	if got := broker.IDPs(); len(got) != 0 {
		t.Fatalf("IDPs() = %v, want none", got)
	}
	if view, ok := broker.IDP("idp1"); ok || view.IDPID != "" {
		t.Fatalf("IDP(idp1) = %+v/%v, want no provider", view, ok)
	}
	if got := broker.IssuerHistory("idp1"); len(got) != 0 {
		t.Fatalf("IssuerHistory(idp1) = %v, want none", got)
	}
	if got := broker.ClientCount(); got != 0 {
		t.Fatalf("ClientCount() = %d, want 0", got)
	}
	if got := broker.Clients("idp1"); len(got) != 0 {
		t.Fatalf("Clients(idp1) = %v, want none", got)
	}
	if view, ok := broker.Client("c1"); ok || view.ClientID != "" {
		t.Fatalf("Client(c1) = %+v/%v, want no client", view, ok)
	}
	if got := broker.Attempts(); len(got) != 0 {
		t.Fatalf("Attempts() = %v, want none", got)
	}
	if got := broker.PendingAttempts(); got != 0 {
		t.Fatalf("PendingAttempts() = %d, want 0", got)
	}
	if view, ok := broker.Attempt("a1"); ok || view.AttemptID != "" {
		t.Fatalf("Attempt(a1) = %+v/%v, want no attempt", view, ok)
	}
	if got := broker.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := broker.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := broker.LastStart(); got != (impl.LoginStart{}) {
		t.Fatalf("LastStart() = %+v, want zero", got)
	}
	if got := broker.LastComplete(); got != (impl.LoginReceipt{}) {
		t.Fatalf("LastComplete() = %+v, want zero", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate() on an empty broker: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterIDP(t, broker, "idp2", issuerTwo)
	mustRegisterClient(t, broker, "c1", "idp1")
	mustRegisterClient(t, broker, "c2", "idp2")
	original := broker.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxIDPs: -1, MaxClients: 6, MaxAttempts: 8, MaxIssuerHistory: 3, MaxScan: 32},
		{MaxIDPs: 4, MaxClients: 6, MaxAttempts: 0, MaxIssuerHistory: 3, MaxScan: 32},
		{MaxIDPs: 4, MaxClients: 6, MaxAttempts: 8, MaxIssuerHistory: 0, MaxScan: 32},
		{MaxIDPs: 4, MaxClients: 6, MaxAttempts: 8, MaxIssuerHistory: 3, MaxScan: 0},
		{MaxIDPs: 1, MaxClients: 6, MaxAttempts: 8, MaxIssuerHistory: 3, MaxScan: 32},
		{MaxIDPs: 4, MaxClients: 1, MaxAttempts: 8, MaxIssuerHistory: 3, MaxScan: 32},
	} {
		if err := broker.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := broker.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	wider := impl.Config{
		MaxIDPs:          6,
		MaxClients:       10,
		MaxAttempts:      12,
		MaxIssuerHistory: 5,
		MaxScan:          48,
	}
	if err := broker.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := broker.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustRegisterClient(t, broker, "c3", "idp1")
	if got := broker.ClientCount(); got != 3 {
		t.Fatalf("ClientCount() = %d, want 3", got)
	}
	stats := broker.Stats()
	if stats.IDPsRegistered != 2 || stats.ClientsRegistered != 3 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two providers, three clients and seven rejections", stats)
	}
	if got := broker.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterIDPsClientsAndDiscovery(t *testing.T) {
	broker := newBroker(t)
	first := mustRegisterIDP(t, broker, "idp1", issuerOne)
	if first != (impl.IDPView{
		IDPID: "idp1", Issuer: issuerOne, Enabled: true, Clients: 0, IssuerHistory: 1, Generation: 1, Revision: 1,
	}) {
		t.Fatalf("RegisterIDP(idp1) = %+v, want the first issuer at revision 1", first)
	}
	mustRegisterIDP(t, broker, "idp2", issuerTwo)
	wantStrings(t, "IDPs()", broker.IDPs(), []string{"idp1", "idp2"})
	if got := broker.IDPCount(); got != 2 {
		t.Fatalf("IDPCount() = %d, want 2", got)
	}
	if view, ok := broker.IDP("idp1"); !ok || view.Issuer != issuerOne || !view.Enabled {
		t.Fatalf("IDP(idp1) = %+v/%v, want the enabled provider", view, ok)
	}
	wantStrings(t, "IssuerHistory(idp1)", broker.IssuerHistory("idp1"), []string{issuerOne})
	if view, err := broker.Discover("idp1"); err != nil || view != (impl.DiscoveryView{
		IDPID: "idp1", Issuer: issuerOne, Generation: 1, Cached: true, Revision: 1,
	}) {
		t.Fatalf("Discover(idp1) = %+v/%v, want the current metadata", view, err)
	}
	client := mustRegisterClient(t, broker, "c1", "idp1")
	if client != (impl.ClientView{ClientID: "c1", IDPID: "idp1", Issuer: issuerOne, Revision: 3}) {
		t.Fatalf("RegisterClient(c1) = %+v, want the issuer snapshot at revision 3", client)
	}
	wantStrings(t, "Clients(idp1)", broker.Clients("idp1"), []string{"c1"})
	if view, ok := broker.IDP("idp1"); !ok || view.Clients != 1 {
		t.Fatalf("IDP(idp1) = %+v/%v, want one client", view, ok)
	}
	if got := broker.ClientCount(); got != 1 {
		t.Fatalf("ClientCount() = %d, want 1", got)
	}
	stats := broker.Stats()
	if stats.IDPsRegistered != 2 || stats.ClientsRegistered != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two providers and one client", stats)
	}
	if got := broker.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStartLoginBindsIssuerGeneration(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterClient(t, broker, "c1", "idp1")
	start := mustStart(t, broker, "c1", "idp1", issuerOne)
	if start.AttemptID == "" || start.State == "" || start.ClientID != "c1" || start.IDPID != "idp1" {
		t.Fatalf("StartLogin = %+v, want a bound attempt", start)
	}
	if start.Issuer != issuerOne || start.Generation != 1 || start.Revision != 3 {
		t.Fatalf("StartLogin = %+v, want the first issuer generation at revision 3", start)
	}
	if got := broker.LastStart(); got != start {
		t.Fatalf("LastStart() = %+v, want %+v", got, start)
	}
	if view, ok := broker.Attempt(start.AttemptID); !ok || view != (impl.AttemptView{
		AttemptID: start.AttemptID, ClientID: "c1", IDPID: "idp1", Issuer: issuerOne,
		State: "pending", Generation: 1, Used: false, Revision: 3,
	}) {
		t.Fatalf("Attempt = %+v/%v, want the pending attempt", view, ok)
	}
	if got := broker.PendingAttempts(); got != 1 {
		t.Fatalf("PendingAttempts() = %d, want 1", got)
	}
	wantStrings(t, "Attempts()", broker.Attempts(), []string{start.AttemptID})
	stats := broker.Stats()
	if stats.Starts != 1 || stats.Attempts != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one pending attempt", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompleteLoginFinishesAttempt(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterClient(t, broker, "c1", "idp1")
	start := mustStart(t, broker, "c1", "idp1", issuerOne)
	receipt := mustComplete(t, broker, start, "alice")
	if receipt != (impl.LoginReceipt{
		AttemptID: start.AttemptID, ClientID: "c1", IDPID: "idp1", Issuer: issuerOne,
		Subject: "alice", Generation: 1, Revision: 4,
	}) {
		t.Fatalf("CompleteLogin = %+v, want the first issuer generation at revision 4", receipt)
	}
	if got := broker.LastComplete(); got != receipt {
		t.Fatalf("LastComplete() = %+v, want %+v", got, receipt)
	}
	if view, ok := broker.Attempt(start.AttemptID); !ok || view.State != "completed" || !view.Used {
		t.Fatalf("Attempt = %+v/%v, want the completed attempt", view, ok)
	}
	if got := broker.PendingAttempts(); got != 0 {
		t.Fatalf("PendingAttempts() = %d, want 0", got)
	}
	if _, err := broker.CompleteLogin(start.AttemptID, start.State, issuerOne, "alice"); !errors.Is(err, impl.ErrAttemptUsed) {
		t.Fatalf("repeated CompleteLogin = %v, want ErrAttemptUsed", err)
	}
	stats := broker.Stats()
	if stats.Starts != 1 || stats.Completes != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one completed login", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateIssuerAdvancesGeneration(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterClient(t, broker, "c1", "idp1")
	rotated, err := broker.RotateIDPIssuer("idp1", issuerTwo)
	if err != nil {
		t.Fatalf("RotateIDPIssuer: %v", err)
	}
	if rotated.Issuer != issuerTwo || rotated.Generation != 2 || rotated.IssuerHistory != 2 || rotated.Revision != 3 {
		t.Fatalf("RotateIDPIssuer = %+v, want the second issuer generation at revision 3", rotated)
	}
	wantStrings(t, "IssuerHistory(idp1)", broker.IssuerHistory("idp1"), []string{issuerOne, issuerTwo})
	if _, err := broker.StartLogin("c1", "idp1", issuerOne); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("StartLogin with the retired issuer = %v, want ErrIssuerMismatch", err)
	}
	start := mustStart(t, broker, "c1", "idp1", issuerTwo)
	if start.Generation != 2 || start.Revision != 4 {
		t.Fatalf("StartLogin = %+v, want the second issuer generation at revision 4", start)
	}
	stats := broker.Stats()
	if stats.IssuerRotations != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one rejection", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDisableAndEnableIDP(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterClient(t, broker, "c1", "idp1")
	if err := broker.DisableIDP("idp1"); err != nil {
		t.Fatalf("DisableIDP: %v", err)
	}
	if view, ok := broker.IDP("idp1"); !ok || view.Enabled || view.Revision != 3 {
		t.Fatalf("IDP(idp1) = %+v/%v, want the disabled provider at revision 3", view, ok)
	}
	if _, err := broker.Discover("idp1"); !errors.Is(err, impl.ErrIDPDisabled) {
		t.Fatalf("Discover of a disabled provider = %v, want ErrIDPDisabled", err)
	}
	if _, err := broker.StartLogin("c1", "idp1", issuerOne); !errors.Is(err, impl.ErrIDPDisabled) {
		t.Fatalf("StartLogin on a disabled provider = %v, want ErrIDPDisabled", err)
	}
	if _, err := broker.RegisterClient("c2", "idp1"); !errors.Is(err, impl.ErrIDPDisabled) {
		t.Fatalf("RegisterClient on a disabled provider = %v, want ErrIDPDisabled", err)
	}
	if err := broker.EnableIDP("idp1"); err != nil {
		t.Fatalf("EnableIDP: %v", err)
	}
	start := mustStart(t, broker, "c1", "idp1", issuerOne)
	if start.Generation != 1 {
		t.Fatalf("StartLogin after enabling = %+v, want the first generation", start)
	}
	stats := broker.Stats()
	if stats.IDPsDisabled != 1 || stats.IDPsEnabled != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one disable, one enable and three rejections", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepStaleDropsOldAttempts(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	clients := []string{"c0", "c1", "c2", "c3"}
	for _, client := range clients {
		mustRegisterClient(t, broker, client, "idp1")
	}
	starts := make([]impl.LoginStart, 0, len(clients))
	for _, client := range clients {
		starts = append(starts, mustStart(t, broker, client, "idp1", issuerOne))
	}
	report, err := broker.SweepStale(2)
	if err != nil {
		t.Fatalf("SweepStale(2): %v", err)
	}
	checkScan(t, report.Scanned, testBrokerConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Swept: 2, Remaining: 2, Revision: 10}) {
		t.Fatalf("SweepStale(2) = %+v, want two swept attempts at revision 10", report)
	}
	if view, ok := broker.Attempt(starts[0].AttemptID); ok || view.AttemptID != "" {
		t.Fatalf("Attempt(swept) = %+v/%v, want it gone", view, ok)
	}
	if got := broker.PendingAttempts(); got != 2 {
		t.Fatalf("PendingAttempts() = %d, want 2", got)
	}
	if _, err := broker.CompleteLogin(starts[0].AttemptID, starts[0].State, issuerOne, "alice"); !errors.Is(err, impl.ErrUnknownAttempt) {
		t.Fatalf("CompleteLogin on a swept attempt = %v, want ErrUnknownAttempt", err)
	}
	stats := broker.Stats()
	if stats.Sweeps != 1 || stats.Starts != 4 || stats.Attempts != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one sweep over four starts", stats)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadRegistrationAndStart(t *testing.T) {
	broker := newBroker(t)
	if _, err := broker.RegisterIDP("", issuerOne); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterIDP with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := broker.RegisterIDP("idp1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterIDP with an empty issuer = %v, want ErrArgument", err)
	}
	if _, err := broker.RegisterIDP("idp1", "http://insecure.example.com"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterIDP with a non-secure issuer = %v, want ErrArgument", err)
	}
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	if _, err := broker.RegisterIDP("idp1", "https://other.example.com"); !errors.Is(err, impl.ErrDuplicateIDP) {
		t.Fatalf("repeated RegisterIDP = %v, want ErrDuplicateIDP", err)
	}
	if _, err := broker.RegisterIDP("idp2", issuerOne); !errors.Is(err, impl.ErrDuplicateIssuer) {
		t.Fatalf("RegisterIDP with a used issuer = %v, want ErrDuplicateIssuer", err)
	}
	if _, err := broker.RegisterClient("c1", "ghost"); !errors.Is(err, impl.ErrUnknownIDP) {
		t.Fatalf("RegisterClient for an unknown provider = %v, want ErrUnknownIDP", err)
	}
	mustRegisterIDP(t, broker, "idp2", issuerTwo)
	mustRegisterClient(t, broker, "c2", "idp2")
	if _, err := broker.StartLogin("c2", "idp1", issuerOne); !errors.Is(err, impl.ErrClientIDPMismatch) {
		t.Fatalf("StartLogin across providers = %v, want ErrClientIDPMismatch", err)
	}
	if _, err := broker.StartLogin("c2", "idp2", issuerOne); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("StartLogin with the wrong issuer = %v, want ErrIssuerMismatch", err)
	}
	if _, err := broker.StartLogin("ghost", "idp1", issuerOne); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("StartLogin for an unknown client = %v, want ErrUnknownClient", err)
	}
	if got := broker.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := broker.ClientCount(); got != 1 {
		t.Fatalf("ClientCount() = %d, want the accepted client unchanged", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadAttemptState(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterClient(t, broker, "c1", "idp1")
	start := mustStart(t, broker, "c1", "idp1", issuerOne)
	if _, err := broker.CompleteLogin(start.AttemptID, "wrong-state", issuerOne, "alice"); !errors.Is(err, impl.ErrStateMismatch) {
		t.Fatalf("CompleteLogin with a wrong state = %v, want ErrStateMismatch", err)
	}
	if _, err := broker.CompleteLogin("ghost", start.State, issuerOne, "alice"); !errors.Is(err, impl.ErrUnknownAttempt) {
		t.Fatalf("CompleteLogin on an unknown attempt = %v, want ErrUnknownAttempt", err)
	}
	mustComplete(t, broker, start, "alice")
	if err := broker.AbortLogin(start.AttemptID); !errors.Is(err, impl.ErrAttemptUsed) {
		t.Fatalf("AbortLogin after completion = %v, want ErrAttemptUsed", err)
	}
	second := mustStart(t, broker, "c1", "idp1", issuerOne)
	if err := broker.AbortLogin(second.AttemptID); err != nil {
		t.Fatalf("AbortLogin: %v", err)
	}
	if _, err := broker.CompleteLogin(second.AttemptID, second.State, issuerOne, "alice"); !errors.Is(err, impl.ErrAttemptUsed) {
		t.Fatalf("CompleteLogin after an abort = %v, want ErrAttemptUsed", err)
	}
	third := mustStart(t, broker, "c1", "idp1", issuerOne)
	if _, err := broker.CompleteLogin(third.AttemptID, third.State, issuerOne, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CompleteLogin with an empty subject = %v, want ErrArgument", err)
	}
	if got := broker.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := broker.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateClientAndDisabledProvider(t *testing.T) {
	broker := newBroker(t)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterClient(t, broker, "c1", "idp1")
	if err := broker.DisableIDP("idp1"); err != nil {
		t.Fatalf("DisableIDP: %v", err)
	}
	if _, err := broker.RegisterClient("c1", "idp1"); !errors.Is(err, impl.ErrDuplicateClient) {
		t.Fatalf("repeated RegisterClient = %v, want ErrDuplicateClient", err)
	}
	if _, err := broker.RegisterClient("c2", "idp1"); !errors.Is(err, impl.ErrIDPDisabled) {
		t.Fatalf("RegisterClient on a disabled provider = %v, want ErrIDPDisabled", err)
	}
	if err := broker.EnableIDP("idp1"); err != nil {
		t.Fatalf("EnableIDP: %v", err)
	}
	if err := broker.EnableIDP("idp1"); !errors.Is(err, impl.ErrIDPEnabled) {
		t.Fatalf("repeated EnableIDP = %v, want ErrIDPEnabled", err)
	}
	if err := broker.DisableIDP("idp1"); err != nil {
		t.Fatalf("DisableIDP: %v", err)
	}
	if err := broker.DisableIDP("idp1"); !errors.Is(err, impl.ErrIDPDisabled) {
		t.Fatalf("repeated DisableIDP = %v, want ErrIDPDisabled", err)
	}
	mustRegisterIDP(t, broker, "idp2", issuerTwo)
	if _, err := broker.RotateIDPIssuer("idp1", issuerOne); !errors.Is(err, impl.ErrDuplicateIssuer) {
		t.Fatalf("RotateIDPIssuer to the current issuer = %v, want ErrDuplicateIssuer", err)
	}
	if _, err := broker.RotateIDPIssuer("ghost", "https://other.example.com"); !errors.Is(err, impl.ErrUnknownIDP) {
		t.Fatalf("RotateIDPIssuer on an unknown provider = %v, want ErrUnknownIDP", err)
	}
	if _, err := broker.Discover("ghost"); !errors.Is(err, impl.ErrUnknownIDP) {
		t.Fatalf("Discover on an unknown provider = %v, want ErrUnknownIDP", err)
	}
	if got := broker.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIDPClientAndAttemptQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxIDPs:          2,
		MaxClients:       3,
		MaxAttempts:      4,
		MaxIssuerHistory: 3,
		MaxScan:          32,
	}
	broker := impl.NewThirdPartyLoginBroker(cfg)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterIDP(t, broker, "idp2", issuerTwo)
	if _, err := broker.RegisterIDP("idp3", "https://idp3.example.com"); !errors.Is(err, impl.ErrIDPLimit) {
		t.Fatalf("RegisterIDP past the capacity = %v, want ErrIDPLimit", err)
	}
	mustRegisterClient(t, broker, "c1", "idp1")
	mustRegisterClient(t, broker, "c2", "idp1")
	mustRegisterClient(t, broker, "c3", "idp2")
	if _, err := broker.RegisterClient("c4", "idp2"); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the capacity = %v, want ErrClientLimit", err)
	}
	mustStart(t, broker, "c1", "idp1", issuerOne)
	mustStart(t, broker, "c2", "idp1", issuerOne)
	mustStart(t, broker, "c3", "idp2", issuerTwo)
	mustStart(t, broker, "c1", "idp1", issuerOne)
	if _, err := broker.StartLogin("c2", "idp1", issuerOne); !errors.Is(err, impl.ErrAttemptLimit) {
		t.Fatalf("StartLogin past the capacity = %v, want ErrAttemptLimit", err)
	}
	tightIDPs := cfg
	tightIDPs.MaxIDPs = 1
	if err := broker.Configure(tightIDPs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the provider count = %v, want ErrConfig", err)
	}
	tightClients := cfg
	tightClients.MaxClients = 2
	if err := broker.Configure(tightClients); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the client count = %v, want ErrConfig", err)
	}
	tightAttempts := cfg
	tightAttempts.MaxAttempts = 3
	if err := broker.Configure(tightAttempts); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the attempt count = %v, want ErrConfig", err)
	}
	wider := cfg
	wider.MaxAttempts = 6
	if err := broker.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustStart(t, broker, "c2", "idp1", issuerOne)
	if got := broker.PendingAttempts(); got != 5 {
		t.Fatalf("PendingAttempts() = %d, want 5", got)
	}
	stats := broker.Stats()
	if stats.Rejected != 6 || stats.Starts != 5 || stats.IDPs != 2 || stats.Clients != 3 || stats.Attempts != 5 {
		t.Fatalf("Stats() = %+v, want five starts and six rejections", stats)
	}
	if got := broker.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssuerHistoryAndSweepBudget(t *testing.T) {
	cfg := impl.Config{
		MaxIDPs:          2,
		MaxClients:       4,
		MaxAttempts:      6,
		MaxIssuerHistory: 2,
		MaxScan:          32,
	}
	broker := impl.NewThirdPartyLoginBroker(cfg)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	for _, issuer := range []string{issuerTwo, "https://idp3.example.com", "https://idp4.example.com"} {
		if _, err := broker.RotateIDPIssuer("idp1", issuer); err != nil {
			t.Fatalf("RotateIDPIssuer(%s): %v", issuer, err)
		}
	}
	wantStrings(t, "IssuerHistory(idp1)", broker.IssuerHistory("idp1"), []string{"https://idp3.example.com", "https://idp4.example.com"})
	if view, ok := broker.IDP("idp1"); !ok || view.Generation != 4 || view.IssuerHistory != 2 {
		t.Fatalf("IDP(idp1) = %+v/%v, want the fourth generation over two issuers", view, ok)
	}
	mustRegisterClient(t, broker, "c1", "idp1")
	startIssuer := "https://idp4.example.com"
	mustStart(t, broker, "c1", "idp1", startIssuer)
	mustStart(t, broker, "c1", "idp1", startIssuer)
	mustStart(t, broker, "c1", "idp1", startIssuer)
	report, err := broker.SweepStale(1)
	if err != nil {
		t.Fatalf("SweepStale(1): %v", err)
	}
	checkScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Swept: 2, Remaining: 1, Revision: 9}) {
		t.Fatalf("SweepStale(1) = %+v, want two swept attempts at revision 9", report)
	}
	again, err := broker.SweepStale(5)
	if err != nil {
		t.Fatalf("SweepStale(5): %v", err)
	}
	again.Scanned = 0
	if again != (impl.SweepReport{Swept: 0, Remaining: 1, Revision: 9}) {
		t.Fatalf("SweepStale(5) = %+v, want no change at revision 9", again)
	}
	if got := broker.Summary(); got != (impl.Summary{
		IDPs: 1, Clients: 1, Attempts: 1, Pending: 1, Used: 0, Disabled: 0, Revision: 9,
	}) {
		t.Fatalf("Summary() = %+v, want one pending attempt", got)
	}
	stats := broker.Stats()
	if stats.IssuerRotations != 3 || stats.Sweeps != 2 || stats.Starts != 3 || stats.Attempts != 1 {
		t.Fatalf("Stats() = %+v, want three rotations and two sweep passes", stats)
	}
	if got := broker.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsBroker(t *testing.T) {
	source := newBroker(t)
	mustRegisterIDP(t, source, "idp1", issuerOne)
	mustRegisterIDP(t, source, "idp2", issuerTwo)
	mustRegisterClient(t, source, "c1", "idp1")
	mustRegisterClient(t, source, "c2", "idp2")
	first := mustStart(t, source, "c1", "idp1", issuerOne)
	mustComplete(t, source, first, "alice")
	second := mustStart(t, source, "c2", "idp2", issuerTwo)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewThirdPartyLoginBroker(impl.Config{
		MaxIDPs:          8,
		MaxClients:       10,
		MaxAttempts:      12,
		MaxIssuerHistory: 6,
		MaxScan:          48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testBrokerConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testBrokerConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	wantStrings(t, "IDPs() after restore", fresh.IDPs(), []string{"idp1", "idp2"})
	wantStrings(t, "Clients(idp1) after restore", fresh.Clients("idp1"), []string{"c1"})
	if view, ok := fresh.Client("c2"); !ok || view.Issuer != issuerTwo {
		t.Fatalf("Client(c2) after restore = %+v/%v, want the second provider snapshot", view, ok)
	}
	if view, ok := fresh.Attempt(first.AttemptID); !ok || view.State != "completed" || !view.Used {
		t.Fatalf("Attempt(first) after restore = %+v/%v, want it completed", view, ok)
	}
	if view, ok := fresh.Attempt(second.AttemptID); !ok || view.State != "pending" || view.Generation != 1 {
		t.Fatalf("Attempt(second) after restore = %+v/%v, want it pending", view, ok)
	}
	if got := fresh.PendingAttempts(); got != 1 {
		t.Fatalf("PendingAttempts() after restore = %d, want 1", got)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		IDPs: 2, Clients: 2, Attempts: 2, Pending: 1, Used: 1, Disabled: 0, Revision: 7,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	receipt := mustComplete(t, fresh, second, "bob")
	if receipt.Subject != "bob" || receipt.Issuer != issuerTwo {
		t.Fatalf("CompleteLogin after restore = %+v, want the pending attempt completed", receipt)
	}
	third := mustStart(t, fresh, "c1", "idp1", issuerOne)
	if third.Generation != 1 || third.Issuer != issuerOne {
		t.Fatalf("StartLogin after restore = %+v, want the first issuer generation", third)
	}
	for i, malformed := range [][]byte{nil, []byte("not-a-login-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(malformed); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(malformed), err)
		}
		if view, ok := fresh.Attempt(third.AttemptID); !ok || view.State != "pending" {
			t.Fatalf("Attempt(third) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentLoginsOnDistinctClients(t *testing.T) {
	cfg := testBrokerConfig()
	cfg.MaxClients = 6
	cfg.MaxAttempts = 6
	broker := impl.NewThirdPartyLoginBroker(cfg)
	mustRegisterIDP(t, broker, "idp1", issuerOne)
	mustRegisterIDP(t, broker, "idp2", issuerTwo)
	clients := []string{"c0", "c1", "c2", "c3", "c4", "c5"}
	idps := []string{"idp1", "idp2", "idp1", "idp2", "idp1", "idp2"}
	issuers := []string{issuerOne, issuerTwo, issuerOne, issuerTwo, issuerOne, issuerTwo}
	for i, client := range clients {
		mustRegisterClient(t, broker, client, idps[i])
	}
	starts := make([]impl.LoginStart, len(clients))
	startFailures := make(chan error, len(clients))
	var startWG sync.WaitGroup
	for i, client := range clients {
		startWG.Add(1)
		go func(index int, client, idp, issuer string) {
			defer startWG.Done()
			start, err := broker.StartLogin(client, idp, issuer)
			if err != nil {
				startFailures <- err
				return
			}
			starts[index] = start
		}(i, client, idps[i], issuers[i])
	}
	startWG.Wait()
	close(startFailures)
	for err := range startFailures {
		t.Fatalf("StartLogin: %v", err)
	}
	if got := broker.PendingAttempts(); got != len(clients) {
		t.Fatalf("PendingAttempts() = %d, want %d", got, len(clients))
	}
	completeFailures := make(chan error, len(clients))
	var completeWG sync.WaitGroup
	for i, start := range starts {
		completeWG.Add(1)
		go func(index int, start impl.LoginStart) {
			defer completeWG.Done()
			if _, err := broker.CompleteLogin(start.AttemptID, start.State, start.Issuer, "subject-"+clients[index]); err != nil {
				completeFailures <- err
			}
		}(i, start)
	}
	completeWG.Wait()
	close(completeFailures)
	for err := range completeFailures {
		t.Fatalf("CompleteLogin: %v", err)
	}
	if got := broker.PendingAttempts(); got != 0 {
		t.Fatalf("PendingAttempts() = %d, want 0", got)
	}
	if got := broker.Summary(); got != (impl.Summary{
		IDPs: 2, Clients: 6, Attempts: 6, Pending: 0, Used: 6, Disabled: 0, Revision: 20,
	}) {
		t.Fatalf("Summary() = %+v, want six completed attempts", got)
	}
	stats := broker.Stats()
	if stats.Starts != 6 || stats.Completes != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six completed logins", stats)
	}
	if got := broker.Generation(); got != 20 {
		t.Fatalf("Generation() = %d, want 20", got)
	}
	if err := broker.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
