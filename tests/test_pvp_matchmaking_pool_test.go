package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-pvp-matchmaking-pool"
)

func testPoolConfig() impl.PoolConfig {
	return impl.PoolConfig{
		MaxPlayers:   8,
		MaxDivisions: 6,
		MaxScan:      64,
		LeaseTTL:     30,
		MaxWait:      50,
	}
}

func newPool(t *testing.T) *impl.Pool {
	t.Helper()
	return impl.NewPool(testPoolConfig())
}

func declareDivision(t *testing.T, pool *impl.Pool, id string, min, max int32, quota int) {
	t.Helper()
	if err := pool.RegisterDivision(impl.DivisionSpec{ID: id, MinRating: min, MaxRating: max, Quota: quota}); err != nil {
		t.Fatalf("RegisterDivision(%s): %v", id, err)
	}
}

func declareCoreDivisions(t *testing.T, pool *impl.Pool) {
	t.Helper()
	declareDivision(t, pool, "bronze", 0, 999, 2)
	declareDivision(t, pool, "silver", 1000, 1999, 3)
	declareDivision(t, pool, "gold", 2000, 2999, 2)
}

func enqueuePlayer(t *testing.T, pool *impl.Pool, player string, rating int32, division string, at int64) impl.TicketView {
	t.Helper()
	view, err := pool.Enqueue(player, rating, division, at)
	if err != nil {
		t.Fatalf("Enqueue(%s, %d, %s, %d): %v", player, rating, division, at, err)
	}
	return view
}

func admitPlayers(t *testing.T, pool *impl.Pool, division string, now int64, limit int) impl.AdmitReport {
	t.Helper()
	report, err := pool.Admit(division, now, limit)
	if err != nil {
		t.Fatalf("Admit(%s, %d, %d): %v", division, now, limit, err)
	}
	return report
}

func TestNewPoolAdvertisesEmptyState(t *testing.T) {
	pool := newPool(t)
	if got := pool.Config(); got != testPoolConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPoolConfig())
	}
	if view, ok := pool.TicketState("alice"); ok || view.Player != "" {
		t.Fatalf("TicketState(alice) = %+v/%v, want an unknown player", view, ok)
	}
	if view, ok := pool.LeaseState("l-1"); ok || view.LeaseID != "" {
		t.Fatalf("LeaseState(l-1) = %+v/%v, want an unknown lease", view, ok)
	}
	if view, ok := pool.LeaseOf("alice"); ok || view.Player != "" {
		t.Fatalf("LeaseOf(alice) = %+v/%v, want no lease", view, ok)
	}
	if division, ok := pool.DivisionOf("alice"); ok || division != "" {
		t.Fatalf("DivisionOf(alice) = %q/%v, want no division", division, ok)
	}
	if got := pool.PoolSize(); got != 0 {
		t.Fatalf("PoolSize() = %d, want 0", got)
	}
	if got := pool.ActiveLeases(); got != 0 {
		t.Fatalf("ActiveLeases() = %d, want 0", got)
	}
	if got := pool.DivisionSize("bronze"); got != 0 {
		t.Fatalf("DivisionSize(bronze) = %d, want 0", got)
	}
	if view, ok := pool.EarliestTicket(); ok || view.Player != "" {
		t.Fatalf("EarliestTicket() = %+v/%v, want an empty queue", view, ok)
	}
	if got := pool.LastAdmit(); got != (impl.AdmitReport{}) {
		t.Fatalf("LastAdmit() = %+v, want zero", got)
	}
	if got := pool.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := pool.PoolSummary(); got != (impl.PoolSummary{}) {
		t.Fatalf("PoolSummary() = %+v, want zero shape", got)
	}
	if got := pool.Stats(); got != (impl.PoolStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := pool.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if divisions := pool.Divisions(); len(divisions) != 0 {
		t.Fatalf("Divisions() = %v, want no divisions", divisions)
	}
	declareDivision(t, pool, "bronze", 0, 999, 2)
	if divisions := pool.Divisions(); len(divisions) != 1 || divisions[0] != "bronze" {
		t.Fatalf("Divisions() = %v, want exactly bronze", divisions)
	}
	stats := pool.Stats()
	if stats.Enqueued != 0 || stats.Tickets != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want declaring a division to leave the counters untouched", stats)
	}
	if pool.Generation() != 0 {
		t.Fatalf("Generation() = %d, want declaring a division to leave the revision untouched", pool.Generation())
	}
}

