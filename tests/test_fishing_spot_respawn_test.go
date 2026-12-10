package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-fishing-spot-respawn"
)

func testBoardConfig() impl.BoardConfig {
	return impl.BoardConfig{
		MaxSpots:      8,
		MaxRegions:    6,
		MaxScan:       64,
		MaxTier:       4,
		YieldPerTier:  3,
		RefreshReward: 2,
	}
}

func newBoard(t *testing.T) *impl.RespawnBoard {
	t.Helper()
	return impl.NewRespawnBoard(testBoardConfig())
}

func registerRegion(t *testing.T, board *impl.RespawnBoard, id string, capacity int) {
	t.Helper()
	if err := board.RegisterRegion(impl.RegionSpec{ID: id, Capacity: capacity}); err != nil {
		t.Fatalf("RegisterRegion(%s): %v", id, err)
	}
}

func registerSpot(t *testing.T, board *impl.RespawnBoard, id, region string, tier int32) {
	t.Helper()
	if err := board.RegisterSpot(impl.SpotSpec{ID: id, Region: region, Tier: tier}); err != nil {
		t.Fatalf("RegisterSpot(%s): %v", id, err)
	}
}

func catchFish(t *testing.T, board *impl.RespawnBoard, spot, player string) impl.CatchView {
	t.Helper()
	view, err := board.Catch(spot, player)
	if err != nil {
		t.Fatalf("Catch(%s, %s): %v", spot, player, err)
	}
	return view
}

func refreshSpot(t *testing.T, board *impl.RespawnBoard, spot, player string) impl.RefreshView {
	t.Helper()
	view, err := board.Refresh(spot, player)
	if err != nil {
		t.Fatalf("Refresh(%s, %s): %v", spot, player, err)
	}
	return view
}

func TestNewBoardAdvertisesEmptyState(t *testing.T) {
	board := newBoard(t)
	if got := board.Config(); got != testBoardConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBoardConfig())
	}
	if regions := board.Regions(); len(regions) != 0 {
		t.Fatalf("Regions() = %v, want no regions", regions)
	}
	if view, ok := board.RegionState("river"); ok || view.Region != "" {
		t.Fatalf("RegionState(river) = %+v/%v, want an unknown region", view, ok)
	}
	if spots, ok := board.RegionSpots("river"); ok || len(spots) != 0 {
		t.Fatalf("RegionSpots(river) = %v/%v, want an unknown region", spots, ok)
	}
	if got := board.RegionTierCount("river", 1); got != 0 {
		t.Fatalf("RegionTierCount(river, 1) = %d, want 0", got)
	}
	if view, ok := board.SpotState("s0"); ok || view.Spot != "" {
		t.Fatalf("SpotState(s0) = %+v/%v, want an unknown spot", view, ok)
	}
	if got := board.StockedCount("river"); got != 0 {
		t.Fatalf("StockedCount(river) = %d, want 0", got)
	}
	if got := board.EmptyCount("river"); got != 0 {
		t.Fatalf("EmptyCount(river) = %d, want 0", got)
	}
	if view, ok := board.NextEmpty(); ok || view.Spot != "" {
		t.Fatalf("NextEmpty() = %+v/%v, want an empty board", view, ok)
	}
	if got := board.SpotCount(); got != 0 {
		t.Fatalf("SpotCount() = %d, want 0", got)
	}
	if got := board.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := board.BoardSummary(); got != (impl.BoardSummary{}) {
		t.Fatalf("BoardSummary() = %+v, want zero shape", got)
	}
	if got := board.Stats(); got != (impl.BoardStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	registerRegion(t, board, "river", 8)
	if regions := board.Regions(); len(regions) != 1 || regions[0] != "river" {
		t.Fatalf("Regions() = %v, want exactly river", regions)
	}
	if got := board.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declaring a region to leave the revision untouched", board.Generation())
	}
	stats := board.Stats()
	if stats.Registered != 0 || stats.Stocked != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want declaring a region to leave the counters untouched", stats)
	}
}

