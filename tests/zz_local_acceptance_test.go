package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-game-fishing-spot-respawn"
)

func TestLocalSameSpotConcurrentRefreshOnlyOneClaims(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerSpot(t, board, "s0", "river", 1)
	catchFish(t, board, "s0", "first")

	const workers = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	type refreshResult struct {
		view impl.RefreshView
		err  error
	}
	results := make(chan refreshResult, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			view, err := board.Refresh("s0", fmt.Sprintf("angler-%d", worker))
			results <- refreshResult{view: view, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	rewards := 0
	for result := range results {
		if result.err == nil {
			successes++
			rewards += int(result.view.Reward)
			if result.view.Refreshes != 1 || result.view.Tier != 2 || result.view.Revision != 3 {
				t.Fatalf("successful result = %+v, want one tier-two refresh at revision 3", result.view)
			}
			continue
		}
		if !errors.Is(result.err, impl.ErrAlreadyStocked) {
			t.Fatalf("concurrent Refresh error = %v, want ErrAlreadyStocked", result.err)
		}
	}
	if successes != 1 || rewards != 2 {
		t.Fatalf("successes=%d rewards=%d, want exactly one claim and reward 2", successes, rewards)
	}
	view, ok := board.SpotState("s0")
	if !ok || !view.Stocked || view.Tier != 2 || view.Yield != 6 || view.Refreshes != 1 {
		t.Fatalf("final spot = %+v/%v, want one tier-two restock", view, ok)
	}
	stats := board.Stats()
	if stats.Refreshed != 1 || stats.Rejected != workers-1 || stats.Stocked != 1 || stats.Empty != 0 {
		t.Fatalf("stats = %+v, want one refresh and %d rejections", stats, workers-1)
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestLocalEmptyQueueFIFOAndMiddleRemoval(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	for _, id := range []string{"s0", "s1", "s2"} {
		registerSpot(t, board, id, "river", 1)
	}
	for _, id := range []string{"s0", "s1", "s2"} {
		catchFish(t, board, id, "p")
	}
	if next, ok := board.NextEmpty(); !ok || next.Spot != "s0" {
		t.Fatalf("first NextEmpty = %+v/%v, want s0", next, ok)
	}
	refreshSpot(t, board, "s1", "p")
	if next, ok := board.NextEmpty(); !ok || next.Spot != "s0" {
		t.Fatalf("NextEmpty after middle refresh = %+v/%v, want s0", next, ok)
	}
	refreshSpot(t, board, "s0", "p")
	if next, ok := board.NextEmpty(); !ok || next.Spot != "s2" {
		t.Fatalf("NextEmpty after head refresh = %+v/%v, want s2", next, ok)
	}
	refreshSpot(t, board, "s2", "p")
	if _, ok := board.NextEmpty(); ok {
		t.Fatal("NextEmpty returned a spot after every empty was refreshed")
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestLocalCompactionFoldsTwelveMaterials(t *testing.T) {
	cfg := testBoardConfig()
	board := impl.NewRespawnBoard(cfg)
	registerRegion(t, board, "river", 8)
	tiers := []int32{1, 2, 3, 4, 1, 2}
	for i, tier := range tiers {
		registerSpot(t, board, fmt.Sprintf("s%d", i), "river", tier)
	}
	for i := range tiers {
		catchFish(t, board, fmt.Sprintf("s%d", i), "p")
	}
	for i := range tiers {
		refreshSpot(t, board, fmt.Sprintf("s%d", i), "p")
	}
	report, err := board.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report.Before != 12 || report.After != 6 || report.Dropped != 6 || report.Revision != 19 {
		t.Fatalf("report = %+v, want Before=12 After=6 Dropped=6 Revision=19", report)
	}
	if got := board.LastCompaction(); got != report {
		t.Fatalf("LastCompaction = %+v, want %+v", got, report)
	}
	stats := board.Stats()
	if stats.Compactions != 1 || stats.Stocked != 6 || stats.Empty != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate after compact: %v", err)
	}
	caught := catchFish(t, board, "s0", "after-compact")
	if caught.Tier != 2 || caught.Gain != 6 || caught.Revision != 20 {
		t.Fatalf("catch after compact = %+v, want tier 2 gain 6 revision 20", caught)
	}
	refreshed := refreshSpot(t, board, "s0", "after-compact")
	if refreshed.Tier != 3 || refreshed.Revision != 21 {
		t.Fatalf("refresh after compact = %+v, want tier 3 revision 21", refreshed)
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate after writes: %v", err)
	}
}

func TestLocalUpdateEmptyRotatesBaselineAndMoves(t *testing.T) {
	board := newBoard(t)
	registerRegion(t, board, "river", 8)
	registerRegion(t, board, "lake", 8)
	registerSpot(t, board, "s0", "river", 4)
	catchFish(t, board, "s0", "p")
	if err := board.UpdateSpot(impl.SpotSpec{ID: "s0", Region: "lake", Tier: 1}); err != nil {
		t.Fatalf("Update empty spot: %v", err)
	}
	view, ok := board.SpotState("s0")
	if !ok || view.Region != "lake" || view.Stocked || view.Tier != 0 || view.Yield != 0 || view.Revision != 3 {
		t.Fatalf("updated empty view = %+v/%v", view, ok)
	}
	riverEmpty := board.EmptyCount("river")
	lakeEmpty := board.EmptyCount("lake")
	if riverEmpty != 0 || lakeEmpty != 1 {
		t.Fatalf("empty counts river/lake = %d/%d, want 0/1", riverEmpty, lakeEmpty)
	}
	refreshed := refreshSpot(t, board, "s0", "p")
	if refreshed.Tier != 2 || refreshed.Revision != 4 {
		t.Fatalf("refresh after empty update = %+v, want tier 2 revision 4", refreshed)
	}
	lake, ok := board.RegionState("lake")
	if !ok || lake.Spots != 1 || lake.Stocked != 1 || lake.Empty != 0 || lake.Revision != 4 {
		t.Fatalf("lake state = %+v/%v", lake, ok)
	}
	if got := board.RegionTierCount("lake", 2); got != 1 {
		t.Fatalf("lake tier 2 count = %d, want 1", got)
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestLocalLargeRefreshBudgetAndMemory(t *testing.T) {
	const spotCount = 50000
	cfg := impl.BoardConfig{
		MaxSpots:      spotCount,
		MaxRegions:    1,
		MaxScan:       64,
		MaxTier:       4,
		YieldPerTier:  3,
		RefreshReward: 2,
	}
	board := impl.NewRespawnBoard(cfg)
	if err := board.RegisterRegion(impl.RegionSpec{ID: "wide", Capacity: spotCount}); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, spotCount)
	for i := 0; i < spotCount; i++ {
		ids[i] = fmt.Sprintf("spot-%06d", i)
		tier := int32(i%4 + 1)
		if err := board.RegisterSpot(impl.SpotSpec{ID: ids[i], Region: "wide", Tier: tier}); err != nil {
			t.Fatalf("RegisterSpot(%d): %v", i, err)
		}
	}
	for i, id := range ids {
		if _, err := board.Catch(id, "setup"); err != nil {
			t.Fatalf("Catch(%d): %v", i, err)
		}
	}
	if got := board.EmptyCount("wide"); got != spotCount {
		t.Fatalf("EmptyCount = %d, want %d", got, spotCount)
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate after setup: %v", err)
	}

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, 200)
	for i := 0; i < 200; i++ {
		start := time.Now()
		view, err := board.Refresh(ids[i], "bench")
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Refresh(%s): %v", ids[i], err)
		}
		if view.Refreshes != 1 {
			t.Fatalf("Refresh(%s) refreshes = %d", ids[i], view.Refreshes)
		}
		if scanned := board.Stats().Scanned; scanned > cfg.MaxScan {
			t.Fatalf("Scanned = %d, want <= %d", scanned, cfg.MaxScan)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	t.Logf("refresh p99=%v max=%v HeapAlloc=%d MiB HeapInuse=%d MiB Sys=%d MiB",
		p99, durations[len(durations)-1], after.HeapAlloc>>20, after.HeapInuse>>20, after.Sys>>20)
	if p99 > 5*time.Millisecond {
		t.Fatalf("refresh p99 = %v, want <= 5ms", p99)
	}
	if after.HeapAlloc > 64<<20 {
		t.Fatalf("HeapAlloc = %d bytes, want <= 64 MiB", after.HeapAlloc)
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate after benchmark: %v", err)
	}
}
