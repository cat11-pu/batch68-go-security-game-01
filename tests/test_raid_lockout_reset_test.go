package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-raid-lockout-reset"
)

func testRaidConfig() impl.Config {
	return impl.Config{
		MaxRaids:    4,
		MaxBosses:   4,
		MaxTeams:    4,
		MaxMembers:  4,
		MaxLockouts: 8,
		MaxScan:     32,
	}
}

func newRaidLockout(t *testing.T) *impl.RaidLockout {
	t.Helper()
	return impl.NewRaidLockout(testRaidConfig())
}

func registerRaid(t *testing.T, board *impl.RaidLockout, raidID string, bosses int, cooldown int64) impl.RaidView {
	t.Helper()
	view, err := board.RegisterRaid(raidID, bosses, cooldown)
	if err != nil {
		t.Fatalf("RegisterRaid(%s, %d, %d): %v", raidID, bosses, cooldown, err)
	}
	return view
}

func registerTeam(t *testing.T, board *impl.RaidLockout, teamID string, members []string) impl.TeamView {
	t.Helper()
	view, err := board.RegisterTeam(teamID, members)
	if err != nil {
		t.Fatalf("RegisterTeam(%s, %v): %v", teamID, members, err)
	}
	return view
}

func startLockout(t *testing.T, board *impl.RaidLockout, teamID, raidID string, at int64) impl.LockoutView {
	t.Helper()
	view, err := board.StartLockout(teamID, raidID, at)
	if err != nil {
		t.Fatalf("StartLockout(%s, %s, %d): %v", teamID, raidID, at, err)
	}
	return view
}

func clearBoss(t *testing.T, board *impl.RaidLockout, teamID, raidID string, boss int, at int64) impl.LockoutView {
	t.Helper()
	view, err := board.ClearBoss(teamID, raidID, boss, at)
	if err != nil {
		t.Fatalf("ClearBoss(%s, %s, %d, %d): %v", teamID, raidID, boss, at, err)
	}
	return view
}

func TestNewRaidLockoutReportsEmptyBoard(t *testing.T) {
	board := newRaidLockout(t)
	if got := board.Config(); got != testRaidConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRaidConfig())
	}
	if got := board.Raids(); len(got) != 0 {
		t.Fatalf("Raids() = %v, want none", got)
	}
	if got := board.Teams(); len(got) != 0 {
		t.Fatalf("Teams() = %v, want none", got)
	}
	if view, ok := board.RaidInfo("r1"); ok || view.ID != "" {
		t.Fatalf("RaidInfo(r1) = %+v/%v, want an unknown raid", view, ok)
	}
	if view, ok := board.TeamInfo("t1"); ok || view.ID != "" {
		t.Fatalf("TeamInfo(t1) = %+v/%v, want an unknown team", view, ok)
	}
	if view, ok := board.Lockout("t1", "r1"); ok || view.Team != "" {
		t.Fatalf("Lockout(t1, r1) = %+v/%v, want an unknown lockout", view, ok)
	}
	if got := board.TeamLockouts("t1"); len(got) != 0 {
		t.Fatalf("TeamLockouts(t1) = %v, want none", got)
	}
	if got := board.RaidTeams("r1"); len(got) != 0 {
		t.Fatalf("RaidTeams(r1) = %v, want none", got)
	}
	if got := board.Members("t1"); len(got) != 0 {
		t.Fatalf("Members(t1) = %v, want none", got)
	}
	if got := board.TeamSize("t1"); got != 0 {
		t.Fatalf("TeamSize(t1) = %d, want 0", got)
	}
	if got := board.BossCleared("t1", "r1", 0); got {
		t.Fatal("BossCleared(t1, r1, 0) reported a cleared boss")
	}
	if got := board.ClearedCount("t1", "r1"); got != 0 {
		t.Fatalf("ClearedCount(t1, r1) = %d, want 0", got)
	}
	if got := board.ClearedBosses("t1", "r1"); len(got) != 0 {
		t.Fatalf("ClearedBosses(t1, r1) = %v, want none", got)
	}
	if got := board.LockoutCount(); got != 0 {
		t.Fatalf("LockoutCount() = %d, want 0", got)
	}
	if got := board.ActiveLockouts(1000); got != 0 {
		t.Fatalf("ActiveLockouts(1000) = %d, want 0", got)
	}
	if got := board.LastReset(); got != (impl.ResetReport{}) {
		t.Fatalf("LastReset() = %+v, want zero", got)
	}
	if got := board.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := board.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := board.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	view := registerRaid(t, board, "r1", 3, 100)
	if view != (impl.RaidView{ID: "r1", Bosses: 3, Cooldown: 100, Lockouts: 0}) {
		t.Fatalf("RegisterRaid(r1, 3, 100) = %+v, want an idle raid", view)
	}
	if got := len(board.Raids()); got != 1 {
		t.Fatalf("Raids() has %d raids, want 1", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring a raid to leave the revision untouched", got)
	}
}

