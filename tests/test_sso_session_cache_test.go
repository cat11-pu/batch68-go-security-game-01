package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-sso-session-cache"
)

func testSessionConfig() impl.Config {
	return impl.Config{
		MaxSessions: 8,
		SessionTTL:  100,
		MaxRenew:    3,
		BatchLimit:  8,
		MaxRetained: 8,
		ByteBudget:  4096,
	}
}

func startSession(t *testing.T, cache *impl.SSOSessionCache, session, subject string, at uint64) {
	t.Helper()
	if err := cache.Start(session, subject, at); err != nil {
		t.Fatalf("Start(%q, %q, %d) failed: %v", session, subject, at, err)
	}
}

func renewSession(t *testing.T, cache *impl.SSOSessionCache, session string, at uint64) impl.RenewVerdict {
	t.Helper()
	verdict, err := cache.Renew(session, at)
	if err != nil {
		t.Fatalf("Renew(%q, %d) failed: %v", session, at, err)
	}
	return verdict
}

func TestSessionCacheRejectsInvalidConfiguration(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	zeroSessions := testSessionConfig()
	zeroSessions.MaxSessions = 0
	if err := cache.Configure(zeroSessions); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero session limit error = %v, want ErrInvalidArgument", err)
	}
	zeroTTL := testSessionConfig()
	zeroTTL.SessionTTL = 0
	if err := cache.Configure(zeroTTL); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero session window error = %v, want ErrInvalidArgument", err)
	}
	zeroRenew := testSessionConfig()
	zeroRenew.MaxRenew = 0
	if err := cache.Configure(zeroRenew); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero renewal budget error = %v, want ErrInvalidArgument", err)
	}
	good := testSessionConfig()
	good.MaxRenew = 4
	if err := cache.Configure(good); err != nil {
		t.Fatalf("Configure(good) failed: %v", err)
	}
	if cfg := cache.Config(); cfg.MaxRenew != 4 {
		t.Fatalf("renewal budget = %d, want 4", cfg.MaxRenew)
	}
}

func TestSessionCacheReportsConfiguredBounds(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	cfg := cache.Config()
	if cfg.MaxSessions != 8 || cfg.SessionTTL != 100 || cfg.MaxRenew != 3 {
		t.Fatalf("config bounds = %+v, want 8 sessions, 100 ticks and 3 renewals", cfg)
	}
	if cfg.BatchLimit != 8 || cfg.MaxRetained != 8 || cfg.ByteBudget != 4096 {
		t.Fatalf("config limits = %+v, want 8/8/4096", cfg)
	}
	if budget := cache.ByteLimit(); budget != 4096 {
		t.Fatalf("byte limit = %d, want 4096", budget)
	}
	if generation := cache.Generation(); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	if sessions := cache.Sessions(); len(sessions) != 0 {
		t.Fatalf("sessions = %v, want none", sessions)
	}
	if live := cache.Live(); live != 0 {
		t.Fatalf("live sessions = %d, want 0", live)
	}
	stats := cache.Stats()
	if stats.Sessions != 0 || stats.Started != 0 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want zero activity", stats)
	}
	if err := cache.ResizeBudget(8192); err != nil {
		t.Fatalf("ResizeBudget(8192) failed: %v", err)
	}
	if budget := cache.ByteLimit(); budget != 8192 {
		t.Fatalf("byte limit after resize = %d, want 8192", budget)
	}
}

func TestSessionCacheRejectsNonPositiveBudget(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	if err := cache.ResizeBudget(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero budget error = %v, want ErrInvalidArgument", err)
	}
	if err := cache.ResizeBudget(-8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative budget error = %v, want ErrInvalidArgument", err)
	}
	if err := cache.ResizeBudget(2048); err != nil {
		t.Fatalf("ResizeBudget(2048) failed: %v", err)
	}
	if budget := cache.ByteLimit(); budget != 2048 {
		t.Fatalf("byte limit = %d, want 2048", budget)
	}
	if bytes := cache.ResidentBytes(); bytes != 0 {
		t.Fatalf("resident bytes = %d, want 0", bytes)
	}
}

