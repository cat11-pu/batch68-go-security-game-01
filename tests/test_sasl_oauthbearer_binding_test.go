package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-18"
)

var oauthNow = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type fakeResolver struct {
	facts map[string]impl.TokenFacts
	calls int
}

func (f *fakeResolver) Resolve(token string) (impl.TokenFacts, error) {
	f.calls++
	facts, ok := f.facts[token]
	if !ok {
		return impl.TokenFacts{}, errors.New("unknown token")
	}
	return facts, nil
}

func (f *fakeResolver) register(token string, facts impl.TokenFacts) {
	if f.facts == nil {
		f.facts = map[string]impl.TokenFacts{}
	}
	f.facts[token] = facts
}

func defaultOauthConfig() impl.OauthConfig {
	return impl.OauthConfig{
		AllowedIssuers:  []string{"issuer.example"},
		MaxTokenBytes:   64,
		MaxHostBytes:    24,
		MaxCacheEntries: 8,
		MaxChallenges:   3,
		MaxClockSkew:    30 * time.Second,
		DefaultPorts:    map[string]int{"kafka": 9092, "https": 443},
	}
}

func newOauthBinding(t *testing.T) (*impl.SaslOauthbearerBinding, *fakeResolver) {
	t.Helper()
	resolver := &fakeResolver{}
	svc := impl.NewSaslOauthbearerBinding(defaultOauthConfig(), resolver)
	svc.SetNow(oauthNow)
	return svc, resolver
}

func oauthFacts(subject string, scopes ...string) impl.TokenFacts {
	return impl.TokenFacts{
		Issuer:    "issuer.example",
		Subject:   subject,
		Audience:  []string{"kafka://broker.example:9092"},
		Scopes:    scopes,
		ExpiresAt: oauthNow.Add(5 * time.Minute),
	}
}

func oauthInitialResponse(token string) impl.InitialResponse {
	return impl.InitialResponse{
		AuthzID: "alice",
		Host:    "broker.example",
		Port:    9092,
		Scheme:  "kafka",
		Token:   token,
		Scopes:  []string{"read"},
	}
}

func TestBeginRegistersConnection(t *testing.T) {
	svc, _ := newOauthBinding(t)
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	outcome, ok := svc.Outcome("conn-1")
	if !ok || outcome.State != impl.AuthUnauthenticated || outcome.ConnID != "conn-1" {
		t.Fatalf("outcome = %+v/%v, want unauthenticated conn-1", outcome, ok)
	}
	if err := svc.Begin("conn-1"); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate Begin error = %v, want ErrConnExists", err)
	}
	if err := svc.Begin(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	if stats := svc.Stats(); stats.Begun != 1 {
		t.Fatalf("begun counter = %d, want 1", stats.Begun)
	}
}

func TestChallengeIssuesUniformErrorBytes(t *testing.T) {
	svc, _ := newOauthBinding(t)
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	challenge, err := svc.Challenge("conn-1")
	if err != nil {
		t.Fatalf("Challenge failed: %v", err)
	}
	if len(challenge) == 0 {
		t.Fatal("Challenge returned an empty payload")
	}
	outcome, _ := svc.Outcome("conn-1")
	if outcome.State != impl.AuthChallenged {
		t.Fatalf("state after challenge = %v, want challenged", outcome.State)
	}
	if stats := svc.Stats(); stats.Challenges != 1 {
		t.Fatalf("challenge counter = %d, want 1", stats.Challenges)
	}
	if _, err := svc.Challenge("conn-missing"); !errors.Is(err, impl.ErrConnUnknown) {
		t.Fatalf("challenge of unknown connection error = %v, want ErrConnUnknown", err)
	}
}

func TestSubmitInitialBindsIdentity(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	outcome, err := svc.SubmitInitial("conn-1", oauthInitialResponse("token-alice"))
	if err != nil {
		t.Fatalf("SubmitInitial failed: %v", err)
	}
	if outcome.State != impl.AuthBound {
		t.Fatalf("outcome = %+v, want a bound identity", outcome)
	}
	if outcome.AuthzID != "alice" || outcome.Subject != "alice" {
		t.Fatalf("outcome identities = %q/%q, want alice/alice", outcome.AuthzID, outcome.Subject)
	}
	stored, ok := svc.Outcome("conn-1")
	if !ok || stored.State != impl.AuthBound {
		t.Fatalf("stored outcome = %+v/%v, want bound", stored, ok)
	}
	if stats := svc.Stats(); stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one accepted connection", stats)
	}
}

