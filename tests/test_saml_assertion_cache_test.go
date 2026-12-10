package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-saml-assertion-cache"
)

func testAssertionConfig() impl.AssertionConfig {
	return impl.AssertionConfig{
		MaxProviders:          4,
		MaxAssertions:         32,
		MaxSessionsPerSubject: 6,
		AssertionTTL:          20,
		SweepBudget:           4,
	}
}

func newAssertionCache(t *testing.T) *impl.AssertionCache {
	t.Helper()
	return impl.NewAssertionCache(testAssertionConfig())
}

func registerProvider(t *testing.T, cache *impl.AssertionCache, providerID string) impl.Provider {
	t.Helper()
	provider, err := cache.RegisterProvider(providerID)
	if err != nil {
		t.Fatalf("RegisterProvider(%s): %v", providerID, err)
	}
	return provider
}

func acceptAssertion(t *testing.T, cache *impl.AssertionCache, assertionID, subjectID, providerID string) impl.Session {
	t.Helper()
	session, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: assertionID, SubjectID: subjectID, ProviderID: providerID})
	if err != nil {
		t.Fatalf("AcceptAssertion(%s, %s, %s): %v", assertionID, subjectID, providerID, err)
	}
	return session
}

func runCacheSweep(t *testing.T, cache *impl.AssertionCache) impl.SweepReport {
	t.Helper()
	report, err := cache.Sweep()
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	return report
}

func TestNewAssertionCacheReportsEmptyState(t *testing.T) {
	cache := newAssertionCache(t)
	if got := cache.Config(); got != testAssertionConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testAssertionConfig())
	}
	if got := cache.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if got := cache.Now(); got != 0 {
		t.Fatalf("Now() = %d, want 0", got)
	}
	if got := cache.ProviderCount(); got != 0 {
		t.Fatalf("ProviderCount() = %d, want 0", got)
	}
	if got := cache.Providers(3); len(got) != 0 {
		t.Fatalf("Providers(3) = %+v, want no provider", got)
	}
	if _, ok := cache.Provider("sp-1"); ok {
		t.Fatal("Provider(sp-1) reported a provider that was never registered")
	}
	if got := cache.AssertionCount(); got != 0 {
		t.Fatalf("AssertionCount() = %d, want 0", got)
	}
	if got := cache.Assertions(3); len(got) != 0 {
		t.Fatalf("Assertions(3) = %+v, want no assertion", got)
	}
	if _, ok := cache.Assertion("assertion-1"); ok {
		t.Fatal("Assertion(assertion-1) reported an assertion that was never cached")
	}
	if got := cache.SubjectAssertions("s1", 3); len(got) != 0 {
		t.Fatalf("SubjectAssertions(s1, 3) = %+v, want no assertion", got)
	}
	if got := cache.ProviderAssertions("sp-1", 3); len(got) != 0 {
		t.Fatalf("ProviderAssertions(sp-1, 3) = %+v, want no assertion", got)
	}
	if _, ok := cache.Session("session-1"); ok {
		t.Fatal("Session(session-1) reported a session that was never created")
	}
	if got := cache.Sessions("s1", 3); len(got) != 0 {
		t.Fatalf("Sessions(s1, 3) = %+v, want no session", got)
	}
	if got := cache.ProviderSessions("sp-1", 3); len(got) != 0 {
		t.Fatalf("ProviderSessions(sp-1, 3) = %+v, want no session", got)
	}
	if got := cache.SessionCount("s1"); got != 0 {
		t.Fatalf("SessionCount(s1) = %d, want 0", got)
	}
	if got := cache.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want an empty report", got)
	}
	stats := cache.Stats()
	if stats.Providers != 0 || stats.Assertions != 0 || stats.Sessions != 0 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want an empty cache", stats)
	}
	if stats.Accepts != 0 || stats.Replays != 0 || stats.Revoked != 0 || stats.Expired != 0 {
		t.Fatalf("Stats() = %+v, want zero counters", stats)
	}
	if stats.Removed != 0 || stats.Rejected != 0 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want zero counters at generation 1", stats)
	}
	provider := registerProvider(t, cache, "sp-1")
	want := impl.Provider{ProviderID: "sp-1", Assertions: 0, Sessions: 0, Sequence: 1, Generation: 1}
	if provider != want {
		t.Fatalf("RegisterProvider(sp-1) = %+v, want %+v", provider, want)
	}
}

