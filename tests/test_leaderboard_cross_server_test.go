package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-leaderboard-cross-server"
)

func crossTestConfig() impl.Config {
	return impl.Config{
		MaxPartitions: 8,
		MaxPlayers:    32,
		CompactBatch:  4,
	}
}

func mustRegisterPartition(t *testing.T, board *impl.CrossServerLeaderboard, partitionID string) impl.PartitionStamp {
	t.Helper()
	stamp, err := board.RegisterPartition(partitionID)
	if err != nil {
		t.Fatalf("RegisterPartition(%q) failed: %v", partitionID, err)
	}
	return stamp
}

func mustSubmitScore(t *testing.T, board *impl.CrossServerLeaderboard, playerID, partitionID string, score int64) impl.ScoreStamp {
	t.Helper()
	stamp, err := board.SubmitScore(impl.ScoreSeed{PlayerID: playerID, PartitionID: partitionID, Score: score})
	if err != nil {
		t.Fatalf("SubmitScore(%q, %q, %d) failed: %v", playerID, partitionID, score, err)
	}
	return stamp
}

func mustMergePartition(t *testing.T, board *impl.CrossServerLeaderboard, partitionID string) impl.MergeResult {
	t.Helper()
	result, err := board.MergePartition(partitionID)
	if err != nil {
		t.Fatalf("MergePartition(%q) failed: %v", partitionID, err)
	}
	return result
}

