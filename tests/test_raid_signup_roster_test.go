package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-raid-signup-roster"
)

func testRosterConfig() impl.RosterConfig {
	return impl.RosterConfig{
		MaxRaids:   4,
		MaxClasses: 4,
		MaxSignups: 8,
		MaxScan:    64,
	}
}

func newRoster(t *testing.T) *impl.Roster {
	t.Helper()
	return impl.NewRoster(testRosterConfig())
}

func registerRaid(t *testing.T, roster *impl.Roster, id string, capacity int) {
	t.Helper()
	if err := roster.RegisterRaid(impl.RaidSpec{ID: id, Capacity: capacity}); err != nil {
		t.Fatalf("RegisterRaid(%s, %d): %v", id, capacity, err)
	}
}

func registerClass(t *testing.T, roster *impl.Roster, raid, class string, quota int) {
	t.Helper()
	if err := roster.RegisterClass(impl.ClassSpec{Raid: raid, Class: class, Quota: quota}); err != nil {
		t.Fatalf("RegisterClass(%s, %s, %d): %v", raid, class, quota, err)
	}
}

func signupPlayer(t *testing.T, roster *impl.Roster, player, raid, class string, at int64) impl.SignupView {
	t.Helper()
	view, err := roster.Signup(player, raid, class, at)
	if err != nil {
		t.Fatalf("Signup(%s, %s, %s, %d): %v", player, raid, class, at, err)
	}
	return view
}

func TestNewRosterAdvertisesEmptyState(t *testing.T) {
	roster := newRoster(t)
	if got := roster.Config(); got != testRosterConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRosterConfig())
	}
	if got := roster.Raids(); len(got) != 0 {
		t.Fatalf("Raids() = %v, want none", got)
	}
	if view, ok := roster.RaidInfo("r1"); ok || view.ID != "" {
		t.Fatalf("RaidInfo(r1) = %+v/%v, want an unknown raid", view, ok)
	}
	if got := roster.Classes("r1"); len(got) != 0 {
		t.Fatalf("Classes(r1) = %v, want none", got)
	}
	if quota, ok := roster.ClassQuota("r1", "mage"); ok || quota != 0 {
		t.Fatalf("ClassQuota(r1, mage) = %d/%v, want an unknown class", quota, ok)
	}
	if view, ok := roster.SignupState("alice", "r1"); ok || view.Player != "" {
		t.Fatalf("SignupState(alice, r1) = %+v/%v, want no signup", view, ok)
	}
	if got := roster.SignupsOf("alice"); len(got) != 0 {
		t.Fatalf("SignupsOf(alice) = %v, want none", got)
	}
	if got := roster.RosterOf("r1"); len(got) != 0 {
		t.Fatalf("RosterOf(r1) = %v, want none", got)
	}
	if got := roster.ClassRoster("r1", "mage"); len(got) != 0 {
		t.Fatalf("ClassRoster(r1, mage) = %v, want none", got)
	}
	if got := roster.ClassCount("r1", "mage"); got != 0 {
		t.Fatalf("ClassCount(r1, mage) = %d, want 0", got)
	}
	if got := roster.ConfirmedCount("r1"); got != 0 {
		t.Fatalf("ConfirmedCount(r1) = %d, want 0", got)
	}
	if got := roster.WaitingCount("r1"); got != 0 {
		t.Fatalf("WaitingCount(r1) = %d, want 0", got)
	}
	if position, ok := roster.PositionOf("alice", "r1"); ok || position != 0 {
		t.Fatalf("PositionOf(alice, r1) = %d/%v, want no position", position, ok)
	}
	if got := roster.LastConfirm(); got != (impl.ConfirmReport{}) {
		t.Fatalf("LastConfirm() = %+v, want zero", got)
	}
	if got := roster.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := roster.Summary(); got != (impl.RosterSummary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := roster.Stats(); got != (impl.RosterStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := roster.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerRaid(t, roster, "r1", 3)
	if got := roster.Raids(); len(got) != 1 || got[0] != "r1" {
		t.Fatalf("Raids() = %v, want exactly r1", got)
	}
	if view, ok := roster.RaidInfo("r1"); !ok || view != (impl.RaidView{ID: "r1", Capacity: 3, Signed: 0, Confirmed: 0, Waiting: 0, Revision: 0}) {
		t.Fatalf("RaidInfo(r1) = %+v/%v, want an empty raid at revision 0", view, ok)
	}
	registerClass(t, roster, "r1", "mage", 2)
	if got := roster.Classes("r1"); len(got) != 1 || got[0] != "mage" {
		t.Fatalf("Classes(r1) = %v, want exactly mage", got)
	}
	if quota, ok := roster.ClassQuota("r1", "mage"); !ok || quota != 2 {
		t.Fatalf("ClassQuota(r1, mage) = %d/%v, want 2", quota, ok)
	}
	if got := roster.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring a raid and a class to leave the revision untouched", got)
	}
	stats := roster.Stats()
	if stats.Signups != 0 || stats.Signed != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want declaring a raid to leave the counters untouched", stats)
	}
}

