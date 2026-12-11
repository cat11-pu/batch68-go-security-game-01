package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-federated-account-linking"
)

func testLinkLimits() impl.LinkLimits {
	return impl.LinkLimits{
		MaxIssuers:         4,
		MaxSeatsPerAccount: 4,
		MaxOpenAssertions:  8,
		AssertionTTL:       30,
		MaxSubjectProbes:   6,
	}
}

func mustTrust(t *testing.T, d *impl.LinkingSeatDesk, id string) impl.IssuerView {
	t.Helper()
	view, err := d.TrustIssuer(id, "tenant-a")
	if err != nil {
		t.Fatalf("TrustIssuer(%q) failed: %v", id, err)
	}
	return view
}

func mustPresent(t *testing.T, d *impl.LinkingSeatDesk, account, issuer, subject string) impl.AssertionView {
	t.Helper()
	view, err := d.PresentAssertion(account, issuer, subject)
	if err != nil {
		t.Fatalf("PresentAssertion(%q, %q, %q) failed: %v", account, issuer, subject, err)
	}
	return view
}

func mustRedeem(t *testing.T, d *impl.LinkingSeatDesk, assertionID string) impl.SeatView {
	t.Helper()
	view, err := d.RedeemAssertion(assertionID)
	if err != nil {
		t.Fatalf("RedeemAssertion(%q) failed: %v", assertionID, err)
	}
	return view
}

func TestApplyLimitsRaisesSeatCap(t *testing.T) {
	limits := testLinkLimits()
	limits.MaxSeatsPerAccount = 1
	d := impl.NewLinkingSeatDesk(limits)
	next := testLinkLimits()
	next.MaxSeatsPerAccount = 3
	if err := d.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := d.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	mustTrust(t, d, "okta")
	for i := 0; i < 3; i++ {
		assertion := mustPresent(t, d, "alice", "okta", fmt.Sprintf("ext-%d", i))
		mustRedeem(t, d, assertion.ID)
	}
	if count, err := d.ActiveSeatCount("alice"); err != nil || count != 3 {
		t.Fatalf("ActiveSeatCount = %d/%v, want 3/nil", count, err)
	}
}

func TestApplyLimitsRejectsUnusableBounds(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	cases := []impl.LinkLimits{
		{MaxIssuers: 0, MaxSeatsPerAccount: 4, MaxOpenAssertions: 8, AssertionTTL: 30, MaxSubjectProbes: 6},
		{MaxIssuers: 4, MaxSeatsPerAccount: 0, MaxOpenAssertions: 8, AssertionTTL: 30, MaxSubjectProbes: 6},
		{MaxIssuers: 4, MaxSeatsPerAccount: 4, MaxOpenAssertions: 0, AssertionTTL: 30, MaxSubjectProbes: 6},
		{MaxIssuers: 4, MaxSeatsPerAccount: 4, MaxOpenAssertions: 8, AssertionTTL: 0, MaxSubjectProbes: 6},
		{MaxIssuers: 4, MaxSeatsPerAccount: 4, MaxOpenAssertions: 8, AssertionTTL: 30, MaxSubjectProbes: 0},
	}
	for i, limits := range cases {
		if err := d.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := d.Limits(); got != testLinkLimits() {
		t.Fatalf("Limits() = %+v, want the original limits", got)
	}
}

func TestApplyLimitsRejectsShrinkBelowUsage(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	for _, subject := range []string{"ext-a", "ext-b"} {
		assertion := mustPresent(t, d, "alice", "okta", subject)
		mustRedeem(t, d, assertion.ID)
	}
	shrink := testLinkLimits()
	shrink.MaxSeatsPerAccount = 1
	if err := d.ApplyLimits(shrink); !errors.Is(err, impl.ErrLimitsShrink) {
		t.Fatalf("shrunken seat cap error = %v, want ErrLimitsShrink", err)
	}
	if got := d.Limits(); got != testLinkLimits() {
		t.Fatalf("Limits() = %+v, want the original limits", got)
	}
	if count := d.SeatCount(); count != 2 {
		t.Fatalf("SeatCount = %d, want 2", count)
	}
}

func TestTrustIssuerReportsTrustedState(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	view := mustTrust(t, d, "okta")
	if view.ID != "okta" || view.Tenant != "tenant-a" || view.State != impl.IssuerTrusted || view.Seats != 0 {
		t.Fatalf("issuer view = %+v, want a trusted issuer without seats", view)
	}
	if stored, ok := d.IssuerAt("okta"); !ok || stored.State != impl.IssuerTrusted {
		t.Fatalf("IssuerAt = %+v/%v, want the trusted issuer", stored, ok)
	}
	if count := d.IssuerCount(); count != 1 {
		t.Fatalf("IssuerCount = %d, want 1", count)
	}
	if _, err := d.TrustIssuer("okta", "tenant-b"); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate issuer error = %v, want ErrIssuerExists", err)
	}
}

