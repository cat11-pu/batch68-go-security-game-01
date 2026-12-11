package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-lockout-throttle-window"
)

func testGatePolicy() impl.GatePolicy {
	return impl.GatePolicy{
		MaxPrincipals:  8,
		MaxSources:     4,
		MaxOpenTickets: 8,
		BudgetPerEpoch: 5,
		RefillTicks:    4,
		LeaseTicks:     6,
		ChallengeAfter: 2,
		ThrottleAfter:  3,
		FailureLimit:   4,
		HoldTicks:      3,
		LockoutTicks:   8,
	}
}

func enrollTestPrincipal(t *testing.T, g *impl.AttemptGateLedger, principal string) impl.PrincipalView {
	t.Helper()
	view, err := g.EnrollPrincipal(principal)
	if err != nil {
		t.Fatalf("EnrollPrincipal(%q): %v", principal, err)
	}
	return view
}

func enrollTestSource(t *testing.T, g *impl.AttemptGateLedger, source string) impl.SourceView {
	t.Helper()
	view, err := g.EnrollSource(source)
	if err != nil {
		t.Fatalf("EnrollSource(%q): %v", source, err)
	}
	return view
}

func openTestTicket(t *testing.T, g *impl.AttemptGateLedger, principal, source string) impl.Ticket {
	t.Helper()
	ticket, err := g.OpenTicket(principal, source)
	if err != nil {
		t.Fatalf("OpenTicket(%q,%q): %v", principal, source, err)
	}
	return ticket
}

func TestSetPolicyAdoptsGateBounds(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	if got := g.Policy(); got != testGatePolicy() {
		t.Fatalf("Policy() = %+v, want %+v", got, testGatePolicy())
	}
	next := impl.GatePolicy{
		MaxPrincipals:  10,
		MaxSources:     6,
		MaxOpenTickets: 12,
		BudgetPerEpoch: 6,
		RefillTicks:    5,
		LeaseTicks:     7,
		ChallengeAfter: 1,
		ThrottleAfter:  2,
		FailureLimit:   3,
		HoldTicks:      2,
		LockoutTicks:   9,
	}
	if err := g.SetPolicy(next); err != nil {
		t.Fatalf("SetPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() after SetPolicy = %+v, want %+v", got, next)
	}
	bad := next
	bad.ChallengeAfter = bad.ThrottleAfter
	if err := g.SetPolicy(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetPolicy with a non-ascending ladder = %v, want ErrInvalidArgument", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() after a rejected SetPolicy = %+v, want the previous policy %+v", got, next)
	}
	if stats := g.Stats(); stats.Principals != 0 || stats.Sources != 0 || stats.OpenTickets != 0 {
		t.Fatalf("Stats() = %+v, want an empty gate", stats)
	}
	if now := g.Now(); now != 0 {
		t.Fatalf("Now() = %d, want 0", now)
	}
}

func TestSetPolicyRejectsInconsistentLadder(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	bad := []impl.GatePolicy{
		{MaxPrincipals: 0, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 5, RefillTicks: 4, LeaseTicks: 6, ChallengeAfter: 2, ThrottleAfter: 3, FailureLimit: 4, HoldTicks: 3, LockoutTicks: 8},
		{MaxPrincipals: 8, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 0, RefillTicks: 4, LeaseTicks: 6, ChallengeAfter: 2, ThrottleAfter: 3, FailureLimit: 4, HoldTicks: 3, LockoutTicks: 8},
		{MaxPrincipals: 8, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 5, RefillTicks: 0, LeaseTicks: 6, ChallengeAfter: 2, ThrottleAfter: 3, FailureLimit: 4, HoldTicks: 3, LockoutTicks: 8},
		{MaxPrincipals: 8, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 5, RefillTicks: 4, LeaseTicks: 6, ChallengeAfter: 0, ThrottleAfter: 3, FailureLimit: 4, HoldTicks: 3, LockoutTicks: 8},
		{MaxPrincipals: 8, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 5, RefillTicks: 4, LeaseTicks: 6, ChallengeAfter: 3, ThrottleAfter: 3, FailureLimit: 4, HoldTicks: 3, LockoutTicks: 8},
		{MaxPrincipals: 8, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 5, RefillTicks: 4, LeaseTicks: 6, ChallengeAfter: 2, ThrottleAfter: 4, FailureLimit: 4, HoldTicks: 3, LockoutTicks: 8},
		{MaxPrincipals: 8, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 5, RefillTicks: 4, LeaseTicks: 6, ChallengeAfter: 2, ThrottleAfter: 3, FailureLimit: 4, HoldTicks: 0, LockoutTicks: 8},
		{MaxPrincipals: 8, MaxSources: 4, MaxOpenTickets: 8, BudgetPerEpoch: 5, RefillTicks: 4, LeaseTicks: 6, ChallengeAfter: 2, ThrottleAfter: 3, FailureLimit: 4, HoldTicks: 3, LockoutTicks: 0},
	}
	for i, policy := range bad {
		if err := g.SetPolicy(policy); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: SetPolicy(%+v) = %v, want ErrInvalidArgument", i, policy, err)
		}
	}
	if got := g.Policy(); got != testGatePolicy() {
		t.Fatalf("Policy() = %+v, want the original policy", got)
	}
}