func TestReconfigureTightensRosterCapacity(t *testing.T) {
	cfg := testRosterConfig()
	cfg.MaxRaids = 1
	cfg.MaxClasses = 1
	cfg.MaxSignups = 1
	roster := impl.NewRoster(cfg)
	registerRaid(t, roster, "r1", 5)
	registerClass(t, roster, "r1", "mage", 5)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	if _, err := roster.Signup("bob", "r1", "mage", 100); !errors.Is(err, impl.ErrSignupLimit) {
		t.Fatalf("Signup past the signup capacity = %v, want ErrSignupLimit", err)
	}
	if err := roster.RegisterRaid(impl.RaidSpec{ID: "r2", Capacity: 2}); !errors.Is(err, impl.ErrRaidLimit) {
		t.Fatalf("RegisterRaid past the raid capacity = %v, want ErrRaidLimit", err)
	}
	if err := roster.RegisterClass(impl.ClassSpec{Raid: "r1", Class: "warrior", Quota: 2}); !errors.Is(err, impl.ErrClassLimit) {
		t.Fatalf("RegisterClass past the class capacity = %v, want ErrClassLimit", err)
	}
	if err := roster.Reconfigure(testRosterConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := roster.Config(); got != testRosterConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRosterConfig())
	}
	signupPlayer(t, roster, "bob", "r1", "mage", 100)
	registerRaid(t, roster, "r2", 2)
	registerClass(t, roster, "r1", "warrior", 2)
	if got := roster.ConfirmedCount("r1"); got != 2 {
		t.Fatalf("ConfirmedCount(r1) = %d, want 2 after widening", got)
	}
	if got := len(roster.Raids()); got != 2 {
		t.Fatalf("Raids() has %d raids, want 2 after widening", got)
	}
	stats := roster.Stats()
	if stats.Signups != 2 || stats.Rejected != 3 || stats.Confirmed != 2 {
		t.Fatalf("Stats() = %+v, want two signups and three rejections", stats)
	}
	if got := roster.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRegisterRaidRejectsDegenerateSpecs(t *testing.T) {
	cfg := testRosterConfig()
	cfg.MaxRaids = 1
	roster := impl.NewRoster(cfg)
	for _, spec := range []impl.RaidSpec{
		{ID: "", Capacity: 3},
		{ID: "zero", Capacity: 0},
		{ID: "negative", Capacity: -1},
	} {
		if err := roster.RegisterRaid(spec); !errors.Is(err, impl.ErrRosterArgument) {
			t.Fatalf("RegisterRaid(%+v) = %v, want ErrRosterArgument", spec, err)
		}
	}
	registerRaid(t, roster, "r1", 3)
	if err := roster.RegisterRaid(impl.RaidSpec{ID: "r1", Capacity: 4}); !errors.Is(err, impl.ErrDuplicateRaid) {
		t.Fatalf("repeated RegisterRaid = %v, want ErrDuplicateRaid", err)
	}
	if err := roster.RegisterRaid(impl.RaidSpec{ID: "r2", Capacity: 2}); !errors.Is(err, impl.ErrRaidLimit) {
		t.Fatalf("RegisterRaid past the raid table = %v, want ErrRaidLimit", err)
	}
	if got := len(roster.Raids()); got != 1 {
		t.Fatalf("Raids() has %d raids, want only r1", got)
	}
	if got := roster.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := roster.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected registrations to leave the revision untouched", got)
	}
}

