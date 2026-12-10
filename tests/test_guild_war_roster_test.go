package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-guild-war-roster"
)

func testRosterConfig() impl.RosterConfig {
	return impl.RosterConfig{
		MaxWars:    6,
		MaxMembers: 8,
		MaxSeats:   8,
		MaxScan:    64,
	}
}

func newRoster(t *testing.T) *impl.WarRoster {
	t.Helper()
	return impl.NewWarRoster(testRosterConfig())
}

func declareWar(t *testing.T, roster *impl.WarRoster, id string, seats, members int32) {
	t.Helper()
	if err := roster.DeclareWar(impl.WarSpec{ID: id, Seats: seats, Members: members}); err != nil {
		t.Fatalf("DeclareWar(%s): %v", id, err)
	}
}

func enlistPlayer(t *testing.T, roster *impl.WarRoster, war, player string, power int32, at int64) impl.SeatView {
	t.Helper()
	view, err := roster.Enlist(war, player, power, at)
	if err != nil {
		t.Fatalf("Enlist(%s, %s, %d, %d): %v", war, player, power, at, err)
	}
	return view
}

func TestNewRosterAdvertisesEmptyState(t *testing.T) {
	roster := newRoster(t)
	if got := roster.Config(); got != testRosterConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRosterConfig())
	}
	if wars := roster.Wars(); len(wars) != 0 {
		t.Fatalf("Wars() = %v, want no wars", wars)
	}
	if report, ok := roster.WarState("siege"); ok || report.War != "" {
		t.Fatalf("WarState(siege) = %+v/%v, want an unknown war", report, ok)
	}
	if view, ok := roster.SeatOf("siege", "alice"); ok || view.Player != "" {
		t.Fatalf("SeatOf(siege, alice) = %+v/%v, want no seat", view, ok)
	}
	if view, ok := roster.Occupant("siege", 0); ok || view.Player != "" {
		t.Fatalf("Occupant(siege, 0) = %+v/%v, want an empty seat", view, ok)
	}
	if seats, ok := roster.RosterOf("siege"); ok || len(seats) != 0 {
		t.Fatalf("RosterOf(siege) = %v/%v, want an unknown war", seats, ok)
	}
	if got := roster.MemberCount("siege"); got != 0 {
		t.Fatalf("MemberCount(siege) = %d, want 0", got)
	}
	if got := roster.FreeSeats("siege"); got != 0 {
		t.Fatalf("FreeSeats(siege) = %d, want 0", got)
	}
	if seat, ok := roster.LowestFreeSeat("siege"); ok || seat != 0 {
		t.Fatalf("LowestFreeSeat(siege) = %d/%v, want no free seat", seat, ok)
	}
	if got := roster.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := roster.RosterSummary(); got != (impl.RosterSummary{}) {
		t.Fatalf("RosterSummary() = %+v, want zero shape", got)
	}
	if got := roster.Stats(); got != (impl.RosterStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := roster.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	declareWar(t, roster, "siege", 6, 6)
	if wars := roster.Wars(); len(wars) != 1 || wars[0] != "siege" {
		t.Fatalf("Wars() = %v, want exactly siege", wars)
	}
	report, ok := roster.WarState("siege")
	if !ok || report.War != "siege" || report.Members != 0 || report.Seats != 6 || report.Free != 6 || report.Locked || report.Closed || report.Revision != 0 {
		t.Fatalf("WarState(siege) = %+v/%v, want an empty open roster with six seats", report, ok)
	}
	if got := roster.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring a war to leave the revision untouched", got)
	}
}

