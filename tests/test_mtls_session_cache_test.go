package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-mtls-session-cache"
)

func cacheTestConfig(capacity int, idle int64, retain, batch int) impl.Config {
	return impl.Config{
		Capacity:     capacity,
		IdleWindow:   idle,
		RetainEpochs: retain,
		SweepBatch:   batch,
	}
}

func cacheID(i int) string {
	return fmt.Sprintf("%032x", i)
}

func mustOpenSession(t *testing.T, cache *impl.MTLSSessionCache, id, identity string, now int64) impl.Session {
	t.Helper()
	session, err := cache.Open(id, identity, now)
	if err != nil {
		t.Fatalf("Open(%q, %q, %d) failed: %v", id, identity, now, err)
	}
	return session
}

func mustResumeSession(t *testing.T, cache *impl.MTLSSessionCache, id string, now int64) impl.Session {
	t.Helper()
	session, err := cache.Resume(id, now)
	if err != nil {
		t.Fatalf("Resume(%q, %d) failed: %v", id, now, err)
	}
	return session
}

func TestNewMTLSSessionCacheNormalizesZeroConfig(t *testing.T) {
	cache := impl.NewMTLSSessionCache(impl.Config{})
	want := impl.Config{
		Capacity:     50000,
		IdleWindow:   300,
		RetainEpochs: 4,
		SweepBatch:   4096,
	}
	if got := cache.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := cache.Epoch(); got != 1 {
		t.Fatalf("Epoch() = %d, want 1 for a fresh cache", got)
	}
	if got := cache.Capacity(); got != 50000 {
		t.Fatalf("Capacity() = %d, want 50000", got)
	}
	if err := cache.Configure(cacheTestConfig(8, 100, 2, 4)); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestConfigureRejectsCapacityBelowLive(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	for i := 1; i <= 4; i++ {
		mustOpenSession(t, cache, cacheID(i), "client-a", int64(i))
	}
	if err := cache.Configure(cacheTestConfig(3, 100, 2, 4)); !errors.Is(err, impl.ErrCapacityBelowUsage) {
		t.Fatalf("Configure(capacity below live) = %v, want %v", err, impl.ErrCapacityBelowUsage)
	}
}

func TestConfigureRejectsZeroIdleWindow(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	if err := cache.Configure(cacheTestConfig(8, 0, 2, 4)); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero idle window) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestOpenAdmitsSessionWithSequenceAndEpoch(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	id := cacheID(1)
	session := mustOpenSession(t, cache, id, "client-a", 5)

	if session.ID != id || session.Identity != "client-a" || session.Epoch != 1 || session.Sequence != 1 {
		t.Fatalf("session = %+v, want id %q in epoch 1 at sequence 1", session, id)
	}
	if session.Used || session.IssuedAt != 5 || session.LastSeen != 5 {
		t.Fatalf("session = %+v, want an unused session issued and last seen at 5", session)
	}

	peeked, err := cache.Peek(id, 5)
	if err != nil {
		t.Fatalf("Peek() failed: %v", err)
	}
	if peeked != session {
		t.Fatalf("Peek() = %+v, want %+v", peeked, session)
	}
	if count := cache.LiveCount(); count != 1 {
		t.Fatalf("LiveCount() = %d, want 1", count)
	}
	stats := cache.Stats()
	if stats.Opened != 1 || stats.Lookups != 2 || stats.Live != 1 || stats.Epoch != 1 {
		t.Fatalf("stats = %+v, want one admission, two lookups and one live session", stats)
	}
}

func TestOpenRejectsDuplicateSessionID(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	id := cacheID(7)
	first := mustOpenSession(t, cache, id, "client-a", 1)

	if _, err := cache.Open(id, "client-a", 2); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("Open(duplicate id) = %v, want %v", err, impl.ErrSessionExists)
	}
	peeked, err := cache.Peek(id, 2)
	if err != nil || peeked.Sequence != first.Sequence || peeked.LastSeen != 1 {
		t.Fatalf("Peek() = %+v/%v, want the original session untouched", peeked, err)
	}
	stats := cache.Stats()
	if stats.Opened != 1 || stats.Exists != 1 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want one admission, one duplicate rejection and one live session", stats)
	}
}

func TestResumeConsumesSessionOnce(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	id := cacheID(1)
	mustOpenSession(t, cache, id, "client-a", 1)

	used := mustResumeSession(t, cache, id, 10)
	if !used.Used || used.LastSeen != 10 || used.IssuedAt != 1 {
		t.Fatalf("resumed session = %+v, want a consumed session last seen at 10", used)
	}
	if _, err := cache.Resume(id, 11); !errors.Is(err, impl.ErrSessionUsed) {
		t.Fatalf("Resume(consumed) = %v, want %v", err, impl.ErrSessionUsed)
	}
	peeked, err := cache.Peek(id, 11)
	if err != nil || !peeked.Used || peeked.LastSeen != 10 {
		t.Fatalf("Peek() = %+v/%v, want a consumed session last seen at 10", peeked, err)
	}
	stats := cache.Stats()
	if stats.Resumed != 1 || stats.Reused != 1 || stats.Lookups != 4 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want one resume, one reuse and four lookups", stats)
	}
}