func TestSessionCacheStartRejectsEmptyAndRepeat(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	if err := cache.Start("", "subject-a", 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty session error = %v, want ErrInvalidArgument", err)
	}
	if err := cache.Start("session-a", "", 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty subject error = %v, want ErrInvalidArgument", err)
	}
	startSession(t, cache, "session-a", "subject-a", 10)
	if err := cache.Start("session-a", "subject-b", 11); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("repeat session error = %v, want ErrSessionExists", err)
	}
	sessions := cache.Sessions()
	if len(sessions) != 1 || sessions[0] != "session-a" {
		t.Fatalf("sessions = %v, want exactly session-a", sessions)
	}
	if subject, ok := cache.SubjectOf("session-a"); !ok || subject != "subject-a" {
		t.Fatalf("subject = %q/%v, want subject-a", subject, ok)
	}
	if live := cache.Live(); live != 1 {
		t.Fatalf("live sessions = %d, want 1", live)
	}
	if stats := cache.Stats(); stats.Started != 1 || stats.Sessions != 1 {
		t.Fatalf("stats = %+v, want one started session", stats)
	}
}

func TestSessionCacheValidateAcceptsFreshSession(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 10)
	verdict, err := cache.Validate("session-a", 50)
	if err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if !verdict.Valid || verdict.Reason != impl.ReasonActive {
		t.Fatalf("verdict = %+v, want an active session", verdict)
	}
	if verdict.SessionID != "session-a" || verdict.Generation != 1 || verdict.ExpiresAt != 110 {
		t.Fatalf("verdict = %+v, want generation 1 expiring at 110", verdict)
	}
	missing, err := cache.Validate("session-missing", 50)
	if err != nil {
		t.Fatalf("Validate(missing) failed: %v", err)
	}
	if missing.Valid || missing.Reason != impl.ReasonMissing {
		t.Fatalf("missing verdict = %+v, want a missing rejection", missing)
	}
	if info, ok := cache.SessionInfo("session-a"); !ok || info.ExpiresAt != 110 || info.Renewals != 0 {
		t.Fatalf("session info = %+v/%v, want expiry 110 with no renewals", info, ok)
	}
}

func TestSessionCacheRenewExtendsExpiry(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 10)
	verdict := renewSession(t, cache, "session-a", 50)
	if !verdict.Accepted || verdict.Reason != impl.ReasonRenewed {
		t.Fatalf("verdict = %+v, want an accepted renewal", verdict)
	}
	if verdict.Renewals != 1 || verdict.ExpiresAt != 150 || verdict.Generation != 1 {
		t.Fatalf("verdict = %+v, want one renewal expiring at 150", verdict)
	}
	if verdict.Scanned < 0 || verdict.Scanned > 8 {
		t.Fatalf("scanned records = %d, want at most 8", verdict.Scanned)
	}
	valid, err := cache.Validate("session-a", 120)
	if err != nil {
		t.Fatalf("Validate after renewal failed: %v", err)
	}
	if !valid.Valid || valid.ExpiresAt != 150 {
		t.Fatalf("verdict = %+v, want the extended session valid at 120", valid)
	}
	if renewals := cache.Renewals("session-a"); renewals != 1 {
		t.Fatalf("renewals = %d, want 1", renewals)
	}
	if stats := cache.Stats(); stats.Renewed != 1 || stats.Expired != 0 {
		t.Fatalf("stats = %+v, want one renewal and no expiry", stats)
	}
}

func TestSessionCacheRenewRejectsExpiredSession(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 10)
	valid, err := cache.Validate("session-a", 109)
	if err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if !valid.Valid {
		t.Fatalf("verdict = %+v, want the session valid just before expiry", valid)
	}
	verdict, err := cache.Renew("session-a", 110)
	if !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("renew at expiry error = %v, want ErrSessionExpired", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonExpired {
		t.Fatalf("verdict = %+v, want an expired rejection", verdict)
	}
	expired, err := cache.Validate("session-a", 110)
	if err != nil {
		t.Fatalf("Validate at expiry failed: %v", err)
	}
	if expired.Valid || expired.Reason != impl.ReasonExpired {
		t.Fatalf("verdict = %+v, want the session expired", expired)
	}
	if stats := cache.Stats(); stats.Expired != 1 || stats.Renewed != 0 {
		t.Fatalf("stats = %+v, want one expired session and no renewal", stats)
	}
}