func TestConfigureReplacesBounds(t *testing.T) {
	cache := newAssertionCache(t)
	tight := impl.AssertionConfig{MaxProviders: 2, MaxAssertions: 4, MaxSessionsPerSubject: 2, AssertionTTL: 10, SweepBudget: 2}
	if err := cache.Configure(tight); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := cache.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := cache.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2 after reconfiguration", got)
	}
	registerProvider(t, cache, "sp-1")
	registerProvider(t, cache, "sp-2")
	if _, err := cache.RegisterProvider("sp-3"); !errors.Is(err, impl.ErrProviderLimit) {
		t.Fatalf("RegisterProvider past the configured providers = %v, want ErrProviderLimit", err)
	}
	acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-2", "s1", "sp-1")
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-3", SubjectID: "s1", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("AcceptAssertion past the subject sessions = %v, want ErrSessionLimit", err)
	}
	acceptAssertion(t, cache, "assertion-4", "s2", "sp-1")
	acceptAssertion(t, cache, "assertion-5", "s2", "sp-2")
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-6", SubjectID: "s3", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrAssertionLimit) {
		t.Fatalf("AcceptAssertion past the assertion capacity = %v, want ErrAssertionLimit", err)
	}
	stats := cache.Stats()
	if stats.Providers != 2 || stats.Assertions != 4 || stats.Sessions != 4 || stats.Active != 4 {
		t.Fatalf("Stats() = %+v, want two providers and four active sessions", stats)
	}
	if stats.Accepts != 4 || stats.Rejected != 3 || stats.Generation != 2 {
		t.Fatalf("Stats() = %+v, want four accepts and three rejections at generation 2", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	cache := newAssertionCache(t)
	base := cache.Config()
	invalid := []impl.AssertionConfig{
		{MaxProviders: 0, MaxAssertions: 32, MaxSessionsPerSubject: 6, AssertionTTL: 20, SweepBudget: 4},
		{MaxProviders: 4, MaxAssertions: 0, MaxSessionsPerSubject: 6, AssertionTTL: 20, SweepBudget: 4},
		{MaxProviders: 4, MaxAssertions: 32, MaxSessionsPerSubject: 0, AssertionTTL: 20, SweepBudget: 4},
		{MaxProviders: 4, MaxAssertions: 32, MaxSessionsPerSubject: 6, AssertionTTL: 0, SweepBudget: 4},
		{MaxProviders: 4, MaxAssertions: 32, MaxSessionsPerSubject: 6, AssertionTTL: 20, SweepBudget: 0},
	}
	for i, cfg := range invalid {
		if err := cache.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Configure(invalid %d) = %v, want ErrInvalidArgument", i, err)
		}
		if got := cache.Config(); got != base {
			t.Fatalf("Config() after invalid %d = %+v, want the original bounds", i, got)
		}
	}
	if got := cache.Generation(); got != 1 {
		t.Fatalf("Generation() after rejected bounds = %d, want 1", got)
	}
	if got := cache.Stats().Generation; got != 1 {
		t.Fatalf("Stats().Generation after rejected bounds = %d, want 1", got)
	}
}

func TestRegisterProviderCreatesRecord(t *testing.T) {
	cache := newAssertionCache(t)
	first := registerProvider(t, cache, "sp-1")
	want := impl.Provider{ProviderID: "sp-1", Assertions: 0, Sessions: 0, Sequence: 1, Generation: 1}
	if first != want {
		t.Fatalf("RegisterProvider(sp-1) = %+v, want %+v", first, want)
	}
	second := registerProvider(t, cache, "sp-2")
	if second.Sequence != 2 {
		t.Fatalf("RegisterProvider(sp-2) = %+v, want sequence 2", second)
	}
	stored, ok := cache.Provider("sp-2")
	if !ok || stored != second {
		t.Fatalf("Provider(sp-2) = %+v/%v, want the registered provider", stored, ok)
	}
	if _, ok := cache.Provider("sp-9"); ok {
		t.Fatal("Provider(sp-9) reported a provider that was never registered")
	}
	if got := cache.ProviderCount(); got != 2 {
		t.Fatalf("ProviderCount() = %d, want 2", got)
	}
	limited := cache.Providers(1)
	if len(limited) != 1 || limited[0].ProviderID != "sp-1" {
		t.Fatalf("Providers(1) = %+v, want only sp-1", limited)
	}
	if got := cache.Providers(0); len(got) != 0 {
		t.Fatalf("Providers(0) = %+v, want no provider", got)
	}
	if _, err := cache.RegisterProvider("sp-1"); !errors.Is(err, impl.ErrProviderExists) {
		t.Fatalf("duplicate RegisterProvider = %v, want ErrProviderExists", err)
	}
	if _, err := cache.RegisterProvider(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterProvider with an empty identifier = %v, want ErrInvalidArgument", err)
	}
	stats := cache.Stats()
	if stats.Providers != 2 || stats.Rejected != 2 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want two providers and two rejections", stats)
	}
}