func TestRotateMakesOlderSessionsStale(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	first := cacheID(1)
	mustOpenSession(t, cache, first, "client-a", 1)

	stamp, err := cache.Rotate()
	if err != nil {
		t.Fatalf("Rotate() failed: %v", err)
	}
	if stamp.Epoch != 2 || stamp.Sessions != 0 || stamp.Stale != 0 || stamp.Retired || !stamp.Current {
		t.Fatalf("new epoch stamp = %+v, want an empty current epoch 2", stamp)
	}
	old, err := cache.EpochReport(1)
	if err != nil {
		t.Fatalf("EpochReport(1) failed: %v", err)
	}
	if old.Epoch != 1 || old.Sessions != 1 || old.Stale != 1 || old.Retired || old.Current {
		t.Fatalf("old epoch stamp = %+v, want one stale session in epoch 1", old)
	}
	if _, err := cache.Resume(first, 5); !errors.Is(err, impl.ErrSessionStale) {
		t.Fatalf("Resume(stale) = %v, want %v", err, impl.ErrSessionStale)
	}

	second := cacheID(2)
	admitted := mustOpenSession(t, cache, second, "client-b", 6)
	if admitted.Epoch != 2 || admitted.Sequence != 2 {
		t.Fatalf("session after rotation = %+v, want epoch 2 at sequence 2", admitted)
	}
	if resumed := mustResumeSession(t, cache, second, 7); !resumed.Used || resumed.Epoch != 2 {
		t.Fatalf("resume after rotation = %+v, want the epoch 2 session consumed", resumed)
	}
	stats := cache.Stats()
	if stats.Rotated != 1 || stats.Stale != 1 || stats.Resumed != 1 || stats.Live != 2 || stats.StaleLive != 1 || stats.Epoch != 2 {
		t.Fatalf("stats = %+v, want one rotation, one stale rejection and two live sessions", stats)
	}
}

func TestRetireEpochRemovesStaleSessions(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	for i := 1; i <= 3; i++ {
		mustOpenSession(t, cache, cacheID(i), "client-a", int64(i))
	}
	if _, err := cache.Rotate(); err != nil {
		t.Fatalf("Rotate() failed: %v", err)
	}
	if got := cache.LiveCount(); got != 3 {
		t.Fatalf("LiveCount() = %d, want 3 stale sessions still counted", got)
	}
	if got := cache.StaleCount(); got != 3 {
		t.Fatalf("StaleCount() = %d, want 3", got)
	}
	if got := cache.EpochCount(); got != 2 {
		t.Fatalf("EpochCount() = %d, want the current and one older epoch", got)
	}

	retired, err := cache.RetireEpoch(1)
	if err != nil || retired != 3 {
		t.Fatalf("RetireEpoch(1) = %d/%v, want three removed sessions", retired, err)
	}
	if got := cache.LiveCount(); got != 0 {
		t.Fatalf("LiveCount() = %d, want 0 after retirement", got)
	}
	if got := cache.StaleCount(); got != 0 {
		t.Fatalf("StaleCount() = %d, want 0 after retirement", got)
	}
	if _, err := cache.Resume(cacheID(1), 5); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("Resume(retired) = %v, want %v", err, impl.ErrSessionUnknown)
	}
	stamp, err := cache.EpochReport(1)
	if err != nil || !stamp.Retired || stamp.Sessions != 0 || stamp.Current {
		t.Fatalf("EpochReport(1) = %+v/%v, want a retired empty epoch", stamp, err)
	}
	if _, err := cache.RetireEpoch(1); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("RetireEpoch(retired) = %v, want %v", err, impl.ErrEpochUnknown)
	}

	mustOpenSession(t, cache, cacheID(4), "client-b", 6)
	if _, err := cache.RetireEpoch(2); !errors.Is(err, impl.ErrEpochCurrent) {
		t.Fatalf("RetireEpoch(current) = %v, want %v", err, impl.ErrEpochCurrent)
	}
	stats := cache.Stats()
	if stats.Retired != 3 || stats.Live != 1 || stats.StaleLive != 0 || stats.Epoch != 2 {
		t.Fatalf("stats = %+v, want three retired sessions and one live epoch 2 session", stats)
	}
}

