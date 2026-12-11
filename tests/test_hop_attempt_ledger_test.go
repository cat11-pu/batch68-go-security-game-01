package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-redirect-chain-follow"
)

func testEdgeLimits() impl.EdgeLimits {
	return impl.EdgeLimits{
		MaxAttempts:   6,
		MaxHops:       4,
		MaxOriginHops: 3,
		MaxURLLength:  2048,
		RequireSecure: true,
	}
}

func openTestAttempt(t *testing.T, l *impl.HopAttemptLedger, attemptID, method, originURL string) impl.AttemptView {
	t.Helper()
	view, err := l.OpenAttempt(attemptID, method, originURL)
	if err != nil {
		t.Fatalf("OpenAttempt(%q, %q, %q): %v", attemptID, method, originURL, err)
	}
	return view
}

func offerTestHop(t *testing.T, l *impl.HopAttemptLedger, attemptID string, status int, targetURL string) impl.HopVerdict {
	t.Helper()
	verdict, err := l.OfferHop(attemptID, status, targetURL)
	if err != nil {
		t.Fatalf("OfferHop(%q, %d, %q): %v", attemptID, status, targetURL, err)
	}
	return verdict
}

func settleTestHop(t *testing.T, l *impl.HopAttemptLedger, attemptID string, ordinal int) impl.Leg {
	t.Helper()
	leg, err := l.SettleHop(attemptID, ordinal)
	if err != nil {
		t.Fatalf("SettleHop(%q, %d): %v", attemptID, ordinal, err)
	}
	return leg
}

func TestFreshLedgerHasNoAttemptsOrQuota(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	if got := l.Limits(); got != testEdgeLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testEdgeLimits())
	}
	if active := l.ActiveCount(); active != 0 {
		t.Fatalf("ActiveCount() = %d, want 0", active)
	}
	if _, ok := l.AttemptOf("req-1"); ok {
		t.Fatal("AttemptOf returned an attempt for an empty ledger")
	}
	if hops := l.OriginHops("api.example.com"); hops != 0 {
		t.Fatalf("OriginHops() = %d, want 0", hops)
	}
	if stats := l.Stats(); stats.Opened != 0 || stats.Offers != 0 || stats.Settles != 0 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestApplyLimitsReplacesBoundsAndRejectsInvalid(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	want := impl.EdgeLimits{
		MaxAttempts:   16,
		MaxHops:       8,
		MaxOriginHops: 6,
		MaxURLLength:  4096,
		RequireSecure: false,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := []impl.EdgeLimits{
		{MaxAttempts: 0, MaxHops: 4, MaxOriginHops: 3, MaxURLLength: 2048},
		{MaxAttempts: 6, MaxHops: 0, MaxOriginHops: 3, MaxURLLength: 2048},
		{MaxAttempts: 6, MaxHops: 4, MaxOriginHops: 0, MaxURLLength: 2048},
		{MaxAttempts: 6, MaxHops: 4, MaxOriginHops: 3, MaxURLLength: 0},
	}
	for i, limits := range bad {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("bad limits %d: ApplyLimits error = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() after rejected changes = %+v, want %+v", got, want)
	}
}

func TestOpenAttemptStartsPendingWithEpoch(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	view := openTestAttempt(t, l, "req-1", "POST", "https://api.example.com/v1/jobs")
	want := impl.AttemptView{
		AttemptID: "req-1",
		Method:    "POST",
		Origin:    "api.example.com",
		Epoch:     1,
		State:     impl.AttemptPending,
		Hops:      0,
		Pending:   0,
		FinalURL:  "",
		Reason:    "",
	}
	if view != want {
		t.Fatalf("OpenAttempt = %+v, want %+v", view, want)
	}
	stored, ok := l.AttemptOf("req-1")
	if !ok || stored != want {
		t.Fatalf("AttemptOf = %+v/%v, want the open attempt", stored, ok)
	}
	if state := l.StateOf("req-1"); state != impl.AttemptPending {
		t.Fatalf("StateOf = %q, want %q", state, impl.AttemptPending)
	}
	if active := l.ActiveCount(); active != 1 {
		t.Fatalf("ActiveCount() = %d, want 1", active)
	}
	if stats := l.Stats(); stats.Active != 1 || stats.Opened != 1 {
		t.Fatalf("Stats() = %+v, want one open attempt", stats)
	}
}

func TestOfferHopStagesMethodRewrite(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "POST", "https://api.example.com/v1/jobs")
	target := "https://api.example.com/v1/jobs/42"
	verdict := offerTestHop(t, l, "req-1", 303, target)
	want := impl.HopVerdict{
		AttemptID: "req-1",
		Ordinal:   1,
		FromURL:   "https://api.example.com/v1/jobs",
		TargetURL: target,
		Status:    303,
		Method:    "GET",
		Epoch:     1,
	}
	if verdict.AttemptID != want.AttemptID || verdict.Ordinal != want.Ordinal ||
		verdict.FromURL != want.FromURL || verdict.TargetURL != want.TargetURL ||
		verdict.Status != want.Status || verdict.Method != want.Method || verdict.Epoch != want.Epoch {
		t.Fatalf("OfferHop = %+v, want %+v", verdict, want)
	}
	if verdict.Compared <= 0 || verdict.Compared > 10 {
		t.Fatalf("OfferHop compared %d visited records, want 1..10", verdict.Compared)
	}
	pending, ok := l.PendingOffer("req-1")
	if !ok || pending.Ordinal != 1 || pending.TargetURL != target {
		t.Fatalf("PendingOffer = %+v/%v, want the staged hop", pending, ok)
	}
	attempt, ok := l.AttemptOf("req-1")
	if !ok || attempt.Pending != 1 || attempt.Hops != 0 || attempt.State != impl.AttemptPending {
		t.Fatalf("AttemptOf = %+v/%v, want one staged hop and no settled hop", attempt, ok)
	}
	if stats := l.Stats(); stats.Offers != 1 || stats.Settles != 0 {
		t.Fatalf("Stats() = %+v, want one offer and no settle", stats)
	}
}

