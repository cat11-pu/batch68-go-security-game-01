package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-webauthn-challenge-cache"
)

func challengeTestConfig() impl.Config {
	return impl.Config{
		ChallengeTTL: 300,
		MaxEntries:   64,
		MaxPerUser:   8,
		SweepBatch:   8,
	}
}

func challengeUser(i int) string {
	return fmt.Sprintf("user-%02d", i)
}

func challengeValue(i int) string {
	return fmt.Sprintf("%032x", i)
}

func requireChallengeShape(t *testing.T, value string) {
	t.Helper()
	if len(value) != impl.ChallengeLength {
		t.Fatalf("challenge %q has length %d, want %d", value, len(value), impl.ChallengeLength)
	}
	for _, ch := range value {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			t.Fatalf("challenge %q contains non-lowercase-hexadecimal byte %q", value, ch)
		}
	}
}

func mustIssueChallenge(t *testing.T, cache *impl.ChallengeCache, user string, kind impl.ChallengeKind, at int64) impl.ChallengeGrant {
	t.Helper()
	grant, err := cache.Issue(user, kind, at)
	if err != nil {
		t.Fatalf("Issue(%q, %v, %d) failed: %v", user, kind, at, err)
	}
	return grant
}

func TestConstructorClipsZeroConfig(t *testing.T) {
	cache := impl.NewChallengeCache(impl.Config{})
	want := impl.Config{
		ChallengeTTL: 300,
		MaxEntries:   50000,
		MaxPerUser:   16,
		SweepBatch:   4096,
	}
	if got := cache.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := cache.Capacity(); got != 50000 {
		t.Fatalf("Capacity() = %d, want 50000", got)
	}
	if cache.UserCount() != 0 || cache.CredentialCount() != 0 || cache.LiveChallenges() != 0 || cache.RetainedCount() != 0 || cache.Sequence() != 0 {
		t.Fatalf("fresh cache reports users %d, credentials %d, live %d, retained %d, sequence %d; want all zero",
			cache.UserCount(), cache.CredentialCount(), cache.LiveChallenges(), cache.RetainedCount(), cache.Sequence())
	}
	if err := cache.Configure(challengeTestConfig()); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsOutOfRange(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	cases := []impl.Config{
		{ChallengeTTL: 0, MaxEntries: 8, MaxPerUser: 4, SweepBatch: 4},
		{ChallengeTTL: impl.MaxChallengeTTL + 1, MaxEntries: 8, MaxPerUser: 4, SweepBatch: 4},
		{ChallengeTTL: 30, MaxEntries: 0, MaxPerUser: 4, SweepBatch: 4},
		{ChallengeTTL: 30, MaxEntries: 8, MaxPerUser: 0, SweepBatch: 4},
		{ChallengeTTL: 30, MaxEntries: 8, MaxPerUser: 4, SweepBatch: 0},
	}
	for _, cfg := range cases {
		if err := cache.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) = %v, want %v", cfg, err, impl.ErrBadConfig)
		}
	}
}

