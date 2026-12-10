package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-leaderboard-reset-cursor"
)

func leaderboardTestConfig() impl.Config {
	return impl.Config{
		ResetPeriod:   5,
		MaxPartitions: 32,
		MaxEntries:    8,
		BucketSpan:    1,
		MaxBuckets:    64,
		CompactBatch:  4,
		MaxTop:        10,
	}
}

func leaderboardSeed(playerID string, score int64) impl.EntrySeed {
	return impl.EntrySeed{PlayerID: playerID, Score: score}
}

func mustAddLeaderboardEntry(t *testing.T, index *impl.LeaderboardResetIndex, partitionID string, seed impl.EntrySeed) impl.EntryStamp {
	t.Helper()
	stamp, err := index.AddEntry(partitionID, seed)
	if err != nil {
		t.Fatalf("AddEntry(%q, %q) failed: %v", partitionID, seed.PlayerID, err)
	}
	return stamp
}

func TestLeaderboardConfigDefaultsAndInitialClock(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(impl.Config{})
	want := impl.Config{
		ResetPeriod:   impl.DefaultResetPeriod,
		MaxPartitions: impl.DefaultMaxPartition,
		MaxEntries:    impl.DefaultMaxEntries,
		BucketSpan:    impl.DefaultBucketSpan,
		MaxBuckets:    impl.DefaultMaxBuckets,
		CompactBatch:  impl.DefaultCompactBatch,
		MaxTop:        impl.DefaultMaxTop,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := index.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0 for a fresh cursor", got)
	}
	if got := index.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh cursor", got)
	}
	if err := index.Configure(leaderboardTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestLeaderboardConfigureRejectsInvalidBounds(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	bad := leaderboardTestConfig()
	bad.ResetPeriod = 0
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero period) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = leaderboardTestConfig()
	bad.MaxTop = impl.MaxTopLimit + 1
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized top) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestLeaderboardConstructorClipsOutsideBounds(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(impl.Config{
		ResetPeriod:   impl.MaxResetPeriod + 1,
		MaxPartitions: impl.MaxPartitionLimit + 1,
		MaxEntries:    impl.MaxEntriesLimit + 1,
		BucketSpan:    impl.MaxBucketSpanLimit + 1,
		MaxBuckets:    impl.MaxBucketsLimit + 1,
		CompactBatch:  impl.MaxCompactBatch + 1,
		MaxTop:        impl.MaxTopLimit + 1,
	})
	want := impl.Config{
		ResetPeriod:   impl.MaxResetPeriod,
		MaxPartitions: impl.MaxPartitionLimit,
		MaxEntries:    impl.MaxEntriesLimit,
		BucketSpan:    impl.MaxBucketSpanLimit,
		MaxBuckets:    impl.MaxBucketsLimit,
		CompactBatch:  impl.MaxCompactBatch,
		MaxTop:        impl.MaxTopLimit,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := index.AddEntry("board-1", leaderboardSeed("player-1", 10))
	if err != nil {
		t.Fatalf("AddEntry() failed: %v", err)
	}
	wantStamp := impl.EntryStamp{
		PartitionID: "board-1",
		PlayerID:    "player-1",
		Score:       10,
		Rank:        1,
		Sequence:    1,
		Epoch:       1,
	}
	if stamp != wantStamp {
		t.Fatalf("stamp = %+v, want %+v", stamp, wantStamp)
	}
}

func TestLeaderboardAddEntryAssignsRank(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	first := mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 10))
	if first.Rank != 1 || first.Sequence != 1 || first.Epoch != 1 {
		t.Fatalf("first stamp = %+v, want the first ranked entry", first)
	}
	second := mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-2", 30))
	if second.Rank != 1 || second.Sequence != 2 {
		t.Fatalf("second stamp = %+v, want the new leader", second)
	}
	third := mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-3", 20))
	if third.Rank != 2 || third.Sequence != 3 {
		t.Fatalf("third stamp = %+v, want rank two", third)
	}
	first, err := index.EntryOf("board-1", "player-1")
	if err != nil {
		t.Fatalf("EntryOf(player-1) failed: %v", err)
	}
	if first.Rank != 3 {
		t.Fatalf("EntryOf(player-1).Rank = %d, want 3", first.Rank)
	}
	top, err := index.TopEntries("board-1", 3)
	if err != nil {
		t.Fatalf("TopEntries() failed: %v", err)
	}
	want := []impl.TopEntry{
		{PartitionID: "board-1", PlayerID: "player-2", Score: 30, Rank: 1},
		{PartitionID: "board-1", PlayerID: "player-3", Score: 20, Rank: 2},
		{PartitionID: "board-1", PlayerID: "player-1", Score: 10, Rank: 3},
	}
	if !reflect.DeepEqual(top, want) {
		t.Fatalf("TopEntries() = %+v, want %+v", top, want)
	}
	stats := index.Stats()
	if stats.EntriesAdded != 3 || stats.Partitions != 1 || stats.Entries != 3 {
		t.Fatalf("stats = %+v, want three ranked entries in one partition", stats)
	}
}

