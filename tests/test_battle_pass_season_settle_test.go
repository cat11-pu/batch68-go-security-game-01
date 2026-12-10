package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-battle-pass-season-settle"
)

func testSettleConfig() impl.SeasonSettleConfig {
	return impl.SeasonSettleConfig{
		MaxSeasons:          4,
		MaxPlayersPerSeason: 16,
		MaxTiers:            8,
		MaxSeasonPoints:     500,
		MaxBackfillUnits:    200,
		MaxBatch:            4,
	}
}

func newSettleLedger(t *testing.T) *impl.SeasonSettleLedger {
	t.Helper()
	return impl.NewSeasonSettleLedger(testSettleConfig())
}

func registerSeason(t *testing.T, ledger *impl.SeasonSettleLedger, seasonID string, tiers ...impl.TierSpec) impl.Season {
	t.Helper()
	season, err := ledger.RegisterSeason(impl.SeasonRequest{SeasonID: seasonID, Tiers: tiers})
	if err != nil {
		t.Fatalf("RegisterSeason(%s, %d tiers): %v", seasonID, len(tiers), err)
	}
	return season
}

func awardPoints(t *testing.T, ledger *impl.SeasonSettleLedger, seasonID, playerID string, points int) impl.PlayerPoints {
	t.Helper()
	row, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: seasonID, PlayerID: playerID, Points: points})
	if err != nil {
		t.Fatalf("AwardPoints(%s, %s, %d): %v", seasonID, playerID, points, err)
	}
	return row
}

func settlePlayer(t *testing.T, ledger *impl.SeasonSettleLedger, seasonID, playerID string) impl.SettleReport {
	t.Helper()
	report, err := ledger.Settle(seasonID, playerID)
	if err != nil {
		t.Fatalf("Settle(%s, %s): %v", seasonID, playerID, err)
	}
	return report
}

func closeSeason(t *testing.T, ledger *impl.SeasonSettleLedger, seasonID string) impl.Season {
	t.Helper()
	season, err := ledger.CloseSeason(seasonID)
	if err != nil {
		t.Fatalf("CloseSeason(%s): %v", seasonID, err)
	}
	return season
}

func TestNewSeasonSettleLedgerReportsEmptyState(t *testing.T) {
	ledger := newSettleLedger(t)
	if got := ledger.Config(); got != testSettleConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSettleConfig())
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if got := ledger.SeasonCount(); got != 0 {
		t.Fatalf("SeasonCount() = %d, want 0", got)
	}
	if got := ledger.Seasons(3); len(got) != 0 {
		t.Fatalf("Seasons(3) = %+v, want no season", got)
	}
	if _, ok := ledger.Season("season-1"); ok {
		t.Fatal("Season(season-1) reported a season that was never registered")
	}
	if got := ledger.SeasonTiers("season-1"); len(got) != 0 {
		t.Fatalf("SeasonTiers(season-1) = %+v, want no tier", got)
	}
	if _, ok := ledger.Points("season-1", "player-1"); ok {
		t.Fatal("Points(season-1, player-1) reported a row that was never awarded")
	}
	if got := ledger.SeasonPoints("season-1", 3); len(got) != 0 {
		t.Fatalf("SeasonPoints(season-1, 3) = %+v, want no row", got)
	}
	if got := ledger.PointsCount("season-1"); got != 0 {
		t.Fatalf("PointsCount(season-1) = %d, want 0", got)
	}
	if got := ledger.SeasonPointsLeft("season-1"); got != 0 {
		t.Fatalf("SeasonPointsLeft(season-1) = %d, want 0 for an unknown season", got)
	}
	if _, ok := ledger.Settlement("season-1", "player-1"); ok {
		t.Fatal("Settlement(season-1, player-1) reported a settlement that was never written")
	}
	if got := ledger.SettledCount("season-1"); got != 0 {
		t.Fatalf("SettledCount(season-1) = %d, want 0", got)
	}
	if got := ledger.SettleTotal("season-1"); got != 0 {
		t.Fatalf("SettleTotal(season-1) = %d, want 0", got)
	}
	if _, ok := ledger.Backfill("season-1", "player-1"); ok {
		t.Fatal("Backfill(season-1, player-1) reported a grant that was never written")
	}
	if got := ledger.PendingBackfills("season-1", 3); len(got) != 0 {
		t.Fatalf("PendingBackfills(season-1, 3) = %+v, want no grant", got)
	}
	if got := ledger.PendingCount("season-1"); got != 0 {
		t.Fatalf("PendingCount(season-1) = %d, want 0", got)
	}
	if got := ledger.TierBackfills("season-1", 1, 3); len(got) != 0 {
		t.Fatalf("TierBackfills(season-1, 1, 3) = %+v, want no grant", got)
	}
	if got := ledger.TierBackfillCount("season-1", 1); got != 0 {
		t.Fatalf("TierBackfillCount(season-1, 1) = %d, want 0", got)
	}
	if got := ledger.BackfillCount("season-1"); got != 0 {
		t.Fatalf("BackfillCount(season-1) = %d, want 0", got)
	}
	if got := ledger.BackfillTotal("season-1"); got != 0 {
		t.Fatalf("BackfillTotal(season-1) = %d, want 0", got)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 0 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 0 for an unknown season", got)
	}
	stats := ledger.Stats()
	if stats.Seasons != 0 || stats.Players != 0 || stats.Awarded != 0 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if stats.Settled != 0 || stats.SettlePoints != 0 || stats.Backfills != 0 || stats.BackfillUnits != 0 {
		t.Fatalf("Stats() = %+v, want zero settlement counters", stats)
	}
	if stats.Issued != 0 || stats.IssuedUnits != 0 || stats.Reclaimed != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want zero queue and reclamation counters", stats)
	}
	if stats.Sequence != 0 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want sequence 0 at generation 1", stats)
	}
	season := registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 25, Units: 12},
	)
	want := impl.Season{SeasonID: "season-1", State: impl.SeasonOpen, TierCount: 2, Sequence: 1, Generation: 1}
	if season != want {
		t.Fatalf("RegisterSeason(season-1) = %+v, want %+v", season, want)
	}
}