func TestSessionCacheSessionBudgetCapsLiveSessions(t *testing.T) {
	cfg := testSessionConfig()
	cfg.MaxSessions = 2
	cache := impl.NewSSOSessionCache(cfg)
	startSession(t, cache, "session-a", "subject-a", 10)
	startSession(t, cache, "session-b", "subject-b", 10)
	if err := cache.Start("session-c", "subject-c", 10); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("session budget error = %v, want ErrSessionBudget", err)
	}
	sessions := cache.Sessions()
	if len(sessions) != 2 || sessions[0] != "session-a" || sessions[1] != "session-b" {
		t.Fatalf("sessions = %v, want the original two", sessions)
	}
	if live := cache.Live(); live != 2 {
		t.Fatalf("live sessions = %d, want 2", live)
	}
	if _, ok := cache.SessionInfo("session-c"); ok {
		t.Fatal("the rejected session was started anyway")
	}
	if stats := cache.Stats(); stats.Sessions != 2 {
		t.Fatalf("session count = %d, want 2", stats.Sessions)
	}
}

func TestSessionCacheRotateMarksGeneration(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 10)
	renewSession(t, cache, "session-a", 20)
	witness, err := cache.Rotate()
	if err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if witness.Generation != 2 || witness.Sessions != 1 || witness.Renewed != 1 || witness.Tracked != 1 {
		t.Fatalf("witness = %+v, want generation 2 with one renewed session", witness)
	}
	if generation := cache.Generation(); generation != 2 {
		t.Fatalf("generation = %d, want 2", generation)
	}
	if generation, ok := cache.GenerationOf("session-a"); !ok || generation != 1 {
		t.Fatalf("session generation = %d/%v, want the original generation 1", generation, ok)
	}
	old := cache.SessionsInGeneration(1)
	if len(old) != 1 || old[0] != "session-a" {
		t.Fatalf("generation 1 sessions = %v, want session-a", old)
	}
	if current := cache.SessionsInGeneration(2); len(current) != 0 {
		t.Fatalf("generation 2 sessions = %v, want none", current)
	}
	stale, err := cache.Validate("session-a", 30)
	if err != nil {
		t.Fatalf("Validate after rotate failed: %v", err)
	}
	if stale.Valid || stale.Reason != impl.ReasonStale {
		t.Fatalf("verdict = %+v, want a stale generation rejection", stale)
	}
	if stats := cache.Stats(); stats.Rotated != 1 {
		t.Fatalf("rotated count = %d, want 1", stats.Rotated)
	}
}

func TestSessionCacheInvalidateGenerationRemovesSessions(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 10)
	startSession(t, cache, "session-b", "subject-b", 10)
	if _, err := cache.Rotate(); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	removed, err := cache.InvalidateGeneration(1)
	if err != nil {
		t.Fatalf("InvalidateGeneration failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed sessions = %d, want 2", removed)
	}
	if sessions := cache.Sessions(); len(sessions) != 0 {
		t.Fatalf("sessions = %v, want none", sessions)
	}
	if live := cache.Live(); live != 0 {
		t.Fatalf("live sessions = %d, want 0", live)
	}
	if old := cache.SessionsInGeneration(1); len(old) != 0 {
		t.Fatalf("generation 1 sessions = %v, want none", old)
	}
	if stats := cache.Stats(); stats.Invalidated != 2 {
		t.Fatalf("invalidated count = %d, want 2", stats.Invalidated)
	}
}

func TestSessionCacheExpireRemovesStaleSessions(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 10)
	startSession(t, cache, "session-b", "subject-b", 140)
	result, err := cache.Expire(150)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if result.Removed != 1 || result.Remaining != 1 || result.Scanned != 2 {
		t.Fatalf("expire result = %+v, want one removed of two scanned", result)
	}
	if result.Freed < 0 {
		t.Fatalf("freed bytes = %d, want a non-negative amount", result.Freed)
	}
	sessions := cache.Sessions()
	if len(sessions) != 1 || sessions[0] != "session-b" {
		t.Fatalf("sessions = %v, want session-b only", sessions)
	}
	if stats := cache.Stats(); stats.Expired != 1 {
		t.Fatalf("expired count = %d, want 1", stats.Expired)
	}
}

func TestSessionCacheTrimReclaimsInactiveSessions(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 1)
	startSession(t, cache, "session-b", "subject-b", 2)
	startSession(t, cache, "session-c", "subject-c", 3)
	startSession(t, cache, "session-d", "subject-d", 4)
	removed, err := cache.Trim(2)
	if err != nil {
		t.Fatalf("Trim failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed sessions = %d, want 2", removed)
	}
	sessions := cache.Sessions()
	if len(sessions) != 2 || sessions[0] != "session-c" || sessions[1] != "session-d" {
		t.Fatalf("sessions after trim = %v, want session-c and session-d", sessions)
	}
	if live := cache.Live(); live != 2 {
		t.Fatalf("live sessions = %d, want 2", live)
	}
	if stats := cache.Stats(); stats.Trimmed != 2 {
		t.Fatalf("trimmed count = %d, want 2", stats.Trimmed)
	}
}