func TestReconfigureTightensRegionCapacity(t *testing.T) {
	cfg := testBoardConfig()
	cfg.MaxRegions = 1
	board := impl.NewRespawnBoard(cfg)
	registerRegion(t, board, "river", 8)
	if err := board.RegisterRegion(impl.RegionSpec{ID: "lake", Capacity: 8}); !errors.Is(err, impl.ErrRegionLimit) {
		t.Fatalf("RegisterRegion past the region capacity = %v, want ErrRegionLimit", err)
	}
	if err := board.Reconfigure(testBoardConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := board.Config(); got != testBoardConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testBoardConfig())
	}
	registerRegion(t, board, "lake", 8)
	if regions := board.Regions(); len(regions) != 2 || regions[0] != "river" || regions[1] != "lake" {
		t.Fatalf("Regions() = %v, want river and lake", regions)
	}
	stats := board.Stats()
	if stats.Rejected != 1 || stats.Registered != 0 {
		t.Fatalf("Stats() = %+v, want one rejection", stats)
	}
}

func TestReconfigureWidensSpotCapacity(t *testing.T) {
	cfg := testBoardConfig()
	cfg.MaxSpots = 2
	board := impl.NewRespawnBoard(cfg)
	registerRegion(t, board, "river", 8)
	registerSpot(t, board, "s0", "river", 1)
	registerSpot(t, board, "s1", "river", 2)
	if err := board.RegisterSpot(impl.SpotSpec{ID: "s2", Region: "river", Tier: 1}); !errors.Is(err, impl.ErrSpotLimit) {
		t.Fatalf("RegisterSpot past the spot capacity = %v, want ErrSpotLimit", err)
	}
	if err := board.Reconfigure(testBoardConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	registerSpot(t, board, "s2", "river", 1)
	if got := board.SpotCount(); got != 3 {
		t.Fatalf("SpotCount() = %d, want 3", got)
	}
	stats := board.Stats()
	if stats.Registered != 3 || stats.Rejected != 1 || stats.Stocked != 3 {
		t.Fatalf("Stats() = %+v, want three stocked spots and one rejection", stats)
	}
}

func TestRegisterSpotExposesStockedState(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerSpot(t, board, "s0", "river", 2)
	view, ok := board.SpotState("s0")
	if !ok || view.Spot != "s0" || view.Region != "river" || !view.Stocked || view.Tier != 2 || view.Yield != 6 || view.Catches != 0 || view.Refreshes != 0 || view.Revision != 1 {
		t.Fatalf("SpotState(s0) = %+v/%v, want a stocked tier-two spot at revision 1", view, ok)
	}
	region, ok := board.RegionState("river")
	if !ok || region.Region != "river" || region.Spots != 1 || region.Stocked != 1 || region.Empty != 0 || region.Capacity != 8 || region.Revision != 1 {
		t.Fatalf("RegionState(river) = %+v/%v, want one stocked spot", region, ok)
	}
	if spots, ok := board.RegionSpots("river"); !ok || len(spots) != 1 || spots[0] != view {
		t.Fatalf("RegionSpots(river) = %+v/%v, want the stocked spot", spots, ok)
	}
	if got := board.RegionTierCount("river", 2); got != 1 {
		t.Fatalf("RegionTierCount(river, 2) = %d, want 1", got)
	}
	if got := board.StockedCount("river"); got != 1 {
		t.Fatalf("StockedCount(river) = %d, want 1", got)
	}
	if got := board.EmptyCount("river"); got != 0 {
		t.Fatalf("EmptyCount(river) = %d, want 0", got)
	}
	if view, ok := board.NextEmpty(); ok || view.Spot != "" {
		t.Fatalf("NextEmpty() = %+v/%v, want no empty spot", view, ok)
	}
	if got := board.BoardSummary(); got != (impl.BoardSummary{Spots: 1, Regions: 1, Stocked: 1, Empty: 0, Revision: 1}) {
		t.Fatalf("BoardSummary() = %+v, want one stocked spot", got)
	}
	stats := board.Stats()
	if stats.Registered != 1 || stats.Stocked != 1 || stats.Empty != 0 || stats.Scanned > testBoardConfig().MaxScan {
		t.Fatalf("Stats() = %+v, want one registered spot inside the scan budget", stats)
	}
	if err := board.UpdateSpot(impl.SpotSpec{ID: "s0", Region: "river", Tier: 3}); err != nil {
		t.Fatalf("UpdateSpot: %v", err)
	}
	view, ok = board.SpotState("s0")
	if !ok || !view.Stocked || view.Tier != 3 || view.Yield != 9 || view.Revision != 2 {
		t.Fatalf("SpotState(s0) after update = %+v/%v, want a tier-three spot at revision 2", view, ok)
	}
	if got := board.RegionTierCount("river", 2); got != 0 {
		t.Fatalf("RegionTierCount(river, 2) after update = %d, want 0", got)
	}
	if got := board.RegionTierCount("river", 3); got != 1 {
		t.Fatalf("RegionTierCount(river, 3) after update = %d, want 1", got)
	}
}

func TestCatchDepletesSpot(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerSpot(t, board, "s0", "river", 2)
	caught := catchFish(t, board, "s0", "alice")
	if caught.Spot != "s0" || caught.Player != "alice" || caught.Gain != 6 || caught.Tier != 2 || caught.Revision != 2 {
		t.Fatalf("Catch(s0, alice) = %+v, want six fish of tier two", caught)
	}
	view, ok := board.SpotState("s0")
	if !ok || view.Stocked || view.Tier != 0 || view.Yield != 0 || view.Catches != 1 || view.Revision != 2 {
		t.Fatalf("SpotState(s0) = %+v/%v, want an empty spot after one catch", view, ok)
	}
	if got := board.StockedCount("river"); got != 0 {
		t.Fatalf("StockedCount(river) = %d, want 0", got)
	}
	if got := board.EmptyCount("river"); got != 1 {
		t.Fatalf("EmptyCount(river) = %d, want 1", got)
	}
	next, ok := board.NextEmpty()
	if !ok || next.Spot != "s0" || next.Revision != 2 {
		t.Fatalf("NextEmpty() = %+v/%v, want s0", next, ok)
	}
	if got := board.RegionTierCount("river", 2); got != 0 {
		t.Fatalf("RegionTierCount(river, 2) = %d, want the emptied spot dropped from the tier index", got)
	}
	stats := board.Stats()
	if stats.Caught != 1 || stats.Stocked != 0 || stats.Empty != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one catch and one empty spot", stats)
	}
	if _, err := board.Catch("s0", "bob"); !errors.Is(err, impl.ErrEmptySpot) {
		t.Fatalf("Catch on an empty spot = %v, want ErrEmptySpot", err)
	}
	stats = board.Stats()
	if stats.Rejected != 1 || stats.Caught != 1 {
		t.Fatalf("Stats() = %+v, want the rejected catch to leave the catch count at one", stats)
	}
}

