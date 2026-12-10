package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-csrf-token-cache"
)

func cacheTestConfig(ttl, maxTokens, perSession, sweep int) impl.Config {
	return impl.Config{
		TokenTTL:      int64(ttl),
		MaxTokens:     maxTokens,
		MaxPerSession: perSession,
		SweepBatch:    sweep,
	}
}

func cacheSession(i int) string {
	return fmt.Sprintf("session-%02d", i)
}

func mustIssueToken(t *testing.T, cache *impl.TokenCache, session string, at int64) impl.TokenGrant {
	t.Helper()
	grant, err := cache.Issue(session, at)
	if err != nil {
		t.Fatalf("Issue(%q, %d) failed: %v", session, at, err)
	}
	return grant
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	cache := impl.NewTokenCache(impl.Config{})
	want := impl.Config{
		TokenTTL:      300,
		MaxTokens:     50000,
		MaxPerSession: 64,
		SweepBatch:    4096,
	}
	if got := cache.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := cache.Capacity(); got != 50000 {
		t.Fatalf("Capacity() = %d, want 50000", got)
	}
	if cache.Sequence() != 0 || cache.LiveCount() != 0 || cache.RetainedCount() != 0 || cache.SessionCount() != 0 {
		t.Fatalf("fresh cache reports sequence %d, live %d, retained %d, sessions %d; want all zero",
			cache.Sequence(), cache.LiveCount(), cache.RetainedCount(), cache.SessionCount())
	}
	if err := cache.Configure(cacheTestConfig(10, 64, 4, 8)); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsZeroTokenTTL(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(10, 64, 4, 8))
	if err := cache.Configure(cacheTestConfig(0, 64, 4, 8)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero TTL) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowLiveTokens(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(10, 8, 4, 4))
	for i := 1; i <= 4; i++ {
		mustIssueToken(t, cache, cacheSession(1), int64(i))
	}
	if err := cache.Configure(cacheTestConfig(10, 3, 4, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below live) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestIssueAssignsSequenceAndExpiry(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(10, 16, 4, 4))
	grant := mustIssueToken(t, cache, cacheSession(1), 100)

	if grant.Session != cacheSession(1) || grant.Sequence != 1 || grant.IssuedAt != 100 || grant.ExpiresAt != 110 || grant.Evicted != 0 {
		t.Fatalf("grant = %+v, want session %q, sequence 1, issue 100, expiry 110, no eviction",
			grant, cacheSession(1))
	}
	if len(grant.Token) != impl.TokenLength || strings.ToLower(grant.Token) != grant.Token {
		t.Fatalf("token = %q, want %d lowercase hexadecimal bytes", grant.Token, impl.TokenLength)
	}

	report, err := cache.SessionReport(cacheSession(1))
	if err != nil {
		t.Fatalf("SessionReport() failed: %v", err)
	}
	if report.Session != cacheSession(1) || report.Issued != 1 || report.Live != 1 {
		t.Fatalf("session report = %+v, want one issued and one live token", report)
	}

	stats := cache.Stats()
	if stats.Issued != 1 || stats.Live != 1 || stats.Sessions != 1 || stats.Sequence != 1 || stats.Capacity != 16 {
		t.Fatalf("stats = %+v, want one issued token in one session of capacity 16", stats)
	}
}

func TestIssueBatchFillsOneSession(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(20, 16, 4, 4))
	grants, err := cache.IssueBatch(cacheSession(2), 3, 50)
	if err != nil {
		t.Fatalf("IssueBatch() failed: %v", err)
	}
	if len(grants) != 3 {
		t.Fatalf("len(grants) = %d, want 3", len(grants))
	}
	for i, grant := range grants {
		if grant.Session != cacheSession(2) || grant.Sequence != uint64(i+1) || grant.IssuedAt != 50 || grant.ExpiresAt != 70 || grant.Evicted != 0 {
			t.Fatalf("grant %d = %+v, want sequence %d, issue 50, expiry 70", i, grant, i+1)
		}
	}
	if got := cache.Sequence(); got != 3 {
		t.Fatalf("Sequence() = %d, want 3", got)
	}
	if got := cache.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() = %d, want 3", got)
	}
	report, err := cache.SessionReport(cacheSession(2))
	if err != nil || report.Issued != 3 || report.Live != 3 {
		t.Fatalf("session report = %+v/%v, want three issued and live tokens", report, err)
	}
}

