package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-achievement-reward-claim"
)

func achievementTestConfig() impl.Config {
	return impl.Config{
		MaxAchievements: 32,
		MaxTiers:        8,
		MaxClaims:       64,
		MaxPlayers:      32,
		CompactBatch:    4,
	}
}

func achievementThreeTiers() []impl.TierSeed {
	return []impl.TierSeed{
		{Level: 1, Threshold: 10, Reward: 100},
		{Level: 2, Threshold: 20, Reward: 200},
		{Level: 3, Threshold: 40, Reward: 400},
	}
}

func mustAddAchievement(t *testing.T, ledger *impl.AchievementRewardLedger, seed impl.AchievementSeed) impl.AchievementStamp {
	t.Helper()
	stamp, err := ledger.AddAchievement(seed)
	if err != nil {
		t.Fatalf("AddAchievement(%q) failed: %v", seed.AchievementID, err)
	}
	return stamp
}

func mustAddAchievementProgress(t *testing.T, ledger *impl.AchievementRewardLedger, playerID, achievementID string, delta int64) impl.ProgressStamp {
	t.Helper()
	stamp, err := ledger.AddProgress(playerID, achievementID, delta)
	if err != nil {
		t.Fatalf("AddProgress(%q, %q, %d) failed: %v", playerID, achievementID, delta, err)
	}
	return stamp
}

func TestAchievementConfigDefaultsAndInitialGeneration(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(impl.Config{})
	want := impl.Config{
		MaxAchievements: impl.DefaultMaxAchievements,
		MaxTiers:        impl.DefaultMaxTiers,
		MaxClaims:       impl.DefaultMaxClaims,
		MaxPlayers:      impl.DefaultMaxPlayers,
		CompactBatch:    impl.DefaultCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if err := ledger.Configure(achievementTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestAchievementConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	bad := achievementTestConfig()
	bad.MaxAchievements = 0
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero achievements) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = achievementTestConfig()
	bad.MaxTiers = impl.MaxTiersLimit + 1
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized tiers) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestAchievementConstructorClipsOutsideBounds(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(impl.Config{
		MaxAchievements: impl.MaxAchievementsLimit + 1,
		MaxTiers:        impl.MaxTiersLimit + 1,
		MaxClaims:       impl.MaxClaimsLimit + 1,
		MaxPlayers:      impl.MaxPlayersLimit + 1,
		CompactBatch:    impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		MaxAchievements: impl.MaxAchievementsLimit,
		MaxTiers:        impl.MaxTiersLimit,
		MaxClaims:       impl.MaxClaimsLimit,
		MaxPlayers:      impl.MaxPlayersLimit,
		CompactBatch:    impl.MaxCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := ledger.AddAchievement(impl.AchievementSeed{
		AchievementID: "ach-1",
		Tiers: []impl.TierSeed{
			{Level: 1, Threshold: 10, Reward: 100},
			{Level: 2, Threshold: 20, Reward: 200},
		},
	})
	if err != nil {
		t.Fatalf("AddAchievement() failed: %v", err)
	}
	wantStamp := impl.AchievementStamp{AchievementID: "ach-1", Tiers: 2, Claimed: 0, Players: 0}
	if stamp != wantStamp {
		t.Fatalf("AddAchievement() = %+v, want %+v", stamp, wantStamp)
	}
	stats := ledger.Stats()
	if stats.AchievementsAdded != 1 || stats.Achievements != 1 {
		t.Fatalf("stats = %+v, want one active achievement", stats)
	}
}

func TestAchievementTierIndex(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	stamp := mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})
	want := impl.AchievementStamp{AchievementID: "ach-1", Tiers: 3, Claimed: 0, Players: 0}
	if stamp != want {
		t.Fatalf("AddAchievement() = %+v, want %+v", stamp, want)
	}
	tier, err := ledger.TierAt("ach-1", 2)
	if err != nil {
		t.Fatalf("TierAt(2) failed: %v", err)
	}
	wantTier := impl.TierStamp{AchievementID: "ach-1", Level: 2, Threshold: 20, Reward: 200, Claims: 0}
	if tier != wantTier {
		t.Fatalf("TierAt(2) = %+v, want %+v", tier, wantTier)
	}
	tiers, err := ledger.TiersOf("ach-1", 2)
	if err != nil {
		t.Fatalf("TiersOf(2) failed: %v", err)
	}
	wantTiers := []impl.TierStamp{
		{AchievementID: "ach-1", Level: 1, Threshold: 10, Reward: 100, Claims: 0},
		{AchievementID: "ach-1", Level: 2, Threshold: 20, Reward: 200, Claims: 0},
	}
	if !reflect.DeepEqual(tiers, wantTiers) {
		t.Fatalf("TiersOf(2) = %+v, want %+v", tiers, wantTiers)
	}
	empty, err := ledger.TiersOf("ach-1", 0)
	if err != nil {
		t.Fatalf("TiersOf(0) failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("TiersOf(0) = %+v, want an empty list", empty)
	}
	if _, err := ledger.TierAt("ach-1", 4); !errors.Is(err, impl.ErrTierUnknown) {
		t.Fatalf("TierAt(4) = %v, want %v", err, impl.ErrTierUnknown)
	}
	if _, err := ledger.Status("ach-9"); !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("Status(unknown) = %v, want %v", err, impl.ErrAchievementUnknown)
	}
}

func TestAchievementAddProgressResolvesReachedTier(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})

	first := mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 25)
	wantFirst := impl.ProgressStamp{PlayerID: "player-1", AchievementID: "ach-1", Progress: 25, Reached: 2, Claimed: 0, Claimable: 2}
	if first != wantFirst {
		t.Fatalf("AddProgress(25) = %+v, want %+v", first, wantFirst)
	}
	second := mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 5)
	if second.Progress != 30 || second.Reached != 2 || second.Claimable != 2 {
		t.Fatalf("AddProgress(5) = %+v, want progress 30 at tier two", second)
	}
	third := mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 15)
	wantThird := impl.ProgressStamp{PlayerID: "player-1", AchievementID: "ach-1", Progress: 45, Reached: 3, Claimed: 0, Claimable: 3}
	if third != wantThird {
		t.Fatalf("AddProgress(15) = %+v, want %+v", third, wantThird)
	}
	progress, err := ledger.ProgressOf("player-1", "ach-1")
	if err != nil {
		t.Fatalf("ProgressOf() failed: %v", err)
	}
	if progress != wantThird {
		t.Fatalf("ProgressOf() = %+v, want %+v", progress, wantThird)
	}
	report, err := ledger.PlayerReport("player-1")
	if err != nil {
		t.Fatalf("PlayerReport() failed: %v", err)
	}
	wantReport := impl.PlayerStamp{PlayerID: "player-1", Achievements: 1, Claims: 0, Reward: 0}
	if report != wantReport {
		t.Fatalf("PlayerReport() = %+v, want %+v", report, wantReport)
	}
	if stats := ledger.Stats(); stats.ProgressAdded != 3 || stats.Players != 1 {
		t.Fatalf("stats = %+v, want three progress updates", stats)
	}
}