func TestRegisterProviderRejectsInvalidRequest(t *testing.T) {
	cfg := testAssertionConfig()
	cfg.MaxProviders = 2
	cache := impl.NewAssertionCache(cfg)
	if _, err := cache.RegisterProvider(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterProvider with an empty identifier = %v, want ErrInvalidArgument", err)
	}
	registerProvider(t, cache, "sp-1")
	registerProvider(t, cache, "sp-2")
	if _, err := cache.RegisterProvider("sp-3"); !errors.Is(err, impl.ErrProviderLimit) {
		t.Fatalf("RegisterProvider past the provider capacity = %v, want ErrProviderLimit", err)
	}
	if _, err := cache.RegisterProvider("sp-1"); !errors.Is(err, impl.ErrProviderExists) {
		t.Fatalf("duplicate RegisterProvider = %v, want ErrProviderExists", err)
	}
	stats := cache.Stats()
	if stats.Providers != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two providers and three rejections", stats)
	}
}

func TestAcceptAssertionCachesAndCreatesSession(t *testing.T) {
	cache := newAssertionCache(t)
	registerProvider(t, cache, "sp-1")
	if err := cache.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5): %v", err)
	}
	session := acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	wantSession := impl.Session{SessionID: "session-2", AssertionID: "assertion-1", SubjectID: "s1", ProviderID: "sp-1", State: impl.SessionActive, CreatedAt: 5, Expires: 25, Sequence: 2, Generation: 1}
	if session != wantSession {
		t.Fatalf("AcceptAssertion(assertion-1, s1, sp-1) = %+v, want %+v", session, wantSession)
	}
	assertion, ok := cache.Assertion("assertion-1")
	wantAssertion := impl.Assertion{AssertionID: "assertion-1", SubjectID: "s1", ProviderID: "sp-1", SessionID: "session-2", CachedAt: 5, Expires: 25, Sequence: 2, Generation: 1}
	if !ok || assertion != wantAssertion {
		t.Fatalf("Assertion(assertion-1) = %+v/%v, want %+v", assertion, ok, wantAssertion)
	}
	if got := cache.AssertionCount(); got != 1 {
		t.Fatalf("AssertionCount() = %d, want 1", got)
	}
	if got := cache.SessionCount("s1"); got != 1 {
		t.Fatalf("SessionCount(s1) = %d, want 1", got)
	}
	sessions := cache.Sessions("s1", 5)
	if len(sessions) != 1 || sessions[0] != session {
		t.Fatalf("Sessions(s1, 5) = %+v, want the created session", sessions)
	}
	subjectAssertions := cache.SubjectAssertions("s1", 5)
	if len(subjectAssertions) != 1 || subjectAssertions[0] != assertion {
		t.Fatalf("SubjectAssertions(s1, 5) = %+v, want the cached assertion", subjectAssertions)
	}
	providerAssertions := cache.ProviderAssertions("sp-1", 5)
	if len(providerAssertions) != 1 || providerAssertions[0] != assertion {
		t.Fatalf("ProviderAssertions(sp-1, 5) = %+v, want the cached assertion", providerAssertions)
	}
	providerSessions := cache.ProviderSessions("sp-1", 5)
	if len(providerSessions) != 1 || providerSessions[0] != session {
		t.Fatalf("ProviderSessions(sp-1, 5) = %+v, want the created session", providerSessions)
	}
	provider, _ := cache.Provider("sp-1")
	if provider.Assertions != 1 || provider.Sessions != 1 {
		t.Fatalf("Provider(sp-1) = %+v, want one assertion and one session", provider)
	}
	second := acceptAssertion(t, cache, "assertion-2", "s2", "sp-1")
	if second.SessionID != "session-3" || second.Sequence != 3 {
		t.Fatalf("AcceptAssertion(assertion-2, s2, sp-1) = %+v, want sequence 3", second)
	}
	provider, _ = cache.Provider("sp-1")
	if provider.Assertions != 2 || provider.Sessions != 2 {
		t.Fatalf("Provider(sp-1) = %+v, want two assertions and two sessions", provider)
	}
	stats := cache.Stats()
	if stats.Providers != 1 || stats.Assertions != 2 || stats.Sessions != 2 || stats.Active != 2 {
		t.Fatalf("Stats() = %+v, want two active sessions", stats)
	}
	if stats.Accepts != 2 || stats.Replays != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two accepts and no rejection", stats)
	}
}