func TestReconfigureTightensMemberCapacity(t *testing.T) {
	cfg := testRosterConfig()
	cfg.MaxMembers = 2
	roster := impl.NewWarRoster(cfg)
	declareWar(t, roster, "siege", 4, 4)
	enlistPlayer(t, roster, "siege", "alice", 100, 10)
	enlistPlayer(t, roster, "siege", "bob", 120, 11)
	if _, err := roster.Enlist("siege", "carol", 90, 12); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("Enlist past the member capacity = %v, want ErrMemberLimit", err)
	}
	if got := roster.MemberCount("siege"); got != 2 {
		t.Fatalf("MemberCount(siege) = %d, want the rejected player to leave no seat", got)
	}
	if err := roster.Reconfigure(testRosterConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := roster.Config(); got != testRosterConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRosterConfig())
	}
	enlistPlayer(t, roster, "siege", "carol", 90, 12)
	if got := roster.MemberCount("siege"); got != 3 {
		t.Fatalf("MemberCount(siege) = %d, want three members after widening", got)
	}
	stats := roster.Stats()
	if stats.Enlisted != 3 || stats.Members != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three enlistments and one rejection", stats)
	}
}

func TestReconfigureWidensWarCapacity(t *testing.T) {
	cfg := testRosterConfig()
	cfg.MaxWars = 1
	roster := impl.NewWarRoster(cfg)
	declareWar(t, roster, "siege", 6, 6)
	if err := roster.DeclareWar(impl.WarSpec{ID: "raid", Seats: 6, Members: 6}); !errors.Is(err, impl.ErrWarLimit) {
		t.Fatalf("DeclareWar past the war capacity = %v, want ErrWarLimit", err)
	}
	if err := roster.Reconfigure(testRosterConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	declareWar(t, roster, "raid", 6, 6)
	wars := roster.Wars()
	if len(wars) != 2 || wars[0] != "siege" || wars[1] != "raid" {
		t.Fatalf("Wars() = %v, want siege and raid", wars)
	}
	stats := roster.Stats()
	if stats.Declared != 2 || stats.Rejected != 1 || stats.Members != 0 {
		t.Fatalf("Stats() = %+v, want two declared wars and one rejection", stats)
	}
	if roster.Generation() != 0 {
		t.Fatalf("Generation() = %d, want declaring wars to leave the revision untouched", roster.Generation())
	}
}

func TestEnlistAssignsLowestFreeSeat(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	alice := enlistPlayer(t, roster, "siege", "alice", 100, 10)
	if alice.War != "siege" || alice.Player != "alice" || alice.Seat != 0 || alice.Power != 100 || alice.At != 10 || alice.Revision != 1 {
		t.Fatalf("Enlist(alice) = %+v, want seat 0 at revision 1", alice)
	}
	bob := enlistPlayer(t, roster, "siege", "bob", 120, 11)
	if bob.Seat != 1 || bob.Power != 120 || bob.Revision != 2 {
		t.Fatalf("Enlist(bob) = %+v, want seat 1 at revision 2", bob)
	}
	carol := enlistPlayer(t, roster, "siege", "carol", 90, 12)
	if carol.Seat != 2 || carol.Revision != 3 {
		t.Fatalf("Enlist(carol) = %+v, want seat 2 at revision 3", carol)
	}
	if seat, ok := roster.SeatOf("siege", "alice"); !ok || seat != alice {
		t.Fatalf("SeatOf(alice) = %+v/%v, want the first seat", seat, ok)
	}
	if seat, ok := roster.Occupant("siege", 1); !ok || seat != bob {
		t.Fatalf("Occupant(1) = %+v/%v, want bob", seat, ok)
	}
	lineup, ok := roster.RosterOf("siege")
	if !ok || len(lineup) != 3 || lineup[0] != alice || lineup[1] != bob || lineup[2] != carol {
		t.Fatalf("RosterOf(siege) = %+v/%v, want three seats in order", lineup, ok)
	}
	if got := roster.MemberCount("siege"); got != 3 {
		t.Fatalf("MemberCount(siege) = %d, want 3", got)
	}
	if got := roster.FreeSeats("siege"); got != 3 {
		t.Fatalf("FreeSeats(siege) = %d, want 3", got)
	}
	if seat, ok := roster.LowestFreeSeat("siege"); !ok || seat != 3 {
		t.Fatalf("LowestFreeSeat(siege) = %d/%v, want 3", seat, ok)
	}
	stats := roster.Stats()
	if stats.Enlisted != 3 || stats.Members != 3 || stats.Seats != 3 || stats.Rejected != 0 || stats.Scanned > testRosterConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want three members inside the scan budget", stats)
	}
	if got := roster.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3 after three enlistments", got)
	}
	if got := roster.RosterSummary(); got != (impl.RosterSummary{Wars: 1, Members: 3, Seats: 3, Locked: 0, Revision: 3}) {
		t.Fatalf("RosterSummary() = %+v, want one war with three members", got)
	}
}