func TestConfigureRejectsCeilingBelowUsage(t *testing.T) {
	cfg := challengeTestConfig()
	cfg.MaxEntries = 8
	cfg.MaxPerUser = 8
	cache := impl.NewChallengeCache(cfg)
	for i := 0; i < 4; i++ {
		mustIssueChallenge(t, cache, "alice", impl.KindRegister, int64(100+i))
	}
	cfg.MaxEntries = 3
	cfg.MaxPerUser = 3
	if err := cache.Configure(cfg); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below usage) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestIssueBindsUserAndKind(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	grant := mustIssueChallenge(t, cache, "alice", impl.KindRegister, 100)

	requireChallengeShape(t, grant.Challenge)
	if grant.User != "alice" || grant.Kind != impl.KindRegister {
		t.Fatalf("grant = %+v, want alice with a register ceremony", grant)
	}
	if grant.Sequence != 1 || grant.IssuedAt != 100 || grant.ExpiresAt != 400 || grant.Evicted != 0 {
		t.Fatalf("grant = %+v, want sequence 1, issue 100, expiry 400, no eviction", grant)
	}

	history, err := cache.ChallengeHistory("alice", 4, 110)
	if err != nil {
		t.Fatalf("ChallengeHistory() failed: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("len(history) = %d, want 1", len(history))
	}
	if history[0].Challenge != grant.Challenge || history[0].State != impl.ChallengeLive || history[0].Kind != impl.KindRegister {
		t.Fatalf("history[0] = %+v, want the live register challenge", history[0])
	}
	stats := cache.Stats()
	if stats.Issued != 1 || stats.LiveChallenges != 1 || stats.Users != 1 || stats.Sequence != 1 || stats.Capacity != 64 {
		t.Fatalf("stats = %+v, want one live challenge from one user", stats)
	}
}

func TestRedeemRegisterConsumesChallengeAndAddsCredential(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	grant := mustIssueChallenge(t, cache, "alice", impl.KindRegister, 100)
	credential := challengeValue(1)

	result, err := cache.Redeem(grant.Challenge, credential, 0, 110)
	if err != nil {
		t.Fatalf("Redeem(register) failed: %v", err)
	}
	if !result.Registered || result.SignCount != 0 || result.User != "alice" || result.Kind != impl.KindRegister || result.Sequence != 1 {
		t.Fatalf("Redeem() = %+v, want a registered credential for alice with sequence 1", result)
	}
	status, err := cache.Peek(grant.Challenge, 120)
	if err != nil {
		t.Fatalf("Peek() failed: %v", err)
	}
	if status.State != impl.ChallengeRedeemed {
		t.Fatalf("Peek() state = %v, want %v", status.State, impl.ChallengeRedeemed)
	}
	record, err := cache.Credential(credential)
	if err != nil {
		t.Fatalf("Credential() failed: %v", err)
	}
	if record.User != "alice" || record.SignCount != 0 || record.RegisteredAt != 110 || record.Retired {
		t.Fatalf("credential = %+v, want a live alice credential registered at 110", record)
	}
	stamp, err := cache.UserStamp("alice")
	if err != nil {
		t.Fatalf("UserStamp() failed: %v", err)
	}
	if stamp.Live != 0 || stamp.Redeemed != 1 || stamp.Credentials != 1 || stamp.Retained != 1 {
		t.Fatalf("UserStamp() = %+v, want one redeemed challenge and one credential", stamp)
	}
	if _, err := cache.Redeem(grant.Challenge, challengeValue(2), 0, 130); !errors.Is(err, impl.ErrChallengeRedeemed) {
		t.Fatalf("Redeem(replayed) = %v, want %v", err, impl.ErrChallengeRedeemed)
	}
	stats := cache.Stats()
	if stats.Redeemed != 1 || stats.Replayed != 1 || stats.Registered != 1 || stats.LiveChallenges != 0 {
		t.Fatalf("stats = %+v, want one redemption, one replay and one registration", stats)
	}
}

func TestRedeemAuthenticateUpdatesCounter(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	credential := challengeValue(2)
	if _, err := cache.RegisterCredential("alice", credential, 5, 100); err != nil {
		t.Fatalf("RegisterCredential() failed: %v", err)
	}
	grant := mustIssueChallenge(t, cache, "alice", impl.KindAuthenticate, 200)

	result, err := cache.Redeem(grant.Challenge, credential, 6, 210)
	if err != nil {
		t.Fatalf("Redeem(authenticate) failed: %v", err)
	}
	if result.Registered || result.SignCount != 6 || result.User != "alice" || result.Kind != impl.KindAuthenticate {
		t.Fatalf("Redeem() = %+v, want an authenticated credential with counter 6", result)
	}
	record, err := cache.Credential(credential)
	if err != nil {
		t.Fatalf("Credential() failed: %v", err)
	}
	if record.SignCount != 6 || record.LastUsedAt != 210 || record.Retired {
		t.Fatalf("credential = %+v, want counter 6 last used 210", record)
	}
	stats := cache.Stats()
	if stats.Redeemed != 1 || stats.Registered != 1 || stats.LiveChallenges != 0 {
		t.Fatalf("stats = %+v, want one redemption of one authenticated challenge", stats)
	}
}

func TestRevokeUserCascadesLiveChallenges(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	first := mustIssueChallenge(t, cache, "alice", impl.KindRegister, 100)
	second := mustIssueChallenge(t, cache, "alice", impl.KindAuthenticate, 110)
	mustIssueChallenge(t, cache, "bob", impl.KindRegister, 120)

	revoked, err := cache.RevokeUser("alice", 130)
	if err != nil {
		t.Fatalf("RevokeUser() failed: %v", err)
	}
	if revoked != 2 {
		t.Fatalf("RevokeUser() = %d, want 2", revoked)
	}
	if got := cache.LiveChallenges(); got != 1 {
		t.Fatalf("LiveChallenges() = %d, want the other user's challenge", got)
	}
	status, err := cache.Peek(first.Challenge, 140)
	if err != nil {
		t.Fatalf("Peek() failed: %v", err)
	}
	if status.State != impl.ChallengeRevoked {
		t.Fatalf("Peek() state = %v, want %v", status.State, impl.ChallengeRevoked)
	}
	if _, err := cache.Redeem(second.Challenge, challengeValue(3), 0, 140); !errors.Is(err, impl.ErrChallengeRevoked) {
		t.Fatalf("Redeem(revoked) = %v, want %v", err, impl.ErrChallengeRevoked)
	}
	stamp, err := cache.UserStamp("alice")
	if err != nil || stamp.Live != 0 || stamp.Revoked != 2 {
		t.Fatalf("UserStamp() = %+v/%v, want two revoked challenges", stamp, err)
	}
	stats := cache.Stats()
	if stats.Issued != 3 || stats.Revoked != 2 || stats.LiveChallenges != 1 {
		t.Fatalf("stats = %+v, want three issued and two revoked challenges", stats)
	}
}

func TestRetireCredentialBlocksAuthentication(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	credential := challengeValue(4)
	if _, err := cache.RegisterCredential("alice", credential, 0, 100); err != nil {
		t.Fatalf("RegisterCredential() failed: %v", err)
	}
	retired, err := cache.RetireCredential(credential, 110)
	if err != nil {
		t.Fatalf("RetireCredential() failed: %v", err)
	}
	if !retired.Retired {
		t.Fatalf("RetireCredential() = %+v, want the record retired", retired)
	}
	grant := mustIssueChallenge(t, cache, "alice", impl.KindAuthenticate, 120)
	if _, err := cache.Redeem(grant.Challenge, credential, 1, 130); !errors.Is(err, impl.ErrCredentialRetired) {
		t.Fatalf("Redeem(retired credential) = %v, want %v", err, impl.ErrCredentialRetired)
	}
	if got := cache.LiveChallenges(); got != 1 {
		t.Fatalf("LiveChallenges() = %d, want the challenge left live", got)
	}
	stats := cache.Stats()
	if stats.Registered != 1 || stats.Retired != 1 || stats.Redeemed != 0 {
		t.Fatalf("stats = %+v, want one registration, one retirement and no redemption", stats)
	}
}

func TestIssueRejectsInvalidUser(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	cases := []string{
		"",
		strings.Repeat("u", impl.MaxUserIDBytes+1),
		"bad user",
		"user/name",
	}
	for _, user := range cases {
		if _, err := cache.Issue(user, impl.KindRegister, 0); !errors.Is(err, impl.ErrInvalidUser) {
			t.Fatalf("Issue(%q) = %v, want %v", user, err, impl.ErrInvalidUser)
		}
	}
	if _, err := cache.IssueBatch("ok-1", impl.KindRegister, 0, 0); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("IssueBatch(zero count) = %v, want %v", err, impl.ErrInvalidCount)
	}
	stats := cache.Stats()
	if stats.Invalid != uint64(len(cases)+1) || stats.Issued != 0 || stats.Users != 0 {
		t.Fatalf("stats = %+v, want rejected identifiers only", stats)
	}
}