func TestAcceptAssertionRejectsReplay(t *testing.T) {
	cache := newAssertionCache(t)
	registerProvider(t, cache, "sp-1")
	acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-1", SubjectID: "s1", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrAssertionReplay) {
		t.Fatalf("repeated AcceptAssertion = %v, want ErrAssertionReplay", err)
	}
	if err := cache.AdvanceTo(21); err != nil {
		t.Fatalf("AdvanceTo(21): %v", err)
	}
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-1", SubjectID: "s2", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrAssertionReplay) {
		t.Fatalf("AcceptAssertion of an expired but cached assertion = %v, want ErrAssertionReplay", err)
	}
	if got := cache.AssertionCount(); got != 1 {
		t.Fatalf("AssertionCount() = %d, want 1", got)
	}
	if got := cache.SessionCount("s1"); got != 1 {
		t.Fatalf("SessionCount(s1) = %d, want 1", got)
	}
	stats := cache.Stats()
	if stats.Replays != 2 || stats.Rejected != 2 || stats.Accepts != 1 {
		t.Fatalf("Stats() = %+v, want two replays and one acceptance", stats)
	}
}

func TestAcceptAssertionRejectsInvalidRequest(t *testing.T) {
	cfg := testAssertionConfig()
	cfg.MaxAssertions = 4
	cfg.MaxSessionsPerSubject = 2
	cache := impl.NewAssertionCache(cfg)
	registerProvider(t, cache, "sp-1")
	invalid := []struct {
		req  impl.AssertionRequest
		want error
	}{
		{impl.AssertionRequest{AssertionID: "", SubjectID: "s1", ProviderID: "sp-1"}, impl.ErrInvalidArgument},
		{impl.AssertionRequest{AssertionID: "assertion-1", SubjectID: "", ProviderID: "sp-1"}, impl.ErrInvalidArgument},
		{impl.AssertionRequest{AssertionID: "assertion-1", SubjectID: "s1", ProviderID: ""}, impl.ErrInvalidArgument},
		{impl.AssertionRequest{AssertionID: "assertion-1", SubjectID: "s1", ProviderID: "sp-9"}, impl.ErrProviderMissing},
	}
	for i, entry := range invalid {
		if _, err := cache.AcceptAssertion(entry.req); !errors.Is(err, entry.want) {
			t.Fatalf("AcceptAssertion(invalid %d) = %v, want %v", i, err, entry.want)
		}
	}
	acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-2", "s1", "sp-1")
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-3", SubjectID: "s1", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("AcceptAssertion past the subject sessions = %v, want ErrSessionLimit", err)
	}
	acceptAssertion(t, cache, "assertion-4", "s2", "sp-1")
	acceptAssertion(t, cache, "assertion-5", "s2", "sp-1")
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-6", SubjectID: "s3", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrAssertionLimit) {
		t.Fatalf("AcceptAssertion past the assertion capacity = %v, want ErrAssertionLimit", err)
	}
	stats := cache.Stats()
	if stats.Assertions != 4 || stats.Sessions != 4 || stats.Accepts != 4 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want four accepts and six rejections", stats)
	}
}

