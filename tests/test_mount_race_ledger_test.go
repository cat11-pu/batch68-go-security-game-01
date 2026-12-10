package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-mount-race-ledger"
)

func testRaceConfig() impl.Config {
	return impl.Config{
		MaxRaces:    8,
		MaxEntrants: 8,
		BatchLimit:  8,
		MaxRetained: 8,
		ByteBudget:  4096,
	}
}

func openRace(t *testing.T, ledger *impl.MountRaceLedger, race, track string) {
	t.Helper()
	if err := ledger.OpenRace(race, track); err != nil {
		t.Fatalf("OpenRace(%q, %q) failed: %v", race, track, err)
	}
}

func enterMount(t *testing.T, ledger *impl.MountRaceLedger, race, mount string) {
	t.Helper()
	if err := ledger.Enter(race, mount); err != nil {
		t.Fatalf("Enter(%q, %q) failed: %v", race, mount, err)
	}
}

func finishMount(t *testing.T, ledger *impl.MountRaceLedger, race, mount string, millis uint64) impl.FinishVerdict {
	t.Helper()
	verdict, err := ledger.Finish(race, mount, millis)
	if err != nil {
		t.Fatalf("Finish(%q, %q, %d) failed: %v", race, mount, millis, err)
	}
	return verdict
}

func TestRaceLedgerRejectsInvalidConfiguration(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	zeroRaces := testRaceConfig()
	zeroRaces.MaxRaces = 0
	if err := ledger.Configure(zeroRaces); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero race limit error = %v, want ErrInvalidArgument", err)
	}
	zeroEntrants := testRaceConfig()
	zeroEntrants.MaxEntrants = 0
	if err := ledger.Configure(zeroEntrants); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero entrant limit error = %v, want ErrInvalidArgument", err)
	}
	good := testRaceConfig()
	good.MaxEntrants = 16
	if err := ledger.Configure(good); err != nil {
		t.Fatalf("Configure(good) failed: %v", err)
	}
	if cfg := ledger.Config(); cfg.MaxEntrants != 16 {
		t.Fatalf("max entrants = %d, want 16", cfg.MaxEntrants)
	}
}

func TestRaceLedgerReportsConfiguredBounds(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	cfg := ledger.Config()
	if cfg.MaxRaces != 8 || cfg.MaxEntrants != 8 || cfg.BatchLimit != 8 {
		t.Fatalf("config bounds = %+v, want 8/8/8", cfg)
	}
	if cfg.MaxRetained != 8 || cfg.ByteBudget != 4096 {
		t.Fatalf("config limits = %+v, want 8 retained and 4096 bytes", cfg)
	}
	if budget := ledger.ByteLimit(); budget != 4096 {
		t.Fatalf("byte limit = %d, want 4096", budget)
	}
	if generation := ledger.Generation(); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	if races := ledger.Races(); len(races) != 0 {
		t.Fatalf("races = %v, want none", races)
	}
	if live := ledger.Live(); live != 0 {
		t.Fatalf("live races = %d, want 0", live)
	}
	stats := ledger.Stats()
	if stats.Races != 0 || stats.Finished != 0 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want zero activity", stats)
	}
	if err := ledger.ResizeBudget(8192); err != nil {
		t.Fatalf("ResizeBudget(8192) failed: %v", err)
	}
	if budget := ledger.ByteLimit(); budget != 8192 {
		t.Fatalf("byte limit after resize = %d, want 8192", budget)
	}
}

func TestRaceLedgerRejectsNonPositiveBudget(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	if err := ledger.ResizeBudget(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero budget error = %v, want ErrInvalidArgument", err)
	}
	if err := ledger.ResizeBudget(-8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative budget error = %v, want ErrInvalidArgument", err)
	}
	if err := ledger.ResizeBudget(2048); err != nil {
		t.Fatalf("ResizeBudget(2048) failed: %v", err)
	}
	if budget := ledger.ByteLimit(); budget != 2048 {
		t.Fatalf("byte limit = %d, want 2048", budget)
	}
	if bytes := ledger.ResidentBytes(); bytes != 0 {
		t.Fatalf("resident bytes = %d, want 0", bytes)
	}
}