func TestRedeemRejectsMalformedChallengeAndCredential(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	badChallenges := []string{
		"",
		"abc",
		strings.Repeat("A", impl.ChallengeLength),
		strings.Repeat("g", impl.ChallengeLength),
		strings.Repeat("a", impl.ChallengeLength+1),
	}
	for _, challenge := range badChallenges {
		if _, err := cache.Redeem(challenge, challengeValue(5), 0, 0); !errors.Is(err, impl.ErrInvalidChallenge) {
			t.Fatalf("Redeem(%q) = %v, want %v", challenge, err, impl.ErrInvalidChallenge)
		}
	}
	if _, err := cache.Redeem(challengeValue(9999), challengeValue(5), 0, 0); !errors.Is(err, impl.ErrChallengeUnknown) {
		t.Fatalf("Redeem(unknown) = %v, want %v", err, impl.ErrChallengeUnknown)
	}
	grant := mustIssueChallenge(t, cache, "alice", impl.KindRegister, 100)
	if _, err := cache.Redeem(grant.Challenge, "bad", 0, 110); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("Redeem(bad credential) = %v, want %v", err, impl.ErrInvalidCredential)
	}
	status, err := cache.Peek(grant.Challenge, 120)
	if err != nil || status.State != impl.ChallengeLive {
		t.Fatalf("Peek() = %+v/%v, want the challenge left live", status, err)
	}
	stats := cache.Stats()
	if stats.Invalid != uint64(len(badChallenges)+1) || stats.Redeemed != 0 {
		t.Fatalf("stats = %+v, want five invalid attempts and no redemption", stats)
	}
}