func TestSessionIndexes(t *testing.T) {
	cache := newAssertionCache(t)
	registerProvider(t, cache, "sp-1")
	registerProvider(t, cache, "sp-2")
	acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-2", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-3", "s2", "sp-1")
	acceptAssertion(t, cache, "assertion-4", "s1", "sp-2")
	sessions := cache.Sessions("s1", 10)
	if len(sessions) != 3 || sessions[0].AssertionID != "assertion-1" || sessions[1].AssertionID != "assertion-2" || sessions[2].AssertionID != "assertion-4" {
		t.Fatalf("Sessions(s1, 10) = %+v, want assertion-1, assertion-2 and assertion-4", sessions)
	}
	limited := cache.Sessions("s1", 2)
	if len(limited) != 2 || limited[0].AssertionID != "assertion-1" || limited[1].AssertionID != "assertion-2" {
		t.Fatalf("Sessions(s1, 2) = %+v, want the first two sessions", limited)
	}
	if got := cache.Sessions("s1", 0); len(got) != 0 {
		t.Fatalf("Sessions(s1, 0) = %+v, want no session", got)
	}
	if got := cache.Sessions("s9", 10); len(got) != 0 {
		t.Fatalf("Sessions(s9, 10) = %+v, want no session", got)
	}
	other := cache.Sessions("s2", 10)
	if len(other) != 1 || other[0].AssertionID != "assertion-3" {
		t.Fatalf("Sessions(s2, 10) = %+v, want only assertion-3", other)
	}
	providerSessions := cache.ProviderSessions("sp-1", 10)
	if len(providerSessions) != 3 || providerSessions[0].AssertionID != "assertion-1" || providerSessions[1].AssertionID != "assertion-2" || providerSessions[2].AssertionID != "assertion-3" {
		t.Fatalf("ProviderSessions(sp-1, 10) = %+v, want the first three sessions", providerSessions)
	}
	sp2Sessions := cache.ProviderSessions("sp-2", 10)
	if len(sp2Sessions) != 1 || sp2Sessions[0].AssertionID != "assertion-4" {
		t.Fatalf("ProviderSessions(sp-2, 10) = %+v, want only assertion-4", sp2Sessions)
	}
	if got := cache.SessionCount("s1"); got != 3 {
		t.Fatalf("SessionCount(s1) = %d, want 3", got)
	}
	if got := cache.SessionCount("s2"); got != 1 {
		t.Fatalf("SessionCount(s2) = %d, want 1", got)
	}
	if got := cache.SessionCount("s9"); got != 0 {
		t.Fatalf("SessionCount(s9) = %d, want 0", got)
	}
	subjectAssertions := cache.SubjectAssertions("s1", 10)
	if len(subjectAssertions) != 3 || subjectAssertions[0].AssertionID != "assertion-1" || subjectAssertions[2].AssertionID != "assertion-4" {
		t.Fatalf("SubjectAssertions(s1, 10) = %+v, want the three subject assertions", subjectAssertions)
	}
	providerAssertions := cache.ProviderAssertions("sp-1", 10)
	if len(providerAssertions) != 3 || providerAssertions[2].AssertionID != "assertion-3" {
		t.Fatalf("ProviderAssertions(sp-1, 10) = %+v, want the three provider assertions", providerAssertions)
	}
	limitedAssertions := cache.Assertions(2)
	if len(limitedAssertions) != 2 || limitedAssertions[0].AssertionID != "assertion-1" || limitedAssertions[1].AssertionID != "assertion-2" {
		t.Fatalf("Assertions(2) = %+v, want the first two assertions", limitedAssertions)
	}
	if got := cache.Assertions(0); len(got) != 0 {
		t.Fatalf("Assertions(0) = %+v, want no assertion", got)
	}
	sp1, _ := cache.Provider("sp-1")
	if sp1.Assertions != 3 || sp1.Sessions != 3 {
		t.Fatalf("Provider(sp-1) = %+v, want three assertions and three sessions", sp1)
	}
	sp2, _ := cache.Provider("sp-2")
	if sp2.Assertions != 1 || sp2.Sessions != 1 {
		t.Fatalf("Provider(sp-2) = %+v, want one assertion and one session", sp2)
	}
	stats := cache.Stats()
	if stats.Assertions != 4 || stats.Sessions != 4 || stats.Active != 4 || stats.Accepts != 4 {
		t.Fatalf("Stats() = %+v, want four active sessions", stats)
	}
}

func TestRevokeSession(t *testing.T) {
	cache := newAssertionCache(t)
	registerProvider(t, cache, "sp-1")
	first := acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	if err := cache.RevokeSession(first.SessionID); err != nil {
		t.Fatalf("RevokeSession(%s): %v", first.SessionID, err)
	}
	stored, ok := cache.Session(first.SessionID)
	if !ok || stored.State != impl.SessionRevoked {
		t.Fatalf("Session(%s) = %+v/%v, want the revoked session", first.SessionID, stored, ok)
	}
	if err := cache.RevokeSession(first.SessionID); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("repeated RevokeSession = %v, want ErrSessionState", err)
	}
	if err := cache.RevokeSession("session-9"); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("RevokeSession of an unknown session = %v, want ErrSessionMissing", err)
	}
	if err := cache.RevokeSession(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RevokeSession with an empty session = %v, want ErrInvalidArgument", err)
	}
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-1", SubjectID: "s1", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrAssertionReplay) {
		t.Fatalf("AcceptAssertion after session revocation = %v, want ErrAssertionReplay", err)
	}
	second := acceptAssertion(t, cache, "assertion-2", "s1", "sp-1")
	if err := cache.AdvanceTo(20); err != nil {
		t.Fatalf("AdvanceTo(20): %v", err)
	}
	if err := cache.RevokeSession(second.SessionID); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("RevokeSession of an expired session = %v, want ErrSessionExpired", err)
	}
	stats := cache.Stats()
	if stats.Revoked != 1 || stats.Replays != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one revoked session and five rejections", stats)
	}
	if got := cache.SessionCount("s1"); got != 2 {
		t.Fatalf("SessionCount(s1) = %d, want 2", got)
	}
	if got := cache.AssertionCount(); got != 2 {
		t.Fatalf("AssertionCount() = %d, want 2", got)
	}
}