func TestConfigureReplacesSeasonBounds(t *testing.T) {
	ledger := newSettleLedger(t)
	tight := impl.SeasonSettleConfig{
		MaxSeasons:          2,
		MaxPlayersPerSeason: 4,
		MaxTiers:            4,
		MaxSeasonPoints:     100,
		MaxBackfillUnits:    50,
		MaxBatch:            2,
	}
	if err := ledger.Configure(tight); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if got := ledger.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2 after reconfiguration", got)
	}
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 20, Units: 12},
	)
	registerSeason(t, ledger, "season-2", impl.TierSpec{Tier: 1, Points: 5, Units: 3})
	if _, err := ledger.RegisterSeason(impl.SeasonRequest{
		SeasonID: "season-3",
		Tiers:    []impl.TierSpec{{Tier: 1, Points: 5, Units: 3}},
	}); !errors.Is(err, impl.ErrSeasonLimit) {
		t.Fatalf("RegisterSeason past the configured seasons = %v, want ErrSeasonLimit", err)
	}
	awardPoints(t, ledger, "season-1", "player-1", 60)
	awardPoints(t, ledger, "season-1", "player-2", 40)
	if _, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: "season-1", PlayerID: "player-3", Points: 1}); !errors.Is(err, impl.ErrSeasonCap) {
		t.Fatalf("AwardPoints past the season cap = %v, want ErrSeasonCap", err)
	}
	closeSeason(t, ledger, "season-1")
	settlePlayer(t, ledger, "season-1", "player-1")
	settlePlayer(t, ledger, "season-1", "player-2")
	stats := ledger.Stats()
	if stats.Seasons != 2 || stats.Players != 2 || stats.Awarded != 100 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want two seasons and one hundred awarded points", stats)
	}
	if stats.Settled != 2 || stats.SettlePoints != 100 || stats.Backfills != 2 || stats.BackfillUnits != 24 {
		t.Fatalf("Stats() = %+v, want two settlements worth twenty-four units", stats)
	}
	if stats.Rejected != 2 || stats.Sequence != 7 || stats.Generation != 2 {
		t.Fatalf("Stats() = %+v, want two rejections at sequence 7 generation 2", stats)
	}
	season, ok := ledger.Season("season-1")
	if !ok {
		t.Fatal("Season(season-1) disappeared after settlement")
	}
	want := impl.Season{
		SeasonID: "season-1", State: impl.SeasonClosed, TierCount: 2, Players: 2,
		Awarded: 100, Redeemed: 0, Settled: 2, Backfilled: 24, Issued: 0, Reclaimed: 0,
		Sequence: 7, Generation: 2,
	}
	if season != want {
		t.Fatalf("Season(season-1) = %+v, want %+v", season, want)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newSettleLedger(t)
	base := ledger.Config()
	invalid := []impl.SeasonSettleConfig{
		{MaxSeasons: 0, MaxPlayersPerSeason: 16, MaxTiers: 8, MaxSeasonPoints: 500, MaxBackfillUnits: 200, MaxBatch: 4},
		{MaxSeasons: 4, MaxPlayersPerSeason: 0, MaxTiers: 8, MaxSeasonPoints: 500, MaxBackfillUnits: 200, MaxBatch: 4},
		{MaxSeasons: 4, MaxPlayersPerSeason: 16, MaxTiers: 0, MaxSeasonPoints: 500, MaxBackfillUnits: 200, MaxBatch: 4},
		{MaxSeasons: 4, MaxPlayersPerSeason: 16, MaxTiers: 201, MaxSeasonPoints: 500, MaxBackfillUnits: 200, MaxBatch: 4},
		{MaxSeasons: 4, MaxPlayersPerSeason: 16, MaxTiers: 8, MaxSeasonPoints: 0, MaxBackfillUnits: 200, MaxBatch: 4},
		{MaxSeasons: 4, MaxPlayersPerSeason: 16, MaxTiers: 8, MaxSeasonPoints: 500, MaxBackfillUnits: 0, MaxBatch: 4},
		{MaxSeasons: 4, MaxPlayersPerSeason: 16, MaxTiers: 8, MaxSeasonPoints: 500, MaxBackfillUnits: 200, MaxBatch: 0},
	}
	for i, cfg := range invalid {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("Configure(invalid %d) = %v, want ErrInvalidArgument", i, err)
		}
		if got := ledger.Config(); got != base {
			t.Fatalf("Config() after invalid %d = %+v, want the original bounds", i, got)
		}
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() after rejected bounds = %d, want 1", got)
	}
	stats := ledger.Stats()
	if stats.Generation != 1 || stats.Rejected != 7 || stats.Sequence != 0 {
		t.Fatalf("Stats() after rejected bounds = %+v, want seven rejections at generation 1", stats)
	}
}

func TestRegisterSeasonCreatesTierTable(t *testing.T) {
	ledger := newSettleLedger(t)
	tiers := []impl.TierSpec{
		{Tier: 1, Points: 10, Units: 5},
		{Tier: 2, Points: 25, Units: 12},
		{Tier: 3, Points: 50, Units: 30},
	}
	season := registerSeason(t, ledger, "season-1", tiers...)
	want := impl.Season{SeasonID: "season-1", State: impl.SeasonOpen, TierCount: 3, Sequence: 1, Generation: 1}
	if season != want {
		t.Fatalf("RegisterSeason(season-1) = %+v, want %+v", season, want)
	}
	stored := ledger.SeasonTiers("season-1")
	if len(stored) != 3 {
		t.Fatalf("SeasonTiers(season-1) = %+v, want three tiers", stored)
	}
	for i, tier := range tiers {
		if stored[i] != tier {
			t.Fatalf("SeasonTiers(season-1)[%d] = %+v, want %+v", i, stored[i], tier)
		}
	}
	if got, ok := ledger.Season("season-1"); !ok || got != season {
		t.Fatalf("Season(season-1) = %+v/%v, want the registered season", got, ok)
	}
	if _, ok := ledger.Season("season-9"); ok {
		t.Fatal("Season(season-9) reported a season that was never registered")
	}
	second := registerSeason(t, ledger, "season-2", impl.TierSpec{Tier: 1, Points: 5, Units: 2})
	if second.Sequence != 2 || second.TierCount != 1 || second.State != impl.SeasonOpen {
		t.Fatalf("RegisterSeason(season-2) = %+v, want sequence 2 and one open tier", second)
	}
	if got := ledger.SeasonCount(); got != 2 {
		t.Fatalf("SeasonCount() = %d, want 2", got)
	}
	limited := ledger.Seasons(1)
	if len(limited) != 1 || limited[0].SeasonID != "season-1" {
		t.Fatalf("Seasons(1) = %+v, want only season-1", limited)
	}
	if got := ledger.Seasons(0); len(got) != 0 {
		t.Fatalf("Seasons(0) = %+v, want no season", got)
	}
	if got := ledger.Seasons(5); len(got) != 2 || got[0].SeasonID != "season-1" || got[1].SeasonID != "season-2" {
		t.Fatalf("Seasons(5) = %+v, want season-1 then season-2", got)
	}
	if _, err := ledger.RegisterSeason(impl.SeasonRequest{
		SeasonID: "season-1",
		Tiers:    []impl.TierSpec{{Tier: 1, Points: 10, Units: 5}},
	}); !errors.Is(err, impl.ErrSeasonExists) {
		t.Fatalf("duplicate RegisterSeason = %v, want ErrSeasonExists", err)
	}
	stats := ledger.Stats()
	if stats.Seasons != 2 || stats.Players != 0 || stats.Awarded != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two seasons and one rejection", stats)
	}
	if stats.Sequence != 2 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want sequence 2 at generation 1", stats)
	}
}

