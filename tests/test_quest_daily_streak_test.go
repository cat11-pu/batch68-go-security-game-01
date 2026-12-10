package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-quest-daily-streak"
)

func testStreakConfig() impl.Config {
	return impl.Config{
		MaxPlayers:       6,
		MaxBackfillCards: 2,
		MaxHistoryDays:   4,
		MaxMilestones:    4,
		MaxScan:          32,
	}
}

func newStreak(t *testing.T) *impl.DailyQuestStreak {
	t.Helper()
	return impl.NewDailyQuestStreak(testStreakConfig())
}

func enrollPlayer(t *testing.T, ledger *impl.DailyQuestStreak, player string) impl.PlayerView {
	t.Helper()
	view, err := ledger.EnrollPlayer(player)
	if err != nil {
		t.Fatalf("EnrollPlayer(%s): %v", player, err)
	}
	return view
}

func recordDay(t *testing.T, ledger *impl.DailyQuestStreak, player string, day uint64) impl.CompletionReceipt {
	t.Helper()
	receipt, err := ledger.RecordCompletion(player, day)
	if err != nil {
		t.Fatalf("RecordCompletion(%s, %d): %v", player, day, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func advanceTo(t *testing.T, ledger *impl.DailyQuestStreak, day uint64) impl.DayReport {
	t.Helper()
	report, err := ledger.AdvanceDay(day)
	if err != nil {
		t.Fatalf("AdvanceDay(%d): %v", day, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func backfillDay(t *testing.T, ledger *impl.DailyQuestStreak, player string, day uint64) impl.BackfillReceipt {
	t.Helper()
	receipt, err := ledger.UseBackfillCard(player, day)
	if err != nil {
		t.Fatalf("UseBackfillCard(%s, %d): %v", player, day, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func claimTier(t *testing.T, ledger *impl.DailyQuestStreak, player string, days int32) impl.ClaimReceipt {
	t.Helper()
	receipt, err := ledger.ClaimMilestone(player, days)
	if err != nil {
		t.Fatalf("ClaimMilestone(%s, %d): %v", player, days, err)
	}
	return receipt
}

func undoDay(t *testing.T, ledger *impl.DailyQuestStreak, player string, day uint64) impl.UndoReport {
	t.Helper()
	report, err := ledger.UndoCompletion(player, day)
	if err != nil {
		t.Fatalf("UndoCompletion(%s, %d): %v", player, day, err)
	}
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewDailyQuestStreak(testStreakConfig())
	if got := ledger.Config(); got != testStreakConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testStreakConfig())
	}
	if got := ledger.CurrentDay(); got != 1 {
		t.Fatalf("CurrentDay() = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Milestones(); len(got) != 0 {
		t.Fatalf("Milestones() = %v, want none", got)
	}
	if view, ok := ledger.MilestoneAt(3); ok || view.Days != 0 {
		t.Fatalf("MilestoneAt(3) = %+v/%v, want no tier", view, ok)
	}
	if got := ledger.MilestoneCount(); got != 0 {
		t.Fatalf("MilestoneCount() = %d, want 0", got)
	}
	if got := ledger.Players(); len(got) != 0 {
		t.Fatalf("Players() = %v, want none", got)
	}
	if view, ok := ledger.Player("alice"); ok || view.Player != "" {
		t.Fatalf("Player(alice) = %+v/%v, want an unknown player", view, ok)
	}
	if view, ok := ledger.Streak("alice"); ok || view.Player != "" {
		t.Fatalf("Streak(alice) = %+v/%v, want an unknown player", view, ok)
	}
	if view, ok := ledger.Completion("alice", 1); ok || view.Done {
		t.Fatalf("Completion(alice, 1) = %+v/%v, want no record", view, ok)
	}
	if got := ledger.DayPlayers(1); len(got) != 0 {
		t.Fatalf("DayPlayers(1) = %v, want none", got)
	}
	if got := ledger.ActivePlayers(); len(got) != 0 {
		t.Fatalf("ActivePlayers() = %v, want none", got)
	}
	if got := ledger.PendingBackfills(); len(got) != 0 {
		t.Fatalf("PendingBackfills() = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastCompletion(); got != (impl.CompletionReceipt{}) {
		t.Fatalf("LastCompletion() = %+v, want zero", got)
	}
	if got := ledger.LastBackfill(); got != (impl.BackfillReceipt{}) {
		t.Fatalf("LastBackfill() = %+v, want zero", got)
	}
	if got := ledger.LastArchive(); got != (impl.ArchiveReport{}) {
		t.Fatalf("LastArchive() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newStreak(t)
	enrollPlayer(t, ledger, "alice")
	enrollPlayer(t, ledger, "bob")
	tight := testStreakConfig()
	tight.MaxPlayers = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the current player count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testStreakConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxPlayers:       5,
		MaxBackfillCards: 3,
		MaxHistoryDays:   5,
		MaxMilestones:    4,
		MaxScan:          40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := enrollPlayer(t, ledger, "carol")
	if view != (impl.PlayerView{Player: "carol", Cards: 3, EnrolledDay: 1, Revision: 3}) {
		t.Fatalf("EnrollPlayer(carol) = %+v, want three cards at revision 3", view)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{
		MaxPlayers:       5,
		MaxBackfillCards: 3,
		MaxHistoryDays:   -1,
		MaxMilestones:    4,
		MaxScan:          40,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative history window = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	stats := ledger.Stats()
	if stats.Enrolled != 3 || stats.Rejected != 3 || stats.Players != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three enrollments and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRegisterMilestoneIndexesTiers(t *testing.T) {
	ledger := newStreak(t)
	for _, spec := range []impl.MilestoneSpec{
		{Days: 3, Reward: 30},
		{Days: 7, Reward: 100},
		{Days: 14, Reward: 250},
	} {
		if err := ledger.RegisterMilestone(spec); err != nil {
			t.Fatalf("RegisterMilestone(%+v): %v", spec, err)
		}
	}
	if got := ledger.MilestoneCount(); got != 3 {
		t.Fatalf("MilestoneCount() = %d, want 3", got)
	}
	want := []impl.MilestoneView{
		{Days: 3, Reward: 30},
		{Days: 7, Reward: 100},
		{Days: 14, Reward: 250},
	}
	if got := ledger.Milestones(); !slices.Equal(got, want) {
		t.Fatalf("Milestones() = %+v, want %+v", got, want)
	}
	if view, ok := ledger.MilestoneAt(7); !ok || view != (impl.MilestoneView{Days: 7, Reward: 100}) {
		t.Fatalf("MilestoneAt(7) = %+v/%v, want the seven-day tier", view, ok)
	}
	if view, ok := ledger.MilestoneAt(5); ok || view.Days != 0 {
		t.Fatalf("MilestoneAt(5) = %+v/%v, want no tier", view, ok)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 7, Reward: 100}); !errors.Is(err, impl.ErrDuplicateMilestone) {
		t.Fatalf("repeated RegisterMilestone = %v, want ErrDuplicateMilestone", err)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 5, Reward: 50}); !errors.Is(err, impl.ErrMilestoneOrder) {
		t.Fatalf("RegisterMilestone out of order = %v, want ErrMilestoneOrder", err)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 0, Reward: 10}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterMilestone with zero days = %v, want ErrArgument", err)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 21, Reward: -1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterMilestone with a negative reward = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Revision != 0 {
		t.Fatalf("Stats() = %+v, want four rejections and no milestone counted", stats)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations to leave the revision untouched", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
	small := impl.NewDailyQuestStreak(impl.Config{
		MaxPlayers:       2,
		MaxBackfillCards: 1,
		MaxHistoryDays:   3,
		MaxMilestones:    2,
		MaxScan:          16,
	})
	if err := small.RegisterMilestone(impl.MilestoneSpec{Days: 3, Reward: 30}); err != nil {
		t.Fatalf("RegisterMilestone(3): %v", err)
	}
	if err := small.RegisterMilestone(impl.MilestoneSpec{Days: 7, Reward: 100}); err != nil {
		t.Fatalf("RegisterMilestone(7): %v", err)
	}
	if err := small.RegisterMilestone(impl.MilestoneSpec{Days: 14, Reward: 250}); !errors.Is(err, impl.ErrMilestoneLimit) {
		t.Fatalf("RegisterMilestone past the tier capacity = %v, want ErrMilestoneLimit", err)
	}
	if got := small.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
}

func TestEnrollAndRecordCompletionBuildStreak(t *testing.T) {
	ledger := newStreak(t)
	alice := enrollPlayer(t, ledger, "alice")
	if alice != (impl.PlayerView{Player: "alice", Cards: 2, EnrolledDay: 1, Revision: 1}) {
		t.Fatalf("EnrollPlayer(alice) = %+v, want two cards at revision 1", alice)
	}
	if view, ok := ledger.Player("alice"); !ok || view != alice {
		t.Fatalf("Player(alice) = %+v/%v, want the enrolled player", view, ok)
	}
	enrollPlayer(t, ledger, "bob")
	first := recordDay(t, ledger, "alice", 1)
	first.Scanned = 0
	if first != (impl.CompletionReceipt{Player: "alice", Day: 1, Streak: 1, Best: 1, Cards: 2, Completed: 1, Revision: 3}) {
		t.Fatalf("RecordCompletion(alice, 1) = %+v, want the first day at revision 3", first)
	}
	advanceTo(t, ledger, 2)
	recordDay(t, ledger, "alice", 2)
	advanceTo(t, ledger, 3)
	third := recordDay(t, ledger, "alice", 3)
	third.Scanned = 0
	if third != (impl.CompletionReceipt{Player: "alice", Day: 3, Streak: 3, Best: 3, Cards: 2, Completed: 3, Revision: 7}) {
		t.Fatalf("RecordCompletion(alice, 3) = %+v, want a three-day streak at revision 7", third)
	}
	bob := recordDay(t, ledger, "bob", 3)
	bob.Scanned = 0
	if bob != (impl.CompletionReceipt{Player: "bob", Day: 3, Streak: 1, Best: 1, Cards: 2, Completed: 1, Revision: 8}) {
		t.Fatalf("RecordCompletion(bob, 3) = %+v, want a one-day streak at revision 8", bob)
	}
	if view, ok := ledger.Streak("alice"); !ok || view != (impl.StreakView{
		Player: "alice", Streak: 3, Best: 3, LastDay: 3, Retained: 3, Completed: 3, Cards: 2, Claims: 0, Revision: 7,
	}) {
		t.Fatalf("Streak(alice) = %+v/%v, want a three-day streak", view, ok)
	}
	if view, ok := ledger.Streak("bob"); !ok || view != (impl.StreakView{
		Player: "bob", Streak: 1, Best: 1, LastDay: 3, Retained: 1, Completed: 1, Cards: 2, Claims: 0, Revision: 8,
	}) {
		t.Fatalf("Streak(bob) = %+v/%v, want a one-day streak", view, ok)
	}
	if view, ok := ledger.Completion("alice", 2); !ok || view != (impl.DayView{Player: "alice", Day: 2, Done: true}) {
		t.Fatalf("Completion(alice, 2) = %+v/%v, want the second day", view, ok)
	}
	if view, ok := ledger.Completion("alice", 4); ok || view.Done {
		t.Fatalf("Completion(alice, 4) = %+v/%v, want no record", view, ok)
	}
	wantStrings(t, "DayPlayers(2)", ledger.DayPlayers(2), []string{"alice"})
	wantStrings(t, "DayPlayers(3)", ledger.DayPlayers(3), []string{"alice", "bob"})
	wantStrings(t, "ActivePlayers()", ledger.ActivePlayers(), []string{"alice", "bob"})
	wantStrings(t, "PendingBackfills()", ledger.PendingBackfills(), nil)
	if _, err := ledger.RecordCompletion("alice", 3); !errors.Is(err, impl.ErrDuplicateCompletion) {
		t.Fatalf("repeated RecordCompletion = %v, want ErrDuplicateCompletion", err)
	}
	if _, err := ledger.RecordCompletion("alice", 2); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("RecordCompletion on an older day = %v, want ErrDayMismatch", err)
	}
	if _, err := ledger.RecordCompletion("", 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordCompletion with an empty player = %v, want ErrArgument", err)
	}
	if _, err := ledger.RecordCompletion("ghost", 3); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("RecordCompletion for an unknown player = %v, want ErrUnknownPlayer", err)
	}
	stats := ledger.Stats()
	if stats.Enrolled != 2 || stats.Completions != 4 || stats.Rejected != 4 || stats.Active != 2 || stats.Pending != 0 || stats.Players != 2 {
		t.Fatalf("Stats() = %+v, want two players, four completions and four rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Players: 2, Active: 2, Pending: 0, Milestones: 0, Records: 4, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want two active players over four records", got)
	}
	if got := ledger.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAdvanceDayTracksActiveAndPending(t *testing.T) {
	ledger := newStreak(t)
	enrollPlayer(t, ledger, "alice")
	enrollPlayer(t, ledger, "bob")
	enrollPlayer(t, ledger, "carol")
	recordDay(t, ledger, "alice", 1)
	recordDay(t, ledger, "bob", 1)
	second := advanceTo(t, ledger, 2)
	second.Scanned = 0
	if second != (impl.DayReport{Day: 2, Previous: 1, Active: 2, Pending: 0, Revision: 6}) {
		t.Fatalf("AdvanceDay(2) = %+v, want two active players at revision 6", second)
	}
	recordDay(t, ledger, "alice", 2)
	third := advanceTo(t, ledger, 3)
	third.Scanned = 0
	if third != (impl.DayReport{Day: 3, Previous: 2, Active: 1, Pending: 1, Revision: 8}) {
		t.Fatalf("AdvanceDay(3) = %+v, want one active and one pending player", third)
	}
	wantStrings(t, "ActivePlayers() after day 3", ledger.ActivePlayers(), []string{"alice"})
	wantStrings(t, "PendingBackfills() after day 3", ledger.PendingBackfills(), []string{"bob"})
	if view, ok := ledger.Streak("bob"); !ok || view.Streak != 0 || view.Best != 1 || view.LastDay != 1 {
		t.Fatalf("Streak(bob) after the missed day = %+v/%v, want a broken streak with the best kept", view, ok)
	}
	fourth := advanceTo(t, ledger, 4)
	fourth.Scanned = 0
	if fourth != (impl.DayReport{Day: 4, Previous: 3, Active: 0, Pending: 2, Revision: 9}) {
		t.Fatalf("AdvanceDay(4) = %+v, want two pending players", fourth)
	}
	wantStrings(t, "ActivePlayers() after day 4", ledger.ActivePlayers(), nil)
	wantStrings(t, "PendingBackfills() after day 4", ledger.PendingBackfills(), []string{"alice", "bob"})
	if _, err := ledger.AdvanceDay(4); !errors.Is(err, impl.ErrDayOrder) {
		t.Fatalf("AdvanceDay to the current day = %v, want ErrDayOrder", err)
	}
	if _, err := ledger.AdvanceDay(2); !errors.Is(err, impl.ErrDayOrder) {
		t.Fatalf("AdvanceDay backwards = %v, want ErrDayOrder", err)
	}
	wantStrings(t, "DayPlayers(1)", ledger.DayPlayers(1), []string{"alice", "bob"})
	stats := ledger.Stats()
	if stats.Advances != 3 || stats.Rejected != 2 || stats.Active != 0 || stats.Pending != 2 || stats.Players != 3 {
		t.Fatalf("Stats() = %+v, want three advances and two pending players", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Players: 3, Active: 0, Pending: 2, Milestones: 0, Records: 2, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want two pending players over two records", got)
	}
	if got := ledger.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBackfillCardReconnectsStreak(t *testing.T) {
	ledger := newStreak(t)
	enrollPlayer(t, ledger, "alice")
	recordDay(t, ledger, "alice", 1)
	advanceTo(t, ledger, 2)
	advanceTo(t, ledger, 3)
	recordDay(t, ledger, "alice", 3)
	if view, ok := ledger.Streak("alice"); !ok || view.Streak != 1 || view.Best != 1 {
		t.Fatalf("Streak(alice) before the backfill = %+v/%v, want the missed day to break the run", view, ok)
	}
	advanceTo(t, ledger, 4)
	receipt := backfillDay(t, ledger, "alice", 2)
	receipt.Scanned = 0
	if receipt != (impl.BackfillReceipt{Player: "alice", Day: 2, Streak: 3, Best: 3, Cards: 1, Completed: 3, Revision: 7}) {
		t.Fatalf("UseBackfillCard(alice, 2) = %+v, want the run reconnected at revision 7", receipt)
	}
	if view, ok := ledger.Streak("alice"); !ok || view != (impl.StreakView{
		Player: "alice", Streak: 3, Best: 3, LastDay: 3, Retained: 3, Completed: 3, Cards: 1, Claims: 0, Revision: 7,
	}) {
		t.Fatalf("Streak(alice) after the backfill = %+v/%v, want three consecutive days", view, ok)
	}
	if view, ok := ledger.Completion("alice", 2); !ok || view != (impl.DayView{Player: "alice", Day: 2, Done: true}) {
		t.Fatalf("Completion(alice, 2) = %+v/%v, want the backfilled day", view, ok)
	}
	wantStrings(t, "DayPlayers(2)", ledger.DayPlayers(2), []string{"alice"})
	wantStrings(t, "ActivePlayers()", ledger.ActivePlayers(), []string{"alice"})
	wantStrings(t, "PendingBackfills()", ledger.PendingBackfills(), nil)
	if _, err := ledger.UseBackfillCard("alice", 2); !errors.Is(err, impl.ErrDuplicateCompletion) {
		t.Fatalf("repeated backfill = %v, want ErrDuplicateCompletion", err)
	}
	if _, err := ledger.UseBackfillCard("alice", 4); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("backfill of the current day = %v, want ErrDayMismatch", err)
	}
	if _, err := ledger.UseBackfillCard("alice", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("backfill of day zero = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Backfills != 1 || stats.CardsUsed != 1 || stats.Completions != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one backfill and three rejections", stats)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClaimMilestonePaysOnce(t *testing.T) {
	ledger := newStreak(t)
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 3, Reward: 30}); err != nil {
		t.Fatalf("RegisterMilestone(3): %v", err)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 7, Reward: 100}); err != nil {
		t.Fatalf("RegisterMilestone(7): %v", err)
	}
	enrollPlayer(t, ledger, "alice")
	for day := uint64(1); day <= 3; day++ {
		if day > 1 {
			advanceTo(t, ledger, day)
		}
		recordDay(t, ledger, "alice", day)
	}
	first := claimTier(t, ledger, "alice", 3)
	if first != (impl.ClaimReceipt{Player: "alice", Days: 3, Reward: 30, Streak: 3, Claims: 1, Revision: 7}) {
		t.Fatalf("ClaimMilestone(alice, 3) = %+v, want the three-day reward at revision 7", first)
	}
	if view, ok := ledger.MilestoneAt(3); !ok || view != (impl.MilestoneView{Days: 3, Reward: 30, Claims: 1, Paid: 30}) {
		t.Fatalf("MilestoneAt(3) = %+v/%v, want one cumulative claim", view, ok)
	}
	if _, err := ledger.ClaimMilestone("alice", 3); !errors.Is(err, impl.ErrMilestoneClaimed) {
		t.Fatalf("repeated ClaimMilestone = %v, want ErrMilestoneClaimed", err)
	}
	if _, err := ledger.ClaimMilestone("alice", 7); !errors.Is(err, impl.ErrStreakTooShort) {
		t.Fatalf("ClaimMilestone above the current streak = %v, want ErrStreakTooShort", err)
	}
	if _, err := ledger.ClaimMilestone("alice", 5); !errors.Is(err, impl.ErrUnknownMilestone) {
		t.Fatalf("ClaimMilestone for an unknown tier = %v, want ErrUnknownMilestone", err)
	}
	for day := uint64(4); day <= 7; day++ {
		advanceTo(t, ledger, day)
		recordDay(t, ledger, "alice", day)
	}
	second := claimTier(t, ledger, "alice", 7)
	if second != (impl.ClaimReceipt{Player: "alice", Days: 7, Reward: 100, Streak: 7, Claims: 2, Revision: 16}) {
		t.Fatalf("ClaimMilestone(alice, 7) = %+v, want the seven-day reward at revision 16", second)
	}
	if view, ok := ledger.MilestoneAt(7); !ok || view != (impl.MilestoneView{Days: 7, Reward: 100, Claims: 1, Paid: 100}) {
		t.Fatalf("MilestoneAt(7) = %+v/%v, want the cumulative count", view, ok)
	}
	if view, ok := ledger.Streak("alice"); !ok || view.Streak != 7 || view.Best != 7 || view.Claims != 2 {
		t.Fatalf("Streak(alice) = %+v/%v, want seven days and two claims", view, ok)
	}
	advanceTo(t, ledger, 8)
	if view, ok := ledger.Streak("alice"); !ok || view.Streak != 7 {
		t.Fatalf("Streak(alice) after the day advance = %+v/%v, want the run kept while yesterday is complete", view, ok)
	}
	stats := ledger.Stats()
	if stats.Claims != 2 || stats.Rewards != 130 || stats.Completions != 7 || stats.Advances != 7 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two claims, 130 paid and three rejections", stats)
	}
	if got := ledger.Generation(); got != 17 {
		t.Fatalf("Generation() = %d, want 17", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUndoCompletionRecalculatesStreak(t *testing.T) {
	ledger := newStreak(t)
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 3, Reward: 30}); err != nil {
		t.Fatalf("RegisterMilestone(3): %v", err)
	}
	enrollPlayer(t, ledger, "alice")
	for day := uint64(1); day <= 3; day++ {
		if day > 1 {
			advanceTo(t, ledger, day)
		}
		recordDay(t, ledger, "alice", day)
	}
	report := undoDay(t, ledger, "alice", 3)
	if report != (impl.UndoReport{Player: "alice", Day: 3, Streak: 2, Best: 3, Cards: 2, Completed: 2, Revision: 7}) {
		t.Fatalf("UndoCompletion(alice, 3) = %+v, want the run rolled back to two days", report)
	}
	if view, ok := ledger.Streak("alice"); !ok || view != (impl.StreakView{
		Player: "alice", Streak: 2, Best: 3, LastDay: 2, Retained: 2, Completed: 2, Cards: 2, Claims: 0, Revision: 7,
	}) {
		t.Fatalf("Streak(alice) after the undo = %+v/%v, want two days with the best kept", view, ok)
	}
	if view, ok := ledger.Completion("alice", 3); ok || view.Done {
		t.Fatalf("Completion(alice, 3) = %+v/%v, want the day removed", view, ok)
	}
	wantStrings(t, "DayPlayers(3)", ledger.DayPlayers(3), nil)
	if _, err := ledger.UndoCompletion("alice", 3); !errors.Is(err, impl.ErrNoCompletion) {
		t.Fatalf("repeated undo = %v, want ErrNoCompletion", err)
	}
	if _, err := ledger.UndoCompletion("alice", 2); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("undo of an older day = %v, want ErrDayMismatch", err)
	}
	if _, err := ledger.ClaimMilestone("alice", 3); !errors.Is(err, impl.ErrStreakTooShort) {
		t.Fatalf("ClaimMilestone after the undo = %v, want ErrStreakTooShort", err)
	}
	recordDay(t, ledger, "alice", 3)
	receipt := claimTier(t, ledger, "alice", 3)
	if receipt.Reward != 30 || receipt.Claims != 1 || receipt.Revision != 9 {
		t.Fatalf("ClaimMilestone(alice, 3) after re-recording = %+v, want the reward at revision 9", receipt)
	}
	stats := ledger.Stats()
	if stats.Undos != 1 || stats.Claims != 1 || stats.Rejected != 3 || stats.Completions != 4 {
		t.Fatalf("Stats() = %+v, want one undo, one claim and three rejections", stats)
	}
	if got := ledger.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedCompletions(t *testing.T) {
	ledger := newStreak(t)
	enrollPlayer(t, ledger, "alice")
	if _, err := ledger.RecordCompletion("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordCompletion with an empty player = %v, want ErrArgument", err)
	}
	if _, err := ledger.RecordCompletion("ghost", 1); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("RecordCompletion for an unknown player = %v, want ErrUnknownPlayer", err)
	}
	if _, err := ledger.RecordCompletion("alice", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RecordCompletion on day zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.RecordCompletion("alice", 2); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("RecordCompletion on a future day = %v, want ErrDayMismatch", err)
	}
	recordDay(t, ledger, "alice", 1)
	if _, err := ledger.RecordCompletion("alice", 1); !errors.Is(err, impl.ErrDuplicateCompletion) {
		t.Fatalf("repeated RecordCompletion = %v, want ErrDuplicateCompletion", err)
	}
	advanceTo(t, ledger, 2)
	if _, err := ledger.RecordCompletion("alice", 1); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("RecordCompletion after the day moved = %v, want ErrDayMismatch", err)
	}
	if view, ok := ledger.Streak("alice"); !ok || view.Streak != 1 || view.Best != 1 || view.LastDay != 1 || view.Cards != 2 || view.Completed != 1 {
		t.Fatalf("Streak(alice) = %+v/%v, want the accepted day unchanged", view, ok)
	}
	stats := ledger.Stats()
	if stats.Enrolled != 1 || stats.Completions != 1 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want one completion and six rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision at 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBackfills(t *testing.T) {
	ledger := newStreak(t)
	enrollPlayer(t, ledger, "alice")
	recordDay(t, ledger, "alice", 1)
	advanceTo(t, ledger, 2)
	recordDay(t, ledger, "alice", 2)
	advanceTo(t, ledger, 3)
	if _, err := ledger.UseBackfillCard("alice", 3); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("backfill of the current day = %v, want ErrDayMismatch", err)
	}
	if _, err := ledger.UseBackfillCard("alice", 4); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("backfill of a future day = %v, want ErrDayMismatch", err)
	}
	if _, err := ledger.UseBackfillCard("alice", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("backfill of day zero = %v, want ErrArgument", err)
	}
	if _, err := ledger.UseBackfillCard("alice", 1); !errors.Is(err, impl.ErrDuplicateCompletion) {
		t.Fatalf("backfill of a completed day = %v, want ErrDuplicateCompletion", err)
	}
	advanceTo(t, ledger, 10)
	if _, err := ledger.UseBackfillCard("alice", 5); !errors.Is(err, impl.ErrBackfillWindow) {
		t.Fatalf("backfill outside the window = %v, want ErrBackfillWindow", err)
	}
	receipt := backfillDay(t, ledger, "alice", 6)
	receipt.Scanned = 0
	if receipt != (impl.BackfillReceipt{Player: "alice", Day: 6, Streak: 0, Best: 2, Cards: 1, Completed: 3, Revision: 7}) {
		t.Fatalf("UseBackfillCard(alice, 6) = %+v, want an isolated old day at revision 7", receipt)
	}
	report, err := ledger.ArchiveBefore(7)
	if err != nil {
		t.Fatalf("ArchiveBefore(7): %v", err)
	}
	checkScanned(t, report.Scanned, testStreakConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.ArchiveReport{Day: 7, Revision: 8, Before: 3, After: 0, Dropped: 3}) {
		t.Fatalf("ArchiveBefore(7) = %+v, want three old records dropped at revision 8", report)
	}
	wantStrings(t, "PendingBackfills() after the archive", ledger.PendingBackfills(), []string{"alice"})
	if _, err := ledger.UseBackfillCard("alice", 6); !errors.Is(err, impl.ErrDayArchived) {
		t.Fatalf("backfill of an archived day = %v, want ErrDayArchived", err)
	}
	last := backfillDay(t, ledger, "alice", 9)
	last.Scanned = 0
	if last != (impl.BackfillReceipt{Player: "alice", Day: 9, Streak: 1, Best: 2, Cards: 0, Completed: 4, Revision: 9}) {
		t.Fatalf("UseBackfillCard(alice, 9) = %+v, want the last card spent at revision 9", last)
	}
	if _, err := ledger.UseBackfillCard("alice", 8); !errors.Is(err, impl.ErrNoBackfillCards) {
		t.Fatalf("backfill without cards = %v, want ErrNoBackfillCards", err)
	}
	wantStrings(t, "ActivePlayers()", ledger.ActivePlayers(), []string{"alice"})
	wantStrings(t, "PendingBackfills()", ledger.PendingBackfills(), nil)
	stats := ledger.Stats()
	if stats.Rejected != 7 || stats.Backfills != 2 || stats.CardsUsed != 2 || stats.Archives != 1 || stats.Completions != 2 {
		t.Fatalf("Stats() = %+v, want two backfills, two cards and seven rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Players: 1, Active: 1, Pending: 0, Milestones: 0, Records: 1, Revision: 9}) {
		t.Fatalf("Summary() = %+v, want one retained record", got)
	}
	if got := ledger.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedClaimsAndUndo(t *testing.T) {
	ledger := newStreak(t)
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 3, Reward: 30}); err != nil {
		t.Fatalf("RegisterMilestone(3): %v", err)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 7, Reward: 100}); err != nil {
		t.Fatalf("RegisterMilestone(7): %v", err)
	}
	enrollPlayer(t, ledger, "alice")
	if _, err := ledger.ClaimMilestone("alice", 3); !errors.Is(err, impl.ErrStreakTooShort) {
		t.Fatalf("ClaimMilestone before any completion = %v, want ErrStreakTooShort", err)
	}
	if _, err := ledger.ClaimMilestone("alice", 5); !errors.Is(err, impl.ErrUnknownMilestone) {
		t.Fatalf("ClaimMilestone for an unknown tier = %v, want ErrUnknownMilestone", err)
	}
	if _, err := ledger.ClaimMilestone("ghost", 3); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("ClaimMilestone for an unknown player = %v, want ErrUnknownPlayer", err)
	}
	if _, err := ledger.ClaimMilestone("", 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ClaimMilestone with an empty player = %v, want ErrArgument", err)
	}
	recordDay(t, ledger, "alice", 1)
	if _, err := ledger.ClaimMilestone("alice", 3); !errors.Is(err, impl.ErrStreakTooShort) {
		t.Fatalf("ClaimMilestone below the tier = %v, want ErrStreakTooShort", err)
	}
	advanceTo(t, ledger, 2)
	recordDay(t, ledger, "alice", 2)
	advanceTo(t, ledger, 3)
	recordDay(t, ledger, "alice", 3)
	claimTier(t, ledger, "alice", 3)
	if _, err := ledger.ClaimMilestone("alice", 3); !errors.Is(err, impl.ErrMilestoneClaimed) {
		t.Fatalf("repeated ClaimMilestone = %v, want ErrMilestoneClaimed", err)
	}
	if _, err := ledger.UndoCompletion("alice", 2); !errors.Is(err, impl.ErrDayMismatch) {
		t.Fatalf("undo of an older day = %v, want ErrDayMismatch", err)
	}
	if _, err := ledger.UndoCompletion("ghost", 3); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("undo for an unknown player = %v, want ErrUnknownPlayer", err)
	}
	report := undoDay(t, ledger, "alice", 3)
	if report != (impl.UndoReport{Player: "alice", Day: 3, Streak: 2, Best: 3, Cards: 2, Completed: 2, Revision: 8}) {
		t.Fatalf("UndoCompletion(alice, 3) = %+v, want the run rolled back", report)
	}
	if _, err := ledger.UndoCompletion("alice", 3); !errors.Is(err, impl.ErrNoCompletion) {
		t.Fatalf("repeated undo = %v, want ErrNoCompletion", err)
	}
	stats := ledger.Stats()
	if stats.Claims != 1 || stats.Undos != 1 || stats.Rejected != 9 || stats.Rewards != 30 {
		t.Fatalf("Stats() = %+v, want one claim, one undo and nine rejections", stats)
	}
	if view, ok := ledger.MilestoneAt(3); !ok || view.Claims != 1 || view.Paid != 30 {
		t.Fatalf("MilestoneAt(3) = %+v/%v, want the claim to survive the undo", view, ok)
	}
	if got := ledger.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlayerAndMilestoneQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxPlayers:       3,
		MaxBackfillCards: 2,
		MaxHistoryDays:   4,
		MaxMilestones:    2,
		MaxScan:          32,
	}
	ledger := impl.NewDailyQuestStreak(cfg)
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 3, Reward: 30}); err != nil {
		t.Fatalf("RegisterMilestone(3): %v", err)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 7, Reward: 100}); err != nil {
		t.Fatalf("RegisterMilestone(7): %v", err)
	}
	if err := ledger.RegisterMilestone(impl.MilestoneSpec{Days: 14, Reward: 250}); !errors.Is(err, impl.ErrMilestoneLimit) {
		t.Fatalf("RegisterMilestone past the tier capacity = %v, want ErrMilestoneLimit", err)
	}
	enrollPlayer(t, ledger, "p0")
	enrollPlayer(t, ledger, "p1")
	enrollPlayer(t, ledger, "p2")
	if _, err := ledger.EnrollPlayer("p3"); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("EnrollPlayer past the player capacity = %v, want ErrPlayerLimit", err)
	}
	tightPlayers := cfg
	tightPlayers.MaxPlayers = 2
	if err := ledger.Configure(tightPlayers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the enrolled player count = %v, want ErrConfig", err)
	}
	tightTiers := cfg
	tightTiers.MaxPlayers = 3
	tightTiers.MaxMilestones = 1
	if err := ledger.Configure(tightTiers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered tier count = %v, want ErrConfig", err)
	}
	zeroWindow := cfg
	zeroWindow.MaxPlayers = 3
	zeroWindow.MaxMilestones = 2
	zeroWindow.MaxHistoryDays = 0
	if err := ledger.Configure(zeroWindow); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero history window = %v, want ErrConfig", err)
	}
	wide := cfg
	wide.MaxPlayers = 4
	wide.MaxMilestones = 4
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	view := enrollPlayer(t, ledger, "p3")
	if view.Cards != 2 || view.Revision != 4 {
		t.Fatalf("EnrollPlayer(p3) = %+v, want two cards at revision 4", view)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	stats := ledger.Stats()
	if stats.Enrolled != 4 || stats.Rejected != 5 || stats.Players != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four enrollments and five rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Players: 4, Active: 0, Pending: 0, Milestones: 2, Records: 0, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want four players over two tiers", got)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBackfillCardBudgetAndScanBudget(t *testing.T) {
	ledger := newStreak(t)
	for _, player := range []string{"p0", "p1", "p2", "p3"} {
		enrollPlayer(t, ledger, player)
	}
	for _, player := range []string{"p0", "p1", "p2", "p3"} {
		recordDay(t, ledger, player, 1)
	}
	advanceTo(t, ledger, 2)
	recordDay(t, ledger, "p0", 2)
	recordDay(t, ledger, "p1", 2)
	advanceTo(t, ledger, 3)
	backfillDay(t, ledger, "p2", 2)
	backfillDay(t, ledger, "p3", 2)
	advanceTo(t, ledger, 4)
	for _, player := range []string{"p0", "p1", "p2", "p3"} {
		backfillDay(t, ledger, player, 3)
	}
	advanceTo(t, ledger, 5)
	backfillDay(t, ledger, "p0", 4)
	backfillDay(t, ledger, "p1", 4)
	if _, err := ledger.UseBackfillCard("p2", 4); !errors.Is(err, impl.ErrNoBackfillCards) {
		t.Fatalf("backfill past the card budget = %v, want ErrNoBackfillCards", err)
	}
	if _, err := ledger.UseBackfillCard("p3", 4); !errors.Is(err, impl.ErrNoBackfillCards) {
		t.Fatalf("backfill past the card budget = %v, want ErrNoBackfillCards", err)
	}
	if view, ok := ledger.Player("p2"); !ok || view.Cards != 0 {
		t.Fatalf("Player(p2) = %+v/%v, want the card budget spent", view, ok)
	}
	stats := ledger.Stats()
	if stats.Backfills != 8 || stats.CardsUsed != 8 || stats.Completions != 6 || stats.Rejected != 2 || stats.Advances != 4 {
		t.Fatalf("Stats() = %+v, want eight backfills and two rejections", stats)
	}
	report, err := ledger.ArchiveBefore(2)
	if err != nil {
		t.Fatalf("ArchiveBefore(2): %v", err)
	}
	checkScanned(t, report.Scanned, testStreakConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.ArchiveReport{Day: 2, Revision: 23, Before: 14, After: 10, Dropped: 4}) {
		t.Fatalf("ArchiveBefore(2) = %+v, want four first-day records dropped at revision 23", report)
	}
	again, err := ledger.ArchiveBefore(2)
	if err != nil {
		t.Fatalf("repeated ArchiveBefore(2): %v", err)
	}
	again.Scanned = 0
	if again != (impl.ArchiveReport{Day: 2, Revision: 23, Before: 10, After: 10, Dropped: 0}) {
		t.Fatalf("repeated ArchiveBefore(2) = %+v, want no change at revision 23", again)
	}
	if got := ledger.Summary(); got != (impl.Summary{Players: 4, Active: 2, Pending: 2, Milestones: 0, Records: 10, Revision: 23}) {
		t.Fatalf("Summary() = %+v, want ten records after the archive", got)
	}
	if got := ledger.Generation(); got != 23 {
		t.Fatalf("Generation() = %d, want 23", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newStreak(t)
	if err := source.RegisterMilestone(impl.MilestoneSpec{Days: 3, Reward: 30}); err != nil {
		t.Fatalf("RegisterMilestone(3): %v", err)
	}
	if err := source.RegisterMilestone(impl.MilestoneSpec{Days: 7, Reward: 100}); err != nil {
		t.Fatalf("RegisterMilestone(7): %v", err)
	}
	enrollPlayer(t, source, "alice")
	enrollPlayer(t, source, "bob")
	recordDay(t, source, "alice", 1)
	recordDay(t, source, "bob", 1)
	advanceTo(t, source, 2)
	recordDay(t, source, "alice", 2)
	advanceTo(t, source, 3)
	recordDay(t, source, "alice", 3)
	backfillDay(t, source, "bob", 2)
	claimTier(t, source, "alice", 3)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDailyQuestStreak(impl.Config{
		MaxPlayers:       10,
		MaxBackfillCards: 5,
		MaxHistoryDays:   6,
		MaxMilestones:    4,
		MaxScan:          50,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testStreakConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testStreakConfig())
	}
	if got := fresh.CurrentDay(); got != 3 {
		t.Fatalf("CurrentDay() after restore = %d, want 3", got)
	}
	if got := fresh.Generation(); got != 10 {
		t.Fatalf("Generation() after restore = %d, want 10", got)
	}
	if view, ok := fresh.Streak("alice"); !ok || view != (impl.StreakView{
		Player: "alice", Streak: 3, Best: 3, LastDay: 3, Retained: 3, Completed: 3, Cards: 2, Claims: 1, Revision: 8,
	}) {
		t.Fatalf("Streak(alice) after restore = %+v/%v, want the three-day claim", view, ok)
	}
	if view, ok := fresh.Streak("bob"); !ok || view != (impl.StreakView{
		Player: "bob", Streak: 2, Best: 2, LastDay: 2, Retained: 2, Completed: 2, Cards: 1, Claims: 0, Revision: 9,
	}) {
		t.Fatalf("Streak(bob) after restore = %+v/%v, want the backfilled run", view, ok)
	}
	if view, ok := fresh.Player("bob"); !ok || view.Cards != 1 {
		t.Fatalf("Player(bob) after restore = %+v/%v, want one card left", view, ok)
	}
	if view, ok := fresh.MilestoneAt(3); !ok || view != (impl.MilestoneView{Days: 3, Reward: 30, Claims: 1, Paid: 30}) {
		t.Fatalf("MilestoneAt(3) after restore = %+v/%v, want the cumulative claim", view, ok)
	}
	wantStrings(t, "DayPlayers(1) after restore", fresh.DayPlayers(1), []string{"alice", "bob"})
	wantStrings(t, "DayPlayers(2) after restore", fresh.DayPlayers(2), []string{"alice", "bob"})
	wantStrings(t, "DayPlayers(3) after restore", fresh.DayPlayers(3), []string{"alice"})
	wantStrings(t, "ActivePlayers() after restore", fresh.ActivePlayers(), []string{"alice", "bob"})
	wantStrings(t, "PendingBackfills() after restore", fresh.PendingBackfills(), nil)
	stats := fresh.Stats()
	if stats.Enrolled != 2 || stats.Completions != 4 || stats.Backfills != 1 || stats.Claims != 1 ||
		stats.CardsUsed != 1 || stats.Rewards != 30 || stats.Advances != 2 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	advanceTo(t, fresh, 4)
	recordDay(t, fresh, "alice", 4)
	recordDay(t, fresh, "bob", 4)
	if view, ok := fresh.Streak("alice"); !ok || view.Streak != 4 {
		t.Fatalf("Streak(alice) after restore and one more day = %+v/%v, want four days", view, ok)
	}
	if view, ok := fresh.Streak("bob"); !ok || view.Streak != 1 {
		t.Fatalf("Streak(bob) after restore and one more day = %+v/%v, want a fresh run", view, ok)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-streak-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Streak("alice"); !ok || view.Streak != 4 || view.LastDay != 4 {
			t.Fatalf("Streak(alice) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := fresh.Streak("bob"); !ok || view.Streak != 1 || view.LastDay != 4 {
			t.Fatalf("Streak(bob) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 13 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 13", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelBackfillsOnDistinctKeys(t *testing.T) {
	ledger := newStreak(t)
	players := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	for _, player := range players {
		enrollPlayer(t, ledger, player)
	}
	advanceTo(t, ledger, 2)
	advanceTo(t, ledger, 3)
	type job struct {
		player string
		day    uint64
	}
	jobs := []job{
		{"p0", 1},
		{"p1", 1},
		{"p2", 1},
		{"p3", 2},
		{"p4", 2},
		{"p5", 2},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, item := range jobs {
		wg.Add(1)
		go func(player string, day uint64) {
			defer wg.Done()
			if _, err := ledger.UseBackfillCard(player, day); err != nil {
				failures <- err
			}
		}(item.player, item.day)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("UseBackfillCard: %v", err)
	}
	for _, player := range players {
		if view, ok := ledger.Streak(player); !ok || view.Completed != 1 || view.Cards != 1 || view.Retained != 1 {
			t.Fatalf("Streak(%s) = %+v/%v, want one backfilled day and one card left", player, view, ok)
		}
	}
	wantStrings(t, "DayPlayers(1)", ledger.DayPlayers(1), []string{"p0", "p1", "p2"})
	wantStrings(t, "DayPlayers(2)", ledger.DayPlayers(2), []string{"p3", "p4", "p5"})
	wantStrings(t, "ActivePlayers()", ledger.ActivePlayers(), []string{"p3", "p4", "p5"})
	wantStrings(t, "PendingBackfills()", ledger.PendingBackfills(), []string{"p0", "p1", "p2"})
	stats := ledger.Stats()
	if stats.Backfills != 6 || stats.CardsUsed != 6 || stats.Rejected != 0 || stats.Active != 3 || stats.Pending != 3 {
		t.Fatalf("Stats() = %+v, want six parallel backfills over distinct keys", stats)
	}
	if got := ledger.Generation(); got != 14 {
		t.Fatalf("Generation() = %d, want 14", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