func TestReconfigureTightensPlayerCapacity(t *testing.T) {
	cfg := testPoolConfig()
	cfg.MaxPlayers = 2
	pool := impl.NewPool(cfg)
	declareCoreDivisions(t, pool)
	enqueuePlayer(t, pool, "alice", 1200, "silver", 100)
	enqueuePlayer(t, pool, "bob", 1300, "silver", 100)
	if _, err := pool.Enqueue("carol", 1400, "silver", 100); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("Enqueue past the player capacity = %v, want ErrPlayerLimit", err)
	}
	if got := pool.PoolSize(); got != 2 {
		t.Fatalf("PoolSize() = %d, want the rejected ticket to leave no row", got)
	}
	if err := pool.Reconfigure(testPoolConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := pool.Config(); got != testPoolConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testPoolConfig())
	}
	enqueuePlayer(t, pool, "carol", 1400, "silver", 100)
	if got := pool.PoolSize(); got != 3 {
		t.Fatalf("PoolSize() = %d, want three tickets after widening", got)
	}
	stats := pool.Stats()
	if stats.Enqueued != 3 || stats.Tickets != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three enqueues and one rejection", stats)
	}
}

func TestReconfigureWidensDivisionCapacity(t *testing.T) {
	cfg := testPoolConfig()
	cfg.MaxDivisions = 1
	pool := impl.NewPool(cfg)
	declareDivision(t, pool, "bronze", 0, 999, 2)
	if err := pool.RegisterDivision(impl.DivisionSpec{ID: "silver", MinRating: 1000, MaxRating: 1999, Quota: 2}); !errors.Is(err, impl.ErrDivisionLimit) {
		t.Fatalf("RegisterDivision past the division capacity = %v, want ErrDivisionLimit", err)
	}
	if err := pool.Reconfigure(testPoolConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	declareDivision(t, pool, "silver", 1000, 1999, 2)
	divisions := pool.Divisions()
	if len(divisions) != 2 || divisions[0] != "bronze" || divisions[1] != "silver" {
		t.Fatalf("Divisions() = %v, want bronze and silver", divisions)
	}
	stats := pool.Stats()
	if stats.Rejected != 1 || stats.Enqueued != 0 || stats.Tickets != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no tickets", stats)
	}
	if pool.Generation() != 0 {
		t.Fatalf("Generation() = %d, want declaring divisions to leave the revision untouched", pool.Generation())
	}
}

func TestEnqueueIssuesTicket(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	first := enqueuePlayer(t, pool, "alice", 1200, "silver", 100)
	if first.Player != "alice" || first.Division != "silver" || first.Rating != 1200 || first.EnqueuedAt != 100 || first.Revision != 1 {
		t.Fatalf("Enqueue(alice, 1200, silver, 100) = %+v, want the first ticket at revision 1", first)
	}
	second := enqueuePlayer(t, pool, "bob", 1250, "silver", 105)
	if second.Player != "bob" || second.Rating != 1250 || second.EnqueuedAt != 105 || second.Revision != 2 {
		t.Fatalf("Enqueue(bob, 1250, silver, 105) = %+v, want the second ticket at revision 2", second)
	}
	ticket, ok := pool.TicketState("alice")
	if !ok || ticket != first {
		t.Fatalf("TicketState(alice) = %+v/%v, want the first ticket", ticket, ok)
	}
	if got := pool.PoolSize(); got != 2 {
		t.Fatalf("PoolSize() = %d, want 2", got)
	}
	if got := pool.DivisionSize("silver"); got != 2 {
		t.Fatalf("DivisionSize(silver) = %d, want 2", got)
	}
	if division, ok := pool.DivisionOf("alice"); !ok || division != "silver" {
		t.Fatalf("DivisionOf(alice) = %q/%v, want silver", division, ok)
	}
	earliest, ok := pool.EarliestTicket()
	if !ok || earliest.Player != "alice" || earliest.EnqueuedAt != 100 {
		t.Fatalf("EarliestTicket() = %+v/%v, want alice at 100", earliest, ok)
	}
	stats := pool.Stats()
	if stats.Enqueued != 2 || stats.Tickets != 2 || stats.Rejected != 0 || stats.Scanned > testPoolConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want two queued tickets inside the scan budget", stats)
	}
	if got := pool.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2 after two enqueues", got)
	}
	if got := pool.PoolSummary(); got != (impl.PoolSummary{Tickets: 2, Leases: 0, Divisions: 1, Revision: 2}) {
		t.Fatalf("PoolSummary() = %+v, want two tickets in one division", got)
	}
}