func TestConfigureAppliesNarrowBounds(t *testing.T) {
	cfg := testRaidConfig()
	cfg.MaxRaids = 1
	cfg.MaxTeams = 1
	cfg.MaxMembers = 2
	board := impl.NewRaidLockout(cfg)
	registerRaid(t, board, "r1", 2, 100)
	registerTeam(t, board, "t1", []string{"alice"})
	if _, err := board.RegisterRaid("r2", 1, 50); !errors.Is(err, impl.ErrRaidLimit) {
		t.Fatalf("RegisterRaid past the raid capacity = %v, want ErrRaidLimit", err)
	}
	if _, err := board.RegisterTeam("t2", []string{"bob"}); !errors.Is(err, impl.ErrTeamLimit) {
		t.Fatalf("RegisterTeam past the team capacity = %v, want ErrTeamLimit", err)
	}
	if err := board.Configure(testRaidConfig()); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := board.Config(); got != testRaidConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRaidConfig())
	}
	registerRaid(t, board, "r2", 1, 50)
	registerTeam(t, board, "t2", []string{"bob"})
	if got := len(board.Raids()); got != 2 {
		t.Fatalf("Raids() has %d raids, want 2 after widening", got)
	}
	if got := len(board.Teams()); got != 2 {
		t.Fatalf("Teams() has %d teams, want 2 after widening", got)
	}
	if got := board.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want registrations to leave the revision untouched", got)
	}
}

