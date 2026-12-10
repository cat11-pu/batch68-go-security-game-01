package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-score-streak-ledger"
)

func streakTestConfig() impl.Config {
	return impl.Config{
		SeasonLength: 10,
		MaxPlayers:   64,
		MaxSeasons:   4,
		WinPoints:    10,
		StreakStep:   5,
		CompactBatch: 4,
	}
}

func mustRegisterPlayer(t *testing.T, ledger *impl.ScoreStreakLedger, playerID string) impl.PlayerStamp {
	t.Helper()
	stamp, err := ledger.Register(playerID)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", playerID, err)
	}
	return stamp
}

func mustUpdatePlayer(t *testing.T, ledger *impl.ScoreStreakLedger, playerID string, outcome impl.Outcome) impl.UpdateResult {
	t.Helper()
	result, err := ledger.Update(playerID, outcome)
	if err != nil {
		t.Fatalf("Update(%q, %q) failed: %v", playerID, outcome, err)
	}
	return result
}

func TestStreakConfigDefaultsAndFirstSeason(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(impl.Config{})
	want := impl.Config{
		SeasonLength: impl.DefaultSeasonLength,
		MaxPlayers:   impl.DefaultMaxPlayers,
		MaxSeasons:   impl.DefaultMaxSeasons,
		WinPoints:    impl.DefaultWinPoints,
		StreakStep:   impl.DefaultStreakStep,
		CompactBatch: impl.DefaultStreakCompact,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Season(); got != 1 {
		t.Fatalf("Season() = %d, want 1 for a fresh ledger", got)
	}
	if got := ledger.SeasonUpdates(); got != 0 {
		t.Fatalf("SeasonUpdates() = %d, want 0", got)
	}
	if got := ledger.Sequence(); got != 0 {
		t.Fatalf("Sequence() = %d, want 0", got)
	}
	if err := ledger.Configure(streakTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestStreakConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	bad := streakTestConfig()
	bad.SeasonLength = 1
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(short season) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = streakTestConfig()
	bad.MaxPlayers = 0
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero players) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestStreakRegisterAssignsSequenceAndSeason(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	stamp := mustRegisterPlayer(t, ledger, "player-1")
	if stamp.PlayerID != "player-1" || stamp.Season != 1 || stamp.Sequence != 1 || stamp.Streak != 0 || stamp.Best != 0 || stamp.Score != 0 || stamp.Wins != 0 || stamp.Updates != 0 {
		t.Fatalf("stamp = %+v, want a fresh player in season 1 with sequence 1", stamp)
	}
	if _, err := ledger.Register("player-1"); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("Register(duplicate) = %v, want %v", err, impl.ErrPlayerExists)
	}
	if _, err := ledger.Register(""); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("Register(empty) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := ledger.Register("BAD ID"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("Register(bad id) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	got, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() failed: %v", err)
	}
	if got != stamp {
		t.Fatalf("Player() = %+v, want %+v", got, stamp)
	}
	stats := ledger.Stats()
	if stats.Registrations != 1 || stats.Duplicates != 1 || stats.Invalid != 2 || stats.Players != 1 || stats.Season != 1 {
		t.Fatalf("stats = %+v, want one registration, one duplicate and two invalid attempts", stats)
	}
}

func TestStreakWinBuildsStreakAndScore(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	mustRegisterPlayer(t, ledger, "player-1")

	first := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if first.PlayerID != "player-1" || first.Season != 1 || first.Streak != 1 || first.Best != 1 || first.Score != 10 || first.Wins != 1 || first.Updates != 1 {
		t.Fatalf("first win = %+v, want streak 1 and score 10", first)
	}
	second := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if second.Streak != 2 || second.Best != 2 || second.Score != 25 || second.Wins != 2 || second.Updates != 2 {
		t.Fatalf("second win = %+v, want streak 2 and score 25", second)
	}
	third := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if third.Streak != 3 || third.Best != 3 || third.Score != 45 || third.Wins != 3 || third.Updates != 3 {
		t.Fatalf("third win = %+v, want streak 3 and score 45", third)
	}
	got, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() failed: %v", err)
	}
	if got.Streak != 3 || got.Best != 3 || got.Score != 45 || got.Wins != 3 || got.Updates != 3 {
		t.Fatalf("Player() = %+v, want three wins and score 45", got)
	}
	stats := ledger.Stats()
	if stats.Updates != 3 || stats.Wins != 3 || stats.Sequence != 3 || stats.BestStreak != 3 {
		t.Fatalf("stats = %+v, want three wins and best streak 3", stats)
	}
}

