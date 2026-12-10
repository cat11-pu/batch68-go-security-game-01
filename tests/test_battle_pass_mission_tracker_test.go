package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-battle-pass-mission-tracker"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxMissions: 8,
		MaxPlayers:  8,
		MaxRows:     40,
		MaxScan:     64,
		MaxTiers:    6,
		PointsStep:  100,
	}
}

func newTracker(t *testing.T) *impl.Tracker {
	t.Helper()
	return impl.NewTracker(testConfig())
}

func registerMission(t *testing.T, tracker *impl.Tracker, id, track string, target, points int32) {
	t.Helper()
	if err := tracker.RegisterMission(impl.MissionSpec{ID: id, Track: track, Target: target, Points: points}); err != nil {
		t.Fatalf("RegisterMission(%s, %s, %d, %d): %v", id, track, target, points, err)
	}
}

func registerCoreMissions(t *testing.T, tracker *impl.Tracker) {
	t.Helper()
	registerMission(t, tracker, "daily-kill", "season1", 3, 100)
	registerMission(t, tracker, "daily-raid", "season1", 2, 150)
	registerMission(t, tracker, "weekly-boss", "season2", 4, 300)
}

func advance(t *testing.T, tracker *impl.Tracker, player, mission string, delta int32) impl.MissionView {
	t.Helper()
	view, err := tracker.Advance(player, mission, delta)
	if err != nil {
		t.Fatalf("Advance(%s, %s, %d): %v", player, mission, delta, err)
	}
	return view
}

func complete(t *testing.T, tracker *impl.Tracker, player, mission string) impl.MissionView {
	t.Helper()
	view, err := tracker.Complete(player, mission)
	if err != nil {
		t.Fatalf("Complete(%s, %s): %v", player, mission, err)
	}
	return view
}

func TestNewTrackerAdvertisesEmptyState(t *testing.T) {
	tracker := newTracker(t)
	if got := tracker.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := tracker.Missions(); len(got) != 0 {
		t.Fatalf("Missions() = %v, want no missions", got)
	}
	if spec, ok := tracker.MissionSpecOf("daily-kill"); ok || spec.ID != "" {
		t.Fatalf("MissionSpecOf(daily-kill) = %+v/%v, want an unknown mission", spec, ok)
	}
	if got := tracker.Tracks(); len(got) != 0 {
		t.Fatalf("Tracks() = %v, want no tracks", got)
	}
	if view, ok := tracker.ProgressOf("alice", "daily-kill"); ok || view.Player != "" {
		t.Fatalf("ProgressOf(alice, daily-kill) = %+v/%v, want no progress", view, ok)
	}
	if got := tracker.Pending("alice"); len(got) != 0 {
		t.Fatalf("Pending(alice) = %v, want no pending mission", got)
	}
	if view, ok := tracker.TrackProgress("alice", "season1"); ok || view.Player != "" {
		t.Fatalf("TrackProgress(alice, season1) = %+v/%v, want no track", view, ok)
	}
	if points, ok := tracker.TrackPoints("alice", "season1"); ok || points != 0 {
		t.Fatalf("TrackPoints(alice, season1) = %d/%v, want no points", points, ok)
	}
	if got := tracker.UnlockedTiers("alice", "season1"); got != 0 {
		t.Fatalf("UnlockedTiers(alice, season1) = %d, want 0", got)
	}
	if got := tracker.TierCount("season1", 1); got != 0 {
		t.Fatalf("TierCount(season1, 1) = %d, want 0", got)
	}
	if got := tracker.TierPlayers("season1", 1); len(got) != 0 {
		t.Fatalf("TierPlayers(season1, 1) = %v, want no player", got)
	}
	if tracker.Claimed("alice", "season1", 1) {
		t.Fatal("Claimed(alice, season1, 1) = true, want false")
	}
	if got := tracker.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := tracker.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := tracker.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := tracker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerMission(t, tracker, "daily-kill", "season1", 3, 100)
	if missions := tracker.Missions(); len(missions) != 1 || missions[0] != "daily-kill" {
		t.Fatalf("Missions() = %v, want exactly daily-kill", missions)
	}
	if tracks := tracker.Tracks(); len(tracks) != 1 || tracks[0] != "season1" {
		t.Fatalf("Tracks() = %v, want exactly season1", tracks)
	}
	spec, ok := tracker.MissionSpecOf("daily-kill")
	if !ok || spec != (impl.MissionSpec{ID: "daily-kill", Track: "season1", Target: 3, Points: 100}) {
		t.Fatalf("MissionSpecOf(daily-kill) = %+v/%v, want the registered mission", spec, ok)
	}
	if got := tracker.Summary(); got != (impl.Summary{Missions: 1, Revision: 0}) {
		t.Fatalf("Summary() = %+v, want one mission at revision 0", got)
	}
	if got := tracker.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want registering a mission to leave the counters untouched", got)
	}
	if got := tracker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want registering a mission to leave the revision untouched", got)
	}
}

func TestReconfigureTightensRowBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxRows = 2
	tracker := impl.NewTracker(cfg)
	registerCoreMissions(t, tracker)
	advance(t, tracker, "alice", "daily-kill", 1)
	advance(t, tracker, "bob", "daily-kill", 1)
	if _, err := tracker.Advance("carol", "daily-kill", 1); !errors.Is(err, impl.ErrRowLimit) {
		t.Fatalf("Advance past the row budget = %v, want ErrRowLimit", err)
	}
	if got := tracker.Summary().Rows; got != 2 {
		t.Fatalf("Summary().Rows = %d, want the rejected row to leave no record", got)
	}
	if err := tracker.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := tracker.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	advance(t, tracker, "carol", "daily-kill", 1)
	if got := tracker.Summary().Rows; got != 3 {
		t.Fatalf("Summary().Rows = %d, want three rows after widening", got)
	}
	stats := tracker.Stats()
	if stats.Advanced != 3 || stats.Rows != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three advances and one rejection", stats)
	}
	if got := tracker.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestReconfigureTightensMissionCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxMissions = 1
	tracker := impl.NewTracker(cfg)
	registerMission(t, tracker, "daily-kill", "season1", 3, 100)
	if err := tracker.RegisterMission(impl.MissionSpec{ID: "daily-raid", Track: "season1", Target: 2, Points: 150}); !errors.Is(err, impl.ErrMissionLimit) {
		t.Fatalf("RegisterMission past the mission capacity = %v, want ErrMissionLimit", err)
	}
	if err := tracker.Reconfigure(testConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	registerMission(t, tracker, "daily-raid", "season1", 2, 150)
	missions := tracker.Missions()
	if len(missions) != 2 || missions[0] != "daily-kill" || missions[1] != "daily-raid" {
		t.Fatalf("Missions() = %v, want daily-kill and daily-raid", missions)
	}
	stats := tracker.Stats()
	if stats.Rejected != 1 || stats.Advanced != 0 || stats.Rows != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no rows", stats)
	}
	if got := tracker.Summary().Missions; got != 2 {
		t.Fatalf("Summary().Missions = %d, want 2", got)
	}
	if got := tracker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring missions to leave the revision untouched", got)
	}
}