func TestReserveSeatHonoursRequestedSeat(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	reserved, err := roster.ReserveSeat("siege", "alice", 4)
	if err != nil {
		t.Fatalf("ReserveSeat(alice, 4): %v", err)
	}
	if reserved.Player != "alice" || reserved.Seat != 4 || reserved.Revision != 1 {
		t.Fatalf("ReserveSeat(alice, 4) = %+v, want seat 4 at revision 1", reserved)
	}
	if _, err := roster.ReserveSeat("siege", "bob", 4); !errors.Is(err, impl.ErrSeatOccupied) {
		t.Fatalf("ReserveSeat on an occupied seat = %v, want ErrSeatOccupied", err)
	}
	if _, err := roster.ReserveSeat("siege", "alice", 5); !errors.Is(err, impl.ErrPlayerSeated) {
		t.Fatalf("ReserveSeat for a seated player = %v, want ErrPlayerSeated", err)
	}
	if _, err := roster.ReserveSeat("siege", "carol", 9); !errors.Is(err, impl.ErrRosterArgument) {
		t.Fatalf("ReserveSeat out of range = %v, want ErrRosterArgument", err)
	}
	if seat, ok := roster.SeatOf("siege", "alice"); !ok || seat.Seat != 4 {
		t.Fatalf("SeatOf(alice) = %+v/%v, want seat 4", seat, ok)
	}
	freed, err := roster.ReleaseSeat("siege", 4)
	if err != nil {
		t.Fatalf("ReleaseSeat(4): %v", err)
	}
	if freed.Player != "alice" || freed.Seat != 4 || freed.Revision != 2 {
		t.Fatalf("ReleaseSeat(4) = %+v, want alice freed at revision 2", freed)
	}
	if _, ok := roster.SeatOf("siege", "alice"); ok {
		t.Fatal("a released player still occupies a seat")
	}
	if got := roster.MemberCount("siege"); got != 0 {
		t.Fatalf("MemberCount(siege) = %d, want 0", got)
	}
	if got := roster.FreeSeats("siege"); got != 6 {
		t.Fatalf("FreeSeats(siege) = %d, want 6", got)
	}
	stats := roster.Stats()
	if stats.Reserved != 1 || stats.Released != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one reserve and one release", stats)
	}
	if roster.Generation() != 2 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision at 2", roster.Generation())
	}
}

func TestSwapSeatsExchangesOccupants(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	enlistPlayer(t, roster, "siege", "alice", 100, 10)
	enlistPlayer(t, roster, "siege", "bob", 120, 11)
	report, err := roster.SwapSeats("siege", 0, 1)
	if err != nil {
		t.Fatalf("SwapSeats(0, 1): %v", err)
	}
	if report.War != "siege" || report.LeftSeat != 0 || report.RightSeat != 1 || report.LeftPlayer != "alice" || report.RightPlayer != "bob" || report.Revision != 3 {
		t.Fatalf("SwapSeats(0, 1) = %+v, want alice and bob exchanged at revision 3", report)
	}
	if seat, ok := roster.SeatOf("siege", "alice"); !ok || seat.Seat != 1 {
		t.Fatalf("SeatOf(alice) = %+v/%v, want seat 1", seat, ok)
	}
	if seat, ok := roster.SeatOf("siege", "bob"); !ok || seat.Seat != 0 {
		t.Fatalf("SeatOf(bob) = %+v/%v, want seat 0", seat, ok)
	}
	if _, err := roster.SwapSeats("siege", 1, 1); !errors.Is(err, impl.ErrRosterArgument) {
		t.Fatalf("SwapSeats on one seat = %v, want ErrRosterArgument", err)
	}
	report, err = roster.SwapSeats("siege", 0, 5)
	if err != nil {
		t.Fatalf("SwapSeats(0, 5): %v", err)
	}
	if report.LeftPlayer != "bob" || report.RightPlayer != "" || report.Revision != 4 {
		t.Fatalf("SwapSeats(0, 5) = %+v, want bob moved from the empty-seat swap", report)
	}
	if seat, ok := roster.SeatOf("siege", "bob"); !ok || seat.Seat != 5 {
		t.Fatalf("SeatOf(bob) after second swap = %+v/%v, want seat 5", seat, ok)
	}
	if seat, ok := roster.LowestFreeSeat("siege"); !ok || seat != 0 {
		t.Fatalf("LowestFreeSeat(siege) = %d/%v, want seat 0", seat, ok)
	}
	stats := roster.Stats()
	if stats.Swapped != 2 || stats.Rejected != 1 || stats.Members != 2 {
		t.Fatalf("Stats() = %+v, want two swaps and one rejection", stats)
	}
}