func TestStreakLossResetsStreakKeepsScore(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	mustRegisterPlayer(t, ledger, "player-1")
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)

	loss := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeLoss)
	if loss.Streak != 0 || loss.Best != 2 || loss.Score != 25 || loss.Wins != 2 || loss.Losses != 1 || loss.Updates != 3 {
		t.Fatalf("loss = %+v, want the streak reset and the score kept", loss)
	}
	win := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if win.Streak != 1 || win.Best != 2 || win.Score != 35 || win.Wins != 3 || win.Losses != 1 || win.Updates != 4 {
		t.Fatalf("win after loss = %+v, want streak 1, best 2 and score 35", win)
	}
	got, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() failed: %v", err)
	}
	if got.Streak != 1 || got.Best != 2 || got.Score != 35 || got.Wins != 3 || got.Losses != 1 {
		t.Fatalf("Player() = %+v, want the post-loss recovery", got)
	}
}

func TestStreakDrawKeepsStreakAndScore(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	mustRegisterPlayer(t, ledger, "player-1")
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)

	draw := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeDraw)
	if draw.Streak != 1 || draw.Best != 1 || draw.Score != 10 || draw.Wins != 1 || draw.Draws != 1 || draw.Updates != 2 {
		t.Fatalf("draw = %+v, want the streak and score unchanged", draw)
	}
	win := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if win.Streak != 2 || win.Best != 2 || win.Score != 25 || win.Wins != 2 || win.Draws != 1 || win.Updates != 3 {
		t.Fatalf("win after draw = %+v, want streak 2 and score 25", win)
	}
}

func TestStreakUpdateBatchAppliesInOrder(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	mustRegisterPlayer(t, ledger, "player-1")

	batch, err := ledger.UpdateBatch("player-1", []impl.Outcome{
		impl.OutcomeWin,
		impl.OutcomeWin,
		impl.OutcomeLoss,
		impl.OutcomeWin,
	})
	if err != nil {
		t.Fatalf("UpdateBatch() failed: %v", err)
	}
	if batch.Applied != 4 || batch.Sealed != 0 || batch.Season != 1 {
		t.Fatalf("UpdateBatch() = %+v, want four results in season 1", batch)
	}
	got, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() failed: %v", err)
	}
	if got.Streak != 1 || got.Best != 2 || got.Score != 35 || got.Wins != 3 || got.Losses != 1 || got.Updates != 4 {
		t.Fatalf("Player() = %+v, want score 35 after the ordered batch", got)
	}
	if _, err := ledger.UpdateBatch("player-1", []impl.Outcome{impl.OutcomeWin, impl.Outcome("flee")}); !errors.Is(err, impl.ErrInvalidOutcome) {
		t.Fatalf("UpdateBatch(invalid) = %v, want %v", err, impl.ErrInvalidOutcome)
	}
	unchanged, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() after rejected batch failed: %v", err)
	}
	if unchanged != got {
		t.Fatalf("Player() = %+v, want the rejected batch to leave %+v", unchanged, got)
	}
	stats := ledger.Stats()
	if stats.Updates != 4 || stats.Wins != 3 || stats.Losses != 1 || stats.Sequence != 4 {
		t.Fatalf("stats = %+v, want only the accepted batch counted", stats)
	}
}

func TestStreakUpdateRejectsUnknownPlayerAndOutcome(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	mustRegisterPlayer(t, ledger, "player-1")

	if _, err := ledger.Update("player-9", impl.OutcomeWin); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("Update(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := ledger.Update("player-1", impl.Outcome("flee")); !errors.Is(err, impl.ErrInvalidOutcome) {
		t.Fatalf("Update(bad outcome) = %v, want %v", err, impl.ErrInvalidOutcome)
	}
	got, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() failed: %v", err)
	}
	if got.Streak != 0 || got.Score != 0 || got.Updates != 0 {
		t.Fatalf("Player() = %+v, want rejected updates to leave no trace", got)
	}
	stats := ledger.Stats()
	if stats.Updates != 0 || stats.Wins != 0 || stats.Sequence != 0 || stats.Players != 1 {
		t.Fatalf("stats = %+v, want no accepted update", stats)
	}
}