func TestRegisterRaidValidatesBosses(t *testing.T) {
	cfg := testRaidConfig()
	cfg.MaxRaids = 2
	cfg.MaxBosses = 4
	board := impl.NewRaidLockout(cfg)
	if _, err := board.RegisterRaid("", 2, 100); !errors.Is(err, impl.ErrLockoutArgument) {
		t.Fatalf("RegisterRaid with an empty id = %v, want ErrLockoutArgument", err)
	}
	if _, err := board.RegisterRaid("zero", 0, 100); !errors.Is(err, impl.ErrLockoutArgument) {
		t.Fatalf("RegisterRaid with no bosses = %v, want ErrLockoutArgument", err)
	}
	if _, err := board.RegisterRaid("wide", 5, 100); !errors.Is(err, impl.ErrBossLimit) {
		t.Fatalf("RegisterRaid past the boss bound = %v, want ErrBossLimit", err)
	}
	if _, err := board.RegisterRaid("nodur", 2, 0); !errors.Is(err, impl.ErrLockoutArgument) {
		t.Fatalf("RegisterRaid with a zero cooldown = %v, want ErrLockoutArgument", err)
	}
	view := registerRaid(t, board, "r1", 3, 100)
	if view != (impl.RaidView{ID: "r1", Bosses: 3, Cooldown: 100, Lockouts: 0}) {
		t.Fatalf("RegisterRaid(r1, 3, 100) = %+v, want the declared raid", view)
	}
	if _, err := board.RegisterRaid("r1", 1, 10); !errors.Is(err, impl.ErrDuplicateRaid) {
		t.Fatalf("repeated RegisterRaid = %v, want ErrDuplicateRaid", err)
	}
	registerRaid(t, board, "r2", 1, 50)
	if _, err := board.RegisterRaid("r3", 1, 50); !errors.Is(err, impl.ErrRaidLimit) {
		t.Fatalf("RegisterRaid past the raid capacity = %v, want ErrRaidLimit", err)
	}
	if got := len(board.Raids()); got != 2 {
		t.Fatalf("Raids() has %d raids, want 2", got)
	}
	if got := board.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestRegisterTeamValidatesMembers(t *testing.T) {
	cfg := testRaidConfig()
	cfg.MaxTeams = 2
	cfg.MaxMembers = 3
	board := impl.NewRaidLockout(cfg)
	if _, err := board.RegisterTeam("", []string{"alice"}); !errors.Is(err, impl.ErrLockoutArgument) {
		t.Fatalf("RegisterTeam with an empty id = %v, want ErrLockoutArgument", err)
	}
	if _, err := board.RegisterTeam("t0", []string{""}); !errors.Is(err, impl.ErrLockoutArgument) {
		t.Fatalf("RegisterTeam with an empty member = %v, want ErrLockoutArgument", err)
	}
	if _, err := board.RegisterTeam("t0", []string{"alice", "alice"}); !errors.Is(err, impl.ErrDuplicateMember) {
		t.Fatalf("RegisterTeam with a repeated member = %v, want ErrDuplicateMember", err)
	}
	view := registerTeam(t, board, "t1", []string{"alice", "bob"})
	if view != (impl.TeamView{ID: "t1", Members: 2, Capacity: 3, Lockouts: 0}) {
		t.Fatalf("RegisterTeam(t1, [alice bob]) = %+v, want a two-member team", view)
	}
	if _, err := board.RegisterTeam("t2", []string{"alice"}); !errors.Is(err, impl.ErrPlayerInTeam) {
		t.Fatalf("RegisterTeam with a member of another team = %v, want ErrPlayerInTeam", err)
	}
	if _, err := board.RegisterTeam("t3", []string{"m1", "m2", "m3", "m4"}); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("RegisterTeam past the member bound = %v, want ErrMemberLimit", err)
	}
	if _, err := board.RegisterTeam("t1", []string{"carol"}); !errors.Is(err, impl.ErrDuplicateTeam) {
		t.Fatalf("repeated RegisterTeam = %v, want ErrDuplicateTeam", err)
	}
	registerTeam(t, board, "t2", []string{"carol"})
	if _, err := board.RegisterTeam("t3", []string{"dave"}); !errors.Is(err, impl.ErrTeamLimit) {
		t.Fatalf("RegisterTeam past the team capacity = %v, want ErrTeamLimit", err)
	}
	if got := len(board.Teams()); got != 2 {
		t.Fatalf("Teams() has %d teams, want 2", got)
	}
	if got := board.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestStartLockoutCreatesCooldown(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 3, 100)
	registerTeam(t, board, "t1", []string{"alice", "bob"})
	view := startLockout(t, board, "t1", "r1", 1000)
	want := impl.LockoutView{Team: "t1", Raid: "r1", Bosses: 3, Cleared: 0, StartedAt: 1000, ResetAt: 1100, Resets: 0, Revision: 1}
	if view != want {
		t.Fatalf("StartLockout(t1, r1, 1000) = %+v, want %+v", view, want)
	}
	if got, ok := board.Lockout("t1", "r1"); !ok || got != want {
		t.Fatalf("Lockout(t1, r1) = %+v/%v, want the started lockout", got, ok)
	}
	if got := board.TeamLockouts("t1"); len(got) != 1 || got[0] != want {
		t.Fatalf("TeamLockouts(t1) = %+v, want the started lockout", got)
	}
	if got := board.RaidTeams("r1"); len(got) != 1 || got[0] != "t1" {
		t.Fatalf("RaidTeams(r1) = %v, want t1", got)
	}
	if got := board.LockoutCount(); got != 1 {
		t.Fatalf("LockoutCount() = %d, want 1", got)
	}
	if got := board.ActiveLockouts(1099); got != 1 {
		t.Fatalf("ActiveLockouts(1099) = %d, want 1", got)
	}
	if got := board.ActiveLockouts(1100); got != 0 {
		t.Fatalf("ActiveLockouts(1100) = %d, want 0", got)
	}
	if view, ok := board.TeamInfo("t1"); !ok || view.Lockouts != 1 || view.Members != 2 {
		t.Fatalf("TeamInfo(t1) = %+v/%v, want one lockout over two members", view, ok)
	}
	if view, ok := board.RaidInfo("r1"); !ok || view.Lockouts != 1 || view.Bosses != 3 {
		t.Fatalf("RaidInfo(r1) = %+v/%v, want one lockout over three bosses", view, ok)
	}
	if got := board.Summary(); got != (impl.Summary{Raids: 1, Teams: 1, Members: 2, Lockouts: 1, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one lockout over one team", got)
	}
	if got := board.Stats().Started; got != 1 {
		t.Fatalf("Stats().Started = %d, want 1", got)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestClearBossMarksEachOnce(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 3, 100)
	registerTeam(t, board, "t1", []string{"alice"})
	startLockout(t, board, "t1", "r1", 1000)
	view := clearBoss(t, board, "t1", "r1", 0, 1010)
	if view != (impl.LockoutView{Team: "t1", Raid: "r1", Bosses: 3, Cleared: 1, StartedAt: 1000, ResetAt: 1100, Resets: 0, Revision: 2}) {
		t.Fatalf("ClearBoss(t1, r1, 0, 1010) = %+v, want one cleared boss", view)
	}
	if !board.BossCleared("t1", "r1", 0) {
		t.Fatal("boss 0 is not reported as cleared")
	}
	if got := board.ClearedCount("t1", "r1"); got != 1 {
		t.Fatalf("ClearedCount(t1, r1) = %d, want 1", got)
	}
	if got := board.ClearedBosses("t1", "r1"); len(got) != 1 || got[0] != 0 {
		t.Fatalf("ClearedBosses(t1, r1) = %v, want [0]", got)
	}
	if _, err := board.ClearBoss("t1", "r1", 0, 1011); !errors.Is(err, impl.ErrBossCleared) {
		t.Fatalf("repeated ClearBoss = %v, want ErrBossCleared", err)
	}
	if _, err := board.ClearBoss("t1", "r1", 3, 1012); !errors.Is(err, impl.ErrBossRange) {
		t.Fatalf("ClearBoss past the boss bound = %v, want ErrBossRange", err)
	}
	if _, err := board.ClearBoss("t1", "r1", -1, 1013); !errors.Is(err, impl.ErrBossRange) {
		t.Fatalf("ClearBoss with a negative boss = %v, want ErrBossRange", err)
	}
	if _, err := board.ClearBoss("t1", "r1", 1, 999); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("ClearBoss before the start time = %v, want ErrClockBackwards", err)
	}
	if got := board.Stats().ClearedBosses; got != 1 {
		t.Fatalf("Stats().ClearedBosses = %d, want 1", got)
	}
	if got := board.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := board.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected clears to leave the revision at 2", got)
	}
}