func TestRegisterClassBindsQuota(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 3)
	registerClass(t, roster, "r1", "mage", 2)
	registerClass(t, roster, "r1", "warrior", 1)
	if got := roster.Classes("r1"); len(got) != 2 || got[0] != "mage" || got[1] != "warrior" {
		t.Fatalf("Classes(r1) = %v, want mage and warrior", got)
	}
	if quota, ok := roster.ClassQuota("r1", "mage"); !ok || quota != 2 {
		t.Fatalf("ClassQuota(r1, mage) = %d/%v, want 2", quota, ok)
	}
	if quota, ok := roster.ClassQuota("r1", "ghost"); ok || quota != 0 {
		t.Fatalf("ClassQuota(r1, ghost) = %d/%v, want an unknown class", quota, ok)
	}
	if err := roster.RegisterClass(impl.ClassSpec{Raid: "r1", Class: "mage", Quota: 3}); !errors.Is(err, impl.ErrDuplicateClass) {
		t.Fatalf("repeated RegisterClass = %v, want ErrDuplicateClass", err)
	}
	if err := roster.RegisterClass(impl.ClassSpec{Raid: "ghost", Class: "mage", Quota: 1}); !errors.Is(err, impl.ErrUnknownRaid) {
		t.Fatalf("RegisterClass on an unknown raid = %v, want ErrUnknownRaid", err)
	}
	if err := roster.RegisterClass(impl.ClassSpec{Raid: "r1", Class: "", Quota: 1}); !errors.Is(err, impl.ErrRosterArgument) {
		t.Fatalf("RegisterClass with an empty class = %v, want ErrRosterArgument", err)
	}
	if err := roster.RegisterClass(impl.ClassSpec{Raid: "r1", Class: "rogue", Quota: 0}); !errors.Is(err, impl.ErrRosterArgument) {
		t.Fatalf("RegisterClass with a zero quota = %v, want ErrRosterArgument", err)
	}
	if got := roster.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := roster.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestSignupConfirmsWhileCapacityAllows(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 2)
	registerClass(t, roster, "r1", "mage", 2)
	registerClass(t, roster, "r1", "warrior", 2)
	alice := signupPlayer(t, roster, "alice", "r1", "mage", 100)
	if alice != (impl.SignupView{Player: "alice", Raid: "r1", Class: "mage", Confirmed: true, Position: 1, SignedAt: 100, Revision: 1}) {
		t.Fatalf("Signup(alice) = %+v, want the first confirmed signup", alice)
	}
	bob := signupPlayer(t, roster, "bob", "r1", "warrior", 105)
	if bob.Player != "bob" || !bob.Confirmed || bob.Position != 2 || bob.Revision != 2 {
		t.Fatalf("Signup(bob) = %+v, want the second confirmed signup", bob)
	}
	carol := signupPlayer(t, roster, "carol", "r1", "mage", 110)
	if carol.Player != "carol" || carol.Confirmed || carol.Position != 3 || carol.Revision != 3 {
		t.Fatalf("Signup(carol) = %+v, want a waiting signup at position 3", carol)
	}
	if view, ok := roster.SignupState("carol", "r1"); !ok || view != carol {
		t.Fatalf("SignupState(carol, r1) = %+v/%v, want the waiting signup", view, ok)
	}
	if rows := roster.RosterOf("r1"); len(rows) != 3 || rows[0].Player != "alice" || rows[1].Player != "bob" || rows[2].Player != "carol" {
		t.Fatalf("RosterOf(r1) = %v, want alice, bob then carol", rows)
	}
	if position, ok := roster.PositionOf("carol", "r1"); !ok || position != 3 {
		t.Fatalf("PositionOf(carol, r1) = %d/%v, want 3", position, ok)
	}
	if position, ok := roster.PositionOf("alice", "r1"); !ok || position != 1 {
		t.Fatalf("PositionOf(alice, r1) = %d/%v, want 1", position, ok)
	}
	if got := roster.ConfirmedCount("r1"); got != 2 {
		t.Fatalf("ConfirmedCount(r1) = %d, want 2", got)
	}
	if got := roster.WaitingCount("r1"); got != 1 {
		t.Fatalf("WaitingCount(r1) = %d, want 1", got)
	}
	if view, ok := roster.RaidInfo("r1"); !ok || view != (impl.RaidView{ID: "r1", Capacity: 2, Signed: 3, Confirmed: 2, Waiting: 1, Revision: 3}) {
		t.Fatalf("RaidInfo(r1) = %+v/%v, want three signups with two confirmed", view, ok)
	}
	stats := roster.Stats()
	if stats.Signups != 3 || stats.Confirmations != 2 || stats.Signed != 3 || stats.Confirmed != 2 || stats.Waiting != 1 {
		t.Fatalf("Stats() = %+v, want three signups and two confirmations", stats)
	}
	if got := roster.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestSignupWaitsWhenClassQuotaExhausted(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 5)
	registerClass(t, roster, "r1", "mage", 1)
	registerClass(t, roster, "r1", "warrior", 5)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	view := signupPlayer(t, roster, "bob", "r1", "mage", 105)
	if view.Confirmed || view.Position != 2 || view.Class != "mage" {
		t.Fatalf("Signup(bob) = %+v, want a waiting mage", view)
	}
	carol := signupPlayer(t, roster, "carol", "r1", "warrior", 110)
	if !carol.Confirmed || carol.Position != 3 {
		t.Fatalf("Signup(carol) = %+v, want a confirmed warrior", carol)
	}
	if got := roster.ConfirmedCount("r1"); got != 2 {
		t.Fatalf("ConfirmedCount(r1) = %d, want 2", got)
	}
	if got := roster.WaitingCount("r1"); got != 1 {
		t.Fatalf("WaitingCount(r1) = %d, want 1", got)
	}
	if position, ok := roster.PositionOf("bob", "r1"); !ok || position != 2 {
		t.Fatalf("PositionOf(bob, r1) = %d/%v, want 2", position, ok)
	}
	if got := roster.ClassCount("r1", "mage"); got != 2 {
		t.Fatalf("ClassCount(r1, mage) = %d, want 2", got)
	}
	if rows := roster.ClassRoster("r1", "mage"); len(rows) != 2 || rows[0].Player != "alice" || rows[1].Player != "bob" {
		t.Fatalf("ClassRoster(r1, mage) = %v, want alice then bob", rows)
	}
	if got := roster.Stats().Confirmations; got != 2 {
		t.Fatalf("Stats().Confirmations = %d, want 2", got)
	}
}