func TestAchievementClaimRewardGrantsOnce(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})
	mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 25)

	result, err := ledger.ClaimReward("player-1", "ach-1", 1)
	if err != nil {
		t.Fatalf("ClaimReward(1) failed: %v", err)
	}
	want := impl.ClaimResult{
		PlayerID:      "player-1",
		AchievementID: "ach-1",
		Level:         1,
		Reward:        100,
		Progress:      25,
		ClaimOrder:    1,
		Claims:        1,
		Generation:    1,
	}
	if result != want {
		t.Fatalf("ClaimReward(1) = %+v, want %+v", result, want)
	}
	record, err := ledger.ClaimOf("player-1", "ach-1", 1)
	if err != nil {
		t.Fatalf("ClaimOf() failed: %v", err)
	}
	wantRecord := impl.ClaimRecord{PlayerID: "player-1", AchievementID: "ach-1", Level: 1, Reward: 100, Order: 1}
	if record != wantRecord {
		t.Fatalf("ClaimOf() = %+v, want %+v", record, wantRecord)
	}
	tier, err := ledger.TierAt("ach-1", 1)
	if err != nil {
		t.Fatalf("TierAt(1) failed: %v", err)
	}
	if tier.Claims != 1 {
		t.Fatalf("TierAt(1).Claims = %d, want 1", tier.Claims)
	}
	status, err := ledger.Status("ach-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	wantStatus := impl.AchievementStamp{AchievementID: "ach-1", Tiers: 3, Claimed: 1, Players: 1}
	if status != wantStatus {
		t.Fatalf("Status() = %+v, want %+v", status, wantStatus)
	}
	report, err := ledger.PlayerReport("player-1")
	if err != nil {
		t.Fatalf("PlayerReport() failed: %v", err)
	}
	wantReport := impl.PlayerStamp{PlayerID: "player-1", Achievements: 1, Claims: 1, Reward: 100}
	if report != wantReport {
		t.Fatalf("PlayerReport() = %+v, want %+v", report, wantReport)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 1); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("ClaimReward(repeated) = %v, want %v", err, impl.ErrAlreadyClaimed)
	}
	second, err := ledger.ClaimReward("player-1", "ach-1", 2)
	if err != nil {
		t.Fatalf("ClaimReward(2) failed: %v", err)
	}
	if second.Reward != 200 || second.ClaimOrder != 2 || second.Claims != 2 {
		t.Fatalf("ClaimReward(2) = %+v, want the second claim", second)
	}
	status, err = ledger.Status("ach-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	wantStatus = impl.AchievementStamp{AchievementID: "ach-1", Tiers: 3, Claimed: 2, Players: 1}
	if status != wantStatus {
		t.Fatalf("Status() = %+v, want %+v", status, wantStatus)
	}
	if stats := ledger.Stats(); stats.Claimed != 2 || stats.Claims != 2 {
		t.Fatalf("stats = %+v, want two claims", stats)
	}
}

