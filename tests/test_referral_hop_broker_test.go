package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-ldap-referral-bind"
)

func testBindLimits() impl.BindLimits {
	return impl.BindLimits{
		MaxDirectories:            4,
		MaxPrincipalsPerDirectory: 4,
		MaxSessions:               8,
		MaxHops:                   4,
		MaxTickets:                8,
	}
}

func mustAnchor(t *testing.T, b *impl.ReferralHopBroker, id string) impl.AnchorView {
	t.Helper()
	view, err := b.AnchorDirectory(id)
	if err != nil {
		t.Fatalf("AnchorDirectory(%q) failed: %v", id, err)
	}
	return view
}

func mustEnroll(t *testing.T, b *impl.ReferralHopBroker, directory, dn string) {
	t.Helper()
	if err := b.EnrollPrincipal(directory, dn, "s3cret"); err != nil {
		t.Fatalf("EnrollPrincipal(%q, %q) failed: %v", directory, dn, err)
	}
}

func mustOpen(t *testing.T, b *impl.ReferralHopBroker, directory, dn string) impl.SessionView {
	t.Helper()
	view, err := b.OpenSession(directory, dn, "s3cret")
	if err != nil {
		t.Fatalf("OpenSession(%q, %q) failed: %v", directory, dn, err)
	}
	return view
}

func mustIssue(t *testing.T, b *impl.ReferralHopBroker, sessionID, directory, dn string) impl.ContinuationView {
	t.Helper()
	view, err := b.IssueContinuation(sessionID, directory, dn)
	if err != nil {
		t.Fatalf("IssueContinuation(%q, %q, %q) failed: %v", sessionID, directory, dn, err)
	}
	return view
}

func TestApplyLimitsRaisesHopBudget(t *testing.T) {
	limits := testBindLimits()
	limits.MaxHops = 1
	b := impl.NewReferralHopBroker(limits)
	next := testBindLimits()
	next.MaxHops = 3
	if err := b.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := b.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	mustAnchor(t, b, "corp")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	if session.HopBudget != 3 {
		t.Fatalf("session hop budget = %d, want 3", session.HopBudget)
	}
}

