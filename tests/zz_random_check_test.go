package task

import (
	"fmt"
	"math/rand"
	"testing"

	impl "gsb/batch68-go-game-fishing-spot-respawn"
)

func TestLocalRandomOperationsAndSnapshotStayConsistent(t *testing.T) {
	cfg := impl.BoardConfig{MaxSpots: 64, MaxRegions: 3, MaxScan: 16, MaxTier: 4, YieldPerTier: 3, RefreshReward: 2}
	board := impl.NewRespawnBoard(cfg)
	for _, region := range []string{"r0", "r1", "r2"} {
		if err := board.RegisterRegion(impl.RegionSpec{ID: region, Capacity: 32}); err != nil {
			t.Fatal(err)
		}
	}
	const initial = 24
	for i := 0; i < initial; i++ {
		region := []string{"r0", "r1", "r2"}[i%3]
		if err := board.RegisterSpot(impl.SpotSpec{ID: fmt.Sprintf("s%02d", i), Region: region, Tier: int32(i%4 + 1)}); err != nil {
			t.Fatal(err)
		}
	}

	rng := rand.New(rand.NewSource(79746))
	for step := 0; step < 4000; step++ {
		id := fmt.Sprintf("s%02d", rng.Intn(initial))
		switch rng.Intn(4) {
		case 0:
			_, _ = board.Catch(id, "random-player")
		case 1:
			_, _ = board.Refresh(id, "random-player")
		case 2:
			region := []string{"r0", "r1", "r2"}[rng.Intn(3)]
			tier := int32(rng.Intn(4) + 1)
			_ = board.UpdateSpot(impl.SpotSpec{ID: id, Region: region, Tier: tier})
		case 3:
			if rng.Intn(2) == 0 {
				_, _ = board.Catch(id, "random-player")
			} else {
				_, _ = board.Refresh(id, "random-player")
			}
		}
		if step%250 == 0 {
			if err := board.Validate(); err != nil {
				t.Fatalf("Validate at step %d: %v", step, err)
			}
		}
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("Validate final: %v", err)
	}

	data, err := board.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewRespawnBoard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate restored: %v", err)
	}
	if got := restored.SpotCount(); got != board.SpotCount() {
		t.Fatalf("restored SpotCount = %d, want %d", got, board.SpotCount())
	}
	for _, region := range board.Regions() {
		before, ok := board.RegionState(region)
		if !ok {
			t.Fatalf("original missing region %s", region)
		}
		after, ok := restored.RegionState(region)
		if !ok || after != before {
			t.Fatalf("region %s restored = %+v/%v, original %+v", region, after, ok, before)
		}
		for tier := int32(1); tier <= cfg.MaxTier; tier++ {
			if got, want := restored.RegionTierCount(region, tier), board.RegionTierCount(region, tier); got != want {
				t.Fatalf("region %s tier %d restored count %d want %d", region, tier, got, want)
			}
		}
	}
	for i := 0; i < initial; i++ {
		id := fmt.Sprintf("s%02d", i)
		before, ok := board.SpotState(id)
		if !ok {
			t.Fatalf("original missing %s", id)
		}
		after, ok := restored.SpotState(id)
		if !ok || after != before {
			t.Fatalf("spot %s restored = %+v/%v, original %+v", id, after, ok, before)
		}
	}
}