func TestConfirmPromotesWaitingPlayers(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 2)
	registerClass(t, roster, "r1", "mage", 2)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	signupPlayer(t, roster, "bob", "r1", "mage", 105)
	signupPlayer(t, roster, "carol", "r1", "mage", 110)
	report, err := roster.Confirm("r1", 5, 200)
	if err != nil {
		t.Fatalf("Confirm(r1, 5, 200): %v", err)
	}
	if report != (impl.ConfirmReport{Raid: "r1", Granted: 0, Waiting: 1, Confirmed: 2, Scanned: 1, Revision: 3}) {
		t.Fatalf("Confirm with the raid full = %+v, want no grant at revision 3", report)
	}
	if _, err := roster.Withdraw("alice", "r1"); err != nil {
		t.Fatalf("Withdraw(alice, r1): %v", err)
	}
	report, err = roster.Confirm("r1", 5, 210)
	if err != nil {
		t.Fatalf("Confirm(r1, 5, 210): %v", err)
	}
	if report != (impl.ConfirmReport{Raid: "r1", Granted: 1, Waiting: 0, Confirmed: 2, Scanned: 1, Revision: 5}) {
		t.Fatalf("Confirm after a withdrawal = %+v, want carol granted at revision 5", report)
	}
	carol, ok := roster.SignupState("carol", "r1")
	if !ok || !carol.Confirmed || carol.Position != 2 {
		t.Fatalf("SignupState(carol, r1) = %+v/%v, want carol confirmed behind bob", carol, ok)
	}
	if got := roster.LastConfirm(); got != report {
		t.Fatalf("LastConfirm() = %+v, want the reported pass", got)
	}
	stats := roster.Stats()
	if stats.Confirmations != 3 || stats.Withdrawals != 1 || stats.Signups != 3 {
		t.Fatalf("Stats() = %+v, want three signups and three confirmations", stats)
	}
}

