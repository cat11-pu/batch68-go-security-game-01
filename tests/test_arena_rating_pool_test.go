package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-arena-rating-pool"
)

func testArenaConfig() impl.ArenaConfig {
	return impl.ArenaConfig{
		SegmentCount:       8,
		SegmentWidth:       500,
		MaxRatingGap:       120,
		MaxComparisons:     32,
		MaxQueuePerSegment: 64,
	}
}

func admitTestPlayer(t *testing.T, pool *impl.ArenaRatingPool, playerID string, rating int) impl.ArenaTicket {
	t.Helper()
	ticket, err := pool.AdmitPlayer(playerID, rating)
	if err != nil {
		t.Fatalf("AdmitPlayer(%q, %d) failed: %v", playerID, rating, err)
	}
	return ticket
}

func TestArenaPoolEchoesConfiguredBounds(t *testing.T) {
	cfg := testArenaConfig()
	pool := impl.NewArenaRatingPool(cfg)
	if got := pool.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if epoch := pool.LayoutEpoch(); epoch != 1 {
		t.Fatalf("LayoutEpoch() = %d, want 1 for a fresh pool", epoch)
	}
}

func TestSegmentLayoutCoversRatingRange(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	first, ok := pool.SegmentInfo(0)
	if !ok {
		t.Fatal("SegmentInfo(0) did not find the first segment")
	}
	if first.Low != 0 || first.High != 499 || first.Epoch != 1 {
		t.Fatalf("segment 0 = %+v, want 0..499 at epoch 1", first)
	}
	last, ok := pool.SegmentInfo(7)
	if !ok {
		t.Fatal("SegmentInfo(7) did not find the last segment")
	}
	if last.Low != 3500 || last.High != 3999 {
		t.Fatalf("segment 7 = %+v, want 3500..3999", last)
	}
	if _, ok := pool.SegmentInfo(8); ok {
		t.Fatal("SegmentInfo(8) returned a segment outside the configured layout")
	}
}

func TestArenaPoolStartsEmpty(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	if standing, ok := pool.PlayerStanding("nobody"); ok {
		t.Fatalf("PlayerStanding(nobody) = %+v/%v, want no standing", standing, ok)
	}
	stats := pool.PoolStats()
	if stats.QueueDepth != 0 || stats.Admitted != 0 || stats.Paired != 0 || stats.Epoch != 1 {
		t.Fatalf("stats = %+v, want an empty pool at epoch 1", stats)
	}
}

func TestAdmitPlayerIssuesSegmentTicket(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	ticket := admitTestPlayer(t, pool, "p1", 1240)
	if ticket.PlayerID != "p1" || ticket.Rating != 1240 || ticket.Segment != 2 || ticket.Epoch != 1 {
		t.Fatalf("ticket = %+v, want p1 at rating 1240 in segment 2 at epoch 1", ticket)
	}
	standing, ok := pool.PlayerStanding("p1")
	if !ok || !standing.Queued || standing.Rating != 1240 || standing.Segment != 2 {
		t.Fatalf("standing = %+v/%v, want a queued player in segment 2", standing, ok)
	}
	segment, ok := pool.SegmentInfo(2)
	if !ok || segment.Occupancy != 1 {
		t.Fatalf("segment 2 = %+v/%v, want occupancy 1", segment, ok)
	}
}

func TestPairUpMatchesNearestQueuedOpponent(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	admitTestPlayer(t, pool, "p1", 1000)
	admitTestPlayer(t, pool, "p2", 1120)
	admitTestPlayer(t, pool, "p3", 1800)
	bout, err := pool.PairUp("p1")
	if err != nil {
		t.Fatalf("PairUp(p1) failed: %v", err)
	}
	if bout.Seeker != "p1" || bout.Opponent != "p2" || bout.Segment != 2 || bout.Epoch != 1 {
		t.Fatalf("bout = %+v, want p1 paired with the nearest opponent p2 in segment 2", bout)
	}
	if bout.Comparisons != 1 {
		t.Fatalf("bout comparisons = %d, want 1 for the nearest candidate", bout.Comparisons)
	}
	standing, ok := pool.PlayerStanding("p2")
	if !ok || standing.Queued {
		t.Fatalf("standing = %+v/%v, want p2 registered but no longer queued", standing, ok)
	}
}