func TestAdvanceAccumulatesProgress(t *testing.T) {
	tracker := newTracker(t)
	registerCoreMissions(t, tracker)
	first := advance(t, tracker, "alice", "daily-kill", 1)
	if first != (impl.MissionView{Player: "alice", Mission: "daily-kill", Track: "season1", Progress: 1, Target: 3, Points: 0, Completed: false, Revision: 1}) {
		t.Fatalf("Advance(alice, daily-kill, 1) = %+v, want the first progress row", first)
	}
	second := advance(t, tracker, "alice", "daily-kill", 1)
	if second.Progress != 2 || second.Revision != 2 || second.Completed {
		t.Fatalf("Advance(alice, daily-kill, 1) = %+v, want progress 2 at revision 2", second)
	}
	third := advance(t, tracker, "alice", "daily-kill", 1)
	if third.Progress != 3 || third.Revision != 3 || third.Completed || third.Points != 0 {
		t.Fatalf("Advance(alice, daily-kill, 1) = %+v, want the target reached without settlement", third)
	}
	if view, ok := tracker.ProgressOf("alice", "daily-kill"); !ok || view != third {
		t.Fatalf("ProgressOf(alice, daily-kill) = %+v/%v, want the third row", view, ok)
	}
	pending, ok := tracker.TrackProgress("alice", "season1")
	if !ok || pending != (impl.TrackView{Player: "alice", Track: "season1", Completed: 0, Points: 0, Tier: 0, NextTier: 1}) {
		t.Fatalf("TrackProgress(alice, season1) = %+v/%v, want an unsettled track", pending, ok)
	}
	settled := complete(t, tracker, "alice", "daily-kill")
	if settled != (impl.MissionView{Player: "alice", Mission: "daily-kill", Track: "season1", Progress: 3, Target: 3, Points: 100, Completed: true, Revision: 4}) {
		t.Fatalf("Complete(alice, daily-kill) = %+v, want the mission settled at revision 4", settled)
	}
	track, ok := tracker.TrackProgress("alice", "season1")
	if !ok || track != (impl.TrackView{Player: "alice", Track: "season1", Completed: 1, Points: 100, Tier: 1, NextTier: 2}) {
		t.Fatalf("TrackProgress(alice, season1) = %+v/%v, want one settled mission", track, ok)
	}
	if points, ok := tracker.TrackPoints("alice", "season1"); !ok || points != 100 {
		t.Fatalf("TrackPoints(alice, season1) = %d/%v, want 100", points, ok)
	}
	if got := tracker.UnlockedTiers("alice", "season1"); got != 1 {
		t.Fatalf("UnlockedTiers(alice, season1) = %d, want 1", got)
	}
	if got := tracker.TierCount("season1", 1); got != 1 {
		t.Fatalf("TierCount(season1, 1) = %d, want 1", got)
	}
	if got := tracker.TierCount("season1", 2); got != 0 {
		t.Fatalf("TierCount(season1, 2) = %d, want 0", got)
	}
	if players := tracker.TierPlayers("season1", 1); len(players) != 1 || players[0] != "alice" {
		t.Fatalf("TierPlayers(season1, 1) = %v, want alice", players)
	}
	if players := tracker.TierPlayers("season1", 2); len(players) != 0 {
		t.Fatalf("TierPlayers(season1, 2) = %v, want no player", players)
	}
	if got := tracker.Pending("alice"); len(got) != 0 {
		t.Fatalf("Pending(alice) = %+v, want no pending mission", got)
	}
	if got := tracker.Summary(); got != (impl.Summary{Missions: 3, Players: 1, Rows: 1, Completed: 1, Claims: 0, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one settled row", got)
	}
	stats := tracker.Stats()
	if stats.Advanced != 3 || stats.Forced != 1 || stats.Completed != 1 || stats.Rejected != 0 || stats.Rows != 1 {
		t.Fatalf("Stats() = %+v, want three advances and one settlement", stats)
	}
	if got := tracker.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}

func TestCompleteRequiresTargetProgress(t *testing.T) {
	tracker := newTracker(t)
	registerCoreMissions(t, tracker)
	advance(t, tracker, "alice", "daily-kill", 1)
	advance(t, tracker, "alice", "daily-kill", 1)
	if _, err := tracker.Complete("alice", "daily-kill"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("Complete below the target = %v, want ErrNotReady", err)
	}
	advance(t, tracker, "alice", "daily-kill", 1)
	settled := complete(t, tracker, "alice", "daily-kill")
	if settled.Points != 100 || !settled.Completed || settled.Revision != 4 {
		t.Fatalf("Complete(alice, daily-kill) = %+v, want the mission settled at revision 4", settled)
	}
	if _, err := tracker.Complete("alice", "daily-kill"); !errors.Is(err, impl.ErrMissionCompleted) {
		t.Fatalf("repeated Complete = %v, want ErrMissionCompleted", err)
	}
	if _, err := tracker.Advance("alice", "daily-kill", 1); !errors.Is(err, impl.ErrMissionCompleted) {
		t.Fatalf("Advance on a settled mission = %v, want ErrMissionCompleted", err)
	}
	view, ok := tracker.ProgressOf("alice", "daily-kill")
	if !ok || view != settled {
		t.Fatalf("ProgressOf(alice, daily-kill) = %+v/%v, want the settled row unchanged", view, ok)
	}
	stats := tracker.Stats()
	if stats.Advanced != 3 || stats.Forced != 1 || stats.Completed != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three advances, one settlement and three rejections", stats)
	}
	if got := tracker.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want rejected calls to leave the revision at 4", got)
	}
}