func TestLeaderboardAddEntryBatchAddsInOrder(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	batch, err := index.AddEntryBatch("board-1", []impl.EntrySeed{
		leaderboardSeed("player-1", 5),
		leaderboardSeed("player-2", 15),
		leaderboardSeed("player-3", 10),
	})
	if err != nil {
		t.Fatalf("AddEntryBatch() failed: %v", err)
	}
	if batch.Added != 3 || batch.Epoch != 1 {
		t.Fatalf("AddEntryBatch() = %+v, want three entries in epoch one", batch)
	}
	top, err := index.TopEntries("board-1", 10)
	if err != nil {
		t.Fatalf("TopEntries() failed: %v", err)
	}
	want := []impl.TopEntry{
		{PartitionID: "board-1", PlayerID: "player-2", Score: 15, Rank: 1},
		{PartitionID: "board-1", PlayerID: "player-3", Score: 10, Rank: 2},
		{PartitionID: "board-1", PlayerID: "player-1", Score: 5, Rank: 3},
	}
	if !reflect.DeepEqual(top, want) {
		t.Fatalf("TopEntries() = %+v, want %+v", top, want)
	}
	duplicate, err := index.AddEntryBatch("board-1", []impl.EntrySeed{
		leaderboardSeed("player-4", 1),
		leaderboardSeed("player-4", 2),
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("AddEntryBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Added != 0 {
		t.Fatalf("AddEntryBatch(duplicate) = %+v, want nothing added", duplicate)
	}
	if _, err := index.EntryOf("board-1", "player-4"); !errors.Is(err, impl.ErrEntryUnknown) {
		t.Fatalf("EntryOf(player-4) = %v, want %v", err, impl.ErrEntryUnknown)
	}
	if stats := index.Stats(); stats.EntriesAdded != 3 || stats.Entries != 3 {
		t.Fatalf("stats = %+v, want the rejected batch to leave three entries", stats)
	}
}

func TestLeaderboardResetPartitionStartsEpoch(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 10))

	if _, err := index.ResetPartition("board-1"); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("ResetPartition(early) = %v, want %v", err, impl.ErrNotDue)
	}
	advanced, err := index.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if advanced.Clock != 5 || advanced.Due != 1 || advanced.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want one due bucket", advanced)
	}
	result, err := index.ResetPartition("board-1")
	if err != nil {
		t.Fatalf("ResetPartition() failed: %v", err)
	}
	want := impl.ResetResult{
		PartitionID: "board-1",
		Epoch:       2,
		Clock:       5,
		NextReset:   10,
		Cursor:      1,
		Order:       1,
		Generation:  1,
	}
	if result != want {
		t.Fatalf("ResetPartition() = %+v, want %+v", result, want)
	}
	status, err := index.Status("board-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	wantStatus := impl.PartitionStamp{
		PartitionID: "board-1",
		Entries:     0,
		Epoch:       2,
		NextReset:   10,
		Resets:      1,
		Cursor:      1,
		Sequence:    1,
	}
	if status != wantStatus {
		t.Fatalf("status = %+v, want %+v", status, wantStatus)
	}
	if _, err := index.ResetPartition("board-1"); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("ResetPartition(second at same tick) = %v, want %v", err, impl.ErrNotDue)
	}
	if _, err := index.Advance(10); err != nil {
		t.Fatalf("Advance(10) failed: %v", err)
	}
	again, err := index.ResetPartition("board-1")
	if err != nil {
		t.Fatalf("second ResetPartition() failed: %v", err)
	}
	if again.Epoch != 3 || again.NextReset != 15 || again.Cursor != 2 || again.Order != 2 {
		t.Fatalf("second reset = %+v, want epoch three at tick ten", again)
	}
	stats := index.Stats()
	if stats.Resets != 2 || stats.ResetRejects != 2 {
		t.Fatalf("stats = %+v, want two resets and two rejects", stats)
	}
}

