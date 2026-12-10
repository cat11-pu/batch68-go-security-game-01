package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-saml-session-index"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxSessions:   8,
		MaxSubjects:   8,
		MaxAssertions: 16,
		MaxScan:       64,
		MaxPerSubject: 4,
	}
}

func newStore(t *testing.T) *impl.SessionStore {
	t.Helper()
	return impl.NewSessionStore(testConfig())
}

func sessionSpec(sessionID, subject, assertionID string, notOnOrAfter int64) impl.SessionSpec {
	return impl.SessionSpec{
		SessionID:    sessionID,
		Subject:      subject,
		NameID:       subject + "@example.com",
		AssertionID:  assertionID,
		IssuedAt:     100,
		NotOnOrAfter: notOnOrAfter,
	}
}

func createSession(t *testing.T, store *impl.SessionStore, sessionID, subject, assertionID string, notOnOrAfter int64) impl.SessionView {
	t.Helper()
	view, err := store.Create(sessionSpec(sessionID, subject, assertionID, notOnOrAfter))
	if err != nil {
		t.Fatalf("Create(%s, %s, %s, %d): %v", sessionID, subject, assertionID, notOnOrAfter, err)
	}
	return view
}

func reissue(store *impl.SessionStore, sessionID, assertionID string, now int64) (impl.SessionView, error) {
	return store.Reissue(sessionID, assertionID, now)
}

func TestNewSessionStoreAdvertisesEmptyState(t *testing.T) {
	store := newStore(t)
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if view, ok := store.SessionOf("s1"); ok || view.SessionID != "" {
		t.Fatalf("SessionOf(s1) = %+v/%v, want an unknown session", view, ok)
	}
	if view, ok := store.SessionByAssertion("a-1"); ok || view.SessionID != "" {
		t.Fatalf("SessionByAssertion(a-1) = %+v/%v, want an unknown assertion", view, ok)
	}
	if got := store.SessionsOf("alice"); len(got) != 0 {
		t.Fatalf("SessionsOf(alice) = %v, want no session", got)
	}
	if got := store.Subjects(); len(got) != 0 {
		t.Fatalf("Subjects() = %v, want no subject", got)
	}
	if got := store.SubjectCount("alice"); got != 0 {
		t.Fatalf("SubjectCount(alice) = %d, want 0", got)
	}
	if got := store.AssertionCount(); got != 0 {
		t.Fatalf("AssertionCount() = %d, want 0", got)
	}
	if got := store.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions() = %d, want 0", got)
	}
	if view, ok := store.SoonestExpiry(); ok || view.SessionID != "" {
		t.Fatalf("SoonestExpiry() = %+v/%v, want no session", view, ok)
	}
	if got := store.LastExpiry(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpiry() = %+v, want zero", got)
	}
	if got := store.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := store.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := store.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	created := createSession(t, store, "s1", "alice", "a-1", 400)
	if created != (impl.SessionView{SessionID: "s1", Subject: "alice", NameID: "alice@example.com", AssertionID: "a-1", Assertions: 1, IssuedAt: 100, NotOnOrAfter: 400, Revision: 1}) {
		t.Fatalf("Create(s1) = %+v, want the first session at revision 1", created)
	}
	if subjects := store.Subjects(); len(subjects) != 1 || subjects[0] != "alice" {
		t.Fatalf("Subjects() = %v, want exactly alice", subjects)
	}
	if got := store.AssertionCount(); got != 1 {
		t.Fatalf("AssertionCount() = %d, want 1", got)
	}
	if got := store.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	stats := store.Stats()
	if stats.Created != 1 || stats.Sessions != 1 || stats.Assertions != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one created session", stats)
	}
}

func TestReconfigureTightensSessionBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSessions = 2
	store := impl.NewSessionStore(cfg)
	createSession(t, store, "s1", "alice", "a-1", 400)
	createSession(t, store, "s2", "bob", "a-2", 400)
	if _, err := store.Create(sessionSpec("s3", "carol", "a-3", 400)); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("Create past the session budget = %v, want ErrSessionLimit", err)
	}
	if got := store.ActiveSessions(); got != 2 {
		t.Fatalf("ActiveSessions() = %d, want the rejected session to leave no row", got)
	}
	if err := store.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	createSession(t, store, "s3", "carol", "a-3", 400)
	if got := store.ActiveSessions(); got != 3 {
		t.Fatalf("ActiveSessions() = %d, want three sessions after widening", got)
	}
	stats := store.Stats()
	if stats.Created != 3 || stats.Sessions != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three sessions and one rejection", stats)
	}
	if got := store.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestReconfigureTightensAssertionBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxAssertions = 2
	store := impl.NewSessionStore(cfg)
	createSession(t, store, "s1", "alice", "a-1", 400)
	if _, err := reissue(store, "s1", "a-1b", 150); err != nil {
		t.Fatalf("Reissue(s1, a-1b, 150): %v", err)
	}
	if _, err := store.Create(sessionSpec("s2", "bob", "a-2", 400)); !errors.Is(err, impl.ErrAssertionLimit) {
		t.Fatalf("Create past the assertion budget = %v, want ErrAssertionLimit", err)
	}
	if err := store.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	createSession(t, store, "s2", "bob", "a-2", 400)
	if got := store.AssertionCount(); got != 3 {
		t.Fatalf("AssertionCount() = %d, want 3", got)
	}
	stats := store.Stats()
	if stats.Created != 2 || stats.Reissued != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two created sessions and one rejection", stats)
	}
	if got := store.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestCreateIndexesSessionAndAssertion(t *testing.T) {
	store := newStore(t)
	first := createSession(t, store, "s1", "alice", "a-1", 400)
	second := createSession(t, store, "s2", "bob", "a-2", 500)
	if first.Revision != 1 || second.Revision != 2 {
		t.Fatalf("created sessions = %+v and %+v, want revisions 1 and 2", first, second)
	}
	if view, ok := store.SessionOf("s1"); !ok || view != first {
		t.Fatalf("SessionOf(s1) = %+v/%v, want the first session", view, ok)
	}
	if view, ok := store.SessionByAssertion("a-1"); !ok || view != first {
		t.Fatalf("SessionByAssertion(a-1) = %+v/%v, want the first session", view, ok)
	}
	if view, ok := store.SessionByAssertion("a-2"); !ok || view != second {
		t.Fatalf("SessionByAssertion(a-2) = %+v/%v, want the second session", view, ok)
	}
	if sessions := store.SessionsOf("alice"); len(sessions) != 1 || sessions[0] != "s1" {
		t.Fatalf("SessionsOf(alice) = %v, want exactly s1", sessions)
	}
	if subjects := store.Subjects(); len(subjects) != 2 || subjects[0] != "alice" || subjects[1] != "bob" {
		t.Fatalf("Subjects() = %v, want alice and bob", subjects)
	}
	if got := store.SubjectCount("alice"); got != 1 {
		t.Fatalf("SubjectCount(alice) = %d, want 1", got)
	}
	if got := store.ActiveSessions(); got != 2 {
		t.Fatalf("ActiveSessions() = %d, want 2", got)
	}
	if got := store.AssertionCount(); got != 2 {
		t.Fatalf("AssertionCount() = %d, want 2", got)
	}
	if got := store.Summary(); got != (impl.Summary{Sessions: 2, Subjects: 2, Assertions: 2, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two sessions and two assertions", got)
	}
	stats := store.Stats()
	if stats.Created != 2 || stats.Sessions != 2 || stats.Assertions != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two created sessions", stats)
	}
}