func TestRaceLedgerOpenRaceRejectsEmptyAndRepeat(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	if err := ledger.OpenRace("", "track-1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty race error = %v, want ErrInvalidArgument", err)
	}
	if err := ledger.OpenRace("race-a", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty track error = %v, want ErrInvalidArgument", err)
	}
	openRace(t, ledger, "race-a", "track-1")
	if err := ledger.OpenRace("race-a", "track-2"); !errors.Is(err, impl.ErrRaceExists) {
		t.Fatalf("repeat race error = %v, want ErrRaceExists", err)
	}
	races := ledger.Races()
	if len(races) != 1 || races[0] != "race-a" {
		t.Fatalf("races = %v, want exactly race-a", races)
	}
	info, ok := ledger.RaceInfo("race-a")
	if !ok || info.RaceID != "race-a" || info.TrackID != "track-1" || info.Entrants != 0 {
		t.Fatalf("race info = %+v/%v, want an empty race on track-1", info, ok)
	}
	if live := ledger.Live(); live != 1 {
		t.Fatalf("live races = %d, want 1", live)
	}
	if stats := ledger.Stats(); stats.Races != 1 {
		t.Fatalf("race count = %d, want 1", stats.Races)
	}
}

func TestRaceLedgerFinishRecordsRank(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	enterMount(t, ledger, "race-a", "mount-1")
	enterMount(t, ledger, "race-a", "mount-2")
	enterMount(t, ledger, "race-a", "mount-3")
	first := finishMount(t, ledger, "race-a", "mount-1", 120)
	if !first.Accepted || first.Reason != impl.ReasonRanked || first.Rank != 1 || first.Millis != 120 {
		t.Fatalf("first verdict = %+v, want mount-1 ranked first at 120", first)
	}
	if first.Scanned < 0 || first.Scanned > 3 {
		t.Fatalf("scanned records = %d, want at most 3", first.Scanned)
	}
	second := finishMount(t, ledger, "race-a", "mount-2", 100)
	if !second.Accepted || second.Rank != 1 {
		t.Fatalf("second verdict = %+v, want mount-2 ranked first", second)
	}
	third := finishMount(t, ledger, "race-a", "mount-3", 110)
	if !third.Accepted || third.Rank != 2 {
		t.Fatalf("third verdict = %+v, want mount-3 ranked second", third)
	}
	entry, ok := ledger.Rank("race-a", "mount-1")
	if !ok || entry.Rank != 3 || entry.Millis != 120 {
		t.Fatalf("mount-1 rank = %+v/%v, want third at 120", entry, ok)
	}
	leader, ok := ledger.Leader("race-a")
	if !ok || leader.MountID != "mount-2" || leader.Millis != 100 {
		t.Fatalf("leader = %+v/%v, want mount-2 at 100", leader, ok)
	}
	info, ok := ledger.RaceInfo("race-a")
	if !ok || info.Entrants != 3 || info.Finished != 3 {
		t.Fatalf("race info = %+v/%v, want three entrants and three finishes", info, ok)
	}
	if stats := ledger.Stats(); stats.Finished != 3 || stats.Entered != 3 {
		t.Fatalf("stats = %+v, want three entries and three finishes", stats)
	}
}