func TestLeaderboardTopEntriesOrderedAndLimited(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 5))
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-2", 50))
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-3", 20))
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-4", 40))

	top, err := index.TopEntries("board-1", 2)
	if err != nil {
		t.Fatalf("TopEntries(2) failed: %v", err)
	}
	want := []impl.TopEntry{
		{PartitionID: "board-1", PlayerID: "player-2", Score: 50, Rank: 1},
		{PartitionID: "board-1", PlayerID: "player-4", Score: 40, Rank: 2},
	}
	if !reflect.DeepEqual(top, want) {
		t.Fatalf("TopEntries(2) = %+v, want %+v", top, want)
	}
	empty, err := index.TopEntries("board-1", 0)
	if err != nil {
		t.Fatalf("TopEntries(0) failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("TopEntries(0) = %+v, want an empty list", empty)
	}
	all, err := index.TopEntries("board-1", 99)
	if err != nil {
		t.Fatalf("TopEntries(99) failed: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("TopEntries(99) returned %d rows, want 4", len(all))
	}
	if _, err := index.TopEntries("board-9", 10); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("TopEntries(unknown) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	if _, err := index.EntryOf("board-1", "player-9"); !errors.Is(err, impl.ErrEntryUnknown) {
		t.Fatalf("EntryOf(unranked) = %v, want %v", err, impl.ErrEntryUnknown)
	}
}

func TestLeaderboardAdvanceMarksDue(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	mustAddLeaderboardEntry(t, index, "board-a", leaderboardSeed("player-a", 1))
	mustAddLeaderboardEntry(t, index, "board-b", leaderboardSeed("player-b", 2))

	early, err := index.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if early.Clock != 2 || early.Due != 0 || early.Buckets != 0 {
		t.Fatalf("Advance(2) = %+v, want no due partition", early)
	}
	due, err := index.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if due.Clock != 5 || due.Due != 2 || due.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want two due partitions from one bucket", due)
	}
	list, err := index.DuePartitions(10)
	if err != nil {
		t.Fatalf("DuePartitions() failed: %v", err)
	}
	want := []impl.PartitionDue{
		{PartitionID: "board-a", NextReset: 5, Sequence: 1},
		{PartitionID: "board-b", NextReset: 5, Sequence: 2},
	}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("DuePartitions() = %+v, want %+v", list, want)
	}
	next, err := index.NextDue()
	if err != nil {
		t.Fatalf("NextDue() failed: %v", err)
	}
	if next.PartitionID != "board-a" || next.NextReset != 5 || next.Sequence != 1 {
		t.Fatalf("NextDue() = %+v, want board-a first", next)
	}
	if stats := index.Stats(); stats.Advanced != 2 || stats.Due != 2 {
		t.Fatalf("stats = %+v, want two accepted advances and two due partitions", stats)
	}
}

func TestLeaderboardAddEntryRejectsDuplicateAndInvalid(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 10))

	if _, err := index.AddEntry("board-1", leaderboardSeed("player-1", 20)); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("AddEntry(duplicate) = %v, want %v", err, impl.ErrEntryExists)
	}
	if _, err := index.AddEntry("BAD BOARD", leaderboardSeed("player-2", 1)); !errors.Is(err, impl.ErrInvalidPartition) {
		t.Fatalf("AddEntry(bad partition) = %v, want %v", err, impl.ErrInvalidPartition)
	}
	if _, err := index.AddEntry("board-1", leaderboardSeed("", 1)); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("AddEntry(empty player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := index.AddEntryBatch("board-1", nil); !errors.Is(err, impl.ErrEmptyBatch) {
		t.Fatalf("AddEntryBatch(empty) = %v, want %v", err, impl.ErrEmptyBatch)
	}
	stats := index.Stats()
	if stats.EntriesAdded != 1 || stats.EntryRejects != 4 || stats.Entries != 1 {
		t.Fatalf("stats = %+v, want one entry and four rejected attempts", stats)
	}
}