func TestClearBossRejectsExpiredLockout(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 3, 100)
	registerTeam(t, board, "t1", []string{"alice"})
	startLockout(t, board, "t1", "r1", 1000)
	clearBoss(t, board, "t1", "r1", 0, 1099)
	if _, err := board.ClearBoss("t1", "r1", 1, 1100); !errors.Is(err, impl.ErrLockoutExpired) {
		t.Fatalf("ClearBoss after the cooldown = %v, want ErrLockoutExpired", err)
	}
	if got := board.ClearedCount("t1", "r1"); got != 1 {
		t.Fatalf("ClearedCount(t1, r1) = %d, want the rejected clear to change nothing", got)
	}
	if got := board.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := board.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestResetLockoutRequiresExpiry(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 3, 100)
	registerTeam(t, board, "t1", []string{"alice"})
	startLockout(t, board, "t1", "r1", 1000)
	clearBoss(t, board, "t1", "r1", 0, 1010)
	if _, err := board.ResetLockout("t1", "r1", 1099); !errors.Is(err, impl.ErrLockoutActive) {
		t.Fatalf("ResetLockout before the cooldown = %v, want ErrLockoutActive", err)
	}
	report, err := board.ResetLockout("t1", "r1", 1100)
	if err != nil {
		t.Fatalf("ResetLockout(t1, r1, 1100): %v", err)
	}
	want := impl.ResetReport{Team: "t1", Raid: "r1", Cleared: 1, ResetAt: 1200, Scanned: 1, Revision: 3}
	if report != want {
		t.Fatalf("ResetLockout(t1, r1, 1100) = %+v, want %+v", report, want)
	}
	if got, ok := board.Lockout("t1", "r1"); !ok || got != (impl.LockoutView{Team: "t1", Raid: "r1", Bosses: 3, Cleared: 0, StartedAt: 1100, ResetAt: 1200, Resets: 1, Revision: 3}) {
		t.Fatalf("Lockout(t1, r1) after reset = %+v/%v, want a fresh cooldown", got, ok)
	}
	if _, err := board.ResetLockout("t1", "r1", 1100); !errors.Is(err, impl.ErrLockoutActive) {
		t.Fatalf("repeated ResetLockout = %v, want ErrLockoutActive", err)
	}
	if got := board.LastReset(); got != report {
		t.Fatalf("LastReset() = %+v, want the accepted reset", got)
	}
	if got := board.Stats().Resets; got != 1 {
		t.Fatalf("Stats().Resets = %d, want 1", got)
	}
	if got := board.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestResetHonoursScanBudget(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 3, 100)
	registerTeam(t, board, "t1", []string{"alice"})
	startLockout(t, board, "t1", "r1", 1000)
	report, err := board.ResetLockout("t1", "r1", 1100)
	if err != nil {
		t.Fatalf("ResetLockout(t1, r1, 1100): %v", err)
	}
	if report.Scanned < 1 || report.Scanned > testRaidConfig().MaxScan {
		t.Fatalf("ResetLockout scanned %d rows, want between 1 and %d", report.Scanned, testRaidConfig().MaxScan)
	}
	if report.Scanned != 1 {
		t.Fatalf("ResetLockout scanned %d rows, want the indexed lockout only", report.Scanned)
	}
	if got := board.Stats().Resets; got != 1 {
		t.Fatalf("Stats().Resets = %d, want 1", got)
	}
	if got := board.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestMembershipTracksTeamRoster(t *testing.T) {
	board := newRaidLockout(t)
	registerTeam(t, board, "t1", []string{"alice", "bob"})
	if err := board.AddMember("t1", "carol"); err != nil {
		t.Fatalf("AddMember(t1, carol): %v", err)
	}
	if got := board.TeamSize("t1"); got != 3 {
		t.Fatalf("TeamSize(t1) = %d, want 3", got)
	}
	if got := board.Members("t1"); len(got) != 3 || got[0] != "alice" || got[1] != "bob" || got[2] != "carol" {
		t.Fatalf("Members(t1) = %v, want [alice bob carol]", got)
	}
	if err := board.AddMember("t1", "alice"); !errors.Is(err, impl.ErrDuplicateMember) {
		t.Fatalf("AddMember with a present player = %v, want ErrDuplicateMember", err)
	}
	registerTeam(t, board, "t2", []string{"dave"})
	if err := board.AddMember("t1", "dave"); !errors.Is(err, impl.ErrPlayerInTeam) {
		t.Fatalf("AddMember with another team's player = %v, want ErrPlayerInTeam", err)
	}
	if err := board.RemoveMember("t1", "bob"); err != nil {
		t.Fatalf("RemoveMember(t1, bob): %v", err)
	}
	if got := board.Members("t1"); len(got) != 2 || got[0] != "alice" || got[1] != "carol" {
		t.Fatalf("Members(t1) = %v, want [alice carol]", got)
	}
	if err := board.RemoveMember("t1", "bob"); !errors.Is(err, impl.ErrUnknownMember) {
		t.Fatalf("repeated RemoveMember = %v, want ErrUnknownMember", err)
	}
	if err := board.AddMember("t1", "e1"); err != nil {
		t.Fatalf("AddMember(t1, e1): %v", err)
	}
	if err := board.AddMember("t1", "e2"); err != nil {
		t.Fatalf("AddMember(t1, e2): %v", err)
	}
	if err := board.AddMember("t1", "e3"); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("AddMember past the member bound = %v, want ErrMemberLimit", err)
	}
	if got := board.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := board.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want four accepted roster changes", got)
	}
}