func TestWithdrawFreesSeat(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	enlistPlayer(t, roster, "siege", "alice", 100, 10)
	enlistPlayer(t, roster, "siege", "bob", 120, 11)
	enlistPlayer(t, roster, "siege", "carol", 90, 12)
	withdrawn, err := roster.Withdraw("siege", "bob")
	if err != nil {
		t.Fatalf("Withdraw(bob): %v", err)
	}
	if withdrawn.Player != "bob" || withdrawn.Seat != 1 || withdrawn.Revision != 4 {
		t.Fatalf("Withdraw(bob) = %+v, want bob's seat freed at revision 4", withdrawn)
	}
	if _, ok := roster.SeatOf("siege", "bob"); ok {
		t.Fatal("a withdrawn player still occupies a seat")
	}
	if _, ok := roster.Occupant("siege", 1); ok {
		t.Fatal("a freed seat still reports an occupant")
	}
	if got := roster.MemberCount("siege"); got != 2 {
		t.Fatalf("MemberCount(siege) = %d, want 2", got)
	}
	if got := roster.FreeSeats("siege"); got != 4 {
		t.Fatalf("FreeSeats(siege) = %d, want 4", got)
	}
	if seat, ok := roster.LowestFreeSeat("siege"); !ok || seat != 1 {
		t.Fatalf("LowestFreeSeat(siege) = %d/%v, want 1", seat, ok)
	}
	if _, err := roster.Withdraw("siege", "bob"); !errors.Is(err, impl.ErrPlayerAbsent) {
		t.Fatalf("repeated Withdraw = %v, want ErrPlayerAbsent", err)
	}
	stats := roster.Stats()
	if stats.Withdrawn != 1 || stats.Rejected != 1 || stats.Members != 2 {
		t.Fatalf("Stats() = %+v, want one withdrawal and one rejection", stats)
	}
}

func TestLockRosterFreezesLineup(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	enlistPlayer(t, roster, "siege", "alice", 100, 10)
	enlistPlayer(t, roster, "siege", "bob", 120, 11)
	report, err := roster.LockRoster("siege")
	if err != nil {
		t.Fatalf("LockRoster: %v", err)
	}
	if !report.Locked || report.Members != 2 || report.Free != 4 || report.Revision != 3 {
		t.Fatalf("LockRoster(siege) = %+v, want a locked two-member roster at revision 3", report)
	}
	if _, err := roster.Enlist("siege", "carol", 90, 12); !errors.Is(err, impl.ErrRosterLocked) {
		t.Fatalf("Enlist on a locked roster = %v, want ErrRosterLocked", err)
	}
	if _, err := roster.Withdraw("siege", "alice"); !errors.Is(err, impl.ErrRosterLocked) {
		t.Fatalf("Withdraw on a locked roster = %v, want ErrRosterLocked", err)
	}
	if _, err := roster.SwapSeats("siege", 0, 1); !errors.Is(err, impl.ErrRosterLocked) {
		t.Fatalf("SwapSeats on a locked roster = %v, want ErrRosterLocked", err)
	}
	if err := roster.UnlockRoster("siege"); err != nil {
		t.Fatalf("UnlockRoster: %v", err)
	}
	carol := enlistPlayer(t, roster, "siege", "carol", 90, 12)
	if carol.Seat != 2 || carol.Revision != 4 {
		t.Fatalf("Enlist(carol) after unlocking = %+v, want seat 2 at revision 4", carol)
	}
	stats := roster.Stats()
	if stats.Locked != 1 || stats.Enlisted != 3 || stats.Rejected != 3 || stats.Members != 3 {
		t.Fatalf("Stats() = %+v, want one lock and three rejections", stats)
	}
}