func TestCompleteAwardsTrackPoints(t *testing.T) {
	tracker := newTracker(t)
	registerCoreMissions(t, tracker)
	for i := 0; i < 4; i++ {
		advance(t, tracker, "alice", "weekly-boss", 1)
	}
	settled := complete(t, tracker, "alice", "weekly-boss")
	if settled.Points != 300 || !settled.Completed || settled.Track != "season2" || settled.Revision != 5 {
		t.Fatalf("Complete(alice, weekly-boss) = %+v, want 300 points at revision 5", settled)
	}
	track, ok := tracker.TrackProgress("alice", "season2")
	if !ok || track != (impl.TrackView{Player: "alice", Track: "season2", Completed: 1, Points: 300, Tier: 3, NextTier: 4}) {
		t.Fatalf("TrackProgress(alice, season2) = %+v/%v, want three unlocked tiers", track, ok)
	}
	if points, ok := tracker.TrackPoints("alice", "season2"); !ok || points != 300 {
		t.Fatalf("TrackPoints(alice, season2) = %d/%v, want 300", points, ok)
	}
	if got := tracker.UnlockedTiers("alice", "season2"); got != 3 {
		t.Fatalf("UnlockedTiers(alice, season2) = %d, want 3", got)
	}
	if got := tracker.TierCount("season2", 3); got != 1 {
		t.Fatalf("TierCount(season2, 3) = %d, want 1", got)
	}
	if got := tracker.TierCount("season2", 4); got != 0 {
		t.Fatalf("TierCount(season2, 4) = %d, want 0", got)
	}
	if players := tracker.TierPlayers("season2", 3); len(players) != 1 || players[0] != "alice" {
		t.Fatalf("TierPlayers(season2, 3) = %v, want alice", players)
	}
	if got := tracker.Pending("alice"); len(got) != 0 {
		t.Fatalf("Pending(alice) = %+v, want no pending mission", got)
	}
	if _, err := tracker.Complete("alice", "weekly-boss"); !errors.Is(err, impl.ErrMissionCompleted) {
		t.Fatalf("repeated Complete = %v, want ErrMissionCompleted", err)
	}
	stats := tracker.Stats()
	if stats.Advanced != 4 || stats.Forced != 1 || stats.Completed != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want four advances, one settlement and one rejection", stats)
	}
	if got := tracker.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestClaimTierUnlocksRewards(t *testing.T) {
	tracker := newTracker(t)
	registerCoreMissions(t, tracker)
	for i := 0; i < 3; i++ {
		advance(t, tracker, "alice", "daily-kill", 1)
	}
	complete(t, tracker, "alice", "daily-kill")
	for i := 0; i < 2; i++ {
		advance(t, tracker, "alice", "daily-raid", 1)
	}
	complete(t, tracker, "alice", "daily-raid")
	claim, err := tracker.ClaimTier("alice", "season1", 1)
	if err != nil {
		t.Fatalf("ClaimTier(alice, season1, 1): %v", err)
	}
	if claim != (impl.ClaimView{Player: "alice", Track: "season1", Tier: 1, Unlocked: 2, Revision: 8}) {
		t.Fatalf("ClaimTier(alice, season1, 1) = %+v, want the first tier at revision 8", claim)
	}
	if !tracker.Claimed("alice", "season1", 1) {
		t.Fatal("Claimed(alice, season1, 1) = false, want true")
	}
	if tracker.Claimed("alice", "season1", 2) {
		t.Fatal("Claimed(alice, season1, 2) = true, want false")
	}
	if _, err := tracker.ClaimTier("alice", "season1", 1); !errors.Is(err, impl.ErrTierClaimed) {
		t.Fatalf("repeated ClaimTier = %v, want ErrTierClaimed", err)
	}
	if _, err := tracker.ClaimTier("alice", "season1", 3); !errors.Is(err, impl.ErrTierLocked) {
		t.Fatalf("ClaimTier above the unlocked tier = %v, want ErrTierLocked", err)
	}
	track, ok := tracker.TrackProgress("alice", "season1")
	if !ok || track != (impl.TrackView{Player: "alice", Track: "season1", Completed: 2, Points: 250, Tier: 2, NextTier: 3}) {
		t.Fatalf("TrackProgress(alice, season1) = %+v/%v, want two settled missions", track, ok)
	}
	if got := tracker.Summary(); got != (impl.Summary{Missions: 3, Players: 1, Rows: 2, Completed: 2, Claims: 1, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want two settled rows and one claim", got)
	}
	stats := tracker.Stats()
	if stats.Advanced != 5 || stats.Forced != 2 || stats.Completed != 2 || stats.Claimed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want five advances, two settlements, one claim and two rejections", stats)
	}
}