func TestStartLockoutRejectsMalformedRequests(t *testing.T) {
	cfg := testRaidConfig()
	cfg.MaxLockouts = 1
	board := impl.NewRaidLockout(cfg)
	registerRaid(t, board, "r1", 2, 100)
	registerTeam(t, board, "t1", []string{"alice"})
	registerTeam(t, board, "t2", nil)
	registerTeam(t, board, "t3", []string{"carol"})
	if _, err := board.StartLockout("t1", "r1", 0); !errors.Is(err, impl.ErrLockoutArgument) {
		t.Fatalf("StartLockout at a zero clock = %v, want ErrLockoutArgument", err)
	}
	if _, err := board.StartLockout("ghost", "r1", 1000); !errors.Is(err, impl.ErrUnknownTeam) {
		t.Fatalf("StartLockout on an unknown team = %v, want ErrUnknownTeam", err)
	}
	if _, err := board.StartLockout("t1", "ghost", 1000); !errors.Is(err, impl.ErrUnknownRaid) {
		t.Fatalf("StartLockout on an unknown raid = %v, want ErrUnknownRaid", err)
	}
	if _, err := board.StartLockout("t2", "r1", 1000); !errors.Is(err, impl.ErrTeamEmpty) {
		t.Fatalf("StartLockout for an empty team = %v, want ErrTeamEmpty", err)
	}
	startLockout(t, board, "t1", "r1", 1000)
	if _, err := board.StartLockout("t1", "r1", 1001); !errors.Is(err, impl.ErrDuplicateLockout) {
		t.Fatalf("repeated StartLockout = %v, want ErrDuplicateLockout", err)
	}
	if _, err := board.StartLockout("t3", "r1", 1002); !errors.Is(err, impl.ErrLockoutLimit) {
		t.Fatalf("StartLockout past the lockout capacity = %v, want ErrLockoutLimit", err)
	}
	if got := board.LockoutCount(); got != 1 {
		t.Fatalf("LockoutCount() = %d, want 1", got)
	}
	if got := board.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestTeamLockoutsListsAllRaids(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 2, 100)
	registerRaid(t, board, "r2", 1, 50)
	registerTeam(t, board, "t1", []string{"alice"})
	startLockout(t, board, "t1", "r1", 1000)
	startLockout(t, board, "t1", "r2", 1010)
	views := board.TeamLockouts("t1")
	if len(views) != 2 {
		t.Fatalf("TeamLockouts(t1) has %d rows, want 2", len(views))
	}
	want := []impl.LockoutView{
		{Team: "t1", Raid: "r1", Bosses: 2, Cleared: 0, StartedAt: 1000, ResetAt: 1100, Resets: 0, Revision: 1},
		{Team: "t1", Raid: "r2", Bosses: 1, Cleared: 0, StartedAt: 1010, ResetAt: 1060, Resets: 0, Revision: 2},
	}
	for i, view := range want {
		if views[i] != view {
			t.Fatalf("TeamLockouts(t1)[%d] = %+v, want %+v", i, views[i], view)
		}
	}
	if got := board.RaidTeams("r1"); len(got) != 1 || got[0] != "t1" {
		t.Fatalf("RaidTeams(r1) = %v, want [t1]", got)
	}
	if got := board.RaidTeams("r2"); len(got) != 1 || got[0] != "t1" {
		t.Fatalf("RaidTeams(r2) = %v, want [t1]", got)
	}
	if view, ok := board.TeamInfo("t1"); !ok || view.Lockouts != 2 {
		t.Fatalf("TeamInfo(t1) = %+v/%v, want two lockouts", view, ok)
	}
	if got := board.LockoutCount(); got != 2 {
		t.Fatalf("LockoutCount() = %d, want 2", got)
	}
	if got := board.ActiveLockouts(1050); got != 2 {
		t.Fatalf("ActiveLockouts(1050) = %d, want 2", got)
	}
	if got := board.ActiveLockouts(1200); got != 0 {
		t.Fatalf("ActiveLockouts(1200) = %d, want 0", got)
	}
}