func TestRedeemSpendsTokenExactlyOnce(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(10, 8, 4, 4))
	grant := mustIssueToken(t, cache, cacheSession(1), 100)

	redeemed, err := cache.Redeem(grant.Token, 105)
	if err != nil {
		t.Fatalf("Redeem() failed: %v", err)
	}
	if redeemed != grant {
		t.Fatalf("Redeem() = %+v, want the issued grant %+v", redeemed, grant)
	}
	status, err := cache.Peek(grant.Token, 106)
	if err != nil {
		t.Fatalf("Peek() failed: %v", err)
	}
	if status.State != impl.TokenSpent || status.Sequence != 1 || status.ExpiresAt != 110 {
		t.Fatalf("status = %+v, want a spent token with sequence 1 and expiry 110", status)
	}
	if _, err := cache.Redeem(grant.Token, 107); !errors.Is(err, impl.ErrTokenSpent) {
		t.Fatalf("Redeem(replayed) = %v, want %v", err, impl.ErrTokenSpent)
	}

	stats := cache.Stats()
	if stats.Issued != 1 || stats.Redeemed != 1 || stats.Replayed != 1 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want one issue, one redemption and one replay", stats)
	}
	if got := cache.RetainedCount(); got != 1 {
		t.Fatalf("RetainedCount() = %d, want the spent shell retained", got)
	}
}

func TestPeekReportsExpiredToken(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(5, 8, 4, 4))
	grant := mustIssueToken(t, cache, cacheSession(3), 10)

	status, err := cache.Peek(grant.Token, 15)
	if err != nil {
		t.Fatalf("Peek() failed: %v", err)
	}
	if status.State != impl.TokenExpired || status.ExpiresAt != 15 || status.Sequence != 1 {
		t.Fatalf("status = %+v, want an expired token with expiry 15", status)
	}
	if _, err := cache.Redeem(grant.Token, 16); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("Redeem(expired) = %v, want %v", err, impl.ErrTokenExpired)
	}
	stats := cache.Stats()
	if stats.Expired != 1 || stats.Live != 0 || stats.Redeemed != 0 {
		t.Fatalf("stats = %+v, want one expiry and no redemption", stats)
	}
}

func TestRevokeSessionCascadesToLiveTokens(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(100, 16, 4, 4))
	first := mustIssueToken(t, cache, cacheSession(1), 10)
	second := mustIssueToken(t, cache, cacheSession(1), 11)
	other := mustIssueToken(t, cache, cacheSession(2), 12)

	revoked, err := cache.RevokeSession(cacheSession(1), 20)
	if err != nil {
		t.Fatalf("RevokeSession() failed: %v", err)
	}
	if revoked != 2 {
		t.Fatalf("RevokeSession() = %d, want 2", revoked)
	}
	if got := cache.LiveCount(); got != 1 {
		t.Fatalf("LiveCount() = %d, want the other session's token", got)
	}
	status, err := cache.Peek(first.Token, 21)
	if err != nil || status.State != impl.TokenRevoked {
		t.Fatalf("status = %+v/%v, want a revoked token", status, err)
	}
	if _, err := cache.Redeem(second.Token, 21); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("Redeem(revoked) = %v, want %v", err, impl.ErrTokenRevoked)
	}
	report, err := cache.SessionReport(cacheSession(1))
	if err != nil || report.Live != 0 || report.Revoked != 2 {
		t.Fatalf("session report = %+v/%v, want no live and two revoked tokens", report, err)
	}
	stats := cache.Stats()
	if stats.Issued != 3 || stats.Revoked != 2 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want three issues, two revocations and one live token", stats)
	}
	if _, err := cache.Redeem(other.Token, 22); err != nil {
		t.Fatalf("Redeem(other session) failed: %v", err)
	}
}

func TestIssueRejectsInvalidSession(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(10, 8, 4, 4))
	cases := []string{
		"",
		strings.Repeat("s", impl.MaxSessionIDBytes+1),
		"bad session",
	}
	for _, session := range cases {
		if _, err := cache.Issue(session, 1); !errors.Is(err, impl.ErrInvalidSession) {
			t.Fatalf("Issue(%q) = %v, want %v", session, err, impl.ErrInvalidSession)
		}
	}
	if _, err := cache.IssueBatch("", 2, 1); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("IssueBatch(invalid session) = %v, want %v", err, impl.ErrInvalidSession)
	}
	stats := cache.Stats()
	if stats.Invalid != 4 || stats.Issued != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want four invalid attempts and no issued token", stats)
	}
}