func TestReissueExtendsAssertionIndex(t *testing.T) {
	store := newStore(t)
	createSession(t, store, "s1", "alice", "a-1", 400)
	view, err := reissue(store, "s1", "a-1b", 150)
	if err != nil {
		t.Fatalf("Reissue(s1, a-1b, 150): %v", err)
	}
	if view != (impl.SessionView{SessionID: "s1", Subject: "alice", NameID: "alice@example.com", AssertionID: "a-1b", Assertions: 2, IssuedAt: 100, NotOnOrAfter: 400, Revision: 2}) {
		t.Fatalf("Reissue(s1, a-1b, 150) = %+v, want the second assertion at revision 2", view)
	}
	if byFirst, ok := store.SessionByAssertion("a-1"); !ok || byFirst.SessionID != "s1" {
		t.Fatalf("SessionByAssertion(a-1) = %+v/%v, want s1", byFirst, ok)
	}
	if bySecond, ok := store.SessionByAssertion("a-1b"); !ok || bySecond.SessionID != "s1" {
		t.Fatalf("SessionByAssertion(a-1b) = %+v/%v, want s1", bySecond, ok)
	}
	if got := store.AssertionCount(); got != 2 {
		t.Fatalf("AssertionCount() = %d, want 2", got)
	}
	if _, err := reissue(store, "s1", "a-1b", 160); !errors.Is(err, impl.ErrAssertionReused) {
		t.Fatalf("Reissue with a reused assertion = %v, want ErrAssertionReused", err)
	}
	if _, err := reissue(store, "ghost", "a-9", 160); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("Reissue on an unknown session = %v, want ErrSessionMissing", err)
	}
	stats := store.Stats()
	if stats.Reissued != 1 || stats.Rejected != 2 || stats.Assertions != 2 {
		t.Fatalf("Stats() = %+v, want one reissue and two rejections", stats)
	}
	if got := store.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestLogoutDropsSessionAndAssertions(t *testing.T) {
	store := newStore(t)
	createSession(t, store, "s1", "alice", "a-1", 400)
	if _, err := reissue(store, "s1", "a-1b", 150); err != nil {
		t.Fatalf("Reissue(s1, a-1b, 150): %v", err)
	}
	report, err := store.Logout("s1", 200)
	if err != nil {
		t.Fatalf("Logout(s1, 200): %v", err)
	}
	if report != (impl.LogoutReport{SessionID: "s1", Subject: "alice", Assertions: 2, Revision: 3}) {
		t.Fatalf("Logout(s1, 200) = %+v, want both assertions released at revision 3", report)
	}
	if _, ok := store.SessionOf("s1"); ok {
		t.Fatal("a logged out session is still visible")
	}
	if _, ok := store.SessionByAssertion("a-1"); ok {
		t.Fatal("a logged out assertion is still indexed")
	}
	if _, ok := store.SessionByAssertion("a-1b"); ok {
		t.Fatal("a logged out assertion is still indexed")
	}
	if got := store.AssertionCount(); got != 0 {
		t.Fatalf("AssertionCount() = %d, want 0", got)
	}
	if got := store.SubjectCount("alice"); got != 0 {
		t.Fatalf("SubjectCount(alice) = %d, want 0", got)
	}
	if got := store.Subjects(); len(got) != 0 {
		t.Fatalf("Subjects() = %v, want no subject", got)
	}
	if _, err := store.Logout("s1", 210); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("repeated Logout = %v, want ErrSessionClosed", err)
	}
	if _, err := store.Logout("ghost", 210); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("Logout on an unknown session = %v, want ErrSessionMissing", err)
	}
	stats := store.Stats()
	if stats.LoggedOut != 1 || stats.Rejected != 2 || stats.Sessions != 0 || stats.Assertions != 0 {
		t.Fatalf("Stats() = %+v, want one logout and two rejections", stats)
	}
	if got := store.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRevokeSubjectEndsAllSessions(t *testing.T) {
	store := newStore(t)
	createSession(t, store, "s1", "alice", "a-1", 400)
	createSession(t, store, "s2", "alice", "a-2", 400)
	createSession(t, store, "s3", "bob", "a-3", 400)
	report, err := store.RevokeSubject("alice")
	if err != nil {
		t.Fatalf("RevokeSubject(alice): %v", err)
	}
	if report != (impl.BulkReport{Subject: "alice", Sessions: 2, Assertions: 2, Revision: 5}) {
		t.Fatalf("RevokeSubject(alice) = %+v, want two sessions ended at revision 5", report)
	}
	if got := store.ActiveSessions(); got != 1 {
		t.Fatalf("ActiveSessions() = %d, want bob's session only", got)
	}
	if got := store.SessionsOf("alice"); len(got) != 0 {
		t.Fatalf("SessionsOf(alice) = %v, want no session", got)
	}
	if got := store.SubjectCount("alice"); got != 0 {
		t.Fatalf("SubjectCount(alice) = %d, want 0", got)
	}
	if got := store.AssertionCount(); got != 1 {
		t.Fatalf("AssertionCount() = %d, want bob's assertion only", got)
	}
	if view, ok := store.SessionOf("s3"); !ok || view.Subject != "bob" {
		t.Fatalf("SessionOf(s3) = %+v/%v, want bob's session", view, ok)
	}
	if _, err := store.RevokeSubject("ghost"); !errors.Is(err, impl.ErrSubjectMissing) {
		t.Fatalf("RevokeSubject on an unknown subject = %v, want ErrSubjectMissing", err)
	}
	stats := store.Stats()
	if stats.Revoked != 2 || stats.Rejected != 1 || stats.Sessions != 1 || stats.Assertions != 1 {
		t.Fatalf("Stats() = %+v, want two revoked sessions and one rejection", stats)
	}
	if got := store.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestCreateRejectsMalformedInput(t *testing.T) {
	store := newStore(t)
	cases := []impl.SessionSpec{
		{SessionID: "", Subject: "alice", NameID: "alice@example.com", AssertionID: "a-1", IssuedAt: 100, NotOnOrAfter: 400},
		{SessionID: "s1", Subject: "", NameID: "alice@example.com", AssertionID: "a-1", IssuedAt: 100, NotOnOrAfter: 400},
		{SessionID: "s1", Subject: "alice", NameID: "", AssertionID: "a-1", IssuedAt: 100, NotOnOrAfter: 400},
		{SessionID: "s1", Subject: "alice", NameID: "alice@example.com", AssertionID: "", IssuedAt: 100, NotOnOrAfter: 400},
		{SessionID: "s1", Subject: "alice", NameID: "alice@example.com", AssertionID: "a-1", IssuedAt: 100, NotOnOrAfter: 100},
	}
	for _, spec := range cases {
		if _, err := store.Create(spec); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Create(%+v) = %v, want ErrInvalidArgument", spec, err)
		}
	}
	if got := store.AssertionCount(); got != 0 {
		t.Fatalf("AssertionCount() = %d, want 0", got)
	}
	stats := store.Stats()
	if stats.Rejected != 5 || stats.Created != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision untouched", got)
	}
}