func TestAdvanceRejectsMalformedInput(t *testing.T) {
	tracker := newTracker(t)
	registerCoreMissions(t, tracker)
	cases := []struct {
		player  string
		mission string
		delta   int32
		want    error
	}{
		{"", "daily-kill", 1, impl.ErrInvalidArgument},
		{"alice", "", 1, impl.ErrInvalidArgument},
		{"alice", "ghost", 1, impl.ErrUnknownMission},
		{"alice", "daily-kill", 0, impl.ErrInvalidArgument},
		{"alice", "daily-kill", -2, impl.ErrInvalidArgument},
	}
	for _, c := range cases {
		if _, err := tracker.Advance(c.player, c.mission, c.delta); !errors.Is(err, c.want) {
			t.Fatalf("Advance(%q, %q, %d) = %v, want %v", c.player, c.mission, c.delta, err, c.want)
		}
	}
	stats := tracker.Stats()
	if stats.Rejected != 5 || stats.Advanced != 0 || stats.Rows != 0 {
		t.Fatalf("Stats() = %+v, want five rejections and no rows", stats)
	}
	if got := tracker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision untouched", got)
	}
}

func TestRegisterMissionRejectsDegenerateSpecs(t *testing.T) {
	tracker := newTracker(t)
	specs := []impl.MissionSpec{
		{ID: "", Track: "season1", Target: 1, Points: 1},
		{ID: "m", Track: "", Target: 1, Points: 1},
		{ID: "m", Track: "season1", Target: 0, Points: 1},
		{ID: "m", Track: "season1", Target: 1, Points: 0},
	}
	for _, spec := range specs {
		if err := tracker.RegisterMission(spec); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("RegisterMission(%+v) = %v, want ErrInvalidArgument", spec, err)
		}
	}
	registerMission(t, tracker, "m", "season1", 1, 1)
	if err := tracker.RegisterMission(impl.MissionSpec{ID: "m", Track: "season1", Target: 2, Points: 2}); !errors.Is(err, impl.ErrMissionExists) {
		t.Fatalf("repeated RegisterMission = %v, want ErrMissionExists", err)
	}
	if missions := tracker.Missions(); len(missions) != 1 || missions[0] != "m" {
		t.Fatalf("Missions() = %v, want exactly m", missions)
	}
	stats := tracker.Stats()
	if stats.Rejected != 5 || stats.Advanced != 0 || stats.Rows != 0 {
		t.Fatalf("Stats() = %+v, want five rejections", stats)
	}
	if got := tracker.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
}