func TestOpenRejectsMalformedSessionID(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	ids := []string{
		"",
		"abc",
		strings.Repeat("A", 16),
		strings.Repeat("g", 16),
		strings.Repeat("a", impl.MaxSessionIDLength+1),
	}
	for _, id := range ids {
		if _, err := cache.Open(id, "client-a", 0); !errors.Is(err, impl.ErrInvalidSessionID) {
			t.Fatalf("Open(%q) = %v, want %v", id, err, impl.ErrInvalidSessionID)
		}
	}
	identities := []string{
		"",
		"client\nagent",
		strings.Repeat("x", impl.MaxIdentityLength+1),
	}
	for _, identity := range identities {
		if _, err := cache.Open(cacheID(1), identity, 0); !errors.Is(err, impl.ErrInvalidIdentity) {
			t.Fatalf("Open(identity %q) = %v, want %v", identity, err, impl.ErrInvalidIdentity)
		}
	}
	stats := cache.Stats()
	if stats.Invalid != uint64(len(ids)+len(identities)) || stats.Opened != 0 || stats.Lookups != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want only invalid rejections and no session-table lookup", stats)
	}
}

func TestResumeRejectsUnknownAndExpiredSession(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 10, 2, 4))
	if _, err := cache.Resume(cacheID(9), 0); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("Resume(unknown) = %v, want %v", err, impl.ErrSessionUnknown)
	}

	id := cacheID(1)
	mustOpenSession(t, cache, id, "client-a", 0)
	if _, err := cache.Resume(id, 10); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("Resume(expired) = %v, want %v", err, impl.ErrSessionExpired)
	}
	if _, err := cache.Peek(id, 10); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("Peek(expired) = %v, want the expired entry freed", err)
	}
	stats := cache.Stats()
	if stats.Expired != 1 || stats.Resumed != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want one expiry and no live session", stats)
	}
}

func TestRevokeIdentityRemovesOnlyThatIdentity(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 100, 2, 4))
	first := cacheID(1)
	second := cacheID(2)
	third := cacheID(3)
	mustOpenSession(t, cache, first, "client-a", 1)
	mustOpenSession(t, cache, second, "client-a", 2)
	mustOpenSession(t, cache, third, "client-b", 3)

	removed, err := cache.RevokeIdentity("client-a")
	if err != nil || removed != 2 {
		t.Fatalf("RevokeIdentity(client-a) = %d/%v, want two removed sessions", removed, err)
	}
	if _, err := cache.Peek(first, 4); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("Peek(revoked) = %v, want %v", err, impl.ErrSessionUnknown)
	}
	if _, err := cache.Resume(third, 4); err != nil {
		t.Fatalf("Resume(other identity) failed: %v", err)
	}
	if _, err := cache.RevokeIdentity(""); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("RevokeIdentity(empty) = %v, want %v", err, impl.ErrInvalidIdentity)
	}
	if removed, err := cache.RevokeIdentity("nobody"); err != nil || removed != 0 {
		t.Fatalf("RevokeIdentity(nobody) = %d/%v, want zero removed without error", removed, err)
	}
	stats := cache.Stats()
	if stats.Revoked != 2 || stats.Live != 1 || stats.Resumed != 1 {
		t.Fatalf("stats = %+v, want two revocations and one live session", stats)
	}
}

func TestCapacityEvictsLeastRecentlyAdmittedSession(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(3, 1000, 2, 4))
	for i := 1; i <= 3; i++ {
		mustOpenSession(t, cache, cacheID(i), "client-a", int64(i))
	}
	fourth := mustOpenSession(t, cache, cacheID(4), "client-b", 4)
	if fourth.Sequence != 4 {
		t.Fatalf("fourth session = %+v, want sequence 4", fourth)
	}
	if _, err := cache.Peek(cacheID(1), 5); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("Peek(oldest) = %v, want the least recently admitted session evicted", err)
	}
	if count := cache.LiveCount(); count != 3 {
		t.Fatalf("LiveCount() = %d, want the capacity of 3", count)
	}
	stats := cache.Stats()
	if stats.Opened != 4 || stats.Evicted != 1 || stats.Live != 3 {
		t.Fatalf("stats = %+v, want four admissions and one eviction", stats)
	}
}

func TestSweepFreesExpiredSessionsWithinBatch(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 10, 2, 2))
	for i := 1; i <= 4; i++ {
		mustOpenSession(t, cache, cacheID(i), "client-a", 0)
	}

	first, err := cache.Sweep(10)
	if err != nil {
		t.Fatalf("Sweep() failed: %v", err)
	}
	if first.Expired != 2 || first.Freed != 2 || first.DroppedEpochs != 0 || first.Remaining != 2 || first.Live != 2 || first.Epoch != 1 {
		t.Fatalf("first sweep = %+v, want two expired and two remaining in epoch 1", first)
	}
	second, err := cache.Sweep(10)
	if err != nil {
		t.Fatalf("second Sweep() failed: %v", err)
	}
	if second.Expired != 2 || second.Freed != 2 || second.Remaining != 0 || second.Live != 0 {
		t.Fatalf("second sweep = %+v, want the last two expired sessions freed", second)
	}
	stats := cache.Stats()
	if stats.Expired != 4 || stats.Sweeps != 2 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want four expired sessions over two sweeps", stats)
	}
}

