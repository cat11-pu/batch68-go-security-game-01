package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-housing-visit-cache"
)

func testVisitConfig() impl.Config {
	return impl.Config{
		MaxHouses:   8,
		MaxVisitors: 4,
		VisitTTL:    100,
		BatchLimit:  8,
		MaxRetained: 8,
		ByteBudget:  4096,
	}
}

func registerVisitHouse(t *testing.T, cache *impl.VisitCache, house, owner string) {
	t.Helper()
	if err := cache.RegisterHouse(house, owner); err != nil {
		t.Fatalf("RegisterHouse(%q, %q) failed: %v", house, owner, err)
	}
}

func enterVisitor(t *testing.T, cache *impl.VisitCache, house, visitor string, at uint64) impl.VisitVerdict {
	t.Helper()
	verdict, err := cache.Enter(house, visitor, at)
	if err != nil {
		t.Fatalf("Enter(%q, %q, %d) failed: %v", house, visitor, at, err)
	}
	return verdict
}

func TestVisitCacheRejectsInvalidConfiguration(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	zeroHouses := testVisitConfig()
	zeroHouses.MaxHouses = 0
	if err := cache.Configure(zeroHouses); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero house limit error = %v, want ErrInvalidArgument", err)
	}
	zeroTTL := testVisitConfig()
	zeroTTL.VisitTTL = 0
	if err := cache.Configure(zeroTTL); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero visit window error = %v, want ErrInvalidArgument", err)
	}
	good := testVisitConfig()
	good.MaxVisitors = 16
	if err := cache.Configure(good); err != nil {
		t.Fatalf("Configure(good) failed: %v", err)
	}
	if cfg := cache.Config(); cfg.MaxVisitors != 16 {
		t.Fatalf("max visitors = %d, want 16", cfg.MaxVisitors)
	}
}

func TestVisitCacheReportsConfiguredBounds(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	cfg := cache.Config()
	if cfg.MaxHouses != 8 || cfg.MaxVisitors != 4 || cfg.VisitTTL != 100 {
		t.Fatalf("config bounds = %+v, want 8 houses, 4 visitors and a 100 tick window", cfg)
	}
	if cfg.BatchLimit != 8 || cfg.MaxRetained != 8 || cfg.ByteBudget != 4096 {
		t.Fatalf("config limits = %+v, want 8/8/4096", cfg)
	}
	if budget := cache.ByteLimit(); budget != 4096 {
		t.Fatalf("byte limit = %d, want 4096", budget)
	}
	if generation := cache.Generation(); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	if houses := cache.Houses(); len(houses) != 0 {
		t.Fatalf("houses = %v, want none", houses)
	}
	if live := cache.Live(); live != 0 {
		t.Fatalf("live houses = %d, want 0", live)
	}
	stats := cache.Stats()
	if stats.Houses != 0 || stats.Visits != 0 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want zero activity", stats)
	}
	if err := cache.ResizeBudget(8192); err != nil {
		t.Fatalf("ResizeBudget(8192) failed: %v", err)
	}
	if budget := cache.ByteLimit(); budget != 8192 {
		t.Fatalf("byte limit after resize = %d, want 8192", budget)
	}
}

func TestVisitCacheRejectsNonPositiveBudget(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	if err := cache.ResizeBudget(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero budget error = %v, want ErrInvalidArgument", err)
	}
	if err := cache.ResizeBudget(-8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative budget error = %v, want ErrInvalidArgument", err)
	}
	if err := cache.ResizeBudget(2048); err != nil {
		t.Fatalf("ResizeBudget(2048) failed: %v", err)
	}
	if budget := cache.ByteLimit(); budget != 2048 {
		t.Fatalf("byte limit = %d, want 2048", budget)
	}
	if bytes := cache.ResidentBytes(); bytes != 0 {
		t.Fatalf("resident bytes = %d, want 0", bytes)
	}
}