func TestSettleHopCommitsLegAndAdvances(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "POST", "https://api.example.com/v1/jobs")
	target := "https://api.example.com/v1/jobs/42"
	offerTestHop(t, l, "req-1", 303, target)
	leg := settleTestHop(t, l, "req-1", 1)
	if leg.Ordinal != 1 || leg.FromURL != "https://api.example.com/v1/jobs" || leg.ToURL != target {
		t.Fatalf("SettleHop = %+v, want the settled first hop", leg)
	}
	if leg.Status != 303 || leg.Method != "GET" || leg.State != impl.LegSettled || leg.Epoch != 1 {
		t.Fatalf("SettleHop = %+v, want the rewritten settled leg", leg)
	}
	stored, ok := l.LegAt("req-1", 1)
	if !ok || stored != leg {
		t.Fatalf("LegAt = %+v/%v, want the settled leg", stored, ok)
	}
	if legs := l.LegsOf("req-1"); len(legs) != 1 || legs[0] != leg {
		t.Fatalf("LegsOf = %+v, want the settled leg", legs)
	}
	attempt, ok := l.AttemptOf("req-1")
	if !ok || attempt.Hops != 1 || attempt.Pending != 0 || attempt.State != impl.AttemptAdvanced {
		t.Fatalf("AttemptOf = %+v/%v, want one settled hop in the advanced state", attempt, ok)
	}
	if hops := l.OriginHops("api.example.com"); hops != 1 {
		t.Fatalf("OriginHops() = %d, want 1", hops)
	}
	if _, ok := l.PendingOffer("req-1"); ok {
		t.Fatal("PendingOffer still reports the settled hop")
	}
	if stats := l.Stats(); stats.Settles != 1 || stats.Advanced != 1 {
		t.Fatalf("Stats() = %+v, want one settle and one advance", stats)
	}
}