func TestSnapshotRestorePreservesSessions(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(8, 1000, 2, 4))
	first := cacheID(1)
	second := cacheID(2)
	third := cacheID(3)
	mustOpenSession(t, cache, first, "client-a", 1)
	mustOpenSession(t, cache, second, "client-b", 2)
	mustOpenSession(t, cache, third, "client-a", 3)
	mustResumeSession(t, cache, first, 4)
	if _, err := cache.Rotate(); err != nil {
		t.Fatalf("Rotate() failed: %v", err)
	}
	fourth := cacheID(4)
	mustOpenSession(t, cache, fourth, "client-c", 5)
	mustResumeSession(t, cache, fourth, 6)

	snapshot, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	fifth := cacheID(5)
	mustOpenSession(t, cache, fifth, "client-d", 7)
	if _, err := cache.Rotate(); err != nil {
		t.Fatalf("second Rotate() failed: %v", err)
	}

	if err := cache.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := cache.Epoch(); got != 2 {
		t.Fatalf("Epoch() after restore = %d, want the snapshot epoch 2", got)
	}
	if got := cache.LiveCount(); got != 4 {
		t.Fatalf("LiveCount() after restore = %d, want 4", got)
	}
	if got := cache.StaleCount(); got != 3 {
		t.Fatalf("StaleCount() after restore = %d, want 3", got)
	}
	for _, id := range []string{first, second, third} {
		if _, err := cache.Resume(id, 8); !errors.Is(err, impl.ErrSessionStale) {
			t.Fatalf("Resume(%q) after restore = %v, want %v", id, err, impl.ErrSessionStale)
		}
	}
	if _, err := cache.Resume(fourth, 8); !errors.Is(err, impl.ErrSessionUsed) {
		t.Fatalf("Resume(%q) after restore = %v, want %v", fourth, err, impl.ErrSessionUsed)
	}
	peeked, err := cache.Peek(fourth, 8)
	if err != nil || !peeked.Used || peeked.Epoch != 2 {
		t.Fatalf("Peek(%q) after restore = %+v/%v, want the consumed epoch 2 session", fourth, peeked, err)
	}

	sixth := cacheID(6)
	continued := mustOpenSession(t, cache, sixth, "client-e", 8)
	if continued.Epoch != 2 || continued.Sequence != 5 || continued.Used {
		t.Fatalf("session after restore = %+v, want a fresh epoch 2 session at sequence 5", continued)
	}
	if _, err := cache.EpochReport(3); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("EpochReport(3) after restore = %v, want the post-snapshot epoch gone", err)
	}
	if _, err := cache.Peek(fifth, 8); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("Peek(post-snapshot session) = %v, want it gone after restore", err)
	}
	stats := cache.Stats()
	if stats.Opened != 5 || stats.Resumed != 2 || stats.Reused != 1 || stats.Restores != 1 || stats.Live != 5 || stats.StaleLive != 3 || stats.Epoch != 2 {
		t.Fatalf("stats = %+v, want five admissions and two resumes after one restore", stats)
	}

	if err := cache.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	kept, err := cache.Peek(sixth, 8)
	if err != nil || kept.Sequence != 5 || kept.Used {
		t.Fatalf("Peek() after broken restore = %+v/%v, want the previous state kept", kept, err)
	}
}

func TestConcurrentDistinctSessionsResumeOnce(t *testing.T) {
	cache := impl.NewMTLSSessionCache(cacheTestConfig(100, 10000, 4, 16))
	const workers = 32
	for i := 1; i <= workers; i++ {
		mustOpenSession(t, cache, cacheID(i), "client-a", 0)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 1; i <= workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			session, err := cache.Resume(cacheID(i), 100)
			if err != nil {
				errs <- fmt.Errorf("Resume(%q): %w", cacheID(i), err)
				return
			}
			if !session.Used || session.Sequence != uint64(i) {
				errs <- fmt.Errorf("Resume(%q) = %+v, want used sequence %d", cacheID(i), session, i)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent resume failed: %v", err)
	}
	if t.Failed() {
		t.FailNow()
	}

	stats := cache.Stats()
	if stats.Resumed != workers || stats.Reused != 0 || stats.Live != workers {
		t.Fatalf("stats = %+v, want %d distinct resumes without reuse", stats, workers)
	}
	for i := 1; i <= workers; i++ {
		peeked, err := cache.Peek(cacheID(i), 101)
		if err != nil || !peeked.Used {
			t.Fatalf("Peek(%q) = %+v/%v, want a consumed session", cacheID(i), peeked, err)
		}
	}
}