func TestRegisterSeasonRejectsDegenerateSpecs(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxSeasons = 2
	cfg.MaxTiers = 3
	ledger := impl.NewSeasonSettleLedger(cfg)
	bad := []impl.SeasonRequest{
		{SeasonID: "", Tiers: []impl.TierSpec{{Tier: 1, Points: 10, Units: 5}}},
		{SeasonID: "season-1", Tiers: nil},
		{SeasonID: "season-1", Tiers: []impl.TierSpec{{Tier: 0, Points: 10, Units: 5}}},
		{SeasonID: "season-1", Tiers: []impl.TierSpec{{Tier: 1, Points: 0, Units: 5}}},
		{SeasonID: "season-1", Tiers: []impl.TierSpec{{Tier: 1, Points: 10, Units: 0}}},
		{SeasonID: "season-1", Tiers: []impl.TierSpec{{Tier: 2, Points: 10, Units: 5}, {Tier: 1, Points: 20, Units: 6}}},
		{SeasonID: "season-1", Tiers: []impl.TierSpec{{Tier: 1, Points: 20, Units: 5}, {Tier: 2, Points: 20, Units: 6}}},
		{
			SeasonID: "season-1",
			Tiers: []impl.TierSpec{
				{Tier: 1, Points: 10, Units: 5},
				{Tier: 2, Points: 20, Units: 6},
				{Tier: 3, Points: 30, Units: 7},
				{Tier: 4, Points: 40, Units: 8},
			},
		},
	}
	for i, req := range bad {
		want := impl.ErrInvalidArgument
		if i == len(bad)-1 {
			want = impl.ErrTierLimit
		}
		if _, err := ledger.RegisterSeason(req); !errors.Is(err, want) {
			t.Fatalf("RegisterSeason(invalid %d) = %v, want %v", i, err, want)
		}
	}
	if got := ledger.SeasonCount(); got != 0 {
		t.Fatalf("SeasonCount() after rejected seasons = %d, want 0", got)
	}
	if got := ledger.Stats().Rejected; got != int64(len(bad)) {
		t.Fatalf("Stats().Rejected after rejected seasons = %d, want %d", got, len(bad))
	}
	registerSeason(t, ledger, "season-1", impl.TierSpec{Tier: 1, Points: 10, Units: 5})
	registerSeason(t, ledger, "season-2", impl.TierSpec{Tier: 1, Points: 10, Units: 5})
	if _, err := ledger.RegisterSeason(impl.SeasonRequest{
		SeasonID: "season-3",
		Tiers:    []impl.TierSpec{{Tier: 1, Points: 10, Units: 5}},
	}); !errors.Is(err, impl.ErrSeasonLimit) {
		t.Fatalf("RegisterSeason past the season capacity = %v, want ErrSeasonLimit", err)
	}
	stats := ledger.Stats()
	if stats.Seasons != 2 || stats.Rejected != int64(len(bad))+1 {
		t.Fatalf("Stats() = %+v, want two seasons and %d rejections", stats, len(bad)+1)
	}
}

func TestAwardPointsAccruesBalance(t *testing.T) {
	ledger := newSettleLedger(t)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 30, Units: 15},
	)
	first := awardPoints(t, ledger, "season-1", "player-1", 4)
	wantFirst := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-1", Accrued: 4, Redeemed: 0,
		Available: 4, SettledPoints: 0, Settled: false, Sequence: 2, Generation: 1,
	}
	if first != wantFirst {
		t.Fatalf("AwardPoints(player-1, 4) = %+v, want %+v", first, wantFirst)
	}
	second := awardPoints(t, ledger, "season-1", "player-1", 6)
	wantSecond := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-1", Accrued: 10, Redeemed: 0,
		Available: 10, SettledPoints: 0, Settled: false, Sequence: 3, Generation: 1,
	}
	if second != wantSecond {
		t.Fatalf("AwardPoints(player-1, 6) = %+v, want %+v", second, wantSecond)
	}
	awardPoints(t, ledger, "season-1", "player-2", 20)
	if got, ok := ledger.Points("season-1", "player-1"); !ok || got != second {
		t.Fatalf("Points(season-1, player-1) = %+v/%v, want the accrued row", got, ok)
	}
	list := ledger.SeasonPoints("season-1", 2)
	if len(list) != 2 || list[0] != second || list[1].PlayerID != "player-2" || list[1].Accrued != 20 {
		t.Fatalf("SeasonPoints(season-1, 2) = %+v, want player-1 then player-2", list)
	}
	limited := ledger.SeasonPoints("season-1", 1)
	if len(limited) != 1 || limited[0].PlayerID != "player-1" {
		t.Fatalf("SeasonPoints(season-1, 1) = %+v, want only player-1", limited)
	}
	if got := ledger.SeasonPoints("season-1", 0); len(got) != 0 {
		t.Fatalf("SeasonPoints(season-1, 0) = %+v, want no row", got)
	}
	if got := ledger.PointsCount("season-1"); got != 2 {
		t.Fatalf("PointsCount(season-1) = %d, want 2", got)
	}
	if got := ledger.SeasonPointsLeft("season-1"); got != 470 {
		t.Fatalf("SeasonPointsLeft(season-1) = %d, want 470", got)
	}
	season, ok := ledger.Season("season-1")
	if !ok || season.Players != 2 || season.Awarded != 30 || season.Sequence != 4 {
		t.Fatalf("Season(season-1) = %+v/%v, want two players with thirty points at sequence 4", season, ok)
	}
	if _, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: "season-1", PlayerID: "", Points: 5}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AwardPoints with an empty player = %v, want ErrInvalidArgument", err)
	}
	if _, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: "season-1", PlayerID: "player-3", Points: 0}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AwardPoints with zero points = %v, want ErrInvalidArgument", err)
	}
	if _, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: "season-1", PlayerID: "player-3", Points: -1}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AwardPoints with negative points = %v, want ErrInvalidArgument", err)
	}
	if _, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: "season-9", PlayerID: "player-3", Points: 5}); !errors.Is(err, impl.ErrSeasonMissing) {
		t.Fatalf("AwardPoints on an unknown season = %v, want ErrSeasonMissing", err)
	}
	stats := ledger.Stats()
	if stats.Seasons != 1 || stats.Players != 2 || stats.Awarded != 30 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want one season with thirty awarded points", stats)
	}
	if stats.Settled != 0 || stats.Backfills != 0 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want no settlement and four rejections", stats)
	}
	if stats.Sequence != 4 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want sequence 4 at generation 1", stats)
	}
}

func TestRedeemPointsReducesAvailable(t *testing.T) {
	ledger := newSettleLedger(t)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 30, Units: 15},
	)
	awardPoints(t, ledger, "season-1", "player-1", 100)
	first, err := ledger.RedeemPoints("season-1", "player-1", 40)
	if err != nil {
		t.Fatalf("RedeemPoints(player-1, 40): %v", err)
	}
	wantFirst := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-1", Accrued: 100, Redeemed: 40,
		Available: 60, SettledPoints: 0, Settled: false, Sequence: 3, Generation: 1,
	}
	if first != wantFirst {
		t.Fatalf("RedeemPoints(player-1, 40) = %+v, want %+v", first, wantFirst)
	}
	second, err := ledger.RedeemPoints("season-1", "player-1", 60)
	if err != nil {
		t.Fatalf("RedeemPoints(player-1, 60): %v", err)
	}
	wantSecond := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-1", Accrued: 100, Redeemed: 100,
		Available: 0, SettledPoints: 0, Settled: false, Sequence: 4, Generation: 1,
	}
	if second != wantSecond {
		t.Fatalf("RedeemPoints(player-1, 60) = %+v, want %+v", second, wantSecond)
	}
	if _, err := ledger.RedeemPoints("season-1", "player-1", 1); !errors.Is(err, impl.ErrInsufficientPoints) {
		t.Fatalf("RedeemPoints past the available balance = %v, want ErrInsufficientPoints", err)
	}
	awardPoints(t, ledger, "season-1", "player-2", 30)
	if _, err := ledger.RedeemPoints("season-1", "player-2", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RedeemPoints with zero points = %v, want ErrInvalidArgument", err)
	}
	if _, err := ledger.RedeemPoints("season-1", "player-2", -5); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RedeemPoints with negative points = %v, want ErrInvalidArgument", err)
	}
	if _, err := ledger.RedeemPoints("season-1", "ghost", 1); !errors.Is(err, impl.ErrNoPoints) {
		t.Fatalf("RedeemPoints of an unknown player = %v, want ErrNoPoints", err)
	}
	if _, err := ledger.RedeemPoints("season-1", "", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RedeemPoints with an empty player = %v, want ErrInvalidArgument", err)
	}
	closeSeason(t, ledger, "season-1")
	if _, err := ledger.RedeemPoints("season-1", "player-1", 1); !errors.Is(err, impl.ErrSeasonClosed) {
		t.Fatalf("RedeemPoints after the close = %v, want ErrSeasonClosed", err)
	}
	stats := ledger.Stats()
	if stats.Awarded != 130 || stats.Redeemed != 100 || stats.Players != 2 {
		t.Fatalf("Stats() = %+v, want one hundred thirty awarded and one hundred redeemed points", stats)
	}
	if stats.Rejected != 6 || stats.Sequence != 6 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want six rejections at sequence 6 generation 1", stats)
	}
}