func TestLeaderboardResetRejectsUnknownAndNotDue(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	if _, err := index.ResetPartition("board-9"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("ResetPartition(unknown) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 10))
	if _, err := index.ResetPartition("board-1"); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("ResetPartition(not due) = %v, want %v", err, impl.ErrNotDue)
	}
	stats := index.Stats()
	if stats.Resets != 0 || stats.ResetRejects != 2 {
		t.Fatalf("stats = %+v, want two reset rejects", stats)
	}
}

func TestLeaderboardAdvanceRejectsClockRegression(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 10))
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if _, err := index.Advance(3); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("Advance(3) = %v, want %v", err, impl.ErrClockRegression)
	}
	if got := index.Clock(); got != 5 {
		t.Fatalf("Clock() = %d, want the rejected advance to keep tick 5", got)
	}
	if stats := index.Stats(); stats.Advanced != 1 || stats.Clock != 5 {
		t.Fatalf("stats = %+v, want one accepted advance", stats)
	}
}

func TestLeaderboardCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := leaderboardTestConfig()
	cfg.MaxPartitions = 3
	index := impl.NewLeaderboardResetIndex(cfg)
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 1))
	mustAddLeaderboardEntry(t, index, "board-2", leaderboardSeed("player-2", 2))
	mustAddLeaderboardEntry(t, index, "board-3", leaderboardSeed("player-3", 3))

	if _, err := index.AddEntry("board-4", leaderboardSeed("player-4", 4)); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("AddEntry(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stamp, err := index.Retire("board-1")
	if err != nil {
		t.Fatalf("Retire() failed: %v", err)
	}
	want := impl.PartitionStamp{
		PartitionID: "board-1",
		Entries:     1,
		Epoch:       1,
		NextReset:   5,
		Resets:      0,
		Cursor:      0,
		Sequence:    1,
	}
	if stamp != want {
		t.Fatalf("Retire() = %+v, want %+v", stamp, want)
	}
	fourth := mustAddLeaderboardEntry(t, index, "board-4", leaderboardSeed("player-4", 4))
	if fourth.Sequence != 4 || fourth.Epoch != 1 {
		t.Fatalf("fourth entry = %+v, want sequence four in epoch one", fourth)
	}
	if got := index.Capacity(); got != 3 {
		t.Fatalf("Capacity() = %d, want 3", got)
	}
	if count := index.PartitionCount(); count != 3 {
		t.Fatalf("PartitionCount() = %d, want 3", count)
	}
	stats := index.Stats()
	if stats.Retired != 1 || stats.Entries != 3 || stats.Partitions != 3 {
		t.Fatalf("stats = %+v, want one retirement and three live entries", stats)
	}
}