func TestVisitCacheHouseRegistrationRejectsEmptyAndRepeat(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	if err := cache.RegisterHouse("", "owner-a"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty house error = %v, want ErrInvalidArgument", err)
	}
	if err := cache.RegisterHouse("house-a", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty owner error = %v, want ErrInvalidArgument", err)
	}
	registerVisitHouse(t, cache, "house-a", "owner-a")
	if err := cache.RegisterHouse("house-a", "owner-b"); !errors.Is(err, impl.ErrHouseExists) {
		t.Fatalf("repeat house error = %v, want ErrHouseExists", err)
	}
	houses := cache.Houses()
	if len(houses) != 1 || houses[0] != "house-a" {
		t.Fatalf("houses = %v, want exactly house-a", houses)
	}
	if owner, ok := cache.OwnerOf("house-a"); !ok || owner != "owner-a" {
		t.Fatalf("owner = %q/%v, want owner-a", owner, ok)
	}
	info, ok := cache.HouseInfo("house-a")
	if !ok || info.HouseID != "house-a" || info.OwnerID != "owner-a" || info.Visitors != 0 {
		t.Fatalf("house info = %+v/%v, want an empty house owned by owner-a", info, ok)
	}
	if live := cache.Live(); live != 1 {
		t.Fatalf("live houses = %d, want 1", live)
	}
	if stats := cache.Stats(); stats.Houses != 1 {
		t.Fatalf("house count = %d, want 1", stats.Houses)
	}
}

func TestVisitCacheEnterCountsVisitor(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	verdict := enterVisitor(t, cache, "house-a", "visitor-1", 10)
	if !verdict.Accepted || verdict.Reason != impl.ReasonEntered {
		t.Fatalf("verdict = %+v, want an accepted entry", verdict)
	}
	if verdict.HouseID != "house-a" || verdict.VisitorID != "visitor-1" || verdict.Count != 1 {
		t.Fatalf("verdict = %+v, want house-a with one visitor", verdict)
	}
	if verdict.Scanned < 0 || verdict.Scanned > 4 {
		t.Fatalf("scanned records = %d, want at most 4", verdict.Scanned)
	}
	if !cache.VisitorPresent("house-a", "visitor-1") {
		t.Fatal("visitor-1 is not reported inside house-a")
	}
	if cache.VisitorPresent("house-a", "visitor-2") {
		t.Fatal("visitor-2 is reported inside although it never entered")
	}
	if count := cache.VisitorCount("house-a"); count != 1 {
		t.Fatalf("visitor count = %d, want 1", count)
	}
	visitors := cache.Visitors("house-a")
	if len(visitors) != 1 || visitors[0] != "visitor-1" {
		t.Fatalf("visitors = %v, want exactly visitor-1", visitors)
	}
	info, ok := cache.HouseInfo("house-a")
	if !ok || info.Visitors != 1 {
		t.Fatalf("house info = %+v/%v, want one visitor", info, ok)
	}
	if stats := cache.Stats(); stats.Visits != 1 || stats.Repeats != 0 {
		t.Fatalf("stats = %+v, want one entry and no repeats", stats)
	}
}