func TestReorderMovesTicketBetweenDivisions(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	enqueuePlayer(t, pool, "alice", 1500, "silver", 100)
	reordered, err := pool.Reorder("alice", 2500, "gold")
	if err != nil {
		t.Fatalf("Reorder(alice, 2500, gold): %v", err)
	}
	if reordered.Player != "alice" || reordered.Rating != 2500 || reordered.Division != "gold" || reordered.Revision != 2 {
		t.Fatalf("Reorder(alice, 2500, gold) = %+v, want gold at revision 2", reordered)
	}
	if got := pool.DivisionSize("silver"); got != 0 {
		t.Fatalf("DivisionSize(silver) = %d, want the reordered ticket to leave silver", got)
	}
	if got := pool.DivisionSize("gold"); got != 1 {
		t.Fatalf("DivisionSize(gold) = %d, want 1", got)
	}
	if division, ok := pool.DivisionOf("alice"); !ok || division != "gold" {
		t.Fatalf("DivisionOf(alice) = %q/%v, want gold", division, ok)
	}
	if _, err := pool.Reorder("ghost", 1200, "silver"); !errors.Is(err, impl.ErrNoTicket) {
		t.Fatalf("Reorder on an unknown player = %v, want ErrNoTicket", err)
	}
	if _, err := pool.Reorder("alice", 1200, "ghost"); !errors.Is(err, impl.ErrUnknownDivision) {
		t.Fatalf("Reorder into an unknown division = %v, want ErrUnknownDivision", err)
	}
	if _, err := pool.Reorder("alice", 1200, "gold"); !errors.Is(err, impl.ErrPoolArgument) {
		t.Fatalf("Reorder a rating outside the division band = %v, want ErrPoolArgument", err)
	}
	stats := pool.Stats()
	if stats.Enqueued != 1 || stats.Reordered != 1 || stats.Rejected != 3 || stats.Tickets != 1 {
		t.Fatalf("Stats() = %+v, want one reorder and three rejections", stats)
	}
	if pool.Generation() != 2 {
		t.Fatalf("Generation() = %d, want rejected reorders to leave the revision at 2", pool.Generation())
	}
}

func TestAdmitGrantsLongestWaitingTickets(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	enqueuePlayer(t, pool, "alice", 1200, "silver", 100)
	enqueuePlayer(t, pool, "bob", 1210, "silver", 105)
	enqueuePlayer(t, pool, "carol", 1220, "silver", 110)
	report := admitPlayers(t, pool, "silver", 200, 2)
	if report.Division != "silver" || report.Granted != 2 || report.Waiting != 1 || report.Revision != 5 {
		t.Fatalf("Admit(silver, 200, 2) = %+v, want two granted at revision 5", report)
	}
	if report.Scanned <= 0 || report.Scanned > testPoolConfig().MaxScan {
		t.Fatalf("Admit scanned %d tickets, want between 1 and %d", report.Scanned, testPoolConfig().MaxScan)
	}
	alice, ok := pool.LeaseOf("alice")
	if !ok || alice.LeaseID != "l-1" || alice.Division != "silver" || alice.Rating != 1200 || alice.GrantedAt != 200 || alice.ExpiresAt != 230 || alice.Revision != 4 {
		t.Fatalf("LeaseOf(alice) = %+v/%v, want the first lease expiring at 230", alice, ok)
	}
	bob, ok := pool.LeaseOf("bob")
	if !ok || bob.LeaseID != "l-2" || bob.ExpiresAt != 230 || bob.Revision != 5 {
		t.Fatalf("LeaseOf(bob) = %+v/%v, want the second lease expiring at 230", bob, ok)
	}
	if _, ok := pool.TicketState("alice"); ok {
		t.Fatal("an admitted player is still on the waiting list")
	}
	if _, ok := pool.TicketState("bob"); ok {
		t.Fatal("an admitted player is still on the waiting list")
	}
	if got := pool.PoolSize(); got != 1 {
		t.Fatalf("PoolSize() = %d, want carol still waiting", got)
	}
	if got := pool.DivisionSize("silver"); got != 1 {
		t.Fatalf("DivisionSize(silver) = %d, want only carol left in the index", got)
	}
	if got := pool.ActiveLeases(); got != 2 {
		t.Fatalf("ActiveLeases() = %d, want 2", got)
	}
	if got := pool.LastAdmit(); got != report {
		t.Fatalf("LastAdmit() = %+v, want the reported pass", got)
	}
	stats := pool.Stats()
	if stats.Admitted != 2 || stats.Tickets != 1 || stats.Leases != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two admitted leases and one waiting ticket", stats)
	}
}