func TestLeaderboardRetireThenCompactFreesShells(t *testing.T) {
	cfg := leaderboardTestConfig()
	cfg.CompactBatch = 1
	index := impl.NewLeaderboardResetIndex(cfg)
	mustAddLeaderboardEntry(t, index, "board-1", leaderboardSeed("player-1", 1))
	mustAddLeaderboardEntry(t, index, "board-2", leaderboardSeed("player-2", 2))
	mustAddLeaderboardEntry(t, index, "board-3", leaderboardSeed("player-3", 3))
	if _, err := index.Retire("board-1"); err != nil {
		t.Fatalf("Retire(board-1) failed: %v", err)
	}
	if _, err := index.Retire("board-2"); err != nil {
		t.Fatalf("Retire(board-2) failed: %v", err)
	}

	first, err := index.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if first.Freed != 1 || first.Remaining != 1 || first.Partitions != 1 || first.Buckets != 1 {
		t.Fatalf("first Compact() = %+v, want one of two shells freed", first)
	}
	second, err := index.Compact()
	if err != nil {
		t.Fatalf("second Compact() failed: %v", err)
	}
	if second.Freed != 1 || second.Remaining != 0 || second.Partitions != 1 || second.Buckets != 1 {
		t.Fatalf("second Compact() = %+v, want the last shell freed", second)
	}
	if _, err := index.Retire("board-1"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("Retire(retired) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	if _, err := index.Status("board-1"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("Status(retired) = %v, want %v", err, impl.ErrPartitionUnknown)
	}
	stats := index.Stats()
	if stats.Retired != 2 || stats.Compactions != 2 || stats.Partitions != 1 {
		t.Fatalf("stats = %+v, want two retirements and two compactions", stats)
	}
}

func TestLeaderboardSnapshotRestoreKeepsCursors(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())
	mustAddLeaderboardEntry(t, index, "board-a", leaderboardSeed("player-1", 10))
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if _, err := index.ResetPartition("board-a"); err != nil {
		t.Fatalf("ResetPartition() failed: %v", err)
	}
	mustAddLeaderboardEntry(t, index, "board-a", leaderboardSeed("player-2", 20))

	snapshot, err := index.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	if _, err := index.Advance(10); err != nil {
		t.Fatalf("Advance(10) failed: %v", err)
	}
	if _, err := index.ResetPartition("board-a"); err != nil {
		t.Fatalf("second ResetPartition() failed: %v", err)
	}
	mustAddLeaderboardEntry(t, index, "board-b", leaderboardSeed("player-3", 30))

	if err := index.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := index.Clock(); got != 5 {
		t.Fatalf("Clock() after restore = %d, want 5", got)
	}
	if count := index.PartitionCount(); count != 1 {
		t.Fatalf("PartitionCount() after restore = %d, want 1", count)
	}
	if _, err := index.Status("board-b"); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("Status(board-b) after restore = %v, want unknown", err)
	}
	status, err := index.Status("board-a")
	if err != nil {
		t.Fatalf("Status(board-a) after restore failed: %v", err)
	}
	wantStatus := impl.PartitionStamp{
		PartitionID: "board-a",
		Entries:     1,
		Epoch:       2,
		NextReset:   10,
		Resets:      1,
		Cursor:      1,
		Sequence:    1,
	}
	if status != wantStatus {
		t.Fatalf("status = %+v, want %+v", status, wantStatus)
	}
	entry, err := index.EntryOf("board-a", "player-2")
	if err != nil {
		t.Fatalf("EntryOf(player-2) failed: %v", err)
	}
	if entry.Epoch != 2 || entry.Rank != 1 || entry.Score != 20 {
		t.Fatalf("entry = %+v, want the restored epoch-two entry", entry)
	}
	if _, err := index.Advance(10); err != nil {
		t.Fatalf("Advance(10) after restore failed: %v", err)
	}
	again, err := index.ResetPartition("board-a")
	if err != nil {
		t.Fatalf("ResetPartition() after restore failed: %v", err)
	}
	if again.Epoch != 3 || again.NextReset != 15 || again.Cursor != 2 || again.Order != 2 {
		t.Fatalf("reset after restore = %+v, want the restored cursor to continue", again)
	}
	stats := index.Stats()
	if stats.Restores != 1 || stats.Resets != 2 || stats.Clock != 10 {
		t.Fatalf("stats = %+v, want one restore and continued resets", stats)
	}
	if err := index.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := index.Clock(); got != 10 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestLeaderboardConcurrentDistinctResets(t *testing.T) {
	index := impl.NewLeaderboardResetIndex(leaderboardTestConfig())

	const workers = 32
	for i := 0; i < workers; i++ {
		mustAddLeaderboardEntry(t, index, fmt.Sprintf("board-%02d", i), leaderboardSeed(
			fmt.Sprintf("player-%02d", i),
			int64(i+1),
		))
	}
	due, err := index.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if due.Due != workers {
		t.Fatalf("Advance(5).Due = %d, want %d", due.Due, workers)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := index.ResetPartition(fmt.Sprintf("board-%02d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct reset failed: %v", err)
	}

	stats := index.Stats()
	if stats.Resets != workers || stats.Due != 0 || stats.Partitions != workers || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want %d independent resets", stats, workers)
	}
	for i := 0; i < workers; i++ {
		status, err := index.Status(fmt.Sprintf("board-%02d", i))
		if err != nil {
			t.Fatalf("Status(board-%02d) failed: %v", i, err)
		}
		if status.Epoch != 2 || status.Entries != 0 || status.Cursor != 1 || status.NextReset != 10 {
			t.Fatalf("status = %+v, want one completed reset", status)
		}
	}
}