func TestCompleteAttemptFixesFinalURLAndRejectsFurtherHops(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "POST", "https://api.example.com/v1/jobs")
	offerTestHop(t, l, "req-1", 301, "https://api.example.com/v1/jobs/42")
	settleTestHop(t, l, "req-1", 1)
	offerTestHop(t, l, "req-1", 308, "https://cdn.example.com/blob")
	settleTestHop(t, l, "req-1", 2)
	view, err := l.CompleteAttempt("req-1")
	if err != nil {
		t.Fatalf("CompleteAttempt: %v", err)
	}
	if view.State != impl.AttemptCompleted || view.FinalURL != "https://cdn.example.com/blob" || view.Hops != 2 {
		t.Fatalf("CompleteAttempt = %+v, want the completed attempt fixed at the last target", view)
	}
	if final := l.FinalURLOf("req-1"); final != "https://cdn.example.com/blob" {
		t.Fatalf("FinalURLOf = %q, want the last target", final)
	}
	if _, err := l.OfferHop("req-1", 301, "https://api.example.com/late"); !errors.Is(err, impl.ErrAttemptTerminal) {
		t.Fatalf("offer after completion = %v, want ErrAttemptTerminal", err)
	}
	if _, err := l.FailAttempt("req-1", "late"); !errors.Is(err, impl.ErrAttemptTerminal) {
		t.Fatalf("fail after completion = %v, want ErrAttemptTerminal", err)
	}
	openTestAttempt(t, l, "req-2", "GET", "https://api.example.com/other")
	offerTestHop(t, l, "req-2", 302, "https://api.example.com/other/1")
	failed, err := l.FailAttempt("req-2", "origin refused the connection")
	if err != nil {
		t.Fatalf("FailAttempt: %v", err)
	}
	if failed.State != impl.AttemptFailed || failed.Reason != "origin refused the connection" || failed.Pending != 0 {
		t.Fatalf("FailAttempt = %+v, want the failed attempt with its reason", failed)
	}
	if _, err := l.OfferHop("req-2", 301, "https://api.example.com/other/2"); !errors.Is(err, impl.ErrAttemptTerminal) {
		t.Fatalf("offer after failure = %v, want ErrAttemptTerminal", err)
	}
	if stats := l.Stats(); stats.Completed != 1 || stats.Failed != 1 {
		t.Fatalf("Stats() = %+v, want one completed and one failed attempt", stats)
	}
}

func TestRollbackHopKeepsBudgetAndQuota(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "POST", "https://api.example.com/v1/jobs")
	target := "https://api.example.com/v1/jobs/42"
	offerTestHop(t, l, "req-1", 302, target)
	leg, err := l.RollbackHop("req-1", 1)
	if err != nil {
		t.Fatalf("RollbackHop: %v", err)
	}
	if leg.Ordinal != 1 || leg.State != impl.LegRolledBack || leg.ToURL != target {
		t.Fatalf("RollbackHop = %+v, want the rolled back first hop", leg)
	}
	attempt, ok := l.AttemptOf("req-1")
	if !ok || attempt.Hops != 0 || attempt.Pending != 0 || attempt.State != impl.AttemptPending {
		t.Fatalf("AttemptOf = %+v/%v, want the uncommitted attempt after rollback", attempt, ok)
	}
	if hops := l.OriginHops("api.example.com"); hops != 0 {
		t.Fatalf("OriginHops() = %d, want no quota consumed by a rolled back hop", hops)
	}
	if _, ok := l.LegAt("req-1", 1); ok {
		t.Fatal("LegAt reports a rolled back hop as a settled leg")
	}
	verdict := offerTestHop(t, l, "req-1", 307, target)
	if verdict.Method != "POST" || verdict.Ordinal != 1 {
		t.Fatalf("OfferHop after rollback = %+v, want the preserved POST method at ordinal 1", verdict)
	}
	settled := settleTestHop(t, l, "req-1", 1)
	if settled.Method != "POST" || settled.State != impl.LegSettled {
		t.Fatalf("SettleHop after rollback = %+v, want the settled POST leg", settled)
	}
	if stats := l.Stats(); stats.Rollbacks != 1 || stats.Settles != 1 {
		t.Fatalf("Stats() = %+v, want one rollback and one settle", stats)
	}
}