func TestAdmitHonoursDivisionQuota(t *testing.T) {
	cfg := testPoolConfig()
	pool := impl.NewPool(cfg)
	declareDivision(t, pool, "silver", 1000, 1999, 2)
	enqueuePlayer(t, pool, "alice", 1200, "silver", 100)
	enqueuePlayer(t, pool, "bob", 1210, "silver", 100)
	enqueuePlayer(t, pool, "carol", 1220, "silver", 100)
	report := admitPlayers(t, pool, "silver", 200, 5)
	if report.Granted != 2 || report.Waiting != 1 || report.Revision != 5 {
		t.Fatalf("Admit(silver, 200, 5) = %+v, want the quota to cap the pass at two", report)
	}
	if _, err := pool.Admit("silver", 205, 5); !errors.Is(err, impl.ErrDivisionFull) {
		t.Fatalf("Admit with the quota exhausted = %v, want ErrDivisionFull", err)
	}
	released, err := pool.Release("l-1")
	if err != nil {
		t.Fatalf("Release(l-1): %v", err)
	}
	if released.Player != "alice" || released.Revision != 6 {
		t.Fatalf("Release(l-1) = %+v, want alice released at revision 6", released)
	}
	report = admitPlayers(t, pool, "silver", 210, 5)
	if report.Granted != 1 || report.Waiting != 0 || report.Revision != 7 {
		t.Fatalf("Admit after a release = %+v, want carol admitted at revision 7", report)
	}
	carol, ok := pool.LeaseOf("carol")
	if !ok || carol.LeaseID != "l-3" || carol.ExpiresAt != 240 {
		t.Fatalf("LeaseOf(carol) = %+v/%v, want the third lease expiring at 240", carol, ok)
	}
	stats := pool.Stats()
	if stats.Admitted != 3 || stats.Released != 1 || stats.Rejected != 1 || stats.Leases != 2 || stats.Tickets != 0 {
		t.Fatalf("Stats() = %+v, want three admissions and one release", stats)
	}
}

func TestReleaseEndsLease(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	enqueuePlayer(t, pool, "alice", 1200, "silver", 100)
	admitPlayers(t, pool, "silver", 200, 1)
	released, err := pool.Release("l-1")
	if err != nil {
		t.Fatalf("Release(l-1): %v", err)
	}
	if released.LeaseID != "l-1" || released.Player != "alice" || released.Division != "silver" || released.ExpiresAt != 230 || released.Revision != 3 {
		t.Fatalf("Release(l-1) = %+v, want alice's lease ended at revision 3", released)
	}
	if _, ok := pool.LeaseState("l-1"); ok {
		t.Fatal("a released lease is still visible")
	}
	if _, ok := pool.LeaseOf("alice"); ok {
		t.Fatal("a released player still holds a lease")
	}
	if got := pool.ActiveLeases(); got != 0 {
		t.Fatalf("ActiveLeases() = %d, want 0", got)
	}
	if got := pool.PoolSize(); got != 0 {
		t.Fatalf("PoolSize() = %d, want 0", got)
	}
	if _, err := pool.Release("l-1"); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("repeated Release = %v, want ErrLeaseNotFound", err)
	}
	stats := pool.Stats()
	if stats.Released != 1 || stats.Leases != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one release and one rejection", stats)
	}
}