func TestRefreshRestocksNextTier(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerSpot(t, board, "s0", "river", 2)
	catchFish(t, board, "s0", "alice")
	refreshed := refreshSpot(t, board, "s0", "bob")
	if refreshed.Spot != "s0" || refreshed.Player != "bob" || refreshed.Reward != 2 || refreshed.Tier != 3 || refreshed.Refreshes != 1 || refreshed.Revision != 3 {
		t.Fatalf("Refresh(s0, bob) = %+v, want the tier-three restock bonus at revision 3", refreshed)
	}
	view, ok := board.SpotState("s0")
	if !ok || !view.Stocked || view.Tier != 3 || view.Yield != 9 || view.Catches != 1 || view.Refreshes != 1 || view.Revision != 3 {
		t.Fatalf("SpotState(s0) after the refresh = %+v/%v, want a stocked tier-three spot", view, ok)
	}
	if got := board.RegionTierCount("river", 3); got != 1 {
		t.Fatalf("RegionTierCount(river, 3) = %d, want 1", got)
	}
	if _, err := board.Refresh("s0", "carol"); !errors.Is(err, impl.ErrAlreadyStocked) {
		t.Fatalf("Refresh on a stocked spot = %v, want ErrAlreadyStocked", err)
	}
	caught := catchFish(t, board, "s0", "carol")
	if caught.Gain != 9 || caught.Tier != 3 || caught.Revision != 4 {
		t.Fatalf("Catch after the refresh = %+v, want nine fish of tier three", caught)
	}
	refreshed = refreshSpot(t, board, "s0", "dave")
	if refreshed.Tier != 4 || refreshed.Refreshes != 2 || refreshed.Revision != 5 {
		t.Fatalf("second Refresh = %+v, want the tier-four restock at revision 5", refreshed)
	}
	stats := board.Stats()
	if stats.Caught != 2 || stats.Refreshed != 2 || stats.Rejected != 1 || stats.Stocked != 1 {
		t.Fatalf("Stats() = %+v, want two catches and two refreshes", stats)
	}
}