func TestCreateRejectsDuplicateSessionAndAssertion(t *testing.T) {
	store := newStore(t)
	createSession(t, store, "s1", "alice", "a-1", 400)
	if _, err := store.Create(sessionSpec("s1", "bob", "a-9", 400)); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("repeated Create on the same session = %v, want ErrSessionExists", err)
	}
	if _, err := store.Create(sessionSpec("s2", "bob", "a-1", 400)); !errors.Is(err, impl.ErrAssertionReused) {
		t.Fatalf("Create with an indexed assertion = %v, want ErrAssertionReused", err)
	}
	if got := store.ActiveSessions(); got != 1 {
		t.Fatalf("ActiveSessions() = %d, want 1", got)
	}
	if got := store.AssertionCount(); got != 1 {
		t.Fatalf("AssertionCount() = %d, want 1", got)
	}
	stats := store.Stats()
	if stats.Created != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one created session and two rejections", stats)
	}
	if got := store.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestLogoutRejectsUnknownAndClosed(t *testing.T) {
	store := newStore(t)
	if _, err := store.Logout("ghost", 200); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("Logout on an unknown session = %v, want ErrSessionMissing", err)
	}
	createSession(t, store, "s1", "alice", "a-1", 400)
	if _, err := store.Logout("s1", 200); err != nil {
		t.Fatalf("Logout(s1, 200): %v", err)
	}
	if _, err := store.Logout("s1", 210); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("repeated Logout = %v, want ErrSessionClosed", err)
	}
	if got := store.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions() = %d, want 0", got)
	}
	if got := store.SubjectCount("alice"); got != 0 {
		t.Fatalf("SubjectCount(alice) = %d, want 0", got)
	}
	stats := store.Stats()
	if stats.LoggedOut != 1 || stats.Rejected != 2 || stats.Sessions != 0 {
		t.Fatalf("Stats() = %+v, want one logout and two rejections", stats)
	}
	if got := store.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestCreateHonoursSubjectSessionLimit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPerSubject = 2
	store := impl.NewSessionStore(cfg)
	createSession(t, store, "s1", "alice", "a-1", 400)
	createSession(t, store, "s2", "alice", "a-2", 400)
	if _, err := store.Create(sessionSpec("s3", "alice", "a-3", 400)); !errors.Is(err, impl.ErrSubjectLimit) {
		t.Fatalf("Create past the subject budget = %v, want ErrSubjectLimit", err)
	}
	createSession(t, store, "s4", "bob", "a-4", 400)
	if got := store.ActiveSessions(); got != 3 {
		t.Fatalf("ActiveSessions() = %d, want 3", got)
	}
	if got := store.SubjectCount("alice"); got != 2 {
		t.Fatalf("SubjectCount(alice) = %d, want 2", got)
	}
	stats := store.Stats()
	if stats.Created != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three created sessions and one rejection", stats)
	}
	if got := store.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestSessionIndexStaysWithinScanBudget(t *testing.T) {
	cfg := impl.Config{MaxSessions: 64, MaxSubjects: 64, MaxAssertions: 64, MaxScan: 64, MaxPerSubject: 8}
	store := impl.NewSessionStore(cfg)
	subjects := []string{"u0", "u1", "u2", "u3", "u4", "u5"}
	for i, subject := range subjects {
		for j := 0; j < 8; j++ {
			sessionID := subject + "-s" + strconv.Itoa(j)
			assertionID := subject + "-a" + strconv.Itoa(j)
			createSession(t, store, sessionID, subject, assertionID, int64(400+10*(i*8+j)))
		}
	}
	if got := store.ActiveSessions(); got != 48 {
		t.Fatalf("ActiveSessions() = %d, want 48", got)
	}
	if got := store.AssertionCount(); got != 48 {
		t.Fatalf("AssertionCount() = %d, want 48", got)
	}
	if got := store.Summary(); got != (impl.Summary{Sessions: 48, Subjects: 6, Assertions: 48, Revision: 48}) {
		t.Fatalf("Summary() = %+v, want 48 live sessions", got)
	}
	soonest, ok := store.SoonestExpiry()
	if !ok || soonest.SessionID != "u0-s0" || soonest.NotOnOrAfter != 400 {
		t.Fatalf("SoonestExpiry() = %+v/%v, want u0-s0", soonest, ok)
	}
	for _, subject := range subjects {
		if got := store.SessionsOf(subject); len(got) != 8 {
			t.Fatalf("SessionsOf(%s) = %d sessions, want 8", subject, len(got))
		}
		if got := store.SubjectCount(subject); got != 8 {
			t.Fatalf("SubjectCount(%s) = %d, want 8", subject, got)
		}
	}
	stats := store.Stats()
	if stats.Scanned <= 0 || stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, cfg.MaxScan)
	}
	if got := store.Generation(); got != 48 {
		t.Fatalf("Generation() = %d, want 48", got)
	}
}