func TestRegisterCredentialRejectsDuplicate(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	credential := challengeValue(6)
	if _, err := cache.RegisterCredential("alice", credential, 0, 100); err != nil {
		t.Fatalf("RegisterCredential() failed: %v", err)
	}
	if _, err := cache.RegisterCredential("bob", credential, 0, 110); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("RegisterCredential(duplicate) = %v, want %v", err, impl.ErrCredentialExists)
	}
	if _, err := cache.RegisterCredential("alice", "bad", 0, 110); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("RegisterCredential(malformed) = %v, want %v", err, impl.ErrInvalidCredential)
	}
	if got := cache.CredentialCount(); got != 1 {
		t.Fatalf("CredentialCount() = %d, want 1", got)
	}
	stats := cache.Stats()
	if stats.Registered != 1 || stats.Invalid != 1 {
		t.Fatalf("stats = %+v, want one registration and one invalid attempt", stats)
	}
}

func TestPerUserBudgetSharedByChallengesAndCredentials(t *testing.T) {
	cfg := challengeTestConfig()
	cfg.MaxEntries = 16
	cfg.MaxPerUser = 2
	cache := impl.NewChallengeCache(cfg)
	mustIssueChallenge(t, cache, "alice", impl.KindRegister, 100)
	if _, err := cache.RegisterCredential("alice", challengeValue(7), 0, 110); err != nil {
		t.Fatalf("RegisterCredential() failed: %v", err)
	}
	if _, err := cache.Issue("alice", impl.KindAuthenticate, 120); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("Issue(over per-user budget) = %v, want %v", err, impl.ErrBudgetExhausted)
	}
	if got := cache.LiveChallenges(); got != 1 {
		t.Fatalf("LiveChallenges() = %d, want 1", got)
	}
	if got := cache.CredentialCount(); got != 1 {
		t.Fatalf("CredentialCount() = %d, want 1", got)
	}
	stats := cache.Stats()
	if stats.Issued != 1 || stats.Registered != 1 || stats.Capacity != 16 {
		t.Fatalf("stats = %+v, want one challenge and one credential against capacity 16", stats)
	}
}

func TestChallengeCeilingRejectsSurplus(t *testing.T) {
	cfg := challengeTestConfig()
	cfg.MaxEntries = 4
	cfg.MaxPerUser = 8
	cache := impl.NewChallengeCache(cfg)
	for i := 0; i < 2; i++ {
		mustIssueChallenge(t, cache, "alice", impl.KindRegister, int64(100+i))
		mustIssueChallenge(t, cache, "bob", impl.KindRegister, int64(200+i))
	}
	if _, err := cache.Issue("carol", impl.KindRegister, 300); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("Issue(over cache ceiling) = %v, want %v", err, impl.ErrBudgetExhausted)
	}
	if got := cache.LiveChallenges(); got != 4 {
		t.Fatalf("LiveChallenges() = %d, want 4", got)
	}
	if got := cache.UserCount(); got != 2 {
		t.Fatalf("UserCount() = %d, want 2", got)
	}
	stats := cache.Stats()
	if stats.Issued != 4 || stats.Capacity != 4 {
		t.Fatalf("stats = %+v, want four issued challenges against capacity 4", stats)
	}
}