func TestUpdateSpotMovesRegionAndTier(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerRegion(t, board, "lake", 8)
	registerSpot(t, board, "s0", "river", 1)
	if err := board.UpdateSpot(impl.SpotSpec{ID: "s0", Region: "lake", Tier: 4}); err != nil {
		t.Fatalf("UpdateSpot: %v", err)
	}
	view, ok := board.SpotState("s0")
	if !ok || view.Region != "lake" || view.Tier != 4 || view.Yield != 12 || view.Revision != 2 {
		t.Fatalf("SpotState(s0) after move = %+v/%v, want a tier-four lake spot", view, ok)
	}
	river, ok := board.RegionState("river")
	if !ok || river.Spots != 0 || river.Stocked != 0 {
		t.Fatalf("RegionState(river) = %+v/%v, want the spot moved out", river, ok)
	}
	lake, ok := board.RegionState("lake")
	if !ok || lake.Spots != 1 || lake.Stocked != 1 {
		t.Fatalf("RegionState(lake) = %+v/%v, want the moved spot", lake, ok)
	}
	if got := board.RegionTierCount("river", 1); got != 0 {
		t.Fatalf("RegionTierCount(river, 1) = %d, want 0", got)
	}
	if got := board.RegionTierCount("lake", 4); got != 1 {
		t.Fatalf("RegionTierCount(lake, 4) = %d, want 1", got)
	}
	if err := board.UpdateSpot(impl.SpotSpec{ID: "ghost", Region: "lake", Tier: 1}); !errors.Is(err, impl.ErrUnknownSpot) {
		t.Fatalf("UpdateSpot on an unknown spot = %v, want ErrUnknownSpot", err)
	}
	if err := board.UpdateSpot(impl.SpotSpec{ID: "s0", Region: "lake", Tier: 5}); !errors.Is(err, impl.ErrBoardArgument) {
		t.Fatalf("UpdateSpot above the tier limit = %v, want ErrBoardArgument", err)
	}
	stats := board.Stats()
	if stats.Rejected != 2 || stats.Registered != 1 || stats.Stocked != 1 {
		t.Fatalf("Stats() = %+v, want two rejections and one stocked spot", stats)
	}
}

func TestRegionTierIndexTracksCatchAndRefresh(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerSpot(t, board, "s0", "river", 1)
	registerSpot(t, board, "s1", "river", 1)
	registerSpot(t, board, "s2", "river", 2)
	if got := board.RegionTierCount("river", 1); got != 2 {
		t.Fatalf("RegionTierCount(river, 1) = %d, want 2", got)
	}
	if got := board.RegionTierCount("river", 2); got != 1 {
		t.Fatalf("RegionTierCount(river, 2) = %d, want 1", got)
	}
	catchFish(t, board, "s0", "alice")
	if got := board.RegionTierCount("river", 1); got != 1 {
		t.Fatalf("RegionTierCount(river, 1) after a catch = %d, want 1", got)
	}
	refreshSpot(t, board, "s0", "bob")
	if got := board.RegionTierCount("river", 2); got != 2 {
		t.Fatalf("RegionTierCount(river, 2) after a refresh = %d, want 2", got)
	}
	catchFish(t, board, "s2", "carol")
	refreshSpot(t, board, "s2", "dave")
	if got := board.RegionTierCount("river", 2); got != 1 {
		t.Fatalf("RegionTierCount(river, 2) after the second catch = %d, want 1", got)
	}
	if got := board.RegionTierCount("river", 3); got != 1 {
		t.Fatalf("RegionTierCount(river, 3) = %d, want 1", got)
	}
	region, ok := board.RegionState("river")
	if !ok || region.Spots != 3 || region.Stocked != 3 || region.Empty != 0 || region.Revision != 7 {
		t.Fatalf("RegionState(river) = %+v/%v, want three stocked spots at revision 7", region, ok)
	}
	stats := board.Stats()
	if stats.Caught != 2 || stats.Refreshed != 2 || stats.Rejected != 0 || stats.Stocked != 3 {
		t.Fatalf("Stats() = %+v, want two catches and two refreshes", stats)
	}
}