func TestCompactDropsExpiredLockouts(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 2, 100)
	registerTeam(t, board, "t1", []string{"alice"})
	registerTeam(t, board, "t2", []string{"bob"})
	startLockout(t, board, "t1", "r1", 1000)
	startLockout(t, board, "t2", "r1", 1950)
	report, err := board.Compact(2000)
	if err != nil {
		t.Fatalf("Compact(2000): %v", err)
	}
	if report != (impl.CompactionReport{Revision: 3, Before: 2, After: 1, Dropped: 1, Scanned: 2}) {
		t.Fatalf("Compact(2000) = %+v, want the expired lockout dropped", report)
	}
	if _, ok := board.Lockout("t1", "r1"); ok {
		t.Fatal("a dropped lockout is still visible")
	}
	if _, ok := board.Lockout("t2", "r1"); !ok {
		t.Fatal("compaction dropped an active lockout")
	}
	startLockout(t, board, "t1", "r1", 2000)
	report, err = board.Compact(2000)
	if err != nil {
		t.Fatalf("second Compact(2000): %v", err)
	}
	if report != (impl.CompactionReport{Revision: 4, Before: 2, After: 2, Dropped: 0, Scanned: 2}) {
		t.Fatalf("second Compact(2000) = %+v, want no change at revision 4", report)
	}
	if got := board.LastCompaction(); got != report {
		t.Fatalf("LastCompaction() = %+v, want the second pass", got)
	}
	if got := board.Stats().Compactions; got != 2 {
		t.Fatalf("Stats().Compactions = %d, want 2", got)
	}
	if got := board.LockoutCount(); got != 2 {
		t.Fatalf("LockoutCount() = %d, want 2", got)
	}
	if got := board.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}