func TestRevokeSubject(t *testing.T) {
	cache := newAssertionCache(t)
	registerProvider(t, cache, "sp-1")
	acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-2", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-3", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-4", "s2", "sp-1")
	report, err := cache.RevokeSubject("s1")
	if err != nil {
		t.Fatalf("RevokeSubject(s1): %v", err)
	}
	want := impl.RevokeReport{SubjectID: "s1", Revoked: 3, Generation: 1}
	if report != want {
		t.Fatalf("RevokeSubject(s1) = %+v, want %+v", report, want)
	}
	for _, assertionID := range []string{"assertion-1", "assertion-2", "assertion-3"} {
		assertion, _ := cache.Assertion(assertionID)
		session, ok := cache.Session(assertion.SessionID)
		if !ok || session.State != impl.SessionRevoked {
			t.Fatalf("Session(%s) = %+v/%v, want revoked", assertion.SessionID, session, ok)
		}
	}
	kept, _ := cache.Assertion("assertion-4")
	session, ok := cache.Session(kept.SessionID)
	if !ok || session.State != impl.SessionActive {
		t.Fatalf("Session(%s) = %+v/%v, want the other subject active", kept.SessionID, session, ok)
	}
	second, err := cache.RevokeSubject("s1")
	if err != nil {
		t.Fatalf("second RevokeSubject(s1): %v", err)
	}
	if second.Revoked != 0 || second.SubjectID != "s1" {
		t.Fatalf("second RevokeSubject(s1) = %+v, want no active session", second)
	}
	if _, err := cache.RevokeSubject("ghost"); !errors.Is(err, impl.ErrSubjectMissing) {
		t.Fatalf("RevokeSubject of an unknown subject = %v, want ErrSubjectMissing", err)
	}
	if _, err := cache.RevokeSubject(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RevokeSubject with an empty subject = %v, want ErrInvalidArgument", err)
	}
	stats := cache.Stats()
	if stats.Revoked != 3 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three revoked sessions and two rejections", stats)
	}
	if got := cache.SessionCount("s1"); got != 3 {
		t.Fatalf("SessionCount(s1) = %d, want 3", got)
	}
}

func TestSubjectSessionLimit(t *testing.T) {
	cfg := testAssertionConfig()
	cfg.MaxSessionsPerSubject = 2
	cache := impl.NewAssertionCache(cfg)
	registerProvider(t, cache, "sp-1")
	first := acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-2", "s1", "sp-1")
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-3", SubjectID: "s1", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("AcceptAssertion past the subject sessions = %v, want ErrSessionLimit", err)
	}
	if err := cache.RevokeSession(first.SessionID); err != nil {
		t.Fatalf("RevokeSession(%s): %v", first.SessionID, err)
	}
	third := acceptAssertion(t, cache, "assertion-3", "s1", "sp-1")
	if third.SessionID != "session-5" {
		t.Fatalf("AcceptAssertion after revocation = %+v, want session-5", third)
	}
	if _, err := cache.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-4", SubjectID: "s1", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("AcceptAssertion past the freed slot = %v, want ErrSessionLimit", err)
	}
	stats := cache.Stats()
	if stats.Assertions != 3 || stats.Sessions != 3 || stats.Active != 2 || stats.Revoked != 1 {
		t.Fatalf("Stats() = %+v, want three sessions with two active", stats)
	}
	if stats.Rejected != 2 || stats.Accepts != 3 {
		t.Fatalf("Stats() = %+v, want three accepts and two rejections", stats)
	}
	if got := cache.SessionCount("s1"); got != 3 {
		t.Fatalf("SessionCount(s1) = %d, want 3", got)
	}
}