func TestOfferRejectsPendingAndLoopTargets(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "GET", "https://api.example.com/v1/jobs")
	target := "https://api.example.com/v1/jobs/42"
	offerTestHop(t, l, "req-1", 301, target)
	if _, err := l.OfferHop("req-1", 301, "https://api.example.com/v1/jobs/43"); !errors.Is(err, impl.ErrHopPending) {
		t.Fatalf("second offer while one is pending = %v, want ErrHopPending", err)
	}
	if _, err := l.RollbackHop("req-1", 1); err != nil {
		t.Fatalf("RollbackHop: %v", err)
	}
	offerTestHop(t, l, "req-1", 301, target)
	settleTestHop(t, l, "req-1", 1)
	if _, err := l.OfferHop("req-1", 301, target); !errors.Is(err, impl.ErrHopLoop) {
		t.Fatalf("re-offering a visited target = %v, want ErrHopLoop", err)
	}
	if _, err := l.OfferHop("req-1", 301, "https://api.example.com/v1/jobs"); !errors.Is(err, impl.ErrHopLoop) {
		t.Fatalf("offering the origin = %v, want ErrHopLoop", err)
	}
	if stats := l.Stats(); stats.LoopRejects != 2 {
		t.Fatalf("Stats() = %+v, want two loop rejections", stats)
	}
}

func TestOfferRejectsBadStatusDowngradeAndURL(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "POST", "https://api.example.com/v1/jobs")
	if _, err := l.OfferHop("req-1", 200, "https://api.example.com/ok"); !errors.Is(err, impl.ErrStatusNotRedirect) {
		t.Fatalf("offer with status 200 = %v, want ErrStatusNotRedirect", err)
	}
	if _, err := l.OfferHop("req-1", 304, "https://api.example.com/cached"); !errors.Is(err, impl.ErrStatusNotRedirect) {
		t.Fatalf("offer with status 304 = %v, want ErrStatusNotRedirect", err)
	}
	if _, err := l.OfferHop("req-1", 301, "http://api.example.com/plain"); !errors.Is(err, impl.ErrSchemeDowngrade) {
		t.Fatalf("offer that downgrades to http = %v, want ErrSchemeDowngrade", err)
	}
	if _, err := l.OfferHop("req-1", 301, ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("offer with an empty target = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OfferHop("req-1", 301, "/relative/path"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("offer with a relative target = %v, want ErrInvalidArgument", err)
	}
	long := "https://api.example.com/" + strings.Repeat("a", 3000)
	if _, err := l.OfferHop("req-1", 301, long); !errors.Is(err, impl.ErrURLLength) {
		t.Fatalf("offer with an over long target = %v, want ErrURLLength", err)
	}
	if stats := l.Stats(); stats.Rejected < 5 {
		t.Fatalf("Stats() = %+v, want at least five rejections", stats)
	}
	if attempt, ok := l.AttemptOf("req-1"); !ok || attempt.Pending != 0 || attempt.Hops != 0 {
		t.Fatalf("AttemptOf = %+v/%v, want the untouched attempt", attempt, ok)
	}
}