func TestCheckpointRoundTripKeepsLockouts(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 3, 100)
	registerTeam(t, board, "t1", []string{"alice", "bob"})
	startLockout(t, board, "t1", "r1", 1000)
	clearBoss(t, board, "t1", "r1", 0, 1010)
	clearBoss(t, board, "t1", "r1", 1, 1020)
	data, err := board.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRaidLockout(impl.Config{
		MaxRaids:    5,
		MaxBosses:   5,
		MaxTeams:    5,
		MaxMembers:  5,
		MaxLockouts: 9,
		MaxScan:     40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxRaids != 5 || got.MaxLockouts != 9 || got.MaxScan != 40 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	if got, ok := fresh.Lockout("t1", "r1"); !ok || got != (impl.LockoutView{Team: "t1", Raid: "r1", Bosses: 3, Cleared: 2, StartedAt: 1000, ResetAt: 1100, Resets: 0, Revision: 3}) {
		t.Fatalf("Lockout(t1, r1) after restore = %+v/%v, want two cleared bosses", got, ok)
	}
	if !fresh.BossCleared("t1", "r1", 1) {
		t.Fatal("boss 1 is not reported as cleared after restore")
	}
	if got := fresh.ClearedBosses("t1", "r1"); len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatalf("ClearedBosses(t1, r1) after restore = %v, want [0 1]", got)
	}
	if got := fresh.Members("t1"); len(got) != 2 || got[0] != "alice" || got[1] != "bob" {
		t.Fatalf("Members(t1) after restore = %v, want [alice bob]", got)
	}
	if got := fresh.RaidTeams("r1"); len(got) != 1 || got[0] != "t1" {
		t.Fatalf("RaidTeams(r1) after restore = %v, want [t1]", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	cleared := clearBoss(t, fresh, "t1", "r1", 2, 1030)
	if cleared.Cleared != 3 || cleared.Revision != 4 {
		t.Fatalf("ClearBoss after restore = %+v, want all three bosses at revision 4", cleared)
	}
	report, err := fresh.ResetLockout("t1", "r1", 1100)
	if err != nil {
		t.Fatalf("ResetLockout after restore: %v", err)
	}
	if report != (impl.ResetReport{Team: "t1", Raid: "r1", Cleared: 3, ResetAt: 1200, Scanned: 1, Revision: 5}) {
		t.Fatalf("ResetLockout after restore = %+v, want the full clear reset", report)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-lockout-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrLockoutSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrLockoutSnapshot", i, len(payload), err)
		}
		if got, ok := fresh.Lockout("t1", "r1"); !ok || got.Cleared != 0 || got.Resets != 1 || got.Revision != 5 {
			t.Fatalf("Lockout(t1, r1) after rejected payload %d = %+v/%v, want it unchanged", i, got, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
}

func TestParallelStartsOnDistinctTeams(t *testing.T) {
	board := newRaidLockout(t)
	registerRaid(t, board, "r1", 2, 100)
	registerRaid(t, board, "r2", 2, 100)
	registerTeam(t, board, "t0", []string{"p0"})
	registerTeam(t, board, "t1", []string{"p1"})
	registerTeam(t, board, "t2", []string{"p2"})
	registerTeam(t, board, "t3", []string{"p3"})
	type job struct {
		team string
		raid string
	}
	jobs := []job{
		{"t0", "r1"},
		{"t1", "r1"},
		{"t2", "r2"},
		{"t3", "r2"},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(team, raid string) {
			defer wg.Done()
			if _, err := board.StartLockout(team, raid, 1000); err != nil {
				failures <- err
			}
		}(item.team, item.raid)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("StartLockout: %v", err)
	}
	if got := board.LockoutCount(); got != 4 {
		t.Fatalf("LockoutCount() = %d, want 4", got)
	}
	if got := board.RaidTeams("r1"); len(got) != 2 || got[0] != "t0" || got[1] != "t1" {
		t.Fatalf("RaidTeams(r1) = %v, want [t0 t1]", got)
	}
	if got := board.RaidTeams("r2"); len(got) != 2 || got[0] != "t2" || got[1] != "t3" {
		t.Fatalf("RaidTeams(r2) = %v, want [t2 t3]", got)
	}
	if got := board.Stats().Started; got != 4 {
		t.Fatalf("Stats().Started = %d, want 4", got)
	}
	if got := board.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}