func TestWithdrawReleasesPlace(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 1)
	registerClass(t, roster, "r1", "mage", 5)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	signupPlayer(t, roster, "bob", "r1", "mage", 105)
	view, err := roster.Withdraw("alice", "r1")
	if err != nil {
		t.Fatalf("Withdraw(alice, r1): %v", err)
	}
	if view != (impl.SignupView{Player: "alice", Raid: "r1", Class: "mage", Confirmed: true, Position: 1, SignedAt: 100, Revision: 3}) {
		t.Fatalf("Withdraw(alice, r1) = %+v, want alice's confirmed row at revision 3", view)
	}
	if got := roster.ConfirmedCount("r1"); got != 0 {
		t.Fatalf("ConfirmedCount(r1) = %d, want 0", got)
	}
	if got := roster.WaitingCount("r1"); got != 1 {
		t.Fatalf("WaitingCount(r1) = %d, want 1", got)
	}
	if _, err := roster.Withdraw("alice", "r1"); !errors.Is(err, impl.ErrNoSignup) {
		t.Fatalf("repeated Withdraw = %v, want ErrNoSignup", err)
	}
	report, err := roster.Confirm("r1", 5, 200)
	if err != nil {
		t.Fatalf("Confirm(r1, 5, 200): %v", err)
	}
	if report.Granted != 1 || report.Waiting != 0 || report.Confirmed != 1 || report.Scanned != 1 || report.Revision != 4 {
		t.Fatalf("Confirm after a withdrawal = %+v, want bob granted at revision 4", report)
	}
	bob, ok := roster.SignupState("bob", "r1")
	if !ok || !bob.Confirmed || bob.Position != 1 {
		t.Fatalf("SignupState(bob, r1) = %+v/%v, want bob confirmed at the front", bob, ok)
	}
	stats := roster.Stats()
	if stats.Withdrawals != 1 || stats.Rejected != 1 || stats.Confirmations != 1 {
		t.Fatalf("Stats() = %+v, want one withdrawal, one rejection and one confirmation", stats)
	}
	if got := roster.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}