func TestStreakSeasonRolloverSealsAndResets(t *testing.T) {
	cfg := streakTestConfig()
	cfg.SeasonLength = 3
	ledger := impl.NewScoreStreakLedger(cfg)
	mustRegisterPlayer(t, ledger, "player-1")
	mustRegisterPlayer(t, ledger, "player-2")

	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	third := mustUpdatePlayer(t, ledger, "player-2", impl.OutcomeWin)
	if third.Season != 1 || third.Streak != 1 || third.Score != 10 || third.SealedSeason != 1 || third.OpenedSeason != 2 {
		t.Fatalf("third update = %+v, want the first season sealed and the second opened", third)
	}
	if got := ledger.Season(); got != 2 {
		t.Fatalf("Season() = %d, want 2", got)
	}
	if got := ledger.SeasonUpdates(); got != 0 {
		t.Fatalf("SeasonUpdates() = %d, want a fresh season", got)
	}
	if got := ledger.Sequence(); got != 3 {
		t.Fatalf("Sequence() = %d, want 3", got)
	}

	first, err := ledger.SeasonReport(1)
	if err != nil {
		t.Fatalf("SeasonReport(1) failed: %v", err)
	}
	if first.Season != 1 || first.FirstUpdate != 1 || first.LastUpdate != 3 || first.Updates != 3 || first.Wins != 3 || first.Players != 2 || first.BestStreak != 2 || !first.Sealed || first.Retired || first.Current {
		t.Fatalf("season 1 = %+v, want a sealed season with two players", first)
	}
	second, err := ledger.SeasonReport(2)
	if err != nil {
		t.Fatalf("SeasonReport(2) failed: %v", err)
	}
	if second.Season != 2 || !second.Current || second.Sealed || second.Updates != 0 {
		t.Fatalf("season 2 = %+v, want the empty current season", second)
	}
	record, err := ledger.PlayerSeason("player-1", 1)
	if err != nil {
		t.Fatalf("PlayerSeason(player-1, 1) failed: %v", err)
	}
	if record.Season != 1 || record.Streak != 2 || record.Best != 2 || record.Score != 25 || record.Wins != 2 || record.Updates != 2 {
		t.Fatalf("player-1 season 1 = %+v, want two consecutive wins", record)
	}
	other, err := ledger.PlayerSeason("player-2", 1)
	if err != nil {
		t.Fatalf("PlayerSeason(player-2, 1) failed: %v", err)
	}
	if other.Streak != 1 || other.Best != 1 || other.Score != 10 || other.Wins != 1 {
		t.Fatalf("player-2 season 1 = %+v, want one win", other)
	}

	live, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() after rollover failed: %v", err)
	}
	if live.Season != 2 || live.Streak != 0 || live.Best != 0 || live.Score != 0 || live.Wins != 0 || live.Updates != 0 {
		t.Fatalf("Player() = %+v, want the live counters reset for season 2", live)
	}
	fourth := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if fourth.Season != 2 || fourth.Streak != 1 || fourth.Score != 10 || fourth.SealedSeason != 0 || fourth.OpenedSeason != 0 {
		t.Fatalf("fourth update = %+v, want it applied to season 2", fourth)
	}
	stats := ledger.Stats()
	if stats.SeasonRolls != 1 || stats.Updates != 4 || stats.Wins != 4 || stats.Season != 2 {
		t.Fatalf("stats = %+v, want one rollover and four updates", stats)
	}
}