func TestPairUpRemovesBothPlayersFromQueue(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	admitTestPlayer(t, pool, "p1", 1000)
	admitTestPlayer(t, pool, "p2", 1010)
	if _, err := pool.PairUp("p1"); err != nil {
		t.Fatalf("PairUp(p1) failed: %v", err)
	}
	for _, playerID := range []string{"p1", "p2"} {
		standing, ok := pool.PlayerStanding(playerID)
		if !ok || standing.Queued {
			t.Fatalf("standing for %s = %+v/%v, want a registered but unqueued player", playerID, standing, ok)
		}
	}
	if _, err := pool.PairUp("p1"); !errors.Is(err, impl.ErrPlayerMissing) {
		t.Fatalf("second PairUp(p1) error = %v, want ErrPlayerMissing", err)
	}
	if _, err := pool.PairUp("p2"); !errors.Is(err, impl.ErrPlayerMissing) {
		t.Fatalf("second PairUp(p2) error = %v, want ErrPlayerMissing", err)
	}
	stats := pool.PoolStats()
	if stats.Paired != 1 || stats.QueueDepth != 0 {
		t.Fatalf("stats = %+v, want one pairing and an empty queue", stats)
	}
}

func TestDropPlayerRemovesFromSegment(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	admitTestPlayer(t, pool, "p1", 1000)
	admitTestPlayer(t, pool, "p2", 1010)
	if err := pool.DropPlayer("p1"); err != nil {
		t.Fatalf("DropPlayer(p1) failed: %v", err)
	}
	if standing, ok := pool.PlayerStanding("p1"); ok {
		t.Fatalf("PlayerStanding(p1) = %+v/%v, want the player gone", standing, ok)
	}
	segment, ok := pool.SegmentInfo(2)
	if !ok || segment.Occupancy != 1 {
		t.Fatalf("segment 2 = %+v/%v, want occupancy 1 after the drop", segment, ok)
	}
	if err := pool.DropPlayer("p1"); !errors.Is(err, impl.ErrPlayerMissing) {
		t.Fatalf("second DropPlayer(p1) error = %v, want ErrPlayerMissing", err)
	}
	stats := pool.PoolStats()
	if stats.Dropped != 1 || stats.QueueDepth != 1 {
		t.Fatalf("stats = %+v, want one drop and one queued player", stats)
	}
}

func TestAdmitRejectsEmptyPlayerID(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	if _, err := pool.AdmitPlayer("", 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty player error = %v, want ErrInvalidArgument", err)
	}
	if _, err := pool.AdmitPlayer("p1", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative rating error = %v, want ErrInvalidArgument", err)
	}
	if _, err := pool.AdmitPlayer("p1", 4000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("rating over the layout error = %v, want ErrInvalidArgument", err)
	}
	stats := pool.PoolStats()
	if stats.Admitted != 0 || stats.QueueDepth != 0 {
		t.Fatalf("stats = %+v, want no admitted players", stats)
	}
}

func TestAdmitRejectsDuplicatePlayer(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	admitTestPlayer(t, pool, "p1", 1200)
	if _, err := pool.AdmitPlayer("p1", 1900); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate player error = %v, want ErrPlayerExists", err)
	}
	standing, ok := pool.PlayerStanding("p1")
	if !ok || !standing.Queued || standing.Rating != 1200 || standing.Segment != 2 {
		t.Fatalf("standing = %+v/%v, want the original rating and segment untouched", standing, ok)
	}
	segment, ok := pool.SegmentInfo(2)
	if !ok || segment.Occupancy != 1 {
		t.Fatalf("segment 2 = %+v/%v, want occupancy 1 after the rejected admit", segment, ok)
	}
}

func TestPairUpRejectsUnknownPlayer(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	admitTestPlayer(t, pool, "p1", 1000)
	if _, err := pool.PairUp("ghost"); !errors.Is(err, impl.ErrPlayerMissing) {
		t.Fatalf("unknown PairUp error = %v, want ErrPlayerMissing", err)
	}
	if _, ok := pool.SegmentInfo(8); ok {
		t.Fatal("SegmentInfo(8) returned a segment outside the layout")
	}
	if _, ok := pool.SegmentInfo(-1); ok {
		t.Fatal("SegmentInfo(-1) returned a segment")
	}
	standing, ok := pool.PlayerStanding("p1")
	if !ok || !standing.Queued {
		t.Fatalf("standing = %+v/%v, want the known player still queued", standing, ok)
	}
}

func TestPairUpStaysWithinComparisonBudget(t *testing.T) {
	cfg := testArenaConfig()
	cfg.MaxRatingGap = 40
	pool := impl.NewArenaRatingPool(cfg)
	admitTestPlayer(t, pool, "seeker", 1000)
	for i := 0; i < 40; i++ {
		admitTestPlayer(t, pool, fmt.Sprintf("far-%02d", i), 1400)
	}
	admitTestPlayer(t, pool, "near", 1020)
	if _, err := pool.PairUp("seeker"); !errors.Is(err, impl.ErrNoOpponent) {
		t.Fatalf("PairUp error = %v, want ErrNoOpponent when the only in-range opponent sits beyond the comparison budget", err)
	}
	stats := pool.PoolStats()
	if stats.Comparisons <= 0 || stats.Comparisons > cfg.MaxComparisons {
		t.Fatalf("comparisons = %d, want a positive count within %d", stats.Comparisons, cfg.MaxComparisons)
	}
	standing, ok := pool.PlayerStanding("near")
	if !ok || !standing.Queued {
		t.Fatalf("standing = %+v/%v, want the out-of-budget player still queued", standing, ok)
	}
}