func TestVisitCacheEnterRejectsRepeatVisitor(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	enterVisitor(t, cache, "house-a", "visitor-1", 10)
	verdict, err := cache.Enter("house-a", "visitor-1", 11)
	if !errors.Is(err, impl.ErrVisitorPresent) {
		t.Fatalf("repeat entry error = %v, want ErrVisitorPresent", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonRepeat {
		t.Fatalf("verdict = %+v, want a repeat rejection", verdict)
	}
	if count := cache.VisitorCount("house-a"); count != 1 {
		t.Fatalf("visitor count = %d, want 1", count)
	}
	if stats := cache.Stats(); stats.Repeats != 1 || stats.Visits != 1 {
		t.Fatalf("stats = %+v, want one entry and one repeat", stats)
	}
}

func TestVisitCacheEnterRejectsUnknownHouse(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	verdict, err := cache.Enter("house-missing", "visitor-1", 10)
	if !errors.Is(err, impl.ErrHouseMissing) {
		t.Fatalf("unknown house error = %v, want ErrHouseMissing", err)
	}
	if verdict.Accepted || verdict.Reason != impl.ReasonUnknown {
		t.Fatalf("verdict = %+v, want an unknown-house rejection", verdict)
	}
	registerVisitHouse(t, cache, "house-a", "owner-a")
	if _, err := cache.Enter("house-a", "", 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty visitor error = %v, want ErrInvalidArgument", err)
	}
	if stats := cache.Stats(); stats.Unknown != 1 {
		t.Fatalf("unknown count = %d, want 1", stats.Unknown)
	}
}

func TestVisitCacheEnterBatchCountsRepeats(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	result, err := cache.EnterBatch("house-a", []string{"visitor-1", "visitor-2", "visitor-2", "visitor-3"}, 10)
	if err != nil {
		t.Fatalf("EnterBatch failed: %v", err)
	}
	if result.Accepted != 3 || result.Repeats != 1 || result.Unknown != 0 {
		t.Fatalf("batch verdict = %+v, want three accepted and one repeat", result)
	}
	if len(result.Verdicts) != 4 {
		t.Fatalf("verdict count = %d, want 4", len(result.Verdicts))
	}
	if result.Verdicts[2].Accepted || result.Verdicts[2].Reason != impl.ReasonRepeat {
		t.Fatalf("third verdict = %+v, want a repeat rejection", result.Verdicts[2])
	}
	if result.Scanned < 0 || result.Scanned > 4 {
		t.Fatalf("batch scanned records = %d, want at most 4", result.Scanned)
	}
	if count := cache.VisitorCount("house-a"); count != 3 {
		t.Fatalf("visitor count = %d, want 3", count)
	}
	stats := cache.Stats()
	if stats.Visits != 3 || stats.Repeats != 1 {
		t.Fatalf("stats = %+v, want three entries and one repeat", stats)
	}
}

func TestVisitCacheLeaveFreesVisitor(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	enterVisitor(t, cache, "house-a", "visitor-1", 10)
	if err := cache.Leave("house-a", "visitor-1"); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
	if cache.VisitorPresent("house-a", "visitor-1") {
		t.Fatal("visitor-1 is still inside after leaving")
	}
	if count := cache.VisitorCount("house-a"); count != 0 {
		t.Fatalf("visitor count = %d, want 0", count)
	}
	if visitors := cache.Visitors("house-a"); len(visitors) != 0 {
		t.Fatalf("visitors = %v, want none", visitors)
	}
	if err := cache.Leave("house-a", "visitor-1"); !errors.Is(err, impl.ErrVisitorMissing) {
		t.Fatalf("second leave error = %v, want ErrVisitorMissing", err)
	}
}

func TestVisitCacheEvictExpiresStaleVisits(t *testing.T) {
	cfg := testVisitConfig()
	cfg.VisitTTL = 10
	cache := impl.NewVisitCache(cfg)
	registerVisitHouse(t, cache, "house-a", "owner-a")
	enterVisitor(t, cache, "house-a", "visitor-1", 10)
	enterVisitor(t, cache, "house-a", "visitor-2", 15)
	result, err := cache.Evict("house-a", 24)
	if err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	if result.HouseID != "house-a" || result.Removed != 1 || result.Remaining != 1 || result.Scanned != 2 {
		t.Fatalf("evict result = %+v, want one removed of two scanned", result)
	}
	if result.Freed < 0 {
		t.Fatalf("freed bytes = %d, want a non-negative amount", result.Freed)
	}
	if cache.VisitorPresent("house-a", "visitor-1") {
		t.Fatal("expired visitor-1 is still inside")
	}
	if !cache.VisitorPresent("house-a", "visitor-2") {
		t.Fatal("visitor-2 expired too early")
	}
	all, err := cache.EvictAll(25)
	if err != nil {
		t.Fatalf("EvictAll failed: %v", err)
	}
	if all.Removed != 1 || all.Remaining != 0 || all.Scanned != 1 {
		t.Fatalf("evict all result = %+v, want the last visitor removed", all)
	}
	if stats := cache.Stats(); stats.Expired != 2 {
		t.Fatalf("expired count = %d, want 2", stats.Expired)
	}
}

func TestVisitCacheHouseBudgetCapsRegistration(t *testing.T) {
	cfg := testVisitConfig()
	cfg.MaxHouses = 2
	cache := impl.NewVisitCache(cfg)
	registerVisitHouse(t, cache, "house-a", "owner-a")
	registerVisitHouse(t, cache, "house-b", "owner-b")
	if err := cache.RegisterHouse("house-c", "owner-c"); !errors.Is(err, impl.ErrHouseBudget) {
		t.Fatalf("house budget error = %v, want ErrHouseBudget", err)
	}
	houses := cache.Houses()
	if len(houses) != 2 || houses[0] != "house-a" || houses[1] != "house-b" {
		t.Fatalf("houses = %v, want the original two", houses)
	}
	if live := cache.Live(); live != 2 {
		t.Fatalf("live houses = %d, want 2", live)
	}
	if _, ok := cache.HouseInfo("house-c"); ok {
		t.Fatal("the rejected house was registered anyway")
	}
	if stats := cache.Stats(); stats.Houses != 2 {
		t.Fatalf("house count = %d, want 2", stats.Houses)
	}
}

func TestVisitCacheTrimReclaimsInactiveHouses(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	registerVisitHouse(t, cache, "house-b", "owner-a")
	registerVisitHouse(t, cache, "house-c", "owner-b")
	registerVisitHouse(t, cache, "house-d", "owner-b")
	enterVisitor(t, cache, "house-a", "visitor-1", 1)
	enterVisitor(t, cache, "house-b", "visitor-1", 2)
	enterVisitor(t, cache, "house-c", "visitor-1", 3)
	enterVisitor(t, cache, "house-d", "visitor-1", 4)
	removed, err := cache.Trim(2)
	if err != nil {
		t.Fatalf("Trim failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed houses = %d, want 2", removed)
	}
	houses := cache.Houses()
	if len(houses) != 2 || houses[0] != "house-c" || houses[1] != "house-d" {
		t.Fatalf("houses after trim = %v, want house-c and house-d", houses)
	}
	if live := cache.Live(); live != 2 {
		t.Fatalf("live houses = %d, want 2", live)
	}
	if stats := cache.Stats(); stats.Trimmed != 2 {
		t.Fatalf("trimmed count = %d, want 2", stats.Trimmed)
	}
}

func TestVisitCacheOwnerIndexTracksHouses(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	registerVisitHouse(t, cache, "house-b", "owner-a")
	registerVisitHouse(t, cache, "house-c", "owner-b")
	owned := cache.HousesByOwner("owner-a")
	if len(owned) != 2 || owned[0] != "house-a" || owned[1] != "house-b" {
		t.Fatalf("owner-a houses = %v, want house-a and house-b", owned)
	}
	if err := cache.RetireHouse("house-b"); err != nil {
		t.Fatalf("RetireHouse failed: %v", err)
	}
	owned = cache.HousesByOwner("owner-a")
	if len(owned) != 1 || owned[0] != "house-a" {
		t.Fatalf("owner-a houses after retire = %v, want house-a only", owned)
	}
	if _, ok := cache.OwnerOf("house-b"); ok {
		t.Fatal("retired house still has an owner")
	}
	if live := cache.Live(); live != 2 {
		t.Fatalf("live houses = %d, want 2", live)
	}
}

func TestVisitCacheSnapshotRoundTripKeepsVisitors(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	enterVisitor(t, cache, "house-a", "visitor-1", 10)
	data, err := cache.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	next := impl.NewVisitCache(testVisitConfig())
	if err := next.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if generation := next.Generation(); generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", generation)
	}
	houses := next.Houses()
	if len(houses) != 1 || houses[0] != "house-a" {
		t.Fatalf("houses after restore = %v, want house-a", houses)
	}
	if !next.VisitorPresent("house-a", "visitor-1") {
		t.Fatal("restored house lost visitor-1")
	}
	if count := next.VisitorCount("house-a"); count != 1 {
		t.Fatalf("visitor count after restore = %d, want 1", count)
	}
	verdict, err := next.Enter("house-a", "visitor-2", 20)
	if err != nil {
		t.Fatalf("Enter after restore failed: %v", err)
	}
	if !verdict.Accepted || verdict.Count != 2 {
		t.Fatalf("verdict after restore = %+v, want a second visitor accepted", verdict)
	}
}

func TestVisitCacheConcurrentDistinctVisitorsCountedOnce(t *testing.T) {
	cache := impl.NewVisitCache(testVisitConfig())
	registerVisitHouse(t, cache, "house-a", "owner-a")
	visitors := []string{
		"visitor-1", "visitor-2", "visitor-3", "visitor-4",
		"visitor-5", "visitor-6", "visitor-7", "visitor-8",
	}
	verdicts := make([]impl.VisitVerdict, len(visitors))
	errs := make([]error, len(visitors))
	var wg sync.WaitGroup
	for i := range visitors {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			verdicts[idx], errs[idx] = cache.Enter("house-a", visitors[idx], 10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Enter(%q) failed: %v", visitors[i], err)
		}
	}
	for i, verdict := range verdicts {
		if !verdict.Accepted {
			t.Fatalf("visitor %q = %+v, want it accepted", visitors[i], verdict)
		}
	}
	if count := cache.VisitorCount("house-a"); count != len(visitors) {
		t.Fatalf("visitor count = %d, want %d", count, len(visitors))
	}
	if visitorsInside := cache.Visitors("house-a"); len(visitorsInside) != len(visitors) {
		t.Fatalf("visitors inside = %v, want %d entries", visitorsInside, len(visitors))
	}
	if stats := cache.Stats(); stats.Visits != len(visitors) {
		t.Fatalf("visits = %d, want %d", stats.Visits, len(visitors))
	}
}