func TestCrossServerConfigDefaultsAndInitialState(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(impl.Config{})
	want := impl.Config{
		MaxPartitions: impl.DefaultMaxPartitions,
		MaxPlayers:    impl.DefaultMaxPlayers,
		CompactBatch:  impl.DefaultCompactBatch,
	}
	if got := board.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh board", got)
	}
	if got := board.Capacity(); got != impl.DefaultMaxPartitions {
		t.Fatalf("Capacity() = %d, want %d", got, impl.DefaultMaxPartitions)
	}
	if err := board.Configure(crossTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestCrossServerConfigureRejectsOutOfBounds(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	bad := crossTestConfig()
	bad.MaxPartitions = 0
	if err := board.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero partitions) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = crossTestConfig()
	bad.MaxPlayers = impl.MaxPlayersLimit + 1
	if err := board.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized players) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = crossTestConfig()
	bad.CompactBatch = impl.MaxCompactBatch + 1
	if err := board.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestCrossServerConstructorClipsBounds(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(impl.Config{
		MaxPartitions: impl.MaxPartitionsLimit + 1,
		MaxPlayers:    impl.MaxPlayersLimit + 1,
		CompactBatch:  impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		MaxPartitions: impl.MaxPartitionsLimit,
		MaxPlayers:    impl.MaxPlayersLimit,
		CompactBatch:  impl.MaxCompactBatch,
	}
	if got := board.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := board.RegisterPartition("partition-1")
	if err != nil {
		t.Fatalf("RegisterPartition() failed: %v", err)
	}
	wantStamp := impl.PartitionStamp{PartitionID: "partition-1"}
	if stamp != wantStamp {
		t.Fatalf("RegisterPartition() = %+v, want %+v", stamp, wantStamp)
	}
}

func TestCrossServerRegisterPartitionAndBatch(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	first := mustRegisterPartition(t, board, "part-1")
	wantFirst := impl.PartitionStamp{PartitionID: "part-1"}
	if first != wantFirst {
		t.Fatalf("RegisterPartition(part-1) = %+v, want %+v", first, wantFirst)
	}
	mustRegisterPartition(t, board, "part-2")
	batch, err := board.RegisterPartitionBatch([]string{"part-3", "part-4"})
	if err != nil {
		t.Fatalf("RegisterPartitionBatch() failed: %v", err)
	}
	if batch.Created != 2 {
		t.Fatalf("RegisterPartitionBatch() = %+v, want two partitions", batch)
	}
	if got := board.PartitionCount(); got != 4 {
		t.Fatalf("PartitionCount() = %d, want 4", got)
	}
	duplicate, err := board.RegisterPartitionBatch([]string{"part-5", "part-5"})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("RegisterPartitionBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Created != 0 {
		t.Fatalf("RegisterPartitionBatch(duplicate) = %+v, want nothing created", duplicate)
	}
	if _, err := board.PartitionReport("part-5"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("PartitionReport(part-5) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	repeated, err := board.RegisterPartitionBatch([]string{"part-1", "part-6"})
	if !errors.Is(err, impl.ErrPartitionExists) {
		t.Fatalf("RegisterPartitionBatch(repeated) = %v, want %v", err, impl.ErrPartitionExists)
	}
	if repeated.Created != 0 {
		t.Fatalf("RegisterPartitionBatch(repeated) = %+v, want nothing created", repeated)
	}
	if _, err := board.PartitionReport("part-6"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("PartitionReport(part-6) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	stats := board.Stats()
	if stats.PartitionsAdded != 4 || stats.Partitions != 4 || stats.PartitionRejects != 2 {
		t.Fatalf("stats = %+v, want four partitions and two rejected batches", stats)
	}
}

func TestCrossServerSubmitScoreKeepsBest(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")

	stamp := mustSubmitScore(t, board, "player-1", "part-1", 100)
	want := impl.ScoreStamp{
		PlayerID:    "player-1",
		PartitionID: "part-1",
		Best:        100,
		Pending:     100,
		Merged:      0,
		Submissions: 1,
		Sequence:    1,
	}
	if stamp != want {
		t.Fatalf("SubmitScore(100) = %+v, want %+v", stamp, want)
	}
	stamp = mustSubmitScore(t, board, "player-1", "part-1", 250)
	if stamp.Best != 250 || stamp.Pending != 250 || stamp.Submissions != 2 || stamp.Sequence != 2 {
		t.Fatalf("SubmitScore(250) = %+v, want the new best", stamp)
	}
	stamp = mustSubmitScore(t, board, "player-1", "part-1", 150)
	if stamp.Best != 250 || stamp.Pending != 250 || stamp.Submissions != 3 || stamp.Sequence != 3 {
		t.Fatalf("SubmitScore(150) = %+v, want the best kept", stamp)
	}
	score, err := board.PlayerScore("player-1")
	if err != nil {
		t.Fatalf("PlayerScore() failed: %v", err)
	}
	if score != stamp {
		t.Fatalf("PlayerScore() = %+v, want %+v", score, stamp)
	}
	pending, err := board.PendingForPartition("part-1", 10)
	if err != nil {
		t.Fatalf("PendingForPartition() failed: %v", err)
	}
	if len(pending) != 1 || pending[0].PlayerID != "player-1" || pending[0].Pending != 250 {
		t.Fatalf("PendingForPartition() = %+v, want player-1 with 250 pending", pending)
	}
	stats := board.Stats()
	if stats.ScoresSubmitted != 3 || stats.Players != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want three submissions by one player", stats)
	}
}

func TestCrossServerSubmitScoreBatchAndPending(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")
	mustRegisterPartition(t, board, "part-2")

	batch, err := board.SubmitScoreBatch([]impl.ScoreSeed{
		{PlayerID: "player-1", PartitionID: "part-1", Score: 10},
		{PlayerID: "player-2", PartitionID: "part-1", Score: 20},
		{PlayerID: "player-3", PartitionID: "part-2", Score: 30},
	})
	if err != nil {
		t.Fatalf("SubmitScoreBatch() failed: %v", err)
	}
	if batch.Submitted != 3 || batch.Generation != 1 {
		t.Fatalf("SubmitScoreBatch() = %+v, want three submissions", batch)
	}
	pending, err := board.PendingForPartition("part-1", 10)
	if err != nil {
		t.Fatalf("PendingForPartition(part-1) failed: %v", err)
	}
	want := []impl.ScoreStamp{
		{PlayerID: "player-1", PartitionID: "part-1", Best: 10, Pending: 10, Sequence: 1},
		{PlayerID: "player-2", PartitionID: "part-1", Best: 20, Pending: 20, Sequence: 2},
	}
	if !reflect.DeepEqual(pending, want) {
		t.Fatalf("PendingForPartition(part-1) = %+v, want %+v", pending, want)
	}
	duplicate, err := board.SubmitScoreBatch([]impl.ScoreSeed{
		{PlayerID: "player-1", PartitionID: "part-1", Score: 40},
		{PlayerID: "player-1", PartitionID: "part-1", Score: 50},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("SubmitScoreBatch(duplicate player) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Submitted != 0 {
		t.Fatalf("SubmitScoreBatch(duplicate player) = %+v, want nothing submitted", duplicate)
	}
	score, err := board.PlayerScore("player-1")
	if err != nil {
		t.Fatalf("PlayerScore(player-1) failed: %v", err)
	}
	if score.Best != 10 || score.Submissions != 1 {
		t.Fatalf("PlayerScore(player-1) = %+v, want the rejected batch to leave the first score", score)
	}
	unknown, err := board.SubmitScoreBatch([]impl.ScoreSeed{
		{PlayerID: "player-4", PartitionID: "part-9", Score: 10},
	})
	if !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("SubmitScoreBatch(unknown partition) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	if unknown.Submitted != 0 {
		t.Fatalf("SubmitScoreBatch(unknown partition) = %+v, want nothing submitted", unknown)
	}
	stats := board.Stats()
	if stats.ScoresSubmitted != 3 || stats.ScoreRejects != 2 || stats.Players != 3 {
		t.Fatalf("stats = %+v, want three submissions and two rejected batches", stats)
	}
}

func TestCrossServerMergePartitionUpdatesRank(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")
	mustRegisterPartition(t, board, "part-2")
	mustSubmitScore(t, board, "player-1", "part-1", 100)
	mustSubmitScore(t, board, "player-2", "part-2", 200)

	merged := mustMergePartition(t, board, "part-1")
	wantMerge := impl.MergeResult{PartitionID: "part-1", Merged: 1, Players: 1, Sequence: 1, Generation: 1}
	if merged != wantMerge {
		t.Fatalf("MergePartition(part-1) = %+v, want %+v", merged, wantMerge)
	}
	if _, err := board.MergePartition("part-1"); !errors.Is(err, impl.ErrAlreadyMerged) {
		t.Fatalf("MergePartition(part-1) again = %v, want %v", err, impl.ErrAlreadyMerged)
	}
	rank, err := board.RankOf("player-1")
	if err != nil {
		t.Fatalf("RankOf(player-1) failed: %v", err)
	}
	wantRank := impl.PlayerRank{PlayerID: "player-1", PartitionID: "part-1", Score: 100, Pending: 0, Rank: 1, Generation: 1}
	if rank != wantRank {
		t.Fatalf("RankOf(player-1) = %+v, want %+v", rank, wantRank)
	}
	top, err := board.TopGlobal(10)
	if err != nil {
		t.Fatalf("TopGlobal() failed: %v", err)
	}
	wantTop := []impl.RankEntry{{PlayerID: "player-1", PartitionID: "part-1", Score: 100, Rank: 1}}
	if !reflect.DeepEqual(top, wantTop) {
		t.Fatalf("TopGlobal() = %+v, want %+v", top, wantTop)
	}
	mustSubmitScore(t, board, "player-1", "part-1", 150)
	merged = mustMergePartition(t, board, "part-1")
	if merged.Merged != 1 || merged.Sequence != 2 {
		t.Fatalf("MergePartition(part-1) after improvement = %+v, want one more entry", merged)
	}
	mustMergePartition(t, board, "part-2")
	top, err = board.TopGlobal(10)
	if err != nil {
		t.Fatalf("TopGlobal() failed: %v", err)
	}
	wantTop = []impl.RankEntry{
		{PlayerID: "player-2", PartitionID: "part-2", Score: 200, Rank: 1},
		{PlayerID: "player-1", PartitionID: "part-1", Score: 150, Rank: 2},
	}
	if !reflect.DeepEqual(top, wantTop) {
		t.Fatalf("TopGlobal() = %+v, want %+v", top, wantTop)
	}
	partTop, err := board.TopPartition("part-1", 10)
	if err != nil {
		t.Fatalf("TopPartition(part-1) failed: %v", err)
	}
	wantPartTop := []impl.RankEntry{{PlayerID: "player-1", PartitionID: "part-1", Score: 150, Rank: 1}}
	if !reflect.DeepEqual(partTop, wantPartTop) {
		t.Fatalf("TopPartition(part-1) = %+v, want %+v", partTop, wantPartTop)
	}
	report, err := board.PartitionReport("part-1")
	if err != nil {
		t.Fatalf("PartitionReport(part-1) failed: %v", err)
	}
	wantReport := impl.PartitionStamp{PartitionID: "part-1", Players: 1, Pending: 0, Merged: 1, Total: 150}
	if report != wantReport {
		t.Fatalf("PartitionReport(part-1) = %+v, want %+v", report, wantReport)
	}
	stats := board.Stats()
	if stats.Merges != 3 || stats.MergedEntries != 3 || stats.MergeRejects != 1 {
		t.Fatalf("stats = %+v, want three merged entries and one rejected merge", stats)
	}
}

func TestCrossServerMergeAllAndRotateIndex(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")
	mustRegisterPartition(t, board, "part-2")
	mustRegisterPartition(t, board, "part-3")
	mustSubmitScore(t, board, "player-1", "part-1", 100)
	mustSubmitScore(t, board, "player-2", "part-2", 200)
	mustSubmitScore(t, board, "player-3", "part-3", 50)

	result, err := board.MergeAll()
	if err != nil {
		t.Fatalf("MergeAll() failed: %v", err)
	}
	if result.Merged != 3 || result.Players != 3 || result.Sequence != 3 {
		t.Fatalf("MergeAll() = %+v, want three merged entries", result)
	}
	stamp, err := board.RotateIndex()
	if err != nil {
		t.Fatalf("RotateIndex() failed: %v", err)
	}
	wantStamp := impl.IndexStamp{Generation: 2, Partitions: 3, Players: 3, Pending: 0}
	if stamp != wantStamp {
		t.Fatalf("RotateIndex() = %+v, want %+v", stamp, wantStamp)
	}
	if got := board.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	top, err := board.TopGlobal(10)
	if err != nil {
		t.Fatalf("TopGlobal() failed: %v", err)
	}
	wantTop := []impl.RankEntry{
		{PlayerID: "player-2", PartitionID: "part-2", Score: 200, Rank: 1},
		{PlayerID: "player-1", PartitionID: "part-1", Score: 100, Rank: 2},
		{PlayerID: "player-3", PartitionID: "part-3", Score: 50, Rank: 3},
	}
	if !reflect.DeepEqual(top, wantTop) {
		t.Fatalf("TopGlobal() = %+v, want %+v", top, wantTop)
	}
	empty, err := board.MergeAll()
	if err != nil {
		t.Fatalf("MergeAll(empty) failed: %v", err)
	}
	if empty.Merged != 0 || empty.Sequence != 3 {
		t.Fatalf("MergeAll(empty) = %+v, want no extra merge", empty)
	}
	stats := board.Stats()
	if stats.Merges != 1 || stats.MergedEntries != 3 {
		t.Fatalf("stats = %+v, want one merge call with three entries", stats)
	}
}

func TestCrossServerSubmitRejectsInvalidAndUnknown(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")
	mustRegisterPartition(t, board, "part-2")

	if _, err := board.SubmitScore(impl.ScoreSeed{PlayerID: "Bad Player", PartitionID: "part-1", Score: 10}); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("SubmitScore(bad player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := board.SubmitScore(impl.ScoreSeed{PlayerID: "player-1", PartitionID: "bad part", Score: 10}); !errors.Is(err, impl.ErrInvalidPartition) {
		t.Fatalf("SubmitScore(bad partition) = %v, want %v", err, impl.ErrInvalidPartition)
	}
	if _, err := board.SubmitScore(impl.ScoreSeed{PlayerID: "player-1", PartitionID: "part-1", Score: -5}); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("SubmitScore(negative) = %v, want %v", err, impl.ErrInvalidScore)
	}
	if _, err := board.SubmitScore(impl.ScoreSeed{PlayerID: "player-1", PartitionID: "part-9", Score: 10}); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("SubmitScore(unknown partition) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	mustSubmitScore(t, board, "player-1", "part-1", 10)
	if _, err := board.SubmitScore(impl.ScoreSeed{PlayerID: "player-1", PartitionID: "part-2", Score: 20}); !errors.Is(err, impl.ErrPartitionMismatch) {
		t.Fatalf("SubmitScore(cross partition) = %v, want %v", err, impl.ErrPartitionMismatch)
	}
	stats := board.Stats()
	if stats.ScoresSubmitted != 1 || stats.ScoreRejects != 5 || stats.Players != 1 {
		t.Fatalf("stats = %+v, want one submission and five rejects", stats)
	}
}

func TestCrossServerMergeRejectsUnknownAndRetired(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")
	mustSubmitScore(t, board, "player-1", "part-1", 10)
	retired, err := board.RetirePartition("part-1")
	if err != nil {
		t.Fatalf("RetirePartition() failed: %v", err)
	}
	wantRetired := impl.PartitionStamp{PartitionID: "part-1", Players: 1, Pending: 1, Merged: 0, Total: 0}
	if retired != wantRetired {
		t.Fatalf("RetirePartition() = %+v, want %+v", retired, wantRetired)
	}
	if _, err := board.MergePartition("part-1"); !errors.Is(err, impl.ErrPartitionRetired) {
		t.Fatalf("MergePartition(retired) = %v, want %v", err, impl.ErrPartitionRetired)
	}
	if _, err := board.MergePartition("part-9"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("MergePartition(unknown) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	if got := board.PlayerCount(); got != 0 {
		t.Fatalf("PlayerCount() = %d, want the retired partition to drop its players", got)
	}
	if stats := board.Stats(); stats.MergeRejects != 2 || stats.Retires != 1 {
		t.Fatalf("stats = %+v, want two merge rejects and one retirement", stats)
	}
}

func TestCrossServerQueriesRejectUnknownAndEmpty(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")
	mustSubmitScore(t, board, "player-1", "part-1", 10)

	top, err := board.TopGlobal(0)
	if err != nil {
		t.Fatalf("TopGlobal(0) failed: %v", err)
	}
	if len(top) != 0 {
		t.Fatalf("TopGlobal(0) = %+v, want an empty list", top)
	}
	partTop, err := board.TopPartition("part-1", 0)
	if err != nil {
		t.Fatalf("TopPartition(0) failed: %v", err)
	}
	if len(partTop) != 0 {
		t.Fatalf("TopPartition(0) = %+v, want an empty list", partTop)
	}
	if _, err := board.RankOf("nobody"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("RankOf(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := board.PlayerScore("nobody"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerScore(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := board.TopPartition("part-9", 5); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("TopPartition(unknown) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	if _, err := board.PartitionReport("part-9"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("PartitionReport(unknown) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	if _, err := board.PendingForPartition("part-9", 5); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("PendingForPartition(unknown) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
}

func TestCrossServerPartitionCapacityAndRetireFrees(t *testing.T) {
	cfg := crossTestConfig()
	cfg.MaxPartitions = 2
	board := impl.NewCrossServerLeaderboard(cfg)
	mustRegisterPartition(t, board, "part-1")
	mustRegisterPartition(t, board, "part-2")

	if _, err := board.RegisterPartition("part-3"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("RegisterPartition(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	if _, err := board.RetirePartition("part-1"); err != nil {
		t.Fatalf("RetirePartition(part-1) failed: %v", err)
	}
	third := mustRegisterPartition(t, board, "part-3")
	if third.PartitionID != "part-3" {
		t.Fatalf("RegisterPartition(part-3) = %+v, want the freed partition slot", third)
	}
	if got := board.PartitionCount(); got != 2 {
		t.Fatalf("PartitionCount() = %d, want 2", got)
	}
	if got := board.Capacity(); got != 2 {
		t.Fatalf("Capacity() = %d, want 2", got)
	}
	if _, err := board.RetirePartition("part-1"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("RetirePartition(retired again) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	stats := board.Stats()
	if stats.Retires != 1 || stats.PartitionRejects != 1 || stats.Partitions != 2 {
		t.Fatalf("stats = %+v, want one retirement and two live partitions", stats)
	}
}

func TestCrossServerPlayerCapacityAndRetireFrees(t *testing.T) {
	cfg := crossTestConfig()
	cfg.MaxPartitions = 4
	cfg.MaxPlayers = 2
	board := impl.NewCrossServerLeaderboard(cfg)
	mustRegisterPartition(t, board, "part-1")
	mustRegisterPartition(t, board, "part-2")
	mustSubmitScore(t, board, "player-1", "part-1", 10)
	mustSubmitScore(t, board, "player-2", "part-1", 20)

	if _, err := board.SubmitScore(impl.ScoreSeed{PlayerID: "player-3", PartitionID: "part-1", Score: 30}); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("SubmitScore(over player capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	if _, err := board.RetirePartition("part-1"); err != nil {
		t.Fatalf("RetirePartition(part-1) failed: %v", err)
	}
	if got := board.PlayerCount(); got != 0 {
		t.Fatalf("PlayerCount() after retire = %d, want 0", got)
	}
	third := mustSubmitScore(t, board, "player-3", "part-2", 30)
	if third.PlayerID != "player-3" || third.Sequence != 3 {
		t.Fatalf("SubmitScore(player-3) = %+v, want the freed player slot", third)
	}
	stats := board.Stats()
	if stats.Players != 1 || stats.ScoreRejects != 1 || stats.ScoresSubmitted != 3 {
		t.Fatalf("stats = %+v, want one player and one rejected submission", stats)
	}
}

func TestCrossServerSnapshotRestoreKeepsPending(t *testing.T) {
	board := impl.NewCrossServerLeaderboard(crossTestConfig())
	mustRegisterPartition(t, board, "part-1")
	mustRegisterPartition(t, board, "part-2")
	mustSubmitScore(t, board, "player-1", "part-1", 100)
	mustSubmitScore(t, board, "player-2", "part-2", 50)
	mustMergePartition(t, board, "part-1")

	snapshot, err := board.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustSubmitScore(t, board, "player-3", "part-2", 70)
	mustMergePartition(t, board, "part-2")
	if _, err := board.RotateIndex(); err != nil {
		t.Fatalf("RotateIndex() failed: %v", err)
	}

	if err := board.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := board.PlayerCount(); got != 2 {
		t.Fatalf("PlayerCount() after restore = %d, want 2", got)
	}
	if got := board.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() after restore = %d, want 1", got)
	}
	score, err := board.PlayerScore("player-1")
	if err != nil {
		t.Fatalf("PlayerScore(player-1) failed: %v", err)
	}
	if score.Merged != 100 || score.Pending != 0 {
		t.Fatalf("PlayerScore(player-1) = %+v, want the merged score", score)
	}
	score, err = board.PlayerScore("player-2")
	if err != nil {
		t.Fatalf("PlayerScore(player-2) failed: %v", err)
	}
	if score.Merged != 0 || score.Pending != 50 {
		t.Fatalf("PlayerScore(player-2) = %+v, want the pending score", score)
	}
	if _, err := board.PlayerScore("player-3"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerScore(player-3) after restore = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	rank, err := board.RankOf("player-1")
	if err != nil {
		t.Fatalf("RankOf(player-1) failed: %v", err)
	}
	if rank.Score != 100 || rank.Rank != 1 {
		t.Fatalf("RankOf(player-1) = %+v, want the restored rank", rank)
	}
	merged := mustMergePartition(t, board, "part-2")
	if merged.Merged != 1 || merged.Sequence != 2 {
		t.Fatalf("MergePartition(part-2) after restore = %+v, want the restored board to continue", merged)
	}
	top, err := board.TopGlobal(10)
	if err != nil {
		t.Fatalf("TopGlobal() failed: %v", err)
	}
	wantTop := []impl.RankEntry{
		{PlayerID: "player-1", PartitionID: "part-1", Score: 100, Rank: 1},
		{PlayerID: "player-2", PartitionID: "part-2", Score: 50, Rank: 2},
	}
	if !reflect.DeepEqual(top, wantTop) {
		t.Fatalf("TopGlobal() = %+v, want %+v", top, wantTop)
	}
	if stats := board.Stats(); stats.Restores != 1 || stats.Merges != 2 {
		t.Fatalf("stats = %+v, want one restore and two merges", stats)
	}
	if err := board.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := board.Generation(); got != 1 {
		t.Fatalf("Generation() after broken restore = %d, want the previous state kept", got)
	}
	if _, err := board.PlayerScore("player-3"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerScore(player-3) after broken restore = %v, want %v", err, impl.ErrPlayerUnknown)
	}
}

func TestCrossServerConcurrentDistinctMerges(t *testing.T) {
	cfg := crossTestConfig()
	cfg.MaxPartitions = 40
	cfg.MaxPlayers = 40
	board := impl.NewCrossServerLeaderboard(cfg)

	const workers = 32
	for i := 0; i < workers; i++ {
		partitionID := fmt.Sprintf("part-%02d", i)
		mustRegisterPartition(t, board, partitionID)
		mustSubmitScore(t, board, fmt.Sprintf("player-%02d", i), partitionID, int64(100+i))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := board.MergePartition(fmt.Sprintf("part-%02d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct merge failed: %v", err)
	}

	stats := board.Stats()
	if stats.Merges != workers || stats.MergedEntries != workers || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want %d independent merges", stats, workers)
	}
	top, err := board.TopGlobal(workers)
	if err != nil {
		t.Fatalf("TopGlobal() failed: %v", err)
	}
	if len(top) != workers {
		t.Fatalf("TopGlobal() returned %d entries, want %d", len(top), workers)
	}
	if top[0].PlayerID != "player-31" || top[0].Score != 131 || top[0].Rank != 1 {
		t.Fatalf("TopGlobal()[0] = %+v, want player-31 with 131", top[0])
	}
	if top[workers-1].PlayerID != "player-00" || top[workers-1].Rank != workers {
		t.Fatalf("TopGlobal()[last] = %+v, want player-00 ranked last", top[workers-1])
	}
}