func TestUnregisterSpotDropsRegionEntry(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerSpot(t, board, "s0", "river", 1)
	registerSpot(t, board, "s1", "river", 2)
	removed, err := board.UnregisterSpot("s0")
	if err != nil {
		t.Fatalf("UnregisterSpot(s0): %v", err)
	}
	if removed.Spot != "s0" || removed.Region != "river" || !removed.Stocked || removed.Tier != 1 || removed.Revision != 3 {
		t.Fatalf("UnregisterSpot(s0) = %+v, want the stocked spot removed at revision 3", removed)
	}
	if _, ok := board.SpotState("s0"); ok {
		t.Fatal("an unregistered spot is still visible")
	}
	if spots, ok := board.RegionSpots("river"); !ok || len(spots) != 1 || spots[0].Spot != "s1" {
		t.Fatalf("RegionSpots(river) = %+v/%v, want only s1", spots, ok)
	}
	if got := board.RegionTierCount("river", 1); got != 0 {
		t.Fatalf("RegionTierCount(river, 1) = %d, want the removed spot dropped", got)
	}
	if got := board.StockedCount("river"); got != 1 {
		t.Fatalf("StockedCount(river) = %d, want 1", got)
	}
	if _, err := board.UnregisterSpot("s0"); !errors.Is(err, impl.ErrUnknownSpot) {
		t.Fatalf("repeated UnregisterSpot = %v, want ErrUnknownSpot", err)
	}
	registerSpot(t, board, "s0", "river", 3)
	view, ok := board.SpotState("s0")
	if !ok || !view.Stocked || view.Tier != 3 || view.Revision != 4 {
		t.Fatalf("SpotState(s0) after re-registering = %+v/%v, want a fresh tier-three spot", view, ok)
	}
	stats := board.Stats()
	if stats.Registered != 3 || stats.Rejected != 1 || stats.Stocked != 2 {
		t.Fatalf("Stats() = %+v, want three registrations and one rejection", stats)
	}
}

func TestCatchRejectsMalformedInput(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	cases := []struct {
		spot   string
		player string
	}{
		{"", "alice"},
		{"s0", ""},
		{"ghost", "alice"},
	}
	for _, c := range cases {
		if _, err := board.Catch(c.spot, c.player); !errors.Is(err, impl.ErrBoardArgument) && !errors.Is(err, impl.ErrUnknownSpot) {
			t.Fatalf("Catch(%q, %q) = %v, want a rejection", c.spot, c.player, err)
		}
	}
	stats := board.Stats()
	if stats.Rejected != 3 || stats.Caught != 0 || stats.Registered != 0 {
		t.Fatalf("Stats() = %+v, want three rejections and no catches", stats)
	}
	if board.Generation() != 0 {
		t.Fatalf("Generation() = %d, want rejected writes to leave the revision untouched", board.Generation())
	}
}

func TestRegisterSpotRejectsDegenerateSpecs(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 1)
	specs := []struct {
		spec impl.SpotSpec
		want error
	}{
		{impl.SpotSpec{ID: "", Region: "river", Tier: 1}, impl.ErrBoardArgument},
		{impl.SpotSpec{ID: "s0", Region: "", Tier: 1}, impl.ErrBoardArgument},
		{impl.SpotSpec{ID: "s0", Region: "ghost", Tier: 1}, impl.ErrUnknownRegion},
		{impl.SpotSpec{ID: "s0", Region: "river", Tier: 0}, impl.ErrBoardArgument},
		{impl.SpotSpec{ID: "s0", Region: "river", Tier: 5}, impl.ErrBoardArgument},
	}
	for _, c := range specs {
		if err := board.RegisterSpot(c.spec); !errors.Is(err, c.want) {
			t.Fatalf("RegisterSpot(%+v) = %v, want %v", c.spec, err, c.want)
		}
	}
	registerSpot(t, board, "s0", "river", 1)
	if err := board.RegisterSpot(impl.SpotSpec{ID: "s0", Region: "river", Tier: 2}); !errors.Is(err, impl.ErrDuplicateSpot) {
		t.Fatalf("repeated RegisterSpot = %v, want ErrDuplicateSpot", err)
	}
	if err := board.RegisterSpot(impl.SpotSpec{ID: "s1", Region: "river", Tier: 1}); !errors.Is(err, impl.ErrRegionFull) {
		t.Fatalf("RegisterSpot in a full region = %v, want ErrRegionFull", err)
	}
	if got := board.SpotCount(); got != 1 {
		t.Fatalf("SpotCount() = %d, want 1", got)
	}
	stats := board.Stats()
	if stats.Rejected != 7 || stats.Registered != 1 || stats.Stocked != 1 {
		t.Fatalf("Stats() = %+v, want seven rejections and one stocked spot", stats)
	}
	if board.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1 after one successful registration", board.Generation())
	}
}