func TestStreakRotateSeasonRejectsEmpty(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	if _, err := ledger.RotateSeason(); !errors.Is(err, impl.ErrSeasonEmpty) {
		t.Fatalf("RotateSeason(empty) = %v, want %v", err, impl.ErrSeasonEmpty)
	}
	mustRegisterPlayer(t, ledger, "player-1")
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)

	sealed, err := ledger.RotateSeason()
	if err != nil {
		t.Fatalf("RotateSeason() failed: %v", err)
	}
	if sealed.Season != 1 || sealed.Updates != 1 || !sealed.Sealed || sealed.Current {
		t.Fatalf("RotateSeason() = %+v, want season 1 sealed", sealed)
	}
	if got := ledger.Season(); got != 2 {
		t.Fatalf("Season() = %d, want 2 after rotation", got)
	}
	if got := ledger.SeasonUpdates(); got != 0 {
		t.Fatalf("SeasonUpdates() = %d, want the new season empty", got)
	}
	record, err := ledger.PlayerSeason("player-1", 1)
	if err != nil || record.Streak != 1 || record.Score != 10 {
		t.Fatalf("PlayerSeason(player-1, 1) = %+v/%v, want the sealed win", record, err)
	}
	if _, err := ledger.RotateSeason(); !errors.Is(err, impl.ErrSeasonEmpty) {
		t.Fatalf("RotateSeason(empty again) = %v, want %v", err, impl.ErrSeasonEmpty)
	}
	stats := ledger.Stats()
	if stats.SeasonRolls != 1 || stats.Updates != 1 {
		t.Fatalf("stats = %+v, want one rotation", stats)
	}
}