func TestRenewExtendsLease(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	enqueuePlayer(t, pool, "bob", 1250, "silver", 100)
	admitPlayers(t, pool, "silver", 200, 1)
	renewed, err := pool.Renew("l-1", 220)
	if err != nil {
		t.Fatalf("Renew(l-1, 220): %v", err)
	}
	if renewed.LeaseID != "l-1" || renewed.ExpiresAt != 250 || renewed.Revision != 3 {
		t.Fatalf("Renew(l-1, 220) = %+v, want the deadline moved to 250", renewed)
	}
	if _, err := pool.Renew("l-1", 250); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Renew at the deadline = %v, want ErrLeaseExpired", err)
	}
	renewed, err = pool.Renew("l-1", 249)
	if err != nil {
		t.Fatalf("Renew(l-1, 249): %v", err)
	}
	if renewed.ExpiresAt != 279 || renewed.Revision != 4 {
		t.Fatalf("Renew(l-1, 249) = %+v, want the deadline moved to 279", renewed)
	}
	if _, err := pool.Renew("l-9", 249); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("Renew on an unknown lease = %v, want ErrLeaseNotFound", err)
	}
	stats := pool.Stats()
	if stats.Renewed != 2 || stats.Rejected != 2 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want two renewals and two rejections", stats)
	}
}

func TestEnqueueRejectsMalformedInput(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	cases := []struct {
		player   string
		rating   int32
		division string
	}{
		{"", 1200, "silver"},
		{"alice", 1200, ""},
		{"alice", 1200, "ghost"},
		{"alice", 3000, "silver"},
	}
	for _, c := range cases {
		if _, err := pool.Enqueue(c.player, c.rating, c.division, 100); !errors.Is(err, impl.ErrPoolArgument) && !errors.Is(err, impl.ErrUnknownDivision) {
			t.Fatalf("Enqueue(%q, %d, %q) = %v, want a rejection", c.player, c.rating, c.division, err)
		}
	}
	if _, err := pool.Enqueue("alice", 3000, "silver", 100); !errors.Is(err, impl.ErrPoolArgument) {
		t.Fatalf("Enqueue with a rating outside the band = %v, want ErrPoolArgument", err)
	}
	stats := pool.Stats()
	if stats.Rejected != 5 || stats.Tickets != 0 || stats.Enqueued != 0 {
		t.Fatalf("Stats() = %+v, want five rejections and no tickets", stats)
	}
	if pool.Generation() != 0 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision untouched", pool.Generation())
	}
}

func TestRegisterDivisionRejectsDegenerateSpecs(t *testing.T) {
	pool := newPool(t)
	specs := []impl.DivisionSpec{
		{ID: "", MinRating: 0, MaxRating: 999, Quota: 2},
		{ID: "inverted", MinRating: 2000, MaxRating: 1000, Quota: 2},
		{ID: "noquota", MinRating: 0, MaxRating: 999, Quota: 0},
	}
	for _, spec := range specs {
		if err := pool.RegisterDivision(spec); !errors.Is(err, impl.ErrPoolArgument) {
			t.Fatalf("RegisterDivision(%+v) = %v, want ErrPoolArgument", spec, err)
		}
	}
	declareDivision(t, pool, "bronze", 0, 999, 2)
	if err := pool.RegisterDivision(impl.DivisionSpec{ID: "bronze", MinRating: 0, MaxRating: 999, Quota: 3}); !errors.Is(err, impl.ErrDuplicateDivision) {
		t.Fatalf("repeated RegisterDivision = %v, want ErrDuplicateDivision", err)
	}
	divisions := pool.Divisions()
	if len(divisions) != 1 || divisions[0] != "bronze" {
		t.Fatalf("Divisions() = %v, want exactly bronze", divisions)
	}
	stats := pool.Stats()
	if stats.Rejected != 4 || stats.Tickets != 0 || stats.Enqueued != 0 {
		t.Fatalf("Stats() = %+v, want four rejections", stats)
	}
}