func TestSweepStaysWithinBudget(t *testing.T) {
	cfg := testAssertionConfig()
	cfg.MaxAssertions = 20
	cfg.SweepBudget = 2
	cfg.AssertionTTL = 5
	cache := impl.NewAssertionCache(cfg)
	registerProvider(t, cache, "sp-1")
	acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	second := acceptAssertion(t, cache, "assertion-2", "s1", "sp-1")
	acceptAssertion(t, cache, "assertion-3", "s1", "sp-1")
	if err := cache.AdvanceTo(3); err != nil {
		t.Fatalf("AdvanceTo(3): %v", err)
	}
	acceptAssertion(t, cache, "assertion-4", "s2", "sp-1")
	if err := cache.RevokeSession(second.SessionID); err != nil {
		t.Fatalf("RevokeSession(%s): %v", second.SessionID, err)
	}
	if err := cache.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5): %v", err)
	}
	firstPass := runCacheSweep(t, cache)
	if firstPass != (impl.SweepReport{Examined: 2, Removed: 2, Expired: 2, Retained: 0, BudgetLeft: 0, Generation: 1}) {
		t.Fatalf("Sweep pass 1 = %+v, want two expired assertions removed", firstPass)
	}
	if got := cache.AssertionCount(); got != 2 {
		t.Fatalf("AssertionCount() after pass 1 = %d, want 2", got)
	}
	if got := cache.SessionCount("s1"); got != 1 {
		t.Fatalf("SessionCount(s1) after pass 1 = %d, want 1", got)
	}
	secondPass := runCacheSweep(t, cache)
	if secondPass != (impl.SweepReport{Examined: 2, Removed: 1, Expired: 1, Retained: 1, BudgetLeft: 0, Generation: 1}) {
		t.Fatalf("Sweep pass 2 = %+v, want one expired and one retained", secondPass)
	}
	if got := cache.AssertionCount(); got != 1 {
		t.Fatalf("AssertionCount() after pass 2 = %d, want 1", got)
	}
	if got := cache.SessionCount("s1"); got != 0 {
		t.Fatalf("SessionCount(s1) after pass 2 = %d, want 0", got)
	}
	if got := cache.SessionCount("s2"); got != 1 {
		t.Fatalf("SessionCount(s2) after pass 2 = %d, want 1", got)
	}
	thirdPass := runCacheSweep(t, cache)
	if thirdPass != (impl.SweepReport{Examined: 1, Removed: 0, Expired: 0, Retained: 1, BudgetLeft: 1, Generation: 1}) {
		t.Fatalf("Sweep pass 3 = %+v, want the fresh assertion retained", thirdPass)
	}
	if err := cache.AdvanceTo(8); err != nil {
		t.Fatalf("AdvanceTo(8): %v", err)
	}
	fourthPass := runCacheSweep(t, cache)
	if fourthPass != (impl.SweepReport{Examined: 1, Removed: 1, Expired: 1, Retained: 0, BudgetLeft: 1, Generation: 1}) {
		t.Fatalf("Sweep pass 4 = %+v, want the last assertion removed", fourthPass)
	}
	if got := cache.LastSweep(); got != fourthPass {
		t.Fatalf("LastSweep() = %+v, want the latest pass %+v", got, fourthPass)
	}
	if got := cache.AssertionCount(); got != 0 {
		t.Fatalf("AssertionCount() after pass 4 = %d, want 0", got)
	}
	if got := cache.SessionCount("s2"); got != 0 {
		t.Fatalf("SessionCount(s2) after pass 4 = %d, want 0", got)
	}
	stats := cache.Stats()
	if stats.Accepts != 4 || stats.Revoked != 1 || stats.Removed != 4 || stats.Expired != 4 {
		t.Fatalf("Stats() = %+v, want four accepts and four expired removals", stats)
	}
	if stats.Rejected != 0 || stats.Sessions != 0 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want an empty session table", stats)
	}
}