func TestStreakRetirePlayerRemovesLiveRecord(t *testing.T) {
	ledger := impl.NewScoreStreakLedger(streakTestConfig())
	mustRegisterPlayer(t, ledger, "player-1")
	mustRegisterPlayer(t, ledger, "player-2")
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)

	stamp, err := ledger.RetirePlayer("player-1")
	if err != nil {
		t.Fatalf("RetirePlayer() failed: %v", err)
	}
	if stamp.PlayerID != "player-1" || stamp.Sequence != 1 || stamp.Streak != 1 || stamp.Score != 10 || stamp.Wins != 1 {
		t.Fatalf("RetirePlayer() = %+v, want the retired live record", stamp)
	}
	if _, err := ledger.Player("player-1"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("Player(retired) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := ledger.Update("player-1", impl.OutcomeWin); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("Update(retired) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if count := ledger.PlayerCount(); count != 1 {
		t.Fatalf("PlayerCount() = %d, want one live player", count)
	}

	again := mustRegisterPlayer(t, ledger, "player-1")
	if again.Sequence != 3 || again.Season != 1 || again.Streak != 0 || again.Score != 0 {
		t.Fatalf("re-registration = %+v, want sequence 3 with fresh counters", again)
	}
	win := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if win.Season != 1 || win.Streak != 1 || win.Score != 10 || win.Wins != 1 {
		t.Fatalf("update after re-registration = %+v, want a fresh win", win)
	}
	stats := ledger.Stats()
	if stats.RetiredPlayers != 1 || stats.Registrations != 3 || stats.Updates != 2 || stats.Players != 2 {
		t.Fatalf("stats = %+v, want the retired player replaced by a fresh registration", stats)
	}
}

func TestStreakPlayerCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := streakTestConfig()
	cfg.MaxPlayers = 2
	ledger := impl.NewScoreStreakLedger(cfg)
	mustRegisterPlayer(t, ledger, "player-1")
	mustRegisterPlayer(t, ledger, "player-2")

	if _, err := ledger.Register("player-3"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Register(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	if _, err := ledger.RetirePlayer("player-1"); err != nil {
		t.Fatalf("RetirePlayer() failed: %v", err)
	}
	third := mustRegisterPlayer(t, ledger, "player-3")
	if third.Sequence != 3 {
		t.Fatalf("third registration = %+v, want sequence 3", third)
	}
	if count := ledger.PlayerCount(); count != 2 {
		t.Fatalf("PlayerCount() = %d, want two live players", count)
	}
	if got := ledger.Capacity(); got != 2 {
		t.Fatalf("Capacity() = %d, want 2", got)
	}
}

func TestStreakSeasonRetentionDropsOldest(t *testing.T) {
	cfg := streakTestConfig()
	cfg.SeasonLength = 2
	cfg.MaxSeasons = 2
	cfg.CompactBatch = 2
	ledger := impl.NewScoreStreakLedger(cfg)
	mustRegisterPlayer(t, ledger, "player-1")
	for i := 0; i < 6; i++ {
		mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	}
	if got := ledger.Season(); got != 4 {
		t.Fatalf("Season() = %d, want 4 after six updates", got)
	}
	if got := ledger.SeasonUpdates(); got != 0 {
		t.Fatalf("SeasonUpdates() = %d, want a fresh season", got)
	}
	if got := ledger.Sequence(); got != 6 {
		t.Fatalf("Sequence() = %d, want 6", got)
	}

	oldest, err := ledger.SeasonReport(1)
	if err != nil {
		t.Fatalf("SeasonReport(1) failed: %v", err)
	}
	if !oldest.Sealed || !oldest.Retired || oldest.Current {
		t.Fatalf("season 1 = %+v, want a retired sealed season", oldest)
	}
	if _, err := ledger.PlayerSeason("player-1", 1); !errors.Is(err, impl.ErrSeasonRetired) {
		t.Fatalf("PlayerSeason(player-1, 1) = %v, want %v", err, impl.ErrSeasonRetired)
	}
	recent, err := ledger.RecentSeasons(10)
	if err != nil {
		t.Fatalf("RecentSeasons() failed: %v", err)
	}
	if len(recent) != 3 || recent[0].Season != 4 || !recent[0].Current || recent[1].Season != 3 || !recent[1].Sealed || recent[2].Season != 2 || !recent[2].Sealed {
		t.Fatalf("RecentSeasons() = %+v, want the current season 4 then sealed seasons 3 and 2", recent)
	}

	dropped, err := ledger.RetireSeason(3)
	if err != nil || dropped != 1 {
		t.Fatalf("RetireSeason(3) = %d/%v, want one dropped record", dropped, err)
	}
	third, err := ledger.SeasonReport(3)
	if err != nil {
		t.Fatalf("SeasonReport(3) failed: %v", err)
	}
	if !third.Retired || !third.Sealed {
		t.Fatalf("season 3 = %+v, want a retired sealed season", third)
	}
	if _, err := ledger.PlayerSeason("player-1", 3); !errors.Is(err, impl.ErrSeasonRetired) {
		t.Fatalf("PlayerSeason(player-1, 3) = %v, want %v", err, impl.ErrSeasonRetired)
	}
	if _, err := ledger.RetireSeason(1); !errors.Is(err, impl.ErrSeasonRetired) {
		t.Fatalf("RetireSeason(1) = %v, want %v", err, impl.ErrSeasonRetired)
	}
	if _, err := ledger.RetireSeason(4); !errors.Is(err, impl.ErrSeasonCurrent) {
		t.Fatalf("RetireSeason(4) = %v, want %v", err, impl.ErrSeasonCurrent)
	}

	compacted, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if compacted.Freed != 2 || compacted.Remaining != 0 || compacted.Seasons != 1 || compacted.Players != 1 {
		t.Fatalf("Compact() = %+v, want both retired shells freed", compacted)
	}
	if _, err := ledger.SeasonReport(1); !errors.Is(err, impl.ErrSeasonUnknown) {
		t.Fatalf("SeasonReport(1) after compact = %v, want %v", err, impl.ErrSeasonUnknown)
	}
	if _, err := ledger.SeasonReport(3); !errors.Is(err, impl.ErrSeasonUnknown) {
		t.Fatalf("SeasonReport(3) after compact = %v, want %v", err, impl.ErrSeasonUnknown)
	}
	recent, err = ledger.RecentSeasons(10)
	if err != nil {
		t.Fatalf("RecentSeasons() after compact failed: %v", err)
	}
	if len(recent) != 2 || recent[0].Season != 4 || recent[1].Season != 2 {
		t.Fatalf("RecentSeasons() after compact = %+v, want seasons 4 and 2", recent)
	}
	again, err := ledger.Compact()
	if err != nil || again.Freed != 0 || again.Remaining != 0 || again.Seasons != 1 {
		t.Fatalf("second Compact() = %+v/%v, want nothing left to free", again, err)
	}
}

func TestStreakSnapshotRestoreKeepsSeasonState(t *testing.T) {
	cfg := streakTestConfig()
	cfg.SeasonLength = 3
	ledger := impl.NewScoreStreakLedger(cfg)
	mustRegisterPlayer(t, ledger, "player-1")
	mustRegisterPlayer(t, ledger, "player-2")

	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	mustUpdatePlayer(t, ledger, "player-2", impl.OutcomeWin)
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Season(); got != 2 {
		t.Fatalf("Season() after restore = %d, want 2", got)
	}
	if got := ledger.SeasonUpdates(); got != 1 {
		t.Fatalf("SeasonUpdates() after restore = %d, want 1", got)
	}
	if got := ledger.Sequence(); got != 4 {
		t.Fatalf("Sequence() after restore = %d, want 4", got)
	}
	player, err := ledger.Player("player-1")
	if err != nil {
		t.Fatalf("Player() after restore failed: %v", err)
	}
	if player.Season != 2 || player.Streak != 1 || player.Best != 1 || player.Score != 10 || player.Wins != 1 || player.Updates != 1 {
		t.Fatalf("player-1 after restore = %+v, want the season 2 record at the snapshot", player)
	}
	other, err := ledger.Player("player-2")
	if err != nil || other.Season != 2 || other.Streak != 0 || other.Score != 0 {
		t.Fatalf("player-2 after restore = %+v/%v, want a fresh season 2 record", other, err)
	}
	first, err := ledger.SeasonReport(1)
	if err != nil {
		t.Fatalf("SeasonReport(1) after restore failed: %v", err)
	}
	if !first.Sealed || first.Updates != 3 || first.BestStreak != 2 {
		t.Fatalf("season 1 after restore = %+v, want the sealed three-update season", first)
	}
	record, err := ledger.PlayerSeason("player-1", 1)
	if err != nil || record.Streak != 2 || record.Best != 2 || record.Score != 25 {
		t.Fatalf("player-1 season 1 = %+v/%v, want the sealed streak", record, err)
	}
	if _, err := ledger.SeasonReport(3); !errors.Is(err, impl.ErrSeasonUnknown) {
		t.Fatalf("SeasonReport(3) after restore = %v, want %v", err, impl.ErrSeasonUnknown)
	}

	win := mustUpdatePlayer(t, ledger, "player-1", impl.OutcomeWin)
	if win.Season != 2 || win.Streak != 2 || win.Best != 2 || win.Score != 25 || win.Wins != 2 || win.Updates != 2 || win.SealedSeason != 0 {
		t.Fatalf("update after restore = %+v, want the restored ledger to continue season 2", win)
	}
	stats := ledger.Stats()
	if stats.Restores != 1 || stats.Updates != 5 || stats.Sequence != 5 {
		t.Fatalf("stats = %+v, want one restore and five updates", stats)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	kept, err := ledger.Player("player-1")
	if err != nil || kept.Score != 25 || kept.Streak != 2 {
		t.Fatalf("player-1 after broken restore = %+v/%v, want the previous state kept", kept, err)
	}
}

func TestStreakConcurrentDistinctPlayersUpdate(t *testing.T) {
	cfg := streakTestConfig()
	cfg.SeasonLength = 1000
	cfg.MaxPlayers = 64
	ledger := impl.NewScoreStreakLedger(cfg)

	const workers = 32
	for i := 0; i < workers; i++ {
		mustRegisterPlayer(t, ledger, fmt.Sprintf("player-%02d", i))
	}
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := ledger.Update(fmt.Sprintf("player-%02d", i), impl.OutcomeWin); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct update failed: %v", err)
	}

	stats := ledger.Stats()
	if stats.Updates != workers || stats.Wins != workers || stats.Players != workers || stats.Sequence != workers || stats.SeasonUpdates != workers || stats.Season != 1 {
		t.Fatalf("stats = %+v, want %d independent updates in season 1", stats, workers)
	}
	for i := 0; i < workers; i++ {
		player, err := ledger.Player(fmt.Sprintf("player-%02d", i))
		if err != nil {
			t.Fatalf("Player(player-%02d) failed: %v", i, err)
		}
		if player.Streak != 1 || player.Best != 1 || player.Score != 10 || player.Wins != 1 || player.Updates != 1 {
			t.Fatalf("player = %+v, want one win and score 10", player)
		}
	}
}