func TestSignupRejectsMalformedInput(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 2)
	registerClass(t, roster, "r1", "mage", 2)
	cases := []struct {
		player string
		raid   string
		class  string
	}{
		{"", "r1", "mage"},
		{"alice", "", "mage"},
		{"alice", "r1", ""},
	}
	for _, c := range cases {
		if _, err := roster.Signup(c.player, c.raid, c.class, 100); !errors.Is(err, impl.ErrRosterArgument) {
			t.Fatalf("Signup(%q, %q, %q) = %v, want ErrRosterArgument", c.player, c.raid, c.class, err)
		}
	}
	if _, err := roster.Signup("alice", "ghost", "mage", 100); !errors.Is(err, impl.ErrUnknownRaid) {
		t.Fatalf("Signup on an unknown raid = %v, want ErrUnknownRaid", err)
	}
	if _, err := roster.Signup("alice", "r1", "warrior", 100); !errors.Is(err, impl.ErrUnknownClass) {
		t.Fatalf("Signup under an unknown class = %v, want ErrUnknownClass", err)
	}
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	if _, err := roster.Signup("alice", "r1", "mage", 100); !errors.Is(err, impl.ErrDuplicateSignup) {
		t.Fatalf("repeated Signup = %v, want ErrDuplicateSignup", err)
	}
	stats := roster.Stats()
	if stats.Signups != 1 || stats.Rejected != 6 || stats.Confirmed != 1 {
		t.Fatalf("Stats() = %+v, want one signup and six rejections", stats)
	}
	if got := roster.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected signups to leave the revision at 1", got)
	}
}

func TestRetireRaidRequiresIdle(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 2)
	registerRaid(t, roster, "r2", 2)
	registerClass(t, roster, "r1", "mage", 2)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	if err := roster.RetireRaid("r1"); !errors.Is(err, impl.ErrRaidBusy) {
		t.Fatalf("RetireRaid with a signup = %v, want ErrRaidBusy", err)
	}
	if _, err := roster.Withdraw("alice", "r1"); err != nil {
		t.Fatalf("Withdraw(alice, r1): %v", err)
	}
	if err := roster.RetireRaid("r1"); err != nil {
		t.Fatalf("RetireRaid(r1): %v", err)
	}
	if got := roster.Raids(); len(got) != 1 || got[0] != "r2" {
		t.Fatalf("Raids() = %v, want only r2", got)
	}
	if got := roster.Classes("r1"); len(got) != 0 {
		t.Fatalf("Classes(r1) = %v, want none", got)
	}
	if quota, ok := roster.ClassQuota("r1", "mage"); ok || quota != 0 {
		t.Fatalf("ClassQuota(r1, mage) = %d/%v, want no class", quota, ok)
	}
	if err := roster.RetireRaid("r1"); !errors.Is(err, impl.ErrUnknownRaid) {
		t.Fatalf("repeated RetireRaid = %v, want ErrUnknownRaid", err)
	}
	stats := roster.Stats()
	if stats.Rejected != 2 || stats.Withdrawals != 1 || stats.Signups != 1 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
	if got := roster.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestConfirmHonoursLimitAndScanBudget(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 2)
	registerClass(t, roster, "r1", "mage", 5)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	signupPlayer(t, roster, "bob", "r1", "mage", 105)
	signupPlayer(t, roster, "carol", "r1", "mage", 110)
	signupPlayer(t, roster, "dave", "r1", "mage", 115)
	report, err := roster.Confirm("r1", 1, 200)
	if err != nil {
		t.Fatalf("Confirm(r1, 1, 200): %v", err)
	}
	if report.Granted != 1 || report.Waiting != 1 || report.Confirmed != 3 || report.Scanned != 1 || report.Revision != 5 {
		t.Fatalf("Confirm with limit 1 = %+v, want only carol granted at revision 5", report)
	}
	if report.Scanned > testRosterConfig().MaxScan {
		t.Fatalf("Confirm scanned %d entries, want at most %d", report.Scanned, testRosterConfig().MaxScan)
	}
	report, err = roster.Confirm("r1", 5, 210)
	if err != nil {
		t.Fatalf("Confirm(r1, 5, 210): %v", err)
	}
	if report.Granted != 1 || report.Waiting != 0 || report.Confirmed != 4 || report.Scanned != 1 || report.Revision != 6 {
		t.Fatalf("Confirm with room = %+v, want dave granted at revision 6", report)
	}
	report, err = roster.Confirm("r1", 5, 220)
	if err != nil {
		t.Fatalf("third Confirm(r1, 5, 220): %v", err)
	}
	if report.Granted != 0 || report.Waiting != 0 || report.Confirmed != 4 || report.Scanned != 0 || report.Revision != 6 {
		t.Fatalf("Confirm with nothing waiting = %+v, want a no-op at revision 6", report)
	}
	if got := roster.Stats().Scanned; got < 0 || got > testRosterConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want inside the budget", got)
	}
}