func TestRegionCapacityStopsAtConfiguredLimit(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 2)
	registerSpot(t, board, "s0", "river", 1)
	registerSpot(t, board, "s1", "river", 2)
	if err := board.RegisterSpot(impl.SpotSpec{ID: "s2", Region: "river", Tier: 1}); !errors.Is(err, impl.ErrRegionFull) {
		t.Fatalf("RegisterSpot past the region capacity = %v, want ErrRegionFull", err)
	}
	if got := board.StockedCount("river"); got != 2 {
		t.Fatalf("StockedCount(river) = %d, want the rejected spot to leave no row", got)
	}
	if _, err := board.UnregisterSpot("s0"); err != nil {
		t.Fatalf("UnregisterSpot(s0): %v", err)
	}
	registerSpot(t, board, "s2", "river", 1)
	if got := board.SpotCount(); got != 2 {
		t.Fatalf("SpotCount() = %d, want the freed region slot reused", got)
	}
	if got := board.StockedCount("river"); got != 2 {
		t.Fatalf("StockedCount(river) = %d, want 2", got)
	}
	stats := board.Stats()
	if stats.Rejected != 1 || stats.Registered != 3 || stats.Stocked != 2 {
		t.Fatalf("Stats() = %+v, want three registrations and one rejection", stats)
	}
}

func TestRefreshStaysWithinScanBudget(t *testing.T) {
	cfg := testBoardConfig()
	cfg.MaxScan = 64
	board := impl.NewRespawnBoard(cfg)
	registerRegion(t, board, "river", 8)
	tiers := []int32{1, 2, 3, 4, 1, 2}
	for i, tier := range tiers {
		registerSpot(t, board, "s"+string(rune('0'+i)), "river", tier)
	}
	for i := range tiers {
		catchFish(t, board, "s"+string(rune('0'+i)), "p"+string(rune('0'+i)))
	}
	if got := board.Stats().Scanned; got > cfg.MaxScan {
		t.Fatalf("Catch examined %d spots, want at most %d", got, cfg.MaxScan)
	}
	for i := range tiers {
		refreshed := refreshSpot(t, board, "s"+string(rune('0'+i)), "p"+string(rune('0'+i)))
		if refreshed.Reward != 2 || refreshed.Refreshes != 1 {
			t.Fatalf("Refresh(s%d) = %+v, want the restart bonus", i, refreshed)
		}
		if got := board.Stats().Scanned; got > cfg.MaxScan {
			t.Fatalf("Refresh examined %d spots, want at most %d", got, cfg.MaxScan)
		}
	}
	if got := board.StockedCount("river"); got != 6 {
		t.Fatalf("StockedCount(river) = %d, want 6", got)
	}
	if got := board.EmptyCount("river"); got != 0 {
		t.Fatalf("EmptyCount(river) = %d, want 0", got)
	}
	if got := board.RegionTierCount("river", 2); got != 2 {
		t.Fatalf("RegionTierCount(river, 2) = %d, want 2", got)
	}
	if got := board.RegionTierCount("river", 3); got != 2 {
		t.Fatalf("RegionTierCount(river, 3) = %d, want 2", got)
	}
	if got := board.RegionTierCount("river", 1); got != 1 {
		t.Fatalf("RegionTierCount(river, 1) = %d, want 1", got)
	}
	stats := board.Stats()
	if stats.Caught != 6 || stats.Refreshed != 6 || stats.Stocked != 6 || stats.Scanned > cfg.MaxScan {
		t.Fatalf("Stats() = %+v, want six catches and six refreshes inside the scan budget", stats)
	}
	if board.Generation() != 18 {
		t.Fatalf("Generation() = %d, want 18 after six catches and six refreshes", board.Generation())
	}
}