func TestExpireDropsStaleSessions(t *testing.T) {
	store := newStore(t)
	createSession(t, store, "s1", "alice", "a-1", 200)
	createSession(t, store, "s2", "bob", "a-2", 300)
	report, err := store.Expire(200)
	if err != nil {
		t.Fatalf("Expire(200): %v", err)
	}
	if report != (impl.ExpireReport{Now: 200, Expired: 1, Assertions: 1, Remaining: 1, Revision: 3}) {
		t.Fatalf("Expire(200) = %+v, want the stale session removed at revision 3", report)
	}
	if got := store.LastExpiry(); got != report {
		t.Fatalf("LastExpiry() = %+v, want the reported pass", got)
	}
	if _, ok := store.SessionOf("s1"); ok {
		t.Fatal("an expired session is still visible")
	}
	if _, ok := store.SessionByAssertion("a-1"); ok {
		t.Fatal("an expired assertion is still indexed")
	}
	report, err = store.Expire(200)
	if err != nil {
		t.Fatalf("Expire(200) again: %v", err)
	}
	if report != (impl.ExpireReport{Now: 200, Remaining: 1, Revision: 3}) {
		t.Fatalf("Expire(200) again = %+v, want a repeated timestamp to change nothing", report)
	}
	if _, err := store.Expire(150); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Expire before the current clock = %v, want ErrClockBackwards", err)
	}
	stats := store.Stats()
	if stats.Expired != 1 || stats.Rejected != 1 || stats.Sessions != 1 || stats.Assertions != 1 {
		t.Fatalf("Stats() = %+v, want one expired session and one rejection", stats)
	}
	if got := store.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestCheckpointRoundTripKeepsSessions(t *testing.T) {
	store := newStore(t)
	createSession(t, store, "s1", "alice", "a-1", 400)
	if _, err := reissue(store, "s1", "a-1b", 150); err != nil {
		t.Fatalf("Reissue(s1, a-1b, 150): %v", err)
	}
	createSession(t, store, "s2", "bob", "a-2", 500)
	data, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSessionStore(impl.Config{MaxSessions: 4, MaxSubjects: 4, MaxAssertions: 8, MaxScan: 16, MaxPerSubject: 2})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxSessions != 4 || got.MaxScan != 16 || got.MaxAssertions != 8 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	view, ok := fresh.SessionOf("s1")
	if !ok || view != (impl.SessionView{SessionID: "s1", Subject: "alice", NameID: "alice@example.com", AssertionID: "a-1b", Assertions: 2, IssuedAt: 100, NotOnOrAfter: 400, Revision: 2}) {
		t.Fatalf("SessionOf(s1) after restore = %+v/%v, want both assertions", view, ok)
	}
	if byFirst, ok := fresh.SessionByAssertion("a-1"); !ok || byFirst.SessionID != "s1" {
		t.Fatalf("SessionByAssertion(a-1) after restore = %+v/%v, want s1", byFirst, ok)
	}
	if got := fresh.AssertionCount(); got != 3 {
		t.Fatalf("AssertionCount() after restore = %d, want 3", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	createSession(t, fresh, "s3", "carol", "a-3", 600)
	if _, err := fresh.Logout("s2", 200); err != nil {
		t.Fatalf("Logout(s2, 200) after restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-session-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSessionSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSessionSnapshot", i, len(payload), err)
		}
		if got, ok := fresh.SessionOf("s1"); !ok || got != view {
			t.Fatalf("SessionOf(s1) after rejected payload %d = %+v/%v, want the session unchanged", i, got, ok)
		}
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Created != 3 || stats.Reissued != 1 || stats.LoggedOut != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() after restore = %+v, want the source counters continued", stats)
	}
}

func TestParallelCreatesOnDistinctSessions(t *testing.T) {
	store := newStore(t)
	subjects := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(subjects))
	for i, subject := range subjects {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			sessionID := "s" + strconv.Itoa(index)
			assertionID := "a" + strconv.Itoa(index)
			if _, err := store.Create(sessionSpec(sessionID, name, assertionID, 400)); err != nil {
				failures <- err
			}
		}(i, subject)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel create: %v", err)
	}
	for i, subject := range subjects {
		view, ok := store.SessionOf("s" + strconv.Itoa(i))
		if !ok || view.Subject != subject || view.Assertions != 1 {
			t.Fatalf("SessionOf(s%d) = %+v/%v, want one session of %s", i, view, ok, subject)
		}
		if byAssertion, ok := store.SessionByAssertion("a" + strconv.Itoa(i)); !ok || byAssertion.SessionID != "s"+strconv.Itoa(i) {
			t.Fatalf("SessionByAssertion(a%d) = %+v/%v, want the matching session", i, byAssertion, ok)
		}
	}
	if got := store.ActiveSessions(); got != 6 {
		t.Fatalf("ActiveSessions() = %d, want 6", got)
	}
	if got := store.AssertionCount(); got != 6 {
		t.Fatalf("AssertionCount() = %d, want 6", got)
	}
	if got := store.Subjects(); len(got) != 6 {
		t.Fatalf("Subjects() = %v, want six subjects", got)
	}
	stats := store.Stats()
	if stats.Created != 6 || stats.Sessions != 6 || stats.Assertions != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six created sessions", stats)
	}
	if got := store.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}