func TestClassIndexCounts(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 5)
	registerClass(t, roster, "r1", "mage", 2)
	registerClass(t, roster, "r1", "warrior", 2)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	signupPlayer(t, roster, "bob", "r1", "mage", 100)
	signupPlayer(t, roster, "carol", "r1", "warrior", 105)
	signupPlayer(t, roster, "dave", "r1", "warrior", 110)
	if got := roster.ClassCount("r1", "mage"); got != 2 {
		t.Fatalf("ClassCount(r1, mage) = %d, want 2", got)
	}
	if got := roster.ClassCount("r1", "warrior"); got != 2 {
		t.Fatalf("ClassCount(r1, warrior) = %d, want 2", got)
	}
	if rows := roster.ClassRoster("r1", "mage"); len(rows) != 2 || rows[0].Player != "alice" || rows[1].Player != "bob" {
		t.Fatalf("ClassRoster(r1, mage) = %v, want alice then bob", rows)
	}
	if rows := roster.ClassRoster("r1", "warrior"); len(rows) != 2 || rows[0].Player != "carol" || rows[1].Player != "dave" {
		t.Fatalf("ClassRoster(r1, warrior) = %v, want carol then dave", rows)
	}
	for player, want := range map[string]int{"alice": 1, "bob": 2, "carol": 3, "dave": 4} {
		if position, ok := roster.PositionOf(player, "r1"); !ok || position != want {
			t.Fatalf("PositionOf(%s, r1) = %d/%v, want %d", player, position, ok, want)
		}
	}
	if got := roster.ConfirmedCount("r1"); got != 4 {
		t.Fatalf("ConfirmedCount(r1) = %d, want 4", got)
	}
	if got := roster.WaitingCount("r1"); got != 0 {
		t.Fatalf("WaitingCount(r1) = %d, want 0", got)
	}
	if view, ok := roster.RaidInfo("r1"); !ok || view.Signed != 4 || view.Confirmed != 4 || view.Waiting != 0 || view.Revision != 4 {
		t.Fatalf("RaidInfo(r1) = %+v/%v, want four confirmed signups", view, ok)
	}
}

