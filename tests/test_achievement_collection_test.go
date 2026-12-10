package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-achievement-collection"
)

func collectionTestConfig() impl.Config {
	return impl.Config{
		MaxSeries:       8,
		MaxAchievements: 64,
		MaxPlayers:      32,
		MaxClaims:       32,
		CompactBatch:    4,
	}
}

func mustAddSeries(t *testing.T, collection *impl.AchievementCollection, seriesID string, achievementIDs []string, reward int64) impl.SeriesStamp {
	t.Helper()
	stamp, err := collection.AddSeries(impl.SeriesSeed{
		SeriesID:       seriesID,
		AchievementIDs: achievementIDs,
		Reward:         reward,
	})
	if err != nil {
		t.Fatalf("AddSeries(%q) failed: %v", seriesID, err)
	}
	return stamp
}

func mustUnlock(t *testing.T, collection *impl.AchievementCollection, playerID, achievementID string) impl.CollectionEntry {
	t.Helper()
	entry, err := collection.UnlockAchievement(playerID, achievementID)
	if err != nil {
		t.Fatalf("UnlockAchievement(%q, %q) failed: %v", playerID, achievementID, err)
	}
	return entry
}

func mustClaimSeries(t *testing.T, collection *impl.AchievementCollection, playerID, seriesID string) impl.ClaimStamp {
	t.Helper()
	stamp, err := collection.ClaimSeries(playerID, seriesID)
	if err != nil {
		t.Fatalf("ClaimSeries(%q, %q) failed: %v", playerID, seriesID, err)
	}
	return stamp
}