func TestRedeemRejectsMalformedToken(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(10, 8, 4, 4))
	cases := []string{
		"",
		"abc",
		strings.Repeat("A", impl.TokenLength),
		strings.Repeat("g", impl.TokenLength),
		strings.Repeat("a", impl.TokenLength+1),
	}
	for _, token := range cases {
		if _, err := cache.Redeem(token, 1); !errors.Is(err, impl.ErrInvalidToken) {
			t.Fatalf("Redeem(%q) = %v, want %v", token, err, impl.ErrInvalidToken)
		}
	}
	if _, err := cache.Peek(strings.Repeat("Z", impl.TokenLength), 1); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("Peek(invalid) = %v, want %v", err, impl.ErrInvalidToken)
	}
	stats := cache.Stats()
	if stats.Invalid != uint64(len(cases)+1) || stats.Issued != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want rejected tokens only", stats)
	}
}

func TestRedeemRejectsReplayedToken(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(100, 8, 4, 4))
	grant := mustIssueToken(t, cache, cacheSession(4), 10)
	if _, err := cache.Redeem(grant.Token, 11); err != nil {
		t.Fatalf("first Redeem() failed: %v", err)
	}
	if _, err := cache.Redeem(grant.Token, 12); !errors.Is(err, impl.ErrTokenSpent) {
		t.Fatalf("second Redeem() = %v, want %v", err, impl.ErrTokenSpent)
	}
	status, err := cache.Peek(grant.Token, 13)
	if err != nil || status.State != impl.TokenSpent {
		t.Fatalf("status = %+v/%v, want a spent token", status, err)
	}
	stats := cache.Stats()
	if stats.Redeemed != 1 || stats.Replayed != 1 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want one redemption and one replay", stats)
	}
	if got := cache.RetainedCount(); got != 1 {
		t.Fatalf("RetainedCount() = %d, want the spent shell retained", got)
	}
}

func TestSessionCapEvictsOldestToken(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(100, 10, 2, 4))
	first := mustIssueToken(t, cache, cacheSession(1), 1)
	mustIssueToken(t, cache, cacheSession(1), 2)
	third := mustIssueToken(t, cache, cacheSession(1), 3)

	if third.Sequence != 3 || third.Evicted != 1 {
		t.Fatalf("third grant = %+v, want sequence 3 with one eviction", third)
	}
	if _, err := cache.Redeem(first.Token, 4); !errors.Is(err, impl.ErrTokenEvicted) {
		t.Fatalf("Redeem(evicted) = %v, want %v", err, impl.ErrTokenEvicted)
	}
	if got := cache.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() = %d, want 2", got)
	}
	if got := cache.RetainedCount(); got != 3 {
		t.Fatalf("RetainedCount() = %d, want 3", got)
	}
	report, err := cache.SessionReport(cacheSession(1))
	if err != nil || report.Live != 2 || report.Evicted != 1 || report.Issued != 3 {
		t.Fatalf("session report = %+v/%v, want three issued with one evicted", report, err)
	}
	stats := cache.Stats()
	if stats.Evicted != 1 || stats.Live != 2 || stats.Sequence != 3 {
		t.Fatalf("stats = %+v, want one eviction and two live tokens", stats)
	}
}

func TestGlobalCapEvictsOldestTokenAcrossSessions(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(100, 3, 5, 4))
	oldest := mustIssueToken(t, cache, cacheSession(1), 1)
	mustIssueToken(t, cache, cacheSession(1), 2)
	mustIssueToken(t, cache, cacheSession(2), 3)
	newest := mustIssueToken(t, cache, cacheSession(2), 4)

	if newest.Sequence != 4 || newest.Evicted != 1 {
		t.Fatalf("newest grant = %+v, want sequence 4 with one eviction", newest)
	}
	if _, err := cache.Redeem(oldest.Token, 5); !errors.Is(err, impl.ErrTokenEvicted) {
		t.Fatalf("Redeem(evicted) = %v, want %v", err, impl.ErrTokenEvicted)
	}
	if got := cache.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() = %d, want 3", got)
	}
	firstReport, err := cache.SessionReport(cacheSession(1))
	if err != nil || firstReport.Live != 1 || firstReport.Evicted != 1 {
		t.Fatalf("first session report = %+v/%v, want one live and one evicted", firstReport, err)
	}
	secondReport, err := cache.SessionReport(cacheSession(2))
	if err != nil || secondReport.Live != 2 || secondReport.Evicted != 0 {
		t.Fatalf("second session report = %+v/%v, want two live tokens", secondReport, err)
	}
	stats := cache.Stats()
	if stats.Issued != 4 || stats.Evicted != 1 || stats.Live != 3 {
		t.Fatalf("stats = %+v, want four issues, one eviction and three live", stats)
	}
}