func TestSettleConvertsPointsToBackfill(t *testing.T) {
	ledger := newSettleLedger(t)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 30, Units: 15},
		impl.TierSpec{Tier: 3, Points: 60, Units: 40},
	)
	awardPoints(t, ledger, "season-1", "player-1", 65)
	closeSeason(t, ledger, "season-1")
	report := settlePlayer(t, ledger, "season-1", "player-1")
	if report.SeasonID != "season-1" || report.PlayerID != "player-1" {
		t.Fatalf("Settle report = %+v, want season-1 and player-1", report)
	}
	if report.Tier != 3 || report.Points != 65 || report.Units != 40 {
		t.Fatalf("Settle report = %+v, want tier 3 with sixty-five points worth forty units", report)
	}
	if report.Compared < 1 || report.Compared > 8 {
		t.Fatalf("Settle().Compared = %d, want between 1 and 8", report.Compared)
	}
	if report.Sequence != 4 || report.Generation != 1 {
		t.Fatalf("Settle report = %+v, want sequence 4 at generation 1", report)
	}
	row, ok := ledger.Points("season-1", "player-1")
	wantRow := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-1", Accrued: 65, Redeemed: 0,
		Available: 0, SettledPoints: 65, Settled: true, Sequence: 4, Generation: 1,
	}
	if !ok || row != wantRow {
		t.Fatalf("Points(season-1, player-1) = %+v/%v, want a settled row", row, ok)
	}
	settlement, ok := ledger.Settlement("season-1", "player-1")
	wantSettlement := impl.Settlement{
		SeasonID: "season-1", PlayerID: "player-1", Tier: 3, Points: 65, Units: 40,
		Sequence: 4, Generation: 1,
	}
	if !ok || settlement != wantSettlement {
		t.Fatalf("Settlement(season-1, player-1) = %+v/%v, want the recorded settlement", settlement, ok)
	}
	season, ok := ledger.Season("season-1")
	if !ok || season.Settled != 1 || season.Backfilled != 40 || season.Issued != 0 || season.Sequence != 4 {
		t.Fatalf("Season(season-1) = %+v/%v, want one settlement worth forty units", season, ok)
	}
	if got := ledger.SettledCount("season-1"); got != 1 {
		t.Fatalf("SettledCount(season-1) = %d, want 1", got)
	}
	if got := ledger.SettleTotal("season-1"); got != 65 {
		t.Fatalf("SettleTotal(season-1) = %d, want 65", got)
	}
	backfill, ok := ledger.Backfill("season-1", "player-1")
	wantBackfill := impl.Backfill{
		SeasonID: "season-1", PlayerID: "player-1", Tier: 3, Units: 40,
		State: impl.BackfillPending, Sequence: 4, Generation: 1,
	}
	if !ok || backfill != wantBackfill {
		t.Fatalf("Backfill(season-1, player-1) = %+v/%v, want a pending grant", backfill, ok)
	}
	if got := ledger.BackfillCount("season-1"); got != 1 {
		t.Fatalf("BackfillCount(season-1) = %d, want 1", got)
	}
	if got := ledger.BackfillTotal("season-1"); got != 40 {
		t.Fatalf("BackfillTotal(season-1) = %d, want 40", got)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 160 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 160", got)
	}
	if got := ledger.PendingCount("season-1"); got != 1 {
		t.Fatalf("PendingCount(season-1) = %d, want 1", got)
	}
	pending := ledger.PendingBackfills("season-1", 5)
	if len(pending) != 1 || pending[0] != backfill {
		t.Fatalf("PendingBackfills(season-1, 5) = %+v, want the pending grant", pending)
	}
	tiered := ledger.TierBackfills("season-1", 3, 5)
	if len(tiered) != 1 || tiered[0] != backfill {
		t.Fatalf("TierBackfills(season-1, 3, 5) = %+v, want the tier three grant", tiered)
	}
	if got := ledger.TierBackfillCount("season-1", 3); got != 1 {
		t.Fatalf("TierBackfillCount(season-1, 3) = %d, want 1", got)
	}
	if got := ledger.TierBackfills("season-1", 2, 5); len(got) != 0 {
		t.Fatalf("TierBackfills(season-1, 2, 5) = %+v, want no grant", got)
	}
	issued, err := ledger.IssueBackfill("season-1", "player-1")
	if err != nil {
		t.Fatalf("IssueBackfill(season-1, player-1): %v", err)
	}
	wantIssued := wantBackfill
	wantIssued.State = impl.BackfillIssued
	if issued != wantIssued {
		t.Fatalf("IssueBackfill(season-1, player-1) = %+v, want %+v", issued, wantIssued)
	}
	if stored, ok := ledger.Backfill("season-1", "player-1"); !ok || stored != wantIssued {
		t.Fatalf("Backfill(season-1, player-1) after issue = %+v/%v, want an issued grant", stored, ok)
	}
	if got := ledger.PendingCount("season-1"); got != 0 {
		t.Fatalf("PendingCount(season-1) after issue = %d, want 0", got)
	}
	if got := ledger.PendingBackfills("season-1", 5); len(got) != 0 {
		t.Fatalf("PendingBackfills(season-1, 5) after issue = %+v, want no grant", got)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 160 {
		t.Fatalf("BackfillBudgetLeft(season-1) after issue = %d, want 160", got)
	}
	if _, err := ledger.IssueBackfill("season-1", "player-1"); !errors.Is(err, impl.ErrBackfillIssued) {
		t.Fatalf("repeated IssueBackfill = %v, want ErrBackfillIssued", err)
	}
	if _, err := ledger.IssueBackfill("season-1", "ghost"); !errors.Is(err, impl.ErrBackfillMissing) {
		t.Fatalf("IssueBackfill of an unknown grant = %v, want ErrBackfillMissing", err)
	}
	season, ok = ledger.Season("season-1")
	if !ok || season.Issued != 40 || season.Sequence != 5 {
		t.Fatalf("Season(season-1) after issue = %+v/%v, want forty issued units at sequence 5", season, ok)
	}
	stats := ledger.Stats()
	if stats.Seasons != 1 || stats.Players != 1 || stats.Awarded != 65 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want one season and one player with sixty-five points", stats)
	}
	if stats.Settled != 1 || stats.SettlePoints != 65 || stats.Backfills != 1 || stats.BackfillUnits != 40 {
		t.Fatalf("Stats() = %+v, want one settlement worth forty units", stats)
	}
	if stats.Issued != 1 || stats.IssuedUnits != 40 || stats.Rejected != 2 || stats.Sequence != 5 {
		t.Fatalf("Stats() = %+v, want one issue and two rejections at sequence 5", stats)
	}
}