func TestResetDropsProgress(t *testing.T) {
	tracker := newTracker(t)
	registerCoreMissions(t, tracker)
	advance(t, tracker, "alice", "daily-kill", 1)
	advance(t, tracker, "alice", "daily-kill", 1)
	dropped, err := tracker.Reset("alice", "daily-kill")
	if err != nil {
		t.Fatalf("Reset(alice, daily-kill): %v", err)
	}
	if dropped != (impl.MissionView{Player: "alice", Mission: "daily-kill", Track: "season1", Progress: 2, Target: 3, Points: 0, Completed: false, Revision: 3}) {
		t.Fatalf("Reset(alice, daily-kill) = %+v, want the dropped row at revision 3", dropped)
	}
	if _, ok := tracker.ProgressOf("alice", "daily-kill"); ok {
		t.Fatal("a reset player still holds a progress row")
	}
	if _, err := tracker.Reset("alice", "daily-kill"); !errors.Is(err, impl.ErrNoProgress) {
		t.Fatalf("repeated Reset = %v, want ErrNoProgress", err)
	}
	for i := 0; i < 3; i++ {
		advance(t, tracker, "bob", "daily-kill", 1)
	}
	complete(t, tracker, "bob", "daily-kill")
	if _, err := tracker.Reset("bob", "daily-kill"); !errors.Is(err, impl.ErrMissionCompleted) {
		t.Fatalf("Reset on a settled mission = %v, want ErrMissionCompleted", err)
	}
	if got := tracker.Summary(); got != (impl.Summary{Missions: 3, Players: 1, Rows: 1, Completed: 1, Claims: 0, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want the dropped row gone", got)
	}
	stats := tracker.Stats()
	if stats.Advanced != 5 || stats.Forced != 1 || stats.Completed != 1 || stats.Reset != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want five advances, one reset and two rejections", stats)
	}
	if got := tracker.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
}

func TestAdvanceHonoursPlayerBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 2
	tracker := impl.NewTracker(cfg)
	registerCoreMissions(t, tracker)
	advance(t, tracker, "alice", "daily-kill", 1)
	advance(t, tracker, "bob", "daily-raid", 1)
	if _, err := tracker.Advance("carol", "daily-kill", 1); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("Advance past the player budget = %v, want ErrPlayerLimit", err)
	}
	if got := tracker.Summary(); got != (impl.Summary{Missions: 3, Players: 2, Rows: 2, Completed: 0, Claims: 0, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two players and two rows", got)
	}
	stats := tracker.Stats()
	if stats.Advanced != 2 || stats.Rows != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two advances and one rejection", stats)
	}
	if got := tracker.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestProgressIndexStaysWithinScanBudget(t *testing.T) {
	tracker := newTracker(t)
	seasonOne := []string{"s1-a", "s1-b", "s1-c"}
	seasonTwo := []string{"s2-a", "s2-b", "s2-c"}
	for _, mission := range seasonOne {
		registerMission(t, tracker, mission, "season1", 3, 100)
	}
	for _, mission := range seasonTwo {
		registerMission(t, tracker, mission, "season2", 2, 150)
	}
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5", "p6", "p7"}
	for _, player := range players {
		for _, mission := range seasonOne {
			advance(t, tracker, player, mission, 1)
		}
		for _, mission := range seasonTwo {
			advance(t, tracker, player, mission, 1)
		}
	}
	if got := tracker.Summary().Rows; got != 48 {
		t.Fatalf("Summary().Rows = %d, want 48", got)
	}
	for _, player := range players {
		if pending := tracker.Pending(player); len(pending) != 6 {
			t.Fatalf("Pending(%s) = %d rows, want 6", player, len(pending))
		}
		track, ok := tracker.TrackProgress(player, "season1")
		if !ok || track != (impl.TrackView{Player: player, Track: "season1", Completed: 0, Points: 0, Tier: 0, NextTier: 1}) {
			t.Fatalf("TrackProgress(%s, season1) = %+v/%v, want an unsettled track", player, track, ok)
		}
	}
	stats := tracker.Stats()
	if stats.Advanced != 48 || stats.Rows != 48 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want 48 advances and no rejection", stats)
	}
	if stats.Scanned <= 0 || stats.Scanned > testConfig().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, testConfig().MaxScan)
	}
	if got := tracker.Generation(); got != 48 {
		t.Fatalf("Generation() = %d, want 48", got)
	}
}