func TestOpenRejectsDuplicateAndAttemptCap(t *testing.T) {
	limits := testEdgeLimits()
	limits.MaxAttempts = 2
	l := impl.NewHopAttemptLedger(limits)
	if _, err := l.OpenAttempt("", "GET", "https://api.example.com/x"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty attempt identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenAttempt("req-x", "TRACE", "https://api.example.com/x"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("unsupported method = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenAttempt("req-x", "GET", "/relative"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("relative origin = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenAttempt("req-x", "GET", "http://api.example.com/x"); !errors.Is(err, impl.ErrSchemeDowngrade) {
		t.Fatalf("insecure origin = %v, want ErrSchemeDowngrade", err)
	}
	openTestAttempt(t, l, "req-1", "GET", "https://api.example.com/x")
	openTestAttempt(t, l, "req-2", "GET", "https://api.example.com/y")
	if _, err := l.OpenAttempt("req-1", "GET", "https://api.example.com/z"); !errors.Is(err, impl.ErrAttemptExists) {
		t.Fatalf("duplicate attempt = %v, want ErrAttemptExists", err)
	}
	if _, err := l.OpenAttempt("req-3", "GET", "https://api.example.com/z"); !errors.Is(err, impl.ErrAttemptCap) {
		t.Fatalf("attempt over the cap = %v, want ErrAttemptCap", err)
	}
	if stats := l.Stats(); stats.Opened != 2 || stats.Active != 2 {
		t.Fatalf("Stats() = %+v, want two open attempts", stats)
	}
}

func TestOriginQuotaAndHopBudget(t *testing.T) {
	limits := testEdgeLimits()
	limits.MaxHops = 4
	limits.MaxOriginHops = 2
	l := impl.NewHopAttemptLedger(limits)
	openTestAttempt(t, l, "req-1", "GET", "https://api.example.com/jobs")
	offerTestHop(t, l, "req-1", 301, "https://api.example.com/a")
	settleTestHop(t, l, "req-1", 1)
	offerTestHop(t, l, "req-1", 301, "https://api.example.com/b")
	settleTestHop(t, l, "req-1", 2)
	if hops := l.OriginHops("api.example.com"); hops != 2 {
		t.Fatalf("OriginHops() = %d, want 2", hops)
	}
	if _, err := l.OfferHop("req-1", 301, "https://api.example.com/c"); !errors.Is(err, impl.ErrOriginQuota) {
		t.Fatalf("offer over the origin quota = %v, want ErrOriginQuota", err)
	}

	short := testEdgeLimits()
	short.MaxHops = 2
	short.MaxOriginHops = 8
	m := impl.NewHopAttemptLedger(short)
	openTestAttempt(t, m, "req-1", "GET", "https://api.example.com/jobs")
	offerTestHop(t, m, "req-1", 301, "https://a.example.com/one")
	settleTestHop(t, m, "req-1", 1)
	offerTestHop(t, m, "req-1", 301, "https://b.example.com/two")
	settleTestHop(t, m, "req-1", 2)
	if _, err := m.OfferHop("req-1", 301, "https://c.example.com/three"); !errors.Is(err, impl.ErrHopBudget) {
		t.Fatalf("offer over the hop budget = %v, want ErrHopBudget", err)
	}
	if stats := m.Stats(); stats.BudgetRejects != 1 {
		t.Fatalf("Stats() = %+v, want one budget rejection", stats)
	}
}

func TestRetireRejectsLateOffersAndReopensEpoch(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "GET", "https://api.example.com/jobs")
	offerTestHop(t, l, "req-1", 301, "https://api.example.com/a")
	settleTestHop(t, l, "req-1", 1)
	retired, err := l.RetireAttempt("req-1")
	if err != nil {
		t.Fatalf("RetireAttempt: %v", err)
	}
	if retired.State != impl.AttemptRetired || retired.Epoch != 1 || retired.Hops != 1 {
		t.Fatalf("RetireAttempt = %+v, want the retired first-generation attempt", retired)
	}
	if _, ok := l.AttemptOf("req-1"); ok {
		t.Fatal("AttemptOf still reports the retired attempt")
	}
	if legs := l.LegsOf("req-1"); len(legs) != 0 {
		t.Fatalf("LegsOf after retire = %+v, want no legs", legs)
	}
	if _, err := l.OfferHop("req-1", 301, "https://api.example.com/b"); !errors.Is(err, impl.ErrAttemptUnknown) {
		t.Fatalf("offer to a retired attempt = %v, want ErrAttemptUnknown", err)
	}
	reopened := openTestAttempt(t, l, "req-1", "GET", "https://api.example.com/jobs")
	if reopened.Epoch <= retired.Epoch || reopened.Hops != 0 || reopened.State != impl.AttemptPending {
		t.Fatalf("reopened attempt = %+v, want a later epoch with no hops", reopened)
	}
	if hops := l.OriginHops("api.example.com"); hops != 1 {
		t.Fatalf("OriginHops() = %d, want the quota of the retired attempt preserved", hops)
	}
	if stats := l.Stats(); stats.Retired != 1 || stats.Opened != 2 {
		t.Fatalf("Stats() = %+v, want one retirement and two opens", stats)
	}
}

func TestExportLedgerResumesQuotaAndPendingOffer(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "POST", "https://api.example.com/v1/jobs")
	offerTestHop(t, l, "req-1", 303, "https://api.example.com/v1/jobs/42")
	settleTestHop(t, l, "req-1", 1)
	offerTestHop(t, l, "req-1", 307, "https://cdn.example.com/blob")
	settleTestHop(t, l, "req-1", 2)
	if _, err := l.CompleteAttempt("req-1"); err != nil {
		t.Fatalf("CompleteAttempt: %v", err)
	}
	openTestAttempt(t, l, "req-2", "GET", "https://api.example.com/v1/jobs")
	offerTestHop(t, l, "req-2", 301, "https://api.example.com/v1/jobs/7")
	settleTestHop(t, l, "req-2", 1)
	offerTestHop(t, l, "req-2", 308, "https://cdn.example.com/blob2")
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}
	target := impl.NewHopAttemptLedger(impl.EdgeLimits{
		MaxAttempts:   1,
		MaxHops:       1,
		MaxOriginHops: 1,
		MaxURLLength:  8,
	})
	if err := target.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if got := target.Limits(); got != testEdgeLimits() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testEdgeLimits())
	}
	first, ok := target.AttemptOf("req-1")
	if !ok || first.State != impl.AttemptCompleted || first.FinalURL != "https://cdn.example.com/blob" || first.Hops != 2 {
		t.Fatalf("AttemptOf(req-1) after load = %+v/%v, want the completed attempt", first, ok)
	}
	second, ok := target.AttemptOf("req-2")
	if !ok || second.State != impl.AttemptAdvanced || second.Hops != 1 || second.Pending != 1 {
		t.Fatalf("AttemptOf(req-2) after load = %+v/%v, want the advanced attempt with a pending offer", second, ok)
	}
	if legs := target.LegsOf("req-1"); len(legs) != 2 || legs[1].ToURL != "https://cdn.example.com/blob" {
		t.Fatalf("LegsOf(req-1) after load = %+v, want two settled legs", legs)
	}
	if hops := target.OriginHops("api.example.com"); hops != 2 {
		t.Fatalf("OriginHops(api) after load = %d, want 2", hops)
	}
	if hops := target.OriginHops("cdn.example.com"); hops != 1 {
		t.Fatalf("OriginHops(cdn) after load = %d, want 1", hops)
	}
	settled := settleTestHop(t, target, "req-2", 2)
	if settled.ToURL != "https://cdn.example.com/blob2" || settled.State != impl.LegSettled {
		t.Fatalf("SettleHop after load = %+v, want the restored pending offer settled", settled)
	}
	if _, err := target.OfferHop("req-1", 301, "https://api.example.com/late"); !errors.Is(err, impl.ErrAttemptTerminal) {
		t.Fatalf("offer on the restored completed attempt = %v, want ErrAttemptTerminal", err)
	}
	if stats := target.Stats(); stats.Settles != 4 || stats.Completed != 1 {
		t.Fatalf("Stats() after load = %+v, want the restored counters plus one settle", stats)
	}
}