func TestSettleRejectsUnsettleablePlayers(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxPlayersPerSeason = 8
	cfg.MaxBackfillUnits = 25
	ledger := impl.NewSeasonSettleLedger(cfg)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 30, Units: 15},
	)
	awardPoints(t, ledger, "season-1", "player-1", 5)
	awardPoints(t, ledger, "season-1", "player-2", 30)
	awardPoints(t, ledger, "season-1", "player-3", 10)
	awardPoints(t, ledger, "season-1", "player-4", 30)
	if _, err := ledger.Settle("season-1", "player-2"); !errors.Is(err, impl.ErrSeasonOpen) {
		t.Fatalf("Settle while the season is open = %v, want ErrSeasonOpen", err)
	}
	if _, err := ledger.Settle("season-1", "player-5"); !errors.Is(err, impl.ErrNoPoints) {
		t.Fatalf("Settle of an unknown player = %v, want ErrNoPoints", err)
	}
	if _, err := ledger.Settle("season-1", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Settle with an empty player = %v, want ErrInvalidArgument", err)
	}
	closeSeason(t, ledger, "season-1")
	if _, err := ledger.Settle("season-1", "player-1"); !errors.Is(err, impl.ErrTierBelow) {
		t.Fatalf("Settle below the first tier = %v, want ErrTierBelow", err)
	}
	first := settlePlayer(t, ledger, "season-1", "player-2")
	if first.Tier != 2 || first.Units != 15 || first.Sequence != 7 {
		t.Fatalf("Settle(player-2) = %+v, want tier 2 worth fifteen units at sequence 7", first)
	}
	if _, err := ledger.Settle("season-1", "player-4"); !errors.Is(err, impl.ErrBackfillBudget) {
		t.Fatalf("Settle past the backfill budget = %v, want ErrBackfillBudget", err)
	}
	second := settlePlayer(t, ledger, "season-1", "player-3")
	if second.Tier != 1 || second.Units != 5 || second.Sequence != 8 {
		t.Fatalf("Settle(player-3) = %+v, want tier 1 worth five units at sequence 8", second)
	}
	if _, err := ledger.Settle("season-1", "player-2"); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("repeated Settle = %v, want ErrAlreadySettled", err)
	}
	if _, err := ledger.IssueBackfill("season-1", "player-2"); err != nil {
		t.Fatalf("IssueBackfill(player-2): %v", err)
	}
	if _, err := ledger.IssueBackfill("season-1", "player-3"); err != nil {
		t.Fatalf("IssueBackfill(player-3): %v", err)
	}
	archive, err := ledger.ArchiveSeason("season-1")
	if err != nil {
		t.Fatalf("ArchiveSeason: %v", err)
	}
	wantArchive := impl.ArchiveReport{
		SeasonID: "season-1", State: impl.SeasonArchived, Settled: 2, Pending: 0, Generation: 1,
	}
	if archive != wantArchive {
		t.Fatalf("ArchiveSeason(season-1) = %+v, want %+v", archive, wantArchive)
	}
	if _, err := ledger.Settle("season-1", "player-1"); !errors.Is(err, impl.ErrSeasonArchived) {
		t.Fatalf("Settle after archive = %v, want ErrSeasonArchived", err)
	}
	stats := ledger.Stats()
	if stats.Players != 4 || stats.Awarded != 75 || stats.Settled != 2 || stats.SettlePoints != 40 {
		t.Fatalf("Stats() = %+v, want four players with two settlements worth forty-five points", stats)
	}
	if stats.Backfills != 2 || stats.BackfillUnits != 20 || stats.Issued != 2 || stats.IssuedUnits != 20 {
		t.Fatalf("Stats() = %+v, want two grants worth twenty units issued", stats)
	}
	if stats.Rejected != 7 || stats.Sequence != 11 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want seven rejections at sequence 11 generation 1", stats)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 5 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 5", got)
	}
	season, ok := ledger.Season("season-1")
	if !ok {
		t.Fatal("Season(season-1) disappeared after archive")
	}
	want := impl.Season{
		SeasonID: "season-1", State: impl.SeasonArchived, TierCount: 2, Players: 4,
		Awarded: 75, Redeemed: 0, Settled: 2, Backfilled: 20, Issued: 20, Reclaimed: 0,
		Sequence: 11, Generation: 1,
	}
	if season != want {
		t.Fatalf("Season(season-1) = %+v, want %+v", season, want)
	}
}

func TestSettleProbesTiersWithinComparisonCap(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxSeasons = 2
	cfg.MaxPlayersPerSeason = 8
	cfg.MaxTiers = 200
	cfg.MaxSeasonPoints = 2000
	cfg.MaxBackfillUnits = 500
	cfg.MaxBatch = 2
	ledger := impl.NewSeasonSettleLedger(cfg)
	tiers := make([]impl.TierSpec, 40)
	for i := range tiers {
		tiers[i] = impl.TierSpec{Tier: i + 1, Points: (i + 1) * 10, Units: (i + 1) * 2}
	}
	registerSeason(t, ledger, "season-1", tiers...)
	awardPoints(t, ledger, "season-1", "player-low", 10)
	awardPoints(t, ledger, "season-1", "player-mid", 205)
	awardPoints(t, ledger, "season-1", "player-exact", 210)
	awardPoints(t, ledger, "season-1", "player-top", 400)
	awardPoints(t, ledger, "season-1", "player-below", 9)
	closeSeason(t, ledger, "season-1")
	cases := []struct {
		player string
		tier   int
		points int
		units  int
	}{
		{"player-low", 1, 10, 2},
		{"player-mid", 20, 205, 40},
		{"player-exact", 21, 210, 42},
		{"player-top", 40, 400, 80},
	}
	for _, entry := range cases {
		report := settlePlayer(t, ledger, "season-1", entry.player)
		if report.Tier != entry.tier || report.Points != entry.points || report.Units != entry.units {
			t.Fatalf("Settle(%s) = %+v, want tier %d with %d points worth %d units",
				entry.player, report, entry.tier, entry.points, entry.units)
		}
		if report.Compared < 1 || report.Compared > 8 {
			t.Fatalf("Settle(%s).Compared = %d, want between 1 and 8", entry.player, report.Compared)
		}
	}
	if _, err := ledger.Settle("season-1", "player-below"); !errors.Is(err, impl.ErrTierBelow) {
		t.Fatalf("Settle below the first tier = %v, want ErrTierBelow", err)
	}
	if got := ledger.SettleTotal("season-1"); got != 825 {
		t.Fatalf("SettleTotal(season-1) = %d, want 825", got)
	}
	if got := ledger.BackfillTotal("season-1"); got != 164 {
		t.Fatalf("BackfillTotal(season-1) = %d, want 164", got)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 336 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 336", got)
	}
	season, ok := ledger.Season("season-1")
	if !ok || season.Backfilled != 164 || season.Settled != 4 || season.Sequence != 11 {
		t.Fatalf("Season(season-1) = %+v/%v, want four settlements worth 164 units at sequence 11", season, ok)
	}
	stats := ledger.Stats()
	if stats.Settled != 4 || stats.SettlePoints != 825 || stats.Backfills != 4 || stats.BackfillUnits != 164 {
		t.Fatalf("Stats() = %+v, want four settlements worth 164 units", stats)
	}
	if stats.Rejected != 1 || stats.Sequence != 11 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want one rejection at sequence 11 generation 1", stats)
	}
}