func TestEnlistRejectsMalformedInput(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	cases := []struct {
		war    string
		player string
		power  int32
	}{
		{"ghost", "alice", 100},
		{"", "alice", 100},
		{"siege", "", 100},
		{"siege", "alice", 0},
	}
	for _, c := range cases {
		if _, err := roster.Enlist(c.war, c.player, c.power, 10); !errors.Is(err, impl.ErrUnknownWar) && !errors.Is(err, impl.ErrRosterArgument) {
			t.Fatalf("Enlist(%q, %q, %d) = %v, want a rejection", c.war, c.player, c.power, err)
		}
	}
	stats := roster.Stats()
	if stats.Rejected != 4 || stats.Members != 0 || stats.Enlisted != 0 {
		t.Fatalf("Stats() = %+v, want four rejections and no members", stats)
	}
	if roster.Generation() != 0 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision untouched", roster.Generation())
	}
}

func TestDeclareWarRejectsDegenerateSpecs(t *testing.T) {
	roster := newRoster(t)
	specs := []struct {
		spec impl.WarSpec
		want error
	}{
		{impl.WarSpec{ID: "", Seats: 6, Members: 6}, impl.ErrRosterArgument},
		{impl.WarSpec{ID: "empty", Seats: 0, Members: 0}, impl.ErrRosterArgument},
		{impl.WarSpec{ID: "wide", Seats: 9, Members: 6}, impl.ErrSeatLimit},
		{impl.WarSpec{ID: "crowded", Seats: 5, Members: 7}, impl.ErrRosterArgument},
	}
	for _, c := range specs {
		if err := roster.DeclareWar(c.spec); !errors.Is(err, c.want) {
			t.Fatalf("DeclareWar(%+v) = %v, want %v", c.spec, err, c.want)
		}
	}
	declareWar(t, roster, "siege", 6, 6)
	if err := roster.DeclareWar(impl.WarSpec{ID: "siege", Seats: 6, Members: 6}); !errors.Is(err, impl.ErrDuplicateWar) {
		t.Fatalf("repeated DeclareWar = %v, want ErrDuplicateWar", err)
	}
	if wars := roster.Wars(); len(wars) != 1 || wars[0] != "siege" {
		t.Fatalf("Wars() = %v, want exactly siege", wars)
	}
	stats := roster.Stats()
	if stats.Rejected != 5 || stats.Declared != 1 {
		t.Fatalf("Stats() = %+v, want five rejections and one declared war", stats)
	}
}

func TestWithdrawRejectsUnknownPlayer(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	if _, err := roster.Withdraw("siege", "ghost"); !errors.Is(err, impl.ErrPlayerAbsent) {
		t.Fatalf("Withdraw on an unknown player = %v, want ErrPlayerAbsent", err)
	}
	alice := enlistPlayer(t, roster, "siege", "alice", 100, 10)
	withdrawn, err := roster.Withdraw("siege", "alice")
	if err != nil {
		t.Fatalf("Withdraw(alice): %v", err)
	}
	if withdrawn.Player != "alice" || withdrawn.Seat != alice.Seat || withdrawn.Revision != 2 {
		t.Fatalf("Withdraw(alice) = %+v, want the seat freed at revision 2", withdrawn)
	}
	if _, err := roster.Withdraw("siege", "alice"); !errors.Is(err, impl.ErrPlayerAbsent) {
		t.Fatalf("repeated Withdraw = %v, want ErrPlayerAbsent", err)
	}
	stats := roster.Stats()
	if stats.Enlisted != 1 || stats.Withdrawn != 1 || stats.Rejected != 2 || stats.Members != 0 {
		t.Fatalf("Stats() = %+v, want one withdrawal and two rejections", stats)
	}
}