func TestSnapshotRestoresCache(t *testing.T) {
	cfg := testAssertionConfig()
	cache := impl.NewAssertionCache(cfg)
	registerProvider(t, cache, "sp-1")
	if err := cache.AdvanceTo(2); err != nil {
		t.Fatalf("AdvanceTo(2): %v", err)
	}
	first := acceptAssertion(t, cache, "assertion-1", "s1", "sp-1")
	if err := cache.AdvanceTo(3); err != nil {
		t.Fatalf("AdvanceTo(3): %v", err)
	}
	second := acceptAssertion(t, cache, "assertion-2", "s2", "sp-1")
	if err := cache.RevokeSession(second.SessionID); err != nil {
		t.Fatalf("RevokeSession(%s): %v", second.SessionID, err)
	}
	data, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	fresh := impl.NewAssertionCache(impl.AssertionConfig{MaxProviders: 1, MaxAssertions: 1, MaxSessionsPerSubject: 1, AssertionTTL: 1, SweepBudget: 1})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != cfg {
		t.Fatalf("Config() after restore = %+v, want the checkpointed bounds", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := fresh.Now(); got != 3 {
		t.Fatalf("Now() after restore = %d, want 3", got)
	}
	if got := fresh.ProviderCount(); got != 1 {
		t.Fatalf("ProviderCount() after restore = %d, want 1", got)
	}
	if got := fresh.AssertionCount(); got != 2 {
		t.Fatalf("AssertionCount() after restore = %d, want 2", got)
	}
	if got := fresh.SessionCount("s1"); got != 1 {
		t.Fatalf("SessionCount(s1) after restore = %d, want 1", got)
	}
	if got := fresh.SessionCount("s2"); got != 1 {
		t.Fatalf("SessionCount(s2) after restore = %d, want 1", got)
	}
	active, ok := fresh.Session(first.SessionID)
	if !ok || active.State != impl.SessionActive || active.Expires != 22 {
		t.Fatalf("Session(%s) after restore = %+v/%v, want the active session", first.SessionID, active, ok)
	}
	revoked, ok := fresh.Session(second.SessionID)
	if !ok || revoked.State != impl.SessionRevoked {
		t.Fatalf("Session(%s) after restore = %+v/%v, want the revoked session", second.SessionID, revoked, ok)
	}
	assertion, ok := fresh.Assertion("assertion-1")
	if !ok || assertion.SessionID != first.SessionID || assertion.Expires != 22 {
		t.Fatalf("Assertion(assertion-1) after restore = %+v/%v, want the cached assertion", assertion, ok)
	}
	stats := fresh.Stats()
	if stats.Providers != 1 || stats.Assertions != 2 || stats.Sessions != 2 || stats.Active != 1 {
		t.Fatalf("Stats() after restore = %+v, want two sessions with one active", stats)
	}
	if stats.Accepts != 2 || stats.Revoked != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() after restore = %+v, want two accepts and one revocation", stats)
	}
	continued := acceptAssertion(t, fresh, "assertion-3", "s1", "sp-1")
	if continued.SessionID != "session-5" {
		t.Fatalf("AcceptAssertion after restore = %+v, want session-5", continued)
	}
	if got := fresh.AssertionCount(); got != 3 {
		t.Fatalf("AssertionCount() after continuing = %d, want 3", got)
	}
	if got := fresh.SessionCount("s1"); got != 2 {
		t.Fatalf("SessionCount(s1) after continuing = %d, want 2", got)
	}
	provider, _ := fresh.Provider("sp-1")
	if provider.Assertions != 3 || provider.Sessions != 3 {
		t.Fatalf("Provider(sp-1) after continuing = %+v, want three assertions and three sessions", provider)
	}
	if _, err := fresh.AcceptAssertion(impl.AssertionRequest{AssertionID: "assertion-1", SubjectID: "s1", ProviderID: "sp-1"}); !errors.Is(err, impl.ErrAssertionReplay) {
		t.Fatalf("AcceptAssertion replay after restore = %v, want ErrAssertionReplay", err)
	}
}

func TestParallelAcceptsForSeparateAssertions(t *testing.T) {
	cfg := testAssertionConfig()
	cfg.MaxSessionsPerSubject = 6
	cache := impl.NewAssertionCache(cfg)
	registerProvider(t, cache, "sp-1")
	const assertions = 6
	var wg sync.WaitGroup
	sessions := make(chan impl.Session, assertions)
	failures := make(chan error, assertions)
	for i := 0; i < assertions; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			session, err := cache.AcceptAssertion(impl.AssertionRequest{
				AssertionID: fmt.Sprintf("assertion-%d", index),
				SubjectID:   fmt.Sprintf("subject-%d", index),
				ProviderID:  "sp-1",
			})
			if err != nil {
				failures <- err
				return
			}
			sessions <- session
		}(i)
	}
	wg.Wait()
	close(sessions)
	close(failures)
	for err := range failures {
		t.Fatalf("parallel AcceptAssertion: %v", err)
	}
	seenSessions := make(map[string]bool)
	seenAssertions := make(map[string]bool)
	for session := range sessions {
		if session.State != impl.SessionActive {
			t.Fatalf("parallel session = %+v, want active", session)
		}
		if seenSessions[session.SessionID] {
			t.Fatalf("duplicate session %s", session.SessionID)
		}
		seenSessions[session.SessionID] = true
		if seenAssertions[session.AssertionID] {
			t.Fatalf("duplicate assertion %s", session.AssertionID)
		}
		seenAssertions[session.AssertionID] = true
	}
	if len(seenSessions) != assertions || len(seenAssertions) != assertions {
		t.Fatalf("collected %d sessions and %d assertions, want %d each", len(seenSessions), len(seenAssertions), assertions)
	}
	if got := cache.AssertionCount(); got != assertions {
		t.Fatalf("AssertionCount() = %d, want %d", got, assertions)
	}
	for i := 0; i < assertions; i++ {
		if got := cache.SessionCount(fmt.Sprintf("subject-%d", i)); got != 1 {
			t.Fatalf("SessionCount(subject-%d) = %d, want 1", i, got)
		}
	}
	stats := cache.Stats()
	if stats.Accepts != assertions || stats.Rejected != 0 || stats.Replays != 0 {
		t.Fatalf("Stats() = %+v, want %d accepts and no rejection", stats, assertions)
	}
}