func TestAchievementClaimRewardBatchAllOrNothing(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})
	mustAddAchievement(t, ledger, impl.AchievementSeed{
		AchievementID: "ach-2",
		Tiers:         []impl.TierSeed{{Level: 1, Threshold: 10, Reward: 50}},
	})
	mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 45)
	mustAddAchievementProgress(t, ledger, "player-1", "ach-2", 5)

	rejected, err := ledger.ClaimRewardBatch([]impl.ClaimSeed{
		{PlayerID: "player-1", AchievementID: "ach-1", Level: 1},
		{PlayerID: "player-1", AchievementID: "ach-1", Level: 2},
		{PlayerID: "player-1", AchievementID: "ach-2", Level: 1},
	})
	if !errors.Is(err, impl.ErrTierLocked) {
		t.Fatalf("ClaimRewardBatch(locked) = %v, want %v", err, impl.ErrTierLocked)
	}
	if rejected.Claimed != 0 || rejected.Reward != 0 {
		t.Fatalf("ClaimRewardBatch(locked) = %+v, want nothing claimed", rejected)
	}
	if _, err := ledger.ClaimOf("player-1", "ach-1", 1); !errors.Is(err, impl.ErrClaimUnknown) {
		t.Fatalf("ClaimOf(ach-1,1) = %v, want %v after the rejected batch", err, impl.ErrClaimUnknown)
	}

	batch, err := ledger.ClaimRewardBatch([]impl.ClaimSeed{
		{PlayerID: "player-1", AchievementID: "ach-1", Level: 1},
		{PlayerID: "player-1", AchievementID: "ach-1", Level: 2},
	})
	if err != nil {
		t.Fatalf("ClaimRewardBatch() failed: %v", err)
	}
	if batch.Claimed != 2 || batch.Reward != 300 || batch.Generation != 1 {
		t.Fatalf("ClaimRewardBatch() = %+v, want two claims worth 300", batch)
	}
	first, err := ledger.ClaimOf("player-1", "ach-1", 1)
	if err != nil {
		t.Fatalf("ClaimOf(1) failed: %v", err)
	}
	second, err := ledger.ClaimOf("player-1", "ach-1", 2)
	if err != nil {
		t.Fatalf("ClaimOf(2) failed: %v", err)
	}
	if first.Order != 1 || second.Order != 2 {
		t.Fatalf("orders = %d/%d, want 1/2", first.Order, second.Order)
	}
	if _, err := ledger.ClaimOf("player-1", "ach-2", 1); !errors.Is(err, impl.ErrClaimUnknown) {
		t.Fatalf("ClaimOf(ach-2,1) = %v, want %v", err, impl.ErrClaimUnknown)
	}
	if stats := ledger.Stats(); stats.Claimed != 2 || stats.Claims != 2 {
		t.Fatalf("stats = %+v, want two claims", stats)
	}
}