func TestApplyLimitsRejectsUnusableBounds(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	cases := []impl.BindLimits{
		{MaxDirectories: 0, MaxPrincipalsPerDirectory: 4, MaxSessions: 8, MaxHops: 4, MaxTickets: 8},
		{MaxDirectories: 4, MaxPrincipalsPerDirectory: 0, MaxSessions: 8, MaxHops: 4, MaxTickets: 8},
		{MaxDirectories: 4, MaxPrincipalsPerDirectory: 4, MaxSessions: 0, MaxHops: 4, MaxTickets: 8},
		{MaxDirectories: 4, MaxPrincipalsPerDirectory: 4, MaxSessions: 8, MaxHops: 0, MaxTickets: 8},
		{MaxDirectories: 4, MaxPrincipalsPerDirectory: 4, MaxSessions: 8, MaxHops: 4, MaxTickets: 0},
	}
	for i, limits := range cases {
		if err := b.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := b.Limits(); got != testBindLimits() {
		t.Fatalf("Limits() = %+v, want the original limits", got)
	}
}

func TestApplyLimitsRejectsShrinkBelowUsage(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustEnroll(t, b, "corp", "cn=alice")
	mustEnroll(t, b, "corp", "cn=bob")
	first := mustOpen(t, b, "corp", "cn=alice")
	mustOpen(t, b, "corp", "cn=bob")
	shrink := testBindLimits()
	shrink.MaxSessions = 1
	if err := b.ApplyLimits(shrink); !errors.Is(err, impl.ErrLimitsShrink) {
		t.Fatalf("shrunken session cap error = %v, want ErrLimitsShrink", err)
	}
	if got := b.Limits(); got != testBindLimits() {
		t.Fatalf("Limits() = %+v, want the original limits", got)
	}
	if count := b.SessionCount(); count != 2 {
		t.Fatalf("SessionCount = %d, want 2 for session %q", count, first.ID)
	}
}

func TestAnchorDirectoryStartsAtRevisionOne(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	view := mustAnchor(t, b, "corp")
	if view.ID != "corp" || view.Revision != 1 || view.State != impl.DirectoryAnchored {
		t.Fatalf("anchor view = %+v, want corp at anchored revision 1", view)
	}
	if view.Principals != 0 || view.Sessions != 0 {
		t.Fatalf("anchor counts = %+v, want zero principals and sessions", view)
	}
	if stored, ok := b.AnchorAt("corp"); !ok || stored.Revision != 1 {
		t.Fatalf("AnchorAt = %+v/%v, want revision 1", stored, ok)
	}
	if _, err := b.AnchorDirectory("corp"); !errors.Is(err, impl.ErrDirectoryExists) {
		t.Fatalf("duplicate anchor error = %v, want ErrDirectoryExists", err)
	}
}

func TestOpenSessionSetsHopBudgetAndState(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	if session.Directory != "corp" || session.DN != "cn=alice" || session.State != impl.SessionOpen {
		t.Fatalf("session = %+v, want an open corp/cn=alice session", session)
	}
	if session.Hops != 0 || session.HopBudget != 4 {
		t.Fatalf("session hops = %d/%d, want 0/4", session.Hops, session.HopBudget)
	}
	if stored, ok := b.SessionAt(session.ID); !ok || stored.State != impl.SessionOpen {
		t.Fatalf("SessionAt = %+v/%v, want the open session", stored, ok)
	}
	if count := b.SessionCount(); count != 1 {
		t.Fatalf("SessionCount = %d, want 1", count)
	}
}

func TestFollowContinuationAdvancesSession(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	ticket := mustIssue(t, b, session.ID, "branch", "cn=alice")
	hop, err := b.FollowContinuation(session.ID, ticket.ID)
	if err != nil {
		t.Fatalf("FollowContinuation failed: %v", err)
	}
	if hop.Directory != "branch" || hop.DN != "cn=alice" || hop.Ordinal != 1 {
		t.Fatalf("hop = %+v, want branch/cn=alice at ordinal 1", hop)
	}
	stored, ok := b.SessionAt(session.ID)
	if !ok || stored.State != impl.SessionFollowing || stored.Hops != 1 {
		t.Fatalf("session after follow = %+v/%v, want following with one hop", stored, ok)
	}
}

func TestSettleSessionReportsResolvedDN(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	ticket := mustIssue(t, b, session.ID, "branch", "cn=alice")
	if _, err := b.FollowContinuation(session.ID, ticket.ID); err != nil {
		t.Fatalf("FollowContinuation failed: %v", err)
	}
	outcome, err := b.SettleSession(session.ID)
	if err != nil {
		t.Fatalf("SettleSession failed: %v", err)
	}
	if outcome.Session != session.ID || outcome.Directory != "branch" || outcome.DN != "cn=alice" {
		t.Fatalf("outcome = %+v, want the resolved branch/cn=alice session", outcome)
	}
	if outcome.Hops != 1 || outcome.Revision != 1 {
		t.Fatalf("outcome hops/revision = %d/%d, want 1/1", outcome.Hops, outcome.Revision)
	}
	if stored, ok := b.SessionAt(session.ID); !ok || stored.State != impl.SessionSettled {
		t.Fatalf("session after settle = %+v/%v, want settled", stored, ok)
	}
}

func TestFollowRejectsUnknownTicket(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	if _, err := b.FollowContinuation(session.ID, "ticket-missing"); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketUnknown", err)
	}
	if stored, ok := b.SessionAt(session.ID); !ok || stored.Hops != 0 {
		t.Fatalf("session after rejected ticket = %+v/%v, want zero hops", stored, ok)
	}
}

func TestFollowRejectsReusedTicket(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	ticket := mustIssue(t, b, session.ID, "branch", "cn=alice")
	if _, err := b.FollowContinuation(session.ID, ticket.ID); err != nil {
		t.Fatalf("first follow failed: %v", err)
	}
	if _, err := b.FollowContinuation(session.ID, ticket.ID); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("reused ticket error = %v, want ErrTicketConsumed", err)
	}
	if stored, ok := b.SessionAt(session.ID); !ok || stored.Hops != 1 {
		t.Fatalf("session hops = %+v/%v, want exactly one hop", stored, ok)
	}
}

func TestFollowRejectsStaleAnchorTicket(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	ticket := mustIssue(t, b, session.ID, "branch", "cn=alice")
	rotated, err := b.RotateAnchor("branch")
	if err != nil {
		t.Fatalf("RotateAnchor failed: %v", err)
	}
	if rotated.Revision != 2 {
		t.Fatalf("branch revision = %d, want 2", rotated.Revision)
	}
	if _, err := b.FollowContinuation(session.ID, ticket.ID); !errors.Is(err, impl.ErrAnchorStale) {
		t.Fatalf("stale anchor ticket error = %v, want ErrAnchorStale", err)
	}
	if stored, ok := b.SessionAt(session.ID); !ok || stored.Hops != 0 {
		t.Fatalf("session hops = %+v/%v, want zero", stored, ok)
	}
}