func TestSeasonPointCapSharedAcrossPlayers(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxSeasons = 2
	cfg.MaxPlayersPerSeason = 8
	cfg.MaxTiers = 4
	cfg.MaxSeasonPoints = 120
	cfg.MaxBackfillUnits = 100
	cfg.MaxBatch = 2
	ledger := impl.NewSeasonSettleLedger(cfg)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 50, Units: 20},
	)
	awardPoints(t, ledger, "season-1", "player-a", 60)
	awardPoints(t, ledger, "season-1", "player-b", 60)
	if _, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: "season-1", PlayerID: "player-c", Points: 1}); !errors.Is(err, impl.ErrSeasonCap) {
		t.Fatalf("AwardPoints past the shared cap = %v, want ErrSeasonCap", err)
	}
	if got := ledger.SeasonPointsLeft("season-1"); got != 0 {
		t.Fatalf("SeasonPointsLeft(season-1) = %d, want 0 after the cap was consumed", got)
	}
	if _, err := ledger.RedeemPoints("season-1", "player-a", 10); err != nil {
		t.Fatalf("RedeemPoints(player-a, 10): %v", err)
	}
	if got := ledger.SeasonPointsLeft("season-1"); got != 0 {
		t.Fatalf("SeasonPointsLeft(season-1) = %d, want the cap to stay consumed after a redemption", got)
	}
	if _, err := ledger.AwardPoints(impl.AwardRequest{SeasonID: "season-1", PlayerID: "player-c", Points: 1}); !errors.Is(err, impl.ErrSeasonCap) {
		t.Fatalf("AwardPoints past the consumed cap = %v, want ErrSeasonCap", err)
	}
	closeSeason(t, ledger, "season-1")
	first := settlePlayer(t, ledger, "season-1", "player-a")
	if first.Tier != 2 || first.Points != 50 || first.Units != 20 {
		t.Fatalf("Settle(player-a) = %+v, want the remaining fifty points at tier 2", first)
	}
	second := settlePlayer(t, ledger, "season-1", "player-b")
	if second.Tier != 2 || second.Points != 60 || second.Units != 20 {
		t.Fatalf("Settle(player-b) = %+v, want sixty points at tier 2", second)
	}
	stats := ledger.Stats()
	if stats.Awarded != 120 || stats.Redeemed != 10 || stats.Players != 2 {
		t.Fatalf("Stats() = %+v, want one hundred twenty awarded and ten redeemed points", stats)
	}
	if stats.Settled != 2 || stats.SettlePoints != 110 || stats.BackfillUnits != 40 {
		t.Fatalf("Stats() = %+v, want two settlements worth forty units", stats)
	}
	if stats.Rejected != 2 || stats.Sequence != 7 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want two rejections at sequence 7 generation 1", stats)
	}
	season, ok := ledger.Season("season-1")
	if !ok || season.Awarded != 120 || season.Redeemed != 10 || season.Players != 2 {
		t.Fatalf("Season(season-1) = %+v/%v, want two players with one hundred twenty awarded points", season, ok)
	}
	if season.Settled != 2 || season.Backfilled != 40 || season.Sequence != 7 {
		t.Fatalf("Season(season-1) = %+v, want two settlements worth forty units at sequence 7", season)
	}
}

func TestBackfillBudgetSharedAcrossSettles(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxSeasonPoints = 500
	cfg.MaxBackfillUnits = 50
	ledger := impl.NewSeasonSettleLedger(cfg)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 10},
		impl.TierSpec{Tier: 2, Points: 30, Units: 25},
	)
	awardPoints(t, ledger, "season-1", "player-1", 30)
	awardPoints(t, ledger, "season-1", "player-2", 30)
	awardPoints(t, ledger, "season-1", "player-3", 30)
	closeSeason(t, ledger, "season-1")
	settlePlayer(t, ledger, "season-1", "player-1")
	if got := ledger.BackfillBudgetLeft("season-1"); got != 25 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 25", got)
	}
	settlePlayer(t, ledger, "season-1", "player-2")
	if got := ledger.BackfillBudgetLeft("season-1"); got != 0 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 0", got)
	}
	if _, err := ledger.Settle("season-1", "player-3"); !errors.Is(err, impl.ErrBackfillBudget) {
		t.Fatalf("Settle past the shared budget = %v, want ErrBackfillBudget", err)
	}
	raised := cfg
	raised.MaxBackfillUnits = 120
	if err := ledger.Configure(raised); err != nil {
		t.Fatalf("Configure with a larger backfill budget: %v", err)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 70 {
		t.Fatalf("BackfillBudgetLeft(season-1) after the raise = %d, want 70", got)
	}
	batch, err := ledger.SettleBatch("season-1")
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	wantBatch := impl.BatchReport{Examined: 1, Settled: 1, Retained: 0, Units: 25, BudgetLeft: 45, Generation: 2}
	if batch != wantBatch {
		t.Fatalf("SettleBatch(season-1) = %+v, want %+v", batch, wantBatch)
	}
	stats := ledger.Stats()
	if stats.Settled != 3 || stats.SettlePoints != 90 || stats.Backfills != 3 || stats.BackfillUnits != 75 {
		t.Fatalf("Stats() = %+v, want three settlements worth seventy-five units", stats)
	}
	if stats.Batches != 1 || stats.Rejected != 1 || stats.Sequence != 8 || stats.Generation != 2 {
		t.Fatalf("Stats() = %+v, want one batch pass and one rejection at sequence 8 generation 2", stats)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 45 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 45", got)
	}
	season, ok := ledger.Season("season-1")
	if !ok || season.Backfilled != 75 || season.Sequence != 8 || season.Generation != 2 {
		t.Fatalf("Season(season-1) = %+v/%v, want seventy-five units at sequence 8 generation 2", season, ok)
	}
}