func TestEnrollPrincipalAndSourceReportViews(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	view := enrollTestPrincipal(t, g, "alice")
	want := impl.PrincipalView{
		Principal: "alice",
		Rung:      impl.RungNormal,
		Strikes:   0,
		StrikeGen: 0,
		Open:      0,
		Budget:    testGatePolicy().BudgetPerEpoch,
		State:     impl.PrincipalActive,
	}
	if view != want {
		t.Fatalf("EnrollPrincipal = %+v, want %+v", view, want)
	}
	if stored, ok := g.PrincipalAt("alice"); !ok || stored != want {
		t.Fatalf("PrincipalAt = %+v/%v, want the enrolled principal", stored, ok)
	}
	if rung, ok := g.RungOf("alice"); !ok || rung != impl.RungNormal {
		t.Fatalf("RungOf = %q/%v, want normal/true", rung, ok)
	}
	if count := g.PrincipalCount(); count != 1 {
		t.Fatalf("PrincipalCount() = %d, want 1", count)
	}
	source := enrollTestSource(t, g, "web")
	if source.Source != "web" || source.State != impl.SourceActive || source.Opened != 0 {
		t.Fatalf("EnrollSource = %+v, want an active source", source)
	}
	if stored, ok := g.SourceAt("web"); !ok || stored != source {
		t.Fatalf("SourceAt = %+v/%v, want the enrolled source", stored, ok)
	}
	if stats := g.Stats(); stats.Principals != 1 || stats.Sources != 1 {
		t.Fatalf("Stats() = %+v, want one principal and one source", stats)
	}
	if _, err := g.EnrollPrincipal(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty principal error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.EnrollPrincipal("alice"); !errors.Is(err, impl.ErrPrincipalExists) {
		t.Fatalf("duplicate principal error = %v, want ErrPrincipalExists", err)
	}
	if _, err := g.EnrollSource(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty source error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.EnrollSource("web"); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
}

func TestOpenTicketConsumesBudgetAndLease(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	ticket := openTestTicket(t, g, "alice", "web")
	if ticket.ID == "" {
		t.Fatal("OpenTicket returned an empty ticket id")
	}
	if ticket.Principal != "alice" || ticket.Source != "web" || ticket.Gen != 0 || ticket.State != impl.TicketOpen {
		t.Fatalf("OpenTicket = %+v, want an open generation-zero ticket", ticket)
	}
	if ticket.OpenedAt != g.Now() || ticket.LeaseUntil != g.Now()+testGatePolicy().LeaseTicks {
		t.Fatalf("OpenTicket timestamps = %+v, want opened now and leased for %d ticks", ticket, testGatePolicy().LeaseTicks)
	}
	stored, ok := g.TicketAt(ticket.ID)
	if !ok || stored != ticket {
		t.Fatalf("TicketAt = %+v/%v, want the issued ticket", stored, ok)
	}
	list := g.TicketsOf("alice")
	if len(list) != 1 || list[0] != ticket {
		t.Fatalf("TicketsOf = %+v, want the issued ticket", list)
	}
	principal, ok := g.PrincipalAt("alice")
	if !ok || principal.Open != 1 || principal.Budget != testGatePolicy().BudgetPerEpoch-1 {
		t.Fatalf("PrincipalAt = %+v/%v, want one open ticket and one spent budget unit", principal, ok)
	}
	if stats := g.Stats(); stats.OpenTickets != 1 || stats.Settled != 0 {
		t.Fatalf("Stats() = %+v, want one open ticket and no settlement", stats)
	}
}

func TestOpenTicketRejectsSecondOpen(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	first := openTestTicket(t, g, "alice", "web")
	if _, err := g.OpenTicket("alice", "web"); !errors.Is(err, impl.ErrTicketOpen) {
		t.Fatalf("second open ticket = %v, want ErrTicketOpen", err)
	}
	if principal, ok := g.PrincipalAt("alice"); !ok || principal.Budget != testGatePolicy().BudgetPerEpoch-1 {
		t.Fatalf("PrincipalAt after a rejected open = %+v/%v, want the budget spent once", principal, ok)
	}
	if _, err := g.SettleTicket(first.ID, true); err != nil {
		t.Fatalf("SettleTicket: %v", err)
	}
	second := openTestTicket(t, g, "alice", "web")
	if second.ID == first.ID || second.State != impl.TicketOpen {
		t.Fatalf("OpenTicket after settlement = %+v, want a new open ticket", second)
	}
	if principal, ok := g.PrincipalAt("alice"); !ok || principal.Open != 1 {
		t.Fatalf("PrincipalAt = %+v/%v, want the settled ticket replaced by the new one", principal, ok)
	}
}

func TestSettleSuccessClearsStrikes(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	first := openTestTicket(t, g, "alice", "web")
	outcome, err := g.SettleTicket(first.ID, false)
	if err != nil {
		t.Fatalf("SettleTicket failure: %v", err)
	}
	if outcome.Strikes != 1 || outcome.Rung != impl.RungNormal {
		t.Fatalf("first failure outcome = %+v, want one strike below the challenge rung", outcome)
	}
	second := openTestTicket(t, g, "alice", "web")
	outcome, err = g.SettleTicket(second.ID, true)
	if err != nil {
		t.Fatalf("SettleTicket success: %v", err)
	}
	if outcome.Rung != impl.RungNormal || outcome.Strikes != 0 || outcome.WaitTicks != 0 || outcome.Reason != "settled" {
		t.Fatalf("success outcome = %+v, want a cleared ladder", outcome)
	}
	if stored, ok := g.TicketAt(second.ID); !ok || stored.State != impl.TicketSettled {
		t.Fatalf("TicketAt = %+v/%v, want the settled ticket", stored, ok)
	}
	if principal, ok := g.PrincipalAt("alice"); !ok || principal.Open != 0 || principal.Strikes != 0 || principal.Rung != impl.RungNormal {
		t.Fatalf("PrincipalAt = %+v/%v, want a cleared principal", principal, ok)
	}
	if stats := g.Stats(); stats.Settled != 2 || stats.Succeeded != 1 || stats.Failed != 1 {
		t.Fatalf("Stats() = %+v, want two settlements split one success and one failure", stats)
	}
}

func TestSettleFailureEscalatesLadder(t *testing.T) {
	policy := impl.GatePolicy{
		MaxPrincipals:  4,
		MaxSources:     2,
		MaxOpenTickets: 4,
		BudgetPerEpoch: 5,
		RefillTicks:    4,
		LeaseTicks:     6,
		ChallengeAfter: 1,
		ThrottleAfter:  2,
		FailureLimit:   3,
		HoldTicks:      3,
		LockoutTicks:   8,
	}
	g := impl.NewAttemptGateLedger(policy)
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	ticket := openTestTicket(t, g, "alice", "web")
	outcome, err := g.SettleTicket(ticket.ID, false)
	if err != nil {
		t.Fatalf("first SettleTicket: %v", err)
	}
	if outcome.Rung != impl.RungChallenge || outcome.Strikes != 1 || outcome.WaitTicks != 0 {
		t.Fatalf("first failure outcome = %+v, want the challenge rung", outcome)
	}
	ticket = openTestTicket(t, g, "alice", "web")
	outcome, err = g.SettleTicket(ticket.ID, false)
	if err != nil {
		t.Fatalf("second SettleTicket: %v", err)
	}
	if outcome.Rung != impl.RungThrottle || outcome.Strikes != 2 || outcome.WaitTicks != policy.HoldTicks {
		t.Fatalf("second failure outcome = %+v, want the throttle rung with a %d tick hold", outcome, policy.HoldTicks)
	}
	if _, err := g.OpenTicket("alice", "web"); !errors.Is(err, impl.ErrThrottleHold) {
		t.Fatalf("open during the throttle hold = %v, want ErrThrottleHold", err)
	}
	if err := g.AdvanceTick(policy.HoldTicks); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	ticket = openTestTicket(t, g, "alice", "web")
	outcome, err = g.SettleTicket(ticket.ID, false)
	if err != nil {
		t.Fatalf("third SettleTicket: %v", err)
	}
	if outcome.Rung != impl.RungLocked || outcome.Strikes != 3 {
		t.Fatalf("third failure outcome = %+v, want the locked rung", outcome)
	}
	if outcome.LockedUntil != g.Now()+policy.LockoutTicks {
		t.Fatalf("locked until %d, want %d", outcome.LockedUntil, g.Now()+policy.LockoutTicks)
	}
	if _, err := g.OpenTicket("alice", "web"); !errors.Is(err, impl.ErrPrincipalLocked) {
		t.Fatalf("open while locked = %v, want ErrPrincipalLocked", err)
	}
	if err := g.AdvanceTick(policy.LockoutTicks); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	principal, ok := g.PrincipalAt("alice")
	if !ok || principal.Rung != impl.RungNormal || principal.Strikes != 0 || principal.LockedUntil != 0 {
		t.Fatalf("PrincipalAt after the lockout = %+v/%v, want the normal rung", principal, ok)
	}
	ticket = openTestTicket(t, g, "alice", "web")
	if _, err := g.SettleTicket(ticket.ID, true); err != nil {
		t.Fatalf("SettleTicket after the lockout: %v", err)
	}
	if stats := g.Stats(); stats.Challenged != 1 || stats.Throttled != 1 || stats.Locked != 1 {
		t.Fatalf("Stats() = %+v, want one challenge, throttle and lockout", stats)
	}
}

func TestOpenRejectsQuarantinedPrincipal(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	quarantined, err := g.QuarantinePrincipal("alice")
	if err != nil {
		t.Fatalf("QuarantinePrincipal: %v", err)
	}
	if quarantined.State != impl.PrincipalQuarantined || quarantined.Open != 0 {
		t.Fatalf("QuarantinePrincipal = %+v, want a quarantined principal with no open ticket", quarantined)
	}
	if _, err := g.OpenTicket("alice", "web"); !errors.Is(err, impl.ErrPrincipalQuarantined) {
		t.Fatalf("open while quarantined = %v, want ErrPrincipalQuarantined", err)
	}
	released, err := g.ReleasePrincipal("alice")
	if err != nil {
		t.Fatalf("ReleasePrincipal: %v", err)
	}
	if released.State != impl.PrincipalActive || released.Rung != impl.RungNormal || released.Strikes != 0 {
		t.Fatalf("ReleasePrincipal = %+v, want an active normal principal", released)
	}
	ticket := openTestTicket(t, g, "alice", "web")
	if ticket.Gen != released.StrikeGen {
		t.Fatalf("ticket generation = %d, want the released strike generation %d", ticket.Gen, released.StrikeGen)
	}
}

func TestStaleTicketRejectedAfterRelease(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	old := openTestTicket(t, g, "alice", "web")
	quarantined, err := g.QuarantinePrincipal("alice")
	if err != nil {
		t.Fatalf("QuarantinePrincipal: %v", err)
	}
	released, err := g.ReleasePrincipal("alice")
	if err != nil {
		t.Fatalf("ReleasePrincipal: %v", err)
	}
	if released.StrikeGen != quarantined.StrikeGen+1 {
		t.Fatalf("ReleasePrincipal generation = %d, want %d", released.StrikeGen, quarantined.StrikeGen+1)
	}
	if stored, ok := g.TicketAt(old.ID); !ok || stored.State != impl.TicketVoided {
		t.Fatalf("TicketAt = %+v/%v, want the old ticket voided", stored, ok)
	}
	if _, err := g.SettleTicket(old.ID, false); !errors.Is(err, impl.ErrTicketStale) {
		t.Fatalf("settling a stale ticket = %v, want ErrTicketStale", err)
	}
	fresh := openTestTicket(t, g, "alice", "web")
	if fresh.Gen != released.StrikeGen {
		t.Fatalf("fresh ticket generation = %d, want %d", fresh.Gen, released.StrikeGen)
	}
	if _, err := g.SettleTicket(fresh.ID, true); err != nil {
		t.Fatalf("settling the fresh ticket: %v", err)
	}
}

func TestTicketLeaseExpiryBlocksSettle(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	ticket := openTestTicket(t, g, "alice", "web")
	if err := g.AdvanceTick(testGatePolicy().LeaseTicks + 1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	if _, err := g.SettleTicket(ticket.ID, true); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settling an expired ticket = %v, want ErrTicketExpired", err)
	}
	if stored, ok := g.TicketAt(ticket.ID); !ok || stored.State != impl.TicketExpired {
		t.Fatalf("TicketAt = %+v/%v, want the expired ticket", stored, ok)
	}
	if principal, ok := g.PrincipalAt("alice"); !ok || principal.Open != 0 {
		t.Fatalf("PrincipalAt = %+v/%v, want no open ticket after expiry", principal, ok)
	}
	openTestTicket(t, g, "alice", "web")
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want one expired ticket", stats)
	}
}

func TestOpenRejectsSuspendedSourceAndUnknown(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	suspended, err := g.SuspendSource("web")
	if err != nil {
		t.Fatalf("SuspendSource: %v", err)
	}
	if suspended.State != impl.SourceSuspended {
		t.Fatalf("SuspendSource = %+v, want a suspended source", suspended)
	}
	if _, err := g.OpenTicket("alice", "web"); !errors.Is(err, impl.ErrSourceSuspended) {
		t.Fatalf("open through a suspended source = %v, want ErrSourceSuspended", err)
	}
	released, err := g.ReleaseSource("web")
	if err != nil {
		t.Fatalf("ReleaseSource: %v", err)
	}
	if released.State != impl.SourceActive {
		t.Fatalf("ReleaseSource = %+v, want an active source", released)
	}
	openTestTicket(t, g, "alice", "web")
	if _, err := g.OpenTicket("ghost", "web"); !errors.Is(err, impl.ErrPrincipalUnknown) {
		t.Fatalf("open for an unknown principal = %v, want ErrPrincipalUnknown", err)
	}
	if _, err := g.OpenTicket("alice", "ghost"); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("open through an unknown source = %v, want ErrSourceUnknown", err)
	}
	if stats := g.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three rejections", stats)
	}
}