func TestTierIndexCapsAtMaxTiers(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTiers = 2
	tracker := impl.NewTracker(cfg)
	registerMission(t, tracker, "season-close", "season1", 1, 500)
	advance(t, tracker, "alice", "season-close", 1)
	settled := complete(t, tracker, "alice", "season-close")
	if settled.Points != 500 || settled.Revision != 2 {
		t.Fatalf("Complete(alice, season-close) = %+v, want 500 points at revision 2", settled)
	}
	track, ok := tracker.TrackProgress("alice", "season1")
	if !ok || track != (impl.TrackView{Player: "alice", Track: "season1", Completed: 1, Points: 500, Tier: 2, NextTier: 0}) {
		t.Fatalf("TrackProgress(alice, season1) = %+v/%v, want the tier count capped at 2", track, ok)
	}
	if got := tracker.UnlockedTiers("alice", "season1"); got != 2 {
		t.Fatalf("UnlockedTiers(alice, season1) = %d, want 2", got)
	}
	claim, err := tracker.ClaimTier("alice", "season1", 2)
	if err != nil {
		t.Fatalf("ClaimTier(alice, season1, 2): %v", err)
	}
	if claim != (impl.ClaimView{Player: "alice", Track: "season1", Tier: 2, Unlocked: 2, Revision: 3}) {
		t.Fatalf("ClaimTier(alice, season1, 2) = %+v, want the last tier at revision 3", claim)
	}
	if _, err := tracker.ClaimTier("alice", "season1", 3); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ClaimTier beyond the tier bound = %v, want ErrInvalidArgument", err)
	}
	stats := tracker.Stats()
	if stats.Advanced != 1 || stats.Forced != 1 || stats.Completed != 1 || stats.Claimed != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one settlement, one claim and one rejection", stats)
	}
}