func TestSeatCapacityStopsAtConfiguredLimit(t *testing.T) {
	cfg := testRosterConfig()
	cfg.MaxSeats = 3
	cfg.MaxMembers = 3
	roster := impl.NewWarRoster(cfg)
	declareWar(t, roster, "siege", 3, 3)
	enlistPlayer(t, roster, "siege", "p0", 100, 10)
	enlistPlayer(t, roster, "siege", "p1", 110, 10)
	enlistPlayer(t, roster, "siege", "p2", 120, 10)
	if _, err := roster.Enlist("siege", "p3", 130, 10); !errors.Is(err, impl.ErrSeatFull) {
		t.Fatalf("Enlist with every seat taken = %v, want ErrSeatFull", err)
	}
	if got := roster.MemberCount("siege"); got != 3 {
		t.Fatalf("MemberCount(siege) = %d, want the rejected player to leave no seat", got)
	}
	if _, err := roster.Withdraw("siege", "p1"); err != nil {
		t.Fatalf("Withdraw(p1): %v", err)
	}
	p3 := enlistPlayer(t, roster, "siege", "p3", 130, 10)
	if p3.Seat != 1 || p3.Revision != 5 {
		t.Fatalf("Enlist(p3) = %+v, want the freed seat 1 at revision 5", p3)
	}
	stats := roster.Stats()
	if stats.Rejected != 1 || stats.Enlisted != 4 || stats.Withdrawn != 1 || stats.Members != 3 {
		t.Fatalf("Stats() = %+v, want four enlistments and one freed seat", stats)
	}
}

func TestCloseWarArchivesRosterWithinScanBudget(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "alpha", 6, 6)
	declareWar(t, roster, "bravo", 6, 6)
	enlistPlayer(t, roster, "alpha", "a0", 100, 10)
	enlistPlayer(t, roster, "alpha", "a1", 110, 10)
	enlistPlayer(t, roster, "alpha", "a2", 120, 10)
	if _, err := roster.Withdraw("alpha", "a1"); err != nil {
		t.Fatalf("Withdraw(a1): %v", err)
	}
	closed, err := roster.CloseWar("alpha")
	if err != nil {
		t.Fatalf("CloseWar(alpha): %v", err)
	}
	if !closed.Closed || closed.Members != 2 || closed.Free != 4 || closed.Revision != 5 {
		t.Fatalf("CloseWar(alpha) = %+v, want two members kept at revision 5", closed)
	}
	enlistPlayer(t, roster, "bravo", "b0", 100, 20)
	enlistPlayer(t, roster, "bravo", "b1", 110, 20)
	report, err := roster.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report.Before != 7 || report.After != 3 || report.Dropped != 4 || report.Revision != 8 {
		t.Fatalf("Compact() = %+v, want seven materials folded into three at revision 8", report)
	}
	alpha, ok := roster.WarState("alpha")
	if !ok || !alpha.Closed || alpha.Members != 2 || alpha.Free != 4 || alpha.Revision != 5 {
		t.Fatalf("WarState(alpha) after compaction = %+v/%v, want the archived lineup", alpha, ok)
	}
	if seat, ok := roster.SeatOf("alpha", "a0"); !ok || seat.Seat != 0 {
		t.Fatalf("SeatOf(alpha, a0) = %+v/%v, want the archived seat", seat, ok)
	}
	if _, err := roster.CloseWar("alpha"); !errors.Is(err, impl.ErrWarClosed) {
		t.Fatalf("repeated CloseWar = %v, want ErrWarClosed", err)
	}
	if _, err := roster.Enlist("alpha", "a3", 90, 30); !errors.Is(err, impl.ErrWarClosed) {
		t.Fatalf("Enlist on a closed war = %v, want ErrWarClosed", err)
	}
	b2 := enlistPlayer(t, roster, "bravo", "b2", 120, 30)
	if b2.Seat != 2 || b2.Revision != 9 {
		t.Fatalf("Enlist(bravo, b2) after compaction = %+v, want seat 2 at revision 9", b2)
	}
	stats := roster.Stats()
	if stats.Compactions != 1 || stats.Compacted != 4 || stats.Closed != 1 || stats.Members != 5 || stats.Seats != 5 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one compaction that folded four materials", stats)
	}
}