func TestAchievementClaimableTiersFollowClaims(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})
	mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 45)

	claimable, err := ledger.ClaimableTiers("player-1", "ach-1", 10)
	if err != nil {
		t.Fatalf("ClaimableTiers() failed: %v", err)
	}
	wantLevels := []int{1, 2, 3}
	if got := achievementLevels(claimable); !reflect.DeepEqual(got, wantLevels) {
		t.Fatalf("ClaimableTiers() levels = %v, want %v", got, wantLevels)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 2); err != nil {
		t.Fatalf("ClaimReward(2) failed: %v", err)
	}
	claimable, err = ledger.ClaimableTiers("player-1", "ach-1", 10)
	if err != nil {
		t.Fatalf("ClaimableTiers() failed: %v", err)
	}
	wantLevels = []int{1, 3}
	if got := achievementLevels(claimable); !reflect.DeepEqual(got, wantLevels) {
		t.Fatalf("ClaimableTiers() levels = %v, want %v", got, wantLevels)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 3); err != nil {
		t.Fatalf("ClaimReward(3) failed: %v", err)
	}
	claimable, err = ledger.ClaimableTiers("player-1", "ach-1", 10)
	if err != nil {
		t.Fatalf("ClaimableTiers() failed: %v", err)
	}
	wantLevels = []int{1}
	if got := achievementLevels(claimable); !reflect.DeepEqual(got, wantLevels) {
		t.Fatalf("ClaimableTiers() levels = %v, want %v", got, wantLevels)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 1); err != nil {
		t.Fatalf("ClaimReward(1) failed: %v", err)
	}
	claimable, err = ledger.ClaimableTiers("player-1", "ach-1", 10)
	if err != nil {
		t.Fatalf("ClaimableTiers() failed: %v", err)
	}
	if len(claimable) != 0 {
		t.Fatalf("ClaimableTiers() = %+v, want an empty list", claimable)
	}
	progress, err := ledger.ProgressOf("player-1", "ach-1")
	if err != nil {
		t.Fatalf("ProgressOf() failed: %v", err)
	}
	if progress.Claimed != 3 || progress.Claimable != 0 || progress.Reached != 3 {
		t.Fatalf("progress = %+v, want all three tiers claimed", progress)
	}
}

func TestAchievementAddProgressRejectsInvalidInput(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})

	if _, err := ledger.AddProgress("", "ach-1", 1); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("AddProgress(empty player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := ledger.AddProgress("player-1", "ach-9", 1); !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("AddProgress(unknown achievement) = %v, want %v", err, impl.ErrAchievementUnknown)
	}
	if _, err := ledger.AddProgress("player-1", "ach-1", 0); !errors.Is(err, impl.ErrInvalidDelta) {
		t.Fatalf("AddProgress(zero delta) = %v, want %v", err, impl.ErrInvalidDelta)
	}
	stats := ledger.Stats()
	if stats.ProgressAdded != 0 || stats.ProgressRejects != 3 || stats.Players != 0 {
		t.Fatalf("stats = %+v, want three progress rejects", stats)
	}
}

func TestAchievementClaimRejectsWrongTiers(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})
	mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 10)

	if _, err := ledger.ClaimReward("player-1", "ach-1", 0); !errors.Is(err, impl.ErrTierUnknown) {
		t.Fatalf("ClaimReward(level 0) = %v, want %v", err, impl.ErrTierUnknown)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 2); !errors.Is(err, impl.ErrTierLocked) {
		t.Fatalf("ClaimReward(locked) = %v, want %v", err, impl.ErrTierLocked)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-9", 1); !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("ClaimReward(unknown achievement) = %v, want %v", err, impl.ErrAchievementUnknown)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 1); err != nil {
		t.Fatalf("ClaimReward(1) failed: %v", err)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 1); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("ClaimReward(repeated) = %v, want %v", err, impl.ErrAlreadyClaimed)
	}
	stats := ledger.Stats()
	if stats.Claimed != 1 || stats.ClaimRejects != 4 {
		t.Fatalf("stats = %+v, want one claim and four rejects", stats)
	}
}