func TestArchiveAndReclaimSettledRecords(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxSeasons = 2
	cfg.MaxPlayersPerSeason = 8
	cfg.MaxTiers = 4
	cfg.MaxSeasonPoints = 300
	cfg.MaxBackfillUnits = 100
	cfg.MaxBatch = 2
	ledger := impl.NewSeasonSettleLedger(cfg)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 40, Units: 20},
	)
	awardPoints(t, ledger, "season-1", "player-1", 45)
	awardPoints(t, ledger, "season-1", "player-2", 12)
	awardPoints(t, ledger, "season-1", "player-3", 50)
	awardPoints(t, ledger, "season-1", "player-4", 5)
	if _, err := ledger.ArchiveSeason("season-1"); !errors.Is(err, impl.ErrSeasonOpen) {
		t.Fatalf("ArchiveSeason while the season is open = %v, want ErrSeasonOpen", err)
	}
	closeSeason(t, ledger, "season-1")
	if _, err := ledger.ReclaimSettled("season-1"); !errors.Is(err, impl.ErrSeasonClosed) {
		t.Fatalf("ReclaimSettled before the archive = %v, want ErrSeasonClosed", err)
	}
	settlePlayer(t, ledger, "season-1", "player-1")
	settlePlayer(t, ledger, "season-1", "player-2")
	settlePlayer(t, ledger, "season-1", "player-3")
	if _, err := ledger.Settle("season-1", "player-4"); !errors.Is(err, impl.ErrTierBelow) {
		t.Fatalf("Settle below the first tier = %v, want ErrTierBelow", err)
	}
	if _, err := ledger.ArchiveSeason("season-1"); !errors.Is(err, impl.ErrPendingBackfills) {
		t.Fatalf("ArchiveSeason with pending grants = %v, want ErrPendingBackfills", err)
	}
	for _, player := range []string{"player-1", "player-2", "player-3"} {
		if _, err := ledger.IssueBackfill("season-1", player); err != nil {
			t.Fatalf("IssueBackfill(%s): %v", player, err)
		}
	}
	archive, err := ledger.ArchiveSeason("season-1")
	if err != nil {
		t.Fatalf("ArchiveSeason: %v", err)
	}
	wantArchive := impl.ArchiveReport{
		SeasonID: "season-1", State: impl.SeasonArchived, Settled: 3, Pending: 0, Generation: 1,
	}
	if archive != wantArchive {
		t.Fatalf("ArchiveSeason(season-1) = %+v, want %+v", archive, wantArchive)
	}
	if _, err := ledger.Settle("season-1", "player-4"); !errors.Is(err, impl.ErrSeasonArchived) {
		t.Fatalf("Settle after archive = %v, want ErrSeasonArchived", err)
	}
	first, err := ledger.ReclaimSettled("season-1")
	if err != nil {
		t.Fatalf("ReclaimSettled: %v", err)
	}
	wantFirst := impl.ReclaimReport{SeasonID: "season-1", Reclaimed: 3, Remaining: 1, Generation: 1}
	if first != wantFirst {
		t.Fatalf("ReclaimSettled(season-1) = %+v, want %+v", first, wantFirst)
	}
	second, err := ledger.ReclaimSettled("season-1")
	if err != nil {
		t.Fatalf("repeated ReclaimSettled: %v", err)
	}
	wantSecond := impl.ReclaimReport{SeasonID: "season-1", Reclaimed: 0, Remaining: 1, Generation: 1}
	if second != wantSecond {
		t.Fatalf("repeated ReclaimSettled(season-1) = %+v, want %+v", second, wantSecond)
	}
	if _, ok := ledger.Points("season-1", "player-1"); ok {
		t.Fatal("Points(season-1, player-1) still reports a reclaimed row")
	}
	remaining, ok := ledger.Points("season-1", "player-4")
	wantRemaining := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-4", Accrued: 5, Redeemed: 0,
		Available: 5, SettledPoints: 0, Settled: false, Sequence: 5, Generation: 1,
	}
	if !ok || remaining != wantRemaining {
		t.Fatalf("Points(season-1, player-4) = %+v/%v, want the unsettled row", remaining, ok)
	}
	live := ledger.SeasonPoints("season-1", 5)
	if len(live) != 1 || live[0].PlayerID != "player-4" {
		t.Fatalf("SeasonPoints(season-1, 5) = %+v, want only player-4", live)
	}
	if got := ledger.PointsCount("season-1"); got != 1 {
		t.Fatalf("PointsCount(season-1) = %d, want 1", got)
	}
	if _, ok := ledger.Settlement("season-1", "player-1"); !ok {
		t.Fatal("Settlement(season-1, player-1) disappeared after reclamation")
	}
	if got, ok := ledger.Backfill("season-1", "player-1"); !ok || got.State != impl.BackfillIssued {
		t.Fatalf("Backfill(season-1, player-1) after reclamation = %+v/%v, want an issued grant", got, ok)
	}
	if got := ledger.SettleTotal("season-1"); got != 107 {
		t.Fatalf("SettleTotal(season-1) = %d, want 107", got)
	}
	if got := ledger.BackfillTotal("season-1"); got != 45 {
		t.Fatalf("BackfillTotal(season-1) = %d, want 45", got)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 55 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 55", got)
	}
	if got := ledger.PendingCount("season-1"); got != 0 {
		t.Fatalf("PendingCount(season-1) = %d, want 0", got)
	}
	if _, err := ledger.ArchiveSeason("season-1"); !errors.Is(err, impl.ErrSeasonArchived) {
		t.Fatalf("repeated ArchiveSeason = %v, want ErrSeasonArchived", err)
	}
	stats := ledger.Stats()
	if stats.Seasons != 1 || stats.Players != 1 || stats.Awarded != 112 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want one live player and 112 awarded points", stats)
	}
	if stats.Settled != 3 || stats.SettlePoints != 107 || stats.Backfills != 3 || stats.BackfillUnits != 45 {
		t.Fatalf("Stats() = %+v, want three settlements worth forty-five units", stats)
	}
	if stats.Issued != 3 || stats.IssuedUnits != 45 || stats.Reclaimed != 3 {
		t.Fatalf("Stats() = %+v, want three issued grants and three reclaimed rows", stats)
	}
	if stats.Rejected != 6 || stats.Sequence != 15 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want six rejections at sequence 15 generation 1", stats)
	}
	season, ok := ledger.Season("season-1")
	if !ok {
		t.Fatal("Season(season-1) disappeared after reclamation")
	}
	wantSeason := impl.Season{
		SeasonID: "season-1", State: impl.SeasonArchived, TierCount: 2, Players: 1,
		Awarded: 112, Redeemed: 0, Settled: 3, Backfilled: 45, Issued: 45, Reclaimed: 3,
		Sequence: 15, Generation: 1,
	}
	if season != wantSeason {
		t.Fatalf("Season(season-1) = %+v, want %+v", season, wantSeason)
	}
}