func TestFollowRejectsQuarantinedDirectory(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	ticket := mustIssue(t, b, session.ID, "branch", "cn=alice")
	if _, err := b.QuarantineDirectory("branch"); err != nil {
		t.Fatalf("QuarantineDirectory failed: %v", err)
	}
	if _, err := b.FollowContinuation(session.ID, ticket.ID); !errors.Is(err, impl.ErrDirectoryQuarantined) {
		t.Fatalf("quarantined directory error = %v, want ErrDirectoryQuarantined", err)
	}
	if stored, ok := b.SessionAt(session.ID); !ok || stored.Hops != 0 {
		t.Fatalf("session hops = %+v/%v, want zero", stored, ok)
	}
	if _, err := b.RestoreDirectory("branch"); err != nil {
		t.Fatalf("RestoreDirectory failed: %v", err)
	}
	if _, err := b.FollowContinuation(session.ID, ticket.ID); err != nil {
		t.Fatalf("follow after restore failed: %v", err)
	}
}

func TestOpenSessionRejectsLockedPrincipal(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustEnroll(t, b, "corp", "cn=alice")
	if err := b.LockPrincipal("corp", "cn=alice"); err != nil {
		t.Fatalf("LockPrincipal failed: %v", err)
	}
	if _, err := b.OpenSession("corp", "cn=alice", "s3cret"); !errors.Is(err, impl.ErrPrincipalLocked) {
		t.Fatalf("locked principal error = %v, want ErrPrincipalLocked", err)
	}
	if state, err := b.PrincipalState("corp", "cn=alice"); err != nil || state != impl.PrincipalLocked {
		t.Fatalf("PrincipalState = %q/%v, want locked", state, err)
	}
	if err := b.UnlockPrincipal("corp", "cn=alice"); err != nil {
		t.Fatalf("UnlockPrincipal failed: %v", err)
	}
	session := mustOpen(t, b, "corp", "cn=alice")
	if state, err := b.PrincipalState("corp", "cn=alice"); err != nil || state != impl.PrincipalEnrolled {
		t.Fatalf("PrincipalState = %q/%v, want enrolled for session %q", state, err, session.ID)
	}
}

func TestFollowEnforcesHopBudget(t *testing.T) {
	limits := testBindLimits()
	limits.MaxHops = 1
	b := impl.NewReferralHopBroker(limits)
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	first := mustIssue(t, b, session.ID, "branch", "cn=alice")
	if _, err := b.FollowContinuation(session.ID, first.ID); err != nil {
		t.Fatalf("first follow failed: %v", err)
	}
	second := mustIssue(t, b, session.ID, "branch", "cn=bob")
	if _, err := b.FollowContinuation(session.ID, second.ID); !errors.Is(err, impl.ErrHopBudget) {
		t.Fatalf("hop budget error = %v, want ErrHopBudget", err)
	}
	if stored, ok := b.SessionAt(session.ID); !ok || stored.Hops != 1 {
		t.Fatalf("session hops = %+v/%v, want 1", stored, ok)
	}
}

func TestSessionCapEnforced(t *testing.T) {
	limits := testBindLimits()
	limits.MaxSessions = 2
	b := impl.NewReferralHopBroker(limits)
	mustAnchor(t, b, "corp")
	mustEnroll(t, b, "corp", "cn=alice")
	mustEnroll(t, b, "corp", "cn=bob")
	mustEnroll(t, b, "corp", "cn=carol")
	first := mustOpen(t, b, "corp", "cn=alice")
	mustOpen(t, b, "corp", "cn=bob")
	if _, err := b.OpenSession("corp", "cn=carol", "s3cret"); !errors.Is(err, impl.ErrSessionCap) {
		t.Fatalf("over session cap error = %v, want ErrSessionCap", err)
	}
	abandoned, err := b.AbandonSession(first.ID)
	if err != nil || abandoned.State != impl.SessionAbandoned {
		t.Fatalf("AbandonSession = %+v/%v, want abandoned", abandoned, err)
	}
	mustOpen(t, b, "corp", "cn=carol")
	if count := b.SessionCount(); count != 2 {
		t.Fatalf("SessionCount = %d, want 2", count)
	}
}