func TestCancelRejectsUnknownPlayer(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	if _, err := pool.Cancel("ghost"); !errors.Is(err, impl.ErrNoTicket) {
		t.Fatalf("Cancel on an unknown player = %v, want ErrNoTicket", err)
	}
	enqueuePlayer(t, pool, "alice", 1200, "silver", 100)
	cancelled, err := pool.Cancel("alice")
	if err != nil {
		t.Fatalf("Cancel(alice): %v", err)
	}
	if cancelled.Player != "alice" || cancelled.Division != "silver" || cancelled.Revision != 2 {
		t.Fatalf("Cancel(alice) = %+v, want the silver ticket at revision 2", cancelled)
	}
	if _, ok := pool.TicketState("alice"); ok {
		t.Fatal("a cancelled player is still on the waiting list")
	}
	if got := pool.DivisionSize("silver"); got != 0 {
		t.Fatalf("DivisionSize(silver) = %d, want the ticket removed from the index", got)
	}
	if _, err := pool.Cancel("alice"); !errors.Is(err, impl.ErrNoTicket) {
		t.Fatalf("repeated Cancel = %v, want ErrNoTicket", err)
	}
	if _, err := pool.Admit("silver", 200, 1); !errors.Is(err, impl.ErrNoTicket) {
		t.Fatalf("Admit with no waiting ticket = %v, want ErrNoTicket", err)
	}
	stats := pool.Stats()
	if stats.Enqueued != 1 || stats.Cancelled != 1 || stats.Rejected != 3 || stats.Tickets != 0 {
		t.Fatalf("Stats() = %+v, want one cancellation and three rejections", stats)
	}
}

func TestExpireReclaimsStaleTicketsAndLeases(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	enqueuePlayer(t, pool, "alice", 1200, "silver", 180)
	enqueuePlayer(t, pool, "bob", 1210, "silver", 180)
	enqueuePlayer(t, pool, "carol", 1220, "silver", 220)
	admitPlayers(t, pool, "silver", 200, 1)
	report, err := pool.Expire(260)
	if err != nil {
		t.Fatalf("Expire(260): %v", err)
	}
	if report.Now != 260 || report.Expired != 1 || report.Reclaimed != 1 || report.Remaining != 2 || report.Revision != 5 {
		t.Fatalf("Expire(260) = %+v, want bob dropped and alice reclaimed at revision 5", report)
	}
	if _, ok := pool.TicketState("bob"); ok {
		t.Fatal("a stale waiting ticket is still on the list")
	}
	alice, ok := pool.TicketState("alice")
	if !ok || alice.EnqueuedAt != 260 || alice.Revision != 5 {
		t.Fatalf("TicketState(alice) = %+v/%v, want the reclaimed ticket at 260", alice, ok)
	}
	if _, ok := pool.LeaseOf("alice"); ok {
		t.Fatal("a reclaimed player still holds a lease")
	}
	if got := pool.PoolSize(); got != 2 {
		t.Fatalf("PoolSize() = %d, want alice and carol waiting", got)
	}
	if got := pool.ActiveLeases(); got != 0 {
		t.Fatalf("ActiveLeases() = %d, want 0", got)
	}
	report, err = pool.Expire(260)
	if err != nil {
		t.Fatalf("Expire(260) again: %v", err)
	}
	if report.Expired != 0 || report.Reclaimed != 0 || report.Remaining != 2 || report.Revision != 5 {
		t.Fatalf("Expire(260) again = %+v, want a repeated timestamp to change nothing", report)
	}
	if _, err := pool.Expire(99); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("Expire before the current clock = %v, want ErrClockBackwards", err)
	}
	stats := pool.Stats()
	if stats.Expired != 1 || stats.Reclaimed != 1 || stats.Tickets != 2 || stats.Leases != 0 || stats.Rejected != 1 || stats.Scanned > testPoolConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want one expiry and one reclaim inside the scan budget", stats)
	}
	if pool.Generation() != 5 {
		t.Fatalf("Generation() = %d, want 5 after three enqueues, one admission and one expiry", pool.Generation())
	}
}