func TestSnapshotRestorePreservesTokensAndSessions(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(100, 16, 4, 4))
	first := mustIssueToken(t, cache, cacheSession(1), 10)
	second := mustIssueToken(t, cache, cacheSession(1), 11)
	third := mustIssueToken(t, cache, cacheSession(2), 12)
	if _, err := cache.Redeem(first.Token, 20); err != nil {
		t.Fatalf("Redeem() before snapshot failed: %v", err)
	}

	snapshot, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustIssueToken(t, cache, cacheSession(1), 30)
	if _, err := cache.Revoke(third.Token, 31); err != nil {
		t.Fatalf("Revoke() after snapshot failed: %v", err)
	}

	if err := cache.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := cache.Sequence(); got != 3 {
		t.Fatalf("Sequence() after restore = %d, want 3", got)
	}
	if got := cache.LiveCount(); got != 2 {
		t.Fatalf("LiveCount() after restore = %d, want 2", got)
	}
	if got := cache.RetainedCount(); got != 3 {
		t.Fatalf("RetainedCount() after restore = %d, want 3", got)
	}
	if got := cache.SessionCount(); got != 2 {
		t.Fatalf("SessionCount() after restore = %d, want 2", got)
	}
	status, err := cache.Peek(first.Token, 40)
	if err != nil || status.State != impl.TokenSpent {
		t.Fatalf("restored first token = %+v/%v, want spent", status, err)
	}
	status, err = cache.Peek(third.Token, 40)
	if err != nil || status.State != impl.TokenLive {
		t.Fatalf("restored third token = %+v/%v, want the post-snapshot revocation gone", status, err)
	}

	redeemed, err := cache.Redeem(second.Token, 40)
	if err != nil {
		t.Fatalf("Redeem() after restore failed: %v", err)
	}
	if redeemed.Sequence != 2 || redeemed.ExpiresAt != 111 {
		t.Fatalf("redeemed = %+v, want sequence 2 and expiry 111", redeemed)
	}
	stats := cache.Stats()
	if stats.Issued != 3 || stats.Redeemed != 2 || stats.Restores != 1 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want the restored counters continued by one redemption", stats)
	}

	if err := cache.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	status, err = cache.Peek(second.Token, 41)
	if err != nil || status.State != impl.TokenSpent {
		t.Fatalf("state after broken restore = %+v/%v, want the previous state kept", status, err)
	}
}

func TestConcurrentDistinctTokensRedeemOnce(t *testing.T) {
	cache := impl.NewTokenCache(cacheTestConfig(100, 64, 8, 8))

	const workers = 32
	grants := make([]impl.TokenGrant, 0, workers)
	for i := 0; i < workers; i++ {
		grants = append(grants, mustIssueToken(t, cache, cacheSession(i/8), int64(i+1)))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := cache.Redeem(grants[i].Token, 50); err != nil {
				errs <- fmt.Errorf("Redeem(%q): %w", grants[i].Token, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent redemptions failed: %v", failed, <-errs)
	}

	stats := cache.Stats()
	if stats.Issued != workers || stats.Redeemed != workers || stats.Live != 0 || stats.Sequence != workers || stats.Sessions != 4 {
		t.Fatalf("stats = %+v, want %d redemptions in four sessions", stats, workers)
	}
	sequences := make(map[uint64]struct{}, workers)
	for _, grant := range grants {
		status, err := cache.Peek(grant.Token, 60)
		if err != nil || status.State != impl.TokenSpent {
			t.Fatalf("status(%q) = %+v/%v, want spent", grant.Token, status, err)
		}
		sequences[grant.Sequence] = struct{}{}
	}
	if len(sequences) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(sequences), workers)
	}
}
