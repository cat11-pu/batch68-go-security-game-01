package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-15"
)

var passCfg = impl.PassConfig{
	WeeklyCapPerSource:    100,
	ReserveCap:            50,
	ReservePercent:        50,
	MaxRank:               5,
	RankStep:              100,
	RankRewardValue:       40,
	SettlementRatePercent: 50,
}

func mustNewPass(t *testing.T, cfg impl.PassConfig) *impl.SeasonPassLedger {
	t.Helper()
	ledger, err := impl.NewSeasonPassLedger(cfg)
	if err != nil {
		t.Fatalf("NewSeasonPassLedger: %v", err)
	}
	return ledger
}

func mustGrant(t *testing.T, ledger *impl.SeasonPassLedger, eventID string, source impl.XPSource, amount int) impl.XPResult {
	t.Helper()
	result, err := ledger.GrantXP(impl.XPEvent{EventID: eventID, Source: source, Amount: amount, Week: ledger.Week()})
	if err != nil {
		t.Fatalf("GrantXP(%s, %d): %v", eventID, amount, err)
	}
	return result
}

func mustClaim(t *testing.T, ledger *impl.SeasonPassLedger, rank int, track impl.Track) impl.ClaimResult {
	t.Helper()
	result, err := ledger.Claim(rank, track)
	if err != nil {
		t.Fatalf("Claim(%d, %v): %v", rank, track, err)
	}
	return result
}

func containsRank(ranks []int, rank int) bool {
	for _, value := range ranks {
		if value == rank {
			return true
		}
	}
	return false
}

func TestNewPassStartsAtSeasonOneWeekOne(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	if got := ledger.Config(); got.WeeklyCapPerSource != 100 || got.RankStep != 100 || got.MaxRank != 5 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	state := ledger.State()
	if state.Season != 1 || state.Week != 1 || state.Rank != 0 || state.XP != 0 {
		t.Fatalf("initial season/week/rank/xp = %d/%d/%d/%d, want 1/1/0/0",
			state.Season, state.Week, state.Rank, state.XP)
	}
	if state.PaidUnlocked || state.Frozen || len(state.Claimable) != 0 {
		t.Fatalf("initial flags = %+v, want a locked paid track and no claimable ranks", state)
	}
	if ledger.Rank() != 0 || ledger.Week() != 1 {
		t.Fatalf("Rank()/Week() = %d/%d, want 0/1", ledger.Rank(), ledger.Week())
	}
}

func TestInvalidPassConfigRejected(t *testing.T) {
	bad := passCfg
	bad.RankStep = 0
	if _, err := impl.NewSeasonPassLedger(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero rank step error = %v, want ErrInvalidConfig", err)
	}
	bad = passCfg
	bad.ReservePercent = 0
	if _, err := impl.NewSeasonPassLedger(bad); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero reserve percent error = %v, want ErrInvalidConfig", err)
	}
}

func TestGrantXPUnlocksRank(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	result := mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	if result.Applied != 100 || result.Rank != 1 || !result.RankUp {
		t.Fatalf("grant result = %+v, want 100 applied and rank 1 unlocked", result)
	}
	if got := ledger.Rank(); got != 1 {
		t.Fatalf("rank = %d, want 1", got)
	}
	if !containsRank(ledger.Claimable(), 1) {
		t.Fatalf("claimable = %v, want rank 1", ledger.Claimable())
	}
}

func TestDuplicateEventReturnsFirstResult(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	first := mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	again := mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	if !again.Duplicate || again.Applied != 0 {
		t.Fatalf("duplicate grant = %+v, want it deduplicated without new experience", again)
	}
	if again.Rank != first.Rank {
		t.Fatalf("duplicate rank = %d, want the first rank %d", again.Rank, first.Rank)
	}
	if ledger.State().XP != 100 {
		t.Fatalf("xp after duplicate = %d, want 100", ledger.State().XP)
	}
}

func TestWeeklyCapMovesOverflowToReserve(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	first := mustGrant(t, ledger, "match-1", impl.SourceMatch, 150)
	if first.Applied != 100 || first.Reserved != 25 || first.Rank != 1 {
		t.Fatalf("first grant = %+v, want 100 applied, 25 reserved and rank 1", first)
	}
	second := mustGrant(t, ledger, "quest-1", impl.SourceQuest, 150)
	if second.Applied != 100 || second.Reserved != 25 || second.Rank != 2 {
		t.Fatalf("second grant = %+v, want the quest bucket to have its own cap", second)
	}
	third := mustGrant(t, ledger, "match-2", impl.SourceMatch, 50)
	if third.Applied != 0 || third.Reserved != 0 {
		t.Fatalf("grant over the exhausted cap = %+v, want no experience and a full reserve", third)
	}
	if ledger.State().XP != 200 {
		t.Fatalf("xp = %d, want the capped 200", ledger.State().XP)
	}
	if ledger.State().Reserve != 50 {
		t.Fatalf("reserve = %d, want the configured cap 50", ledger.State().Reserve)
	}
}