func TestContinuationCapEnforced(t *testing.T) {
	limits := testBindLimits()
	limits.MaxTickets = 2
	b := impl.NewReferralHopBroker(limits)
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	session := mustOpen(t, b, "corp", "cn=alice")
	first := mustIssue(t, b, session.ID, "branch", "cn=alice")
	mustIssue(t, b, session.ID, "branch", "cn=bob")
	if _, err := b.IssueContinuation(session.ID, "branch", "cn=carol"); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("over ticket cap error = %v, want ErrTicketCap", err)
	}
	if _, err := b.FollowContinuation(session.ID, first.ID); err != nil {
		t.Fatalf("follow failed: %v", err)
	}
	mustIssue(t, b, session.ID, "branch", "cn=carol")
}

func TestExportLedgerRoundTrip(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	mustEnroll(t, b, "corp", "cn=alice")
	mustEnroll(t, b, "branch", "cn=entry")
	session := mustOpen(t, b, "corp", "cn=alice")
	ticket := mustIssue(t, b, session.ID, "branch", "cn=alice")
	if _, err := b.FollowContinuation(session.ID, ticket.ID); err != nil {
		t.Fatalf("FollowContinuation failed: %v", err)
	}
	if _, err := b.QuarantineDirectory("branch"); err != nil {
		t.Fatalf("QuarantineDirectory failed: %v", err)
	}
	data, err := b.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := impl.NewReferralHopBroker(testBindLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if view, ok := restored.AnchorAt("branch"); !ok || view.State != impl.DirectoryQuarantined || view.Revision != 1 {
		t.Fatalf("restored anchor = %+v/%v, want a quarantined revision 1 branch", view, ok)
	}
	if view, ok := restored.SessionAt(session.ID); !ok || view.State != impl.SessionFollowing || view.Hops != 1 {
		t.Fatalf("restored session = %+v/%v, want following with one hop", view, ok)
	}
	if _, err := restored.FollowContinuation(session.ID, ticket.ID); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("consumed ticket after load error = %v, want ErrTicketConsumed", err)
	}
	if _, err := restored.OpenSession("branch", "cn=entry", "s3cret"); !errors.Is(err, impl.ErrDirectoryQuarantined) {
		t.Fatalf("quarantined directory after load error = %v, want ErrDirectoryQuarantined", err)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	b := impl.NewReferralHopBroker(testBindLimits())
	mustAnchor(t, b, "corp")
	mustEnroll(t, b, "corp", "cn=alice")
	mustOpen(t, b, "corp", "cn=alice")
	data, err := b.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	for _, bad := range [][]byte{nil, data[:len(data)/2], []byte("{broken-ledger")} {
		if err := b.LoadLedger(bad); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(%q) error = %v, want ErrBadLedger", bad, err)
		}
	}
	if _, ok := b.AnchorAt("corp"); !ok {
		t.Fatalf("anchor missing after rejected loads")
	}
	if count := b.SessionCount(); count != 1 {
		t.Fatalf("SessionCount = %d, want 1", count)
	}
}

func TestConcurrentDistinctSessionFollows(t *testing.T) {
	const workers = 8
	limits := testBindLimits()
	limits.MaxPrincipalsPerDirectory = workers
	b := impl.NewReferralHopBroker(limits)
	mustAnchor(t, b, "corp")
	mustAnchor(t, b, "branch")
	sessions := make([]string, workers)
	tickets := make([]string, workers)
	for i := 0; i < workers; i++ {
		dn := fmt.Sprintf("cn=user-%02d", i)
		mustEnroll(t, b, "corp", dn)
		sessions[i] = mustOpen(t, b, "corp", dn).ID
		tickets[i] = mustIssue(t, b, sessions[i], "branch", dn).ID
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = b.FollowContinuation(sessions[i], tickets[i])
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("follow %d failed: %v", i, err)
		}
	}
	if count := b.SessionCount(); count != workers {
		t.Fatalf("SessionCount = %d, want %d", count, workers)
	}
	for i := 0; i < workers; i++ {
		view, ok := b.SessionAt(sessions[i])
		if !ok || view.Hops != 1 || view.State != impl.SessionFollowing {
			t.Fatalf("session %d after follow = %+v/%v, want following with one hop", i, view, ok)
		}
	}
}