func TestAchievementAddRejectsBadLadders(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})

	if _, err := ledger.AddAchievement(impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()}); !errors.Is(err, impl.ErrAchievementExists) {
		t.Fatalf("AddAchievement(duplicate) = %v, want %v", err, impl.ErrAchievementExists)
	}
	if _, err := ledger.AddAchievement(impl.AchievementSeed{AchievementID: "BAD ID", Tiers: achievementThreeTiers()}); !errors.Is(err, impl.ErrInvalidAchievement) {
		t.Fatalf("AddAchievement(bad id) = %v, want %v", err, impl.ErrInvalidAchievement)
	}
	if _, err := ledger.AddAchievement(impl.AchievementSeed{AchievementID: "ach-2"}); !errors.Is(err, impl.ErrBadTier) {
		t.Fatalf("AddAchievement(no tiers) = %v, want %v", err, impl.ErrBadTier)
	}
	if _, err := ledger.AddAchievement(impl.AchievementSeed{
		AchievementID: "ach-2",
		Tiers: []impl.TierSeed{
			{Level: 1, Threshold: 10, Reward: 100},
			{Level: 3, Threshold: 20, Reward: 200},
		},
	}); !errors.Is(err, impl.ErrBadTier) {
		t.Fatalf("AddAchievement(skipped level) = %v, want %v", err, impl.ErrBadTier)
	}
	if _, err := ledger.AddAchievement(impl.AchievementSeed{
		AchievementID: "ach-2",
		Tiers: []impl.TierSeed{
			{Level: 1, Threshold: 20, Reward: 100},
			{Level: 2, Threshold: 10, Reward: 200},
		},
	}); !errors.Is(err, impl.ErrBadTier) {
		t.Fatalf("AddAchievement(descending thresholds) = %v, want %v", err, impl.ErrBadTier)
	}
	stats := ledger.Stats()
	if stats.AchievementsAdded != 1 || stats.AchievementRejects != 5 || stats.Achievements != 1 {
		t.Fatalf("stats = %+v, want one achievement and five rejects", stats)
	}
}

func TestAchievementCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := achievementTestConfig()
	cfg.MaxAchievements = 2
	ledger := impl.NewAchievementRewardLedger(cfg)
	oneTier := []impl.TierSeed{{Level: 1, Threshold: 10, Reward: 100}}
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: oneTier})
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-2", Tiers: oneTier})

	if _, err := ledger.AddAchievement(impl.AchievementSeed{AchievementID: "ach-3", Tiers: oneTier}); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("AddAchievement(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stamp, err := ledger.RetireAchievement("ach-1")
	if err != nil {
		t.Fatalf("RetireAchievement() failed: %v", err)
	}
	want := impl.AchievementStamp{AchievementID: "ach-1", Tiers: 1, Claimed: 0, Players: 0}
	if stamp != want {
		t.Fatalf("RetireAchievement() = %+v, want %+v", stamp, want)
	}
	if _, err := ledger.Status("ach-1"); !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("Status(retired) = %v, want %v", err, impl.ErrAchievementUnknown)
	}
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-3", Tiers: oneTier})
	if got := ledger.Capacity(); got != 2 {
		t.Fatalf("Capacity() = %d, want 2", got)
	}
	if count := ledger.AchievementCount(); count != 2 {
		t.Fatalf("AchievementCount() = %d, want 2", count)
	}
	if stats := ledger.Stats(); stats.Retires != 1 || stats.Achievements != 2 {
		t.Fatalf("stats = %+v, want one retirement and two achievements", stats)
	}
}

func TestAchievementClaimCapacityRejects(t *testing.T) {
	cfg := achievementTestConfig()
	cfg.MaxClaims = 2
	ledger := impl.NewAchievementRewardLedger(cfg)
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})
	mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 45)
	if _, err := ledger.ClaimReward("player-1", "ach-1", 1); err != nil {
		t.Fatalf("ClaimReward(1) failed: %v", err)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 2); err != nil {
		t.Fatalf("ClaimReward(2) failed: %v", err)
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 3); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("ClaimReward(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	claimable, err := ledger.ClaimableTiers("player-1", "ach-1", 10)
	if err != nil {
		t.Fatalf("ClaimableTiers() failed: %v", err)
	}
	if got := achievementLevels(claimable); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("ClaimableTiers() levels = %v, want [3]", got)
	}
	if _, err := ledger.ClaimOf("player-1", "ach-1", 3); !errors.Is(err, impl.ErrClaimUnknown) {
		t.Fatalf("ClaimOf(3) = %v, want %v", err, impl.ErrClaimUnknown)
	}
	if stats := ledger.Stats(); stats.Claimed != 2 || stats.ClaimRejects != 1 {
		t.Fatalf("stats = %+v, want two claims and one reject", stats)
	}
}