func TestSessionCacheBatchRenewCountsMissingAndExpired(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 200)
	startSession(t, cache, "session-b", "subject-b", 10)
	result, err := cache.RenewBatch([]string{"session-a", "session-missing", "session-b"}, 250)
	if err != nil {
		t.Fatalf("RenewBatch failed: %v", err)
	}
	if result.Renewed != 1 || result.Missing != 1 || result.Expired != 1 {
		t.Fatalf("batch verdict = %+v, want one renewed, one missing and one expired", result)
	}
	if len(result.Verdicts) != 3 {
		t.Fatalf("verdict count = %d, want 3", len(result.Verdicts))
	}
	if result.Verdicts[1].Accepted || result.Verdicts[1].Reason != impl.ReasonMissing {
		t.Fatalf("second verdict = %+v, want a missing rejection", result.Verdicts[1])
	}
	if result.Verdicts[2].Accepted || result.Verdicts[2].Reason != impl.ReasonExpired {
		t.Fatalf("third verdict = %+v, want an expired rejection", result.Verdicts[2])
	}
	if result.Scanned < 0 || result.Scanned > 8 {
		t.Fatalf("batch scanned records = %d, want at most 8", result.Scanned)
	}
	if stats := cache.Stats(); stats.Renewed != 1 || stats.Expired != 1 {
		t.Fatalf("stats = %+v, want one renewal and one expiry", stats)
	}
}

func TestSessionCacheSnapshotRoundTripKeepsSessions(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	startSession(t, cache, "session-a", "subject-a", 10)
	startSession(t, cache, "session-b", "subject-b", 10)
	renewSession(t, cache, "session-a", 20)
	data, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	next := impl.NewSSOSessionCache(testSessionConfig())
	if err := next.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation := next.Generation(); generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", generation)
	}
	if live := next.Live(); live != 2 {
		t.Fatalf("live sessions after restore = %d, want 2", live)
	}
	info, ok := next.SessionInfo("session-a")
	if !ok || info.Renewals != 1 || info.ExpiresAt != 120 || info.Generation != 2 {
		t.Fatalf("restored session info = %+v/%v, want one renewal expiring at 120 in generation 2", info, ok)
	}
	valid, err := next.Validate("session-a", 50)
	if err != nil {
		t.Fatalf("Validate after restore failed: %v", err)
	}
	if !valid.Valid || valid.Generation != 2 {
		t.Fatalf("verdict after restore = %+v, want an active session in generation 2", valid)
	}
	startSession(t, next, "session-c", "subject-c", 50)
	if stats := next.Stats(); stats.Started != 3 || stats.Restored != 1 {
		t.Fatalf("stats after restore = %+v, want three started and one restored session", stats)
	}
}

func TestSessionCacheConcurrentDistinctSessionsRenewed(t *testing.T) {
	cache := impl.NewSSOSessionCache(testSessionConfig())
	sessions := []string{
		"session-1", "session-2", "session-3", "session-4",
		"session-5", "session-6", "session-7", "session-8",
	}
	for i, session := range sessions {
		startSession(t, cache, session, "subject-"+session, uint64(10+i))
	}
	verdicts := make([]impl.RenewVerdict, len(sessions))
	errs := make([]error, len(sessions))
	var wg sync.WaitGroup
	for i := range sessions {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			verdicts[idx], errs[idx] = cache.Renew(sessions[idx], 50)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Renew(%q) failed: %v", sessions[i], err)
		}
	}
	for i, verdict := range verdicts {
		if !verdict.Accepted || verdict.Renewals != 1 {
			t.Fatalf("session %q = %+v, want an accepted first renewal", sessions[i], verdict)
		}
	}
	for _, session := range sessions {
		if renewals := cache.Renewals(session); renewals != 1 {
			t.Fatalf("renewals for %q = %d, want 1", session, renewals)
		}
	}
	if stats := cache.Stats(); stats.Renewed != len(sessions) {
		t.Fatalf("renewed count = %d, want %d", stats.Renewed, len(sessions))
	}
}