func TestCheckpointRoundTripKeepsSpots(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 4)
	registerRegion(t, board, "lake", 4)
	registerSpot(t, board, "s0", "river", 2)
	registerSpot(t, board, "s1", "lake", 3)
	catchFish(t, board, "s0", "alice")
	refreshSpot(t, board, "s0", "bob")
	data, err := board.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewRespawnBoard(impl.BoardConfig{MaxSpots: 4, MaxRegions: 4, MaxScan: 16, MaxTier: 4, YieldPerTier: 5, RefreshReward: 1})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxSpots != 4 || got.MaxScan != 16 || got.RefreshReward != 1 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	spot, ok := fresh.SpotState("s0")
	if !ok || !spot.Stocked || spot.Tier != 3 || spot.Yield != 9 || spot.Catches != 1 || spot.Refreshes != 1 || spot.Revision != 4 {
		t.Fatalf("SpotState(s0) after restore = %+v/%v, want the refreshed tier-three spot", spot, ok)
	}
	other, ok := fresh.SpotState("s1")
	if !ok || !other.Stocked || other.Tier != 3 || other.Revision != 2 {
		t.Fatalf("SpotState(s1) after restore = %+v/%v, want the untouched lake spot", other, ok)
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.RegionTierCount("river", 3); got != 1 {
		t.Fatalf("RegionTierCount(river, 3) after restore = %d, want 1", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-board-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrBoardSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBoardSnapshot", i, len(payload), err)
		}
		if spot, ok := fresh.SpotState("s0"); !ok || spot.Tier != 3 || spot.Revision != 4 {
			t.Fatalf("SpotState(s0) after rejected payload %d = %+v/%v, want the spot unchanged", i, spot, ok)
		}
	}
	caught := catchFish(t, fresh, "s1", "carol")
	if caught.Gain != 9 || caught.Tier != 3 || caught.Revision != 5 {
		t.Fatalf("Catch after restore = %+v, want nine fish of tier three", caught)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Caught != 1 || stats.Empty != 1 {
		t.Fatalf("Stats() after restore = %+v, want one restore and one catch", stats)
	}
}

func TestParallelRefreshesOnDistinctSpots(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	spots := []string{"s0", "s1", "s2", "s3", "s4", "s5"}
	for _, spot := range spots {
		registerSpot(t, board, spot, "river", 1)
	}
	for i, spot := range spots {
		catchFish(t, board, spot, "p"+string(rune('0'+i)))
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(spots))
	for i, spot := range spots {
		wg.Add(1)
		go func(id string, player string) {
			defer wg.Done()
			if _, err := board.Refresh(id, player); err != nil {
				failures <- err
			}
		}(spot, "r"+string(rune('0'+i)))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Refresh: %v", err)
	}
	for _, spot := range spots {
		view, ok := board.SpotState(spot)
		if !ok || !view.Stocked || view.Tier != 2 || view.Catches != 1 || view.Refreshes != 1 {
			t.Fatalf("SpotState(%s) = %+v/%v, want one catch and one refresh", spot, view, ok)
		}
	}
	if got := board.StockedCount("river"); got != 6 {
		t.Fatalf("StockedCount(river) = %d, want 6", got)
	}
	if got := board.EmptyCount("river"); got != 0 {
		t.Fatalf("EmptyCount(river) = %d, want 0", got)
	}
	if got := board.RegionTierCount("river", 2); got != 6 {
		t.Fatalf("RegionTierCount(river, 2) = %d, want 6", got)
	}
	stats := board.Stats()
	if stats.Caught != 6 || stats.Refreshed != 6 || stats.Rejected != 0 || stats.Stocked != 6 {
		t.Fatalf("Stats() = %+v, want six catches and six refreshes", stats)
	}
	if board.Generation() != 18 {
		t.Fatalf("Generation() = %d, want 18 after six catches and six refreshes", board.Generation())
	}
}