func TestSubmitInitialRejectsOversizedToken(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	resp := oauthInitialResponse(strings.Repeat("t", 128))
	if _, err := svc.SubmitInitial("conn-1", resp); !errors.Is(err, impl.ErrTokenTooLarge) {
		t.Fatalf("oversized token error = %v, want ErrTokenTooLarge", err)
	}
	if resolver.calls != 0 {
		t.Fatalf("resolver called %d times for an oversized token, want 0", resolver.calls)
	}
	if stats := svc.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected counter = %d, want 1", stats.Rejected)
	}
}

func TestSubmitInitialRejectsLongHost(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	resp := oauthInitialResponse("token-alice")
	resp.Host = strings.Repeat("h", 40)
	if _, err := svc.SubmitInitial("conn-1", resp); !errors.Is(err, impl.ErrHostTooLong) {
		t.Fatalf("long host error = %v, want ErrHostTooLong", err)
	}
}

func TestSubmitInitialRejectsUnknownIssuer(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	facts := oauthFacts("alice", "read")
	facts.Issuer = "other.example"
	resolver.register("token-alice", facts)
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := svc.SubmitInitial("conn-1", oauthInitialResponse("token-alice")); !errors.Is(err, impl.ErrIssuerNotAllowed) {
		t.Fatalf("issuer error = %v, want ErrIssuerNotAllowed", err)
	}
}

func TestSubmitInitialRejectsExpiredToken(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	facts := oauthFacts("alice", "read")
	facts.ExpiresAt = oauthNow.Add(-time.Minute)
	resolver.register("token-alice", facts)
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := svc.SubmitInitial("conn-1", oauthInitialResponse("token-alice")); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("expired token error = %v, want ErrTokenExpired", err)
	}
}

func TestSubmitInitialRejectsMissingScope(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	resp := oauthInitialResponse("token-alice")
	resp.Scopes = []string{"read", "write"}
	if _, err := svc.SubmitInitial("conn-1", resp); !errors.Is(err, impl.ErrScopeMissing) {
		t.Fatalf("missing scope error = %v, want ErrScopeMissing", err)
	}
}