func TestLoadLedgerRejectsMalformedPayloads(t *testing.T) {
	l := impl.NewHopAttemptLedger(testEdgeLimits())
	openTestAttempt(t, l, "req-1", "GET", "https://api.example.com/jobs")
	offerTestHop(t, l, "req-1", 301, "https://api.example.com/a")
	settleTestHop(t, l, "req-1", 1)
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-hop-ledger"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		attempt, ok := l.AttemptOf("req-1")
		if !ok || attempt.Hops != 1 || attempt.State != impl.AttemptAdvanced {
			t.Fatalf("attempt after rejected payload %d = %+v/%v, want the untouched attempt", i, attempt, ok)
		}
		if hops := l.OriginHops("api.example.com"); hops != 1 {
			t.Fatalf("OriginHops after rejected payload %d = %d, want 1", i, hops)
		}
	}
}

func TestConcurrentDifferentAttemptsOffer(t *testing.T) {
	limits := testEdgeLimits()
	limits.MaxAttempts = 16
	limits.MaxOriginHops = 4
	l := impl.NewHopAttemptLedger(limits)
	const workers = 8
	for i := 0; i < workers; i++ {
		openTestAttempt(t, l, fmt.Sprintf("req-c%02d", i), "GET", fmt.Sprintf("https://host-%02d.example.com/start", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("req-c%02d", i)
			target := fmt.Sprintf("https://host-%02d.example.com/next", i)
			if _, err := l.OfferHop(id, 308, target); err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = l.SettleHop(id, 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("attempt %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("req-c%02d", i)
		attempt, ok := l.AttemptOf(id)
		if !ok || attempt.Hops != 1 || attempt.Pending != 0 || attempt.State != impl.AttemptAdvanced {
			t.Fatalf("AttemptOf(%q) = %+v/%v, want one settled hop", id, attempt, ok)
		}
		if hops := l.OriginHops(fmt.Sprintf("host-%02d.example.com", i)); hops != 1 {
			t.Fatalf("OriginHops(%q) = %d, want 1", id, hops)
		}
	}
	if stats := l.Stats(); stats.Settles != workers || stats.Offers != workers || stats.Active != workers {
		t.Fatalf("Stats() = %+v, want %d settles and offers", stats, workers)
	}
}

func TestWideOfferMeetsBudget(t *testing.T) {
	const attempts = 50000
	const settledLegs = 100000
	const compareBudget = 10
	limits := impl.EdgeLimits{
		MaxAttempts:   attempts + 8,
		MaxHops:       2,
		MaxOriginHops: settledLegs + 8,
		MaxURLLength:  512,
		RequireSecure: true,
	}
	l := impl.NewHopAttemptLedger(limits)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < attempts; i++ {
		id := fmt.Sprintf("req-%06d", i)
		origin := fmt.Sprintf("https://host-%06d.example.com/start", i)
		if _, err := l.OpenAttempt(id, "POST", origin); err != nil {
			t.Fatalf("OpenAttempt(%q): %v", id, err)
		}
		for hop := 1; hop <= 2; hop++ {
			target := fmt.Sprintf("https://host-%06d.example.com/hop%d", i, hop)
			if _, err := l.OfferHop(id, 308, target); err != nil {
				t.Fatalf("OfferHop(%q, hop %d): %v", id, hop, err)
			}
			if _, err := l.SettleHop(id, hop); err != nil {
				t.Fatalf("SettleHop(%q, hop %d): %v", id, hop, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
		t.Fatalf("%d attempts and %d legs use %d bytes, want at most 72 MiB", attempts, settledLegs, used)
	}
	if stats := l.Stats(); stats.Settles != settledLegs {
		t.Fatalf("Stats() = %+v, want %d settled legs", stats, settledLegs)
	}
	openTestAttempt(t, l, "probe", "GET", "https://probe.example.com/start")
	const probes = 2000
	latencies := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		target := fmt.Sprintf("https://probe.example.com/target-%d", i)
		start := time.Now()
		verdict, err := l.OfferHop("probe", 307, target)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("OfferHop(probe): %v", err)
		}
		if verdict.Compared <= 0 || verdict.Compared > compareBudget {
			t.Fatalf("OfferHop(probe) compared %d visited records, want 1..%d", verdict.Compared, compareBudget)
		}
		if _, err := l.RollbackHop("probe", verdict.Ordinal); err != nil {
			t.Fatalf("RollbackHop(probe): %v", err)
		}
		latencies = append(latencies, elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[len(latencies)*99/100-1]
	if p99 > 180*time.Microsecond {
		t.Fatalf("%d attempts p99 offer = %v, want at most 180us", attempts, p99)
	}
}