func TestSettleRejectsUnknownAndSettledTicket(t *testing.T) {
	g := impl.NewAttemptGateLedger(testGatePolicy())
	if _, err := g.SettleTicket("ghost", true); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("settling an unknown ticket = %v, want ErrTicketUnknown", err)
	}
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	ticket := openTestTicket(t, g, "alice", "web")
	if _, err := g.SettleTicket(ticket.ID, true); err != nil {
		t.Fatalf("SettleTicket: %v", err)
	}
	if _, err := g.SettleTicket(ticket.ID, true); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("settling a settled ticket = %v, want ErrTicketSettled", err)
	}
	if stored, ok := g.TicketAt(ticket.ID); !ok || stored.State != impl.TicketSettled {
		t.Fatalf("TicketAt = %+v/%v, want the once-settled ticket", stored, ok)
	}
}

func TestBudgetExhaustionAndRefill(t *testing.T) {
	policy := impl.GatePolicy{
		MaxPrincipals:  4,
		MaxSources:     2,
		MaxOpenTickets: 4,
		BudgetPerEpoch: 2,
		RefillTicks:    4,
		LeaseTicks:     6,
		ChallengeAfter: 5,
		ThrottleAfter:  6,
		FailureLimit:   7,
		HoldTicks:      2,
		LockoutTicks:   6,
	}
	g := impl.NewAttemptGateLedger(policy)
	enrollTestPrincipal(t, g, "alice")
	enrollTestSource(t, g, "web")
	for i := 0; i < 2; i++ {
		ticket := openTestTicket(t, g, "alice", "web")
		if _, err := g.SettleTicket(ticket.ID, true); err != nil {
			t.Fatalf("settlement %d: %v", i, err)
		}
	}
	principal, ok := g.PrincipalAt("alice")
	if !ok || principal.Budget != 0 {
		t.Fatalf("PrincipalAt = %+v/%v, want an empty budget", principal, ok)
	}
	if _, err := g.OpenTicket("alice", "web"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("open with an empty budget = %v, want ErrBudgetExhausted", err)
	}
	if err := g.AdvanceTick(policy.RefillTicks); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	principal, ok = g.PrincipalAt("alice")
	if !ok || principal.Budget != policy.BudgetPerEpoch {
		t.Fatalf("PrincipalAt after refill = %+v/%v, want a full budget", principal, ok)
	}
	ticket := openTestTicket(t, g, "alice", "web")
	if principal, ok := g.PrincipalAt("alice"); !ok || principal.Budget != policy.BudgetPerEpoch-1 {
		t.Fatalf("PrincipalAt after the refilled open = %+v/%v, want one spent unit", principal, ok)
	}
	if _, err := g.SettleTicket(ticket.ID, true); err != nil {
		t.Fatalf("SettleTicket after refill: %v", err)
	}
	if stats := g.Stats(); stats.BudgetDenied != 1 {
		t.Fatalf("Stats() = %+v, want one budget rejection", stats)
	}
}