func TestReserveCapDiscardsExcess(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	overflow := mustGrant(t, ledger, "match-2", impl.SourceMatch, 400)
	if overflow.Applied != 0 || overflow.Reserved != 50 || overflow.Discarded != 150 {
		t.Fatalf("overflow grant = %+v, want 50 reserved and 150 discarded", overflow)
	}
	if ledger.State().Reserve != 50 {
		t.Fatalf("reserve = %d, want the configured cap 50", ledger.State().Reserve)
	}
	if ledger.Stats().ReserveDiscarded != 150 {
		t.Fatalf("discarded counter = %d, want 150", ledger.Stats().ReserveDiscarded)
	}
}

func TestClaimIsIdempotent(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	first := mustClaim(t, ledger, 1, impl.TrackFree)
	if !first.Granted || first.Duplicate {
		t.Fatalf("first claim = %+v, want a granted free reward", first)
	}
	second := mustClaim(t, ledger, 1, impl.TrackFree)
	if !second.Duplicate || second.Granted {
		t.Fatalf("second claim = %+v, want the first result returned as a duplicate", second)
	}
	if ledger.Stats().FreeClaims != 1 {
		t.Fatalf("free claims = %d, want 1", ledger.Stats().FreeClaims)
	}
}

func TestClaimRequiresReachedRank(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	if _, err := ledger.Claim(3, impl.TrackFree); !errors.Is(err, impl.ErrRankLocked) {
		t.Fatalf("claim of rank 3 error = %v, want ErrRankLocked", err)
	}
	if _, err := ledger.Claim(0, impl.TrackFree); !errors.Is(err, impl.ErrRankLocked) {
		t.Fatalf("claim of rank 0 error = %v, want ErrRankLocked", err)
	}
}

func TestPaidTrackNeedsPurchaseBeforeClaim(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	if _, err := ledger.Claim(1, impl.TrackPaid); !errors.Is(err, impl.ErrTrackLocked) {
		t.Fatalf("paid claim before purchase error = %v, want ErrTrackLocked", err)
	}
	purchase, err := ledger.PurchasePaidTrack()
	if err != nil {
		t.Fatalf("PurchasePaidTrack: %v", err)
	}
	if !purchase.Unlocked {
		t.Fatalf("purchase = %+v, want the paid track unlocked", purchase)
	}
	if _, err := ledger.Claim(1, impl.TrackPaid); !errors.Is(err, impl.ErrTrackLocked) {
		t.Fatalf("paid claim of a rank reached before purchase error = %v, want ErrTrackLocked", err)
	}
	mustGrant(t, ledger, "quest-1", impl.SourceQuest, 100)
	claim := mustClaim(t, ledger, 2, impl.TrackPaid)
	if !claim.Granted {
		t.Fatalf("paid claim of a post purchase rank = %+v, want it granted", claim)
	}
}

func TestPurchaseDoesNotBackPayEarlierRanks(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	mustGrant(t, ledger, "quest-1", impl.SourceQuest, 100)
	purchase, err := ledger.PurchasePaidTrack()
	if err != nil {
		t.Fatalf("PurchasePaidTrack: %v", err)
	}
	if purchase.FromRank != 3 || purchase.Rank != 2 {
		t.Fatalf("purchase = %+v, want the paid track starting after rank 2", purchase)
	}
	if _, err := ledger.Claim(1, impl.TrackPaid); !errors.Is(err, impl.ErrTrackLocked) {
		t.Fatalf("back pay claim error = %v, want ErrTrackLocked", err)
	}
	mustGrant(t, ledger, "event-1", impl.SourceEvent, 100)
	if claim := mustClaim(t, ledger, 3, impl.TrackPaid); !claim.Granted {
		t.Fatalf("paid claim at rank 3 = %+v, want it granted", claim)
	}
}