func TestPresentAssertionSetsExpiry(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	if err := d.AdvanceClock(10); err != nil {
		t.Fatalf("AdvanceClock failed: %v", err)
	}
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	if assertion.Account != "alice" || assertion.Issuer != "okta" || assertion.Subject != "ext-1" {
		t.Fatalf("assertion = %+v, want alice/okta/ext-1", assertion)
	}
	if assertion.State != impl.AssertionPresent || assertion.ExpiresAt != 40 {
		t.Fatalf("assertion state = %+v, want presented at tick 40", assertion)
	}
	if stored, ok := d.AssertionAt(assertion.ID); !ok || stored.ExpiresAt != 40 {
		t.Fatalf("AssertionAt = %+v/%v, want expiry at tick 40", stored, ok)
	}
	list, err := d.AssertionsOf("alice")
	if err != nil || len(list) != 1 {
		t.Fatalf("AssertionsOf = %+v/%v, want one assertion", list, err)
	}
	if clock := d.Clock(); clock != 10 {
		t.Fatalf("Clock = %d, want 10", clock)
	}
}

func TestRedeemAssertionCreatesActiveSeat(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	seat := mustRedeem(t, d, assertion.ID)
	if seat.Account != "alice" || seat.Issuer != "okta" || seat.Subject != "ext-1" || seat.State != impl.SeatActive {
		t.Fatalf("seat = %+v, want an active alice/okta/ext-1 seat", seat)
	}
	if stored, ok := d.SeatAt(seat.ID); !ok || stored.State != impl.SeatActive {
		t.Fatalf("SeatAt = %+v/%v, want the active seat", stored, ok)
	}
	if count := d.SeatCount(); count != 1 {
		t.Fatalf("SeatCount = %d, want 1", count)
	}
	if count, err := d.ActiveSeatCount("alice"); err != nil || count != 1 {
		t.Fatalf("ActiveSeatCount = %d/%v, want 1/nil", count, err)
	}
	if view, ok := d.AssertionAt(assertion.ID); !ok || view.State != impl.AssertionRedeemed {
		t.Fatalf("assertion after redemption = %+v/%v, want redeemed", view, ok)
	}
}

func TestResolveLoginReturnsSeatClaim(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	seat := mustRedeem(t, d, assertion.ID)
	claim, err := d.ResolveLogin("okta", "ext-1")
	if err != nil {
		t.Fatalf("ResolveLogin failed: %v", err)
	}
	if claim.Account != "alice" || claim.Issuer != "okta" || claim.Subject != "ext-1" || claim.Seat != seat.ID {
		t.Fatalf("claim = %+v, want the alice seat %q", claim, seat.ID)
	}
}