func TestPrincipalCapEnforced(t *testing.T) {
	policy := testGatePolicy()
	policy.MaxPrincipals = 2
	g := impl.NewAttemptGateLedger(policy)
	enrollTestPrincipal(t, g, "alice")
	enrollTestPrincipal(t, g, "bob")
	if _, err := g.EnrollPrincipal("carol"); !errors.Is(err, impl.ErrPrincipalCap) {
		t.Fatalf("enrollment over the principal cap = %v, want ErrPrincipalCap", err)
	}
	if count := g.PrincipalCount(); count != 2 {
		t.Fatalf("PrincipalCount() = %d, want 2", count)
	}
	if stats := g.Stats(); stats.Principals != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two principals and one rejection", stats)
	}
}

func TestFreezeLedgerRoundTripKeepsGenerationAndBudget(t *testing.T) {
	policy := impl.GatePolicy{
		MaxPrincipals:  4,
		MaxSources:     2,
		MaxOpenTickets: 4,
		BudgetPerEpoch: 5,
		RefillTicks:    4,
		LeaseTicks:     6,
		ChallengeAfter: 1,
		ThrottleAfter:  2,
		FailureLimit:   3,
		HoldTicks:      3,
		LockoutTicks:   8,
	}
	g := impl.NewAttemptGateLedger(policy)
	enrollTestPrincipal(t, g, "alice")
	enrollTestPrincipal(t, g, "bob")
	enrollTestSource(t, g, "web")
	ticket := openTestTicket(t, g, "bob", "web")
	if _, err := g.SettleTicket(ticket.ID, false); err != nil {
		t.Fatalf("SettleTicket: %v", err)
	}
	open := openTestTicket(t, g, "alice", "web")
	if err := g.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	data, err := g.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("FreezeLedger returned an empty payload")
	}

	target := impl.NewAttemptGateLedger(impl.GatePolicy{
		MaxPrincipals:  1,
		MaxSources:     1,
		MaxOpenTickets: 1,
		BudgetPerEpoch: 1,
		RefillTicks:    1,
		LeaseTicks:     1,
		ChallengeAfter: 1,
		ThrottleAfter:  2,
		FailureLimit:   3,
		HoldTicks:      1,
		LockoutTicks:   1,
	})
	enrollTestPrincipal(t, target, "ghost")
	if err := target.ThawLedger(data); err != nil {
		t.Fatalf("ThawLedger: %v", err)
	}
	if got := target.Policy(); got != policy {
		t.Fatalf("Policy() after ThawLedger = %+v, want %+v", got, policy)
	}
	if now := target.Now(); now != 1 {
		t.Fatalf("Now() after ThawLedger = %d, want 1", now)
	}
	if _, ok := target.PrincipalAt("ghost"); ok {
		t.Fatal("ThawLedger kept a principal that was not in the payload")
	}
	alice, ok := target.PrincipalAt("alice")
	if !ok || alice.Open != 1 || alice.Budget != policy.BudgetPerEpoch-1 {
		t.Fatalf("PrincipalAt(alice) after ThawLedger = %+v/%v, want one open ticket and one spent unit", alice, ok)
	}
	bob, ok := target.PrincipalAt("bob")
	if !ok || bob.Rung != impl.RungChallenge || bob.Strikes != 1 || bob.Budget != policy.BudgetPerEpoch-1 {
		t.Fatalf("PrincipalAt(bob) after ThawLedger = %+v/%v, want the challenge rung", bob, ok)
	}
	stored, ok := target.TicketAt(open.ID)
	if !ok || stored.State != impl.TicketOpen || stored.LeaseUntil != policy.LeaseTicks {
		t.Fatalf("TicketAt after ThawLedger = %+v/%v, want the open ticket with its lease", stored, ok)
	}
	if err := target.AdvanceTick(policy.LeaseTicks); err != nil {
		t.Fatalf("AdvanceTick after ThawLedger: %v", err)
	}
	if _, err := target.SettleTicket(open.ID, true); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settling the loaded ticket after its lease = %v, want ErrTicketExpired", err)
	}
	if stats := target.Stats(); stats.Principals != 2 || stats.Sources != 1 || stats.Failed != 1 {
		t.Fatalf("Stats() after ThawLedger = %+v, want two principals, one source and one failure", stats)
	}
}