func TestSegmentQueueCapacityRejectsExtraPlayers(t *testing.T) {
	cfg := testArenaConfig()
	cfg.MaxQueuePerSegment = 3
	pool := impl.NewArenaRatingPool(cfg)
	admitTestPlayer(t, pool, "p1", 1000)
	admitTestPlayer(t, pool, "p2", 1010)
	admitTestPlayer(t, pool, "p3", 1020)
	if _, err := pool.AdmitPlayer("p4", 1030); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("admit over the segment cap error = %v, want ErrPoolFull", err)
	}
	segment, ok := pool.SegmentInfo(2)
	if !ok || segment.Occupancy != 3 {
		t.Fatalf("segment 2 = %+v/%v, want occupancy 3 at the cap", segment, ok)
	}
	if _, err := pool.AdmitPlayer("p5", 2010); err != nil {
		t.Fatalf("admit into another segment failed: %v", err)
	}
	other, ok := pool.SegmentInfo(4)
	if !ok || other.Occupancy != 1 {
		t.Fatalf("segment 4 = %+v/%v, want occupancy 1", other, ok)
	}
}

func TestPoolSnapshotKeepsVisibleStandings(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	admitTestPlayer(t, pool, "p1", 1000)
	admitTestPlayer(t, pool, "p2", 1010)
	admitTestPlayer(t, pool, "p3", 1040)
	if _, err := pool.PairUp("p1"); err != nil {
		t.Fatalf("PairUp(p1) failed: %v", err)
	}
	data, err := pool.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	restored := impl.NewArenaRatingPool(testArenaConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.LayoutEpoch() != pool.LayoutEpoch() {
		t.Fatalf("restored epoch = %d, want %d", restored.LayoutEpoch(), pool.LayoutEpoch())
	}
	stats := restored.PoolStats()
	if stats.Admitted != 3 || stats.Paired != 1 || stats.QueueDepth != 1 {
		t.Fatalf("restored stats = %+v, want three admits, one pairing and one queued player", stats)
	}
	standing, ok := restored.PlayerStanding("p3")
	if !ok || !standing.Queued || standing.Rating != 1040 || standing.Segment != 2 {
		t.Fatalf("restored standing = %+v/%v, want p3 queued at 1040 in segment 2", standing, ok)
	}
	admitTestPlayer(t, restored, "p4", 1050)
	bout, err := restored.PairUp("p4")
	if err != nil {
		t.Fatalf("PairUp(p4) after restore failed: %v", err)
	}
	if bout.Opponent != "p3" || bout.Segment != 2 {
		t.Fatalf("bout = %+v, want p4 paired with the restored queued player p3", bout)
	}
}

func TestMalformedPoolSnapshotIsRejected(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	admitTestPlayer(t, pool, "p1", 1000)
	if err := pool.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := pool.Restore([]byte(`{"segments": [`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := pool.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	standing, ok := pool.PlayerStanding("p1")
	if !ok || !standing.Queued || standing.Rating != 1000 {
		t.Fatalf("standing after rejected restore = %+v/%v, want the untouched player", standing, ok)
	}
	stats := pool.PoolStats()
	if stats.Admitted != 1 || stats.QueueDepth != 1 {
		t.Fatalf("stats = %+v, want the untouched pool", stats)
	}
}

func TestConcurrentAdmissionsKeepEveryPlayer(t *testing.T) {
	pool := impl.NewArenaRatingPool(testArenaConfig())
	const workers = 4
	const perWorker = 6
	errCh := make(chan error, workers*perWorker)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				playerID := fmt.Sprintf("w%d-p%d", w, i)
				rating := 200 + w*500 + i*7
				if _, err := pool.AdmitPlayer(playerID, rating); err != nil {
					errCh <- fmt.Errorf("AdmitPlayer(%q, %d): %w", playerID, rating, err)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent admit failed: %v", err)
	}
	stats := pool.PoolStats()
	if stats.QueueDepth != workers*perWorker || stats.Admitted != workers*perWorker {
		t.Fatalf("stats = %+v, want %d queued players", stats, workers*perWorker)
	}
	for w := 0; w < workers; w++ {
		for i := 0; i < perWorker; i++ {
			playerID := fmt.Sprintf("w%d-p%d", w, i)
			standing, ok := pool.PlayerStanding(playerID)
			if !ok || !standing.Queued {
				t.Fatalf("PlayerStanding(%q) = %+v/%v, want a queued player", playerID, standing, ok)
			}
		}
	}
}