func TestPresentAssertionRejectsSuspendedIssuer(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	if _, err := d.SuspendIssuer("okta"); err != nil {
		t.Fatalf("SuspendIssuer failed: %v", err)
	}
	if _, err := d.PresentAssertion("alice", "okta", "ext-1"); !errors.Is(err, impl.ErrIssuerSuspended) {
		t.Fatalf("suspended issuer error = %v, want ErrIssuerSuspended", err)
	}
	if count := d.AssertionCount(); count != 0 {
		t.Fatalf("AssertionCount = %d, want 0", count)
	}
	if _, err := d.ResumeIssuer("okta"); err != nil {
		t.Fatalf("ResumeIssuer failed: %v", err)
	}
	mustPresent(t, d, "alice", "okta", "ext-1")
}

func TestRedeemAssertionRejectsReusedAssertion(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	first := mustRedeem(t, d, assertion.ID)
	if _, err := d.RedeemAssertion(assertion.ID); !errors.Is(err, impl.ErrAssertionRedeemed) {
		t.Fatalf("reused assertion error = %v, want ErrAssertionRedeemed", err)
	}
	if count := d.SeatCount(); count != 1 {
		t.Fatalf("SeatCount = %d, want 1", count)
	}
	if count, err := d.ActiveSeatCount("alice"); err != nil || count != 1 {
		t.Fatalf("ActiveSeatCount = %d/%v, want 1/nil for seat %q", count, err, first.ID)
	}
}

func TestRedeemAssertionRejectsLapsedAssertion(t *testing.T) {
	limits := testLinkLimits()
	limits.AssertionTTL = 5
	d := impl.NewLinkingSeatDesk(limits)
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	if err := d.AdvanceClock(5); err != nil {
		t.Fatalf("AdvanceClock failed: %v", err)
	}
	if _, err := d.RedeemAssertion(assertion.ID); !errors.Is(err, impl.ErrAssertionLapsed) {
		t.Fatalf("lapsed assertion error = %v, want ErrAssertionLapsed", err)
	}
	if view, ok := d.AssertionAt(assertion.ID); !ok || view.State != impl.AssertionLapsed {
		t.Fatalf("assertion after lapse = %+v/%v, want lapsed", view, ok)
	}
	if count := d.SeatCount(); count != 0 {
		t.Fatalf("SeatCount = %d, want 0", count)
	}
}

func TestRedeemAssertionRejectsBoundSubject(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	first := mustPresent(t, d, "alice", "okta", "ext-7")
	second := mustPresent(t, d, "bob", "okta", "ext-7")
	mustRedeem(t, d, first.ID)
	if _, err := d.RedeemAssertion(second.ID); !errors.Is(err, impl.ErrSubjectBound) {
		t.Fatalf("bound subject error = %v, want ErrSubjectBound", err)
	}
	if count := d.SeatCount(); count != 1 {
		t.Fatalf("SeatCount = %d, want 1", count)
	}
}

func TestSuspendIssuerFreezesSeatsAndVoidsAssertions(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	seat := mustRedeem(t, d, assertion.ID)
	pending := mustPresent(t, d, "bob", "okta", "ext-2")
	if _, err := d.SuspendIssuer("okta"); err != nil {
		t.Fatalf("SuspendIssuer failed: %v", err)
	}
	if view, ok := d.SeatAt(seat.ID); !ok || view.State != impl.SeatFrozen {
		t.Fatalf("seat after suspension = %+v/%v, want frozen", view, ok)
	}
	if _, err := d.ResolveLogin("okta", "ext-1"); !errors.Is(err, impl.ErrIssuerSuspended) {
		t.Fatalf("login under suspension error = %v, want ErrIssuerSuspended", err)
	}
	if view, ok := d.AssertionAt(pending.ID); !ok || view.State != impl.AssertionWithdrawn {
		t.Fatalf("pending assertion after suspension = %+v/%v, want withdrawn", view, ok)
	}
	if _, err := d.ResumeIssuer("okta"); err != nil {
		t.Fatalf("ResumeIssuer failed: %v", err)
	}
	if view, ok := d.SeatAt(seat.ID); !ok || view.State != impl.SeatActive {
		t.Fatalf("seat after resumption = %+v/%v, want active", view, ok)
	}
	if _, err := d.ResolveLogin("okta", "ext-1"); err != nil {
		t.Fatalf("login after resumption failed: %v", err)
	}
	if _, err := d.RedeemAssertion(pending.ID); !errors.Is(err, impl.ErrAssertionWithdrawn) {
		t.Fatalf("withdrawn assertion error = %v, want ErrAssertionWithdrawn", err)
	}
}