func TestAchievementSnapshotRestoreKeepsClaims(t *testing.T) {
	ledger := impl.NewAchievementRewardLedger(achievementTestConfig())
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: achievementThreeTiers()})
	mustAddAchievementProgress(t, ledger, "player-1", "ach-1", 45)
	if _, err := ledger.ClaimReward("player-1", "ach-1", 1); err != nil {
		t.Fatalf("ClaimReward(1) failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	if _, err := ledger.ClaimReward("player-1", "ach-1", 2); err != nil {
		t.Fatalf("ClaimReward(2) failed: %v", err)
	}
	mustAddAchievement(t, ledger, impl.AchievementSeed{
		AchievementID: "ach-2",
		Tiers:         []impl.TierSeed{{Level: 1, Threshold: 5, Reward: 50}},
	})

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	status, err := ledger.Status("ach-1")
	if err != nil {
		t.Fatalf("Status(ach-1) failed: %v", err)
	}
	wantStatus := impl.AchievementStamp{AchievementID: "ach-1", Tiers: 3, Claimed: 1, Players: 1}
	if status != wantStatus {
		t.Fatalf("status = %+v, want %+v", status, wantStatus)
	}
	if _, err := ledger.Status("ach-2"); !errors.Is(err, impl.ErrAchievementUnknown) {
		t.Fatalf("Status(ach-2) after restore = %v, want unknown", err)
	}
	record, err := ledger.ClaimOf("player-1", "ach-1", 1)
	if err != nil {
		t.Fatalf("ClaimOf(1) failed: %v", err)
	}
	if record.Order != 1 || record.Reward != 100 {
		t.Fatalf("record = %+v, want the restored claim", record)
	}
	claimable, err := ledger.ClaimableTiers("player-1", "ach-1", 10)
	if err != nil {
		t.Fatalf("ClaimableTiers() failed: %v", err)
	}
	if got := achievementLevels(claimable); !reflect.DeepEqual(got, []int{2, 3}) {
		t.Fatalf("ClaimableTiers() levels = %v, want [2 3]", got)
	}
	again, err := ledger.ClaimReward("player-1", "ach-1", 2)
	if err != nil {
		t.Fatalf("ClaimReward(2) after restore failed: %v", err)
	}
	if again.ClaimOrder != 2 || again.Claims != 2 {
		t.Fatalf("claim after restore = %+v, want the restored ledger to continue", again)
	}
	stats := ledger.Stats()
	if stats.Restores != 1 || stats.Claimed != 2 || stats.Claims != 2 {
		t.Fatalf("stats = %+v, want one restore and continued claims", stats)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if count := ledger.ClaimCount(); count != 2 {
		t.Fatalf("ClaimCount() after broken restore = %d, want the previous state kept", count)
	}
}

func TestAchievementConcurrentDistinctClaims(t *testing.T) {
	cfg := achievementTestConfig()
	cfg.MaxClaims = 100
	cfg.MaxTiers = 32
	ledger := impl.NewAchievementRewardLedger(cfg)

	tiers := make([]impl.TierSeed, 32)
	for i := range tiers {
		tiers[i] = impl.TierSeed{Level: i + 1, Threshold: int64((i + 1) * 10), Reward: 10}
	}
	mustAddAchievement(t, ledger, impl.AchievementSeed{AchievementID: "ach-1", Tiers: tiers})

	const workers = 32
	for i := 0; i < workers; i++ {
		if _, err := ledger.AddProgress(fmt.Sprintf("player-%02d", i), "ach-1", 10); err != nil {
			t.Fatalf("AddProgress(player-%02d) failed: %v", i, err)
		}
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := ledger.ClaimReward(fmt.Sprintf("player-%02d", i), "ach-1", 1); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct claim failed: %v", err)
	}

	stats := ledger.Stats()
	if stats.Claimed != workers || stats.Claims != workers || stats.Players != workers {
		t.Fatalf("stats = %+v, want %d independent claims", stats, workers)
	}
	tier, err := ledger.TierAt("ach-1", 1)
	if err != nil {
		t.Fatalf("TierAt(1) failed: %v", err)
	}
	if tier.Claims != workers {
		t.Fatalf("TierAt(1).Claims = %d, want %d", tier.Claims, workers)
	}
	for i := 0; i < workers; i++ {
		report, err := ledger.PlayerReport(fmt.Sprintf("player-%02d", i))
		if err != nil {
			t.Fatalf("PlayerReport(player-%02d) failed: %v", i, err)
		}
		if report.Claims != 1 || report.Reward != 10 {
			t.Fatalf("report = %+v, want one claim worth 10", report)
		}
	}
}

func achievementLevels(tiers []impl.TierStamp) []int {
	levels := make([]int, len(tiers))
	for i, tier := range tiers {
		levels[i] = tier.Level
	}
	return levels
}