func TestCollectionConfigDefaultsAndInitialState(t *testing.T) {
	collection := impl.NewAchievementCollection(impl.Config{})
	want := impl.Config{
		MaxSeries:       impl.DefaultMaxSeries,
		MaxAchievements: impl.DefaultMaxAchievements,
		MaxPlayers:      impl.DefaultMaxPlayers,
		MaxClaims:       impl.DefaultMaxClaims,
		CompactBatch:    impl.DefaultCompactBatch,
	}
	if got := collection.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := collection.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh collection", got)
	}
	if got := collection.Capacity(); got != impl.DefaultMaxSeries {
		t.Fatalf("Capacity() = %d, want %d", got, impl.DefaultMaxSeries)
	}
	if err := collection.Configure(collectionTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestCollectionConfigureRejectsOutOfBounds(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	bad := collectionTestConfig()
	bad.MaxSeries = 0
	if err := collection.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero series) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = collectionTestConfig()
	bad.MaxAchievements = impl.MaxAchievementsLimit + 1
	if err := collection.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized achievements) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = collectionTestConfig()
	bad.MaxClaims = impl.MaxClaimsLimit + 1
	if err := collection.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized claims) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = collectionTestConfig()
	bad.CompactBatch = impl.MaxCompactBatch + 1
	if err := collection.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestCollectionConstructorClipsBounds(t *testing.T) {
	collection := impl.NewAchievementCollection(impl.Config{
		MaxSeries:       impl.MaxSeriesLimit + 1,
		MaxAchievements: impl.MaxAchievementsLimit + 1,
		MaxPlayers:      impl.MaxPlayersLimit + 1,
		MaxClaims:       impl.MaxClaimsLimit + 1,
		CompactBatch:    impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		MaxSeries:       impl.MaxSeriesLimit,
		MaxAchievements: impl.MaxAchievementsLimit,
		MaxPlayers:      impl.MaxPlayersLimit,
		MaxClaims:       impl.MaxClaimsLimit,
		CompactBatch:    impl.MaxCompactBatch,
	}
	if got := collection.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := collection.AddSeries(impl.SeriesSeed{
		SeriesID:       "series-1",
		AchievementIDs: []string{"ach-1"},
		Reward:         100,
	})
	if err != nil {
		t.Fatalf("AddSeries() failed: %v", err)
	}
	wantStamp := impl.SeriesStamp{SeriesID: "series-1", Achievements: 1, Reward: 100}
	if stamp != wantStamp {
		t.Fatalf("AddSeries() = %+v, want %+v", stamp, wantStamp)
	}
}

func TestCollectionAddSeriesAndReports(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	stamp := mustAddSeries(t, collection, "series-1", []string{"ach-1", "ach-2"}, 10)
	wantStamp := impl.SeriesStamp{SeriesID: "series-1", Achievements: 2, Reward: 10}
	if stamp != wantStamp {
		t.Fatalf("AddSeries(series-1) = %+v, want %+v", stamp, wantStamp)
	}
	owner, err := collection.SeriesOf("ach-1")
	if err != nil {
		t.Fatalf("SeriesOf(ach-1) failed: %v", err)
	}
	if owner != wantStamp {
		t.Fatalf("SeriesOf(ach-1) = %+v, want %+v", owner, wantStamp)
	}
	report, err := collection.SeriesReport("series-1")
	if err != nil {
		t.Fatalf("SeriesReport(series-1) failed: %v", err)
	}
	if report != wantStamp {
		t.Fatalf("SeriesReport(series-1) = %+v, want %+v", report, wantStamp)
	}
	if _, err := collection.AddSeries(impl.SeriesSeed{SeriesID: "series-1", AchievementIDs: []string{"ach-3"}, Reward: 5}); !errors.Is(err, impl.ErrSeriesExists) {
		t.Fatalf("AddSeries(duplicate series) = %v, want %v", err, impl.ErrSeriesExists)
	}
	if _, err := collection.AddSeries(impl.SeriesSeed{SeriesID: "series-2", AchievementIDs: []string{"ach-1"}, Reward: 5}); !errors.Is(err, impl.ErrAchievementExists) {
		t.Fatalf("AddSeries(duplicate achievement) = %v, want %v", err, impl.ErrAchievementExists)
	}
	if _, err := collection.AddSeries(impl.SeriesSeed{SeriesID: "series-2", AchievementIDs: nil, Reward: 5}); !errors.Is(err, impl.ErrBadSeries) {
		t.Fatalf("AddSeries(empty achievements) = %v, want %v", err, impl.ErrBadSeries)
	}
	if _, err := collection.AddSeries(impl.SeriesSeed{SeriesID: "series-2", AchievementIDs: []string{"ach-3", "ach-3"}, Reward: 5}); !errors.Is(err, impl.ErrBadSeries) {
		t.Fatalf("AddSeries(duplicate achievement inside series) = %v, want %v", err, impl.ErrBadSeries)
	}
	if _, err := collection.AddSeries(impl.SeriesSeed{SeriesID: "series-2", AchievementIDs: []string{"ach-3"}, Reward: 0}); !errors.Is(err, impl.ErrInvalidReward) {
		t.Fatalf("AddSeries(zero reward) = %v, want %v", err, impl.ErrInvalidReward)
	}
	stats := collection.Stats()
	if stats.SeriesAdded != 1 || stats.SeriesRejects != 5 || stats.Series != 1 || stats.Achievements != 2 {
		t.Fatalf("stats = %+v, want one series with two achievements and five rejects", stats)
	}
}

func TestCollectionAddSeriesBatchAllOrNothing(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	batch, err := collection.AddSeriesBatch([]impl.SeriesSeed{
		{SeriesID: "series-1", AchievementIDs: []string{"ach-1"}, Reward: 10},
		{SeriesID: "series-2", AchievementIDs: []string{"ach-2", "ach-3"}, Reward: 20},
	})
	if err != nil {
		t.Fatalf("AddSeriesBatch() failed: %v", err)
	}
	if batch.Created != 2 {
		t.Fatalf("AddSeriesBatch() = %+v, want two series", batch)
	}
	if got := collection.SeriesCount(); got != 2 {
		t.Fatalf("SeriesCount() = %d, want 2", got)
	}
	if got := collection.AchievementCount(); got != 3 {
		t.Fatalf("AchievementCount() = %d, want 3", got)
	}
	duplicate, err := collection.AddSeriesBatch([]impl.SeriesSeed{
		{SeriesID: "series-3", AchievementIDs: []string{"ach-4"}, Reward: 5},
		{SeriesID: "series-3", AchievementIDs: []string{"ach-5"}, Reward: 5},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("AddSeriesBatch(duplicate series) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Created != 0 {
		t.Fatalf("AddSeriesBatch(duplicate series) = %+v, want nothing created", duplicate)
	}
	repeated, err := collection.AddSeriesBatch([]impl.SeriesSeed{
		{SeriesID: "series-3", AchievementIDs: []string{"ach-4"}, Reward: 5},
		{SeriesID: "series-4", AchievementIDs: []string{"ach-4"}, Reward: 5},
	})
	if !errors.Is(err, impl.ErrAchievementExists) {
		t.Fatalf("AddSeriesBatch(duplicate achievement) = %v, want %v", err, impl.ErrAchievementExists)
	}
	if repeated.Created != 0 {
		t.Fatalf("AddSeriesBatch(duplicate achievement) = %+v, want nothing created", repeated)
	}
	if _, err := collection.SeriesReport("series-3"); !errors.Is(err, impl.ErrSeriesUnknown) {
		t.Fatalf("SeriesReport(series-3) = %v, want %v", err, impl.ErrSeriesUnknown)
	}
	if stats := collection.Stats(); stats.SeriesAdded != 2 || stats.SeriesRejects != 2 {
		t.Fatalf("stats = %+v, want two series and two rejected batches", stats)
	}
}

func TestCollectionUnlockAchievementProgress(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	mustAddSeries(t, collection, "series-1", []string{"ach-1", "ach-2", "ach-3"}, 10)

	first := mustUnlock(t, collection, "player-1", "ach-1")
	wantFirst := impl.CollectionEntry{AchievementID: "ach-1", SeriesID: "series-1", Sequence: 1}
	if first != wantFirst {
		t.Fatalf("UnlockAchievement(ach-1) = %+v, want %+v", first, wantFirst)
	}
	second := mustUnlock(t, collection, "player-1", "ach-2")
	if second.Sequence != 2 {
		t.Fatalf("UnlockAchievement(ach-2) = %+v, want the second unlock", second)
	}
	progress, err := collection.SeriesProgress("player-1", "series-1")
	if err != nil {
		t.Fatalf("SeriesProgress() failed: %v", err)
	}
	wantProgress := impl.ProgressStamp{
		PlayerID:  "player-1",
		SeriesID:  "series-1",
		Unlocked:  2,
		Total:     3,
		Claimable: false,
		Claimed:   false,
		Reward:    10,
	}
	if progress != wantProgress {
		t.Fatalf("SeriesProgress() = %+v, want %+v", progress, wantProgress)
	}
	entries, err := collection.CollectionOf("player-1", 10)
	if err != nil {
		t.Fatalf("CollectionOf() failed: %v", err)
	}
	if !reflect.DeepEqual(entries, []impl.CollectionEntry{first, second}) {
		t.Fatalf("CollectionOf() = %+v, want %+v", entries, []impl.CollectionEntry{first, second})
	}
	report, err := collection.PlayerReport("player-1")
	if err != nil {
		t.Fatalf("PlayerReport() failed: %v", err)
	}
	wantReport := impl.PlayerStamp{PlayerID: "player-1", Unlocked: 2, Series: 1}
	if report != wantReport {
		t.Fatalf("PlayerReport() = %+v, want %+v", report, wantReport)
	}
	if _, err := collection.UnlockAchievement("player-1", "ach-1"); !errors.Is(err, impl.ErrAlreadyUnlocked) {
		t.Fatalf("UnlockAchievement(duplicate) = %v, want %v", err, impl.ErrAlreadyUnlocked)
	}
	stats := collection.Stats()
	if stats.Unlocked != 2 || stats.UnlockRejects != 1 || stats.Players != 1 {
		t.Fatalf("stats = %+v, want two unlocks and one reject", stats)
	}
}

func TestCollectionUnlockBatchAndCollectionList(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	mustAddSeries(t, collection, "series-1", []string{"ach-1", "ach-2"}, 10)
	mustAddSeries(t, collection, "series-2", []string{"ach-3"}, 20)

	batch, err := collection.UnlockAchievementBatch([]impl.UnlockSeed{
		{PlayerID: "player-1", AchievementID: "ach-1"},
		{PlayerID: "player-2", AchievementID: "ach-3"},
		{PlayerID: "player-1", AchievementID: "ach-2"},
	})
	if err != nil {
		t.Fatalf("UnlockAchievementBatch() failed: %v", err)
	}
	if batch.Unlocked != 3 || batch.Generation != 1 {
		t.Fatalf("UnlockAchievementBatch() = %+v, want three unlocks", batch)
	}
	first, err := collection.CollectionOf("player-1", 10)
	if err != nil {
		t.Fatalf("CollectionOf(player-1) failed: %v", err)
	}
	wantFirst := []impl.CollectionEntry{
		{AchievementID: "ach-1", SeriesID: "series-1", Sequence: 1},
		{AchievementID: "ach-2", SeriesID: "series-1", Sequence: 3},
	}
	if !reflect.DeepEqual(first, wantFirst) {
		t.Fatalf("CollectionOf(player-1) = %+v, want %+v", first, wantFirst)
	}
	second, err := collection.CollectionOf("player-2", 10)
	if err != nil {
		t.Fatalf("CollectionOf(player-2) failed: %v", err)
	}
	wantSecond := []impl.CollectionEntry{{AchievementID: "ach-3", SeriesID: "series-2", Sequence: 2}}
	if !reflect.DeepEqual(second, wantSecond) {
		t.Fatalf("CollectionOf(player-2) = %+v, want %+v", second, wantSecond)
	}
	duplicate, err := collection.UnlockAchievementBatch([]impl.UnlockSeed{
		{PlayerID: "player-1", AchievementID: "ach-1"},
		{PlayerID: "player-1", AchievementID: "ach-1"},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("UnlockAchievementBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Unlocked != 0 {
		t.Fatalf("UnlockAchievementBatch(duplicate) = %+v, want nothing unlocked", duplicate)
	}
	unknown, err := collection.UnlockAchievementBatch([]impl.UnlockSeed{
		{PlayerID: "player-1", AchievementID: "ach-9"},
	})
	if !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("UnlockAchievementBatch(unknown) = %v, want %v", err, impl.ErrAchievementUnknown)
	}
	if unknown.Unlocked != 0 {
		t.Fatalf("UnlockAchievementBatch(unknown) = %+v, want nothing unlocked", unknown)
	}
	if stats := collection.Stats(); stats.Unlocked != 3 || stats.UnlockRejects != 2 || stats.Players != 2 {
		t.Fatalf("stats = %+v, want three unlocks and two rejected batches", stats)
	}
}

func TestCollectionClaimSeriesOnce(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	mustAddSeries(t, collection, "series-1", []string{"ach-1", "ach-2"}, 10)
	mustUnlock(t, collection, "player-1", "ach-1")
	mustUnlock(t, collection, "player-1", "ach-2")

	claim := mustClaimSeries(t, collection, "player-1", "series-1")
	wantClaim := impl.ClaimStamp{PlayerID: "player-1", SeriesID: "series-1", Reward: 10, Sequence: 1, Generation: 1}
	if claim != wantClaim {
		t.Fatalf("ClaimSeries() = %+v, want %+v", claim, wantClaim)
	}
	progress, err := collection.SeriesProgress("player-1", "series-1")
	if err != nil {
		t.Fatalf("SeriesProgress() failed: %v", err)
	}
	wantProgress := impl.ProgressStamp{
		PlayerID:  "player-1",
		SeriesID:  "series-1",
		Unlocked:  2,
		Total:     2,
		Claimable: false,
		Claimed:   true,
		Reward:    10,
	}
	if progress != wantProgress {
		t.Fatalf("SeriesProgress() = %+v, want %+v", progress, wantProgress)
	}
	claims, err := collection.ClaimedSeries("player-1", 10)
	if err != nil {
		t.Fatalf("ClaimedSeries() failed: %v", err)
	}
	if !reflect.DeepEqual(claims, []impl.ClaimStamp{wantClaim}) {
		t.Fatalf("ClaimedSeries() = %+v, want %+v", claims, []impl.ClaimStamp{wantClaim})
	}
	if _, err := collection.ClaimSeries("player-1", "series-1"); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("ClaimSeries(again) = %v, want %v", err, impl.ErrAlreadyClaimed)
	}
	report, err := collection.PlayerReport("player-1")
	if err != nil {
		t.Fatalf("PlayerReport() failed: %v", err)
	}
	wantReport := impl.PlayerStamp{PlayerID: "player-1", Unlocked: 2, Series: 1, Claims: 1}
	if report != wantReport {
		t.Fatalf("PlayerReport() = %+v, want %+v", report, wantReport)
	}
	stats := collection.Stats()
	if stats.Claimed != 1 || stats.ClaimRejects != 1 || stats.Claims != 1 {
		t.Fatalf("stats = %+v, want one claim and one reject", stats)
	}
}

func TestCollectionUnlockRejectsInvalidAndUnknown(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	mustAddSeries(t, collection, "series-1", []string{"ach-1"}, 10)
	mustAddSeries(t, collection, "series-2", []string{"ach-2"}, 20)
	if _, err := collection.RetireSeries("series-2"); err != nil {
		t.Fatalf("RetireSeries(series-2) failed: %v", err)
	}
	mustUnlock(t, collection, "player-1", "ach-1")

	if _, err := collection.UnlockAchievement("Bad Player", "ach-1"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("UnlockAchievement(bad player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := collection.UnlockAchievement("player-1", "bad id!"); !errors.Is(err, impl.ErrInvalidAchievement) {
		t.Fatalf("UnlockAchievement(bad achievement) = %v, want %v", err, impl.ErrInvalidAchievement)
	}
	if _, err := collection.UnlockAchievement("player-1", "ach-9"); !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("UnlockAchievement(unknown achievement) = %v, want %v", err, impl.ErrAchievementUnknown)
	}
	if _, err := collection.UnlockAchievement("player-1", "ach-2"); !errors.Is(err, impl.ErrSeriesRetired) {
		t.Fatalf("UnlockAchievement(retired series) = %v, want %v", err, impl.ErrSeriesRetired)
	}
	if _, err := collection.UnlockAchievement("player-1", "ach-1"); !errors.Is(err, impl.ErrAlreadyUnlocked) {
		t.Fatalf("UnlockAchievement(duplicate) = %v, want %v", err, impl.ErrAlreadyUnlocked)
	}
	stats := collection.Stats()
	if stats.Unlocked != 1 || stats.UnlockRejects != 5 || stats.Players != 1 {
		t.Fatalf("stats = %+v, want one unlock and five rejects", stats)
	}
}

func TestCollectionClaimRejectsIncompleteAndRepeated(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	mustAddSeries(t, collection, "series-1", []string{"ach-1", "ach-2"}, 10)
	mustAddSeries(t, collection, "series-2", []string{"ach-3"}, 20)
	mustAddSeries(t, collection, "series-3", []string{"ach-4"}, 30)
	mustUnlock(t, collection, "player-1", "ach-1")

	if _, err := collection.ClaimSeries("player-1", "series-1"); !errors.Is(err, impl.ErrSeriesIncomplete) {
		t.Fatalf("ClaimSeries(incomplete) = %v, want %v", err, impl.ErrSeriesIncomplete)
	}
	if _, err := collection.ClaimSeries("player-1", "series-9"); !errors.Is(err, impl.ErrSeriesUnknown) {
		t.Fatalf("ClaimSeries(unknown series) = %v, want %v", err, impl.ErrSeriesUnknown)
	}
	if _, err := collection.ClaimSeries("nobody", "series-1"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("ClaimSeries(unknown player) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	mustUnlock(t, collection, "player-1", "ach-3")
	mustClaimSeries(t, collection, "player-1", "series-2")
	if _, err := collection.ClaimSeries("player-1", "series-2"); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("ClaimSeries(repeated) = %v, want %v", err, impl.ErrAlreadyClaimed)
	}
	mustUnlock(t, collection, "player-1", "ach-4")
	if _, err := collection.RetireSeries("series-3"); err != nil {
		t.Fatalf("RetireSeries(series-3) failed: %v", err)
	}
	if _, err := collection.ClaimSeries("player-1", "series-3"); !errors.Is(err, impl.ErrSeriesRetired) {
		t.Fatalf("ClaimSeries(retired series) = %v, want %v", err, impl.ErrSeriesRetired)
	}
	stats := collection.Stats()
	if stats.Claimed != 1 || stats.ClaimRejects != 5 || stats.Claims != 1 {
		t.Fatalf("stats = %+v, want one claim and five rejects", stats)
	}
}

func TestCollectionQueriesRejectUnknownAndEmpty(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	mustAddSeries(t, collection, "series-1", []string{"ach-1"}, 10)
	mustUnlock(t, collection, "player-1", "ach-1")

	if _, err := collection.CollectionOf("nobody", 10); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("CollectionOf(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := collection.SeriesProgress("nobody", "series-1"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("SeriesProgress(unknown player) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := collection.SeriesProgress("player-1", "series-9"); !errors.Is(err, impl.ErrSeriesUnknown) {
		t.Fatalf("SeriesProgress(unknown series) = %v, want %v", err, impl.ErrSeriesUnknown)
	}
	if _, err := collection.PlayerReport("nobody"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerReport(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := collection.ClaimedSeries("nobody", 10); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("ClaimedSeries(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := collection.SeriesReport("series-9"); !errors.Is(err, impl.ErrSeriesUnknown) {
		t.Fatalf("SeriesReport(unknown) = %v, want %v", err, impl.ErrSeriesUnknown)
	}
	if _, err := collection.SeriesOf("ach-9"); !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("SeriesOf(unknown) = %v, want %v", err, impl.ErrAchievementUnknown)
	}
	entries, err := collection.CollectionOf("player-1", 0)
	if err != nil {
		t.Fatalf("CollectionOf(0) failed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("CollectionOf(0) = %+v, want an empty list", entries)
	}
	claims, err := collection.ClaimedSeries("player-1", 0)
	if err != nil {
		t.Fatalf("ClaimedSeries(0) failed: %v", err)
	}
	if len(claims) != 0 {
		t.Fatalf("ClaimedSeries(0) = %+v, want an empty list", claims)
	}
}

func TestCollectionSeriesCapacityAndRetireFrees(t *testing.T) {
	cfg := collectionTestConfig()
	cfg.MaxSeries = 2
	cfg.MaxAchievements = 4
	collection := impl.NewAchievementCollection(cfg)
	mustAddSeries(t, collection, "series-1", []string{"ach-1", "ach-2"}, 10)
	mustAddSeries(t, collection, "series-2", []string{"ach-3", "ach-4"}, 20)

	if _, err := collection.AddSeries(impl.SeriesSeed{SeriesID: "series-3", AchievementIDs: []string{"ach-5"}, Reward: 30}); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("AddSeries(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	retired, err := collection.RetireSeries("series-1")
	if err != nil {
		t.Fatalf("RetireSeries(series-1) failed: %v", err)
	}
	if retired.SeriesID != "series-1" || retired.Achievements != 2 {
		t.Fatalf("RetireSeries(series-1) = %+v, want the retired series row", retired)
	}
	report, err := collection.SeriesReport("series-1")
	if err != nil {
		t.Fatalf("SeriesReport(series-1) failed: %v", err)
	}
	if !report.Retired {
		t.Fatalf("SeriesReport(series-1) = %+v, want Retired true", report)
	}
	third := mustAddSeries(t, collection, "series-3", []string{"ach-5"}, 30)
	if third.SeriesID != "series-3" {
		t.Fatalf("AddSeries(series-3) = %+v, want the freed series slot", third)
	}
	if got := collection.SeriesCount(); got != 2 {
		t.Fatalf("SeriesCount() = %d, want 2", got)
	}
	if got := collection.AchievementCount(); got != 3 {
		t.Fatalf("AchievementCount() = %d, want 3 active achievements", got)
	}
	if got := collection.Capacity(); got != 2 {
		t.Fatalf("Capacity() = %d, want 2", got)
	}
	if _, err := collection.RetireSeries("series-1"); !errors.Is(err, impl.ErrSeriesRetired) {
		t.Fatalf("RetireSeries(again) = %v, want %v", err, impl.ErrSeriesRetired)
	}
	stats := collection.Stats()
	if stats.Retires != 1 || stats.SeriesRejects != 1 || stats.Series != 2 {
		t.Fatalf("stats = %+v, want one retirement and two active series", stats)
	}
}

func TestCollectionPlayerAndClaimCapacity(t *testing.T) {
	cfg := collectionTestConfig()
	cfg.MaxSeries = 4
	cfg.MaxAchievements = 8
	cfg.MaxPlayers = 2
	cfg.MaxClaims = 2
	collection := impl.NewAchievementCollection(cfg)
	mustAddSeries(t, collection, "series-1", []string{"ach-1"}, 10)
	mustAddSeries(t, collection, "series-2", []string{"ach-2"}, 20)
	mustAddSeries(t, collection, "series-3", []string{"ach-3"}, 30)
	mustAddSeries(t, collection, "series-4", []string{"ach-4"}, 40)
	mustUnlock(t, collection, "player-1", "ach-1")
	mustClaimSeries(t, collection, "player-1", "series-1")
	mustUnlock(t, collection, "player-2", "ach-2")
	mustClaimSeries(t, collection, "player-2", "series-2")

	if _, err := collection.UnlockAchievement("player-3", "ach-3"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("UnlockAchievement(over player capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	mustUnlock(t, collection, "player-1", "ach-3")
	if _, err := collection.ClaimSeries("player-1", "series-3"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("ClaimSeries(over claim capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stats := collection.Stats()
	if stats.Players != 2 || stats.Claims != 2 || stats.UnlockRejects != 1 || stats.ClaimRejects != 1 {
		t.Fatalf("stats = %+v, want two players, two claims and one reject each", stats)
	}
	if got := collection.PlayerCount(); got != 2 {
		t.Fatalf("PlayerCount() = %d, want 2", got)
	}
	if got := collection.ClaimCount(); got != 2 {
		t.Fatalf("ClaimCount() = %d, want 2", got)
	}
}

func TestCollectionSnapshotRestoreKeepsCollection(t *testing.T) {
	collection := impl.NewAchievementCollection(collectionTestConfig())
	mustAddSeries(t, collection, "series-1", []string{"ach-1"}, 10)
	mustAddSeries(t, collection, "series-2", []string{"ach-2"}, 20)
	mustUnlock(t, collection, "player-1", "ach-1")
	mustClaimSeries(t, collection, "player-1", "series-1")

	snapshot, err := collection.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustUnlock(t, collection, "player-2", "ach-2")
	mustClaimSeries(t, collection, "player-2", "series-2")
	if _, err := collection.RotateIndex(); err != nil {
		t.Fatalf("RotateIndex() failed: %v", err)
	}

	if err := collection.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := collection.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := collection.PlayerCount(); got != 1 {
		t.Fatalf("PlayerCount() after restore = %d, want 1", got)
	}
	if got := collection.ClaimCount(); got != 1 {
		t.Fatalf("ClaimCount() after restore = %d, want 1", got)
	}
	progress, err := collection.SeriesProgress("player-1", "series-1")
	if err != nil {
		t.Fatalf("SeriesProgress(series-1) failed: %v", err)
	}
	wantProgress := impl.ProgressStamp{PlayerID: "player-1", SeriesID: "series-1", Unlocked: 1, Total: 1, Claimed: true, Reward: 10}
	if progress != wantProgress {
		t.Fatalf("SeriesProgress(series-1) = %+v, want %+v", progress, wantProgress)
	}
	progress, err = collection.SeriesProgress("player-1", "series-2")
	if err != nil {
		t.Fatalf("SeriesProgress(series-2) failed: %v", err)
	}
	wantProgress = impl.ProgressStamp{PlayerID: "player-1", SeriesID: "series-2", Unlocked: 0, Total: 1, Reward: 20}
	if progress != wantProgress {
		t.Fatalf("SeriesProgress(series-2) = %+v, want %+v", progress, wantProgress)
	}
	if _, err := collection.PlayerReport("player-2"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerReport(player-2) after restore = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	entries, err := collection.CollectionOf("player-1", 10)
	if err != nil {
		t.Fatalf("CollectionOf(player-1) failed: %v", err)
	}
	wantEntries := []impl.CollectionEntry{{AchievementID: "ach-1", SeriesID: "series-1", Sequence: 1}}
	if !reflect.DeepEqual(entries, wantEntries) {
		t.Fatalf("CollectionOf(player-1) = %+v, want %+v", entries, wantEntries)
	}
	mustUnlock(t, collection, "player-1", "ach-2")
	continued := mustClaimSeries(t, collection, "player-1", "series-2")
	if continued.Sequence != 2 || continued.Reward != 20 {
		t.Fatalf("ClaimSeries(series-2) after restore = %+v, want the restored collection to continue", continued)
	}
	if stats := collection.Stats(); stats.Restores != 1 || stats.Claimed != 2 {
		t.Fatalf("stats = %+v, want one restore and continued claims", stats)
	}
	if err := collection.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := collection.Generation(); got != 1 {
		t.Fatalf("Generation() after broken restore = %d, want the previous state kept", got)
	}
	if _, err := collection.PlayerReport("player-2"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerReport(player-2) after broken restore = %v, want %v", err, impl.ErrPlayerUnknown)
	}
}

func TestCollectionConcurrentDistinctClaims(t *testing.T) {
	cfg := collectionTestConfig()
	cfg.MaxSeries = 32
	cfg.MaxAchievements = 32
	cfg.MaxPlayers = 32
	cfg.MaxClaims = 32
	collection := impl.NewAchievementCollection(cfg)

	const workers = 20
	for i := 0; i < workers; i++ {
		mustAddSeries(t, collection,
			fmt.Sprintf("series-%02d", i),
			[]string{fmt.Sprintf("ach-%02d", i)},
			int64(10+i),
		)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			playerID := fmt.Sprintf("player-%02d", i)
			seriesID := fmt.Sprintf("series-%02d", i)
			if _, err := collection.UnlockAchievement(playerID, fmt.Sprintf("ach-%02d", i)); err != nil {
				errs <- err
				return
			}
			if _, err := collection.ClaimSeries(playerID, seriesID); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct claim failed: %v", err)
	}

	stats := collection.Stats()
	if stats.Unlocked != workers || stats.Claimed != workers || stats.Claims != workers || stats.Players != workers {
		t.Fatalf("stats = %+v, want %d independent collections and claims", stats, workers)
	}
	if got := collection.ClaimCount(); got != workers {
		t.Fatalf("ClaimCount() = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		progress, err := collection.SeriesProgress(fmt.Sprintf("player-%02d", i), fmt.Sprintf("series-%02d", i))
		if err != nil {
			t.Fatalf("SeriesProgress(player-%02d) failed: %v", i, err)
		}
		if !progress.Claimed || progress.Claimable || progress.Unlocked != 1 || progress.Total != 1 {
			t.Fatalf("SeriesProgress(player-%02d) = %+v, want its own claimed series", i, progress)
		}
	}
}