func TestRetireIssuerRejectedWhileSeatsActive(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	seat := mustRedeem(t, d, assertion.ID)
	if _, err := d.RetireIssuer("okta"); !errors.Is(err, impl.ErrIssuerBound) {
		t.Fatalf("retire with live seats error = %v, want ErrIssuerBound", err)
	}
	released, err := d.ReleaseSeat(seat.ID)
	if err != nil || released.State != impl.SeatRetired {
		t.Fatalf("ReleaseSeat = %+v/%v, want a retired seat", released, err)
	}
	retired, err := d.RetireIssuer("okta")
	if err != nil || retired.State != impl.IssuerRetired {
		t.Fatalf("RetireIssuer = %+v/%v, want a retired issuer", retired, err)
	}
	if _, err := d.ResolveLogin("okta", "ext-1"); !errors.Is(err, impl.ErrIssuerRetired) {
		t.Fatalf("login under retired issuer error = %v, want ErrIssuerRetired", err)
	}
	if _, ok := d.SeatForSubject("okta", "ext-1"); ok {
		t.Fatalf("SeatForSubject still reports a released subject")
	}
}

func TestSeatCapPerAccountEnforced(t *testing.T) {
	limits := testLinkLimits()
	limits.MaxSeatsPerAccount = 2
	d := impl.NewLinkingSeatDesk(limits)
	mustTrust(t, d, "okta")
	first := mustPresent(t, d, "alice", "okta", "ext-1")
	mustRedeem(t, d, first.ID)
	second := mustPresent(t, d, "alice", "okta", "ext-2")
	mustRedeem(t, d, second.ID)
	third := mustPresent(t, d, "alice", "okta", "ext-3")
	if _, err := d.RedeemAssertion(third.ID); !errors.Is(err, impl.ErrSeatCap) {
		t.Fatalf("over seat cap error = %v, want ErrSeatCap", err)
	}
	if _, err := d.ReleaseSeat(second.ID); err != nil {
		t.Fatalf("ReleaseSeat failed: %v", err)
	}
	if _, err := d.RedeemAssertion(third.ID); err != nil {
		t.Fatalf("redemption after release failed: %v", err)
	}
	if count, err := d.ActiveSeatCount("alice"); err != nil || count != 2 {
		t.Fatalf("ActiveSeatCount = %d/%v, want 2/nil", count, err)
	}
}

func TestOpenAssertionCapEnforced(t *testing.T) {
	limits := testLinkLimits()
	limits.MaxOpenAssertions = 2
	d := impl.NewLinkingSeatDesk(limits)
	mustTrust(t, d, "okta")
	first := mustPresent(t, d, "alice", "okta", "ext-1")
	mustPresent(t, d, "alice", "okta", "ext-2")
	if _, err := d.PresentAssertion("alice", "okta", "ext-3"); !errors.Is(err, impl.ErrAssertionCap) {
		t.Fatalf("over assertion cap error = %v, want ErrAssertionCap", err)
	}
	if _, err := d.WithdrawAssertion(first.ID); err != nil {
		t.Fatalf("WithdrawAssertion failed: %v", err)
	}
	mustPresent(t, d, "alice", "okta", "ext-3")
	if count := d.AssertionCount(); count != 3 {
		t.Fatalf("AssertionCount = %d, want 3 recorded assertions", count)
	}
}