func TestRaceLedgerFinishRejectsRepeatedMount(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	enterMount(t, ledger, "race-a", "mount-1")
	finishMount(t, ledger, "race-a", "mount-1", 100)
	verdict, err := ledger.Finish("race-a", "mount-1", 90)
	if !errors.Is(err, impl.ErrMountFinished) {
		t.Fatalf("repeat finish error = %v, want ErrMountFinished", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonRepeat {
		t.Fatalf("verdict = %+v, want a repeat rejection", verdict)
	}
	standing := ledger.Standing("race-a", 0)
	if len(standing) != 1 || standing[0].Millis != 100 {
		t.Fatalf("standing = %+v, want the original 100 millis finish", standing)
	}
	if stats := ledger.Stats(); stats.Repeats != 1 || stats.Finished != 1 {
		t.Fatalf("stats = %+v, want one finish and one repeat", stats)
	}
}

func TestRaceLedgerFinishRejectsUnknownRaceOrMount(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	verdict, err := ledger.Finish("race-missing", "mount-1", 100)
	if !errors.Is(err, impl.ErrRaceMissing) {
		t.Fatalf("unknown race error = %v, want ErrRaceMissing", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonUnknown {
		t.Fatalf("verdict = %+v, want an unknown-race rejection", verdict)
	}
	openRace(t, ledger, "race-a", "track-1")
	if _, err := ledger.Finish("race-a", "mount-1", 100); !errors.Is(err, impl.ErrMountMissing) {
		t.Fatalf("unknown mount error = %v, want ErrMountMissing", err)
	}
	if err := ledger.Enter("race-a", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty mount error = %v, want ErrInvalidArgument", err)
	}
}

func TestRaceLedgerStandingOrdersByTime(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	enterMount(t, ledger, "race-a", "mount-a")
	enterMount(t, ledger, "race-a", "mount-b")
	enterMount(t, ledger, "race-a", "mount-c")
	finishMount(t, ledger, "race-a", "mount-c", 110)
	finishMount(t, ledger, "race-a", "mount-a", 120)
	finishMount(t, ledger, "race-a", "mount-b", 100)
	standing := ledger.Standing("race-a", 10)
	if len(standing) != 3 {
		t.Fatalf("standing length = %d, want 3", len(standing))
	}
	wantMounts := []string{"mount-b", "mount-c", "mount-a"}
	wantMillis := []uint64{100, 110, 120}
	for i := range standing {
		if standing[i].Rank != i+1 || standing[i].MountID != wantMounts[i] || standing[i].Millis != wantMillis[i] {
			t.Fatalf("standing[%d] = %+v, want rank %d, mount %s at %d", i, standing[i], i+1, wantMounts[i], wantMillis[i])
		}
	}
	limited := ledger.Standing("race-a", 2)
	if len(limited) != 2 || limited[1].MountID != "mount-c" {
		t.Fatalf("limited standing = %+v, want the first two ranked mounts", limited)
	}
}

func TestRaceLedgerWithdrawRemovesEntrant(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	enterMount(t, ledger, "race-a", "mount-1")
	enterMount(t, ledger, "race-a", "mount-2")
	if err := ledger.Withdraw("race-a", "mount-1"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	entrants := ledger.Entrants("race-a")
	if len(entrants) != 1 || entrants[0] != "mount-2" {
		t.Fatalf("entrants = %v, want mount-2 only", entrants)
	}
	if err := ledger.Withdraw("race-a", "mount-1"); !errors.Is(err, impl.ErrMountMissing) {
		t.Fatalf("second withdraw error = %v, want ErrMountMissing", err)
	}
	if _, err := ledger.Finish("race-a", "mount-1", 100); !errors.Is(err, impl.ErrMountMissing) {
		t.Fatalf("finish after withdraw error = %v, want ErrMountMissing", err)
	}
	if stats := ledger.Stats(); stats.Withdrawn != 1 {
		t.Fatalf("withdrawn count = %d, want 1", stats.Withdrawn)
	}
}

func TestRaceLedgerCompactKeepsStanding(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	enterMount(t, ledger, "race-a", "mount-a")
	enterMount(t, ledger, "race-a", "mount-b")
	enterMount(t, ledger, "race-a", "mount-c")
	finishMount(t, ledger, "race-a", "mount-a", 120)
	finishMount(t, ledger, "race-a", "mount-b", 100)
	finishMount(t, ledger, "race-a", "mount-c", 110)
	result, err := ledger.Compact("race-a")
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	if result.RaceID != "race-a" || result.Before != 3 || result.After != 3 {
		t.Fatalf("compact result = %+v, want three stands before and after", result)
	}
	if result.Freed < 0 {
		t.Fatalf("freed bytes = %d, want a non-negative amount", result.Freed)
	}
	standing := ledger.Standing("race-a", 0)
	if len(standing) != 3 || standing[0].MountID != "mount-b" || standing[2].MountID != "mount-a" {
		t.Fatalf("standing after compact = %+v, want the same order", standing)
	}
	all, err := ledger.CompactAll()
	if err != nil {
		t.Fatalf("CompactAll failed: %v", err)
	}
	if all.Races != 1 || all.Freed < 0 {
		t.Fatalf("compaction = %+v, want one race with non-negative freed bytes", all)
	}
	if stats := ledger.Stats(); stats.Compacted != 2 {
		t.Fatalf("compacted count = %d, want 2", stats.Compacted)
	}
}

func TestRaceLedgerRaceBudgetCapsOpenRaces(t *testing.T) {
	cfg := testRaceConfig()
	cfg.MaxRaces = 2
	ledger := impl.NewMountRaceLedger(cfg)
	openRace(t, ledger, "race-a", "track-1")
	openRace(t, ledger, "race-b", "track-2")
	if err := ledger.OpenRace("race-c", "track-3"); !errors.Is(err, impl.ErrRaceBudget) {
		t.Fatalf("race budget error = %v, want ErrRaceBudget", err)
	}
	races := ledger.Races()
	if len(races) != 2 || races[0] != "race-a" || races[1] != "race-b" {
		t.Fatalf("races = %v, want the original two", races)
	}
	if live := ledger.Live(); live != 2 {
		t.Fatalf("live races = %d, want 2", live)
	}
	if _, ok := ledger.RaceInfo("race-c"); ok {
		t.Fatal("the rejected race was opened anyway")
	}
	if stats := ledger.Stats(); stats.Races != 2 {
		t.Fatalf("race count = %d, want 2", stats.Races)
	}
}

func TestRaceLedgerTrimReclaimsClosedRaces(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	openRace(t, ledger, "race-b", "track-2")
	openRace(t, ledger, "race-c", "track-3")
	openRace(t, ledger, "race-d", "track-4")
	for _, race := range []string{"race-a", "race-b", "race-c", "race-d"} {
		enterMount(t, ledger, race, "mount-1")
	}
	finishMount(t, ledger, "race-a", "mount-1", 100)
	finishMount(t, ledger, "race-b", "mount-1", 100)
	finishMount(t, ledger, "race-c", "mount-1", 100)
	finishMount(t, ledger, "race-d", "mount-1", 100)
	removed, err := ledger.Trim(2)
	if err != nil {
		t.Fatalf("Trim failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed races = %d, want 2", removed)
	}
	races := ledger.Races()
	if len(races) != 2 || races[0] != "race-c" || races[1] != "race-d" {
		t.Fatalf("races after trim = %v, want race-c and race-d", races)
	}
	if live := ledger.Live(); live != 2 {
		t.Fatalf("live races = %d, want 2", live)
	}
	if stats := ledger.Stats(); stats.Trimmed != 2 {
		t.Fatalf("trimmed count = %d, want 2", stats.Trimmed)
	}
}

func TestRaceLedgerBatchFinishCountsRepeats(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	enterMount(t, ledger, "race-a", "mount-1")
	enterMount(t, ledger, "race-a", "mount-2")
	enterMount(t, ledger, "race-a", "mount-3")
	result, err := ledger.FinishBatch("race-a", []impl.Finish{
		{MountID: "mount-1", Millis: 100},
		{MountID: "mount-2", Millis: 90},
		{MountID: "mount-2", Millis: 80},
		{MountID: "mount-3", Millis: 110},
	})
	if err != nil {
		t.Fatalf("FinishBatch failed: %v", err)
	}
	if result.Finished != 3 || result.Repeats != 1 || result.Missing != 0 {
		t.Fatalf("batch verdict = %+v, want three finishes and one repeat", result)
	}
	if len(result.Verdicts) != 4 {
		t.Fatalf("verdict count = %d, want 4", len(result.Verdicts))
	}
	if result.Verdicts[2].Accepted || result.Verdicts[2].Reason != impl.ReasonRepeat {
		t.Fatalf("third verdict = %+v, want a repeat rejection", result.Verdicts[2])
	}
	if result.Scanned < 0 || result.Scanned > 3 {
		t.Fatalf("batch scanned records = %d, want at most 3", result.Scanned)
	}
	standing := ledger.Standing("race-a", 0)
	if len(standing) != 3 || standing[0].MountID != "mount-2" || standing[0].Millis != 90 {
		t.Fatalf("standing = %+v, want mount-2 first at 90", standing)
	}
	stats := ledger.Stats()
	if stats.Finished != 3 || stats.Repeats != 1 {
		t.Fatalf("stats = %+v, want three finishes and one repeat", stats)
	}
}

func TestRaceLedgerSnapshotRoundTripKeepsRanks(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	enterMount(t, ledger, "race-a", "mount-1")
	enterMount(t, ledger, "race-a", "mount-2")
	finishMount(t, ledger, "race-a", "mount-1", 100)
	finishMount(t, ledger, "race-a", "mount-2", 90)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	next := impl.NewMountRaceLedger(testRaceConfig())
	if err := next.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation := next.Generation(); generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", generation)
	}
	races := next.Races()
	if len(races) != 1 || races[0] != "race-a" {
		t.Fatalf("races after restore = %v, want race-a", races)
	}
	entry, ok := next.Rank("race-a", "mount-2")
	if !ok || entry.Rank != 1 || entry.Millis != 90 {
		t.Fatalf("restored rank = %+v/%v, want mount-2 first at 90", entry, ok)
	}
	if standing := next.Standing("race-a", 0); len(standing) != 2 {
		t.Fatalf("standing after restore = %+v, want two stands", standing)
	}
	enterMount(t, next, "race-a", "mount-3")
	verdict, err := next.Finish("race-a", "mount-3", 110)
	if err != nil {
		t.Fatalf("Finish after restore failed: %v", err)
	}
	if !verdict.Accepted || verdict.Rank != 3 {
		t.Fatalf("verdict after restore = %+v, want mount-3 ranked third", verdict)
	}
}

func TestRaceLedgerConcurrentDistinctMountsRanked(t *testing.T) {
	ledger := impl.NewMountRaceLedger(testRaceConfig())
	openRace(t, ledger, "race-a", "track-1")
	mounts := []string{
		"mount-1", "mount-2", "mount-3", "mount-4",
		"mount-5", "mount-6", "mount-7", "mount-8",
	}
	for _, mount := range mounts {
		enterMount(t, ledger, "race-a", mount)
	}
	verdicts := make([]impl.FinishVerdict, len(mounts))
	errs := make([]error, len(mounts))
	var wg sync.WaitGroup
	for i := range mounts {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			verdicts[idx], errs[idx] = ledger.Finish("race-a", mounts[idx], uint64(100+idx))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Finish(%q) failed: %v", mounts[i], err)
		}
	}
	for i, verdict := range verdicts {
		if !verdict.Accepted {
			t.Fatalf("mount %q = %+v, want it accepted", mounts[i], verdict)
		}
	}
	standing := ledger.Standing("race-a", 0)
	if len(standing) != len(mounts) {
		t.Fatalf("standing length = %d, want %d", len(standing), len(mounts))
	}
	seen := make(map[int]struct{}, len(standing))
	for i, entry := range standing {
		if entry.Rank != i+1 || entry.MountID != mounts[i] || entry.Millis != uint64(100+i) {
			t.Fatalf("standing[%d] = %+v, want mount %s at %d", i, entry, mounts[i], 100+i)
		}
		seen[entry.Rank] = struct{}{}
	}
	if len(seen) != len(mounts) {
		t.Fatalf("distinct ranks = %d, want %d", len(seen), len(mounts))
	}
	if stats := ledger.Stats(); stats.Finished != len(mounts) {
		t.Fatalf("finished count = %d, want %d", stats.Finished, len(mounts))
	}
}