func TestSnapshotRestorePreservesChallengesAndCredentials(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	register := mustIssueChallenge(t, cache, "alice", impl.KindRegister, 100)
	credential := challengeValue(8)
	if _, err := cache.Redeem(register.Challenge, credential, 0, 110); err != nil {
		t.Fatalf("Redeem(register) failed: %v", err)
	}
	authenticate := mustIssueChallenge(t, cache, "alice", impl.KindAuthenticate, 200)

	snapshot, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	if _, err := cache.Revoke(authenticate.Challenge, 210); err != nil {
		t.Fatalf("Revoke() after snapshot failed: %v", err)
	}
	if _, err := cache.RegisterCredential("alice", challengeValue(9), 0, 220); err != nil {
		t.Fatalf("RegisterCredential() after snapshot failed: %v", err)
	}
	mustIssueChallenge(t, cache, "bob", impl.KindRegister, 230)

	if err := cache.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := cache.Sequence(); got != 2 {
		t.Fatalf("Sequence() after restore = %d, want 2", got)
	}
	if got := cache.UserCount(); got != 1 {
		t.Fatalf("UserCount() after restore = %d, want 1", got)
	}
	if got := cache.LiveChallenges(); got != 1 {
		t.Fatalf("LiveChallenges() after restore = %d, want 1", got)
	}
	if got := cache.CredentialCount(); got != 1 {
		t.Fatalf("CredentialCount() after restore = %d, want 1", got)
	}
	status, err := cache.Peek(register.Challenge, 250)
	if err != nil || status.State != impl.ChallengeRedeemed {
		t.Fatalf("Peek(restored register) = %+v/%v, want redeemed", status, err)
	}
	result, err := cache.Redeem(authenticate.Challenge, credential, 1, 260)
	if err != nil {
		t.Fatalf("Redeem(authenticate) after restore failed: %v", err)
	}
	if result.Registered || result.SignCount != 1 {
		t.Fatalf("Redeem() = %+v, want counter 1 on the existing credential", result)
	}
	stats := cache.Stats()
	if stats.Redeemed != 2 || stats.Restores != 1 || stats.LiveChallenges != 0 {
		t.Fatalf("stats = %+v, want restored counters continued by one redemption", stats)
	}

	if err := cache.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := cache.Sequence(); got != 2 {
		t.Fatalf("Sequence() after broken restore = %d, want 2", got)
	}
}

func TestConcurrentDistinctChallengesRedeemOnce(t *testing.T) {
	cache := impl.NewChallengeCache(challengeTestConfig())
	const workers = 32
	grants := make([]impl.ChallengeGrant, 0, workers)
	for i := 0; i < workers; i++ {
		grants = append(grants, mustIssueChallenge(t, cache, challengeUser(i), impl.KindRegister, 100))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := cache.Redeem(grants[i].Challenge, challengeValue(i), 0, 200); err != nil {
				errs <- fmt.Errorf("Redeem(%q): %w", grants[i].Challenge, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent redemptions failed: %v", failed, <-errs)
	}

	stats := cache.Stats()
	if stats.Issued != workers || stats.Redeemed != workers || stats.Registered != workers || stats.LiveChallenges != 0 || stats.Sequence != workers {
		t.Fatalf("stats = %+v, want %d redemptions", stats, workers)
	}
	if got := cache.CredentialCount(); got != workers {
		t.Fatalf("CredentialCount() = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		status, err := cache.Peek(grants[i].Challenge, 300)
		if err != nil || status.State != impl.ChallengeRedeemed {
			t.Fatalf("Peek(%q) = %+v/%v, want redeemed", grants[i].Challenge, status, err)
		}
	}
}