func TestSnapshotRoundTripKeepsSettledState(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxSeasons = 2
	cfg.MaxPlayersPerSeason = 8
	cfg.MaxTiers = 5
	cfg.MaxSeasonPoints = 300
	cfg.MaxBackfillUnits = 100
	cfg.MaxBatch = 2
	ledger := impl.NewSeasonSettleLedger(cfg)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 40, Units: 20},
		impl.TierSpec{Tier: 3, Points: 80, Units: 45},
	)
	awardPoints(t, ledger, "season-1", "player-1", 90)
	awardPoints(t, ledger, "season-1", "player-2", 20)
	awardPoints(t, ledger, "season-1", "player-3", 12)
	closeSeason(t, ledger, "season-1")
	settlePlayer(t, ledger, "season-1", "player-1")
	settlePlayer(t, ledger, "season-1", "player-2")
	if _, err := ledger.IssueBackfill("season-1", "player-1"); err != nil {
		t.Fatalf("IssueBackfill(player-1): %v", err)
	}
	sourceStats := ledger.Stats()
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	fresh := impl.NewSeasonSettleLedger(impl.SeasonSettleConfig{
		MaxSeasons: 1, MaxPlayersPerSeason: 1, MaxTiers: 1,
		MaxSeasonPoints: 1, MaxBackfillUnits: 1, MaxBatch: 1,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != cfg {
		t.Fatalf("Config() after restore = %+v, want the checkpointed bounds", got)
	}
	if got := fresh.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := fresh.SeasonCount(); got != 1 {
		t.Fatalf("SeasonCount() after restore = %d, want 1", got)
	}
	season, ok := fresh.Season("season-1")
	wantSeason := impl.Season{
		SeasonID: "season-1", State: impl.SeasonClosed, TierCount: 3, Players: 3,
		Awarded: 122, Redeemed: 0, Settled: 2, Backfilled: 50, Issued: 45, Reclaimed: 0,
		Sequence: 8, Generation: 1,
	}
	if !ok || season != wantSeason {
		t.Fatalf("Season(season-1) after restore = %+v/%v, want %+v", season, ok, wantSeason)
	}
	settledOne, ok := fresh.Points("season-1", "player-1")
	wantSettledOne := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-1", Accrued: 90, Redeemed: 0,
		Available: 0, SettledPoints: 90, Settled: true, Sequence: 6, Generation: 1,
	}
	if !ok || settledOne != wantSettledOne {
		t.Fatalf("Points(season-1, player-1) after restore = %+v/%v, want a settled row", settledOne, ok)
	}
	settledTwo, ok := fresh.Points("season-1", "player-2")
	wantSettledTwo := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-2", Accrued: 20, Redeemed: 0,
		Available: 0, SettledPoints: 20, Settled: true, Sequence: 7, Generation: 1,
	}
	if !ok || settledTwo != wantSettledTwo {
		t.Fatalf("Points(season-1, player-2) after restore = %+v/%v, want a settled row", settledTwo, ok)
	}
	open, ok := fresh.Points("season-1", "player-3")
	wantOpen := impl.PlayerPoints{
		SeasonID: "season-1", PlayerID: "player-3", Accrued: 12, Redeemed: 0,
		Available: 12, SettledPoints: 0, Settled: false, Sequence: 4, Generation: 1,
	}
	if !ok || open != wantOpen {
		t.Fatalf("Points(season-1, player-3) after restore = %+v/%v, want the unsettled row", open, ok)
	}
	settlement, ok := fresh.Settlement("season-1", "player-1")
	wantSettlement := impl.Settlement{
		SeasonID: "season-1", PlayerID: "player-1", Tier: 3, Points: 90, Units: 45,
		Sequence: 6, Generation: 1,
	}
	if !ok || settlement != wantSettlement {
		t.Fatalf("Settlement(season-1, player-1) after restore = %+v/%v, want the checkpointed record", settlement, ok)
	}
	issued, ok := fresh.Backfill("season-1", "player-1")
	wantIssued := impl.Backfill{
		SeasonID: "season-1", PlayerID: "player-1", Tier: 3, Units: 45,
		State: impl.BackfillIssued, Sequence: 6, Generation: 1,
	}
	if !ok || issued != wantIssued {
		t.Fatalf("Backfill(season-1, player-1) after restore = %+v/%v, want an issued grant", issued, ok)
	}
	pending, ok := fresh.Backfill("season-1", "player-2")
	wantPending := impl.Backfill{
		SeasonID: "season-1", PlayerID: "player-2", Tier: 1, Units: 5,
		State: impl.BackfillPending, Sequence: 7, Generation: 1,
	}
	if !ok || pending != wantPending {
		t.Fatalf("Backfill(season-1, player-2) after restore = %+v/%v, want a pending grant", pending, ok)
	}
	if got := fresh.PendingCount("season-1"); got != 1 {
		t.Fatalf("PendingCount(season-1) after restore = %d, want 1", got)
	}
	if got := fresh.SettledCount("season-1"); got != 2 {
		t.Fatalf("SettledCount(season-1) after restore = %d, want 2", got)
	}
	if got := fresh.SettleTotal("season-1"); got != 110 {
		t.Fatalf("SettleTotal(season-1) after restore = %d, want 110", got)
	}
	if got := fresh.BackfillTotal("season-1"); got != 50 {
		t.Fatalf("BackfillTotal(season-1) after restore = %d, want 50", got)
	}
	if got := fresh.BackfillBudgetLeft("season-1"); got != 50 {
		t.Fatalf("BackfillBudgetLeft(season-1) after restore = %d, want 50", got)
	}
	if got := fresh.Stats(); got != sourceStats {
		t.Fatalf("Stats() after restore = %+v, want %+v", got, sourceStats)
	}
	next, err := fresh.IssueNext("season-1")
	if err != nil {
		t.Fatalf("IssueNext after restore: %v", err)
	}
	wantNext := wantPending
	wantNext.State = impl.BackfillIssued
	if next != wantNext {
		t.Fatalf("IssueNext(season-1) after restore = %+v, want %+v", next, wantNext)
	}
	if got := fresh.PendingCount("season-1"); got != 0 {
		t.Fatalf("PendingCount(season-1) after issue = %d, want 0", got)
	}
	if _, err := fresh.ArchiveSeason("season-1"); err != nil {
		t.Fatalf("ArchiveSeason after restore: %v", err)
	}
	reclaim, err := fresh.ReclaimSettled("season-1")
	if err != nil {
		t.Fatalf("ReclaimSettled after restore: %v", err)
	}
	wantReclaim := impl.ReclaimReport{SeasonID: "season-1", Reclaimed: 2, Remaining: 1, Generation: 1}
	if reclaim != wantReclaim {
		t.Fatalf("ReclaimSettled after restore = %+v, want %+v", reclaim, wantReclaim)
	}
	if _, ok := fresh.Points("season-1", "player-1"); ok {
		t.Fatal("Points(season-1, player-1) still reports a reclaimed row")
	}
	if _, ok := fresh.Points("season-1", "player-3"); !ok {
		t.Fatal("Points(season-1, player-3) disappeared although it was never settled")
	}
	other := impl.NewSeasonSettleLedger(testSettleConfig())
	badPayloads := [][]byte{
		nil,
		{},
		[]byte("{"),
		data[:len(data)/2],
	}
	for i, payload := range badPayloads {
		if err := other.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(bad %d) = %v, want ErrBadSnapshot", i, err)
		}
		if got := other.SeasonCount(); got != 0 {
			t.Fatalf("SeasonCount() after bad restore %d = %d, want 0", i, got)
		}
	}
	otherStats := other.Stats()
	if otherStats.Rejected != int64(len(badPayloads)) || otherStats.Sequence != 0 || otherStats.Generation != 1 {
		t.Fatalf("Stats() after bad restores = %+v, want %d rejections at generation 1", otherStats, len(badPayloads))
	}
}

func TestParallelSettlesOnDistinctPlayers(t *testing.T) {
	cfg := testSettleConfig()
	cfg.MaxSeasons = 1
	cfg.MaxPlayersPerSeason = 16
	cfg.MaxTiers = 4
	cfg.MaxSeasonPoints = 1000
	cfg.MaxBackfillUnits = 500
	cfg.MaxBatch = 2
	ledger := impl.NewSeasonSettleLedger(cfg)
	registerSeason(t, ledger, "season-1",
		impl.TierSpec{Tier: 1, Points: 10, Units: 5},
		impl.TierSpec{Tier: 2, Points: 30, Units: 12},
	)
	const players = 6
	for i := 0; i < players; i++ {
		awardPoints(t, ledger, "season-1", fmt.Sprintf("player-%d", i), 30)
	}
	closeSeason(t, ledger, "season-1")
	var wg sync.WaitGroup
	reports := make(chan impl.SettleReport, players)
	failures := make(chan error, players)
	for i := 0; i < players; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			report, err := ledger.Settle("season-1", fmt.Sprintf("player-%d", index))
			if err != nil {
				failures <- err
				return
			}
			reports <- report
		}(i)
	}
	wg.Wait()
	close(reports)
	close(failures)
	for err := range failures {
		t.Fatalf("parallel Settle: %v", err)
	}
	seen := make(map[string]bool)
	for report := range reports {
		if report.Tier != 2 || report.Points != 30 || report.Units != 12 {
			t.Fatalf("parallel settle = %+v, want tier 2 with thirty points worth twelve units", report)
		}
		if report.Compared < 1 || report.Compared > 8 {
			t.Fatalf("parallel settle compared %d tier candidates, want at most 8", report.Compared)
		}
		if seen[report.PlayerID] {
			t.Fatalf("duplicate settlement for player %s", report.PlayerID)
		}
		seen[report.PlayerID] = true
	}
	if len(seen) != players {
		t.Fatalf("collected %d settlements, want %d", len(seen), players)
	}
	for i := 0; i < players; i++ {
		row, ok := ledger.Points("season-1", fmt.Sprintf("player-%d", i))
		if !ok || !row.Settled || row.Available != 0 || row.SettledPoints != 30 {
			t.Fatalf("Points(season-1, player-%d) = %+v/%v, want a settled row", i, row, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Settled != players || stats.SettlePoints != players*30 || stats.Backfills != players {
		t.Fatalf("Stats() = %+v, want %d settlements worth %d points", stats, players, players*30)
	}
	if stats.BackfillUnits != players*12 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want %d granted units and no rejection", stats, players*12)
	}
	if stats.Sequence != 14 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want sequence 14 at generation 1", stats)
	}
	if got := ledger.BackfillBudgetLeft("season-1"); got != 428 {
		t.Fatalf("BackfillBudgetLeft(season-1) = %d, want 428", got)
	}
	if got := ledger.PendingCount("season-1"); got != players {
		t.Fatalf("PendingCount(season-1) = %d, want %d", got, players)
	}
	season, ok := ledger.Season("season-1")
	if !ok || season.Settled != players || season.Backfilled != players*12 {
		t.Fatalf("Season(season-1) = %+v/%v, want %d settlements worth %d units", season, ok, players, players*12)
	}
}