func TestCheckpointRoundTripKeepsPool(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	enqueuePlayer(t, pool, "alice", 1200, "silver", 100)
	enqueuePlayer(t, pool, "bob", 1230, "silver", 102)
	enqueuePlayer(t, pool, "carol", 2500, "gold", 104)
	admitPlayers(t, pool, "silver", 200, 1)
	data, err := pool.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPool(impl.PoolConfig{MaxPlayers: 4, MaxDivisions: 4, MaxScan: 16, LeaseTTL: 25, MaxWait: 20})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxPlayers != 4 || got.MaxScan != 16 || got.LeaseTTL != 25 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	ticket, ok := fresh.TicketState("bob")
	if !ok || ticket.Rating != 1230 || ticket.Division != "silver" || ticket.EnqueuedAt != 102 || ticket.Revision != 2 {
		t.Fatalf("TicketState(bob) after restore = %+v/%v, want the original silver ticket", ticket, ok)
	}
	lease, ok := fresh.LeaseOf("alice")
	if !ok || lease.LeaseID != "l-1" || lease.ExpiresAt != 230 || lease.Revision != 4 {
		t.Fatalf("LeaseOf(alice) after restore = %+v/%v, want the first lease expiring at 230", lease, ok)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.DivisionSize("silver"); got != 1 {
		t.Fatalf("DivisionSize(silver) after restore = %d, want 1", got)
	}
	if got := fresh.ActiveLeases(); got != 1 {
		t.Fatalf("ActiveLeases() after restore = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-pool-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrPoolSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrPoolSnapshot", i, len(payload), err)
		}
		if lease, ok := fresh.LeaseOf("alice"); !ok || lease.ExpiresAt != 230 || lease.Revision != 4 {
			t.Fatalf("LeaseOf(alice) after rejected payload %d = %+v/%v, want the lease unchanged", i, lease, ok)
		}
	}
	report := admitPlayers(t, fresh, "silver", 210, 1)
	if report.Granted != 1 || report.Waiting != 0 || report.Revision != 5 {
		t.Fatalf("Admit after restore = %+v, want bob admitted at revision 5", report)
	}
	bobLease, ok := fresh.LeaseOf("bob")
	if !ok || bobLease.LeaseID != "l-2" || bobLease.ExpiresAt != 235 {
		t.Fatalf("LeaseOf(bob) = %+v/%v, want the second lease expiring at 235", bobLease, ok)
	}
	released, err := fresh.Release("l-2")
	if err != nil {
		t.Fatalf("Release(l-2): %v", err)
	}
	if released.Player != "bob" || released.Revision != 6 {
		t.Fatalf("Release(l-2) = %+v, want bob released at revision 6", released)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Released != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() after restore = %+v, want one restore, one admission and one release", stats)
	}
}

func TestParallelEnqueuesOnDistinctPlayers(t *testing.T) {
	pool := newPool(t)
	declareCoreDivisions(t, pool)
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(players))
	for i, player := range players {
		wg.Add(1)
		go func(name string, rating int32) {
			defer wg.Done()
			if _, err := pool.Enqueue(name, rating, "silver", 100); err != nil {
				failures <- err
			}
		}(player, int32(1200+i))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Enqueue: %v", err)
	}
	for i, player := range players {
		ticket, ok := pool.TicketState(player)
		if !ok || ticket.Rating != int32(1200+i) || ticket.Division != "silver" {
			t.Fatalf("TicketState(%s) = %+v/%v, want the silver ticket at %d", player, ticket, ok, 1200+i)
		}
	}
	if got := pool.PoolSize(); got != 6 {
		t.Fatalf("PoolSize() = %d, want 6", got)
	}
	if got := pool.DivisionSize("silver"); got != 6 {
		t.Fatalf("DivisionSize(silver) = %d, want 6", got)
	}
	stats := pool.Stats()
	if stats.Enqueued != 6 || stats.Tickets != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six queued tickets and no rejections", stats)
	}
	if pool.Generation() != 6 {
		t.Fatalf("Generation() = %d, want 6 after six enqueues", pool.Generation())
	}
}