func TestCheckpointRoundTripKeepsLineup(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 6, 6)
	enlistPlayer(t, roster, "siege", "alice", 100, 10)
	enlistPlayer(t, roster, "siege", "bob", 120, 11)
	if _, err := roster.ReserveSeat("siege", "carol", 4); err != nil {
		t.Fatalf("ReserveSeat(carol, 4): %v", err)
	}
	data, err := roster.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewWarRoster(impl.RosterConfig{MaxWars: 4, MaxMembers: 8, MaxSeats: 8, MaxScan: 16})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxWars != 4 || got.MaxScan != 16 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	alice, ok := fresh.SeatOf("siege", "alice")
	if !ok || alice.Seat != 0 || alice.Power != 100 || alice.At != 10 || alice.Revision != 1 {
		t.Fatalf("SeatOf(alice) after restore = %+v/%v, want the original seat", alice, ok)
	}
	carol, ok := fresh.Occupant("siege", 4)
	if !ok || carol.Player != "carol" || carol.Revision != 3 {
		t.Fatalf("Occupant(siege, 4) after restore = %+v/%v, want carol", carol, ok)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.MemberCount("siege"); got != 3 {
		t.Fatalf("MemberCount(siege) after restore = %d, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-roster-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrRosterSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrRosterSnapshot", i, len(payload), err)
		}
		if seat, ok := fresh.SeatOf("siege", "alice"); !ok || seat.Seat != 0 || seat.Revision != 1 {
			t.Fatalf("SeatOf(alice) after rejected payload %d = %+v/%v, want the seat unchanged", i, seat, ok)
		}
	}
	dave := enlistPlayer(t, fresh, "siege", "dave", 130, 20)
	if dave.Seat != 2 || dave.Revision != 4 {
		t.Fatalf("Enlist(dave) after restore = %+v, want the second free seat at revision 4", dave)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Enlisted != 4 || stats.Members != 4 {
		t.Fatalf("Stats() after restore = %+v, want one restore and four members", stats)
	}
}

func TestParallelEnlistsOnDistinctPlayers(t *testing.T) {
	roster := newRoster(t)
	declareWar(t, roster, "siege", 8, 8)
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(players))
	for i, player := range players {
		wg.Add(1)
		go func(name string, power int32) {
			defer wg.Done()
			if _, err := roster.Enlist("siege", name, power, 10); err != nil {
				failures <- err
			}
		}(player, int32(100+i*10))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Enlist: %v", err)
	}
	seats := make(map[int32]string, len(players))
	for i, player := range players {
		seat, ok := roster.SeatOf("siege", player)
		if !ok || seat.Power != int32(100+i*10) {
			t.Fatalf("SeatOf(%s) = %+v/%v, want power %d", player, seat, ok, 100+i*10)
		}
		if other, taken := seats[seat.Seat]; taken {
			t.Fatalf("seat %d holds both %s and %s", seat.Seat, other, player)
		}
		seats[seat.Seat] = player
	}
	if got := roster.MemberCount("siege"); got != 6 {
		t.Fatalf("MemberCount(siege) = %d, want 6", got)
	}
	if got := roster.FreeSeats("siege"); got != 2 {
		t.Fatalf("FreeSeats(siege) = %d, want 2", got)
	}
	if lineup, ok := roster.RosterOf("siege"); !ok || len(lineup) != 6 {
		t.Fatalf("RosterOf(siege) = %v/%v, want six occupied seats", lineup, ok)
	}
	stats := roster.Stats()
	if stats.Enlisted != 6 || stats.Members != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six seated players and no rejections", stats)
	}
	if roster.Generation() != 6 {
		t.Fatalf("Generation() = %d, want 6 after six enlistments", roster.Generation())
	}
}