func TestAdvanceWeekResetsCapsAndAppliesReserve(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 150)
	week, err := ledger.AdvanceWeek()
	if err != nil {
		t.Fatalf("AdvanceWeek: %v", err)
	}
	if week.Week != 2 || !week.CapReset || week.ReserveApplied != 25 {
		t.Fatalf("week rollover = %+v, want week 2 with 25 reserve applied", week)
	}
	state := ledger.State()
	if state.Reserve != 0 || state.XP != 125 {
		t.Fatalf("state after rollover = %+v, want the reserve folded into xp once", state)
	}
	mustGrant(t, ledger, "match-2", impl.SourceMatch, 100)
	if got := ledger.State().XP; got != 225 {
		t.Fatalf("xp after the new week cap reset = %d, want 225", got)
	}
	if got := ledger.Rank(); got != 2 {
		t.Fatalf("rank after 225 xp = %d, want 2", got)
	}
}

func TestEndSeasonFreezesAndConvertsUnclaimed(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	mustGrant(t, ledger, "quest-1", impl.SourceQuest, 100)
	mustClaim(t, ledger, 1, impl.TrackFree)
	sheet, err := ledger.EndSeason()
	if err != nil {
		t.Fatalf("EndSeason: %v", err)
	}
	if !sheet.Frozen || sheet.Converted != 1 || sheet.Currency != 20 {
		t.Fatalf("settlement = %+v, want one unclaimed reward converted to 20 currency", sheet)
	}
	if _, err := ledger.GrantXP(impl.XPEvent{EventID: "late", Source: impl.SourceMatch, Amount: 10, Week: 1}); !errors.Is(err, impl.ErrSeasonFrozen) {
		t.Fatalf("grant after freeze error = %v, want ErrSeasonFrozen", err)
	}
	if _, err := ledger.Claim(2, impl.TrackFree); !errors.Is(err, impl.ErrSeasonFrozen) {
		t.Fatalf("claim after freeze error = %v, want ErrSeasonFrozen", err)
	}
	if _, ok := ledger.SettlementSheet(); !ok {
		t.Fatalf("SettlementSheet ok = false, want the frozen sheet")
	}
}

func TestEndSeasonIsIdempotent(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 200)
	first, err := ledger.EndSeason()
	if err != nil {
		t.Fatalf("EndSeason: %v", err)
	}
	second, err := ledger.EndSeason()
	if err != nil {
		t.Fatalf("second EndSeason: %v", err)
	}
	if second.Currency != first.Currency || second.Converted != first.Converted {
		t.Fatalf("second settlement = %+v, want the first sheet %+v", second, first)
	}
	if ledger.Stats().Settlements != 1 {
		t.Fatalf("settlement counter = %d, want 1", ledger.Stats().Settlements)
	}
}

func TestSnapshotRestoreKeepsWeeklyState(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	mustGrant(t, ledger, "quest-1", impl.SourceQuest, 100)
	mustClaim(t, ledger, 1, impl.TrackFree)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if _, err := ledger.AdvanceWeek(); err != nil {
		t.Fatalf("AdvanceWeek: %v", err)
	}
	mustGrant(t, ledger, "event-1", impl.SourceEvent, 100)
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	state := ledger.State()
	if state.Week != 1 || state.Rank != 2 || state.XP != 200 {
		t.Fatalf("restored week/rank/xp = %d/%d/%d, want 1/2/200", state.Week, state.Rank, state.XP)
	}
	if len(state.ClaimedFree) != 1 || state.ClaimedFree[0] != 1 {
		t.Fatalf("restored free claims = %v, want rank 1", state.ClaimedFree)
	}
	if !containsRank(state.Claimable, 2) {
		t.Fatalf("restored claimable = %v, want rank 2 still claimable", state.Claimable)
	}
	if err := ledger.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
}

func TestStatsCountEventsAndClaims(t *testing.T) {
	ledger := mustNewPass(t, passCfg)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	mustGrant(t, ledger, "match-1", impl.SourceMatch, 100)
	mustClaim(t, ledger, 1, impl.TrackFree)
	if _, err := ledger.PurchasePaidTrack(); err != nil {
		t.Fatalf("PurchasePaidTrack: %v", err)
	}
	mustGrant(t, ledger, "quest-1", impl.SourceQuest, 100)
	mustClaim(t, ledger, 2, impl.TrackPaid)
	if _, err := ledger.EndSeason(); err != nil {
		t.Fatalf("EndSeason: %v", err)
	}
	stats := ledger.Stats()
	if stats.EventsGranted != 2 || stats.EventsDuplicate != 1 {
		t.Fatalf("event counters = %+v, want 2 granted and 1 duplicate", stats)
	}
	if stats.FreeClaims != 1 || stats.PaidClaims != 1 || stats.Settlements != 1 {
		t.Fatalf("claim/settlement counters = %+v, want 1/1/1", stats)
	}
}