func TestExportLedgerRoundTrip(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	seat := mustRedeem(t, d, assertion.ID)
	pending := mustPresent(t, d, "bob", "okta", "ext-2")
	if err := d.AdvanceClock(5); err != nil {
		t.Fatalf("AdvanceClock failed: %v", err)
	}
	if _, err := d.SuspendIssuer("okta"); err != nil {
		t.Fatalf("SuspendIssuer failed: %v", err)
	}
	data, err := d.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := impl.NewLinkingSeatDesk(testLinkLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if view, ok := restored.IssuerAt("okta"); !ok || view.State != impl.IssuerSuspended {
		t.Fatalf("restored issuer = %+v/%v, want suspended", view, ok)
	}
	if view, ok := restored.SeatAt(seat.ID); !ok || view.State != impl.SeatFrozen {
		t.Fatalf("restored seat = %+v/%v, want frozen", view, ok)
	}
	if view, ok := restored.AssertionAt(pending.ID); !ok || view.State != impl.AssertionWithdrawn {
		t.Fatalf("restored assertion = %+v/%v, want withdrawn", view, ok)
	}
	if clock := restored.Clock(); clock != 5 {
		t.Fatalf("restored clock = %d, want 5", clock)
	}
	if count := restored.SeatCount(); count != 1 {
		t.Fatalf("restored SeatCount = %d, want 1", count)
	}
	if _, err := restored.ResolveLogin("okta", "ext-1"); !errors.Is(err, impl.ErrIssuerSuspended) {
		t.Fatalf("restored login error = %v, want ErrIssuerSuspended", err)
	}
	if _, err := restored.RedeemAssertion(pending.ID); !errors.Is(err, impl.ErrAssertionWithdrawn) {
		t.Fatalf("restored assertion redemption error = %v, want ErrAssertionWithdrawn", err)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	assertion := mustPresent(t, d, "alice", "okta", "ext-1")
	mustRedeem(t, d, assertion.ID)
	data, err := d.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	for _, bad := range [][]byte{nil, data[:len(data)/2], []byte("{broken-ledger")} {
		if err := d.LoadLedger(bad); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(%q) error = %v, want ErrBadLedger", bad, err)
		}
	}
	if _, ok := d.IssuerAt("okta"); !ok {
		t.Fatalf("issuer missing after rejected loads")
	}
	if count := d.SeatCount(); count != 1 {
		t.Fatalf("SeatCount = %d, want 1", count)
	}
	if view, ok := d.AssertionAt(assertion.ID); !ok || view.State != impl.AssertionRedeemed {
		t.Fatalf("assertion after rejected loads = %+v/%v, want redeemed", view, ok)
	}
}

func TestConcurrentDistinctSubjectRedeems(t *testing.T) {
	d := impl.NewLinkingSeatDesk(testLinkLimits())
	mustTrust(t, d, "okta")
	const workers = 8
	assertions := make([]string, workers)
	accounts := make([]string, workers)
	subjects := make([]string, workers)
	for i := 0; i < workers; i++ {
		accounts[i] = fmt.Sprintf("account-%02d", i)
		subjects[i] = fmt.Sprintf("ext-%02d", i)
		assertions[i] = mustPresent(t, d, accounts[i], "okta", subjects[i]).ID
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = d.RedeemAssertion(assertions[i])
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("redemption %d failed: %v", i, err)
		}
	}
	if count := d.SeatCount(); count != workers {
		t.Fatalf("SeatCount = %d, want %d", count, workers)
	}
	if count := d.SubjectCount(); count != workers {
		t.Fatalf("SubjectCount = %d, want %d", count, workers)
	}
	for i := 0; i < workers; i++ {
		claim, err := d.ResolveLogin("okta", subjects[i])
		if err != nil || claim.Account != accounts[i] {
			t.Fatalf("ResolveLogin(%q) = %+v/%v, want account %q", subjects[i], claim, err, accounts[i])
		}
	}
}