func TestCheckpointRoundTripKeepsProgress(t *testing.T) {
	tracker := newTracker(t)
	registerCoreMissions(t, tracker)
	for i := 0; i < 3; i++ {
		advance(t, tracker, "alice", "daily-kill", 1)
	}
	complete(t, tracker, "alice", "daily-kill")
	advance(t, tracker, "bob", "daily-raid", 1)
	if _, err := tracker.ClaimTier("alice", "season1", 1); err != nil {
		t.Fatalf("ClaimTier(alice, season1, 1): %v", err)
	}
	data, err := tracker.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTracker(impl.Config{MaxMissions: 4, MaxPlayers: 4, MaxRows: 10, MaxScan: 16, MaxTiers: 3, PointsStep: 100})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxMissions != 4 || got.MaxScan != 16 || got.MaxTiers != 3 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	alice, ok := fresh.ProgressOf("alice", "daily-kill")
	if !ok || alice != (impl.MissionView{Player: "alice", Mission: "daily-kill", Track: "season1", Progress: 3, Target: 3, Points: 100, Completed: true, Revision: 4}) {
		t.Fatalf("ProgressOf(alice, daily-kill) after restore = %+v/%v, want the settled row", alice, ok)
	}
	bob, ok := fresh.ProgressOf("bob", "daily-raid")
	if !ok || bob != (impl.MissionView{Player: "bob", Mission: "daily-raid", Track: "season1", Progress: 1, Target: 2, Points: 0, Completed: false, Revision: 5}) {
		t.Fatalf("ProgressOf(bob, daily-raid) after restore = %+v/%v, want the open row", bob, ok)
	}
	if !fresh.Claimed("alice", "season1", 1) {
		t.Fatal("Claimed(alice, season1, 1) after restore = false, want true")
	}
	track, ok := fresh.TrackProgress("alice", "season1")
	if !ok || track != (impl.TrackView{Player: "alice", Track: "season1", Completed: 1, Points: 100, Tier: 1, NextTier: 2}) {
		t.Fatalf("TrackProgress(alice, season1) after restore = %+v/%v, want one settled mission", track, ok)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	advance(t, fresh, "bob", "daily-raid", 1)
	settled := complete(t, fresh, "bob", "daily-raid")
	if settled.Points != 150 || settled.Revision != 8 {
		t.Fatalf("Complete(bob, daily-raid) after restore = %+v, want 150 points at revision 8", settled)
	}
	if _, err := fresh.ClaimTier("alice", "season1", 2); !errors.Is(err, impl.ErrTierLocked) {
		t.Fatalf("ClaimTier above the restored tier = %v, want ErrTierLocked", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-tracker-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrTrackerSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrTrackerSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.ProgressOf("alice", "daily-kill"); !ok || view != alice {
			t.Fatalf("ProgressOf(alice, daily-kill) after rejected payload %d = %+v/%v, want the row unchanged", i, view, ok)
		}
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Advanced != 5 || stats.Forced != 2 || stats.Completed != 2 || stats.Claimed != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() after restore = %+v, want the source counters continued", stats)
	}
}

func TestParallelCompletionsOnDistinctPlayers(t *testing.T) {
	tracker := newTracker(t)
	missions := []string{"m0", "m1", "m2", "m3", "m4", "m5"}
	for _, mission := range missions {
		registerMission(t, tracker, mission, "season1", 2, 100)
	}
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(players))
	for i, player := range players {
		wg.Add(1)
		go func(name, mission string) {
			defer wg.Done()
			if _, err := tracker.Advance(name, mission, 1); err != nil {
				failures <- err
				return
			}
			if _, err := tracker.Advance(name, mission, 1); err != nil {
				failures <- err
				return
			}
			if _, err := tracker.Complete(name, mission); err != nil {
				failures <- err
			}
		}(player, missions[i])
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel mission path: %v", err)
	}
	for i, player := range players {
		view, ok := tracker.ProgressOf(player, missions[i])
		if !ok || !view.Completed || view.Points != 100 || view.Progress != 2 {
			t.Fatalf("ProgressOf(%s, %s) = %+v/%v, want one settled mission", player, missions[i], view, ok)
		}
		track, ok := tracker.TrackProgress(player, "season1")
		if !ok || track != (impl.TrackView{Player: player, Track: "season1", Completed: 1, Points: 100, Tier: 1, NextTier: 2}) {
			t.Fatalf("TrackProgress(%s, season1) = %+v/%v, want one settled mission", player, track, ok)
		}
	}
	if got := tracker.TierCount("season1", 1); got != 6 {
		t.Fatalf("TierCount(season1, 1) = %d, want 6", got)
	}
	if got := tracker.Summary(); got != (impl.Summary{Missions: 6, Players: 6, Rows: 6, Completed: 6, Claims: 0, Revision: 18}) {
		t.Fatalf("Summary() = %+v, want six settled rows", got)
	}
	stats := tracker.Stats()
	if stats.Advanced != 12 || stats.Forced != 6 || stats.Completed != 6 || stats.Rows != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want twelve advances and six settlements", stats)
	}
	if got := tracker.Generation(); got != 18 {
		t.Fatalf("Generation() = %d, want 18", got)
	}
}