func TestCompactFoldsWithdrawnRows(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 3)
	registerClass(t, roster, "r1", "mage", 3)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	signupPlayer(t, roster, "bob", "r1", "mage", 105)
	for _, player := range []string{"alice", "bob"} {
		if _, err := roster.Withdraw(player, "r1"); err != nil {
			t.Fatalf("Withdraw(%s, r1): %v", player, err)
		}
	}
	report, err := roster.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 5, Before: 2, After: 0, Dropped: 2}) {
		t.Fatalf("Compact() = %+v, want two withdrawn rows folded at revision 5", report)
	}
	report, err = roster.Compact()
	if err != nil {
		t.Fatalf("second Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 5, Before: 0, After: 0, Dropped: 0}) {
		t.Fatalf("second Compact() = %+v, want no change at revision 5", report)
	}
	if got := roster.LastCompaction(); got.Revision != 5 || got.Dropped != 0 {
		t.Fatalf("LastCompaction() = %+v, want the second pass", got)
	}
	if got := roster.Stats().Compactions; got != 2 {
		t.Fatalf("Stats().Compactions = %d, want 2", got)
	}
	if got := roster.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestCheckpointRoundTripKeepsRoster(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 3)
	registerRaid(t, roster, "r2", 1)
	registerClass(t, roster, "r1", "mage", 1)
	registerClass(t, roster, "r1", "warrior", 2)
	registerClass(t, roster, "r2", "mage", 1)
	signupPlayer(t, roster, "alice", "r1", "mage", 100)
	signupPlayer(t, roster, "bob", "r1", "warrior", 105)
	signupPlayer(t, roster, "carol", "r2", "mage", 110)
	signupPlayer(t, roster, "dave", "r1", "mage", 115)
	data, err := roster.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRoster(impl.RosterConfig{MaxRaids: 4, MaxClasses: 4, MaxSignups: 8, MaxScan: 40})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxRaids != 4 || got.MaxClasses != 4 || got.MaxSignups != 8 || got.MaxScan != 40 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	if view, ok := fresh.RaidInfo("r1"); !ok || view.Signed != 3 || view.Confirmed != 2 || view.Waiting != 1 || view.Revision != 4 {
		t.Fatalf("RaidInfo(r1) after restore = %+v/%v, want three signups at revision 4", view, ok)
	}
	dave, ok := fresh.SignupState("dave", "r1")
	if !ok || dave.Confirmed || dave.Position != 3 || dave.SignedAt != 115 || dave.Revision != 4 {
		t.Fatalf("SignupState(dave, r1) after restore = %+v/%v, want the waiting mage", dave, ok)
	}
	if alice, ok := fresh.SignupState("alice", "r1"); !ok || !alice.Confirmed || alice.Position != 1 {
		t.Fatalf("SignupState(alice, r1) after restore = %+v/%v, want the confirmed mage", alice, ok)
	}
	if got := fresh.ClassCount("r1", "mage"); got != 2 {
		t.Fatalf("ClassCount(r1, mage) after restore = %d, want 2", got)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	report, err := fresh.Confirm("r1", 1, 210)
	if err != nil {
		t.Fatalf("Confirm after restore: %v", err)
	}
	if report.Granted != 0 || report.Waiting != 1 || report.Confirmed != 2 || report.Scanned != 1 || report.Revision != 4 {
		t.Fatalf("Confirm with the class quota full = %+v, want no grant at revision 4", report)
	}
	if _, err := fresh.Withdraw("alice", "r1"); err != nil {
		t.Fatalf("Withdraw(alice, r1): %v", err)
	}
	report, err = fresh.Confirm("r1", 1, 220)
	if err != nil {
		t.Fatalf("Confirm after the withdrawal: %v", err)
	}
	if report.Granted != 1 || report.Waiting != 0 || report.Confirmed != 2 || report.Scanned != 1 || report.Revision != 6 {
		t.Fatalf("Confirm after the withdrawal = %+v, want dave granted at revision 6", report)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-roster-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrRosterSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrRosterSnapshot", i, len(payload), err)
		}
		if got, ok := fresh.SignupState("dave", "r1"); !ok || !got.Confirmed || got.Revision != 6 {
			t.Fatalf("SignupState(dave, r1) after rejected payload %d = %+v/%v, want it unchanged", i, got, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
}

func TestParallelSignupsOnDistinctPlayers(t *testing.T) {
	roster := newRoster(t)
	registerRaid(t, roster, "r1", 10)
	registerClass(t, roster, "r1", "mage", 10)
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(players))
	for _, player := range players {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := roster.Signup(name, "r1", "mage", 100); err != nil {
				failures <- err
			}
		}(player)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Signup: %v", err)
	}
	for i, player := range players {
		view, ok := roster.SignupState(player, "r1")
		if !ok || !view.Confirmed || view.Position != i+1 || view.SignedAt != 100 {
			t.Fatalf("SignupState(%s, r1) = %+v/%v, want confirmed at position %d", player, view, ok, i+1)
		}
	}
	if got := roster.ConfirmedCount("r1"); got != 6 {
		t.Fatalf("ConfirmedCount(r1) = %d, want 6", got)
	}
	if got := len(roster.RosterOf("r1")); got != 6 {
		t.Fatalf("RosterOf(r1) has %d rows, want 6", got)
	}
	stats := roster.Stats()
	if stats.Signups != 6 || stats.Confirmations != 6 || stats.Signed != 6 {
		t.Fatalf("Stats() = %+v, want six confirmed signups", stats)
	}
	if got := roster.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
}