func TestNormalizeAudienceDefaultsPort(t *testing.T) {
	svc, _ := newOauthBinding(t)
	normalized, err := svc.NormalizeAudience("kafka", "BROKER.example", 0)
	if err != nil {
		t.Fatalf("NormalizeAudience failed: %v", err)
	}
	if normalized != "kafka://broker.example:9092" {
		t.Fatalf("normalized audience = %q, want kafka://broker.example:9092", normalized)
	}
	explicit, err := svc.NormalizeAudience("https", "api.example", 8443)
	if err != nil {
		t.Fatalf("NormalizeAudience failed: %v", err)
	}
	if explicit != "https://api.example:8443" {
		t.Fatalf("explicit audience = %q, want https://api.example:8443", explicit)
	}
	if _, err := svc.NormalizeAudience("kafka", "", 9092); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank host error = %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.NormalizeAudience("kafka", "broker.example", 70000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of range port error = %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.NormalizeAudience("unknown", "broker.example", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown scheme without port error = %v, want ErrInvalidRequest", err)
	}
}

func TestMappingRegistrationAndScopeRules(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	if err := svc.RegisterMapping("", "svc-account", []string{"read"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank mapping error = %v, want ErrInvalidRequest", err)
	}
	if err := svc.RegisterMapping("alice", "svc-account", []string{"read"}); err != nil {
		t.Fatalf("RegisterMapping failed: %v", err)
	}
	if err := svc.RegisterMapping("alice", "other-account", []string{"read"}); !errors.Is(err, impl.ErrMappingConflict) {
		t.Fatalf("conflicting mapping error = %v, want ErrMappingConflict", err)
	}
	resolver.register("token-alice", oauthFacts("svc-account", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	outcome, err := svc.SubmitInitial("conn-1", oauthInitialResponse("token-alice"))
	if err != nil {
		t.Fatalf("mapped SubmitInitial failed: %v", err)
	}
	if outcome.AuthzID != "alice" || outcome.Subject != "svc-account" {
		t.Fatalf("mapped identities = %q/%q, want alice/svc-account", outcome.AuthzID, outcome.Subject)
	}
	if err := svc.RegisterMapping("bob", "svc-account", []string{"read", "write"}); err != nil {
		t.Fatalf("RegisterMapping failed: %v", err)
	}
	if err := svc.Begin("conn-2"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	resp := oauthInitialResponse("token-alice")
	resp.AuthzID = "bob"
	if _, err := svc.SubmitInitial("conn-2", resp); !errors.Is(err, impl.ErrMappingScope) {
		t.Fatalf("mapping scope error = %v, want ErrMappingScope", err)
	}
}

func TestIntrospectionCacheServesRepeatedToken(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	for _, connID := range []string{"conn-1", "conn-2"} {
		if err := svc.Begin(connID); err != nil {
			t.Fatalf("Begin failed: %v", err)
		}
		if _, err := svc.SubmitInitial(connID, oauthInitialResponse("token-alice")); err != nil {
			t.Fatalf("SubmitInitial on %s failed: %v", connID, err)
		}
	}
	if resolver.calls != 1 {
		t.Fatalf("resolver calls = %d, want 1", resolver.calls)
	}
	stats := svc.CacheStats()
	if stats.Hits != 1 || stats.Positive != 1 || stats.Misses != 1 {
		t.Fatalf("cache stats = %+v, want one miss and one hit", stats)
	}
}

func TestInvalidateCacheForcesFreshIntrospection(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := svc.SubmitInitial("conn-1", oauthInitialResponse("token-alice")); err != nil {
		t.Fatalf("SubmitInitial failed: %v", err)
	}
	if err := svc.InvalidateCache(); err != nil {
		t.Fatalf("InvalidateCache failed: %v", err)
	}
	if err := svc.Begin("conn-2"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := svc.SubmitInitial("conn-2", oauthInitialResponse("token-alice")); err != nil {
		t.Fatalf("SubmitInitial after invalidation failed: %v", err)
	}
	if resolver.calls != 2 {
		t.Fatalf("resolver calls = %d, want 2", resolver.calls)
	}
	if stats := svc.CacheStats(); stats.Hits != 0 || stats.Misses != 2 {
		t.Fatalf("cache stats = %+v, want two misses", stats)
	}
}

func TestChallengeBudgetExhausts(t *testing.T) {
	cfg := defaultOauthConfig()
	cfg.MaxChallenges = 2
	resolver := &fakeResolver{}
	svc := impl.NewSaslOauthbearerBinding(cfg, resolver)
	svc.SetNow(oauthNow)
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := svc.Challenge("conn-1"); err != nil {
			t.Fatalf("challenge %d failed: %v", i+1, err)
		}
	}
	if _, err := svc.Challenge("conn-1"); !errors.Is(err, impl.ErrChallengeBudget) {
		t.Fatalf("challenge above the budget error = %v, want ErrChallengeBudget", err)
	}
	if stats := svc.Stats(); stats.Challenges != 2 {
		t.Fatalf("issued challenges = %d, want 2", stats.Challenges)
	}
}

func TestEmptyResponseTerminatesConnection(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := svc.Challenge("conn-1"); err != nil {
		t.Fatalf("Challenge failed: %v", err)
	}
	if err := svc.EmptyResponse("conn-1"); err != nil {
		t.Fatalf("EmptyResponse failed: %v", err)
	}
	outcome, ok := svc.Outcome("conn-1")
	if !ok || outcome.State != impl.AuthTerminated {
		t.Fatalf("state after empty response = %+v/%v, want terminated", outcome, ok)
	}
	if _, err := svc.SubmitInitial("conn-1", oauthInitialResponse("token-alice")); !errors.Is(err, impl.ErrConnTerminated) {
		t.Fatalf("submit after termination error = %v, want ErrConnTerminated", err)
	}
	if stats := svc.Stats(); stats.Terminated != 1 {
		t.Fatalf("terminated counter = %d, want 1", stats.Terminated)
	}
}

func TestSnapshotRestoreKeepsBindings(t *testing.T) {
	svc, resolver := newOauthBinding(t)
	resolver.register("token-alice", oauthFacts("alice", "read"))
	if err := svc.Begin("conn-1"); err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if _, err := svc.SubmitInitial("conn-1", oauthInitialResponse("token-alice")); err != nil {
		t.Fatalf("SubmitInitial failed: %v", err)
	}
	data, err := svc.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSaslOauthbearerBinding(impl.OauthConfig{}, resolver)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	outcome, ok := restored.Outcome("conn-1")
	if !ok || outcome.State != impl.AuthBound || outcome.AuthzID != "alice" {
		t.Fatalf("restored outcome = %+v/%v, want bound alice", outcome, ok)
	}
	if err := restored.Begin("conn-2"); err != nil {
		t.Fatalf("Begin after restore failed: %v", err)
	}
	if _, err := restored.SubmitInitial("conn-2", oauthInitialResponse("token-alice")); err != nil {
		t.Fatalf("SubmitInitial after restore failed: %v", err)
	}
	if stats := restored.CacheStats(); stats.Hits != 1 {
		t.Fatalf("cache hits after restore = %d, want 1", stats.Hits)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Outcome("conn-1"); !ok {
		t.Fatal("rejected restore discarded the existing connections")
	}
}