func TestThawLedgerRejectsMalformedPayload(t *testing.T) {
	source := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, source, "alice")
	data, err := source.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-gate-ledger"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	target := impl.NewAttemptGateLedger(testGatePolicy())
	enrollTestPrincipal(t, target, "bob")
	for i, payload := range bad {
		if err := target.ThawLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("ThawLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if _, ok := target.PrincipalAt("bob"); !ok {
			t.Fatalf("rejected payload %d removed the existing principal", i)
		}
		if _, ok := target.PrincipalAt("alice"); ok {
			t.Fatalf("rejected payload %d installed the payload principals", i)
		}
		if now := target.Now(); now != 0 {
			t.Fatalf("Now() after rejected payload %d = %d, want 0", i, now)
		}
	}
}

func TestConcurrentDistinctPrincipalsOpen(t *testing.T) {
	policy := testGatePolicy()
	policy.MaxPrincipals = 16
	policy.MaxOpenTickets = 16
	g := impl.NewAttemptGateLedger(policy)
	enrollTestSource(t, g, "web")
	const workers = 8
	for i := 0; i < workers; i++ {
		enrollTestPrincipal(t, g, fmt.Sprintf("user-%02d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = g.OpenTicket(fmt.Sprintf("user-%02d", i), "web")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("open %d failed: %v", i, err)
		}
	}
	if stats := g.Stats(); stats.OpenTickets != workers || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d open tickets without rejection", stats, workers)
	}
	for i := 0; i < workers; i++ {
		principal, ok := g.PrincipalAt(fmt.Sprintf("user-%02d", i))
		if !ok || principal.Open != 1 || principal.Budget != policy.BudgetPerEpoch-1 {
			t.Fatalf("PrincipalAt(user-%02d) = %+v/%v, want one open ticket and one spent unit", i, principal, ok)
		}
		if _, err := g.OpenTicket(fmt.Sprintf("user-%02d", i), "web"); !errors.Is(err, impl.ErrTicketOpen) {
			t.Fatalf("second open for user-%02d = %v, want ErrTicketOpen", i, err)
		}
	}
}
